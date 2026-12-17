"use client";

import { ArrowLeft, ShoppingBag, Trash2 } from "lucide-react";
import Link from "next/link";
import { useEffect } from "react";
import { Button, buttonVariants } from "@/components/ui/button";
import { formatMinorAmount } from "@/lib/display-currency";
import { cn } from "@/lib/utils";
import { useCartStore } from "@/store/cart";

export function CartClient({ guest = false }: { guest?: boolean }) {
  const { items, isLoading, removeItem, updateQuantity, loadCart } =
    useCartStore();

  const itemCount = items.reduce((acc, i) => acc + i.quantity, 0);
  const totals = new Map<string, number>();
  for (const item of items) {
    const currency = item.currency ?? "USD";
    totals.set(
      currency,
      (totals.get(currency) ?? 0) + item.priceCents * item.quantity,
    );
  }
  const subtotal = Array.from(totals, ([currency, amount]) =>
    formatMinorAmount(amount, currency),
  ).join(" + ");

  useEffect(() => {
    loadCart();
  }, [loadCart]);

  if (isLoading) {
    return (
      <div className="flex-1 py-8 px-4">
        <div className="mx-auto max-w-3xl space-y-4">
          {[1, 2, 3].map((i) => (
            <div
              key={i}
              className="flex items-center gap-4 rounded-xl border bg-card p-4 animate-pulse"
            >
              <div className="size-16 rounded-lg bg-muted shrink-0" />
              <div className="flex-1 space-y-2">
                <div className="h-4 w-40 rounded bg-muted" />
                <div className="h-3 w-20 rounded bg-muted" />
              </div>
              <div className="h-8 w-24 rounded bg-muted" />
              <div className="h-4 w-16 rounded bg-muted" />
            </div>
          ))}
        </div>
      </div>
    );
  }

  if (items.length === 0) {
    return (
      <div className="flex-1 flex flex-col items-center justify-center gap-4 py-24 px-4">
        <ShoppingBag className="size-16 text-muted-foreground/30" />
        <h1 className="text-2xl font-bold">Your cart is empty</h1>
        <p className="text-muted-foreground">
          Add some products to get started.
        </p>
        <Link
          href="/products"
          className={cn(buttonVariants({ size: "lg" }), "mt-2")}
        >
          Browse Products
        </Link>
      </div>
    );
  }

  return (
    <div className="flex-1 py-8 px-4">
      <div className="mx-auto max-w-3xl">
        <Link
          href="/products"
          className="inline-flex items-center gap-2 text-sm text-muted-foreground hover:text-foreground mb-8 transition-colors"
        >
          <ArrowLeft className="size-4" />
          Continue Shopping
        </Link>

        <h1 className="text-3xl font-bold mb-8">
          {guest ? "Guest cart" : "Cart"} ({itemCount} item
          {itemCount !== 1 ? "s" : ""})
        </h1>

        <div className="space-y-4 mb-8">
          {items.map((item) => (
            <div
              key={item.id}
              className="flex items-center gap-4 rounded-xl border bg-card p-4"
            >
              <div className="size-16 rounded-lg bg-muted flex items-center justify-center shrink-0 overflow-hidden">
                {item.imageUrl ? (
                  <img
                    src={item.imageUrl}
                    alt={item.name}
                    className="w-full h-full object-cover"
                  />
                ) : (
                  <span className="text-xl font-bold text-muted-foreground/30 select-none">
                    {item.name.charAt(0).toUpperCase()}
                  </span>
                )}
              </div>
              <div className="flex-1 min-w-0">
                <Link
                  href={`/products/${item.id}`}
                  className="font-medium hover:underline line-clamp-1"
                >
                  {item.name}
                </Link>
                <p className="text-sm text-muted-foreground">
                  {formatMinorAmount(item.priceCents, item.currency ?? "USD")}{" "}
                  each
                </p>
              </div>
              <div className="flex items-center gap-2 shrink-0">
                <Button
                  variant="outline"
                  size="icon-sm"
                  onClick={() => updateQuantity(item.id, item.quantity - 1)}
                >
                  −
                </Button>
                <span className="w-6 text-center text-sm font-medium">
                  {item.quantity}
                </span>
                <Button
                  variant="outline"
                  size="icon-sm"
                  onClick={() => updateQuantity(item.id, item.quantity + 1)}
                >
                  +
                </Button>
              </div>
              <p className="w-20 text-right font-bold shrink-0">
                {formatMinorAmount(
                  item.priceCents * item.quantity,
                  item.currency ?? "USD",
                )}
              </p>
              <Button
                variant="ghost"
                size="icon-sm"
                onClick={() => removeItem(item.id)}
                className="text-muted-foreground hover:text-destructive shrink-0"
                data-testid="remove-item"
              >
                <Trash2 className="size-4" />
              </Button>
            </div>
          ))}
        </div>

        {/* Summary */}
        <div className="rounded-xl border bg-card p-6 space-y-4">
          <h2 className="font-semibold text-lg">Order Summary</h2>
          <div className="flex justify-between text-sm">
            <span className="text-muted-foreground">
              Subtotal ({itemCount} items)
            </span>
            <span>{subtotal}</span>
          </div>
          <div className="flex justify-between text-sm">
            <span className="text-muted-foreground">Shipping</span>
            <span className="text-green-600 font-medium">Free</span>
          </div>
          <div className="border-t pt-4 flex justify-between font-bold text-lg">
            <span>Total</span>
            <span>{subtotal}</span>
          </div>
          {guest && (
            <p className="text-sm text-muted-foreground">
              This cart stays in this tab. Sign in and add these items to your
              account cart to check out.
            </p>
          )}
          <Link
            href={guest ? "/signin?callbackUrl=/cart" : "/checkout"}
            className={cn(buttonVariants({ size: "lg" }), "w-full")}
          >
            {guest ? "Sign in" : "Checkout"}
          </Link>
        </div>
      </div>
    </div>
  );
}
