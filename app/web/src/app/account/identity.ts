import { redirect } from "next/navigation";
import { z } from "zod";
import { auth } from "@/auth";
import { displayCurrencies, localePattern } from "@/lib/display-currency";

const service = process.env.IDENTITY_API_URL ?? "http://127.0.0.1:8005";
export const profileSchema = z.object({
  displayName: z.string().max(100),
  locale: z.string().regex(localePattern),
  displayCurrency: z
    .union([z.literal(""), z.enum(displayCurrencies)])
    .default(""),
});
export const addressSchema = z.object({
  recipient: z.string().trim().min(1).max(100),
  line1: z.string().trim().min(1).max(160),
  line2: z.string().trim().max(160),
  city: z.string().trim().min(1).max(100),
  region: z.string().trim().max(100),
  postalCode: z.string().trim().max(24),
  country: z
    .string()
    .trim()
    .toUpperCase()
    .regex(/^[A-Z]{2}$/),
});
export const listSchema = z.object({
  addresses: z.array(addressSchema.extend({ id: z.uuid() })),
});

export async function accountClient() {
  const session = await auth();
  if (!session?.access_token || session.error)
    redirect("/signin?callbackUrl=/account");
  return identityRequest(session.access_token);
}

function identityRequest(token: string, timeout = 5000) {
  return async (path: string, method = "GET", data?: unknown) => {
    try {
      return await fetch(`${service}/v1/me${path}`, {
        method,
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${token}`,
        },
        body: data === undefined ? undefined : JSON.stringify(data),
        cache: "no-store",
        redirect: "error",
        signal: AbortSignal.timeout(timeout),
      });
    } catch {
      return null;
    }
  };
}

export async function loadDisplayPreferences(token: string) {
  const response = await identityRequest(token, 750)("");
  const profile = profileSchema.safeParse(
    response?.ok ? await response.json().catch(() => null) : null,
  );
  if (!profile.success) return {};
  return {
    locale: profile.data.locale,
    currency: profile.data.displayCurrency,
  };
}
