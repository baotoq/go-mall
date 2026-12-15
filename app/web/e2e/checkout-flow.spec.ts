import { expect, test } from "@playwright/test";
import { PROTOBUF_JSON } from "../src/lib/kratos";

import { headphones, orderURL, signIn } from "./fixtures";

test.describe("Checkout flow (signed-in)", () => {
  test("happy path: register → sign in → add to cart → checkout → success", async ({
    page,
    request,
  }) => {
    await signIn(page, request);
    const product = await headphones(request);

    // Add to cart from the product detail page
    await page.goto(`/products/${product.id}`);
    await page.getByRole("button", { name: /add to cart/i }).click();
    await expect(page.locator("header").getByText(/cart\s*1/i)).toBeVisible();

    // Open checkout
    await page.goto("/cart");
    await page.getByRole("link", { name: /^checkout$/i }).click();
    await expect(page).toHaveURL("/checkout");

    await page.getByRole("button", { name: /place order/i }).click();
    await expect(page).toHaveURL(/\/checkout\/success\?id=/);
    await expect(
      page.getByRole("heading", { name: "Order placed!" }),
    ).toBeVisible();
    const orderId = new URL(page.url()).searchParams.get("id");
    expect(orderId).toBeTruthy();
    const response = await request.get(`${orderURL}/v1/orders/${orderId}`, {
      headers: { Accept: PROTOBUF_JSON },
    });
    await expect(response).toBeOK();
    expect(await response.json()).toMatchObject({
      id: orderId,
      items: [expect.objectContaining({ productId: product.id, quantity: 1 })],
    });
    await page.reload();
    await expect(page.getByText(`Order #${orderId}`)).toBeVisible();
  });
});
