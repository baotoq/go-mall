import { afterEach, describe, expect, it, vi } from "vitest";
import { getOrderReceipt } from "@/lib/orders";
import { checkoutStatus, placeOrder } from "../actions";

const { auth, getCart } = vi.hoisted(() => ({
  auth: vi.fn(),
  getCart: vi.fn(),
}));
vi.mock("@/auth", () => ({ auth }));
vi.mock("@/lib/api", () => ({ getCart }));

const cartId = "8a6de5ee-f7e2-4e0c-95cf-194b28b7ff12";
const receipt = {
  id: "a7937771-9aee-4835-94c4-4e01bd1840a7",
  userId: "customer-1",
  totalCents: "9999",
  currency: "USD",
};

afterEach(() => {
  vi.resetAllMocks();
  vi.unstubAllGlobals();
});

describe("placeOrder", () => {
  it("requires a signed-in customer before loading the cart", async () => {
    auth.mockResolvedValue(null);
    expect(await placeOrder(cartId, cartId)).toHaveProperty("error");
    expect(getCart).not.toHaveBeenCalled();
  });

  it.each([
    [
      "PRICE_MISMATCH",
      409,
      "A price changed. Remove and re-add the item before checking out.",
    ],
    [
      "PRODUCT_UNAVAILABLE",
      409,
      "An item is no longer available. Review your cart.",
    ],
    [
      "CATALOG_UNAVAILABLE",
      503,
      "We couldn't check prices. Try again in a moment.",
    ],
    [
      "COUPON_UNAVAILABLE",
      409,
      "That coupon is no longer available for this cart. Use another code or remove it and review your total.",
    ],
    [
      "PROMOTIONS_UNAVAILABLE",
      503,
      "We couldn't check the coupon. Try again in a moment.",
    ],
    ["UNKNOWN", 503, "We couldn't confirm whether your order was placed."],
    ["DISABLED", 501, "Checkout is disabled. Your cart has been kept."],
  ] as const)(
    "handles %s without retrying the order",
    async (reason, status, error) => {
      auth.mockResolvedValue({
        user: { id: receipt.userId },
        access_token: "token",
      });
      getCart.mockResolvedValue({
        items: [
          {
            productId: "prod-1",
            currency: "USD",
            priceCents: 9999,
            quantity: 1,
          },
        ],
      });
      const fetchOrder = vi
        .fn()
        .mockResolvedValue(Response.json({ reason }, { status }));
      vi.stubGlobal("fetch", fetchOrder);
      expect(await placeOrder(cartId, cartId)).toEqual(
        reason === "UNKNOWN" ? { error, uncertain: true } : { error },
      );
      expect(fetchOrder).toHaveBeenCalledTimes(1);
    },
  );

  it("returns a quote for explicit confirmation instead of placing the order automatically", async () => {
    auth.mockResolvedValue({
      user: { id: receipt.userId },
      access_token: "token",
    });
    getCart.mockResolvedValue({
      items: [
        { productId: "prod-1", priceCents: 100, currency: "USD", quantity: 1 },
      ],
    });
    const fetchOrder = vi.fn().mockResolvedValue(
      Response.json(
        {
          reason: "PRICE_CONFIRMATION_REQUIRED",
          metadata: {
            subtotal_cents: "100",
            tax_cents: "8",
            shipping_cents: "40",
            total_cents: "148",
            currency: "USD",
          },
        },
        { status: 409 },
      ),
    );
    vi.stubGlobal("fetch", fetchOrder);

    expect(await placeOrder(cartId, cartId)).toEqual({
      quote: {
        subtotalCents: 100,
        discountCents: 0,
        couponCode: "",
        couponQuoteToken: "",
        taxCents: 8,
        shippingCents: 40,
        totalCents: 148,
        currency: "USD",
      },
    });
    expect(fetchOrder).toHaveBeenCalledOnce();
    await placeOrder(cartId, cartId, 148);
    expect(JSON.parse(fetchOrder.mock.calls[1][1].body)).toMatchObject({
      expected_total_cents: 148,
    });
  });

  it("displays the coupon quote and sends its confirmation only after approval", async () => {
    auth.mockResolvedValue({
      user: { id: receipt.userId },
      access_token: "token",
    });
    getCart.mockResolvedValue({
      items: [
        { productId: "prod-1", priceCents: 100, currency: "USD", quantity: 1 },
      ],
    });
    const token = "a".repeat(64);
    const fetchOrder = vi
      .fn()
      .mockResolvedValueOnce(
        Response.json(
          {
            reason: "PRICE_CONFIRMATION_REQUIRED",
            metadata: {
              currency: "USD",
              subtotal_cents: "100",
              discount_cents: "25",
              tax_cents: "15",
              shipping_cents: "0",
              total_cents: "90",
              coupon_code: "SAVE25",
              coupon_quote_token: token,
            },
          },
          { status: 409 },
        ),
      )
      .mockResolvedValueOnce(Response.json({ checkoutId: cartId }));
    vi.stubGlobal("fetch", fetchOrder);

    const result = await placeOrder(cartId, cartId, undefined, {
      code: "save25",
    });
    expect(result.quote).toMatchObject({
      couponCode: "SAVE25",
      discountCents: 25,
      totalCents: 90,
    });
    expect(fetchOrder).toHaveBeenCalledOnce();
    expect(JSON.parse(fetchOrder.mock.calls[0][1].body)).toHaveProperty(
      "coupon_code",
      "SAVE25",
    );
    expect(
      await placeOrder(cartId, cartId, 90, {
        code: "SAVE25",
        quoteToken: token,
      }),
    ).toEqual({ checkoutId: cartId });
    expect(JSON.parse(fetchOrder.mock.calls[1][1].body)).toMatchObject({
      coupon_code: "SAVE25",
      coupon_quote_token: token,
      expected_total_cents: 90,
    });
  });

  it("uses items from the cart service and the ID from the session", async () => {
    auth.mockResolvedValue({
      user: { id: receipt.userId },
      access_token: "token",
    });
    getCart.mockResolvedValue({
      items: [
        {
          productId: "prod-1",
          name: "Widget",
          priceCents: 9999,
          imageUrl: "",
          quantity: 1,
          currency: "USD",
        },
      ],
    });
    const fetchOrder = vi
      .fn()
      .mockResolvedValue(Response.json({ checkoutId: cartId }));
    vi.stubGlobal("fetch", fetchOrder);

    expect(await placeOrder(cartId, cartId)).toEqual({ checkoutId: cartId });
    expect(getCart).toHaveBeenCalledWith(cartId, "token");
    const [, options] = fetchOrder.mock.calls[0];
    expect(options.headers.Authorization).toBe("Bearer token");
    expect(JSON.parse(options.body)).toMatchObject({
      user_id: receipt.userId,
      session_id: cartId,
      items: [{ product_id: "prod-1", price_cents: 9999, quantity: 1 }],
    });
  });
});

describe("getOrderReceipt", () => {
  it("only returns the persisted receipt to the order owner", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation(() => Response.json(receipt)),
    );

    expect(
      await getOrderReceipt(receipt.id, "another-customer", "token"),
    ).toBeNull();
    expect(
      await getOrderReceipt(receipt.id, receipt.userId, "token"),
    ).toMatchObject({
      id: receipt.id,
      totalCents: 9999,
    });
  });
});

it("schedules checkout with a stable key and never treats an accepted order as paid", async () => {
  auth.mockResolvedValue({
    user: { id: receipt.userId },
    access_token: "token",
  });
  getCart.mockResolvedValue({
    items: [
      { productId: "sku", priceCents: 9999, currency: "EUR", quantity: 1 },
    ],
  });
  const fetchOrder = vi
    .fn()
    .mockResolvedValue(
      Response.json({ checkoutId: cartId, orderId: receipt.id }),
    );
  vi.stubGlobal("fetch", fetchOrder);
  expect(await placeOrder(cartId, cartId)).toEqual({ checkoutId: cartId });
  expect(fetchOrder.mock.calls[0][0]).toMatch(/\/v1\/orders\/checkout$/);
  expect(JSON.parse(fetchOrder.mock.calls[0][1].body)).toMatchObject({
    idempotency_key: cartId,
    currency: "EUR",
  });
});

it("requires payment evidence on the persisted order before confirming checkout", async () => {
  auth.mockResolvedValue({
    user: { id: receipt.userId },
    access_token: "token",
  });
  const completed = {
    state: "COMPLETED",
    orderId: receipt.id,
    paymentId: "pay",
  };
  const fetchOrder = vi
    .fn()
    .mockResolvedValueOnce(Response.json(completed))
    .mockResolvedValueOnce(Response.json({ ...receipt, status: "PENDING" }))
    .mockResolvedValueOnce(Response.json(completed))
    .mockResolvedValueOnce(
      Response.json({ ...receipt, status: "SHIPPED", paymentId: "pay" }),
    );
  vi.stubGlobal("fetch", fetchOrder);
  expect(await checkoutStatus(cartId)).toEqual({ state: "PENDING" });
  expect(await checkoutStatus(cartId)).toMatchObject({
    state: "COMPLETED",
    orderId: receipt.id,
  });
});

it("keeps a cart changed in another tab after payment", async () => {
  auth.mockResolvedValue({
    user: { id: receipt.userId },
    access_token: "token",
  });
  const item = {
    productId: "sku",
    priceCents: 9999,
    currency: "USD",
    quantity: 1,
  };
  getCart.mockResolvedValue({ items: [{ ...item, quantity: 2 }] });
  vi.stubGlobal(
    "fetch",
    vi
      .fn()
      .mockResolvedValueOnce(
        Response.json({
          state: "COMPLETED",
          orderId: receipt.id,
          paymentId: "pay",
        }),
      )
      .mockResolvedValueOnce(
        Response.json({
          ...receipt,
          status: "PAID",
          paymentId: "pay",
          sessionId: cartId,
          items: [item],
        }),
      ),
  );
  const result = await checkoutStatus(cartId);
  expect(result.state).toBe("COMPLETED");
  expect(result).not.toHaveProperty("sessionId", cartId);
});

it("rejects a malformed cart currency before scheduling checkout", async () => {
  auth.mockResolvedValue({
    user: { id: receipt.userId },
    access_token: "token",
  });
  getCart.mockResolvedValue({
    items: [{ productId: "sku", currency: "?", priceCents: 100, quantity: 1 }],
  });
  const send = vi.fn();
  vi.stubGlobal("fetch", send);
  expect(await placeOrder(cartId, cartId)).toEqual({
    error: "An item has an invalid currency. Review your cart.",
  });
  expect(send).not.toHaveBeenCalled();
});
