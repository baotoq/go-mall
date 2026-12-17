import { Bell, Inbox } from "lucide-react";
import Link from "next/link";
import { redirect } from "next/navigation";
import { z } from "zod";
import { auth } from "@/auth";

const notifications = z.object({
  notifications: z.array(
    z.object({
      id: z.string(),
      title: z.string(),
      body: z.string(),
      created_at: z.iso.datetime({ offset: true }),
    }),
  ),
});

async function load(token: string) {
  try {
    const api = process.env.NOTIFICATION_API_URL || "http://localhost:8008";
    const res = await fetch(`${api}/v1/notifications`, {
      cache: "no-store",
      headers: { Authorization: `Bearer ${token}` },
      redirect: "error",
      signal: AbortSignal.timeout(5000),
    });
    if (!res.ok) return null;
    return notifications.parse(await res.json()).notifications;
  } catch {
    return null;
  }
}

export default async function Page() {
  const session = await auth();
  if (!session?.user?.id || !session.access_token || session.error)
    redirect("/signin");

  const items = await load(session.access_token);
  return (
    <main className="mx-auto w-full max-w-2xl space-y-6 px-4 py-10">
      <h1 className="flex items-center gap-3 text-3xl font-bold tracking-tight">
        <Bell aria-hidden="true" /> Notifications
      </h1>
      {items === null ? (
        <p role="alert" className="rounded-xl border p-5 text-muted-foreground">
          Notifications are unavailable right now. Please try again later.
        </p>
      ) : items.length === 0 ? (
        <div className="space-y-3 rounded-xl border p-8 text-center">
          <Inbox
            aria-hidden="true"
            className="mx-auto size-8 text-muted-foreground"
          />
          <p>No notifications yet.</p>
          <Link
            href="/products"
            className="text-sm underline underline-offset-4"
          >
            Explore products
          </Link>
        </div>
      ) : (
        <ol className="divide-y rounded-xl border bg-card">
          {items.map((item) => (
            <li key={item.id} className="space-y-2 p-5">
              <h2 className="font-semibold">{item.title}</h2>
              <p className="break-words text-sm text-muted-foreground">
                {item.body}
              </p>
              <time
                className="text-xs text-muted-foreground"
                dateTime={item.created_at}
              >
                {new Date(item.created_at).toLocaleString("en-US", {
                  dateStyle: "medium",
                  timeStyle: "short",
                  timeZone: "UTC",
                })}{" "}
                UTC
              </time>
            </li>
          ))}
        </ol>
      )}
    </main>
  );
}
