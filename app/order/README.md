# Order Service

The order service manages the full order lifecycle (PENDING → PAID → SHIPPED → DELIVERED / CANCELLED) and provides a durable saga-based checkout flow powered by Dapr Workflow. Clients can either create orders directly via `CreateOrder` (manual mode) or use the `Checkout` RPC to start an orchestrated saga that coordinates order creation and payment authorization as a durable workflow — with automatic retries, compensation, and idempotency across process restarts.

## Stock-aware checkout

```text
CreateOrder / Checkout → PENDING + order.created (items)
                                ↓
                      Catalog reserves atomically
                         ↙             ↘
          stock.rejected             stock.reserved
                 ↓                  ↙              ↘
             CANCELLED       Manual: PENDING      Checkout: payment.requested
                 ↓           no automatic charge         ↙             ↘
            stock.release                    declines exhausted     payment.completed
                                                ↓                       ↓
                                      CANCELLED + stock.release    PAID (retry writes)
```

The stock decision is bound to the order and, for checkout, its workflow ID.
Order and release events use the transactional outbox. Catalog must treat
`stock.release` as a durable tombstone even if it precedes `order.created`.
The public status API cannot set PAID. SHIPPED and DELIVERED require the
Keycloak realm role `order-admin` and ownership. Shipment consumers use internal
transitions. Only a reserved checkout with a durable payment ID publishes
`order.confirmed` in the same transaction as the PAID update. Its stable ID is
`<order UUID>:order-confirmed`. Legacy V1 payments require separate inventory
reconciliation before fulfillment. Only the workflow cancels a pending checkout, since payment may already
be in flight. Replaying a cancellation does not create a second release.

Unpaid manual orders expire 30 minutes after creation. Order checks at startup
and every minute, including for existing pending orders. Expiry cancels the
order and queues stock release in the same transaction, even if Catalog has
yet to receive `order.created`. Orders with a linked payment and orders owned
by Dapr or Temporal follow their existing lifecycle.

### Rollout and reconciliation

- Deploy the additive `orders.stock_reserved` migration first. Old rows default
  to false: reconcile pre-upgrade pending manual orders with inventory before
  marking them paid. Do not blindly replay historical orders against live stock.
- Deploy the Catalog consumer before new creation traffic. It must ignore
  pre-upgrade envelopes without `items`. Do not mix old and new workers on the
  same task hub: pause new scheduling, replace all workers, then resume. Keep
  `OrderSaga` and its original creation activity registered for existing
  histories. New checkouts use `OrderSagaV2`. To roll back, pause new starts
  and keep a compatible worker until all V2 histories drain.
- `WAITING_FOR_STOCK` uses the configured attempt timeout. If it expires no
  payment was requested, so cancellation and release are safe. A payment
  timeout or ambiguous publish instead reports `PAYMENT_RECONCILIATION` via
  `GetCheckoutStatus` and holds stock. Inspect the payment ledger, order outbox,
  inbox and dead letters for that checkout and attempt. Restore relay delivery
  or replay the same logical request or terminal outcome only after checking
  the provider. The workflow continues listening for the original attempt.
  No background timer can classify an unknown charge as a decline.
- After a confirmed charge, retry only the order write. `FAILED_AFTER_PIVOT`
  retains the payment ID and reservation for forward repair. Verify the
  payment, then reconcile the order using the same payment ID; never issue a
  fresh charge or release inventory for that outcome. Investigate
  `FAILED_COMPENSATION` by inspecting the cancellation and stock release outbox.

## Service responsibilities

All Order RPCs over HTTP and gRPC require a Keycloak access token. The service uses the
token subject as the owner for creation and checkout and scopes reads and mutations
to that owner. Configure `ORDER_KEYCLOAK_JWKS_URL` in the Dapr `secrets` secret
or provide the shared `KEYCLOAK_JWKS_URL`. Aspire provides the shared URL.

- Order CRUD (existing): `CreateOrder`, `GetOrder`, `ListOrders`, `UpdateOrderStatus`, `CancelOrder`.
- Checkout via Dapr Workflow saga (new): `Checkout` starts a durable workflow; `GetCheckoutStatus` polls it.
- DLQ for orphan payment events: late `payment.completed` / `payment.failed` messages for terminated workflows are written to `workflow_dead_letter_events` instead of being silently dropped.
- PurgeWorkflow cron: runs every 6h to prune terminal workflow history older than 1h from the workflowstore, keeping Postgres disk bounded.

## Catalog price checks

Order reads Catalog over its internal gRPC endpoint before writing an order.
Aspire sets `CATALOG_GRPC_ADDR` to the offset-aware loopback address. The default
is `catalog:9000` (Kubernetes); set it to `127.0.0.1:9001` when running the
services separately on the default Aspire ports. Use a trusted internal network.

Each validation pass shares a 500 ms deadline across all unique products and
any retry. `CreateOrder` verifies the submitted amount and currency. `Checkout`
checks before scheduling and again in the order-creation activity; replay of
an already committed activity returns the original order. An item rejected
before scheduling returns its error immediately. A change detected later
surfaces in the failed workflow result.

- `409 PRICE_MISMATCH`: refresh the cart's price/currency and ask for confirmation.
- `409 PRODUCT_UNAVAILABLE`: remove the missing or invalid product.
- `503 CATALOG_UNAVAILABLE`: no order is written when the price cannot be checked.

No stock assertion is made from the price snapshot. Catalog currently exposes
no active flag: missing/deleted products fail validation, and stock reservation
is a separate step.

## Configuration

The `saga:` block in `configs/config.yaml` controls the saga subsystem:

```yaml
saga:
  enabled: true
  max_payment_attempts: 3
  per_attempt_timeout: 60s
  payment_initial_delay: 0.5s
  payment_backoff_max: 30s
  mark_paid_retry_max: 5
  mark_paid_budget: 5m
  drain_timeout: 30s
```

When `saga.enabled=false`, the `Checkout` RPC returns `501 Unimplemented` and the storefront keeps the cart. Direct API clients can still use manual `CreateOrder`. The stock wait and the initial payment wait both use per_attempt_timeout.

## Dev mode quickstart

Run `make dev` with the default saga settings. Aspire starts the order service on port `8004`, payment on port `8003`, and configures the order Dapr sidecar with `workflowstore`. Set `ACCESS_TOKEN` to a Keycloak access token for the checkout owner and use that same account for `PAYMENT_ACCESS_TOKEN`.

The local ledger needs a trusted client to complete or decline each payment.
Set `PAYMENT_INTERNAL_TOKEN` from the local Dapr secret store and keep it out of
the browser. For a checkout started in the storefront, find the pending payment
with the buyer's authenticated `GET /v1/payments` and use step 3 or 4 below.
The storefront polls until the workflow confirms the outcome.

```bash
# 1. Use an existing, in-stock Catalog item (jq required).
PRODUCT=$(curl -fsS http://localhost:8001/v1/products |
  jq -ce '.products[] | select(.stock >= 2 and (.priceCents | tonumber) > 0)' | head -1)
INPUT=$(jq -n --argjson product "$PRODUCT" --arg key "$(uuidgen)" '{
  idempotency_key: $key, session_id: "sess-demo-1", currency: $product.currency,
  items: [{product_id: $product.id, quantity: 2, price_cents: $product.priceCents}]
}')
curl -X POST http://localhost:8004/v1/orders/checkout \
  -H "Authorization: Bearer ${ACCESS_TOKEN}" \
  -H 'Content-Type: application/json' \
  -d "$INPUT"
# → {"checkout_id":"...","order_id":"..."}
```

```bash
# 2. Poll status
curl -H "Authorization: Bearer ${ACCESS_TOKEN}" \
  "http://localhost:8004/v1/orders/checkout/${CHECKOUT_ID}"
# → {"state":"RUNNING|WAITING_FOR_STOCK|WAITING_FOR_PAYMENT|PAYMENT_RECONCILIATION|COMPLETED|FAILED|FAILED_COMPENSATION|FAILED_AFTER_PIVOT", "order_id":"...", "payment_id":"...", "attempts":0, "error":""}
```

```bash
# 3. Simulate happy-path payment completion (drives the saga forward)
curl -X POST http://localhost:8003/v1/payments/<payment_id>/complete \
  -H "Authorization: Bearer $PAYMENT_ACCESS_TOKEN" \
  -H "X-Internal-Token: $PAYMENT_INTERNAL_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{}'
```

```bash
# 4. Alternatively, decline the attempt. Exhausting retries cancels the order.
curl -X POST http://localhost:8003/v1/payments/<payment_id>/fail \
  -H "Authorization: Bearer $PAYMENT_ACCESS_TOKEN" \
  -H "X-Internal-Token: $PAYMENT_INTERNAL_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"reason_code": "insufficient_funds"}'
```

Note: `payment_id` is observable by querying `GET /v1/payments?order_id=<order_id>` on the payment service, or by reading workflow status after the `payment.requested` event lands and the payment service inserts the row.

## Architecture notes

Order saga is implemented as a durable workflow via Dapr Workflow runtime backed by a separate Postgres database (see `deploy/k8s/base/infra/dapr/workflowstore.yaml`). Payment events flow through the `pubsub` Dapr component using the transactional outbox pattern (see `pkg/outbox/`). The subscriber in `internal/server/subscriber.go` merges `payment.completed` and `payment.failed` topics into a single attempt-keyed `payment-result-{N}` workflow event. The true saga pivot is `payment.completed` landing in the payment service's database — once that commits, `MarkPaid` is forward-only and retried up to 5 times rather than compensated.

## Links

- Runbook: `app/order/docs/runbook-saga.md`
- ADR: see §11 of the plan doc

### Optional checkout engine

Dapr Workflow is the default. See the [isolated Temporal checkout pilot](docs/runbook-temporal-checkout.md) to try Temporal without switching engines in-place.
