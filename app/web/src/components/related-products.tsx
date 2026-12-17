import Link from "next/link";
import type { Product } from "@/lib/types";

export function RelatedProducts({ products }: { products: Product[] }) {
  if (products.length === 0) return null;
  return (
    <section aria-labelledby="related-products" className="mt-12 space-y-4">
      <h2 id="related-products" className="text-xl font-semibold">
        Often bought together
      </h2>
      <ul className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        {products.map((product) => (
          <li key={product.id}>
            <Link
              className="block rounded-xl border bg-card p-4 font-medium hover:underline focus-visible:ring-2"
              href={`/products/${product.id}`}
            >
              {product.name}
            </Link>
          </li>
        ))}
      </ul>
    </section>
  );
}
