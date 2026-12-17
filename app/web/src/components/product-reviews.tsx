"use client";

import { Star } from "lucide-react";
import Link from "next/link";
import { useState, useTransition } from "react";
import { submitReview } from "@/app/products/review-actions";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import type { ReviewSummary } from "@/lib/reviews";

export function ProductReviews({
  productId,
  signedIn,
  summary,
}: {
  productId: string;
  signedIn: boolean;
  summary: ReviewSummary | null;
}) {
  const [response, setResponse] =
    useState<Awaited<ReturnType<typeof submitReview>>>();
  const [busy, start] = useTransition();
  const [rating, setRating] = useState(0);
  return (
    <section
      aria-labelledby="review-heading"
      className="mt-10 border-t pt-7 space-y-5"
    >
      <h2 id="review-heading" className="text-xl font-semibold">
        Customer reviews
      </h2>
      {!summary ? (
        <p className="text-muted-foreground text-sm">
          Reviews are temporarily unavailable.
        </p>
      ) : (
        <>
          {summary.count === 0 ? (
            <p className="text-muted-foreground text-sm">No reviews yet.</p>
          ) : (
            <div className="flex items-center gap-2">
              <Star
                className="size-5 fill-amber-500 text-amber-500"
                aria-hidden
              />
              <strong>{summary.average.toFixed(1)} out of 5</strong>
              <span className="text-sm text-muted-foreground">
                {summary.count} verified{" "}
                {summary.count === 1 ? "review" : "reviews"}
              </span>
            </div>
          )}
          {summary.reviews.length > 0 && (
            <ul className="divide-y">
              {summary.reviews.map((review) => (
                <li key={review.id} className="py-4 space-y-1">
                  <span className="text-sm font-medium">
                    {review.rating} / 5 · Verified purchase
                  </span>
                  <p className="whitespace-pre-wrap break-words text-sm">
                    {review.comment}
                  </p>
                </li>
              ))}
            </ul>
          )}
          {!signedIn ? (
            <Link
              className="text-sm font-medium underline underline-offset-4"
              href={`/signin?callbackUrl=/products/${productId}`}
            >
              Sign in to review this product
            </Link>
          ) : (
            <details className="rounded-xl border bg-card p-4">
              <summary className="cursor-pointer font-medium">
                Write a review
              </summary>
              {response?.ok ? (
                <p role="status" className="pt-4 text-sm">
                  Review submitted for moderation.
                </p>
              ) : (
                <form
                  className="mt-4 grid max-w-lg gap-4"
                  onSubmit={(event) => {
                    event.preventDefault();
                    const form = new FormData(event.currentTarget);
                    const input = {
                      orderId: String(form.get("orderId") ?? "").trim(),
                      rating,
                      comment: String(form.get("comment") ?? "").trim(),
                    };
                    setResponse(undefined);
                    start(async () => {
                      try {
                        setResponse(await submitReview(productId, input));
                      } catch {
                        setResponse({
                          ok: false,
                          message:
                            "We couldn’t confirm your review. Please try again later.",
                        });
                      }
                    });
                  }}
                >
                  <p className="text-sm text-muted-foreground">
                    Use the ID on your receipt. Only delivered purchases
                    qualify, and each review is checked before publication.
                  </p>
                  <label
                    htmlFor="review-order-id"
                    className="grid gap-2 text-sm"
                  >
                    Order ID
                    <Input
                      id="review-order-id"
                      name="orderId"
                      autoComplete="off"
                      required
                    />
                  </label>
                  <fieldset className="space-y-2">
                    <legend className="text-sm">Rating</legend>
                    <div className="flex gap-1">
                      {[1, 2, 3, 4, 5].map((value) => (
                        <label
                          key={value}
                          className="cursor-pointer rounded-md p-2 has-focus-visible:ring-2"
                        >
                          <input
                            className="sr-only"
                            type="radio"
                            name="rating"
                            required
                            value={value}
                            checked={rating === value}
                            onChange={() => setRating(value)}
                            aria-label={
                              value === 1 ? "1 star" : `${value} stars`
                            }
                          />
                          <Star
                            className={
                              value <= rating
                                ? "size-6 fill-amber-500 text-amber-500"
                                : "size-6 text-muted-foreground"
                            }
                            aria-hidden
                          />
                        </label>
                      ))}
                    </div>
                  </fieldset>
                  <label className="grid gap-2 text-sm">
                    Your review
                    <textarea
                      name="comment"
                      rows={4}
                      maxLength={1000}
                      required
                      className="rounded-lg border bg-background p-3"
                    />
                  </label>
                  {response && !response.ok && (
                    <p role="alert" className="text-sm">
                      {response.message}{" "}
                      {response.signIn && (
                        <Link
                          className="underline"
                          href={`/signin?callbackUrl=/products/${productId}`}
                        >
                          Sign in
                        </Link>
                      )}
                    </p>
                  )}
                  <Button type="submit" disabled={busy} className="w-fit">
                    {busy ? "Submitting…" : "Submit review"}
                  </Button>
                </form>
              )}
            </details>
          )}
        </>
      )}
    </section>
  );
}
