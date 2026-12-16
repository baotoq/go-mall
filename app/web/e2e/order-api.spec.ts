import { randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";
import { api, body, type Order, orderInput, write } from "./api";
import { orderURL } from "./fixtures";

const orders = `${orderURL}/v1/orders`;

test("manual order status, filters, totals and cancellation", async ({
  request,
}) => {
  const input = orderInput();
  expect(
    (
      await api(request, orders, write("POST", { ...input, items: [] }))
    ).status(),
  ).toBe(400);
  const create = () =>
    api(request, orders, write("POST", input)).then(body<Order>);
  const order = await create();
  const url = `${orders}/${order.id}`;
  expect(await body(await api(request, url))).toMatchObject({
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
        await api(
          request,
          `${orders}/${cancelled.id}/cancel`,
          write("POST", {}),
        ),
      ),
    ).toMatchObject({ status: "CANCELLED" });
  }
  expect(
    (
      await api(request, `${url}/status`, write("POST", { status: 99 }))
    ).status(),
  ).toBe(400);
  expect(
    await body(
      await api(request, `${url}/status`, write("POST", { status: "PAID" })),
    ),
  ).toMatchObject({ status: "PAID" });
  expect((await api(request, `${url}/cancel`, write("POST", {}))).ok()).toBe(
    false,
  );
  for (const status of ["SHIPPED", "DELIVERED"]) {
    expect(
      await body(
        await api(request, `${url}/status`, write("POST", { status })),
      ),
    ).toMatchObject({ status });
  }
  const list = (page: number) =>
    api(request, orders, {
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
  expect((await api(request, `${orders}/${randomUUID()}`)).status()).toBe(404);
});

test("checkout is unavailable in the default profile", async ({ request }) => {
  expect(
    (
      await api(
        request,
        `${orders}/checkout`,
        write("POST", {
          ...orderInput(),
          idempotencyKey: randomUUID(),
        }),
      )
    ).status(),
  ).toBe(501);
});
