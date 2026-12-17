import { redirect } from "next/navigation";
import { z } from "zod";
import { auth } from "@/auth";
import { Button } from "@/components/ui/button";

const digits = z.string().regex(/^\d+$/);
const cents = z.string().regex(/^-?\d+$/);
const reportSchema = z.object({
  from: z.iso.date(),
  to: z.iso.date(),
  currencies: z.array(
    z.object({
      currency: z.string().regex(/^[A-Z]{3}$/),
      confirmed_orders: digits,
      orders_with_refund: digits,
      gross_cents: cents,
      refunded_cents: cents,
      net_cents: cents,
      average_order_cents: cents,
      refund_rate: z.string().regex(/^\d+(?:\.\d+)?$/),
    }),
  ),
  top_products: z.array(
    z.object({
      currency: z.string().regex(/^[A-Z]{3}$/),
      product_id: z.uuid(),
      confirmed_units: digits,
    }),
  ),
  conversion_rate: z.null(),
});
type Report = z.infer<typeof reportSchema>;

async function report(token: string, filters: URLSearchParams) {
  const unavailable = { denied: false, invalid: false, data: null };
  const origin = process.env.REPORTING_API_URL;
  if (!origin) return unavailable;
  try {
    const base = new URL(origin);
    const local = ["localhost", "127.0.0.1", "[::1]"].includes(base.hostname);
    if (
      (base.protocol !== "https:" && !(local && base.protocol === "http:")) ||
      base.username ||
      base.password ||
      base.pathname !== "/" ||
      base.search ||
      base.hash
    )
      return unavailable;
    const url = new URL("/v1/reports/commerce", base);
    url.search = filters.toString();
    const res = await fetch(url.href, {
      cache: "no-store",
      headers: { Authorization: `Bearer ${token}` },
      redirect: "error",
      signal: AbortSignal.timeout(6000),
    });
    return {
      denied: res.status === 401 || res.status === 403,
      invalid: res.status === 400,
      data: res.ok ? reportSchema.parse(await res.json()) : null,
    };
  } catch {
    return unavailable;
  }
}

function amount(cents: string) {
  const negative = cents.startsWith("-");
  const abs = (negative ? cents.slice(1) : cents).padStart(3, "0");
  const whole = abs.slice(0, -2).replace(/\B(?=(\d{3})+(?!\d))/g, ",");
  return `${negative ? "−" : ""}${whole}.${abs.slice(-2)}`;
}

function CurrencyReport({ bucket }: { bucket: Report["currencies"][number] }) {
  return (
    <article className="space-y-3 rounded-xl border p-5">
      <h2 className="text-xl font-semibold">{bucket.currency}</h2>
      <dl className="grid gap-3 text-sm sm:grid-cols-2 lg:grid-cols-3">
        <div>
          <dt>Confirmed orders</dt>
          <dd className="font-semibold">{bucket.confirmed_orders}</dd>
        </div>
        <div>
          <dt>Gross confirmed value</dt>
          <dd className="font-semibold">{amount(bucket.gross_cents)}</dd>
        </div>
        <div>
          <dt>Refunded value</dt>
          <dd className="font-semibold">{amount(bucket.refunded_cents)}</dd>
        </div>
        <div>
          <dt>Net after refunds</dt>
          <dd className="font-semibold">{amount(bucket.net_cents)}</dd>
        </div>
        <div>
          <dt>Average order value</dt>
          <dd className="font-semibold">
            {amount(bucket.average_order_cents)}
          </dd>
        </div>
        <div>
          <dt>Orders with refunds</dt>
          <dd className="font-semibold">
            {bucket.orders_with_refund} (
            {(Number(bucket.refund_rate) * 100).toFixed(2)}%)
          </dd>
        </div>
      </dl>
    </article>
  );
}

export default async function ReportsPage({
  searchParams,
}: {
  searchParams: Promise<{ from?: string | string[]; to?: string | string[] }>;
}) {
  const session = await auth();
  if (!session?.access_token || session.error)
    redirect("/signin?callbackUrl=/admin/reports");
  const q = await searchParams;
  const filters = new URLSearchParams();
  if (typeof q.from === "string" && q.from) filters.set("from", q.from);
  if (typeof q.to === "string" && q.to) filters.set("to", q.to);
  const { data, denied, invalid } = await report(session.access_token, filters);
  return (
    <main className="mx-auto max-w-5xl space-y-6 px-4 py-10">
      <h1 className="text-3xl font-bold">Commerce reports</h1>
      {denied ? (
        <p role="alert">Reporting administrator access required.</p>
      ) : (
        <>
          <form
            action="/admin/reports"
            method="get"
            className="flex flex-wrap items-end gap-3"
          >
            <label className="grid gap-1 text-sm">
              Confirmed from (UTC)
              <input
                required
                name="from"
                type="date"
                className="rounded border px-2 py-1"
                defaultValue={q.from ?? data?.from}
              />
            </label>
            <label className="grid gap-1 text-sm">
              To, exclusive (UTC)
              <input
                required
                name="to"
                type="date"
                className="rounded border px-2 py-1"
                defaultValue={q.to ?? data?.to}
              />
            </label>
            <Button type="submit">Apply</Button>
          </form>
          {invalid ? (
            <p role="alert">Choose a valid range of up to 366 days.</p>
          ) : !data ? (
            <p role="alert">Reports are unavailable right now.</p>
          ) : (
            <>
              <p className="text-sm text-muted-foreground">
                Refunds reflect recorded refunds on orders confirmed in this
                period. Conversion is unavailable because storefront visits are
                not measured.
              </p>
              {data.currencies.length === 0 ? (
                <p>No confirmed orders in this period.</p>
              ) : (
                data.currencies.map((bucket) => (
                  <CurrencyReport key={bucket.currency} bucket={bucket} />
                ))
              )}
              {data.top_products.length > 0 && (
                <section aria-labelledby="top-products" className="space-y-3">
                  <h2 id="top-products" className="font-semibold text-lg">
                    Top products by confirmed units
                  </h2>
                  <ul className="divide-y rounded-lg border">
                    {data.top_products.map((item) => (
                      <li
                        key={`${item.currency}/${item.product_id}`}
                        className="grid grid-cols-[3.5rem_1fr_auto] gap-2 p-3 text-sm"
                      >
                        <span>{item.currency}</span>
                        <span className="break-all">{item.product_id}</span>
                        <span>{item.confirmed_units}</span>
                      </li>
                    ))}
                  </ul>
                </section>
              )}
            </>
          )}
        </>
      )}
    </main>
  );
}
