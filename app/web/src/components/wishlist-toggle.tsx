"use client";

import { Heart } from "lucide-react";
import { useActionState } from "react";
import { updateWishlist } from "@/app/wishlist/actions";
import { Button } from "@/components/ui/button";

export function WishlistToggle({
  productId,
  saved,
  removeOnly = false,
}: {
  productId: string;
  saved: boolean;
  removeOnly?: boolean;
}) {
  const [result, submit, pending] = useActionState(
    async () => {
      return updateWishlist(productId, removeOnly ? false : !saved);
    },
    { error: "" },
  );

  return (
    <form action={submit} className="space-y-1">
      <Button
        type="submit"
        disabled={pending}
        variant="outline"
        size={removeOnly ? "sm" : "default"}
        aria-pressed={removeOnly ? undefined : saved}
      >
        {!removeOnly && (
          <Heart aria-hidden="true" className={saved ? "fill-current" : ""} />
        )}
        {pending ? "Updating…" : removeOnly ? "Remove" : "Save to wishlist"}
      </Button>
      {result.error && (
        <p role="alert" className="text-sm text-destructive">
          {result.error}
        </p>
      )}
    </form>
  );
}
