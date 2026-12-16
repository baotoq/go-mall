import { randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";
import { headphones } from "./fixtures";

test.describe("Products page", () => {
  test("shows all products by default", async ({ page }) => {
    await page.goto("/products");
    await expect(page.getByText("15 products")).toBeVisible();
  });

  test("filters by electronics category", async ({ page }) => {
    await page.goto("/products");
    await page.getByRole("link", { name: "Electronics" }).click();
    await expect(page.getByText("4 products")).toBeVisible();
  });

  test("shows zero products for an empty category filter", async ({ page }) => {
    await page.goto(`/products?category=${randomUUID()}`);
    await expect(page.getByText("0 products", { exact: true })).toBeVisible();
    await expect(
      page.getByRole("link", { name: "All Products" }),
    ).toBeVisible();
  });

  test("category sidebar links work", async ({ page }) => {
    await page.goto("/products");
    await page.getByRole("link", { name: /clothing/i }).click();
    await expect(page).toHaveURL(/\/products\?category=[\w-]+$/);
    await expect(
      page.getByRole("link", { name: "Classic White Tee" }),
    ).toBeVisible();
    await expect(page.getByText("4 products")).toBeVisible();
  });

  test("all products link resets filter", async ({ page }) => {
    await page.goto("/products");
    await page.getByRole("link", { name: "Books" }).click();
    await expect(page.getByText("3 products")).toBeVisible();
    await page.getByRole("link", { name: "All Products" }).click();
    await expect(page).toHaveURL("/products");
    await expect(page.getByText("15 products")).toBeVisible();
  });

  test("product card links to detail page", async ({ page, request }) => {
    const product = await headphones(request);
    await page.goto("/products");
    await page
      .getByRole("link", { name: "Wireless Headphones" })
      .first()
      .click();
    await expect(page).toHaveURL(`/products/${product.id}`);
  });
});
