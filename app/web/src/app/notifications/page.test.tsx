import { render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import Page from "./page";

const auth = vi.hoisted(() => vi.fn());
vi.mock("@/auth", () => ({ auth }));
vi.mock("next/navigation", () => ({
  redirect: () => {
    throw new Error("sign-in");
  },
}));

afterEach(() => {
  vi.unstubAllGlobals();
  auth.mockReset();
});

it("loads notices using the signed-in server session", async () => {
  auth.mockResolvedValue({ user: { id: "me" }, access_token: "fixture" });
  const load = vi
    .fn()
    .mockResolvedValue(
      Response.json({
        notifications: [
          {
            id: "n1",
            title: "Order confirmed",
            body: "Order A",
            created_at: "2026-12-01T00:00:00Z",
          },
        ],
      }),
    );
  vi.stubGlobal("fetch", load);
  render(await Page());
  expect(screen.getByText("Order confirmed")).toBeTruthy();
  expect(load).toHaveBeenCalledWith(
    expect.stringMatching(/\/v1\/notifications$/),
    expect.objectContaining({
      cache: "no-store",
      headers: { Authorization: "Bearer fixture" },
    }),
  );
});

it("does not fetch personal notices for a guest", async () => {
  auth.mockResolvedValue(null);
  const load = vi.fn();
  vi.stubGlobal("fetch", load);
  await expect(Page()).rejects.toThrow("sign-in");
  expect(load).not.toHaveBeenCalled();
});

it("distinguishes an unavailable inbox from an empty inbox", async () => {
  auth.mockResolvedValue({ user: { id: "me" }, access_token: "fixture" });
  vi.stubGlobal(
    "fetch",
    vi.fn().mockResolvedValue(new Response(null, { status: 503 })),
  );
  render(await Page());
  expect(screen.getByRole("alert").textContent).toContain("unavailable");
});
