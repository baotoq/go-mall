import { randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";
import { account, api, body, catalogOperator, write } from "./api";
import { catalogURL } from "./fixtures";

type Record = { id: string; name: string };
const products = `${catalogURL}/v1/products`;
const categories = `${catalogURL}/v1/categories`;

test("catalog product and category CRUD, filtering and pagination", {
  tag: "@smoke",
}, async ({ request }) => {
  const buyer = await account(request);
  const owner = await catalogOperator();
  const slug = `e2e-${randomUUID()}`;
  const category = { name: slug, slug, description: "Catalog fixture" };
  expect(
    (await api(request, categories, write("POST", category))).status(),
  ).toBe(401);
  expect(
    (await api(request, categories, write("POST", category), buyer)).status(),
  ).toBe(403);
  expect(
    (await api(request, categories, write("POST", {}), owner)).status(),
  ).toBe(400);

  const { id: categoryId } = await body<Record>(
    await api(request, categories, write("POST", category), owner),
  );
  const categoryURL = `${categories}/${categoryId}`;
  const created: string[] = [];
  try {
    expect(await body(await api(request, categoryURL))).toMatchObject(category);
    expect(
      await body(
        await api(
          request,
          categoryURL,
          write("PUT", { ...category, name: "Updated category" }),
          owner,
        ),
      ),
    ).toMatchObject({ id: categoryId, name: "Updated category" });
    const pages = await body<{ categories: Record[]; total: string }>(
      await api(request, categories, { params: { page: 1, page_size: 1 } }),
    );
    expect(pages.categories).toHaveLength(1);
    expect(Number(pages.total)).toBeGreaterThan(1);

    const product = {
      categoryId,
      name: slug,
      slug,
      stock: 12,
      priceCents: "2199",
      currency: "USD",
    };
    for (const suffix of ["first", "second"]) {
      const input = {
        ...product,
        slug: `${slug}-${suffix}`,
        name: `${slug} ${suffix}`,
      };
      const actual = await body<Record>(
        await api(request, products, write("POST", input), owner),
      );
      created.push(actual.id);
      expect(actual).toMatchObject(input);
    }
    const productURL = `${products}/${created[0]}`;
    expect(await body(await api(request, productURL))).toMatchObject({
      id: created[0],
      priceCents: "2199",
    });
    expect(
      await body(
        await api(
          request,
          productURL,
          write("PUT", { ...product, priceCents: "2499" }),
          owner,
        ),
      ),
    ).toMatchObject({ id: created[0], priceCents: "2499" });
    for (const page of [1, 2]) {
      const result = await body<{ products: Record[]; total: string }>(
        await api(request, products, {
          params: {
            category_id: categoryId,
            q: slug,
            sort: "price_asc",
            page,
            page_size: 1,
          },
        }),
      );
      expect(result.total).toBe("2");
      expect(result.products.map((entry) => entry.id)).toEqual([
        created[2 - page],
      ]);
    }
    expect(
      (await api(request, products, { params: { page_size: 101 } })).status(),
    ).toBe(400);
    for (const id of created) {
      await expect(
        await api(request, `${products}/${id}`, write("DELETE"), owner),
      ).toBeOK();
      expect((await api(request, `${products}/${id}`)).status()).toBe(404);
    }
  } finally {
    for (const id of created)
      await api(request, `${products}/${id}`, write("DELETE"), owner);
    await expect(
      await api(request, categoryURL, write("DELETE"), owner),
    ).toBeOK();
  }
  expect((await api(request, categoryURL)).status()).toBe(404);
});
