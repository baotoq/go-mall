import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { render, screen, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { relatedProducts } from "@/lib/recommendations";
import { RelatedProducts } from "./related-products";

const getProduct = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api", () => ({ getProduct }));

const sku = (i: number) => `11111111-1111-4111-8111-11111111111${i}`;

afterEach(() => {
  getProduct.mockReset();
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
});

it("shows ranked, available product links without customer context", async () => {
  vi.stubEnv("RECOMMENDATION_API_URL", "http://fixture.invalid");
  const ids = [1, 2, 0, 3, 2, 4].map(sku);
  const load = vi.fn().mockResolvedValue(Response.json({ product_ids: ids }));
  vi.stubGlobal("fetch", load);
  getProduct.mockImplementation(async (id: string) =>
    id === sku(3)
      ? null
      : {
          id,
          name: `Product ${id.at(-1)}`,
          stock: id === sku(1) ? 0 : 2,
        },
  );

  render(<RelatedProducts products={await relatedProducts(sku(0))} />);
  const section = screen.getByRole("region", { name: "Often bought together" });
  expect(
    within(section)
      .getAllByRole("link")
      .map((link) => link.getAttribute("href")),
  ).toEqual([`/products/${sku(2)}`, `/products/${sku(4)}`]);
  expect(load).toHaveBeenCalledWith(
    `http://fixture.invalid/v1/recommendations/${sku(0)}`,
    expect.not.objectContaining({ headers: expect.anything() }),
  );
  expect(getProduct).not.toHaveBeenCalledWith(sku(0));
});

it("hides the region when recommendations are unavailable", async () => {
  vi.stubEnv("RECOMMENDATION_API_URL", "http://fixture.invalid");
  vi.stubGlobal(
    "fetch",
    vi.fn().mockResolvedValue(Response.json({}, { status: 503 })),
  );
  render(<RelatedProducts products={await relatedProducts(sku(0))} />);
  expect(screen.queryByRole("region")).toBeNull();
  expect(getProduct).not.toHaveBeenCalled();
});

it("does not call the growth service when the sandbox flag is off", async () => {
  const dir = await mkdtemp(join(tmpdir(), "gomall-recs-flag-"));
  try {
    const file = join(dir, "test-flags.json");
    await writeFile(
      file,
      JSON.stringify({
        version: 1,
        environment: "test",
        flags: {
          "recommendations.related": { enabled: false, percent: 100 },
        },
      }),
    );
    vi.stubEnv("GOMALL_FLAGS_FILE", file);
    vi.stubEnv("GOMALL_FLAG_ENV", "test");
    vi.stubEnv("RECOMMENDATION_API_URL", "http://fixture.invalid");
    const load = vi.fn();
    vi.stubGlobal("fetch", load);
    render(
      <RelatedProducts
        products={await relatedProducts(sku(0), "local-subject")}
      />,
    );
    expect(screen.queryByRole("region")).toBeNull();
    expect(load).not.toHaveBeenCalled();
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});
