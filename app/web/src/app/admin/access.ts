import { createRemoteJWKSet, jwtVerify } from "jose";
import { auth } from "@/auth";
import { validSupportSubject } from "./customers/subject";

const audience = "gomall-admin";
type Keys = ReturnType<typeof createRemoteJWKSet>;
let keys: { url: string; resolve: Keys } | undefined;
export type AdminSession = {
  token: string;
  roles: ReadonlySet<string>;
  hasCustomerScope: boolean;
};

export async function operator(): Promise<AdminSession | null> {
  const session = await auth();
  if (!session?.access_token || !session.user?.id || session.error) return null;

  try {
    const base = process.env.KEYCLOAK_INTERNAL_URL?.replace(/\/+$/, "");
    const issuer =
      process.env.ADMIN_KEYCLOAK_ISSUER || (base && `${base}/realms/gomall`);
    if (!issuer) return null;
    const jwks = new URL(
      process.env.ADMIN_KEYCLOAK_JWKS_URL ||
        `${base ? `${base}/realms/gomall` : issuer}/protocol/openid-connect/certs`,
    );
    if (
      jwks.username ||
      jwks.password ||
      (jwks.protocol !== "https:" &&
        !(
          jwks.protocol === "http:" &&
          ["localhost", "127.0.0.1", "[::1]"].includes(jwks.hostname)
        ))
    )
      return null;
    if (keys?.url !== jwks.href) {
      keys = {
        url: jwks.href,
        resolve: createRemoteJWKSet(jwks, { timeoutDuration: 2500 }),
      };
    }
    const { payload } = await jwtVerify(session.access_token, keys.resolve, {
      issuer,
      audience,
      algorithms: ["RS256"],
      requiredClaims: ["sub", "exp"],
    });
    if (payload.sub !== session.user.id) return null;
    const realm = payload.realm_access as { roles?: unknown } | undefined;
    if (!Array.isArray(realm?.roles) || !realm.roles.includes(audience))
      return null;
    const roles = new Set<string>();
    for (const role of realm.roles) {
      if (typeof role === "string") roles.add(role);
    }
    return {
      token: session.access_token,
      roles,
      hasCustomerScope:
        roles.has("customer-support-admin") &&
        Array.isArray(payload.aud) &&
        payload.aud.includes("gomall-identity") &&
        validSupportSubject(payload.commerce_support_subject),
    };
  } catch {
    // Invalid/expired credentials and verification failures both fail closed.
    return null;
  }
}
