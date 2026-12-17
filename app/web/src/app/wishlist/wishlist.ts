import { z } from "zod";

const item = z.object({ product_id: z.uuid() });
const response = z.object({
  items: z.array(item),
  next_before: z.string().regex(/^\d+$/).optional(),
});

export async function wishlistFetch(token: string, path = "", method = "GET") {
  const base = process.env.WISHLIST_API_URL || "http://127.0.0.1:8014";
  try {
    return await fetch(`${base}/v1/wishlist${path}`, {
      method,
      cache: "no-store",
      headers: { Authorization: `Bearer ${token}` },
      redirect: "error",
      signal: AbortSignal.timeout(5000),
    });
  } catch {
    return null;
  }
}

export async function savedProducts(token: string, before: string | null) {
  try {
    const res = await wishlistFetch(
      token,
      before ? `?before=${encodeURIComponent(before)}` : "",
    );
    return res?.ok ? response.parse(await res.json()) : null;
  } catch {
    return null;
  }
}

export async function isSaved(token: string, raw: string) {
  const productId = z.uuid().safeParse(raw);
  if (!productId.success) return null;
  try {
    const res = await wishlistFetch(token, `/${productId.data}`);
    return res?.ok
      ? z.object({ saved: z.boolean() }).parse(await res.json()).saved
      : null;
  } catch {
    return null;
  }
}
