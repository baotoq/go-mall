import { z } from "zod";
import type { CartItem } from "./cart";

const guestKey = "gomall:guest-cart:v1";
const itemsSchema = z.array(
  z.object({
    id: z.string().min(1),
    name: z.string(),
    imageUrl: z.string(),
    currency: z
      .string()
      .regex(/^[A-Z]{3}$/)
      .optional(),
    priceCents: z.number().int().nonnegative(),
    quantity: z.number().int().positive(),
  }),
);

export function readGuestCart(): CartItem[] {
  try {
    const parsed = itemsSchema.safeParse(
      JSON.parse(sessionStorage.getItem(guestKey) ?? "[]"),
    );
    return parsed.success ? parsed.data : [];
  } catch {
    return [];
  }
}
export function saveGuestCart(items: CartItem[]) {
  try {
    if (items.length) sessionStorage.setItem(guestKey, JSON.stringify(items));
    else sessionStorage.removeItem(guestKey);
  } catch {
    // Storage may be disabled. Keep the in-memory cart for this visit.
  }
}
