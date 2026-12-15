import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useCartStore } from "@/store/cart";
import { CheckoutClient } from "../checkout-client";

const { placeOrder, replace, clearCart } = vi.hoisted(() => ({
  placeOrder: vi.fn(),
  replace: vi.fn(),
  clearCart: vi.fn(),
}));
vi.mock("../actions", () => ({ placeOrder }));
vi.mock("next/navigation", () => ({ useRouter: () => ({ replace }) }));

const cartId = "8a6de5ee-f7e2-4e0c-95cf-194b28b7ff12";

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.setItem("cart_session_id", cartId);
  useCartStore.setState({
    items: [
      {
        id: "prod-1",
        name: "Test Widget",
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

describe("CheckoutClient", () => {
  it("submits the cart and opens the persisted order receipt", async () => {
    placeOrder.mockResolvedValueOnce({ orderId: "order-123" });
    render(<CheckoutClient />);

    await userEvent.click(screen.getByRole("button", { name: "Place order" }));

    expect(placeOrder).toHaveBeenCalledWith(cartId);
    expect(replace).toHaveBeenCalledWith("/checkout/success?id=order-123");
    expect(clearCart).toHaveBeenCalledOnce();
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
