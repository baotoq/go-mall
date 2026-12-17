import { z } from "zod";
import { displayCurrencies, localePattern } from "./display-currency";
import { PROTOBUF_JSON } from "./kratos";

export const orderURL = `${process.env.ORDER_API_URL ?? "http://localhost:8004"}/v1/orders`;

const fxQuoteSchema = z.object({
  displayCurrency: z.enum(displayCurrencies),
  displayMinorUnits: z.coerce
    .string()
    .regex(/^\d{1,19}$/)
    .default("0"),
  displayFractionDigits: z.number().int().min(0).max(3).default(0),
  baseCurrency: z.string().regex(/^[A-Z]{3}$/),
  baseMinorUnits: z.coerce.number().int().nonnegative().default(0),
  baseFractionDigits: z.number().int().min(0).max(3).default(0),
});

export const orderReceiptSchema = z
  .object({
    id: z.uuid(),
    userId: z.string(),
    status: z.string().optional(),
    paymentId: z.string().optional(),
    sessionId: z.string().optional(),
    items: z
      .array(
        z.object({
          productId: z.string(),
          quantity: z.number().int(),
          priceCents: z.coerce.number().int(),
          currency: z.string(),
        }),
      )
      .optional(),
    totalCents: z.coerce.number().int().nonnegative(),
    subtotalCents: z.coerce.number().int().nonnegative().optional(),
    discountCents: z.coerce.number().int().nonnegative().default(0),
    couponCode: z.string().default(""),
    taxCents: z.coerce.number().int().nonnegative().default(0),
    shippingCents: z.coerce.number().int().nonnegative().default(0),
    currency: z.string().regex(/^[A-Z]{3}$/),
    displayLocale: z
      .union([z.literal(""), z.string().regex(localePattern)])
      .optional(),
    fxQuote: fxQuoteSchema.nullish(),
  })
  .refine(
    (order) =>
      !order.fxQuote ||
      (order.fxQuote.baseCurrency === order.currency &&
        order.fxQuote.baseMinorUnits === order.totalCents &&
        order.fxQuote.displayCurrency !== order.currency),
  );

export async function getOrderReceipt(
  id: string,
  userId: string,
  token: string,
) {
  if (!z.uuid().safeParse(id).success) return null;

  try {
    const response = await fetch(`${orderURL}/${id}`, {
      cache: "no-store",
      headers: { Accept: PROTOBUF_JSON, Authorization: `Bearer ${token}` },
      signal: AbortSignal.timeout(5_000),
    });
    if (!response.ok) return null;

    const order = orderReceiptSchema.safeParse(await response.json());
    return order.success && order.data.userId === userId ? order.data : null;
  } catch {
    return null;
  }
}
