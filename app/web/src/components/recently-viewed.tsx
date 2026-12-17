"use client";

import Link from "next/link";
import { useEffect, useId, useSyncExternalStore } from "react";

type ViewedProduct = { id: string; name: string };

const storageKey = "go-mall:recently-viewed:v1";
const changeEvent = "go-mall:recently-viewed:change";
const limit = 5;

function getSnapshot() {
  try {
    return window.localStorage.getItem(storageKey);
  } catch {
    return null;
  }
}

function getServerSnapshot() {
  return null;
}

function subscribe(notify: () => void) {
  function onStorage(event: StorageEvent) {
    if (event.key === null || event.key === storageKey) notify();
  }

  window.addEventListener("storage", onStorage);
  window.addEventListener(changeEvent, notify);
  return () => {
    window.removeEventListener("storage", onStorage);
    window.removeEventListener(changeEvent, notify);
  };
}

function readProducts(snapshot: string | null): ViewedProduct[] {
  if (!snapshot) return [];
  try {
    const value: unknown = JSON.parse(snapshot);
    if (!Array.isArray(value)) return [];

    const entries: ViewedProduct[] = [];
    for (const item of value) {
      if (
        typeof item?.id === "string" &&
        item.id &&
        typeof item.name === "string" &&
        item.name &&
        !entries.some((entry) => entry.id === item.id)
      ) {
        entries.push({ id: item.id, name: item.name });
      }
      if (entries.length === limit) break;
    }
    return entries;
  } catch {
    return [];
  }
}

function saveProducts(products: ViewedProduct[]) {
  try {
    if (products.length) {
      window.localStorage.setItem(storageKey, JSON.stringify(products));
    } else {
      window.localStorage.removeItem(storageKey);
    }
    window.dispatchEvent(new Event(changeEvent));
  } catch {
    // The storefront stays usable when browser storage is unavailable.
  }
}

export function RecentlyViewed({ current }: { current?: ViewedProduct }) {
  const headingId = useId();
  const snapshot = useSyncExternalStore(
    subscribe,
    getSnapshot,
    getServerSnapshot,
  );
  const currentId = current?.id;
  const currentName = current?.name;

  useEffect(() => {
    if (!currentId || !currentName) return;
    const previous = readProducts(getSnapshot());
    const next = [
      { id: currentId, name: currentName },
      ...previous.filter((entry) => entry.id !== currentId),
    ].slice(0, limit);
    saveProducts(next);
  }, [currentId, currentName]);

  const products = readProducts(snapshot).filter(
    (entry) => entry.id !== currentId,
  );
  if (!products.length) return null;

  return (
    <section aria-labelledby={headingId} className="mt-10 border-t pt-6">
      <div className="mb-3 flex items-center justify-between gap-4">
        <h2 id={headingId} className="text-lg font-semibold">
          Recently viewed
        </h2>
        <button
          type="button"
          className="text-sm text-muted-foreground underline hover:text-foreground"
          onClick={() => saveProducts([])}
        >
          Clear history
        </button>
      </div>
      <ul className="flex flex-wrap gap-2">
        {products.map(({ id, name }) => (
          <li key={id} className="min-w-0 max-w-full">
            <Link
              href={`/products/${encodeURIComponent(id)}`}
              prefetch={false}
              className="block truncate rounded-lg border bg-card px-3 py-2 text-sm hover:underline"
            >
              {name}
            </Link>
          </li>
        ))}
      </ul>
    </section>
  );
}
