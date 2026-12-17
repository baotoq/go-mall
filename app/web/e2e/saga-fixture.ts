import { randomUUID } from "node:crypto";
import { type APIRequestContext, expect } from "@playwright/test";
import {
  type Account,
  api,
  body,
  catalogOrderInput,
  internalToken,
  type Order,
  orderInput,
  type Payment,
  paymentURL,
  write,
} from "./api";
import { orderURL } from "./fixtures";

const orders = `${orderURL}/v1/orders`;
const payments = `${paymentURL}/v1/payments`;
export const poll = { timeout: 45_000, intervals: [100, 250, 500, 1_000] };
type Checkout = { checkoutId: string; orderId?: string };
type Status = {
  state: string;
  orderId: string;
  paymentId?: string;
  error?: string;
};

export async function start(
  request: APIRequestContext,
  owner: Account,
  stock = 12,
  options: {
    secondProduct?: boolean;
    items?: Awaited<ReturnType<typeof catalogOrderInput>>["items"];
  } = {},
) {
  const input = {
    ...(options.items
      ? { ...orderInput(owner.sub), items: options.items }
      : await catalogOrderInput(request, owner, stock)),
    idempotencyKey: randomUUID(),
  };
  if (options.secondProduct) {
    const second = await catalogOrderInput(request, owner, stock);
    input.items.push({ ...second.items[0], quantity: 1 });
  }
  const expectedPayment = input.items
    .reduce((total, line) => total + Number(line.priceCents) * line.quantity, 0)
    .toString();
  const schedule = () =>
    api(request, `${orders}/checkout`, write("POST", input), owner).then(
      body<Checkout>,
    );
  const { checkoutId } = await schedule();
  const listOrders = () =>
    api(request, orders, {}, owner).then(body<{ orders?: Order[] }>);
  await expect
    .poll(async () => (await listOrders()).orders?.length ?? 0, {
      ...poll,
      message: `Order for ${checkoutId}`,
    })
    .toBe(1);
  const orderId = (await listOrders()).orders?.[0]?.id;
  if (!orderId) throw new Error(`No order for ${checkoutId}`);
  const list = async () =>
    (
      await body<{ payments?: Payment[] }>(
        await api(request, payments, { params: { order_id: orderId } }, owner),
      )
    ).payments ?? [];

  async function pending() {
    const current = async () =>
      (await list()).find((payment) => payment.status === "PENDING");
    await expect
      .poll(async () => (await current())?.id, {
        ...poll,
        message: `Payment for ${checkoutId}/${orderId}`,
      })
      .toBeTruthy();
    const payment = await current();
    if (!payment) throw new Error(`No pending payment for ${orderId}`);
    expect(payment).toMatchObject({
      orderId,
      userId: owner.sub,
      amountCents: expectedPayment,
      currency: "USD",
    });
    return payment.id;
  }

  async function drive(paymentId: string, outcome: "complete" | "fail") {
    await body(
      await api(
        request,
        `${payments}/${paymentId}/${outcome}`,
        {
          ...write(
            "POST",
            outcome === "fail" ? { reasonCode: "declined" } : {},
          ),
          headers: { "X-Internal-Token": internalToken() },
        },
        owner,
      ),
    );
  }

  const readOrder = () =>
    api(request, `${orders}/${orderId}`, {}, owner).then(body<Order>);
  const statusResponse = () =>
    api(request, `${orders}/checkout/${checkoutId}`, {}, owner);
  const readStatus = () => statusResponse().then(body<Status>);
  return {
    input,
    schedule,
    listOrders,
    list,
    pending,
    drive,
    readOrder,
    readStatus,
    statusResponse,
    checkoutId,
    orderId,
  };
}
