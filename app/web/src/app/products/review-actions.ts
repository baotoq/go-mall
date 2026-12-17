"use server";
import { reviewInput, reviewsURL } from "@/lib/reviews";

type Result = { ok: true } | { ok: false; message: string; signIn?: boolean };
export async function submitReview(
  productId: string,
  input: unknown,
): Promise<Result> {
  const { auth } = await import("@/auth");
  const session = await auth();
  const signIn = {
    ok: false,
    signIn: true,
    message: "Sign in with the account that placed this order.",
  } as const;
  if (!session?.user?.id || !session.access_token || session.error)
    return signIn;
  const url = reviewsURL(productId);
  const review = reviewInput.safeParse(input);
  if (!url || !review.success)
    return {
      ok: false,
      message: "Check the order ID, rating and review text.",
    };
  try {
    const response = await fetch(url, {
      method: "POST",
      cache: "no-store",
      redirect: "error",
      headers: {
        "Content-Type": "application/json",
        Authorization: `Bearer ${session.access_token}`,
      },
      body: JSON.stringify(review.data),
      signal: AbortSignal.timeout(5000),
    });
    switch (response.status) {
      case 202:
        return { ok: true };
      case 401:
        return signIn;
      case 403:
        return {
          ok: false,
          message: "Use a delivered order containing this product.",
        };
      case 409:
        return {
          ok: false,
          message: "You have already submitted a review for this product.",
        };
    }
  } catch {
    // A lost response is not proof that the review was rejected.
  }
  return {
    ok: false,
    message: "We couldn’t confirm your review. Please try again later.",
  };
}
