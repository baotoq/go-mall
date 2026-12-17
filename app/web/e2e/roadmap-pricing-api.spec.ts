import { randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";
import {
  account,
  api,
  body,
  catalogOrderInput,
  commerceOperator,
  write,
} from "./api";
import { orderURL } from "./fixtures";

test("a coupon quote does not write an order; only the confirmed price is persisted", async ({
  request,
}) => {
  const [buyer, operator] = await Promise.all([
    account(request),
    commerceOperator(),
  ]);
  const orders = `${orderURL}/v1/orders`;
  const promotions = `${orderURL}/v1/promotions/coupons`;
  const code = `E2E${randomUUID().replaceAll("-", "").slice(0, 20).toUpperCase()}`;
  const coupon = {
    code,
    currency: "USD",
    fixedCents: "500",
    startsAt: new Date(Date.now() - 60_000).toISOString(),
    expiresAt: new Date(Date.now() + 3_600_000).toISOString(),
    totalLimit: "1",
    perBuyerLimit: "1",
  };
  expect(
    (await api(request, promotions, write("POST", coupon), buyer)).status(),
  ).toBe(403);
  expect(
    await body(await api(request, promotions, write("POST", coupon), operator)),
  ).toMatchObject({ code });
  const input = {
    ...(await catalogOrderInput(request, buyer)),
    couponCode: code,
  };
  const create = (overrides = {}) =>
    api(request, orders, write("POST", { ...input, ...overrides }), buyer);
  const quote = await create();
  expect(quote.status()).toBe(409);
  const { reason, metadata } = await quote.json();
  expect(reason).toBe("PRICE_CONFIRMATION_REQUIRED");
  expect(metadata).toMatchObject({
    currency: "USD",
    subtotal_cents: "2500",
    discount_cents: "500",
    total_cents: "2000",
  });
  expect(metadata.coupon_quote_token).toMatch(/^[\da-f]{64}$/);
  expect(
    (await body<{ orders?: unknown[] }>(await api(request, orders, {}, buyer)))
      .orders ?? [],
  ).toEqual([]);
  const confirmation = {
    expectedTotalCents: "2000",
    couponQuoteToken: metadata.coupon_quote_token,
  };
  const order = await body<{ id: string }>(await create(confirmation));
  expect(
    await body(await api(request, `${orders}/${order.id}`, {}, buyer)),
  ).toMatchObject({
    id: order.id,
    totalCents: "2000",
    currency: "USD",
    couponCode: code,
    discountCents: "500",
  });
  const exhausted = await create({ ...confirmation, sessionId: randomUUID() });
  expect(exhausted.status()).toBe(409);
  expect(
    (await body<{ orders?: unknown[] }>(await api(request, orders, {}, buyer)))
      .orders,
  ).toHaveLength(1);
});

test("cursor pagination is gap-free, duplicate-free and scoped to the buyer", async ({
  request,
}) => {
  const [buyer, stranger] = await Promise.all([
    account(request),
    account(request),
  ]);
  const orders = `${orderURL}/v1/orders`;
  const input = await catalogOrderInput(request, buyer);
  const ids: string[] = [];
  for (let i = 0; i < 3; i++) {
    const { id } = await body<{ id: string }>(
      await api(
        request,
        orders,
        write("POST", { ...input, sessionId: randomUUID() }),
        buyer,
      ),
    );
    ids.push(id);
  }
  type Page = { orders?: { id: string }[]; nextCursor?: string };
  const read = (owner = buyer, cursor?: string) =>
    api(
      request,
      orders,
      {
        params: {
          use_cursor: true,
          page_size: 1,
          ...(cursor ? { cursor } : {}),
        },
      },
      owner,
    ).then(body<Page>);
  const first = await read();
  expect(first.nextCursor).toBeTruthy();
  const second = await read(buyer, first.nextCursor);
  expect(second.nextCursor).toBeTruthy();
  const third = await read(buyer, second.nextCursor);
  expect(
    [first, second, third]
      .flatMap((page) => page.orders ?? [])
      .map(({ id }) => id)
      .sort(),
  ).toEqual(ids.sort());
  expect(third.nextCursor ?? "").toBe("");
  expect((await read(stranger)).orders ?? []).toEqual([]);
  const foreignCursor = await api(
    request,
    orders,
    {
      params: {
        use_cursor: true,
        page_size: 1,
        cursor: first.nextCursor ?? "",
      },
    },
    stranger,
  );
  expect(foreignCursor.status()).toBe(400);
  expect(await foreignCursor.json()).toMatchObject({
    reason: "INVALID_ARGUMENT",
  });
});
