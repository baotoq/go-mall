import { randomUUID } from "node:crypto";
import { type APIRequestContext, expect, type Page } from "@playwright/test";

export const webURL = "http://localhost:3000";
export const catalogURL = "http://localhost:8001";
export const cartURL = "http://localhost:8002";
export const orderURL = "http://localhost:8004";

export async function headphones(request: APIRequestContext) {
  const response = await request.get(`${catalogURL}/v1/products`, {
    params: { q: "Wireless Headphones" },
  });
  await expect(response).toBeOK();
  const { products } = (await response.json()) as {
    products: { id: string; slug: string; name: string; priceCents: string }[];
  };
  const product = products.find(({ slug }) => slug === "wireless-headphones");
  if (!product) throw new Error("Wireless Headphones missing from the catalog");
  return product;
}

export async function createCart(request: APIRequestContext) {
  const product = await headphones(request);
  const sessionId = randomUUID();
  const response = await request.post(
    `${cartURL}/v1/carts/${sessionId}/items`,
    {
      data: {
        product_id: product.id,
        name: product.name,
        price_cents: Number(product.priceCents),
        currency: "USD",
        quantity: 1,
      },
    },
  );
  await expect(response).toBeOK();
  return sessionId;
}

export async function signIn(page: Page, request: APIRequestContext) {
  const email = `e2e-${randomUUID()}@example.com`;
  const password = "TestPass123!";
  const response = await request.post("/api/auth/register", {
    headers: { Origin: webURL },
    data: { email, password },
  });
  await expect(response).toBeOK();
  await page.goto("/signin");
  await page.getByLabel("Email").fill(email);
  await page.getByLabel("Password").fill(password);
  await page
    .locator("form")
    .getByRole("button", { name: /^sign in$/i })
    .click();
  await expect(page).toHaveURL("/");
}
