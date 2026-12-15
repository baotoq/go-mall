import { expect, test } from "@playwright/test";
import { headphones, signIn } from "./fixtures";

test.describe("Cart page", () => {
  test.beforeEach(async ({ page, request }) => {
    await signIn(page, request);
  });

  test("shows empty state when no items", async ({ page }) => {
    await page.goto("/cart");
    await expect(page.getByText("Your cart is empty")).toBeVisible();
    await expect(
      page.getByRole("link", { name: /browse products/i }),
    ).toBeVisible();
  });

  test("shows items added from product page", async ({ page, request }) => {
    const product = await headphones(request);
    await page.goto(`/products/${product.id}`);
    await page.getByRole("button", { name: /add to cart/i }).click();
    await page.getByRole("link", { name: /cart/i }).click();
    await expect(page).toHaveURL("/cart");
    await expect(page.getByText("Wireless Headphones")).toBeVisible();
    await expect(page.getByText("$99.99").first()).toBeVisible();
  });

  test("order summary shows correct total", async ({ page, request }) => {
    const product = await headphones(request);
    await page.goto(`/products/${product.id}`);
    await page.getByRole("button", { name: /add to cart/i }).click();
    await page.getByRole("link", { name: /cart/i }).click();
    await expect(page).toHaveURL("/cart");
    await expect(page.getByText("Order Summary")).toBeVisible();
    await expect(page.getByText("Free")).toBeVisible();
  });

  test("remove item clears cart", async ({ page, request }) => {
    const product = await headphones(request);
    await page.goto(`/products/${product.id}`);
    await page.getByRole("button", { name: /add to cart/i }).click();
    await page.getByRole("link", { name: /cart/i }).click();
    await expect(page).toHaveURL("/cart");
    await page.getByTestId("remove-item").click();
    await expect(page.getByText("Your cart is empty")).toBeVisible();
  });
});
