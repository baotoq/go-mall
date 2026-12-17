"use client";

import { create } from "zustand";
import {
  addCartItem,
  clearCart as clearCartAPI,
  getCart,
  removeCartItem,
  updateCartItem,
} from "@/lib/api";
import type { CartData } from "@/lib/types";
import { readGuestCart, saveGuestCart } from "./guest-cart";

export interface CartItem {
  id: string;
  name: string;
  priceCents: number;
  currency?: string;
  imageUrl: string;
  quantity: number;
}

function getSessionId(): string {
  if (typeof window === "undefined") return "ssr";
  let id = localStorage.getItem("cart_session_id");
  if (!id) {
    id = crypto.randomUUID();
    localStorage.setItem("cart_session_id", id);
  }
  return id;
}

// null is an explicit guest. An invalid/refresh-failed session is never a guest.
type Shopper = { id: string; token: string } | null | undefined;

interface CartStore {
  shopper: Shopper;
  setShopper: (shopper: Shopper) => void;
  items: CartItem[];
  isLoading: boolean;
  addItem: (item: Omit<CartItem, "quantity">) => void;
  removeItem: (id: string) => void;
  updateQuantity: (id: string, quantity: number) => void;
  totalItems: () => number;
  totalPrice: () => number;
  clearCart: () => void;
  loadCart: () => Promise<void>;
  syncFromBackend: (cart: CartData) => void;
}

export const useCartStore = create<CartStore>((set, get) => {
  let generation = 0;
  let latestLoad = 0;
  function persist(
    write: (
      sessionId: string,
      token: string,
    ) => Promise<CartData | null> | Promise<void>,
  ) {
    const { shopper, items } = get();
    if (shopper === null) {
      saveGuestCart(items);
      return;
    }
    if (!shopper) return;
    const version = ++generation;
    write(getSessionId(), shopper.token).then((cart) => {
      if (cart && version === generation) get().syncFromBackend(cart);
    });
  }
  return {
    shopper: null,
    setShopper: (shopper) => {
      const previous = get().shopper;
      if (shopper && previous?.id === shopper.id) {
        set({ shopper });
        return;
      }
      generation++;
      set({
        shopper,
        items: shopper === null ? readGuestCart() : [],
        isLoading: !!shopper,
      });
    },
    items: [],
    isLoading: true,
    addItem: (item) => {
      set((state) => {
        const existing = state.items.find((i) => i.id === item.id);
        if (existing) {
          return {
            items: state.items.map((i) =>
              i.id === item.id ? { ...i, quantity: i.quantity + 1 } : i,
            ),
          };
        }
        return { items: [...state.items, { ...item, quantity: 1 }] };
      });
      persist((sessionId, token) =>
        addCartItem(
          sessionId,
          {
            productId: item.id,
            name: item.name,
            priceCents: item.priceCents,
            currency: item.currency ?? "USD",
            imageUrl: item.imageUrl,
            quantity: 1,
          },
          token,
        ),
      );
    },
    removeItem: (id) => {
      set((state) => ({ items: state.items.filter((i) => i.id !== id) }));
      persist((sessionId, token) => removeCartItem(sessionId, id, token));
    },
    updateQuantity: (id, quantity) => {
      if (quantity <= 0) {
        get().removeItem(id);
        return;
      }
      set((state) => ({
        items: state.items.map((i) => (i.id === id ? { ...i, quantity } : i)),
      }));
      persist((sessionId, token) =>
        updateCartItem(sessionId, id, quantity, token),
      );
    },
    totalItems: () => get().items.reduce((acc, i) => acc + i.quantity, 0),
    totalPrice: () =>
      get().items.reduce(
        (acc, i) => acc + (i.priceCents / 100) * i.quantity,
        0,
      ),
    clearCart: () => {
      set({ items: [] });
      persist(clearCartAPI);
    },
    loadCart: async () => {
      const { shopper } = get();
      if (!shopper) {
        set({
          items: shopper === null ? readGuestCart() : [],
          isLoading: false,
        });
        return;
      }
      const version = ++generation;
      latestLoad = version;
      try {
        const cart = await getCart(getSessionId(), shopper.token);
        if (cart && version === generation) get().syncFromBackend(cart);
      } finally {
        if (latestLoad === version && get().shopper?.id === shopper.id)
          set({ isLoading: false });
      }
    },
    syncFromBackend: (cart: CartData) => {
      set({
        items: cart.items.map((item) => ({
          id: item.productId,
          name: item.name,
          priceCents: item.priceCents,
          currency: item.currency,
          imageUrl: item.imageUrl,
          quantity: item.quantity,
        })),
      });
    },
  };
});
