import { afterEach, expect, it, vi } from "vitest";
import { useCartStore } from "@/store/cart";

const product = { id: "prod-1", name: "Phone", priceCents: 4500, imageUrl: "" };
const shopper = { id: "alice", token: "access-token" };
const store = useCartStore.getState;

afterEach(() => {
  vi.unstubAllGlobals();
  sessionStorage.clear();
  localStorage.clear();
  useCartStore.setState(useCartStore.getInitialState(), true);
});

it("keeps a guest cart in this tab without calling protected endpoints", async () => {
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  store().setShopper(null);
  store().addItem(product);
  store().updateQuantity(product.id, 3);
  useCartStore.setState({ items: [] });
  await store().loadCart();
  expect(store().totalItems()).toBe(3);
  store().removeItem(product.id);
  await store().loadCart();
  expect(store().items).toEqual([]);
  expect(fetch).not.toHaveBeenCalled();
});

it("forwards the session token on all cart operations without persisting it", async () => {
  const send = vi.fn(async (_url: string, _opts: RequestInit) =>
    Response.json({ items: [] }),
  );
  vi.stubGlobal("fetch", send);
  store().setShopper(shopper);
  await store().loadCart();
  store().addItem(product);
  store().updateQuantity(product.id, 2);
  store().removeItem(product.id);
  store().clearCart();
  await vi.waitFor(() => expect(send).toHaveBeenCalledTimes(5));
  expect(send.mock.calls.map(([, options]) => options.method ?? "GET")).toEqual(
    ["GET", "POST", "PUT", "DELETE", "DELETE"],
  );
  for (const [, options] of send.mock.calls) {
    expect(new Headers(options.headers).get("authorization")).toBe(
      "Bearer access-token",
    );
  }
  expect(JSON.stringify(localStorage)).not.toContain(shopper.token);
  expect(JSON.stringify(sessionStorage)).not.toContain(shopper.token);
});

it("clears previous state and ignores stale responses after identity changes", async () => {
  const { promise, resolve } = Promise.withResolvers<Response>();
  vi.stubGlobal(
    "fetch",
    vi.fn(() => promise),
  );
  store().setShopper(null);
  store().addItem(product);
  store().setShopper(shopper);
  expect(store().items).toEqual([]);
  const load = store().loadCart();
  store().setShopper({ id: "bob", token: "other-token" });
  resolve(Response.json({ items: [{ productId: "private", quantity: 9 }] }));
  await load;
  expect(store().items).toEqual([]);
  store().setShopper(null);
  expect(store().items).toEqual([{ ...product, quantity: 1 }]);
});

it("preserves product currency in guest storage and account requests", async () => {
  const item = { ...product, currency: "JPY" };
  store().setShopper(null);
  store().addItem(item);
  await store().loadCart();
  expect(store().items[0].currency).toBe("JPY");
  const send = vi.fn().mockResolvedValue(Response.json({ items: [] }));
  vi.stubGlobal("fetch", send);
  store().setShopper(shopper);
  store().addItem(item);
  expect(JSON.parse(send.mock.calls[0][1].body).currency).toBe("JPY");
});

it("keeps checkout loading until the newest cart request settles", async () => {
  const first = Promise.withResolvers<Response>();
  const second = Promise.withResolvers<Response>();
  vi.stubGlobal(
    "fetch",
    vi
      .fn()
      .mockReturnValueOnce(first.promise)
      .mockReturnValueOnce(second.promise),
  );
  store().setShopper(shopper);
  const older = store().loadCart();
  const newer = store().loadCart();
  first.resolve(Response.json({ items: [] }));
  await older;
  expect(store().isLoading).toBe(true);
  second.resolve(Response.json({ items: [{ productId: "sku", quantity: 1 }] }));
  await newer;
  expect(store().isLoading).toBe(false);
  expect(store().totalItems()).toBe(1);
});
