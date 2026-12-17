import { expect, test } from "@playwright/test";
import { account, api, body, catalogOrderInput, write } from "./api";
import { orderURL } from "./fixtures";

test("nonzero fees and FX require confirmation; an expired rate fails closed", async ({
  request,
}) => {
  const buyer = await account(request);
  const input = {
    ...(await catalogOrderInput(request, buyer)),
    displayLocale: "vi-VN",
  };
  const orders = `${orderURL}/v1/orders`;
  const create = (price: object) =>
    api(request, orders, write("POST", { ...input, ...price }), buyer);
  const expired = await create({ displayCurrency: "JPY" });
  expect(expired.status()).toBe(409);
  expect(await expired.json()).toMatchObject({ reason: "FX_UNAVAILABLE" });
  const unconfirmed = await create({ displayCurrency: "EUR" });
  expect(unconfirmed.status()).toBe(409);
  const { reason, metadata } = await unconfirmed.json();
  expect(reason).toBe("PRICE_CONFIRMATION_REQUIRED");
  expect(metadata).toMatchObject({
    currency: "USD",
    subtotal_cents: "2500",
    tax_cents: "250",
    shipping_cents: "400",
    total_cents: "3150",
    fx_display_currency: "EUR",
    fx_display_minor_units: "2363",
  });
  expect(
    (await body<{ orders?: unknown[] }>(await api(request, orders, {}, buyer)))
      .orders ?? [],
  ).toEqual([]);
  const order = await body<{ id: string }>(
    await create({
      displayCurrency: "EUR",
      expectedTotalCents: "3150",
      fxQuoteToken: metadata.fx_quote_token,
    }),
  );
  expect(
    await body(await api(request, `${orders}/${order.id}`, {}, buyer)),
  ).toMatchObject({
    totalCents: "3150",
    currency: "USD",
    displayLocale: "vi-VN",
    fxQuote: {
      baseMinorUnits: "3150",
      baseCurrency: "USD",
      displayCurrency: "EUR",
      displayMinorUnits: "2363",
    },
  });
});
