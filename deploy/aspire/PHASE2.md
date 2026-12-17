# Phase 2 local services

The AppHost gives each added service its own development database on the
same local PostgreSQL instance. The Dapr local file-store fixture grants
the local stack access to these dev credentials; this is not a production
secret or access-control boundary. Sidecars use the AppHost's loopback Redis
and expose their APIs on loopback.

| App / Dapr app ID | HTTP | Dapr HTTP | Dapr gRPC | Dev database |
| --- | ---: | ---: | ---: | --- |
| reviews | 8013 | 13513 | 15015 | reviews-db |
| wishlist | 8014 | 13514 | 15017 | wishlist-db |
| recommendation | 8015 | 13515 | 15019 | recommendation-db |
| returns | 8016 | 13516 | 15018 | returns-db |

With `GOMALL_E2E_PORT_OFFSET`, these ports, the local dependencies, and both
Order gRPC clients move together. The AppHost waits for each HTTP
`/healthz` before starting the storefront. These checks are process
readiness checks, not end-to-end broker, projection or provider probes.
Reviews and Returns use the same Order gRPC endpoint as the local stack
even during an HTTP recovery-proxy test. A fresh development Keycloak
realm import is needed for new audiences; the import does not grant
operator roles.

Coupons run in Order and search runs in Catalog. The AppHost pins search
to the built-in PostgreSQL path and does not provision a Meilisearch
container or use an inherited remote search origin. For standalone
Catalog experiments, see
[the search feature notes](../../docs/features/P2.1-search.md).
No production services, brokers, or exporters are provisioned by this
local wiring.
