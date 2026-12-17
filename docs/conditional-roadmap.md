# Deferred Go Mall roadmap conditions

## P1.6 — Inventory service split

Keep reservation ownership in Catalog. P0.3 already locks the affected product
rows and tests that competing purchases cannot over-reserve the last unit.
A small synthetic test establishes correctness, not acceptable production
latency. Open an inventory split when either a measured sustained bottleneck
is traced to stock reservation and warehouse-related writes, or a concrete
multi-warehouse fulfillment requirement needs an inventory owner. First
capture lock-wait/checkout latency at representative load and decide how to
migrate stock and release tombstones without introducing two writers.

## P4.3 — Tenant isolation

The roadmap explicitly defers tenant isolation until a multi-merchant product
exists. User scoping is not tenancy and does not make the current database
safe to share among merchants. Define the merchant identity, tenancy boundary,
cross-tenant admin and isolation tests before adding identifiers, changing
unique keys or backfilling transactions. Keep the single-merchant assumptions
until those product requirements exist.
