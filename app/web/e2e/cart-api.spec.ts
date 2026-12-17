import { randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";
import { account, api, body, write } from "./api";
import { cartURL, headphones } from "./fixtures";

test.use({ trace: "off" });

test("cart writes persist independently per session", {
  tag: "@smoke",
}, async ({ request }) => {
  const shopper = await account(request);
  const other = await account(request);
  const sessionId = randomUUID();
  const cart = `${cartURL}/v1/carts/${sessionId}`;
  const product = await headphones(request);
  const input = {
    productId: product.id,
    name: product.name,
    priceCents: product.priceCents,
    currency: "USD",
    quantity: 2,
  };
  const line = `${cart}/items/${product.id}`;
  const read = () =>
    api(request, cart, {}, shopper).then(
      body<{ sessionId: string; items?: object[]; totalCents?: string }>,
    );
  expect((await api(request, cart)).status()).toBe(401);
  expect(
    (await api(request, `${cart}/items`, write("POST", input))).status(),
  ).toBe(401);
  expect((await read()).items ?? []).toEqual([]);
  expect(
    (
      await api(
        request,
        `${cart}/items`,
        write("POST", { ...input, quantity: 0 }),
        shopper,
      )
    ).status(),
  ).toBe(400);
  await expect(
    await api(request, `${cart}/items`, write("POST", input), shopper),
  ).toBeOK();
  const otherCart = await body<{ items?: object[] }>(
    await api(request, cart, {}, other),
  );
  expect(otherCart.items ?? []).toEqual([]);
  await expect(await api(request, cart, write("DELETE"), other)).toBeOK();
  expect(await read()).toMatchObject({
    sessionId,
    totalCents: String(Number(product.priceCents) * 2),
    items: [expect.objectContaining(input)],
  });
  await expect(
    await api(request, line, write("PUT", { quantity: 3 }), shopper),
  ).toBeOK();
  expect(await read()).toMatchObject({
    totalCents: String(Number(product.priceCents) * 3),
  });
  const independent = await body<{ items?: object[] }>(
    await api(request, `${cartURL}/v1/carts/${randomUUID()}`, {}, shopper),
  );
  expect(independent.items ?? []).toEqual([]);
  await expect(await api(request, line, write("DELETE"), shopper)).toBeOK();
  expect((await read()).items ?? []).toEqual([]);
  await expect(
    await api(request, `${cart}/items`, write("POST", input), shopper),
  ).toBeOK();
  await expect(await api(request, cart, write("DELETE"), shopper)).toBeOK();
  expect((await read()).items ?? []).toEqual([]);
});
