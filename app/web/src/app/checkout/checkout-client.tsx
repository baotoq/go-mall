"use client";

import { Loader2 } from "lucide-react";
import { useRouter } from "next/navigation";
import { useEffect, useRef, useState, useTransition } from "react";
import { Button } from "@/components/ui/button";
import { useCartStore } from "@/store/cart";
import { placeOrder } from "./actions";
import { OrderSummary } from "./order-summary";

export function CheckoutClient() {
  const router = useRouter();
  const { items, isLoading, loadCart, clearCart } = useCartStore();
  const [submitError, setSubmitError] = useState<string>();
  const [isSubmitting, startTransition] = useTransition();
  const submitted = useRef(false);

  useEffect(() => {
    loadCart();
  }, [loadCart]);

  async function submit() {
    setSubmitError(undefined);
    try {
      const result = await placeOrder(
        localStorage.getItem("cart_session_id") ?? "",
      );
      if (result.orderId) {
        submitted.current = true;
        router.replace(`/checkout/success?id=${result.orderId}`);
        clearCart();
      } else {
        setSubmitError(result.error);
      }
    } catch {
      setSubmitError("We couldn't confirm whether your order was placed.");
    }
  }

  useEffect(() => {
    if (
      !isLoading &&
      !isSubmitting &&
      !submitted.current &&
      items.length === 0
    ) {
      router.replace("/cart");
    }
  }, [isLoading, isSubmitting, items.length, router]);

  if (isLoading) {
    return (
      <div className="flex-1 flex items-center justify-center py-24">
        <Loader2 className="size-8 animate-spin text-muted-foreground" />
      </div>
    );
  }

  return (
    <div className="flex-1 py-8 px-4">
      <div className="mx-auto max-w-xl space-y-6">
        <h1 className="text-3xl font-bold">Checkout</h1>
        <OrderSummary items={items} />
        {submitError && (
          <p role="alert" className="text-sm text-destructive">
            {submitError}
          </p>
        )}
        <p className="text-sm text-muted-foreground">
          Placing an order does not charge you.
        </p>
        <Button
          size="lg"
          className="w-full"
          disabled={isSubmitting || items.length === 0}
          onClick={() => startTransition(submit)}
        >
          {isSubmitting ? "Placing order…" : "Place order"}
        </Button>
      </div>
    </div>
  );
}
