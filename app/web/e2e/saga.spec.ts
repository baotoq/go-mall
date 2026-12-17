import { expect, test } from "@playwright/test";
import { account, api, write } from "./api";
import { catalogURL, orderURL } from "./fixtures";
import { poll, start } from "./saga-fixture";

test.describe.configure({ timeout: 100_000 });

test("saga completes once across concurrent replay, with a durable payment", async ({
  request,
}) => {
  const owner = await account(request);
  const saga = await start(request, owner);
  const replay = await Promise.all([saga.schedule(), saga.schedule()]);
  expect(replay.map(({ checkoutId }) => checkoutId)).toEqual([
    saga.checkoutId,
    saga.checkoutId,
  ]);
  const other = await account(request);
  const collision = await api(
    request,
    `${orderURL}/v1/orders/checkout`,
    write("POST", saga.input),
    other,
  );
  expect(collision.status()).toBe(409);
  const statusURL = `${orderURL}/v1/orders/checkout/${saga.checkoutId}`;
  expect((await api(request, statusURL)).status()).toBe(401);
  expect((await api(request, statusURL, {}, other)).status()).toBe(404);
  const paymentId = await saga.pending();
  await saga.drive(paymentId, "complete");
  await expect.poll(saga.readStatus, poll).toMatchObject({
    state: "COMPLETED",
    orderId: saga.orderId,
    paymentId,
  });
  // Fulfillment may already have advanced the paid order. The payment ID must not change.
  expect(await saga.readOrder()).toMatchObject({
    status: expect.stringMatching(/^(PAID|SHIPPED|DELIVERED)$/),
    paymentId,
  });
  expect((await saga.listOrders()).orders?.map(({ id }) => id)).toEqual([
    saga.orderId,
  ]);
  expect(await saga.list()).toMatchObject([
    { id: paymentId, status: "COMPLETED" },
  ]);
});

test("saga retries after a decline and applies the successful attempt", async ({
  request,
}) => {
  const saga = await start(request, await account(request));
  const declined = await saga.pending();
  await saga.drive(declined, "fail");
  const paid = await saga.pending();
  expect(paid).not.toBe(declined);
  await saga.drive(paid, "complete");
  await expect
    .poll(saga.readStatus, poll)
    .toMatchObject({ state: "COMPLETED", paymentId: paid });
  expect(await saga.readOrder()).toMatchObject({
    status: expect.stringMatching(/^(PAID|SHIPPED|DELIVERED)$/),
    paymentId: paid,
  });
  expect(await saga.list()).toEqual(
    expect.arrayContaining([
      expect.objectContaining({ id: declined, status: "FAILED" }),
      expect.objectContaining({ id: paid, status: "COMPLETED" }),
    ]),
  );
  expect(await saga.list()).toHaveLength(2);
});

test("saga compensates when all payment attempts fail", async ({ request }) => {
  const saga = await start(request, await account(request));
  const stock = async () =>
    (
      await api(
        request,
        `${catalogURL}/v1/products/${saga.input.items[0].productId}`,
      ).then((response) => response.json())
    ).stock;
  await saga.pending();
  await expect.poll(stock, poll).toBe(10);
  for (let attempt = 0; attempt < 2; attempt++)
    await saga.drive(await saga.pending(), "fail");
  await expect.poll(saga.readStatus, poll).toMatchObject({ state: "FAILED" });
  expect(await saga.readOrder()).toMatchObject({ status: "CANCELLED" });
  await expect.poll(stock, poll).toBe(12);
  const records = await saga.list();
  expect(records).toHaveLength(2);
  expect(records.map(({ status }) => status)).toEqual(["FAILED", "FAILED"]);
});

test("saga waits for the original payment after timeout, without recharging", async ({
  request,
}) => {
  const saga = await start(request, await account(request));
  const payment = await saga.pending();
  await expect
    .poll(saga.readStatus, { ...poll, timeout: 80_000 })
    .toMatchObject({ state: "PAYMENT_RECONCILIATION" });
  expect(await saga.readOrder()).toMatchObject({ status: "PENDING" });
  expect(await saga.list()).toHaveLength(1);
  await saga.drive(payment, "complete");
  await expect.poll(saga.readStatus, poll).toMatchObject({
    state: "COMPLETED",
    paymentId: payment,
  });
  expect(await saga.list()).toHaveLength(1);
});

test("insufficient stock cancels checkout without a payment", async ({
  request,
}) => {
  const saga = await start(request, await account(request), 1);
  await expect.poll(saga.readStatus, poll).toMatchObject({
    state: "FAILED",
    error: "INSUFFICIENT_STOCK",
  });
  expect(await saga.readOrder()).toMatchObject({ status: "CANCELLED" });
  expect(await saga.list()).toHaveLength(0);
});
