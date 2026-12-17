import Link from "next/link";
import { ProductCard } from "@/components/product-card";
import { RecentlyViewed } from "@/components/recently-viewed";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { listCategories, listProducts } from "@/lib/api";
import { cn } from "@/lib/utils";
import { SearchInput } from "./search-input";

type Filter = string | string[] | undefined;

function firstValue(value: Filter) {
  return (Array.isArray(value) ? value[0] : value)?.trim() || undefined;
}

function toCents(value?: string) {
  if (!value) return undefined;
  if (!/^\d{1,10}(\.\d{1,2})?$/.test(value)) return Number.NaN;
  const [whole, decimals = ""] = value.split(".");
  return Number(whole) * 100 + Number(decimals.padEnd(2, "0"));
}

export default async function ProductsPage({
  searchParams,
}: {
  searchParams: Promise<Record<string, Filter>>;
}) {
  const params = await searchParams;
  const category = firstValue(params.category);
  const q = firstValue(params.q);
  const min = firstValue(params.min);
  const max = firstValue(params.max);
  const minPrice = toCents(min),
    maxPrice = toCents(max);
  const badPrice =
    Number.isNaN(minPrice) ||
    Number.isNaN(maxPrice) ||
    (minPrice !== undefined && maxPrice !== undefined && minPrice > maxPrice);
  const themeParam = firstValue(params.theme);
  const theme =
    themeParam === "light" || themeParam === "dark" ? themeParam : undefined;
  const sortParam = firstValue(params.sort);
  const sort =
    sortParam === "price_asc" ||
    sortParam === "price_desc" ||
    sortParam === "created_desc"
      ? sortParam
      : undefined;
  const n = Number(firstValue(params.page));
  const page = Number.isSafeInteger(n) && n > 0 && n <= 1000000 ? n : 1;
  const pageSize = 20;
  const [catalog, categories] = await Promise.all([
    badPrice
      ? null
      : listProducts({
          search: true,
          q,
          categoryId: category,
          minPrice,
          maxPrice,
          theme,
          sort,
          page,
          pageSize,
        }),
    listCategories(),
  ]);
  const products = catalog?.products ?? [];
  const total = catalog?.total ?? products.length;
  const lastPage = Math.max(1, Math.ceil(total / pageSize));
  function catalogHref(selected?: string, query?: string, targetPage = 1) {
    const url = new URLSearchParams();
    for (const [key, value] of Object.entries({
      category: selected,
      q: query,
      min,
      max,
      theme,
      sort,
    })) {
      if (value) url.set(key, value);
    }
    if (targetPage > 1) url.set("page", String(targetPage));
    return url.size ? `/products?${url}` : "/products";
  }
  const filters = new URLSearchParams();
  if (category) filters.set("category_id", category);
  if (theme) filters.set("theme", theme);
  if (!badPrice && minPrice !== undefined)
    filters.set("min_price", String(minPrice));
  if (!badPrice && maxPrice !== undefined)
    filters.set("max_price", String(maxPrice));
  const themes = catalog?.facets?.theme;
  const themeLabel = (key: string, label: string) =>
    themes?.[key] != null ? `${label} (${themes[key]})` : label;
  const selectClass =
    "h-9 rounded-lg border border-input bg-background px-2 text-sm font-normal";
  return (
    <div className="flex-1 py-8 px-4">
      <div className="mx-auto max-w-6xl">
        <form
          action="/products"
          method="get"
          key={catalogHref(category, q)}
          className="mb-8 space-y-4"
        >
          <div className="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
            <h1 className="text-3xl font-bold">Products</h1>
            <div className="flex w-full items-center gap-2 sm:max-w-md">
              {category && (
                <input type="hidden" name="category" value={category} />
              )}
              <label htmlFor="catalog-search" className="sr-only">
                Search products
              </label>
              <SearchInput query={q ?? ""} filters={filters.toString()} />
              <Button type="submit" className="h-10 px-4">
                Search
              </Button>
            </div>
          </div>
          <div className="grid grid-cols-2 items-end gap-3 rounded-xl border p-4 sm:grid-cols-4 lg:grid-cols-[1fr_1fr_1fr_1.35fr_auto]">
            <label
              className="grid gap-1 text-sm font-medium"
              htmlFor="min-price"
            >
              Min price ($)
              <Input
                id="min-price"
                type="number"
                name="min"
                defaultValue={min ?? ""}
                min="0"
                step="0.01"
                inputMode="decimal"
                className="h-9"
                placeholder="0.00"
              />
            </label>
            <label
              className="grid gap-1 text-sm font-medium"
              htmlFor="max-price"
            >
              Max price ($)
              <Input
                id="max-price"
                type="number"
                name="max"
                defaultValue={max ?? ""}
                min="0"
                step="0.01"
                inputMode="decimal"
                className="h-9"
                placeholder="Any"
              />
            </label>
            <label className="grid gap-1 text-sm font-medium">
              Theme
              <select
                className={selectClass}
                name="theme"
                defaultValue={theme ?? ""}
              >
                <option value="">All themes</option>
                <option value="light">{themeLabel("light", "Light")}</option>
                <option value="dark">{themeLabel("dark", "Dark")}</option>
              </select>
            </label>
            <label className="grid gap-1 text-sm font-medium">
              Sort by
              <select
                className={selectClass}
                name="sort"
                defaultValue={sort ?? ""}
              >
                <option value="">Best match</option>
                <option value="created_desc">Newest</option>
                <option value="price_asc">Price: low to high</option>
                <option value="price_desc">Price: high to low</option>
              </select>
            </label>
            <Button variant="outline" className="h-9" type="submit">
              Apply filters
            </Button>
          </div>
        </form>
        <div className="flex flex-col gap-8 sm:flex-row">
          {/* Sidebar */}
          <aside className="shrink-0 sm:w-44">
            <p className="text-xs font-semibold uppercase tracking-wider text-muted-foreground mb-3">
              Categories
            </p>
            <nav className="flex flex-wrap gap-1 sm:flex-col">
              <Link
                href="/products"
                className={cn(
                  "block px-3 py-2 rounded-lg text-sm transition-colors",
                  !category
                    ? "bg-primary text-primary-foreground font-medium"
                    : "hover:bg-muted",
                )}
              >
                All Products
              </Link>
              {categories.map((cat) => (
                <Link
                  key={cat.id}
                  href={catalogHref(cat.id, q)}
                  className={cn(
                    "block px-3 py-2 rounded-lg text-sm transition-colors",
                    category === cat.id
                      ? "bg-primary text-primary-foreground font-medium"
                      : "hover:bg-muted",
                  )}
                >
                  {cat.name}
                </Link>
              ))}
            </nav>
          </aside>

          {/* Grid */}
          <div className="flex-1 min-w-0">
            <div className="mb-4 flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
              {badPrice ? (
                <p role="alert">
                  Check your price range. The minimum cannot exceed the maximum.
                </p>
              ) : catalog?.unavailable ? (
                <p role="alert">
                  Catalog temporarily unavailable. Try another search or refresh
                  the page.
                </p>
              ) : (
                <p className="text-muted-foreground break-all">
                  {total} product{total !== 1 ? "s" : ""}
                  {q && ` for “${q}”`}
                </p>
              )}
              {q && (
                <Link
                  className="font-medium underline underline-offset-4"
                  href={catalogHref(category)}
                >
                  Clear search
                </Link>
              )}
            </div>
            {!badPrice &&
              !catalog?.unavailable &&
              (q || min || max || theme) &&
              products.length === 0 && (
                <p className="rounded-xl border border-dashed p-6 text-center text-sm text-muted-foreground">
                  Try another search or refresh the page.
                </p>
              )}
            <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-6">
              {products.map((product) => (
                <ProductCard key={product.id} product={product} />
              ))}
            </div>
            {!badPrice &&
              !catalog?.unavailable &&
              (lastPage > 1 || page > 1) && (
                <nav
                  aria-label="Product pages"
                  className="my-6 flex flex-wrap items-center justify-center gap-4 text-sm"
                >
                  {page > 1 && (
                    <Link
                      className="underline"
                      href={catalogHref(
                        category,
                        q,
                        Math.min(page - 1, lastPage),
                      )}
                    >
                      Previous
                    </Link>
                  )}
                  <span>
                    {page > lastPage
                      ? "Page unavailable"
                      : `Page ${page} of ${lastPage}`}
                  </span>
                  {page < lastPage && (
                    <Link
                      className="underline"
                      href={catalogHref(category, q, page + 1)}
                    >
                      Next
                    </Link>
                  )}
                </nav>
              )}
          </div>
        </div>
        <RecentlyViewed />
      </div>
    </div>
  );
}
