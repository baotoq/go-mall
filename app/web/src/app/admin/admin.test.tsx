// @vitest-environment node

import { generateKeyPair, SignJWT } from "jose";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { operator } from "./access";
import { perform } from "./actions";
import AdminPage from "./page";

const runtime = vi.hoisted(() => ({
  auth: vi.fn(),
  key: undefined as CryptoKey | undefined,
  revalidate: vi.fn(),
}));
vi.mock("@/auth", () => ({ auth: runtime.auth }));
vi.mock("next/cache", () => ({ revalidatePath: runtime.revalidate }));
vi.mock("jose", async (actual) => ({
  ...(await actual<typeof import("jose")>()),
  createRemoteJWKSet: () => async () => runtime.key,
}));

const issuer = "https://keycloak.fixture.invalid/realms/gomall";
const subject = "fictional-operator";
const id = "6f538fd9-de64-45e0-9fb6-a9cc8ab4e0cd";
let signing: CryptoKey;

beforeAll(async () => {
  const keys = await generateKeyPair("RS256");
  runtime.key = keys.publicKey;
  signing = keys.privateKey;
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
  vi.clearAllMocks();
});
async function login(
  roles: string[],
  options: { audience?: string; expiry?: string; signedSubject?: string } = {},
) {
  vi.stubEnv("KEYCLOAK_INTERNAL_URL", "https://keycloak.fixture.invalid");
  vi.stubEnv("ADMIN_KEYCLOAK_ISSUER", issuer);
  vi.stubEnv(
    "ADMIN_KEYCLOAK_JWKS_URL",
    `${issuer}/protocol/openid-connect/certs`,
  );
  const token = await new SignJWT({ realm_access: { roles } })
    .setProtectedHeader({ alg: "RS256" })
    .setIssuer(issuer)
    .setAudience(options.audience ?? "gomall-admin")
    .setSubject(options.signedSubject ?? subject)
    .setExpirationTime(options.expiry ?? "5m")
    .sign(signing);
  runtime.auth.mockResolvedValue({
    user: { id: subject },
    access_token: token,
  });
  return token;
}
function form(entries: Record<string, string>): FormData {
  const f = new FormData();
  for (const [key, val] of Object.entries(entries)) f.set(key, val);
  return f;
}

describe("server-side admin authorization", () => {
  it("renders no private data for a verified shopper", async () => {
    await login(["customer"]);
    const fetcher = vi.fn();
    vi.stubGlobal("fetch", fetcher);
    const page = await AdminPage({
      searchParams: Promise.resolve({ order: id }),
    });
    expect(renderToStaticMarkup(page)).toMatch(
      /sign in with an authorized operator/i,
    );
    expect(fetcher).not.toHaveBeenCalled();
  });

  it.each([
    { audience: "gomall-wishlist" },
    { signedSubject: "other-user" },
    { expiry: "-5m" },
  ])(
    "rejects a signed token outside the operator session scope (%o)",
    async (options) => {
      await login(["gomall-admin", "order-admin"], options);
      expect(await operator()).toBeNull();
    },
  );

  it.each([
    "save-product",
    "save-category",
    "moderate-review",
    "issue-coupon",
    "approve-return",
    "receive-return",
  ])("does not forward %s without its specific role", async (operation) => {
    await login(["gomall-admin"]);
    const fetcher = vi.fn();
    vi.stubGlobal("fetch", fetcher);
    expect(await perform(null, form({ operation, id }))).toBe("denied");
    expect(fetcher).not.toHaveBeenCalled();
  });

  it("forwards a review decision only with a verified moderator token", async () => {
    const token = await login(["gomall-admin", "review-moderator"]);
    vi.stubEnv("REVIEW_API_URL", "https://reviews.fixture.invalid");
    const fetcher = vi
      .fn()
      .mockResolvedValue(new Response(null, { status: 204 }));
    vi.stubGlobal("fetch", fetcher);
    expect(
      await perform(
        null,
        form({ operation: "moderate-review", id, decision: "approved" }),
      ),
    ).toBe("ok");
    expect(fetcher).toHaveBeenCalledWith(
      new URL(`https://reviews.fixture.invalid/v1/moderation/reviews/${id}`),
      expect.objectContaining({
        method: "POST",
        cache: "no-store",
        redirect: "error",
        headers: expect.objectContaining({ Authorization: `Bearer ${token}` }),
        body: JSON.stringify({ decision: "approved" }),
      }),
    );
  });

  it("rejects a receipt submission without explicit physical-receipt confirmation", async () => {
    await login(["gomall-admin", "returns-admin"]);
    const fetcher = vi.fn();
    vi.stubGlobal("fetch", fetcher);
    expect(await perform(null, form({ operation: "receive-return", id }))).toBe(
      "invalid",
    );
    expect(fetcher).not.toHaveBeenCalled();
  });

  it("a Catalog edit preserves stock and drops unexpected form fields", async () => {
    await login(["gomall-admin", "catalog-admin"]);
    vi.stubEnv("CATALOG_API_URL", "https://catalog.fixture.invalid");
    const fetcher = vi
      .fn()
      .mockResolvedValue(new Response(null, { status: 204 }));
    vi.stubGlobal("fetch", fetcher);
    expect(
      await perform(
        null,
        form({
          operation: "save-product",
          id,
          name: "Fixture",
          slug: "fixture",
          description: "",
          priceCents: "1250",
          currency: "USD",
          theme: "dark",
          categoryId: "",
          imageUrl: "",
          stock: "123",
        }),
      ),
    ).toBe("ok");
    const sent = JSON.parse(fetcher.mock.calls[0][1].body);
    expect(sent).toMatchObject({ preserveStock: true, priceCents: "1250" });
    expect(sent).not.toHaveProperty("stock");
  });
});
