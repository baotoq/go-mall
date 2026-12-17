"use server";

import { z } from "zod";
import { operator } from "../access";
import { data, outcome, type Result, request } from "../request";
import { validSupportSubject } from "./subject";

const summarySchema = z.strictObject({
  locale: z.string().regex(/^(?:[a-z]{2,3}(?:-[A-Z]{2})?)?$/),
  hasAddresses: z.boolean(),
});

export type LookupResult =
  | { status: "ok"; summary: z.infer<typeof summarySchema> }
  | { status: Exclude<Result, "ok"> };

export async function lookupCustomer(
  _previous: LookupResult | null,
  form: FormData,
): Promise<LookupResult> {
  const session = await operator();
  const permission = "customer-support-admin";
  if (!session?.hasCustomerScope || !session.roles.has(permission))
    return { status: "denied" };
  const subject = form.get("subject");
  if (form.getAll("subject").length !== 1 || !validSupportSubject(subject))
    return { status: "invalid" };

  const response = await request(
    session,
    permission,
    "identity",
    "/v1/admin/customers/lookup",
    "POST",
    { subject },
  );
  const status = outcome(response);
  if (status !== "ok") return { status };
  const summary = await data(response, summarySchema);
  return summary ? { status, summary } : { status: "unconfirmed" };
}
