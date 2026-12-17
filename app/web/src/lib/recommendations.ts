import { z } from "zod";
import { getProduct } from "@/lib/api";
import { featureEnabled } from "@/lib/feature-flags";
import type { Product } from "@/lib/types";

const sku = z.uuid();
const payload = z.object({ product_ids: z.array(sku).max(12) });

export async function relatedProducts(
  productId: string,
  subject?: string,
): Promise<Product[]> {
  const service = process.env.RECOMMENDATION_API_URL;
  if (!service || !sku.safeParse(productId).success) return [];

  if (
    !(await featureEnabled("recommendations.related", {
      subject,
      defaultEnabled: true,
    }))
  )
    return [];

  try {
    const res = await fetch(`${service}/v1/recommendations/${productId}`, {
      cache: "no-store",
      redirect: "error",
      signal: AbortSignal.timeout(2000),
    });
    if (!res.ok) return [];
    const ids = payload.parse(await res.json()).product_ids;
    const candidates = [...new Set(ids)].filter((id) => id !== productId);
    const products = await Promise.all(
      candidates.map(async (id) => {
        // The projection can lag behind current stock or deleted products.
        const product = await getProduct(id);
        return product?.id === id && product.stock > 0 ? product : null;
      }),
    );
    return products.filter((p): p is Product => p !== null).slice(0, 4);
  } catch {
    return [];
  }
}
