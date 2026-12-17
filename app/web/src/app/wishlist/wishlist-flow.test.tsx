import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import ProductPage from "@/app/products/[id]/page";
import { updateWishlist } from "./actions";
import Wishlist from "./page";

const productId = "3d15551a-a1b1-4efb-98be-39b99a5c0b0a";
const { auth, revalidate, getProduct } = vi.hoisted(() => ({
  auth: vi.fn(),
  revalidate: vi.fn(),
  getProduct: vi.fn(),
}));

vi.mock("@/lib/reviews", () => ({
  getReviews: vi.fn().mockResolvedValue(null),
}));
vi.mock("@/auth", () => ({ auth }));
vi.mock("next/cache", () => ({ revalidatePath: revalidate }));
vi.mock("@/lib/api", () => ({
  getProduct,
  listCategories: vi.fn().mockResolvedValue([]),
}));
vi.mock("next/navigation", () => ({
  redirect: () => {
    throw new Error("sign-in");
  },
  notFound: () => {
    throw new Error("not found");
  },
}));
vi.mock("@/components/add-to-cart-button", () => ({
  AddToCartButton: () => null,
}));

afterEach(() => {
  auth.mockReset();
  getProduct.mockReset();
  revalidate.mockReset();
  vi.unstubAllGlobals();
});

it("saves with the session and renders the saved product on a new session", async () => {
  auth.mockResolvedValue({ access_token: "first" });
  getProduct.mockResolvedValue({
    id: productId,
    name: "Chai pot",
    priceCents: 2000,
    currency: "USD",
    stock: 2,
  });
  const load = vi
    .fn()
    .mockResolvedValueOnce(Response.json({ saved: false }))
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
    .mockResolvedValueOnce(
      Response.json({ items: [{ product_id: productId }] }),
    )
    .mockResolvedValueOnce(new Response(null, { status: 204 }));
  vi.stubGlobal("fetch", load);

  const detail = render(
    await ProductPage({ params: Promise.resolve({ id: productId }) }),
  );
  await userEvent.click(
    screen.getByRole("button", { name: "Save to wishlist" }),
  );
  await vi.waitFor(() => expect(revalidate).toHaveBeenCalledWith("/wishlist"));
  expect(load).toHaveBeenNthCalledWith(
    2,
    expect.stringContaining(`/v1/wishlist/${productId}`),
    expect.objectContaining({
      method: "PUT",
      cache: "no-store",
      headers: { Authorization: "Bearer first" },
    }),
  );
  detail.unmount();
  auth.mockResolvedValue({ access_token: "second" });
  render(await Wishlist({ searchParams: Promise.resolve({}) }));
  expect(screen.getByRole("link", { name: "Chai pot" })).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Remove" }));
  await vi.waitFor(() =>
    expect(load).toHaveBeenNthCalledWith(
      4,
      expect.stringContaining(`/v1/wishlist/${productId}`),
      expect.objectContaining({
        method: "DELETE",
        headers: { Authorization: "Bearer second" },
      }),
    ),
  );
});

it("requires authentication for writes and personal wishlist reads", async () => {
  auth.mockResolvedValue(null);
  const load = vi.fn();
  vi.stubGlobal("fetch", load);
  expect(await updateWishlist(productId, true)).toEqual({
    error: expect.stringContaining("sign in"),
  });
  await expect(Wishlist({ searchParams: Promise.resolve({}) })).rejects.toThrow(
    "sign-in",
  );
  expect(load).not.toHaveBeenCalled();
});

it("keeps an unavailable catalog item removable", async () => {
  auth.mockResolvedValue({ access_token: "fixture" });
  getProduct.mockResolvedValue(null);
  vi.stubGlobal(
    "fetch",
    vi.fn().mockResolvedValue(
      Response.json({
        items: [{ product_id: productId }],
        next_before: "19",
      }),
    ),
  );
  render(await Wishlist({ searchParams: Promise.resolve({}) }));
  expect(screen.getByText("Product unavailable")).toBeTruthy();
  expect(screen.getByRole("button", { name: "Remove" })).toBeTruthy();
  expect(
    screen
      .getByRole("link", { name: "Older saved products" })
      .getAttribute("href"),
  ).toBe("/wishlist?before=19");
});
