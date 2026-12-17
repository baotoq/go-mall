# Stock reservation

Catalog handles Dapr CloudEvents from `pubsub` on the service HTTP port.
Keep the routes loopback-only: they accept sidecar traffic, not customer JWTs.
Use a dedicated Catalog database, including its own inbox and outbox tables.
Start with the Order version that includes line items on both direct and saga
orders. Pre-upgrade events without items are acknowledged without changing stock.

- `order.created` carries `order_id`, optional `workflow_instance_id` and
  `items: [{product_id, quantity}]`. IDs must be UUIDs, quantities positive.
- `stock.reserved` carries the same identifiers, normalized items and UTC
  `reserved_at`. `stock.rejected` carries identifiers, items, `product_id` and
  `reason` (`INSUFFICIENT_STOCK` or `PRODUCT_NOT_FOUND`). The current Catalog has
  no inactive status; products are hard-deleted rather than deactivated.
- `stock.release` needs only `order_id`. The first release restores reserved
  quantities. A release arriving before creation prevents a late reservation.

A PostgreSQL transaction owns the inbox claim, order decision, product changes,
reservation rows and result outbox event. Distinct events for the same order
serialize on `stock_orders.id`. This table is also the durable rejection and
release tombstone: do not expire it with inbox retention. All product locks are
taken in ascending UUID order. An infrastructure failure rolls back the claim
for redelivery. A business rejection is committed without any stock movements.

Before applying the nonnegative stock check, reconcile existing negative
inventory. Single and bulk deletion lock each product and return a conflict
while any reservation remains active. The entire bulk delete rolls back on
conflict. Deletion can proceed once all reservations for that SKU are released.
Run `go test ./app/catalog/internal/biz ./app/catalog/internal/data` from the
repository root. Data tests use an isolated PostgreSQL Testcontainer and submit
CloudEvents through the Catalog HTTP subscriber with no live broker.
