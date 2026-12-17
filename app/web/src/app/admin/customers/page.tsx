import Link from "next/link";
import { operator } from "../access";
import { CustomerForm } from "./customer-form";

export const dynamic = "force-dynamic";

export default async function CustomersPage() {
  const session = await operator();
  const authorized =
    session?.roles.has("customer-support-admin") && session.hasCustomerScope;

  return (
    <main className="mx-auto max-w-3xl space-y-6 px-6 py-10">
      <Link href="/admin" className="text-sm underline">
        Back to operations
      </Link>
      <h1 className="text-3xl font-semibold">Customer support</h1>
      {authorized ? (
        <>
          <p>
            Look up the limited commerce summary for your assigned case. This
            view never shows names or addresses.
          </p>
          <CustomerForm />
        </>
      ) : (
        <p>A verified customer support case is required.</p>
      )}
    </main>
  );
}
