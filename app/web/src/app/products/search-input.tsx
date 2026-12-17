"use client";
import { useEffect, useState } from "react";
import { Input } from "@/components/ui/input";

export function SearchInput({
  query,
  filters,
}: {
  query: string;
  filters: string;
}) {
  const [term, setTerm] = useState("");
  const [options, setOptions] = useState<string[]>([]);
  useEffect(() => {
    if (term.trim().length < 2) return;
    const controller = new AbortController();
    const timer = setTimeout(async () => {
      const params = new URLSearchParams(filters);
      params.set("q", term.trim());
      try {
        const base = process.env.NEXT_PUBLIC_API_URL ?? "http://localhost:8001";
        const response = await fetch(`${base}/v1/search/suggest?${params}`, {
          signal: controller.signal,
          credentials: "omit",
        });
        if (!response.ok) return;
        const { suggestions } = await response.json();
        if (!controller.signal.aborted && Array.isArray(suggestions)) {
          setOptions(
            [
              ...new Set(
                suggestions.filter((v): v is string => typeof v === "string"),
              ),
            ].slice(0, 5),
          );
        }
      } catch {
        // Suggestions are optional: native GET submission must still work.
      }
    }, 200);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [term, filters]);
  return (
    <>
      <Input
        id="catalog-search"
        type="search"
        name="q"
        maxLength={200}
        defaultValue={query}
        placeholder="Search products"
        className="h-10"
        autoComplete="off"
        list={options.length ? "product-suggestions" : undefined}
        onChange={(e) => {
          setTerm(e.target.value);
          setOptions([]);
        }}
      />
      {options.length > 0 && (
        <datalist id="product-suggestions">
          {options.map((name) => (
            <option key={name} value={name}>
              {name}
            </option>
          ))}
        </datalist>
      )}
    </>
  );
}
