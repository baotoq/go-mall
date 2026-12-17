import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useCartStore } from "@/store/cart";
import { CheckoutClient } from "../checkout-client";

const { placeOrder, checkoutStatus, replace, clearCart } = vi.hoisted(() => ({
  placeOrder: vi.fn(),
  checkoutStatus: vi.fn(),
  replace: vi.fn(),
  clearCart: vi.fn(),
}));
vi.mock("../actions", () => ({ placeOrder, checkoutStatus }));
vi.mock("next/navigation", () => ({ useRouter: () => ({ replace }) }));

const cartId = "8a6de5ee-f7e2-4e0c-95cf-194b28b7ff12";

beforeEach(() => {
  vi.resetAllMocks();
  localStorage.clear();
  localStorage.setItem("cart_session_id", cartId);
  useCartStore.setState({
    items: [
      {
        id: "prod-1",
        name: "Test Widget",
        currency: "USD",
        priceCents: 2999,
        imageUrl: "",
        quantity: 2,
      },
    ],
    isLoading: false,
    loadCart: async () => {},
    clearCart,
  });
});

function paid(orderId: string) {
  checkoutStatus.mockResolvedValue({
    state: "COMPLETED",
    orderId,
    sessionId: cartId,
    items: [
      { productId: "prod-1", quantity: 2, priceCents: 2999, currency: "USD" },
    ],
  });
  return { checkoutId: cartId };
}

describe("CheckoutClient", () => {
  it("submits the cart and opens the persisted order receipt", async () => {
    placeOrder.mockResolvedValueOnce(paid("order-123"));
    render(<CheckoutClient />);

    await userEvent.click(screen.getByRole("button", { name: "Place order" }));

    expect(placeOrder).toHaveBeenCalledWith(
      cartId,
      expect.any(String),
      undefined,
      undefined,
      undefined,
    );
    expect(replace).toHaveBeenCalledWith("/checkout/success?id=order-123");
    expect(clearCart).toHaveBeenCalledOnce();
  });

  it("asks before adding quoted tax and shipping", async () => {
    placeOrder
      .mockResolvedValueOnce({
        quote: {
          subtotalCents: 5998,
          taxCents: 600,
          discountCents: 0,
          couponCode: "",
          couponQuoteToken: "",
          shippingCents: 200,
          totalCents: 6798,
          currency: "USD",
        },
      })
      .mockResolvedValueOnce(paid("new-order"));
    render(<CheckoutClient />);

    await userEvent.click(screen.getByRole("button", { name: "Place order" }));

    expect(await screen.findByText("$67.98")).toBeTruthy();
    expect(screen.getByText("$6.00")).toBeTruthy();
    expect(screen.getByText("$2.00")).toBeTruthy();
    expect(clearCart).not.toHaveBeenCalled();
    expect(replace).not.toHaveBeenCalled();
    await userEvent.click(
      await screen.findByRole("button", {
        name: "Confirm total and place order",
      }),
    );
    expect(placeOrder).toHaveBeenLastCalledWith(
      cartId,
      expect.any(String),
      6798,
      undefined,
      undefined,
    );
    expect(replace).toHaveBeenCalledWith("/checkout/success?id=new-order");
  });

  it("shows coupon savings and does not charge more if the coupon expires", async () => {
    const token = "e".repeat(64);
    placeOrder
      .mockResolvedValueOnce({
        quote: {
          subtotalCents: 5998,
          discountCents: 1000,
          taxCents: 0,
          shippingCents: 0,
          totalCents: 4998,
          currency: "USD",
          couponCode: "SAVE10",
          couponQuoteToken: token,
        },
      })
      .mockResolvedValueOnce({ error: "Coupon expired." });
    const user = userEvent.setup();
    render(<CheckoutClient />);

    await user.type(screen.getByLabelText("Coupon code (optional)"), "save10");
    await user.click(screen.getByRole("button", { name: "Apply coupon" }));

    expect(await screen.findByText("$49.98")).toBeTruthy();
    expect(screen.getByText("Coupon (SAVE10)")).toBeTruthy();
    expect(screen.getByText("-$10.00")).toBeTruthy();
    expect(placeOrder).toHaveBeenCalledOnce();
    expect(clearCart).not.toHaveBeenCalled();

    await user.click(
      await screen.findByRole("button", {
        name: "Confirm total and place order",
      }),
    );
    expect((await screen.findByRole("alert")).textContent).toBe(
      "Coupon expired.",
    );
    expect(placeOrder).toHaveBeenLastCalledWith(
      cartId,
      expect.any(String),
      4998,
      {
        code: "SAVE10",
        quoteToken: token,
      },
      undefined,
    );
    expect(replace).not.toHaveBeenCalled();
    expect(clearCart).not.toHaveBeenCalled();

    await user.click(screen.getByRole("button", { name: "Remove" }));
    expect(screen.getByRole("button", { name: "Place order" })).toBeTruthy();
    expect(placeOrder).toHaveBeenCalledTimes(2);
  });

  it("previews an FX estimate without changing the order currency", async () => {
    const token = "d".repeat(64);
    placeOrder
      .mockResolvedValueOnce({
        quote: {
          currency: "USD",
          subtotalCents: 5998,
          totalCents: 5998,
          discountCents: 0,
          shippingCents: 0,
          taxCents: 0,
          couponCode: "",
          couponQuoteToken: "",
          fx: {
            currency: "JPY",
            amount: "8997",
            fractionDigits: 0,
            quoteToken: token,
            expiresAt: "2030-02-01T00:00:00Z",
          },
        },
      })
      .mockResolvedValueOnce(paid("fx-order"));
    render(<CheckoutClient display={{ locale: "en-US", currency: "JPY" }} />);
    await userEvent.click(
      screen.getByRole("button", { name: "Preview converted total" }),
    );
    expect(
      await screen.findByText(/Estimated display total: ¥8,997/),
    ).toBeTruthy();
    expect(clearCart).not.toHaveBeenCalled();
    await userEvent.click(
      await screen.findByRole("button", {
        name: "Confirm total and place order",
      }),
    );
    expect(placeOrder).toHaveBeenLastCalledWith(
      cartId,
      expect.any(String),
      5998,
      undefined,
      {
        currency: "JPY",
        locale: "en-US",
        quoteToken: token,
      },
    );
    await waitFor(() =>
      expect(replace).toHaveBeenCalledWith("/checkout/success?id=fx-order"),
    );
  });

  it("keeps the cart when the order is unconfirmed", async () => {
    placeOrder.mockResolvedValueOnce({
      error: "Order could not be confirmed.",
    });
    render(<CheckoutClient />);

    await userEvent.click(screen.getByRole("button", { name: "Place order" }));

    expect((await screen.findByRole("alert")).textContent).toBe(
      "Order could not be confirmed.",
    );
    expect(clearCart).not.toHaveBeenCalled();
    expect(replace).not.toHaveBeenCalled();
  });

  it("redirects an empty cart after loading", async () => {
    useCartStore.setState({ items: [], isLoading: true });
    render(<CheckoutClient />);
    expect(replace).not.toHaveBeenCalled();

    useCartStore.setState({ isLoading: false });
    await waitFor(() => expect(replace).toHaveBeenCalledWith("/cart"));
  });
});

it("keeps the cart and reuses the stored checkout on reload while payment is pending", async () => {
  placeOrder.mockResolvedValue({ checkoutId: cartId });
  checkoutStatus.mockResolvedValue({ state: "PENDING" });
  const first = render(<CheckoutClient />);
  await userEvent.click(screen.getByRole("button", { name: "Place order" }));
  await screen.findByText(/Waiting for stock/);
  first.unmount();
  render(<CheckoutClient />);
  await screen.findByText(/Waiting for stock/);
  expect(placeOrder).toHaveBeenCalledOnce();
  expect(checkoutStatus).toHaveBeenLastCalledWith(placeOrder.mock.calls[0][1]);
  expect(clearCart).not.toHaveBeenCalled();
  expect(replace).not.toHaveBeenCalled();
});
