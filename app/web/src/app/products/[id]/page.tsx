import { ArrowLeft } from "lucide-react";
import Link from "next/link";
import { notFound } from "next/navigation";
import { isSaved } from "@/app/wishlist/wishlist";
import { auth } from "@/auth";
import { AddToCartButton } from "@/components/add-to-cart-button";
import { ProductReviews } from "@/components/product-reviews";
import { RecentlyViewed } from "@/components/recently-viewed";
import { RelatedProducts } from "@/components/related-products";
import { WishlistToggle } from "@/components/wishlist-toggle";
import { getProduct, listCategories } from "@/lib/api";
import { formatMinorAmount } from "@/lib/display-currency";
import { relatedProducts } from "@/lib/recommendations";
import { getReviews } from "@/lib/reviews";

export default async function ProductPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  const [product, categories, session, reviews] = await Promise.all([
    getProduct(id),
    listCategories(),
    auth(),
    getReviews(id),
  ]);
  if (!product) notFound();

  const token = !session?.error ? session?.access_token : undefined;
  const [saved, related] = await Promise.all([
    token ? isSaved(token, product.id) : null,
    relatedProducts(product.id, token ? session?.user?.id : undefined),
  ]);
  const category = categories.find((c) => c.id === product.categoryId);

  return (
    <div className="flex-1 py-8 px-4">
      <div className="mx-auto max-w-6xl">
        <Link
          href="/products"
          className="inline-flex items-center gap-2 text-sm text-muted-foreground hover:text-foreground mb-8 transition-colors"
        >
          <ArrowLeft className="size-4" />
          Back to Products
        </Link>

        <div className="grid grid-cols-1 md:grid-cols-2 gap-12">
          {/* Image */}
          <div className="aspect-square rounded-2xl bg-muted flex items-center justify-center overflow-hidden">
            {product.imageUrl ? (
              <img
                src={product.imageUrl}
                alt={product.name}
                className="w-full h-full object-cover"
              />
            ) : (
              <span className="text-[8rem] font-bold text-muted-foreground/20 select-none">
                {product.name.charAt(0).toUpperCase()}
              </span>
            )}
          </div>

          {/* Info */}
          <div className="space-y-5">
            <div className="space-y-1">
              {category && (
                <p className="text-sm text-muted-foreground">{category.name}</p>
              )}
              <h1 className="text-3xl font-bold">{product.name}</h1>
            </div>

            <p className="text-4xl font-bold">
              {formatMinorAmount(product.priceCents, product.currency)}
            </p>

            {product.stock > 0 ? (
              <p className="text-sm text-green-600 font-medium">
                In stock ({product.stock} available)
              </p>
            ) : (
              <p className="text-sm text-destructive font-medium">
                Out of stock
              </p>
            )}

            <p className="text-muted-foreground leading-relaxed">
              {product.description}
            </p>

            <div className="flex flex-wrap items-start gap-3 pt-2">
              <AddToCartButton product={product} />
              {token ? (
                saved === null ? (
                  <span className="text-sm text-muted-foreground">
                    Wishlist unavailable
                  </span>
                ) : (
                  <WishlistToggle productId={product.id} saved={saved} />
                )
              ) : (
                <Link
                  href={`/signin?callbackUrl=${encodeURIComponent(`/products/${product.id}`)}`}
                  className="text-sm underline"
                >
                  Sign in to save
                </Link>
              )}
            </div>
          </div>
        </div>
        <RecentlyViewed current={{ id: product.id, name: product.name }} />
        <ProductReviews
          key={product.id}
          productId={product.id}
          signedIn={!!token}
          summary={reviews}
        />
        <RelatedProducts products={related} />
      </div>
    </div>
  );
}
