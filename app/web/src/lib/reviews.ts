import { z } from "zod";

const rating = z.number().int().min(1).max(5);
export const reviewInput = z
  .object({
    orderId: z.uuid(),
    rating,
    comment: z.string().trim().min(1).max(1000),
  })
  .strict();
const reviewSummary = z.object({
  count: z.number().int().nonnegative(),
  average: z.number().min(0).max(5),
  reviews: z
    .array(z.object({ id: z.uuid(), rating, comment: z.string().max(1000) }))
    .max(20),
});
export type ReviewSummary = z.infer<typeof reviewSummary>;

export function reviewsURL(id: string) {
  if (!z.uuid().safeParse(id).success) return null;
  const base = process.env.REVIEW_API_URL ?? "http://localhost:8013";
  return `${base}/v1/products/${id}/reviews`;
}
export async function getReviews(id: string): Promise<ReviewSummary | null> {
  const url = reviewsURL(id);
  if (!url) return null;
  try {
    const result = await fetch(url, {
      cache: "no-store",
      signal: AbortSignal.timeout(1800),
      redirect: "error",
    });
    if (!result.ok) return null;
    return reviewSummary.parse(await result.json());
  } catch {
    return null;
  }
}
