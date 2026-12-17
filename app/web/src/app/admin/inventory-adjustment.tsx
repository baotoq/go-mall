"use client";

import { useActionState, useId, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { adjustInventory } from "./inventory-actions";
import type { Result } from "./request";

type Feedback = { status: Result; stock?: number } | null;
const message: Record<Result, string> = {
  ok: "Adjustment recorded.",
  invalid: "Enter a nonzero whole number.",
  denied: "Inventory permission required.",
  missing: "Product not found.",
  conflict: "This operation does not match or would put stock out of range.",
  unconfirmed:
    "Result unknown. Retry the same change to check it without applying it twice.",
};

export function InventoryAdjustment({
  product,
  stock,
}: {
  product: string;
  stock: number;
}) {
  const inputId = useId();
  const [delta, setDelta] = useState("");
  const fallback = useRef(new Map<number, string>());
  const [result, submit, pending] = useActionState<Feedback, FormData>(
    async (_state, form) => {
      const input = form.get("stock-delta");
      if (typeof input !== "string" || !/^[+-]?\d+$/.test(input))
        return { status: "invalid" };
      const amount = Number(input);
      if (
        !Number.isInteger(amount) ||
        amount === 0 ||
        Math.abs(amount) > 2_147_483_647
      )
        return { status: "invalid" };
      const key = `gomall.inventory.pending:${product}:${amount}`;
      let operation = fallback.current.get(amount);
      try {
        operation ||= sessionStorage.getItem(key) || undefined;
      } catch {
        // In-memory retries still work if browser storage is unavailable.
      }
      operation ||= crypto.randomUUID();
      fallback.current.set(amount, operation);
      try {
        sessionStorage.setItem(key, operation);
      } catch {}
      const feedback = await adjustInventory(product, operation, amount);
      if (feedback.status === "ok") {
        fallback.current.delete(amount);
        try {
          sessionStorage.removeItem(key);
        } catch {}
        setDelta("");
      }
      return feedback;
    },
    null,
  );

  return (
    <section
      aria-label="Stock adjustment"
      className="space-y-2 rounded border p-3"
    >
      <h4 className="font-semibold">Adjust available stock</h4>
      <p className="text-sm text-muted-foreground">
        Current displayed stock: {stock}. Enter a change, not a new balance.
      </p>
      <form action={submit} className="space-y-2">
        <label htmlFor={inputId} className="block space-y-1 text-sm">
          Stock change (e.g. +5 or -2)
          <Input
            id={inputId}
            name="stock-delta"
            inputMode="numeric"
            required
            value={delta}
            onChange={(event) => setDelta(event.target.value)}
            disabled={pending}
          />
        </label>
        <Button type="submit" disabled={pending}>
          {pending ? "Recording…" : "Record stock change"}
        </Button>
      </form>
      {result && (
        <p role="status" className="text-sm">
          {message[result.status]}{" "}
          {result.stock === undefined
            ? ""
            : `Balance after this operation: ${result.stock}.`}
        </p>
      )}
    </section>
  );
}
