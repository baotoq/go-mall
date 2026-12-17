import { randomUUID } from "node:crypto";
import { readFile, rename, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { expect, test } from "@playwright/test";
import { account, api, body, commerceOperator, write } from "./api";
import { localURL, webURL } from "./fixtures";
import { poll, start } from "./saga-fixture";

test.describe.configure({ timeout: 240_000 });

test("paid checkout drives fulfillment, notices, co-purchase, reviews and a partial refund", async ({
  request,
}) => {
  const [owner, stranger, ops] = await Promise.all([
    account(request),
    account(request),
    commerceOperator(),
  ]);
  const saga = await start(request, owner, 12, { secondProduct: true });
  const [primary, companion] = saga.input.items;
  const shipping = `${localURL(8007)}/v1/shipments`;
  const shipmentURL = `${shipping}/by-order/${saga.orderId}`;
  const notices = `${localURL(8008)}/v1/notifications`;
  const recommended = `${localURL(8015)}/v1/recommendations/${primary.productId}`;
  const reviews = `${localURL(8013)}/v1/products/${primary.productId}/reviews`;
  const moderation = `${localURL(8013)}/v1/moderation/reviews`;
  const returns = `${localURL(8016)}/v1/returns`;
  const reports = `${localURL(8024)}/v1/reports/commerce`;
  const review = {
    orderId: saga.orderId,
    rating: 5,
    comment: "Verified E2E purchase",
  };
  const paymentId = await saga.pending();
  expect(
    (await api(request, reviews, write("POST", review), owner)).status(),
  ).toBe(403);
  expect(await body(await api(request, recommended))).toEqual({
    product_ids: [],
  });

  await saga.drive(paymentId, "complete");
  await expect
    .poll(saga.readStatus, poll)
    .toMatchObject({ state: "COMPLETED", paymentId });
  await expect
    .poll(
      async () => (await api(request, shipmentURL, {}, owner)).status(),
      poll,
    )
    .toBe(200);
  const shipment = await body<{
    id: string;
    orderId: string;
    status: string;
    trackingNumber: string;
  }>(await api(request, shipmentURL, {}, owner));
  expect(shipment).toMatchObject({
    orderId: saga.orderId,
    status: "SHIPPED",
    trackingNumber: `DEMO-${saga.orderId}`,
  });
  expect((await api(request, shipmentURL, {}, stranger)).status()).toBe(404);
  await expect
    .poll(saga.readOrder, poll)
    .toMatchObject({ status: "SHIPPED", totalCents: "3750" });

  const simulate = `${shipping}/${shipment.id}/simulate-delivery`;
  expect((await api(request, simulate, write("POST"), owner)).status()).toBe(
    403,
  );
  for (let i = 0; i < 2; i++)
    expect((await api(request, simulate, write("POST"), ops)).status()).toBe(
      204,
    );
  await expect
    .poll(saga.readOrder, poll)
    .toMatchObject({ status: "DELIVERED", paymentId });
  expect(await body(await api(request, shipmentURL, {}, owner))).toMatchObject({
    id: shipment.id,
    status: "DELIVERED",
    timeline: [{ status: "SHIPPED" }, { status: "DELIVERED" }],
  });

  // Recommendation pairs are deliberately hidden until two distinct
  // purchases. Replaying the first checkout must not seed a second purchase.
  expect(await body(await api(request, recommended))).toEqual({
    product_ids: [],
  });
  const second = await start(request, stranger, 12, {
    items: saga.input.items,
  });
  const secondPayment = await second.pending();
  await second.drive(secondPayment, "complete");
  await expect
    .poll(second.readStatus, poll)
    .toMatchObject({ state: "COMPLETED", paymentId: secondPayment });
  await expect
    .poll(async () => body(await api(request, recommended)), poll)
    .toEqual({ product_ids: [companion.productId] });
  const control = process.env.GOMALL_E2E_CONTROL_FILE;
  if (!control) throw new Error("Expected a Playwright-owned flags fixture");
  const flagFile = join(dirname(await readFile(control, "utf8")), "flags.json");
  const pageURL = `${webURL}/products/${primary.productId}`;
  // A cold Next dev server must compile the PDP before evaluating flags.
  await expect(await request.get(pageURL, { timeout: 90_000 })).toBeOK();
  const relatedVisible = async () => {
    const response = await request.get(pageURL);
    await expect(response).toBeOK();
    return (await response.text()).includes('id="related-products"');
  };
  const replaceFlags = async (flags: string) => {
    await writeFile(`${flagFile}.new`, flags, { mode: 0o600 });
    await rename(`${flagFile}.new`, flagFile);
  };
  const originalFlags = await readFile(flagFile, "utf8");
  try {
    await expect.poll(relatedVisible, poll).toBe(true);
    await replaceFlags(
      JSON.stringify({
        version: 1,
        environment: "test",
        flags: { "recommendations.related": { enabled: false, percent: 100 } },
      }),
    );
    await expect.poll(relatedVisible, poll).toBe(false);
  } finally {
    await replaceFlags(originalFlags);
  }
  await expect.poll(relatedVisible, poll).toBe(true);
  type Notice = { topic: string; body: string };
  const orderNotices = async () => {
    const { notifications } = await body<{ notifications: Notice[] }>(
      await api(request, notices, {}, owner),
    );
    return notifications.filter(({ body }) => body.includes(saga.orderId));
  };
  await expect
    .poll(
      async () => (await orderNotices()).map(({ topic }) => topic).sort(),
      poll,
    )
    .toEqual(["order.confirmed", "order.shipped"]);
  const otherNotices = await body<{ notifications: Notice[] }>(
    await api(request, notices, {}, stranger),
  );
  expect(otherNotices.notifications ?? []).not.toEqual(
    expect.arrayContaining([
      expect.objectContaining({ body: expect.stringContaining(saga.orderId) }),
    ]),
  );

  expect(
    (await api(request, reviews, write("POST", review), stranger)).status(),
  ).toBe(403);
  expect(
    (await api(request, reviews, write("POST", review), owner)).status(),
  ).toBe(202);
  expect(
    (await api(request, reviews, write("POST", review), owner)).status(),
  ).toBe(409);
  expect(await body(await api(request, reviews))).toMatchObject({
    count: 0,
    average: 0,
  });
  expect((await api(request, moderation, {}, owner)).status()).toBe(403);
  const pending = await body<{ id: string; productId: string }[]>(
    await api(request, moderation, {}, ops),
  );
  const match = pending.find(
    ({ productId }) => productId === primary.productId,
  );
  expect(match).toBeDefined();
  expect(
    (
      await api(
        request,
        `${moderation}/${match?.id}`,
        write("POST", { decision: "approved" }),
        ops,
      )
    ).status(),
  ).toBe(204);
  expect(await body(await api(request, reviews))).toMatchObject({
    count: 1,
    average: 5,
    reviews: [{ rating: 5, comment: review.comment }],
  });

  const refundRequest = {
    order_id: saga.orderId,
    items: [{ product_id: primary.productId, quantity: 1 }],
  };
  const rmaKey = randomUUID();
  const submit = () =>
    api(
      request,
      returns,
      {
        ...write("POST", refundRequest),
        headers: { "Idempotency-Key": rmaKey },
      },
      owner,
    );
  const first = await submit();
  expect(first.status()).toBe(201);
  const rma = await body<{ id: string }>(first);
  expect(rma).toMatchObject({
    status: "REQUESTED",
    currency: "USD",
    amount_cents: 1250,
  });
  expect(await body(await submit())).toMatchObject({ id: rma.id });
  const record = `${returns}/${rma.id}`;
  expect((await api(request, record, {}, stranger)).status()).toBe(404);
  expect(
    (await api(request, `${record}/approve`, write("POST"), owner)).status(),
  ).toBe(403);
  expect(
    (await api(request, `${record}/receive`, write("POST"), ops)).status(),
  ).toBe(409);
  for (const action of ["approve", "receive", "receive"]) {
    expect(
      (await api(request, `${record}/${action}`, write("POST"), ops)).status(),
    ).toBe(204);
  }
  await expect
    .poll(async () => body(await api(request, record, {}, owner)), poll)
    .toMatchObject({
      id: rma.id,
      status: "REFUNDED",
      amount_cents: 1250,
    });
  expect(await saga.list()).toMatchObject([
    { id: paymentId, status: "COMPLETED", amountCents: "3750" },
  ]);
  expect((await api(request, reports, {}, owner)).status()).toBe(403);
  await expect
    .poll(async () => body(await api(request, reports, {}, ops)), poll)
    .toMatchObject({
      conversion_rate: null,
      currencies: expect.arrayContaining([
        expect.objectContaining({
          currency: "USD",
          refunded_cents: "1250",
          orders_with_refund: "1",
        }),
      ]),
      top_products: expect.arrayContaining([
        expect.objectContaining({
          product_id: primary.productId,
          currency: "USD",
          confirmed_units: "4",
        }),
      ]),
    });
});
