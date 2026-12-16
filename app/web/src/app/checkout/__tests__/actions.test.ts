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
