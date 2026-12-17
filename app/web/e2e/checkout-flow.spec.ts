import { randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";
import { PROTOBUF_JSON } from "../src/lib/kratos";

import {
  api,
  body,
  internalToken,
  type Payment,
  paymentURL,
  write,
} from "./api";
import { cartURL, headphones, orderURL, signIn } from "./fixtures";
import { poll } from "./saga-fixture";

test.use({ trace: "off" });
test.describe.configure({ timeout: 90_000 });

test.describe("Checkout flow (signed-in)", () => {
  test("happy path: register → sign in → add to cart → checkout → success", {
    tag: "@smoke",
  }, async ({ page, request, browser }) => {
    await signIn(page, request);
    const product = await headphones(request);

    // Add to cart from the product detail page
    await page.goto(`/products/${product.id}`);
    await page.getByRole("button", { name: /add to cart/i }).click();
    await expect(page.locator("header").getByText(/cart\s*1/i)).toBeVisible();
    const sessionId = await page.evaluate(() =>
      localStorage.getItem("cart_session_id"),
    );
    const session = await page.request.get("/api/auth/session");
    const { user, access_token: token } = await session.json();

    // Open checkout
    await page.goto("/cart");
    await page.getByRole("link", { name: /^checkout$/i }).click();
    await expect(page).toHaveURL("/checkout");

    await page.getByRole("button", { name: /place order/i }).click();
    const owner = { sub: user.id, token };
    const pending = async () =>
      (
        await body<{ payments?: Payment[] }>(
          await api(request, `${paymentURL}/v1/payments`, {}, owner),
        )
      ).payments ?? [];
    await expect.poll(pending, poll).toMatchObject([{ status: "PENDING" }]);
    const [payment] = await pending();
    await expect(page.getByText(/Waiting for stock and payment/)).toBeVisible();
    await page.reload();
    await expect(page.getByText(/Waiting for stock and payment/)).toBeVisible();
    const before = await body<{ items: unknown[] }>(
      await api(request, `${cartURL}/v1/carts/${sessionId}`, {}, owner),
    );
    expect(before.items).toHaveLength(1);
    await expect(
      await api(
        request,
        `${paymentURL}/v1/payments/${payment.id}/complete`,
        {
          ...write("POST", {}),
          headers: { "X-Internal-Token": internalToken() },
        },
        owner,
      ),
    ).toBeOK();
    await expect(page).toHaveURL(/\/checkout\/success\?id=/, {
      timeout: 45000,
    });
    await expect(
      page.getByRole("heading", { name: "Order placed!" }),
    ).toBeVisible();
    const orderId = new URL(page.url()).searchParams.get("id");
    expect(orderId).toBeTruthy();
    const response = await request.get(`${orderURL}/v1/orders/${orderId}`, {
      headers: { Accept: PROTOBUF_JSON, Authorization: `Bearer ${token}` },
    });
    await expect(response).toBeOK();
    expect(await response.json()).toMatchObject({
      id: orderId,
      status: expect.stringMatching(/^(PAID|SHIPPED|DELIVERED)$/),
      paymentId: payment.id,
      userId: user.id,
      currency: "USD",
      totalCents: product.priceCents,
      sessionId,
      items: [expect.objectContaining({ productId: product.id, quantity: 1 })],
    });
    await page.reload();
    await expect(page.getByText(`Order #${orderId}`)).toBeVisible();
    await page.goto("/cart");
    await expect(
      page.getByRole("heading", { name: "Your cart is empty" }),
    ).toBeVisible();

    const other = await browser.newContext();
    try {
      const otherPage = await other.newPage();
      await signIn(otherPage, request);
      await otherPage.goto(`/checkout/success?id=${orderId}`);
      await expect(
        otherPage.getByRole("heading", { name: "No order found" }),
      ).toBeVisible();
      await expect(otherPage.getByText(`Order #${orderId}`)).toHaveCount(0);
    } finally {
      await other.close();
    }
  });

  test("empty checkout returns to the cart", async ({ page, request }) => {
    await signIn(page, request);
    await page.goto("/checkout");
    await expect(page).toHaveURL("/cart");
    await expect(
      page.getByRole("heading", { name: "Your cart is empty" }),
    ).toBeVisible();
  });

  test("mixed currency checkout keeps the cart and rejects submission", async ({
    page,
    request,
  }) => {
    await signIn(page, request);
    await page.goto("/cart");
    await expect(
      page.getByRole("heading", { name: "Your cart is empty" }),
    ).toBeVisible();
    const sessionId = await page.evaluate(() =>
      localStorage.getItem("cart_session_id"),
    );
    const cart = `${cartURL}/v1/carts/${sessionId}`;
    const response = await page.request.get("/api/auth/session");
    const { user, access_token: token } = await response.json();
    for (const currency of ["USD", "EUR"]) {
      await expect(
        await api(
          request,
          `${cart}/items`,
          write("POST", {
            productId: randomUUID(),
            name: `Fixture ${currency}`,
            priceCents: "1500",
            currency,
            quantity: 1,
          }),
          { sub: user.id, token },
        ),
      ).toBeOK();
    }
    await page.goto("/checkout");
    await page.getByRole("button", { name: "Place order" }).click();
    await expect(
      page
        .getByRole("alert")
        .filter({ hasText: /your cart|whether your order/i }),
    ).toHaveText("All items in your cart must use the same currency.");
    await page.goto("/cart");
    await expect(
      page.getByRole("heading", { name: "Cart (2 items)" }),
    ).toBeVisible();
  });
});
