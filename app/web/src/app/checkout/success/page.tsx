import Link from "next/link";
import { redirect } from "next/navigation";
import { auth } from "@/auth";
import { buttonVariants } from "@/components/ui/button";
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

  return (
    <div className="flex-1 py-12 px-4">
      <div className="mx-auto max-w-xl space-y-8">
        {order ? (
          <>
            <div className="text-center space-y-2">
              <h1 className="text-3xl font-bold">Order placed!</h1>
              <p className="text-muted-foreground text-sm">Order #{order.id}</p>
            </div>
            <div className="rounded-xl border bg-card p-6 flex justify-between font-bold">
              <span>Order total</span>
              <span>
                {new Intl.NumberFormat("en-US", {
                  style: "currency",
                  currency: order.currency,
                }).format(order.totalCents / 100)}
              </span>
            </div>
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
