import Link from "next/link";
import { z } from "zod";
import { Input } from "@/components/ui/input";
import { type AdminSession, operator } from "./access";
import { InventoryAdjustment } from "./inventory-adjustment";
import { Operation } from "./operation";
import { data, request, uuid } from "./request";

const category = z.object({
  id: z.uuid(),
  name: z.string(),
  slug: z.string(),
  description: z.string().optional(),
});
const product = category.extend({
  priceCents: z.union([z.number(), z.string()]).optional(),
  currency: z.string().optional(),
  stock: z.number().optional(),
  categoryId: z.string().optional(),
  imageUrl: z.string().optional(),
  theme: z.string().optional(),
});
const summary = z.object({
  id: z.uuid(),
  status: z.enum(["PENDING", "PAID", "SHIPPED", "DELIVERED", "CANCELLED"]),
  totalCents: z.string(),
  currency: z.string(),
  updatedAt: z.string().optional(),
});
const pending = z
  .array(
    z.object({
      id: z.uuid(),
      productId: z.uuid(),
      rating: z.number(),
      comment: z.string(),
    }),
  )
  .nullish();

type Query = Record<string, string | string[] | undefined>;

export default async function AdminPage({
  searchParams,
}: {
  searchParams: Promise<Query>;
}) {
  const access = await operator();
  if (!access) {
    return (
      <main className="mx-auto max-w-4xl space-y-3 p-6">
        <h1 className="text-2xl font-bold">Administration</h1>
        <p>Sign in with an authorized operator account to continue.</p>
        <Link href="/signin" className="underline">
          Sign in
        </Link>
      </main>
    );
  }
  const q = await searchParams;
  const has = (role: string) => access.roles.has(role);
  return (
    <main className="mx-auto max-w-5xl space-y-8 p-6">
      <h1 className="text-3xl font-bold">Administration</h1>
      {has("catalog-admin") && <Catalog access={access} query={q} />}
      {has("order-admin") && <Orders access={access} query={q} />}
      {has("review-moderator") && <Reviews access={access} />}
      {has("promotion-admin") && <Coupons />}
      {has("returns-admin") && <Returns />}
      {has("reporting-admin") && (
        <Link href="/admin/reports" className="underline">
          Sales reports
        </Link>
      )}
      {![
        "catalog-admin",
        "order-admin",
        "review-moderator",
        "promotion-admin",
        "returns-admin",
        "reporting-admin",
      ].some(has) && (
        <p>No operation permissions are assigned to this account.</p>
      )}
    </main>
  );
}

function Panel({
  label,
  children,
}: {
  label: string;
  children: React.ReactNode;
}) {
  return (
    <section className="space-y-4 rounded-md border p-5">
      <h2 className="text-xl font-semibold">{label}</h2>
      {children}
    </section>
  );
}

function Field({
  label,
  name,
  value,
  required = false,
  type = "text",
  max = 160,
}: {
  label: string;
  name: string;
  value?: string;
  required?: boolean;
  type?: string;
  max?: number;
}) {
  const control = label.toLowerCase().replace(/[^a-z0-9]+/g, "-");
  return (
    <label htmlFor={control} className="block space-y-1 text-sm">
      <span>{label}</span>
      <Input
        id={control}
        name={name}
        type={type}
        defaultValue={value}
        maxLength={max}
        required={required}
      />
    </label>
  );
}

async function Catalog({
  access,
  query,
}: {
  access: AdminSession;
  query: Query;
}) {
  const productId = uuid(query.product);
  const categoryId = uuid(query.category);
  const [products, categories, chosenProduct, chosenCategory] =
    await Promise.all([
      request(
        access,
        "catalog-admin",
        "catalog",
        "/v1/products?page_size=20",
      ).then((res) =>
        data(res, z.object({ products: z.array(product).optional() })),
      ),
      request(
        access,
        "catalog-admin",
        "catalog",
        "/v1/categories?page_size=100",
      ).then((res) =>
        data(res, z.object({ categories: z.array(category).optional() })),
      ),
      productId
        ? request(
            access,
            "catalog-admin",
            "catalog",
            `/v1/products/${productId}`,
          ).then((res) => data(res, product))
        : null,
      categoryId
        ? request(
            access,
            "catalog-admin",
            "catalog",
            `/v1/categories/${categoryId}`,
          ).then((res) => data(res, category))
        : null,
    ]);
  return (
    <Panel label="Catalog">
      <div className="grid gap-8 md:grid-cols-2">
        <div className="space-y-4">
          <h3 className="font-semibold">
            {chosenProduct ? "Edit product" : "Create product"}
          </h3>
          {products === null ? (
            <p>Catalog is unavailable.</p>
          ) : (
            <ul className="max-h-32 list-disc overflow-auto pl-5 text-sm">
              {products.products?.map((item) => (
                <li key={item.id}>
                  <Link
                    className="underline"
                    href={`/admin?product=${item.id}`}
                  >
                    {item.name}
                  </Link>{" "}
                  <span>({item.stock ?? 0} available)</span>
                </li>
              ))}
            </ul>
          )}
          <form className="flex items-end gap-2" action="/admin">
            <Field
              label="Find product by UUID"
              name="product"
              max={36}
              required
            />
            <button className="underline" type="submit">
              Find
            </button>
          </form>
          {productId && !chosenProduct ? (
            <p role="status">Product not found or unavailable.</p>
          ) : (
            <Operation
              key={productId ?? "new-product"}
              name="save-product"
              submit={chosenProduct ? "Save product" : "Add product"}
            >
              {chosenProduct && (
                <input name="id" type="hidden" value={chosenProduct.id} />
              )}
              <Field
                name="name"
                label="Product name"
                value={chosenProduct?.name}
                required
              />
              <Field
                name="slug"
                label="Product slug"
                value={chosenProduct?.slug}
                required
              />
              <Field
                name="description"
                label="Product description"
                value={chosenProduct?.description}
                max={2000}
              />
              <Field
                name="priceCents"
                label="Price in minor units (e.g. cents)"
                value={chosenProduct?.priceCents?.toString()}
                required
              />
              <Field
                name="currency"
                label="Currency code"
                value={chosenProduct?.currency || "USD"}
                required
                max={3}
              />
              <Field
                name="imageUrl"
                label="HTTPS image URL (optional)"
                value={chosenProduct?.imageUrl}
                max={1000}
                type="url"
              />
              <Field
                name="categoryId"
                label="Category UUID (optional)"
                value={chosenProduct?.categoryId}
                max={36}
              />
              <label className="block text-sm">
                Theme{" "}
                <select
                  name="theme"
                  defaultValue={chosenProduct?.theme || "light"}
                >
                  <option value="light">Light</option>
                  <option value="dark">Dark</option>
                </select>
              </label>
              <p className="text-sm text-muted-foreground">
                {chosenProduct
                  ? "Metadata edits preserve stock."
                  : "New products start with zero stock."}
              </p>
            </Operation>
          )}
          {chosenProduct && (
            <InventoryAdjustment
              key={chosenProduct.id}
              product={chosenProduct.id}
              stock={chosenProduct.stock ?? 0}
            />
          )}
          {productId && (
            <Link href="/admin" className="underline">
              New product
            </Link>
          )}
        </div>
        <div className="space-y-4">
          <h3 className="font-semibold">
            {chosenCategory ? "Edit category" : "Create category"}
          </h3>
          <ul className="max-h-32 list-disc overflow-auto pl-5 text-sm">
            {categories?.categories?.map((item) => (
              <li key={item.id}>
                <Link className="underline" href={`/admin?category=${item.id}`}>
                  {item.name}
                </Link>{" "}
                <code>{item.id}</code>
              </li>
            ))}
          </ul>
          {categoryId && !chosenCategory ? (
            <p role="status">Category not found or unavailable.</p>
          ) : (
            <Operation
              key={categoryId ?? "new-category"}
              name="save-category"
              submit={chosenCategory ? "Save category" : "Add category"}
            >
              {chosenCategory && (
                <input name="id" type="hidden" value={chosenCategory.id} />
              )}
              <Field
                name="name"
                label="Category name"
                value={chosenCategory?.name}
                required
              />
              <Field
                name="slug"
                label="Category slug"
                value={chosenCategory?.slug}
                required
              />
              <Field
                name="description"
                label="Category description"
                value={chosenCategory?.description}
                max={2000}
              />
            </Operation>
          )}
          {categoryId && (
            <Link href="/admin" className="underline">
              New category
            </Link>
          )}
        </div>
      </div>
    </Panel>
  );
}

async function Orders({
  access,
  query,
}: {
  access: AdminSession;
  query: Query;
}) {
  const id = uuid(query.order);
  const order =
    id &&
    (await data(
      await request(access, "order-admin", "order", `/v1/admin/orders/${id}`),
      summary,
    ));
  return (
    <Panel label="Order status">
      <form className="flex items-end gap-2" action="/admin">
        <Field
          label="Order UUID"
          name="order"
          required
          value={id ?? ""}
          max={36}
        />
        <button className="underline" type="submit">
          Look up
        </button>
      </form>
      {order ? (
        <p role="status">
          {order.status}, {order.totalCents} minor units {order.currency}.{" "}
          {order.updatedAt && <>Updated {order.updatedAt}.</>}
        </p>
      ) : (
        query.order !== undefined && (
          <p role="status">
            Order was not found, the ID is invalid, or the service is
            unavailable.
          </p>
        )
      )}
    </Panel>
  );
}

async function Reviews({ access }: { access: AdminSession }) {
  const response = await request(
    access,
    "review-moderator",
    "reviews",
    "/v1/moderation/reviews",
  );
  const items = await data(response, pending);
  return (
    <Panel label="Pending reviews">
      {!response?.ok ? (
        <p>Reviews are unavailable.</p>
      ) : !items?.length ? (
        <p>No pending reviews.</p>
      ) : (
        <ul className="space-y-4">
          {items.map((review) => (
            <li key={review.id} className="space-y-2 border-t pt-3">
              <p className="text-sm">
                {review.rating}/5 · Product{" "}
                <Link
                  href={`/products/${review.productId}`}
                  className="underline"
                >
                  {review.productId}
                </Link>
              </p>
              <p className="whitespace-pre-wrap break-words">
                {review.comment}
              </p>
              <Operation name="moderate-review" submit="Record decision">
                <input name="id" type="hidden" value={review.id} />
                <label className="block text-sm">
                  Decision{" "}
                  <select name="decision" defaultValue="" required>
                    <option value="">Choose a decision</option>
                    <option value="approved">Approve</option>
                    <option value="rejected">Reject</option>
                  </select>
                </label>
              </Operation>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}

function Coupons() {
  const fields = [
    ["code", "Coupon code", "", 32],
    ["currency", "Currency code", "USD", 3],
    ["fixedCents", "Fixed discount (minor units)", "0", 12],
    ["basisPoints", "Percentage discount (100 basis points = 1%)", "0", 5],
    ["minimumCents", "Minimum subtotal (minor units)", "0", 12],
    ["startsAt", "Starts at (RFC3339, e.g. 2027-01-01T00:00:00Z)", "", 35],
    ["expiresAt", "Expires at (RFC3339)", "", 35],
    ["totalLimit", "Total uses", "1", 12],
    ["perBuyerLimit", "Uses per buyer", "1", 12],
  ] as const;
  return (
    <Panel label="Issue a coupon">
      <Operation name="issue-coupon" submit="Issue coupon">
        <p className="text-sm">
          Enter a fixed discount or percentage, not both.
        </p>
        {fields.map(([name, label, value, max]) => (
          <Field
            key={name}
            name={name}
            label={label}
            required
            value={value}
            max={max}
          />
        ))}
      </Operation>
    </Panel>
  );
}

function Returns() {
  return (
    <Panel label="Returns">
      <p className="text-sm">
        Use the return request UUID, not its order UUID. Recording receipt
        requests a refund; it does not confirm payment.
      </p>
      <div className="grid gap-6 md:grid-cols-2">
        <Operation name="approve-return" submit="Approve return">
          <Field label="Return UUID to approve" name="id" required max={36} />
          <label className="block text-sm">
            <input name="confirm" required type="checkbox" /> I confirm approval
            of this request.
          </label>
        </Operation>
        <Operation name="receive-return" submit="Record receipt">
          <Field label="Return UUID received" name="id" required max={36} />
          <label className="block text-sm">
            <input name="confirm" required type="checkbox" /> I verified
            physical receipt of this return.
          </label>
        </Operation>
      </div>
    </Panel>
  );
}
