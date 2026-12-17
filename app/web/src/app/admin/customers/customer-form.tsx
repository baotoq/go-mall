"use client";

import { useActionState } from "react";
import { Button } from "@/components/ui/button";
import { lookupCustomer } from "./actions";

const messages = {
  denied: "This case is not authorized.",
  invalid: "Enter the exact lowercase commerce UUID for the case.",
  missing: "No commerce summary is available for this case.",
  conflict: "This case is not available.",
  unconfirmed: "The lookup could not be confirmed.",
};

export function CustomerForm() {
  const [result, action, pending] = useActionState(lookupCustomer, null);
  return (
    <form action={action} autoComplete="off" className="space-y-4">
      <div className="space-y-2">
        <label className="block font-medium" htmlFor="customer-subject">
          Commerce UUID on the case
        </label>
        <input
          id="customer-subject"
          name="subject"
          className="w-full max-w-md rounded border bg-background px-3 py-2"
          required
          minLength={36}
          maxLength={36}
          spellCheck={false}
          autoComplete="off"
        />
      </div>
      <Button type="submit" disabled={pending}>
        {pending ? "Checking…" : "Check case"}
      </Button>
      {result?.status === "ok" ? (
        <dl className="space-y-1" aria-live="polite">
          <dt>Locale</dt>
          <dd className="font-semibold">
            {result.summary.locale || "Not set"}
          </dd>
          <dt>Has saved addresses</dt>
          <dd className="font-semibold">
            {result.summary.hasAddresses ? "Yes" : "No"}
          </dd>
        </dl>
      ) : result ? (
        <p role="status">{messages[result.status]}</p>
      ) : null}
    </form>
  );
}
