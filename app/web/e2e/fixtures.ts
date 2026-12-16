import { randomUUID } from "node:crypto";
import { type APIRequestContext, expect, type Page } from "@playwright/test";
import { PROTOBUF_JSON } from "../src/lib/kratos";

export function localURL(port: number) {
  return `http://localhost:${port + Number(process.env.GOMALL_E2E_PORT_OFFSET ?? 0)}`;
}

export const webURL = process.env.GOMALL_E2E_WEB_URL ?? localURL(3000);
export const catalogURL = process.env.GOMALL_E2E_CATALOG_URL ?? localURL(8001);
export const cartURL = process.env.GOMALL_E2E_CART_URL ?? localURL(8002);
export const orderURL = process.env.GOMALL_E2E_ORDER_URL ?? localURL(8004);

export async function headphones(request: APIRequestContext) {
  const response = await request.get(`${catalogURL}/v1/products`, {
    headers: { Accept: PROTOBUF_JSON },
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
