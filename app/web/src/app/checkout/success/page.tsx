import Link from "next/link";
import { redirect } from "next/navigation";
import { auth } from "@/auth";
import { buttonVariants } from "@/components/ui/button";
import { formatMinorAmount } from "@/lib/display-currency";
import { getOrderReceipt } from "@/lib/orders";
import { cn } from "@/lib/utils";

export default async function Page({
  searchParams,
}: {
  searchParams: Promise<{ id?: string }>;
}) {
  const session = await auth();
  if (!session?.user?.id || !session.access_token || session.error)
    redirect("/signin");

  const { id } = await searchParams;
  const order = id
    ? await getOrderReceipt(id, session.user.id, session.access_token)
    : null;

  const format = (amount: number) =>
    formatMinorAmount(
      amount,
      order?.currency ?? "USD",
      order?.displayLocale,
      order?.fxQuote?.baseFractionDigits,
    );

  return (
    <div className="flex-1 py-12 px-4">
      <div className="mx-auto max-w-xl space-y-8">
        {order ? (
          <>
            <div className="text-center space-y-2">
              <h1 className="text-3xl font-bold">
                {order.status === "CANCELLED"
                  ? "Order cancelled"
                  : order.status === "PENDING"
                    ? "Payment pending"
                    : "Order placed!"}
              </h1>
              <p className="text-muted-foreground text-sm">Order #{order.id}</p>
            </div>
            <dl className="rounded-xl border bg-card p-6 space-y-2">
              {(order.taxCents > 0 ||
                order.shippingCents > 0 ||
                order.discountCents > 0) && (
                <>
                  <div className="flex justify-between">
                    <dt>Subtotal</dt>
                    <dd>{format(order.subtotalCents ?? 0)}</dd>
                  </div>
                  {order.discountCents > 0 && (
                    <div className="flex justify-between">
                      <dt>Coupon ({order.couponCode})</dt>
                      <dd>{format(-order.discountCents)}</dd>
                    </div>
                  )}
                  <div className="flex justify-between">
                    <dt>Tax</dt>
                    <dd>{format(order.taxCents)}</dd>
                  </div>
                  <div className="flex justify-between">
                    <dt>Shipping</dt>
                    <dd>{format(order.shippingCents)}</dd>
                  </div>
                </>
              )}
              <div className="flex justify-between font-bold">
                <dt>Order total</dt>
                <dd>{format(order.totalCents)}</dd>
              </div>
              {order.fxQuote && (
                <div className="flex justify-between text-sm text-muted-foreground">
                  <dt>Display estimate at order time</dt>
                  <dd>
                    {formatMinorAmount(
                      order.fxQuote.displayMinorUnits,
                      order.fxQuote.displayCurrency,
                      order.displayLocale,
                      order.fxQuote.displayFractionDigits,
                    )}
                  </dd>
                </div>
              )}
            </dl>
          </>
        ) : (
          <h1 className="text-2xl font-bold">No order found</h1>
        )}
        <Link
          href="/products"
          className={cn(buttonVariants({ size: "lg" }), "w-full")}
        >
          Continue shopping
        </Link>
      </div>
    </div>
  );
}
