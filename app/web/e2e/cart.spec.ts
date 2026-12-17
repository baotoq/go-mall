import { expect, test } from "@playwright/test";
import { headphones, signIn } from "./fixtures";

test.use({ trace: "off" });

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
    await page.getByRole("button", { name: "+", exact: true }).click();
    await expect(
      page.getByRole("heading", { name: "Cart (2 items)" }),
    ).toBeVisible();
    await page.reload();
    await expect(
      page.getByRole("heading", { name: "Cart (2 items)" }),
    ).toBeVisible();
    const total = `$${((Number(product.priceCents) * 2) / 100).toFixed(2)}`;
    await expect(
      page.getByText("Total", { exact: true }).locator(".."),
    ).toContainText(total);
  });

  test("adding the same product twice persists in only that browser session", async ({
    page,
    request,
    browser,
  }) => {
    const product = await headphones(request);
    await page.goto(`/products/${product.id}`);
    const add = page.getByRole("button", { name: /^add to cart$/i });
    await add.click();
    await expect(page.locator("header").getByText(/cart\s*1/i)).toBeVisible();
    await add.click();
    await expect(page.locator("header").getByText(/cart\s*2/i)).toBeVisible();
    await page.goto("/cart");
    await expect(
      page.getByRole("heading", { name: "Cart (2 items)" }),
    ).toBeVisible();
    const other = await browser.newContext();
    try {
      const otherPage = await other.newPage();
      await signIn(otherPage, request);
      await otherPage.goto("/cart");
      await expect(
        otherPage.getByRole("heading", { name: "Your cart is empty" }),
      ).toBeVisible();
    } finally {
      await other.close();
    }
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

test("guests can edit a tab-local cart but need an account cart for checkout", async ({
  page,
  request,
}) => {
  const product = await headphones(request);
  await page.goto(`/products/${product.id}`);
  await page.getByRole("button", { name: /add to cart/i }).click();
  await page.getByRole("link", { name: /cart/i }).click();
  await expect(page).toHaveURL("/guest-cart");
  await page.getByRole("button", { name: "+", exact: true }).click();
  await page.reload();
  await expect(
    page.getByRole("heading", { name: "Guest cart (2 items)" }),
  ).toBeVisible();
  await expect(page.getByText(/this cart stays in this tab/i)).toBeVisible();
  await expect(page.locator('a[href^="/signin?callbackUrl="]')).toBeVisible();
});
