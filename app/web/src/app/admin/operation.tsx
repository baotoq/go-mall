"use client";

import { type ReactNode, useActionState } from "react";
import { Button } from "@/components/ui/button";
import { perform } from "./actions";
import type { Result } from "./request";

const feedback: Record<Result, string> = {
  ok: "Operation accepted.",
  invalid: "Check the supplied details.",
  denied: "You do not have permission for this operation.",
  missing: "The record was not found.",
  conflict:
    "The record already exists or its current state does not allow this operation.",
  unconfirmed:
    "The operation could not be confirmed. Check the current state before retrying.",
};

export function Operation({
  name,
  submit,
  children,
}: {
  name: string;
  submit: string;
  children: ReactNode;
}) {
  const [state, action, pending] = useActionState(perform, null);
  return (
    <form className="space-y-3" action={action}>
      <input type="hidden" name="operation" value={name} />
      {children}
      <Button type="submit" disabled={pending}>
        {pending ? "Working…" : submit}
      </Button>
      {state && (
        <p role="status" className="text-sm">
          {feedback[state]}
        </p>
      )}
    </form>
  );
}
