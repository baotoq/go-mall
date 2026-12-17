"use server";

import { z } from "zod";
import { auth } from "@/auth";
import { getCart } from "@/lib/api";
import { PROTOBUF_JSON } from "@/lib/kratos";
import { orderReceiptSchema, orderURL } from "@/lib/orders";

export async function placeOrder(cartSessionId: string) {
  const session = await auth();
  const userId = session?.user?.id;
  const token = session?.access_token;
  if (!userId || !token || session.error) {
    return { error: "Sign in again to place your order." };
  }

  if (!z.uuid().safeParse(cartSessionId).success) {
    return { error: "Your cart is empty." };
  }
  const cart = await getCart(cartSessionId, token);
  if (!cart?.items.length) {
    return { error: "Your cart is empty or temporarily unavailable." };
  }

  const currency = cart.items[0].currency;
  if (cart.items.some((item) => item.currency !== currency)) {
    return { error: "All items in your cart must use the same currency." };
  }

  try {
    const response = await fetch(orderURL, {
      method: "POST",
      headers: {
        Accept: PROTOBUF_JSON,
        Authorization: `Bearer ${token}`,
        "Content-Type": PROTOBUF_JSON,
      },
      body: JSON.stringify({
        user_id: userId,
        session_id: cartSessionId,
        currency,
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
    if (response.ok) {
      const order = orderReceiptSchema.safeParse(await response.json());
      if (order.success && order.data.userId === userId) {
        return { orderId: order.data.id };
      }
    }
  } catch {
    // The request may have reached the order service before the response was lost.
    return { error: "We couldn't confirm whether your order was placed." };
  }

  return { error: "We couldn't confirm whether your order was placed." };
}
