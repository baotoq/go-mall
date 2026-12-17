import { render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import ReportsPage from "./page";

const auth = vi.hoisted(() => vi.fn());
vi.mock("@/auth", () => ({ auth }));
vi.mock("next/navigation", () => ({
  redirect: () => {
    throw new Error("sign-in");
  },
}));

afterEach(() => {
  auth.mockReset();
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
});

it("preserves precise, separate currency totals and labels missing conversion", async () => {
  auth.mockResolvedValue({ access_token: "fixture" });
  vi.stubEnv("REPORTING_API_URL", "http://127.0.0.1:18024");
  const load = vi.fn().mockResolvedValue(
    Response.json({
      from: "2026-12-01",
      to: "2026-12-08",
      currencies: ["USD", "EUR"].map((currency) => ({
        currency,
        confirmed_orders: "2",
        orders_with_refund: "1",
        gross_cents: "9007199254740993",
        refunded_cents: "50",
        net_cents: "9007199254740943",
        average_order_cents: "4503599627370497",
        refund_rate: "0.5000",
      })),
      top_products: [],
      conversion_rate: null,
    }),
  );
  vi.stubGlobal("fetch", load);
  render(
    await ReportsPage({
      searchParams: Promise.resolve({ from: "2026-12-01", to: "2026-12-08" }),
    }),
  );
  expect(screen.getByRole("heading", { name: "USD" })).toBeTruthy();
  expect(screen.getByRole("heading", { name: "EUR" })).toBeTruthy();
  expect(screen.getAllByText("90,071,992,547,409.93")).toHaveLength(2);
  expect(screen.getByText(/Conversion is unavailable/)).toBeTruthy();
  expect(load).toHaveBeenCalledWith(
    "http://127.0.0.1:18024/v1/reports/commerce?from=2026-12-01&to=2026-12-08",
    expect.objectContaining({
      cache: "no-store",
      headers: { Authorization: "Bearer fixture" },
    }),
  );
});

it("shows permission failure instead of reporting zero sales", async () => {
  auth.mockResolvedValue({ access_token: "fixture" });
  vi.stubEnv("REPORTING_API_URL", "http://127.0.0.1:18024");
  vi.stubGlobal(
    "fetch",
    vi.fn().mockResolvedValue(new Response(null, { status: 403 })),
  );
  render(await ReportsPage({ searchParams: Promise.resolve({}) }));
  expect(screen.getByRole("alert").textContent).toContain("access required");
  expect(screen.queryByText(/No confirmed orders/)).toBeNull();
});

it("does not request a guest report", async () => {
  auth.mockResolvedValue(null);
  const load = vi.fn();
  vi.stubGlobal("fetch", load);
  await expect(
    ReportsPage({ searchParams: Promise.resolve({}) }),
  ).rejects.toThrow("sign-in");
  expect(load).not.toHaveBeenCalled();
});

it.each([
  undefined,
  "",
  "http://external.example:8024",
  "https://user:password@reports.example",
  "https://reports.example/unexpected",
])(
  "does not forward a session bearer to an absent or invalid reporting URL (%s)",
  async (origin) => {
    auth.mockResolvedValue({ access_token: "fixture" });
    vi.stubEnv("REPORTING_API_URL", origin);
    const load = vi.fn().mockResolvedValue(new Response(null, { status: 503 }));
    vi.stubGlobal("fetch", load);
    render(await ReportsPage({ searchParams: Promise.resolve({}) }));
    expect(screen.getByRole("alert").textContent).toContain("unavailable");
    expect(load).not.toHaveBeenCalled();
  },
);
