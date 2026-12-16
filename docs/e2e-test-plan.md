# Go Mall end-to-end test plan

Cover all features shipped by the storefront and the Catalog, Cart, Order, and Payment services. The coverage inventory starts with all 28 RPCs in [`api/`](../api/), the storefront routes, and the asynchronous paths exposed by the running system. Add roadmap changes such as stock reservation, payment gateways, and shipping when their implementations land.

## Starting point

Before this expansion, the [Playwright suite](../app/web/e2e/) had 23 Chromium tests covering home, catalog navigation, product details, cart basics, sign-up, sign-in, and placing an order. Its checkout test verifies an order through the running Order API. The [web checkout action](../app/web/src/app/checkout/actions.ts) calls `CreateOrder`. [`Checkout` and `GetCheckoutStatus`](../api/order/v1/order.proto) are separate Order APIs backed by a Dapr workflow, disabled by default in the [Order config](../app/order/configs/config.yaml). The [Aspire E2E workflow](../.github/workflows/e2e.yml) runs smoke tests on pull requests and the three profiles on scheduled and manually triggered runs. [Web CI](../.github/workflows/web.yml) and [Go CI](../.github/workflows/go.yml) also run the existing unit and integration commands.

## Coverage matrix

| Area | Surface | Scenarios and observable assertions |
| --- | --- | --- |
| Storefront discovery | Browser | Keep home, featured products, category filters, product details, and unknown-product coverage. Add empty category results and verify displayed prices, currency, and cart badge against controlled fixtures. |
| Accounts and session | Browser | Keep registration, valid and invalid sign-in, and return URL coverage. Add duplicate registration, sign-out, checkout redirect for signed-out users, and a second account opening the first account's receipt. Assert session state and that receipt details stay private at the BFF. |
| Catalog | HTTP | Exercise create, get, list, update, and delete for products and categories. Verify search, category filtering, pagination, validation, missing records, public reads, and authenticated writes. Exercise dev seed and cleanup on a dedicated disposable run, including repeat seed. |
| Cart | Browser and HTTP | Browser covers add twice, quantity change, remove, subtotal and total, persistence after reload, and separate browser sessions. API covers get, add, update, remove, and clear, with validation and a read-back of persisted state after each write. |
| Storefront checkout | Browser with API read-back | Verify cart → checkout → receipt → cleared cart after reload. Assert owner, item quantities, money in cents, and currency from the order. Cover empty cart, mixed currency, and a controlled Order failure. Verify the failure UI keeps the cart. Treat an ambiguous order response as its own fault case because the order may already exist. |
| Order | HTTP | Exercise manual create, get, list with filter and pagination, status update, and cancel. Verify calculated totals, initial `PENDING`, supported status values, invalid status, missing order, repeated cancellation, and rejection of cancellation after payment. Verify `Checkout` returns HTTP 501 in the default profile. |
| Payment | HTTP | Exercise create, get, list, complete, fail, and refund. Verify exact amount, currency, persisted state, invalid transitions, repeated operations according to their contract, and list filters. Exercise missing/invalid JWT, subject binding, cross-account access, and the configured `X-Internal-Token` on complete/fail. |
| Saga and event delivery | HTTP through Order and Payment, with real Dapr | Schedule checkout, discover the payment attempt through the API, complete it through Payment, and assert terminal `COMPLETED`, `PAID` order, and matching payment ID. Cover fail then succeed, exhausted attempts and `CANCELLED` order, timeout, duplicate checkout requests with the same key, and rejection when a different user reuses the key. Compare eventual IDs and count attempts from Payment records. The initial checkout response can omit `order_id`, and the current status response always returns zero for `attempts`. |
| gRPC | Go clients against the same stack | Use generated clients for one representative read and write per Go service. Compare protobuf values, validation error codes, and the registered authentication behavior. Keep the detailed endpoint matrix in HTTP to avoid running every business scenario twice. |
| Recovery and maintenance | Dedicated disposable stack | Pause or restart the worker or sidecar with an in-flight checkout. Verify durable recovery and stable order/payment IDs. Exercise repeated delivery of the same event and late results through Dapr. Check for a stable terminal state and deduplication or DLQ handling under the documented conditions. Force a post-payment order update failure and assert `FAILED_AFTER_PIVOT`, a completed payment, and no cancellation. Exercise purge and reconciliation with short test-only settings, using read-only DB or telemetry assertions for effects that lack a public API. |

Order and Payment tests verify that the JWT subject scopes list results. Two-account Order tests verify that another customer cannot read, cancel, or update an order or view checkout status. Cart API tests use session IDs. The browser also checks session restrictions and receipt ownership at the BFF.

## Test inventory

| Surface | Tests |
| --- | --- |
| Home, category filters, browse, product details, missing product | [Home](../app/web/e2e/home.spec.ts), [products](../app/web/e2e/products.spec.ts), [product details](../app/web/e2e/product-detail.spec.ts) |
| Registration, session, sign-out, redirects | [Auth](../app/web/e2e/auth.spec.ts) |
| Cart interactions and storefront checkout | [Cart](../app/web/e2e/cart.spec.ts), [checkout](../app/web/e2e/checkout-flow.spec.ts) |
| Catalog `ListProducts`, `GetProduct`, `CreateProduct`, `UpdateProduct`, `DeleteProduct`, `ListCategories`, `GetCategory`, `CreateCategory`, `UpdateCategory`, `DeleteCategory` | [Catalog HTTP](../app/web/e2e/catalog-api.spec.ts) |
| Cart `GetCart`, `AddItem`, `UpdateItem`, `RemoveItem`, `ClearCart` | [Cart HTTP](../app/web/e2e/cart-api.spec.ts) |
| Order `CreateOrder`, `GetOrder`, `ListOrders`, `UpdateOrderStatus`, `CancelOrder`, `Checkout`, `GetCheckoutStatus` | [Order HTTP](../app/web/e2e/order-api.spec.ts), [checkout saga](../app/web/e2e/saga.spec.ts) |
| Payment `CreatePayment`, `GetPayment`, `ListPayments`, `CompletePayment`, `FailPayment`, `RefundPayment` | [Payment HTTP](../app/web/e2e/payment-api.spec.ts), [checkout saga](../app/web/e2e/saga.spec.ts) |
| Generated Catalog, Cart, Order, and Payment clients | [Go gRPC](../tests/e2e/grpc_test.go) |
| Dev seed and cleanup, restart, event replay, purge, late-event DLQ, post-payment write failure, storefront rejection and lost order response after commit | [Recovery](../app/web/e2e/recovery.spec.ts) |

Reconciliation drift detection remains pending. [The repository method](../app/order/internal/data/reconcile.go) currently returns an empty slice for every scan, so there is no drift-detection behavior to verify against Aspire.

## Test harness

- Extend [`app/web/e2e/`](../app/web/e2e/) and its existing [Playwright config](../app/web/playwright.config.ts). Use the browser for customer journeys and Playwright's `APIRequestContext` for HTTP. Add the small Go gRPC suite to the same stack lifecycle.
- Use [Aspire](../deploy/aspire/apphost.go) for Next.js, the Go services, Keycloak, PostgreSQL, Redis, and Dapr. Keep both the existing self-starting test command and the dashboard's `web-e2e` entry point. Supply Payment and Keycloak endpoints to the runner alongside the existing endpoints. Check service and dependency readiness before seed or tests.
- Support a default profile, a saga-enabled profile, and a recovery run against an isolated stack. Set saga timeouts and retry delays through test-only configuration. Verify the active profile before running its tests. Run profiles sequentially when using the existing fixed ports.
- Make test records unique by run and case. Share stable storefront fixtures while giving mutable API cases their own products, users, cart sessions, and idempotency keys. Restrict global cleanup and restart scenarios to stacks created for those tests. Acquire real Keycloak tokens and redact credentials from traces and logs.
- Poll asynchronous state with bounded deadlines. On timeout, surface the last checkout, order, and payment state and their correlation IDs. Drive payments through the existing Payment API. For the targeted recovery cases, coordinate faults through the harness and exercise the actual Dapr delivery path.

## Implementation order

1. **Baseline and fixtures.** Run the existing 23 cases on a clean stack and record results. Add health checks, scoped test data builders, credential handling, and API helpers for the existing protobuf JSON transport.
2. **Pull request smoke.** Strengthen the purchase and cart-clear assertions. Add account isolation for receipts, one Catalog write/read, and one Cart and Payment API smoke case. Wire the smoke job to web, Go service, proto, Aspire, Keycloak, and Dapr changes. Publish Playwright reports, traces, and service logs on failures.
3. **Feature coverage.** Fill in the remaining storefront and HTTP rows, and attach a test reference to each RPC in the coverage inventory. Run the generated-client gRPC cases against the same services. Add a root command for running the full baseline suite locally.
4. **Saga coverage.** Add the enabled profile and complete the positive, retry, compensation, replay, and timeout cases. Run it with the full feature suite in a scheduled and manually triggered CI job.
5. **Recovery coverage.** Add restart/replay, DLQ, post-pivot, purge, and reconciliation cases. Run them serially with the full CI suite. Keep fault injection and disposable infrastructure lifecycle in the harness.

## Done when

- The coverage inventory maps each storefront journey and all 28 RPCs to passing cases. The CI smoke and full runs use the real stack, and required cases have zero skips.
- Both stack profiles run from a fresh checkout with the documented commands. The default suite runs twice consecutively and with two workers, and recovery cases pass with isolated infrastructure. Review any pass on retry as a flake before calling the suite stable.
- Cross-service tests verify persisted outcomes, including exact totals, receipt ownership, one order per checkout key, one payment per workflow attempt, and the expected terminal order/payment states after compensation or recovery.
- Failures identify the scenario and last observed state, CI publishes redacted diagnostics, and each run tears down its own infrastructure.
