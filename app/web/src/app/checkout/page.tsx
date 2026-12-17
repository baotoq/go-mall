import { redirect } from "next/navigation";
import { auth } from "@/auth";
import { loadDisplayPreferences } from "../account/identity";
import { CheckoutClient } from "./checkout-client";

export default async function CheckoutPage() {
  const session = await auth();
  if (!session?.access_token || session.error)
    redirect("/signin?callbackUrl=/checkout");
  const display = await loadDisplayPreferences(session.access_token);
  return <CheckoutClient display={display} />;
}
