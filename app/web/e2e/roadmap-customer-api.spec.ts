import { randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";
import { account, api, body, catalogOperator, write } from "./api";
import { catalogURL, headphones, localURL } from "./fixtures";

test("profile locale and currency persist; saved addresses are private", async ({
  request,
}) => {
  const [owner, stranger] = await Promise.all([
    account(request),
    account(request),
  ]);
  const me = `${localURL(8005)}/v1/me`;
  const addresses = `${me}/addresses`;
  const profile = {
    displayName: "E2E Buyer",
    locale: "vi-VN",
    displayCurrency: "EUR",
  };
  expect((await api(request, me)).status()).toBe(401);
  await expect(await api(request, me, write("PUT", profile), owner)).toBeOK();
  expect(await body(await api(request, me, {}, owner))).toMatchObject(profile);
  expect(await body(await api(request, me, {}, stranger))).not.toMatchObject(
    profile,
  );

  const address = {
    recipient: "E2E Buyer",
    line1: "Test street 1",
    city: "Test city",
    country: "VN",
  };
  const create = await api(request, addresses, write("POST", address), owner);
  expect(create.status()).toBe(201);
  const { id } = await body<{ id: string }>(create);
  expect(await body(await api(request, addresses, {}, owner))).toEqual({
    addresses: [expect.objectContaining({ ...address, id })],
  });
  expect(await body(await api(request, addresses, {}, stranger))).toEqual({
    addresses: [],
  });
  expect(
    (
      await api(request, `${addresses}/${id}`, write("DELETE"), stranger)
    ).status(),
  ).toBe(404);
  const updated = { ...address, city: "Updated fixture city" };
  await expect(
    await api(request, `${addresses}/${id}`, write("PUT", updated), owner),
  ).toBeOK();
  expect(await body(await api(request, addresses, {}, owner))).toMatchObject({
    addresses: [{ id, ...updated }],
  });
  expect(
    (await api(request, `${addresses}/${id}`, write("DELETE"), owner)).status(),
  ).toBe(204);
  expect(await body(await api(request, addresses, {}, owner))).toEqual({
    addresses: [],
  });
});

test("PostgreSQL search and gateway match on paging, filtering and suggestions", async ({
  request,
}) => {
  const operator = await catalogOperator();
  const key = `fixture-${randomUUID()}`;
  const ids: string[] = [];
  for (const amount of [1100, 2000, 3100]) {
    const { id } = await body<{ id: string }>(
      await api(
        request,
        `${catalogURL}/v1/products`,
        write("POST", {
          name: `${key} ${amount}`,
          slug: `${key}-${amount}`,
          priceCents: String(amount),
          stock: 8,
          currency: "USD",
        }),
        operator,
      ),
    );
    ids.push(id);
  }
  const params = {
    q: key,
    min_price: 1000,
    max_price: 2500,
    sort: "price_desc",
    page: 2,
    page_size: 1,
  };
  const direct = `${catalogURL}/v1/search`;
  const gateway = `${localURL(8017)}/v1/search`;
  const found = await body(await api(request, direct, { params }));
  expect(found).toMatchObject({
    total: 2,
    products: [{ id: ids[0], priceCents: 1100 }],
  });
  expect(await body(await api(request, gateway, { params }))).toEqual(found);
  expect(
    await body(
      await api(request, `${gateway}/suggest`, { params: { q: key } }),
    ),
  ).toMatchObject({
    suggestions: expect.arrayContaining(
      [1100, 2000, 3100].map((amount) => `${key} ${amount}`),
    ),
  });
  expect(
    (
      await api(request, direct, { params: { min_price: 10, max_price: 1 } })
    ).status(),
  ).toBe(400);
  expect((await api(request, `${localURL(8017)}/v1/me`)).status()).toBe(401);
});

test("wishlist writes are idempotent and scoped to the customer", async ({
  request,
}) => {
  const [owner, stranger, product] = await Promise.all([
    account(request),
    account(request),
    headphones(request),
  ]);
  const list = `${localURL(8014)}/v1/wishlist`;
  const item = `${list}/${product.id}`;
  expect((await api(request, list)).status()).toBe(401);
  for (const response of await Promise.all(
    [1, 2].map(() => api(request, item, write("PUT"), owner)),
  )) {
    expect(response.status()).toBe(204);
  }
  expect(await body(await api(request, list, {}, owner))).toEqual({
    items: [{ product_id: product.id }],
  });
  expect(await body(await api(request, item, {}, stranger))).toEqual({
    saved: false,
  });
  expect((await api(request, item, write("DELETE"), stranger)).status()).toBe(
    204,
  );
  expect(await body(await api(request, item, {}, owner))).toEqual({
    saved: true,
  });
  expect((await api(request, item, write("DELETE"), owner)).status()).toBe(204);
  expect(await body(await api(request, list, {}, owner))).toEqual({
    items: [],
  });
});

test("stock adjustment is operator-only and repeats once under the same ID", async ({
  request,
}) => {
  const buyer = await account(request);
  const operator = await catalogOperator();
  const slug = `stock-fixture-${randomUUID()}`;
  const { id } = await body<{ id: string }>(
    await api(
      request,
      `${catalogURL}/v1/products`,
      write("POST", {
        name: slug,
        slug,
        priceCents: "1250",
        stock: 9,
        currency: "USD",
      }),
      operator,
    ),
  );
  const product = `${catalogURL}/v1/products/${id}`;
  for (let read = 0; read < 2; read++) {
    expect(await body(await api(request, product))).toMatchObject({ stock: 9 });
  }
  const endpoint = `${catalogURL}/v1/admin/products/${id}/stock-adjustments`;
  const adjustment = { operation_id: randomUUID(), delta: -3 };
  expect(
    (await api(request, endpoint, write("POST", adjustment), buyer)).status(),
  ).toBe(403);
  const results = await Promise.all(
    [1, 2].map(() =>
      api(request, endpoint, write("POST", adjustment), operator).then(body),
    ),
  );
  for (const result of results)
    expect(result).toMatchObject({
      operation_id: adjustment.operation_id,
      stock: 6,
    });
  expect(
    await body(await api(request, `${catalogURL}/v1/products/${id}`)),
  ).toMatchObject({ stock: 6 });
  const scrape = await request.get(`${localURL(20001)}/metrics`);
  await expect(scrape).toBeOK();
  expect(await scrape.text()).toMatch(
    /gomall_rpc_requests_total\{[^\n]*AdjustAvailableStock[^\n]*\}\s+[1-9]\d*/,
  );
});
