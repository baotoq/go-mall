"use client";

import { Loader2 } from "lucide-react";
import { useRouter } from "next/navigation";
import { useEffect, useRef, useState, useTransition } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  type DisplayPreference,
  displayCurrencies,
} from "@/lib/display-currency";
import { useCartStore } from "@/store/cart";
import { type PriceQuote, placeOrder } from "./actions";
import { OrderSummary } from "./order-summary";

export function CheckoutClient({
  display = {},
}: {
  display?: DisplayPreference;
}) {
  const router = useRouter();
  const { items, isLoading, loadCart, clearCart } = useCartStore();
  const [submitError, setSubmitError] = useState<string>();
  const [pending, setPending] = useState<{
    items: typeof items;
    quote: PriceQuote;
  }>();
  const [couponCode, setCouponCode] = useState("");
  const [displayCurrency, setDisplayCurrency] = useState(
    display.currency ?? "",
  );
  const baseCurrency = items[0]?.currency ?? "USD";
  const previewFX = displayCurrency !== "" && displayCurrency !== baseCurrency;
  const normalizedCode = couponCode.trim().toUpperCase();
  const quote =
    pending?.items === items &&
    pending.quote.couponCode === normalizedCode &&
    pending.quote.fx?.currency === (previewFX ? displayCurrency : undefined)
      ? pending.quote
      : undefined;
  const [isSubmitting, startTransition] = useTransition();
  const submitted = useRef(false);

  useEffect(() => {
    loadCart();
  }, [loadCart]);

  async function submit() {
    setSubmitError(undefined);
    try {
      const id = localStorage.getItem("cart_session_id") ?? "";
      const coupon = normalizedCode
        ? { code: normalizedCode, quoteToken: quote?.couponQuoteToken }
        : undefined;
      const result =
        display.locale || displayCurrency
          ? await placeOrder(id, quote?.totalCents, coupon, {
              locale: display.locale,
              currency: previewFX ? displayCurrency : "",
              quoteToken: quote?.fx?.quoteToken,
            })
          : normalizedCode
            ? await placeOrder(id, quote?.totalCents, {
                code: normalizedCode,
                quoteToken: quote?.couponQuoteToken,
              })
            : quote
              ? await placeOrder(id, quote.totalCents)
              : await placeOrder(id);
      if (result.quote) {
        setPending({ items, quote: result.quote });
      } else if (result.orderId) {
        submitted.current = true;
        router.replace(`/checkout/success?id=${result.orderId}`);
        clearCart();
      } else {
        setPending(undefined);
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
        <div className="space-y-2">
          <label htmlFor="coupon-code" className="text-sm font-medium">
            Coupon code (optional)
          </label>
          <div className="flex gap-2">
            <Input
              id="coupon-code"
              value={couponCode}
              autoComplete="off"
              maxLength={32}
              disabled={isSubmitting}
              onChange={(event) => {
                setCouponCode(event.target.value);
                setPending(undefined);
                setSubmitError(undefined);
              }}
            />
            {couponCode && (
              <Button
                variant="outline"
                disabled={isSubmitting}
                onClick={() => {
                  setCouponCode("");
                  setPending(undefined);
                  setSubmitError(undefined);
                }}
              >
                Remove
              </Button>
            )}
          </div>
        </div>
        <div className="space-y-2 text-sm">
          <label htmlFor="display-currency" className="block font-medium">
            Display currency
          </label>
          <select
            id="display-currency"
            className="w-full rounded-lg border bg-background p-2"
            disabled={isSubmitting}
            value={displayCurrency}
            onChange={(event) => {
              setDisplayCurrency(event.target.value);
              setPending(undefined);
              setSubmitError(undefined);
            }}
          >
            <option value="">Order currency ({baseCurrency})</option>
            {displayCurrencies
              .filter(
                (code) => code !== baseCurrency || code === displayCurrency,
              )
              .map((code) => (
                <option key={code} value={code}>
                  {code}
                </option>
              ))}
          </select>
        </div>
        <OrderSummary items={items} quote={quote} locale={display.locale} />
        {quote && (
          <p role="status" className="text-sm">
            Review the updated total. Your order has not been placed yet.
          </p>
        )}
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
          {isSubmitting
            ? "Checking…"
            : quote
              ? "Confirm total and place order"
              : normalizedCode
                ? "Apply coupon"
                : previewFX
                  ? "Preview converted total"
                  : "Place order"}
        </Button>
      </div>
    </div>
  );
}
