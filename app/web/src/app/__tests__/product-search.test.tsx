import { render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import ProductsPage from "@/app/products/page";

afterEach(() => {
  vi.restoreAllMocks();
});

async function openCatalog(
  params: Record<string, string | string[]>,
  response = Response.json({ products: [], total: 0 }),
) {
  const requests: URL[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = new URL(String(input));
    if (url.pathname === "/v1/categories") {
      return Response.json({ categories: [{ id: "coffee", name: "Coffee" }] });
    }
    requests.push(url);
    return response;
  });
  render(await ProductsPage({ searchParams: Promise.resolve(params) }));
  return requests.find((url) => url.pathname === "/v1/search")?.searchParams;
}

function href(name: string) {
  return screen.getByRole("link", { name }).getAttribute("href");
}

it("restores a shared search, trims it and sends both filters to Catalog", async () => {
  const query = "V60 & filters + 02";
  const request = await openCatalog(
    { q: [`  ${query}  `, "ignored"], category: [" coffee ", "ignored"] },
    Response.json({ products: [{ id: "v60", name: "V60 Dripper" }], total: 1 }),
  );
  expect(request?.get("q")).toBe(query);
  expect(request?.get("category_id")).toBe("coffee");
  expect(screen.getByRole("heading", { name: "V60 Dripper" })).toBeDefined();
  const field = screen.getByRole<HTMLInputElement>("searchbox", {
    name: "Search products",
  });
  expect(field.value).toBe(query);
  const form = field.form;
  expect(form?.method).toBe("get");
  expect(form?.getAttribute("action")).toBe("/products");
  expect(Object.fromEntries(new FormData(form ?? undefined))).toMatchObject({
    q: query,
    category: "coffee",
  });
  expect(href("Clear search")).toBe("/products?category=coffee");
  expect(href("All Products")).toBe("/products");
});

it("keeps a search intact when selecting a category, even with reserved characters", async () => {
  await openCatalog({ q: "Cà phê & cream + #" });
  const link = new URL(href("Coffee") ?? "", location.href);
  expect(link.searchParams.get("q")).toBe("Cà phê & cream + #");
  expect(link.searchParams.get("category")).toBe("coffee");
  expect(href("Clear search")).toBe("/products");
});

it("omits blank filters and does not merge repeated values", async () => {
  const request = await openCatalog({ q: ["  ", "ignored"], category: "  " });
  expect(request?.has("q")).toBe(false);
  expect(request?.has("category_id")).toBe(false);
  expect(href("Coffee")).toBe("/products?category=coffee");
  expect(screen.queryByRole("link", { name: "Clear search" })).toBeNull();
});

it("offers recovery when the catalog is unavailable without claiming no matches", async () => {
  await openCatalog(
    { q: "dripper", category: "coffee" },
    new Response(null, { status: 503 }),
  );
  expect(screen.getByText(/try another search or refresh/i)).toBeDefined();
  expect(href("Clear search")).toBe("/products?category=coffee");
});

it("sends prices as cents, preserves filters during pagination and resets the page on search", async () => {
  const request = await openCatalog(
    {
      q: "coffee",
      category: "coffee",
      min: "5.25",
      max: "24",
      sort: "price_asc",
      theme: "dark",
      page: "2",
    },
    Response.json({
      products: [{ id: "beans", name: "Coffee beans" }],
      total: 45,
      facets: { theme: { dark: 45 } },
    }),
  );
  expect(request?.get("min_price")).toBe("525");
  expect(request?.get("max_price")).toBe("2400");
  expect(request?.get("sort")).toBe("price_asc");
  expect(request?.get("theme")).toBe("dark");
  expect(request?.get("page")).toBe("2");
  const next = new URL(href("Next") ?? "", location.href);
  expect(next.searchParams.get("page")).toBe("3");
  expect(next.searchParams.get("min")).toBe("5.25");
  expect(next.searchParams.get("q")).toBe("coffee");
  expect(next.searchParams.get("theme")).toBe("dark");
  const previous = new URL(href("Previous") ?? "", location.href);
  expect(previous.searchParams.has("page")).toBe(false);
  expect(screen.getByRole("option", { name: "Dark (45)" })).toBeDefined();
  const form = screen.getByRole<HTMLInputElement>("searchbox").form;
  expect(new FormData(form ?? undefined).has("page")).toBe(false);
});

it("warns about reversed price bounds instead of treating them as an empty catalog", async () => {
  await openCatalog({ min: "90", max: "10" });
  expect(screen.getByRole("alert").textContent).toMatch(/price/i);
});

it("debounces typeahead and keeps the applied category", async () => {
  const { fireEvent, waitFor } = await import("@testing-library/react");
  await openCatalog({ category: "coffee" });
  const fetch = vi
    .mocked(globalThis.fetch)
    .mockResolvedValueOnce(
      Response.json({ suggestions: ["Coffee beans", "Coffee beans"] }),
    );
  const input = screen.getByRole("searchbox");
  fireEvent.change(input, { target: { value: "Co" } });
  fireEvent.change(input, { target: { value: "Coff" } });
  await waitFor(
    () =>
      expect(
        document.querySelectorAll("#product-suggestions option"),
      ).toHaveLength(1),
    { timeout: 3000 },
  );
  const calls = fetch.mock.calls
    .map(([url]) => new URL(String(url)))
    .filter((url) => url.pathname === "/v1/search/suggest");
  expect(calls).toHaveLength(1);
  expect(calls[0].searchParams.get("q")).toBe("Coff");
  expect(calls[0].searchParams.get("category_id")).toBe("coffee");
});
