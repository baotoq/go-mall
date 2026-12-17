import { afterEach, describe, expect, it, vi } from "vitest";
import { getOrderReceipt } from "@/lib/orders";
import { placeOrder } from "../actions";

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
    expect(await placeOrder(cartId)).toHaveProperty("error");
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
      expect(await placeOrder(cartId)).toEqual({ error });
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

    expect(await placeOrder(cartId)).toEqual({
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
    await placeOrder(cartId, 148);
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
      .mockResolvedValueOnce(Response.json({ ...receipt, totalCents: "90" }));
    vi.stubGlobal("fetch", fetchOrder);

    const result = await placeOrder(cartId, undefined, { code: "save25" });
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
      await placeOrder(cartId, 90, { code: "SAVE25", quoteToken: token }),
    ).toEqual({ orderId: receipt.id });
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
    const fetchOrder = vi.fn().mockResolvedValue(Response.json(receipt));
    vi.stubGlobal("fetch", fetchOrder);

    expect(await placeOrder(cartId)).toEqual({ orderId: receipt.id });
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
