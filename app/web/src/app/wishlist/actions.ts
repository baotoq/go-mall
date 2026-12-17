"use server";

import { revalidatePath } from "next/cache";
import { z } from "zod";
import { auth } from "@/auth";
import { wishlistFetch } from "./wishlist";

export async function updateWishlist(product: string, save: boolean) {
  const id = z.uuid().safeParse(product);
  const session = await auth();
  if (!session?.access_token || session.error)
    return { error: "Please sign in again to use your wishlist." };
  if (!id.success || typeof save !== "boolean")
    return { error: "Invalid wishlist item." };
  const res = await wishlistFetch(
    session.access_token,
    `/${id.data}`,
    save ? "PUT" : "DELETE",
  );
  if (!res?.ok) return { error: "Could not update your wishlist. Try again." };
  revalidatePath("/wishlist");
  revalidatePath(`/products/${id.data}`);
  return { error: "" };
}
