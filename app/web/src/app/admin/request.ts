import { z } from "zod";
import { PROTOBUF_JSON } from "@/lib/kratos";
import type { AdminSession } from "./access";

const services = {
  identity: () => process.env.IDENTITY_API_URL ?? "http://127.0.0.1:8005",
  catalog: () =>
    process.env.CATALOG_API_URL ??
    process.env.NEXT_PUBLIC_API_URL ??
    "http://127.0.0.1:8001",
  order: () => process.env.ORDER_API_URL ?? "http://127.0.0.1:8004",
  reviews: () => process.env.REVIEW_API_URL ?? "http://127.0.0.1:8013",
  returns: () => process.env.RETURNS_API_URL ?? "http://127.0.0.1:8016",
} as const;

export type Result =
  "ok" | "invalid" | "denied" | "missing" | "conflict" | "unconfirmed";
export const id = z.uuid();
export const uuid = (value: unknown) => {
  const candidate = id.safeParse(value);
  return candidate.success ? candidate.data : null;
};

export async function request(
  session: AdminSession,
  permission: string,
  service: keyof typeof services,
  path: `/v1/${string}`,
  method = "GET",
  body?: object,
): Promise<Response | null> {
  if (!session.roles.has(permission)) return null;
  try {
    const base = new URL(services[service]());
    if (
      !(
        base.protocol === "https:" ||
        (base.protocol === "http:" &&
          ["localhost", "127.0.0.1", "[::1]"].includes(base.hostname))
      ) ||
      base.username ||
      base.password
    )
      return null;
    const url = new URL(path, base);
    if (url.origin !== base.origin) return null;
    const type =
      service === "catalog" || service === "order"
        ? PROTOBUF_JSON
        : "application/json";
    return await fetch(url, {
      method,
      cache: "no-store",
      redirect: "error",
      signal: AbortSignal.timeout(4000),
      headers: {
        Accept: type,
        ...(body === undefined ? {} : { "Content-Type": type }),
        Authorization: `Bearer ${session.token}`,
      },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    return null;
  }
}

export function outcome(result: Response | null): Result {
  if (result?.ok) return "ok";
  switch (result?.status) {
    case 400:
      return "invalid";
    case 401:
    case 403:
      return "denied";
    case 404:
      return "missing";
    case 409:
      return "conflict";
    default:
      return "unconfirmed";
  }
}

export async function data<T>(response: Response | null, schema: z.ZodType<T>) {
  if (!response?.ok) return null;
  const val = schema.safeParse(await response.json().catch(() => null));
  return val.success ? val.data : null;
}
