import { Separator } from "@/components/ui/separator";
import { formatMinorAmount } from "@/lib/display-currency";
import type { CartItem } from "@/store/cart";

import type { PriceQuote } from "./actions";

interface OrderSummaryProps {
  quote?: PriceQuote;
  locale?: string;
  items: CartItem[];
}

export function OrderSummary({ items, quote, locale }: OrderSummaryProps) {
  const currency = quote?.currency ?? items[0]?.currency ?? "USD";
  const mixed = items.some((item) => (item.currency ?? "USD") !== currency);
  const format = (amount: number) =>
    formatMinorAmount(amount, currency, locale);
  const subtotalCents = items.reduce(
    (acc, item) => acc + item.priceCents * item.quantity,
    0,
  );

  return (
    <div className="rounded-xl border bg-card p-6 space-y-4 sticky top-4">
      <h2 className="font-semibold text-base">Order Summary</h2>
      <div className="space-y-2">
        {items.map((item) => (
          <div key={item.id} className="flex justify-between text-sm">
            <span className="text-muted-foreground line-clamp-1 flex-1 min-w-0 mr-2">
              {item.name}
              {item.quantity > 1 && (
                <span className="ml-1">× {item.quantity}</span>
              )}
            </span>
            <span className="shrink-0 font-medium">
              {formatMinorAmount(
                item.priceCents * item.quantity,
                item.currency ?? "USD",
                locale,
              )}
            </span>
          </div>
        ))}
      </div>
      <Separator />
      {quote && (
        <dl className="space-y-2 text-sm">
          <div className="flex justify-between">
            <dt>Subtotal</dt>
            <dd>{format(quote.subtotalCents)}</dd>
          </div>
          {quote.discountCents > 0 && (
            <div className="flex justify-between">
              <dt>Coupon ({quote.couponCode})</dt>
              <dd>{format(-quote.discountCents)}</dd>
            </div>
          )}
          <div className="flex justify-between">
            <dt>Tax</dt>
            <dd>{format(quote.taxCents)}</dd>
          </div>
          <div className="flex justify-between">
            <dt>Shipping</dt>
            <dd>{format(quote.shippingCents)}</dd>
          </div>
        </dl>
      )}
      <div className="flex justify-between font-bold text-base">
        <span>Total</span>
        <span>
          {mixed
            ? "Multiple currencies"
            : format(quote?.totalCents ?? subtotalCents)}
        </span>
      </div>
      {quote?.fx && (
        <p className="text-sm text-muted-foreground">
          Estimated display total:{" "}
          {formatMinorAmount(
            quote.fx.amount,
            quote.fx.currency,
            locale,
            quote.fx.fractionDigits,
          )}
          . Your order stays in {currency}.
        </p>
      )}
    </div>
  );
}
