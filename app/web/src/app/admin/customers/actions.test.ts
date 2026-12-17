import { afterEach, describe, expect, it, vi } from "vitest";
import { operator } from "../access";
import { lookupCustomer } from "./actions";

vi.mock("../access", () => ({ operator: vi.fn() }));

const roles = new Set(["gomall-admin", "customer-support-admin"]);
const id = "12345678-1234-4234-8234-123456789abc";
const lookupForm = (value: string) => {
  const form = new FormData();
  form.set("subject", value);
  return form;
};

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

describe("customer support lookup", () => {
  it("does not call Identity without both the role and a verified case", async () => {
    const fetch = vi.fn();
    vi.stubGlobal("fetch", fetch);
    vi.mocked(operator).mockResolvedValueOnce({
      token: "test",
      roles,
      hasCustomerScope: false,
    });
    expect(await lookupCustomer(null, lookupForm(id))).toEqual({
      status: "denied",
    });
    vi.mocked(operator).mockResolvedValueOnce({
      token: "test",
      roles: new Set(["gomall-admin"]),
      hasCustomerScope: true,
    });
    expect(await lookupCustomer(null, lookupForm(id))).toEqual({
      status: "denied",
    });
    expect(fetch).not.toHaveBeenCalled();
  });

  it("posts exact subject in the body, not the URL, and returns only the redaction", async () => {
    const fetch = vi
      .fn()
      .mockResolvedValue(
        new Response(JSON.stringify({ locale: "vi", hasAddresses: true })),
      );
    vi.stubGlobal("fetch", fetch);
    vi.mocked(operator).mockResolvedValue({
      token: "test",
      roles,
      hasCustomerScope: true,
    });
    expect(await lookupCustomer(null, lookupForm(id.toUpperCase()))).toEqual({
      status: "invalid",
    });
    expect(fetch).not.toHaveBeenCalled();
    expect(await lookupCustomer(null, lookupForm(id))).toEqual({
      status: "ok",
      summary: { locale: "vi", hasAddresses: true },
    });
    const [url, request] = fetch.mock.calls[0];
    expect(String(url)).toMatch(/\/v1\/admin\/customers\/lookup$/);
    expect(String(url)).not.toContain(id);
    expect(request).toMatchObject({
      method: "POST",
      body: JSON.stringify({ subject: id }),
      cache: "no-store",
      redirect: "error",
    });
  });

  it("rejects unexpected sensitive response fields", async () => {
    vi.stubGlobal(
      "fetch",
      vi
        .fn()
        .mockResolvedValue(
          new Response(
            JSON.stringify({
              locale: "vi",
              hasAddresses: true,
              address: "secret",
            }),
          ),
        ),
    );
    vi.mocked(operator).mockResolvedValue({
      token: "test",
      roles,
      hasCustomerScope: true,
    });
    expect(await lookupCustomer(null, lookupForm(id))).toEqual({
      status: "unconfirmed",
    });
  });
});
