import { randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";
import { account, api, body, type Order, orderInput, write } from "./api";
import { orderURL } from "./fixtures";

const orders = `${orderURL}/v1/orders`;

test("manual order status, filters, totals and cancellation", async ({
  request,
}) => {
  const owner = await account(request);
  const input = orderInput(owner.sub);
  const orderAPI: typeof api = (request, url, options) =>
    api(request, url, options, owner);
  expect(
    (
      await orderAPI(request, orders, write("POST", { ...input, items: [] }))
    ).status(),
  ).toBe(400);
  const create = () =>
    orderAPI(request, orders, write("POST", input)).then(body<Order>);
  const order = await create();
  const url = `${orders}/${order.id}`;
  expect(await body(await orderAPI(request, url))).toMatchObject({
    id: order.id,
    userId: input.userId,
    totalCents: "2500",
    currency: "USD",
    status: "PENDING",
    items: [
      expect.objectContaining({
        productId: input.items[0].productId,
        subtotalCents: "2500",
      }),
    ],
  });
  const cancelled = await create();
  for (let index = 0; index < 2; index++) {
    expect(
      await body(
        await orderAPI(
          request,
          `${orders}/${cancelled.id}/cancel`,
          write("POST", {}),
        ),
      ),
    ).toMatchObject({ status: "CANCELLED" });
  }
  expect(
    (
      await orderAPI(request, `${url}/status`, write("POST", { status: 99 }))
    ).status(),
  ).toBe(400);
  expect(
    await body(
      await orderAPI(
        request,
        `${url}/status`,
        write("POST", { status: "PAID" }),
      ),
    ),
  ).toMatchObject({ status: "PAID" });
  expect(
    (await orderAPI(request, `${url}/cancel`, write("POST", {}))).ok(),
  ).toBe(false);
  for (const status of ["SHIPPED", "DELIVERED"]) {
    expect(
      await body(
        await orderAPI(request, `${url}/status`, write("POST", { status })),
      ),
    ).toMatchObject({ status });
  }
  const list = (page: number) =>
    orderAPI(request, orders, {
      params: {
        user_id: input.userId,
        status: "CANCELLED",
        page,
        page_size: 1,
      },
    }).then(body<{ orders?: Order[]; total: number }>);
  expect(await list(1)).toMatchObject({
    total: 1,
    orders: [expect.objectContaining({ id: cancelled.id })],
  });
  expect((await list(2)).orders ?? []).toEqual([]);
  expect((await orderAPI(request, `${orders}/${randomUUID()}`)).status()).toBe(
    404,
  );
});

test("checkout is unavailable in the default profile", async ({ request }) => {
  const owner = await account(request);
  expect(
    (
      await api(
        request,
        `${orders}/checkout`,
        write("POST", {
          ...orderInput(),
          idempotencyKey: randomUUID(),
        }),
        owner,
      )
    ).status(),
  ).toBe(501);
});

test("Order HTTP confines reads and mutations to the authenticated owner", {
  tag: "@smoke",
}, async ({ request }) => {
  const [owner, other] = await Promise.all([
    account(request),
    account(request),
  ]);
  const input = orderInput(other.sub);
  expect((await api(request, orders, write("POST", input))).status()).toBe(401);
  const order = await body<Order>(
    await api(request, orders, write("POST", input), owner),
  );
  expect(order.userId).toBe(owner.sub);

  const url = `${orders}/${order.id}`;
  const crossAccount = await Promise.all([
    api(request, url, {}, other),
    api(request, `${url}/cancel`, write("POST", {}), other),
    api(request, `${url}/status`, write("POST", { status: "PAID" }), other),
  ]);
  expect(crossAccount.map((response) => response.status())).toEqual([
    404, 404, 404,
  ]);
  expect(
    await body(
      await api(request, orders, { params: { user_id: owner.sub } }, other),
    ),
  ).toMatchObject({ total: 0 });
  expect(await body(await api(request, url, {}, owner))).toMatchObject({
    status: "PENDING",
  });
});
