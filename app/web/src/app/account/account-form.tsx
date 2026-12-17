"use client";

import { type ReactNode, useState, useTransition } from "react";
import { Button } from "@/components/ui/button";

export function AccountForm({
  children,
  action,
  label,
  reset = false,
  destructive = false,
}: {
  children: ReactNode;
  action: (form: FormData) => Promise<{ ok: boolean }>;
  label: string;
  reset?: boolean;
  destructive?: boolean;
}) {
  const [pending, startTransition] = useTransition();
  const [saved, setSaved] = useState<boolean | null>(null);
  return (
    <form
      method="post"
      className="space-y-4"
      onChange={() => setSaved(null)}
      onSubmit={(event) => {
        event.preventDefault();
        if (pending) return;
        const form = event.currentTarget;
        const data = new FormData(form);
        startTransition(async () => {
          const response = await action(data);
          setSaved(response.ok);
          if (response.ok && reset) form.reset();
        });
      }}
    >
      <fieldset
        disabled={pending}
        className="grid min-w-0 gap-3 sm:grid-cols-2"
      >
        {children}
      </fieldset>
      <div className="flex flex-wrap items-center gap-3">
        <Button
          type="submit"
          variant={destructive ? "destructive" : "default"}
          disabled={pending}
        >
          {pending ? "Saving…" : label}
        </Button>
        {saved === true && <output className="text-sm">Saved</output>}
        {saved === false && (
          <p role="alert" className="text-sm text-destructive">
            Could not confirm this change. Check the details and refresh before
            retrying.
          </p>
        )}
      </div>
    </form>
  );
}
