import { z } from "zod";
import { PROTOBUF_JSON } from "./kratos";

export const orderURL = `${process.env.ORDER_API_URL ?? "http://localhost:8004"}/v1/orders`;

export const orderReceiptSchema = z.object({
  id: z.uuid(),
  userId: z.string(),
  totalCents: z.coerce.number().int().nonnegative(),
  currency: z.string().regex(/^[A-Z]{3}$/),
});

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
