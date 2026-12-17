"use server";

import { z } from "zod";
import { auth } from "@/auth";
import { getCart } from "@/lib/api";
import {
  type DisplayPreference,
  displayCurrencies,
  localePattern,
} from "@/lib/display-currency";
import { PROTOBUF_JSON } from "@/lib/kratos";
import { getOrderReceipt, orderURL } from "@/lib/orders";

const cents = z.coerce.number().int().nonnegative();
const couponPattern = /^[A-Z0-9][A-Z0-9_-]{2,31}$/;
const tokenPattern = /^[a-f0-9]{64}$/;
const fxQuoteSchema = z
  .object({
    fx_display_currency: z.enum(displayCurrencies),
    fx_display_minor_units: z.string().regex(/^\d{1,19}$/),
    fx_display_fraction_digits: z.coerce.number().int().min(0).max(3),
    fx_expires_at: z.iso.datetime({ offset: true }),
    fx_quote_token: z.string().regex(tokenPattern),
  })
  .transform((q) => ({
    currency: q.fx_display_currency,
    amount: q.fx_display_minor_units,
    fractionDigits: q.fx_display_fraction_digits,
    expiresAt: q.fx_expires_at,
    quoteToken: q.fx_quote_token,
  }));
const quoteSchema = z
  .object({
    currency: z.string().regex(/^[A-Z]{3}$/),
    subtotal_cents: cents,
    tax_cents: cents,
    discount_cents: cents.default(0),
    coupon_code: z.string().default(""),
    coupon_quote_token: z.string().default(""),
    shipping_cents: cents,
    total_cents: cents,
    fx_display_currency: z.unknown().optional(),
    fx_display_minor_units: z.unknown().optional(),
    fx_display_fraction_digits: z.unknown().optional(),
    fx_expires_at: z.unknown().optional(),
    fx_quote_token: z.unknown().optional(),
  })
  .refine(
    (q) =>
      q.discount_cents <= q.subtotal_cents &&
      q.total_cents ===
        q.subtotal_cents - q.discount_cents + q.tax_cents + q.shipping_cents &&
      (q.discount_cents > 0
        ? couponPattern.test(q.coupon_code) &&
          tokenPattern.test(q.coupon_quote_token)
        : q.coupon_code === "" && q.coupon_quote_token === ""),
  )
  .transform((q) => ({
    ...(q.fx_display_currency ? { fx: fxQuoteSchema.safeParse(q).data } : {}),
    currency: q.currency,
    subtotalCents: q.subtotal_cents,
    taxCents: q.tax_cents,
    discountCents: q.discount_cents,
    couponCode: q.coupon_code,
    couponQuoteToken: q.coupon_quote_token,
    shippingCents: q.shipping_cents,
    totalCents: q.total_cents,
  }));

export type PriceQuote = z.infer<typeof quoteSchema>;

export async function placeOrder(
  cartSessionId: string,
  checkoutId: string,
  expectedTotalCents?: number,
  coupon?: { code: string; quoteToken?: string },
  display?: DisplayPreference & { quoteToken?: string },
) {
  const session = await auth();
  const userId = session?.user?.id;
  const token = session?.access_token;
  if (!userId || !token || session.error) {
    return { error: "Sign in again to place your order." };
  }

  if (!z.uuid().safeParse(checkoutId).success)
    return { error: "Invalid checkout ID." };
  if (!z.uuid().safeParse(cartSessionId).success) {
    return { error: "Your cart is empty." };
  }
  const code = z
    .string()
    .trim()
    .toUpperCase()
    .safeParse(coupon?.code ?? "");
  if (!code.success || (code.data !== "" && !couponPattern.test(code.data))) {
    return { error: "Enter a valid coupon code." };
  }
  if (
    coupon?.quoteToken &&
    !z.string().regex(tokenPattern).safeParse(coupon.quoteToken).success
  ) {
    return { error: "Review the coupon total before placing your order." };
  }
  const displayRequest = z
    .object({
      currency: z.union([z.literal(""), z.enum(displayCurrencies)]).optional(),
      locale: z.string().regex(localePattern).optional(),
      quoteToken: z.string().regex(tokenPattern).optional(),
    })
    .safeParse(display ?? {});
  if (!displayRequest.success) {
    return { error: "Select a supported display currency and locale." };
  }
  const cart = await getCart(cartSessionId, token);
  if (!cart?.items.length) {
    return { error: "Your cart is empty or temporarily unavailable." };
  }

  const currency = cart.items[0].currency;
  if (!/^[A-Z]{3}$/.test(currency)) {
    return { error: "An item has an invalid currency. Review your cart." };
  }
  if (cart.items.some((item) => item.currency !== currency)) {
    return { error: "All items in your cart must use the same currency." };
  }

  if (
    displayRequest.data.currency &&
    displayRequest.data.currency === currency
  ) {
    return {
      error:
        "This cart is already in that currency. Select Order currency to continue.",
    };
  }

  try {
    const response = await fetch(`${orderURL}/checkout`, {
      method: "POST",
      headers: {
        Accept: PROTOBUF_JSON,
        Authorization: `Bearer ${token}`,
        "Content-Type": PROTOBUF_JSON,
      },
      body: JSON.stringify({
        idempotency_key: checkoutId,
        user_id: userId,
        session_id: cartSessionId,
        currency,
        expected_total_cents: expectedTotalCents,
        coupon_code: code.data || undefined,
        coupon_quote_token: coupon?.quoteToken,
        display_currency: displayRequest.data.currency || undefined,
        display_locale: displayRequest.data.locale,
        fx_quote_token: displayRequest.data.quoteToken,
        items: cart.items.map((item) => ({
          product_id: item.productId,
          name: item.name,
          price_cents: item.priceCents,
          image_url: item.imageUrl,
          quantity: item.quantity,
        })),
      }),
      signal: AbortSignal.timeout(5_000),
    });
    const requestedDisplay =
      displayRequest.data.currency !== currency
        ? displayRequest.data.currency || undefined
        : undefined;
    if (response.ok) {
      const accepted = z
        .object({ checkoutId: z.literal(checkoutId) })
        .safeParse(await response.json());
      if (accepted.success) return { checkoutId };
    } else if (response.status === 501) {
      return { error: "Checkout is disabled. Your cart has been kept." };
    } else if (response.status === 409 || response.status === 503) {
      // Only these explicit rejections are known to precede persistence.
      // Unknown gateway errors still leave the outcome ambiguous.
      const failure = z
        .object({ reason: z.string(), metadata: z.unknown().optional() })
        .safeParse(await response.json());
      if (failure.success) {
        if (
          response.status === 409 &&
          failure.data.reason === "PRICE_CONFIRMATION_REQUIRED"
        ) {
          const quote = quoteSchema.safeParse(failure.data.metadata);
          if (
            quote.success &&
            quote.data.currency === currency &&
            quote.data.couponCode === code.data &&
            quote.data.fx?.currency === requestedDisplay
          )
            return { quote: quote.data };
          return {
            error: "We couldn't verify the order total. Review your cart.",
          };
        }
        if (
          response.status === 409 &&
          failure.data.reason === "FX_UNAVAILABLE"
        ) {
          return {
            error:
              "That display rate is unavailable or expired. Select another currency or use the order currency.",
          };
        }
        if (
          response.status === 409 &&
          failure.data.reason === "COUPON_UNAVAILABLE"
        ) {
          return {
            error:
              "That coupon is no longer available for this cart. Use another code or remove it and review your total.",
          };
        }
        if (
          response.status === 503 &&
          failure.data.reason === "PROMOTIONS_UNAVAILABLE"
        ) {
          return {
            error: "We couldn't check the coupon. Try again in a moment.",
          };
        }
        if (
          response.status === 409 &&
          failure.data.reason === "PRICE_MISMATCH"
        ) {
          return {
            error:
              "A price changed. Remove and re-add the item before checking out.",
          };
        }
        if (
          response.status === 409 &&
          failure.data.reason === "PRODUCT_UNAVAILABLE"
        ) {
          return { error: "An item is no longer available. Review your cart." };
        }
        if (
          response.status === 503 &&
          failure.data.reason === "CATALOG_UNAVAILABLE"
        ) {
          return { error: "We couldn't check prices. Try again in a moment." };
        }
      }
    }
  } catch {
    // The request may have reached the order service before the response was lost.
  }
  return {
    uncertain: true,
    error: "We couldn't confirm whether your order was placed.",
  };
}

const progressSchema = z.object({
  state: z.string(),
  orderId: z.string().optional(),
  paymentId: z.string().optional(),
});

export async function checkoutStatus(checkoutId: string) {
  const session = await auth();
  const token = session?.access_token;
  const user = session?.user?.id;
  if (
    !token ||
    !user ||
    session.error ||
    !z.uuid().safeParse(checkoutId).success
  )
    return { state: "UNAVAILABLE" } as const;
  try {
    const response = await fetch(`${orderURL}/checkout/${checkoutId}`, {
      headers: { Accept: PROTOBUF_JSON, Authorization: `Bearer ${token}` },
      cache: "no-store",
      signal: AbortSignal.timeout(5000),
    });
    if (response.status === 404) return { state: "MISSING" } as const;
    if (!response.ok) return { state: "UNAVAILABLE" } as const;
    const { state, orderId, paymentId } = progressSchema.parse(
      await response.json(),
    );
    if (state === "FAILED") return { state } as const;
    if (state === "COMPLETED" && orderId && paymentId) {
      const order = await getOrderReceipt(orderId, user, token);
      if (
        order?.id === orderId &&
        order.paymentId === paymentId &&
        ["PAID", "SHIPPED", "DELIVERED"].includes(order.status ?? "")
      ) {
        const cart = order.sessionId
          ? await getCart(order.sessionId, token)
          : null;
        const unchanged =
          cart &&
          order.items?.length === cart.items.length &&
          order.items.every((line) =>
            cart.items.some(
              (item) =>
                item.productId === line.productId &&
                item.quantity === line.quantity &&
                item.currency === line.currency &&
                item.priceCents === line.priceCents,
            ),
          );
        return {
          state,
          orderId,
          sessionId: unchanged ? order.sessionId : undefined,
          items: order.items,
        } as const;
      }
    }
    if (
      [
        "FAILED_AFTER_PIVOT",
        "FAILED_COMPENSATION",
        "PAYMENT_RECONCILIATION",
        "CANCELED",
        "TERMINATED",
      ].includes(state)
    )
      return { state: "RECONCILING" } as const;
    return { state: "PENDING" } as const;
  } catch {
    return { state: "UNAVAILABLE" } as const;
  }
}
