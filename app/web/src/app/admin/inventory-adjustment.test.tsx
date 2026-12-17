import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { InventoryAdjustment } from "./inventory-adjustment";

const adjust = vi.hoisted(() => vi.fn());
vi.mock("./inventory-actions", () => ({ adjustInventory: adjust }));

const product = "3d15551a-a1b1-4efb-98be-39b99a5c0b0a";
afterEach(() => {
  sessionStorage.clear();
  adjust.mockReset();
});

it("reuses the same operator adjustment after an unknown result and page reload", async () => {
  adjust
    .mockResolvedValueOnce({ status: "unconfirmed" })
    .mockResolvedValueOnce({ status: "ok", stock: 9 });
  const enter = async () => {
    await userEvent.type(screen.getByRole("textbox"), "3");
    await userEvent.click(
      screen.getByRole("button", { name: "Record stock change" }),
    );
  };
  const first = render(<InventoryAdjustment product={product} stock={6} />);
  await enter();
  await screen.findByText(/Result unknown/);
  first.unmount();

  render(<InventoryAdjustment product={product} stock={6} />);
  await enter();
  await waitFor(() =>
    expect(screen.getByRole("status").textContent).toContain(
      "Balance after this operation: 9.",
    ),
  );
  expect(adjust).toHaveBeenCalledTimes(2);
  expect(adjust.mock.calls[0]).toEqual(adjust.mock.calls[1]);
  expect(adjust.mock.calls[1]).toEqual([
    product,
    expect.stringMatching(/^[\da-f-]{36}$/),
    3,
  ]);
  expect(sessionStorage.length).toBe(0);
});
