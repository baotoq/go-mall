import { fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, expect, it } from "vitest";
import { RecentlyViewed } from "./recently-viewed";

const key = "go-mall:recently-viewed:v1";
const product = (id: string) => ({ id, name: `Product ${id}` });

beforeEach(() => localStorage.clear());

it("remembers visited products across mounts and excludes the current product from its own history", () => {
  const first = render(<RecentlyViewed current={product("a")} />);
  expect(screen.queryByRole("region")).toBeNull();
  first.unmount();

  const second = render(<RecentlyViewed current={product("b")} />);
  const history = screen.getByRole("region", { name: "Recently viewed" });
  expect(
    within(history)
      .getByRole("link", { name: "Product a" })
      .getAttribute("href"),
  ).toBe("/products/a");
  expect(within(history).queryByRole("link", { name: "Product b" })).toBeNull();
  second.unmount();

  render(<RecentlyViewed />);
  expect(screen.getAllByRole("link").map((link) => link.textContent)).toEqual([
    "Product b",
    "Product a",
  ]);
});

it("moves revisits to the front and keeps only five unique products", () => {
  const view = render(<RecentlyViewed current={product("a")} />);
  for (const id of ["b", "c", "d", "e", "a", "f"]) {
    view.rerender(<RecentlyViewed current={product(id)} />);
  }
  view.rerender(<RecentlyViewed />);
  expect(screen.getAllByRole("link").map((link) => link.textContent)).toEqual([
    "Product f",
    "Product a",
    "Product e",
    "Product d",
    "Product c",
  ]);
});

it("recovers from invalid stored data on the next product visit", () => {
  localStorage.setItem(key, "{not-json");
  const view = render(<RecentlyViewed />);
  expect(screen.queryByRole("region")).toBeNull();
  view.rerender(<RecentlyViewed current={product("a")} />);
  view.rerender(<RecentlyViewed />);
  expect(screen.getByRole("link", { name: "Product a" })).toBeDefined();
});

it("clears history for this browser", () => {
  const view = render(<RecentlyViewed current={product("a")} />);
  view.rerender(<RecentlyViewed />);
  fireEvent.click(screen.getByRole("button", { name: "Clear history" }));
  expect(screen.queryByRole("region")).toBeNull();
  expect(localStorage.getItem(key)).toBeNull();
});
