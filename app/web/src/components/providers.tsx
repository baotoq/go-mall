"use client";

import type { Session } from "next-auth";
import { SessionProvider, useSession } from "next-auth/react";
import { useLayoutEffect } from "react";
import { useCartStore } from "@/store/cart";

function CartIdentity() {
  const { data: session, status } = useSession();
  const id = session?.user?.id;
  const token = session?.access_token;
  const error = session?.error;
  useLayoutEffect(() => {
    if (status === "loading") return;
    useCartStore
      .getState()
      .setShopper(
        !session ? null : id && token && !error ? { id, token } : undefined,
      );
  }, [session, status, id, token, error]);
  return null;
}

export function Providers({
  children,
  session,
}: {
  children: React.ReactNode;
  session: Session | null;
}) {
  return (
    <SessionProvider session={session} refetchInterval={60}>
      <CartIdentity />
      {children}
    </SessionProvider>
  );
}
