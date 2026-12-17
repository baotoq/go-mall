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
import { checkoutStatus, type PriceQuote, placeOrder } from "./actions";
import { OrderSummary } from "./order-summary";

function storageKey(owner: string | undefined, cart: string) {
  return `gomall:checkout:${owner}:${cart}`;
}

export function CheckoutClient({
  display = {},
}: {
  display?: DisplayPreference;
}) {
  const router = useRouter();
  const { items, isLoading, loadCart, clearCart, shopper } = useCartStore();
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

  const [checkout, setCheckout] = useState<string>();
  const [progress, setProgress] = useState("Checking your order…");
  const busy = isSubmitting || !!checkout;
  const owner = shopper?.id;
  useEffect(() => {
    if (useCartStore.getState().shopper?.id !== owner) return;
    loadCart();
    const cart = localStorage.getItem("cart_session_id");
    setCheckout(
      cart
        ? (localStorage.getItem(storageKey(owner, cart)) ?? undefined)
        : undefined,
    );
  }, [loadCart, owner]);

  useEffect(() => {
    if (!checkout || isLoading) return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    async function check(id: string) {
      const result = await checkoutStatus(id).catch(() => ({
        state: "UNAVAILABLE" as const,
      }));
      if (stopped || useCartStore.getState().shopper?.id !== owner) return;
      const cart = localStorage.getItem("cart_session_id") ?? "";
      const key = storageKey(owner, cart);
      if (result.state === "COMPLETED" || result.state === "FAILED") {
        if (localStorage.getItem(key) === id) localStorage.removeItem(key);
        if (result.state === "FAILED") {
          setCheckout(undefined);
          setPending(undefined);
          setSubmitError("Checkout failed. Your cart has been kept.");
          return;
        }
        submitted.current = true;
        // A buyer may have edited the cart in another tab while waiting.
        const current = useCartStore.getState().items;
        if (
          result.sessionId === cart &&
          result.items?.length === current.length &&
          result.items.every((line) =>
            current.some(
              (item) =>
                item.id === line.productId &&
                item.quantity === line.quantity &&
                item.currency === line.currency &&
                item.priceCents === line.priceCents,
            ),
          )
        )
          clearCart();
        router.replace(`/checkout/success?id=${result.orderId}`);
        return;
      }
      if (result.state === "MISSING") {
        // An interrupted POST may never have reached Order. Reuse the same key.
        setCheckout(undefined);
        setSubmitError("We couldn't confirm whether your order was placed.");
        return;
      }
      setProgress(
        result.state === "RECONCILING"
          ? "Payment needs verification. Please do not place another order."
          : result.state === "UNAVAILABLE"
            ? "Checking payment status again…"
            : "Waiting for stock and payment confirmation…",
      );
      timer = setTimeout(
        () => check(id),
        result.state === "PENDING" ? 1500 : 5000,
      );
    }
    check(checkout);
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [checkout, owner, isLoading, router, clearCart]);

  async function submit() {
    setSubmitError(undefined);
    try {
      const id = localStorage.getItem("cart_session_id") ?? "";
      const key = storageKey(owner, id);
      const attempt = localStorage.getItem(key) ?? crypto.randomUUID();
      localStorage.setItem(key, attempt);
      const coupon = normalizedCode
        ? { code: normalizedCode, quoteToken: quote?.couponQuoteToken }
        : undefined;
      const preference =
        display.locale || displayCurrency
          ? {
              locale: display.locale,
              currency: previewFX ? displayCurrency : "",
              quoteToken: quote?.fx?.quoteToken,
            }
          : undefined;
      const result = await placeOrder(
        id,
        attempt,
        quote?.totalCents,
        coupon,
        preference,
      );
      if (useCartStore.getState().shopper?.id !== owner) return;
      if (result.checkoutId || result.uncertain) {
        setCheckout(attempt);
        return;
      }
      localStorage.removeItem(key);
      if (result.quote) setPending({ items, quote: result.quote });
      else {
        setPending(undefined);
        setSubmitError(result.error);
      }
    } catch {
      setSubmitError("We couldn't confirm whether your order was placed.");
    }
  }

  useEffect(() => {
    if (!isLoading && !busy && !submitted.current && items.length === 0) {
      router.replace("/cart");
    }
  }, [isLoading, busy, items.length, router]);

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
              disabled={busy}
              onChange={(event) => {
                setCouponCode(event.target.value);
                setPending(undefined);
                setSubmitError(undefined);
              }}
            />
            {couponCode && (
              <Button
                variant="outline"
                disabled={busy}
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
            disabled={busy}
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
        {quote && !checkout && (
          <p role="status" className="text-sm">
            Review the updated total. Your order has not been placed yet.
          </p>
        )}
        {checkout && <p role="status">{progress}</p>}
        {submitError && (
          <p role="alert" className="text-sm text-destructive">
            {submitError}
          </p>
        )}
        <p className="text-sm text-muted-foreground">
          Your cart stays here until payment is confirmed.
        </p>
        <Button
          size="lg"
          className="w-full"
          disabled={busy || items.length === 0}
          onClick={() => startTransition(submit)}
        >
          {busy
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
