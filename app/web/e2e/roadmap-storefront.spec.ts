import { expect, test } from "@playwright/test";
import { headphones, signIn } from "./fixtures";

test.describe.configure({ timeout: 90_000 });

test("storefront saves an address and the wishlist survives navigation and reload", async ({
  page,
  request,
}) => {
  const product = await headphones(request);
  await signIn(page, request);
  await page.goto("/account");
  await expect(page.getByRole("heading", { name: "My account" })).toBeVisible();
  await page.getByLabel("Display name").fill("Roadmap E2E");
  await page.getByLabel(/Locale/).fill("vi-VN");
  await page.getByLabel("Preferred display currency").selectOption("EUR");
  await page.getByRole("button", { name: "Save profile" }).click();
  await expect(page.getByText("Saved", { exact: true })).toBeVisible();
  await page.getByLabel("Recipient").fill("Roadmap E2E");
  await page.getByLabel("Street address").fill("Fixture Street 1");
  await page.getByLabel("City").fill("Fixture City");
  await page.getByLabel(/Country code/).fill("VN");
  await page.getByRole("button", { name: "Add address" }).click();
  await expect(page.getByText(/Fixture Street 1, Fixture City/)).toBeVisible();

  await page.reload();
  await expect(page.getByLabel("Preferred display currency")).toHaveValue(
    "EUR",
  );
  await expect(page.getByText(/Fixture Street 1, Fixture City/)).toBeVisible();

  await page.goto(`/products/${product.id}`);
  const save = page.getByRole("button", { name: "Save to wishlist" });
  await save.click();
  await expect(save).toHaveAttribute("aria-pressed", "true");
  await page.goto("/wishlist");
  await expect(
    page.getByRole("link", { name: product.name, exact: true }),
  ).toBeVisible();
  await page.reload();
  await expect(
    page.getByRole("link", { name: product.name, exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Remove", exact: true }).click();
  await expect(page.getByText("No products saved yet.")).toBeVisible();
});

test("customer sees no operator actions or private reports", async ({
  page,
  request,
}) => {
  await signIn(page, request);
  await page.goto("/admin");
  await expect(page.getByText(/authorized operator account/)).toBeVisible();
  await expect(page.getByRole("link", { name: "Sales reports" })).toHaveCount(
    0,
  );
});
