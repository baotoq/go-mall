# Temporal checkout pilot

Dapr Workflow remains the default. The opt-in Temporal worker uses the same
Order, Catalog, transactional outbox, payment ledger, and Dapr Pub/Sub events.
It is not a replacement for Dapr as the event transport and changes no API
request or response fields. Do not enable it in a running Dapr environment.

## Try it only in an isolated environment

1. Provision fresh local Order, Payment and Catalog test databases and a
   separate Dapr Pub/Sub/broker deployment. Do not share topics, relay,
   inboxes or any payment provider credentials with another Go Mall stack.
2. Run a local Temporal development server. For example, with the Temporal CLI:
   `temporal server start-dev --ip 127.0.0.1 --port 7233 --headless --namespace gomall-checkout`.
3. Start the Order process in that isolated stack with:
   ```sh
   GOMALL_CHECKOUT_ENGINE=temporal
   GOMALL_TEMPORAL_ADDRESS=127.0.0.1:7233
   GOMALL_TEMPORAL_NAMESPACE=gomall-checkout
   GOMALL_TEMPORAL_TASK_QUEUE=gomall-checkout-v1
   export GOMALL_CHECKOUT_ENGINE GOMALL_TEMPORAL_ADDRESS
   export GOMALL_TEMPORAL_NAMESPACE GOMALL_TEMPORAL_TASK_QUEUE
   ```
   Use a dedicated namespace (24-hour minimum history retention) and task queue.
   The pilot requires a loopback address and names prefixed with `gomall-`.
   The other services still use the normal Dapr setup. Use ledger-only test
   payment; no live Stripe or real payment is needed.
4. The first Order process permanently binds its database to Dapr or the
   specific Temporal namespace ID. A second process with a different choice
   fails startup. Temporal refuses an unbound DB with existing checkout work.
   **Do not remove the fence or shorten namespace retention to force a switch.**
   To roll back the pilot, stop new requests, drain/reconcile in the same
   engine, and use a separate Dapr environment. No active workflow moves
   between engines. Do not run older binaries against a Temporal-bound DB.

## Checkout behavior and recovery

The checkout UUID is claimed in PostgreSQL before a Temporal workflow can
start. The owner and request fingerprint must match on retry. A lost start
response can be retried under the same ID; the server rejects duplicate runs.
A missing history may only be repaired in the first hour and if there is no
known order. Do not delete history inside that window. Status checks the SQL
claim and the workflow's owner marker, and does not expose another buyer's data.
Open status uses a [Temporal workflow query](https://docs.temporal.io/develop/go/message-passing);
if the worker is unavailable the API may temporarily return unavailable.

Stock must be reserved before requesting payment. An activity retry publishes
with the **same** outbox/message key. A payment timeout or ambiguous publish
moves to `PAYMENT_RECONCILIATION` and waits for the original result, without
releasing stock or charging again. Only an explicit decline authorizes the
next attempt. After confirmed payment, a MarkPaid failure is
`FAILED_AFTER_PIVOT`; reconcile the stored payment and order rather than
compensating. Dapr's completed-workflow purge is not run for Temporal.
See [Temporal Go SDK test and replay guidance](https://docs.temporal.io/develop/go/best-practices/testing-suite)
before an incompatible workflow change.

## Verify

- `go test ./app/order/internal/biz ./app/order/internal/server ./app/order/internal/service ./app/order/internal/temporalcheckout ./app/order/cmd/server`
- On a disposable local Temporal dev server, set `GOMALL_TEMPORAL_TEST_ADDR`
  to its loopback endpoint (the fixture uses the `default` namespace), then:
  `go test -count=1 -run TestTemporalCheckout_WorkerRestart ./app/order/internal/temporalcheckout`.
  This stops one real SDK worker after durable activity completion, signals
  twice while no worker is polling, then starts a new worker and verifies one
  logical publish and one mark-paid effect on the original run.
- With a disposable PostgreSQL database and keyword DSN in
  `GOMALL_TEMPORAL_TEST_PG_DSN`:
  `go test -count=1 -run TestCheckoutEngine_Postgres ./app/order/internal/data`.
  The test uses unique schemas.

These focused tests do not replace full Aspire E2E or a staging deployment.

If both test endpoints are set, `TestCheckoutEngine_TemporalPilot` additionally
runs the Order migrations in a unique schema, selects a real dedicated
Temporal namespace, verifies first-writer SQL claims, and rejects Dapr on
that Temporal-bound schema.
