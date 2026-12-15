import { expect, test } from "@playwright/test";

import { headphones, signIn } from "./fixtures";

test.describe("Checkout flow (signed-in)", () => {
  test("happy path: register → sign in → add to cart → checkout → success", async ({
    page,
    request,
  }) => {
    await signIn(page, request);
    const product = await headphones(request);

    // 4. Add to cart from the product detail page
    await page.goto(`/products/${product.id}`);
    await page.getByRole("button", { name: /add to cart/i }).click();
    await expect(page.locator("header").getByText(/cart\s*1/i)).toBeVisible();

    // 5. Cart → Checkout
    await page.goto("/cart");
    await page.getByRole("link", { name: /^checkout$/i }).click();
    await expect(page).toHaveURL("/checkout");

    // 6. Fill checkout form. Email is pre-filled from session.
    await page.getByLabel("Name").fill("Test User");
    await page.getByLabel("Address Line 1").fill("123 Main St");
    await page.getByLabel("City").fill("Springfield");
    await page.getByLabel("State").fill("IL");
    await page.getByLabel("Postal Code").fill("62701");
    await page.getByLabel("Country").fill("US");
    await page.getByLabel("Card Number").fill("4242 4242 4242 4242");
    await page.getByLabel("Expiry (MM/YY)").fill("12/30");
    await page.getByLabel("CVC").fill("123");

    // 7. Place order → success page with id
    await page.getByRole("button", { name: /place order/i }).click();
    await expect(page).toHaveURL(/\/checkout\/success\?id=/);
    await expect(
      page.getByRole("heading", { name: "Order placed!" }),
    ).toBeVisible();
  });
});
