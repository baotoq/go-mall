import { redirect } from "next/navigation";
import { auth } from "@/auth";
import { CartClient } from "../cart/cart-client";

export default async function GuestCartPage() {
  if (await auth()) redirect("/cart");
  return <CartClient guest />;
}
