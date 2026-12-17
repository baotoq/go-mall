# Go Mall roadmap validation

This records the scope of the local roadmap changes. The [original roadmap](ROADMAP.md)
is the target, not a report of what is deployed. Unit tests, disposable
PostgreSQL fixtures, local HTTP/gRPC tests, and mocked storefront/provider
checks are evidence for their own boundaries. Playwright test discovery is
not a full Aspire run. No production rollout, broker/Keycloak E2E, external
provider end-to-end flow, or production capacity claim is made here.

| Scope | Implemented slice and verification boundary |
| --- | --- |
| **P0.1–P0.2** [Auth](features/P0.1-auth-cart-order.md), [price validation](features/P0.2-order-price-validation.md) | Owner-scoped Cart and Order, explicit guest-cart contract, server-canonical Catalog validation. Signed local identity/transport cases cover scoping and invalid tokens. A real Keycloak sign-in and cart → receipt smoke remains a stack check. |
| **P0.3–P0.5** [Stock](features/P0.3-stock-reservation.md), [saga](features/P0.4-order-saga.md), [broker](features/P0.5-dapr-pubsub-wiring.md) | Atomic stock reservation and idempotent release; the default saga waits for stock before payment and distinguishes a timeout from a confirmed failure. PostgreSQL and workflow tests exercise stock contention, replay and compensation. Redis outage/replay checks are defined for the disposable Aspire stack; do not infer that they ran. The storefront E2E completes a local ledger payment, verifies the paid order and checks that the cart survives a reload while payment is pending. |
| **P1.1–P1.5** [Identity](features/P1.1-identity.md), [payments](features/P1.2-payment-gateway.md), [shipping](features/P1.3-shipping.md), [pricing](features/P1.4-tax-pricing.md), [notifications](features/P1.5-notifications.md) | Commerce profile/address owner is Keycloak subject; pricing uses local deterministic rules; Stripe readiness is test-mode only; shipping uses a simulator; in-app notifications and delivery captures are local defaults. Synthetic webhook, carrier and notification fixtures do not certify integrations for live traffic; no real charge or external delivery is implied. |
| **P1.6** [Inventory split](conditional-roadmap.md#p16--inventory-service-split) | **Conditional, not split.** Catalog stays the stock authority pending representative contention evidence or a multi-warehouse requirement. |
| **P2.1** [Search](features/P2.1-search.md) | Search/filter/suggest and optional Meilisearch adapter; local Aspire uses PostgreSQL, with adapter behavior tested against synthetic HTTP. Real indexing, rebuild and broker-drain smoke against an actual search service is a separate gate. |
| **P2.2** [Promotions](features/P2.2-promotions.md) | Coupons, quotes and redemption are embedded in Order; checkout re-prices and redeems in the Order/outbox transaction. Fixture coverage includes replay and rollback. This is **not** a separate Promotion service or Cart → Promotion RPC. A future split needs explicit consistency and ownership design. |
| **P2.3–P2.6** [Reviews](features/P2.3-reviews.md), [wishlist](features/P2.4-wishlist.md), [recommendations](features/P2.5-recommendations.md), [returns](features/P2.6-returns-rma.md) | Delivered-order review eligibility with manual moderation; per-account wishlist; order-confirmed co-purchase ranking without vector retrieval; RMA linked to a confirmed refund result. Data/HTTP fixtures cover replay, ownership and visible outcomes. No real shopper, refund or broker validation is implied. |
| **P3.1–P3.2** [Observability](features/P3.1-observability.md), [gateway](features/P3.2-api-gateway.md) | Real local HTTP → gRPC → OTLP trace test and private scrape; local opt-in gateway only forwards allowlisted storefront routes. No externally reachable ingress, production Helm telemetry installation or public diagnostics. Existing BFF paths remain available; the gateway is not the default storefront upstream. |
| **P3.3** [Admin](features/P3.3-admin-app.md) | Role-scoped operator flows. Customer support looks up one exact subject bound to a signed case token and returns only locale and whether addresses exist; no global search or profile writes. Catalog operators adjust stock by a bounded relative delta with a UUID retry key, not an absolute overwrite. Concurrent PostgreSQL tests verify idempotence and rollback of stock, audit and outbox together. Local roles are declared but not granted by default. |
| **P3.4–P3.5** [Reporting](features/P3.4-reporting.md), [audit](features/P3.5-audit-log.md) | Confirmed-order/refund read model by currency; append-only transactional audit for selected Catalog/Order/Payment outcomes. No raw provider/customer payloads in audit, general audit export, arbitrary settlement override, or conversion metric without a verified session denominator. |
| **P4.1–P4.2** [FX](features/P4.1-multi-currency.md), [flags](features/P4.2-feature-flags.md) | Frozen, server-verified display FX snapshots and locale preferences; local process configuration for the initial recommendation rollout. This is not live FX settlement or full language localization. Flags do not require a hosted rollout vendor and are not an authorization mechanism. |
| **P4.3** [Tenant isolation](conditional-roadmap.md#p43--tenant-isolation) | **Explicitly deferred.** Authenticated customer scoping is not a multi-merchant tenant boundary. |
| **P4.4–P4.5** [Recovery](features/P4.4-disaster-recovery.md), [performance](features/P4.5-performance.md) | PostgreSQL recovery drill and replay checks scoped to temporary local databases; keyset list option and opt-in bounded process-local detail cache. No distributed Redis coherence, external profiler, production RPO/RTO or performance SLO. Benchmark numbers apply only to the documented local fixture. |

## Before broader rollout

- Run an owned disposable Aspire stack with a supported container engine and
  generated SDK. Exercise sign-in/guest cart, order and payment outcomes,
  Redis interruption and recovery, service/event deduplication, and intended
  negative authorization cases. Keep third-party delivery and real payments
  off unless separately approved and tested.
- Record migrations, event/schema compatibility, replay boundaries and
  rollback behavior. In particular, check workflow replay across versions
  and reconcile ambiguous provider outcomes before compensating.
- Repeat concurrency, capacity and disaster-recovery tests at representative
  load. Review role grants, data retention, allowed endpoints and service
  credentials before putting new listeners or admin functions in reach of
  production traffic.
