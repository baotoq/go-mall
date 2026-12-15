import { describe, expect, it, vi } from "vitest";

vi.mock("next-auth", () => ({ default: vi.fn(() => ({ auth: vi.fn() })) }));
vi.mock("@/auth.config", () => ({ authConfig: {} }));

const { config } = await import("../../proxy");

describe("proxy.ts matcher", () => {
  const { matcher } = config;

  function matches(path: string): boolean {
    return matcher.some((pattern) => {
      const re = new RegExp(
        `^${pattern.replace(/:[^/]+\*/g, ".*").replace(/:[^/]+/g, "[^/]+")}$`,
      );
      return re.test(path);
    });
  }

  it("matches /cart", () => {
    expect(matches("/cart")).toBe(true);
  });

  it("matches /cart/anything", () => {
    expect(matches("/cart/items")).toBe(true);
  });

  it("leaves public storefront routes outside the cart matcher", () => {
    expect(matches("/products")).toBe(false);
  });
});
