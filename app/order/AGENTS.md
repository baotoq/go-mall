# Order service

## Layers

- **`internal/service/`** — implements the generated gRPC/HTTP server interface; converts between proto and biz models. HTTP and gRPC apply Protovalidate constraints from `api/order/v1/order.proto`
- **`internal/biz/`** — domain logic; defines `OrderUsecase`, `OrderRepo` interface, domain model `Order` and `OrderItem`; enforces status machine and subtotal calculation; never imports `data`
- **`internal/data/`** — implements `OrderRepo` using ent ORM; items are marshalled to/from JSON on read/write

## Data model

Single ent entity: `Order`.

- Fields: `id` (UUID), `user_id` (string, indexed), `session_id` (string), `items` (JSON `[]OrderItem`), `total_cents int64`, `currency` (default `"USD"`), `status` (string, default `"PENDING"`, indexed), `payment_id` (string, optional), timestamps
- `OrderItem` is a Go struct serialised as a JSON column — there is no `order_items` table
- `SubtotalCents` on each item is computed as `price_cents × quantity` during `Create`; `total_cents` is the sum of all item subtotals

## Status machine

```
PENDING ──► PAID ──► SHIPPED ──► DELIVERED
   └──────────────────────────────────► CANCELLED (only from PENDING)
```

- `Create` sets status to `PENDING`
- `Cancel` moves PENDING to CANCELLED. It returns the existing order for repeated cancellation and rejects PAID, SHIPPED, and DELIVERED orders
- `UpdateStatus` (via the `UpdateOrderStatus` RPC) transitions to any valid enum value without additional guards — use for PAID→SHIPPED→DELIVERED progression
- `MarkPaid(id, paymentID)` is an internal biz method (not exposed as an RPC) that sets `payment_id` then transitions to `PAID`; returns the existing order on replay with the same payment ID, rejects a conflicting payment ID, and rejects CANCELLED orders

## Payment linking

Payment linking is post-hoc. The public `UpdateOrderStatus` RPC does **not** carry a `payment_id` field — it only transitions the status. Dapr checkout and payment handling live in the order workflow, saga activities, and subscribers. Use the existing biz payment transition to persist the payment ID.

## API surface

Defined in `api/order/v1/order.proto`.

| Method | Path | RPC |
|--------|------|-----|
| POST | `/v1/orders` | CreateOrder |
| GET | `/v1/orders/{id}` | GetOrder |
| GET | `/v1/orders` | ListOrders |
| POST | `/v1/orders/{id}/status` | UpdateOrderStatus |
| POST | `/v1/orders/{id}/cancel` | CancelOrder |

The same proto defines the asynchronous `Checkout` and `GetCheckoutStatus` RPCs.

`ListOrders` accepts `user_id`, `status` (enum, UNSPECIFIED = no filter), `page`, `page_size` (default 20).

Error reasons: `ORDER_NOT_FOUND`, `INVALID_ARGUMENT`, `ORDER_CANNOT_CANCEL`, `ORDER_ALREADY_PAID`, `ORDER_EMPTY_ITEMS`.

## Dependency injection

Wire wires: `NewData → NewOrderRepo → NewOrderUsecase → NewOrderService → servers → kratos.App`. Run `make wire` after any provider change.

## Config & secrets

`configs/config.yaml` sets server addresses and timeouts. The DB connection string is injected at runtime via Dapr secret store (key `ORDER_DATABASE_CONNECTION_STRING` → `DATABASE_CONNECTION_STRING` fallback). Dapr sidecar must be reachable; `main.go` retries 12× at 5 s intervals then panics.

## Testing approach

- `internal/biz/order_test.go` — unit tests with a stub repo; cover subtotal/total calculation, status transitions, `MarkPaid` idempotency, `UpdateStatus` enum validation, list filtering
- `internal/service/order_test.go` — validation tests with the same stub repo; verify UUID parsing, empty-items rejection, proto↔biz conversion, status mapping
