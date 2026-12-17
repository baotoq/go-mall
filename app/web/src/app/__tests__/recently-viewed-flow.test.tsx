import { render, screen, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import ProductPage from "@/app/products/[id]/page";
import ProductsPage from "@/app/products/page";
import type { Product } from "@/lib/types";

vi.mock("@/auth", () => ({ auth: vi.fn().mockResolvedValue(null) }));

const { getProduct, listCategories, listProducts } = vi.hoisted(() => ({
  getProduct: vi.fn(),
  listCategories: vi.fn(),
  listProducts: vi.fn(),
}));
vi.mock("@/lib/api", () => ({ getProduct, listCategories, listProducts }));

it("shows the product opened on its detail page in the catalog's recent history", async () => {
  localStorage.clear();
  const product: Product = {
    id: "v60",
    name: "V60 Dripper",
    slug: "v60",
    description: "Pour-over dripper",
    priceCents: 2500,
    currency: "USD",
    imageUrl: "",
    categoryId: "coffee",
    theme: "",
    stock: 10,
  };
  getProduct.mockResolvedValue(product);
  listCategories.mockResolvedValue([]);
  listProducts.mockResolvedValue({ products: [] });

  const detail = render(
    await ProductPage({ params: Promise.resolve({ id: product.id }) }),
  );
  expect(screen.getByRole("heading", { name: product.name })).toBeDefined();
  detail.unmount();

  render(await ProductsPage({ searchParams: Promise.resolve({}) }));
  const history = screen.getByRole("region", { name: "Recently viewed" });
  expect(
    within(history)
      .getByRole("link", { name: product.name })
      .getAttribute("href"),
  ).toBe("/products/v60");
});
