import { randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";
import {
  account,
  api,
  body,
  internalToken,
  type Payment,
  paymentURL,
  write,
} from "./api";

const payments = `${paymentURL}/v1/payments`;

test("ledger ownership and payment lifecycle", { tag: "@smoke" }, async ({
  request,
}) => {
  const owner = await account(request);
  const other = await account(request);
  const orderId = randomUUID();
  const input = {
    orderId,
    userId: other.sub,
    amountCents: "2500",
    currency: "USD",
    provider: "test",
  };
  expect((await api(request, payments, write("POST", input))).status()).toBe(
    401,
  );
  expect(
    (
      await api(request, payments, write("POST", input), {
        ...owner,
        token: "invalid",
      })
    ).status(),
  ).toBe(401);
  const create = () =>
    api(request, payments, write("POST", input), owner).then(body<Payment>);
  const payment = await create();
  const failed = await create();
  const url = `${payments}/${payment.id}`;
  expect(payment).toMatchObject({
    ...input,
    userId: owner.sub,
    status: "PENDING",
  });
  expect(await body(await api(request, url, {}, owner))).toMatchObject({
    id: payment.id,
    orderId,
    userId: owner.sub,
    amountCents: "2500",
    status: "PENDING",
  });
  expect((await api(request, url, {}, other)).status()).toBe(403);
  expect(
    (await api(request, `${url}/refund`, write("POST", {}), other)).status(),
  ).toBe(403);
  expect(
    (
      await api(request, payments, { params: { user_id: owner.sub } }, other)
    ).status(),
  ).toBe(403);
  const otherList = await body<{ payments?: Payment[] }>(
    await api(request, payments, { params: { order_id: orderId } }, other),
  );
  expect(otherList.payments ?? []).toEqual([]);
  const list = await body<{ payments: Payment[]; total: number }>(
    await api(
      request,
      payments,
      { params: { order_id: orderId, user_id: owner.sub, page_size: 1 } },
      owner,
    ),
  );
  expect(list.total).toBe(2);
  expect(list.payments).toHaveLength(1);

  expect(
    (await api(request, `${url}/complete`, write("POST", {}), owner)).status(),
  ).toBe(401);
  expect(
    (await api(request, `${url}/refund`, write("POST", {}), owner)).ok(),
  ).toBe(false);
  const driver = (id: string, action: "complete" | "fail") =>
    api(
      request,
      `${payments}/${id}/${action}`,
      {
        ...write("POST", action === "fail" ? { reasonCode: "declined" } : {}),
        headers: { "X-Internal-Token": internalToken() },
      },
      owner,
    );
  expect(await body(await driver(payment.id, "complete"))).toMatchObject({
    status: "COMPLETED",
  });
  expect((await driver(payment.id, "complete")).ok()).toBe(false);
  expect(
    await body(await api(request, `${url}/refund`, write("POST", {}), owner)),
  ).toMatchObject({ status: "REFUNDED" });
  expect(
    (await api(request, `${url}/refund`, write("POST", {}), owner)).ok(),
  ).toBe(false);
  expect(await body(await driver(failed.id, "fail"))).toMatchObject({
    status: "FAILED",
  });
  expect((await driver(failed.id, "complete")).ok()).toBe(false);
  const competing = await create();
  const responses = await Promise.all([
    driver(competing.id, "complete"),
    driver(competing.id, "fail"),
  ]);
  expect(responses.map((response) => response.status()).sort()).toEqual([
    200, 400,
  ]);
  const winner = await body<Payment>(
    await api(request, `${payments}/${competing.id}`, {}, owner),
  );
  expect(["COMPLETED", "FAILED"]).toContain(winner.status);
  expect(await body(await api(request, url, {}, owner))).toMatchObject({
    status: "REFUNDED",
  });
});
