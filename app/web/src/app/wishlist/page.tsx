import { Heart, HeartOff } from "lucide-react";
import Link from "next/link";
import { redirect } from "next/navigation";
import { auth } from "@/auth";
import { WishlistToggle } from "@/components/wishlist-toggle";
import { getProduct } from "@/lib/api";
import { savedProducts } from "./wishlist";

export default async function WishlistPage({
  searchParams,
}: {
  searchParams: Promise<{ before?: string | string[] }>;
}) {
  const session = await auth();
  if (!session?.access_token || session.error)
    redirect("/signin?callbackUrl=/wishlist");
  const { before } = await searchParams;
  const cursor =
    typeof before === "string" && /^\d{1,19}$/.test(before) ? before : null;
  const saved = await savedProducts(session.access_token, cursor);
  const products = saved
    ? await Promise.all(
        saved.items.map(async ({ product_id: id }) => ({
          id,
          product: await getProduct(id),
        })),
      )
    : [];
  return (
    <main className="mx-auto w-full max-w-3xl space-y-6 px-4 py-10">
      <h1 className="flex items-center gap-3 text-3xl font-bold">
        <Heart aria-hidden="true" /> Your wishlist
      </h1>
      {!saved ? (
        <p role="alert" className="rounded-lg border p-5">
          Your wishlist is unavailable right now. Try again later.
        </p>
      ) : products.length === 0 ? (
        <div className="space-y-3 rounded-lg border p-8 text-center">
          <HeartOff
            aria-hidden="true"
            className="mx-auto size-8 text-muted-foreground"
          />
          <p>{cursor ? "No more saved products." : "No products saved yet."}</p>
          <Link href={cursor ? "/wishlist" : "/products"} className="underline">
            {cursor ? "Back to wishlist" : "Explore products"}
          </Link>
        </div>
      ) : (
        <>
          <ul className="divide-y rounded-xl border">
            {products.map(({ id, product }) => (
              <li
                key={id}
                className="flex items-center justify-between gap-4 p-4"
              >
                <div className="min-w-0 space-y-1">
                  {product ? (
                    <Link
                      href={`/products/${id}`}
                      className="block truncate font-medium hover:underline"
                    >
                      {product.name}
                    </Link>
                  ) : (
                    <p className="text-muted-foreground">Product unavailable</p>
                  )}
                </div>
                <WishlistToggle productId={id} saved removeOnly />
              </li>
            ))}
          </ul>
          <div className="flex gap-4">
            {cursor && (
              <Link href="/wishlist" className="underline">
                Newest
              </Link>
            )}
            {saved.next_before && (
              <Link
                href={`/wishlist?before=${saved.next_before}`}
                className="underline"
              >
                Older saved products
              </Link>
            )}
          </div>
        </>
      )}
    </main>
  );
}
