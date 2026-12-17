import { execFile } from "node:child_process";
import { randomUUID } from "node:crypto";
import { readFile, rm, writeFile } from "node:fs/promises";
import { basename, dirname, join } from "node:path";
import { promisify } from "node:util";
import {
  type APIRequestContext,
  expect,
  type Page,
  test,
} from "@playwright/test";
import { account, api, body, catalogOperator, paymentURL, write } from "./api";
import { catalogURL, headphones, localURL, orderURL, signIn } from "./fixtures";
import { poll, start } from "./saga-fixture";

const run = promisify(execFile);
const aspire = process.env.ASPIRE || "aspire";
test.describe.configure({ timeout: 120_000 });

async function ownedApphost() {
  if (
    process.env.GOMALL_E2E_USE_RUNNING_STACK === "1" ||
    !process.env.GOMALL_E2E_CONTROL_FILE
  ) {
    throw new Error(
      "Recovery requires the Playwright-managed disposable Aspire stack",
    );
  }
  const path = await readFile(process.env.GOMALL_E2E_CONTROL_FILE, "utf8");
  if (
    basename(path) !== "apphost.go" ||
    !basename(dirname(path)).startsWith(".e2e-")
  ) {
    throw new Error("Unexpected recovery AppHost path");
  }
  return path;
}

async function findContainer(resource: "postgres" | "redis") {
  const { stdout } = await run(
    aspire,
    [
      "describe",
      resource,
      "--apphost",
      await ownedApphost(),
      "--format",
      "json",
    ],
    { timeout: 15_000 },
  );
  const { resources } = JSON.parse(stdout);
  const container = resources[0]?.properties?.["container.id"];
  if (typeof container !== "string" || !/^[0-9a-f]{12,64}$/i.test(container))
    throw new Error(`Aspire did not return the ${resource} container identity`);
  return container;
}

let postgres: Promise<string> | undefined;

async function sql(statement: string) {
  postgres ??= findContainer("postgres");
  const container = await postgres;
  const result = await run(
    "docker",
    [
      "exec",
      container,
      "sh",
      "-c",
      'PGPASSWORD="$POSTGRES_PASSWORD" exec psql -XAtw -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d mall -c "$1"',
      "psql",
      statement,
    ],
    { timeout: 10_000 },
  );
  return result.stdout.trim();
}

function uuid(value: string) {
  if (!/^[0-9a-f-]{36}$/i.test(value))
    throw new Error("Expected a fixture UUID");
  return value;
}

async function dedupHits() {
  const response = await fetch(`${paymentURL}/metrics`, {
    signal: AbortSignal.timeout(5_000),
  });
  expect(response.status).toBe(200);
  const match = /^inbox_dedup_hits_total (\d+)$/m.exec(await response.text());
  if (!match) throw new Error("Payment did not expose its inbox hit counter");
  return Number(match[1]);
}

async function publish(topic: string, id: string, data: object) {
  const response = await fetch(
    `${localURL(13504)}/v1.0/publish/pubsub/${topic}`,
    {
      method: "POST",
      headers: { "Content-Type": "application/cloudevents+json" },
      body: JSON.stringify({
        specversion: "1.0",
        type: "gomall.e2e",
        source: "gomall-e2e",
        id,
        data,
      }),
      signal: AbortSignal.timeout(10_000),
    },
  );
  expect(response.status).toBe(204);
}

test("catalog seed is repeatable and cleanup empties the disposable catalog", async ({
  request,
}) => {
  await ownedApphost();
  for (let n = 0; n < 2; n++)
    await expect(await request.post(`${catalogURL}/v1/admin/seed`)).toBeOK();
  const products = await request.get(`${catalogURL}/v1/products`);
  expect((await products.json()).products.length).toBeGreaterThan(0);
  await expect(await request.delete(`${catalogURL}/v1/admin/clean`)).toBeOK();
  for (const entity of ["products", "categories"]) {
    const response = await request.get(`${catalogURL}/v1/${entity}`);
    await expect(response).toBeOK();
    expect((await response.json())[entity] ?? []).toEqual([]);
  }
  await expect(await request.post(`${catalogURL}/v1/admin/seed`)).toBeOK();
});

test("order workflow resumes after restart and duplicate Dapr messages keep one payment", async ({
  request,
}) => {
  const owner = await account(request);
  const saga = await start(request, owner);
  const paymentId = await saga.pending();
  // Use the producer's exact outbox ID, not a new replay ID: a match in
  // the Payment inbox proves the relay preserved cloudevent.id end to end.
  const replayId = `${uuid(saga.checkoutId)}:pay-req:1`;
  const processed = `SELECT o.payload FROM outbox_messages o
    JOIN inbox_states i ON i.message_id = o.id AND i.topic = o.topic
    WHERE o.id = '${replayId}' AND o.topic = 'payment.requested'
      AND o.processed_at IS NOT NULL AND o.last_error IS NULL
      AND i.processed_at IS NOT NULL`;
  await expect.poll(() => sql(processed), poll).not.toBe("");
  const event = JSON.parse(await sql(processed));
  expect(event).toMatchObject({
    workflow_instance_id: saga.checkoutId,
    order_id: saga.orderId,
    attempt: 1,
  });
  const hits = await dedupHits();
  await publish("payment.requested", replayId, event);
  await expect.poll(dedupHits, poll).toBeGreaterThan(hits);
  expect(await saga.list()).toMatchObject([{ id: paymentId }]);

  await run(
    aspire,
    [
      "resource",
      "order",
      "restart",
      "--apphost",
      await ownedApphost(),
      "--non-interactive",
    ],
    { timeout: 40_000 },
  );
  await expect
    .poll(async () => {
      try {
        return (
          await fetch(`${orderURL}/healthz`, {
            signal: AbortSignal.timeout(1000),
          })
        ).status;
      } catch {
        return 0;
      }
    }, poll)
    .toBe(200);
  await saga.drive(paymentId, "complete");
  await expect
    .poll(saga.readStatus, poll)
    .toMatchObject({ state: "COMPLETED", paymentId });
  // Fulfillment may already have advanced the paid order. The payment ID must not change.
  expect(await saga.readOrder()).toMatchObject({
    status: expect.stringMatching(/^(PAID|SHIPPED|DELIVERED)$/),
    paymentId,
  });
  expect(await saga.list()).toHaveLength(1);

  // Read-only evidence for the operator-only append-only audit stream. The
  // authorized user must not show up as a raw actor in the audit table.
  const evidence = JSON.parse(
    await sql(`SELECT coalesce(json_agg(json_build_object(
    'action', action, 'state', next_status, 'actor', actor_ref
  ) ORDER BY recorded_at), '[]') FROM gomall_audit
    WHERE resource_id IN ('${uuid(saga.orderId)}', '${uuid(paymentId)}')`),
  );
  expect(
    evidence.filter(
      ({ action }: { action: string }) => action === "order.created",
    ),
  ).toHaveLength(1);
  expect(
    evidence.filter(
      ({ action, state }: { action: string; state: string }) =>
        action === "payment.transition" && state === "COMPLETED",
    ),
  ).toHaveLength(1);
  expect(
    evidence.every(({ actor }: { actor: string }) =>
      /^(?:service:(?:order|payment)|principal:[0-9a-f]{64})$/.test(actor),
    ),
  ).toBe(true);
});

test("payment commits during a Redis outage and its outbox drains on recovery", async ({
  request,
}) => {
  // Only the Redis container belonging to this disposable recovery stack.
  const redis = await findContainer("redis");
  const saga = await start(request, await account(request));
  const paymentId = uuid(await saga.pending());
  const event = `SELECT count(*) FROM outbox_messages
    WHERE topic = 'payment.completed' AND payload::jsonb->>'payment_id' = '${paymentId}'`;

  await run("docker", ["pause", redis], { timeout: 10_000 });
  try {
    await saga.drive(paymentId, "complete");
    expect(await saga.list()).toMatchObject([
      { id: paymentId, status: "COMPLETED" },
    ]);
    // Require a failed publish; a row merely waiting for its first poll
    // would not exercise retry or prove the broker was unavailable.
    await expect
      .poll(
        () =>
          sql(
            `${event} AND processed_at IS NULL AND retry_count > 0 AND last_error IS NOT NULL`,
          ),
        { ...poll, timeout: 25_000 },
      )
      .toBe("1");
  } finally {
    await run("docker", ["unpause", redis], { timeout: 10_000 });
  }

  await expect
    .poll(
      () => sql(`${event} AND processed_at IS NOT NULL AND last_error IS NULL`),
      poll,
    )
    .toBe("1");
  await expect.poll(saga.readStatus, poll).toMatchObject({
    state: "COMPLETED",
    paymentId,
  });
  expect(await saga.readOrder()).toMatchObject({
    status: expect.stringMatching(/^(PAID|SHIPPED|DELIVERED)$/),
    paymentId,
  });
  expect(await saga.list()).toHaveLength(1);
});

test("purges aged workflow history and retains a late payment result in the DLQ", async ({
  request,
}) => {
  const saga = await start(request, await account(request));
  const paymentId = await saga.pending();
  await saga.drive(paymentId, "complete");
  await expect
    .poll(saga.readStatus, poll)
    .toMatchObject({ state: "COMPLETED" });
  const id = uuid(saga.checkoutId);
  await sql(
    `UPDATE completed_workflows SET terminated_at = now() - interval '2 hours' WHERE instance_id = '${id}'`,
  );
  await expect
    .poll(
      () =>
        sql(
          `SELECT count(*) FROM completed_workflows WHERE instance_id = '${id}' AND purged_at IS NOT NULL`,
        ),
      poll,
    )
    .toBe("1");
  expect((await saga.statusResponse()).status()).toBe(404);
  const eventId = randomUUID();
  await publish("payment.completed", eventId, {
    workflow_instance_id: saga.checkoutId,
    order_id: saga.orderId,
    payment_id: paymentId,
    attempt: 1,
  });
  await expect
    .poll(
      () =>
        sql(
          `SELECT count(*) FROM workflow_dead_letter_events WHERE workflow_instance_id = '${id}' AND topic = 'payment.completed'`,
        ),
      poll,
    )
    .toBe("1");
  expect(await saga.readOrder()).toMatchObject({
    status: expect.stringMatching(/^(PAID|SHIPPED|DELIVERED)$/),
    paymentId,
  });
});

test("a post-pivot order write failure leaves the paid payment intact", async ({
  request,
}) => {
  const saga = await start(request, await account(request));
  const paymentId = await saga.pending();
  const orderId = uuid(saga.orderId);
  await sql(
    `ALTER TABLE orders ADD CONSTRAINT e2e_reject_paid CHECK (id <> '${orderId}' OR status <> 'PAID')`,
  );
  try {
    await saga.drive(paymentId, "complete");
    await expect
      .poll(saga.readStatus, poll)
      .toMatchObject({ state: "FAILED_AFTER_PIVOT", paymentId });
    expect(await saga.readOrder()).toMatchObject({ status: "PENDING" });
    expect(await saga.list()).toMatchObject([
      { id: paymentId, status: "COMPLETED" },
    ]);
  } finally {
    await sql("ALTER TABLE orders DROP CONSTRAINT e2e_reject_paid");
  }
});

async function openCheckout(page: Page, request: APIRequestContext) {
  await signIn(page, request);
  const session = await page.request.get("/api/auth/session");
  const { user, access_token: token } = await session.json();
  const userId = uuid(user.id);
  await expect(await request.post(`${catalogURL}/v1/admin/seed`)).toBeOK();
  const product = await headphones(request);
  await page.goto(`/products/${product.id}`);
  await page.getByRole("button", { name: /add to cart/i }).click();
  await expect(page.locator("header").getByText(/cart\s*1/i)).toBeVisible();
  await page.goto("/checkout");
  return { userId, product, token };
}

async function expectCheckoutError(page: Page) {
  await page.getByRole("button", { name: "Place order" }).click();
  await expect(
    page.getByRole("alert").filter({ hasText: /Checkout failed/i }),
  ).toHaveText("Checkout failed. Your cart has been kept.", { timeout: 45000 });
  await page.goto("/cart");
  await expect(
    page.getByRole("heading", { name: "Cart (1 item)" }),
  ).toBeVisible();
}

test("checkout retains the cart when the real Order write fails", async ({
  page,
  request,
}) => {
  const { userId } = await openCheckout(page, request);
  await sql(
    `ALTER TABLE orders ADD CONSTRAINT e2e_reject_checkout CHECK (user_id <> '${userId}')`,
  );
  try {
    await expectCheckoutError(page);
    expect(
      await sql(`SELECT count(*) FROM orders WHERE user_id = '${userId}'`),
    ).toBe("0");
  } finally {
    await sql("ALTER TABLE orders DROP CONSTRAINT e2e_reject_checkout");
  }
});

test("checkout recovers a lost scheduling response without resubmitting or clearing the cart", async ({
  page,
  request,
}) => {
  const { userId, product, token } = await openCheckout(page, request);
  const fault = join(dirname(await ownedApphost()), "drop-order-response");
  await writeFile(fault, userId, { mode: 0o600 });
  try {
    await page.getByRole("button", { name: "Place order" }).click();
    await expect(page.getByText(/Waiting for stock and payment/)).toBeVisible({
      timeout: 45000,
    });
    await expect
      .poll(
        () => sql(`SELECT count(*) FROM orders WHERE user_id = '${userId}'`),
        poll,
      )
      .toBe("1");
    await page.goto("/cart");
    await expect(
      page.getByRole("heading", { name: "Cart (1 item)" }),
    ).toBeVisible();
    await page.goto("/checkout");
    await expect(page.getByText(/Waiting for stock and payment/)).toBeVisible();
    const response = await request.get(`${orderURL}/v1/orders`, {
      headers: {
        Accept: "application/protojson",
        Authorization: `Bearer ${token}`,
      },
    });
    await expect(response).toBeOK();
    expect(await response.json()).toMatchObject({
      total: 1,
      orders: [
        expect.objectContaining({
          userId,
          totalCents: product.priceCents,
          items: [
            expect.objectContaining({ productId: product.id, quantity: 1 }),
          ],
        }),
      ],
    });
  } finally {
    await rm(fault, { force: true });
  }
});

test("JPY checkout uses catalog currency and retains the cart on stock rejection", async ({
  page,
  request,
}) => {
  await signIn(page, request);
  const product = await body<{ id: string }>(
    await api(
      request,
      `${catalogURL}/v1/products`,
      write("POST", {
        name: "Yen fixture",
        slug: `yen-${randomUUID()}`,
        currency: "JPY",
        priceCents: "2500",
        stock: 1,
      }),
      await catalogOperator(),
    ),
  );
  await page.goto(`/products/${product.id}`);
  await expect(page.getByText("¥2,500", { exact: true })).toBeVisible();
  const added = page.waitForResponse(
    (r) => r.url().includes("/items") && r.request().method() === "POST",
  );
  await page.getByRole("button", { name: /add to cart/i }).click();
  expect((await (await added).json()).items[0].currency).toBe("JPY");
  await page.goto("/cart");
  const changed = page.waitForResponse(
    (r) => r.request().method() === "PUT" && r.url().includes("/items/"),
  );
  await page.getByRole("button", { name: "+", exact: true }).click();
  await changed;
  await page.goto("/checkout");
  await expect(page.getByText("Order currency (JPY)")).toBeAttached();
  await page.getByLabel("Display currency").selectOption("");
  await page.getByRole("button", { name: "Place order" }).click();
  await expect(
    page.getByText("Checkout failed. Your cart has been kept."),
  ).toBeVisible({ timeout: 45000 });
  await page.goto("/cart");
  await expect(
    page.getByRole("heading", { name: "Cart (2 items)" }),
  ).toBeVisible();
});
