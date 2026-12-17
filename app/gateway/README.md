# Local storefront REST gateway

With local Keycloak and the backing services already running:

```sh
go run ./app/gateway/cmd/server
curl -fsS http://127.0.0.1:8017/healthz
curl -fsS 'http://127.0.0.1:8017/v1/search?q=coffee'
```

The gateway binds `127.0.0.1:8017` by default (`GOMALL_HTTP_PORT` overrides
the port). No Dapr sidecar, broker or database. `/healthz` is local process
health, not an upstream dependency test. The gateway is opt-in; it does not
change the default web app's origin or expose itself on the LAN.

Default origins are the following local HTTP ports. Port shifts must be
applied explicitly to each corresponding environment variable.

| Variable | Port |
| --- | ---: |
| GATEWAY_KEYCLOAK_ORIGIN | 8080 |
| GATEWAY_CATALOG_ORIGIN | 8001 |
| GATEWAY_CART_ORIGIN | 8002 |
| GATEWAY_ORDER_ORIGIN | 8004 |
| GATEWAY_IDENTITY_ORIGIN | 8005 |
| GATEWAY_SHIPPING_ORIGIN | 8007 |
| GATEWAY_REVIEWS_ORIGIN | 8013 |
| GATEWAY_WISHLIST_ORIGIN | 8014 |
| GATEWAY_RECOMMENDATION_ORIGIN | 8015 |
| GATEWAY_RETURNS_ORIGIN | 8016 |

Example override: `GATEWAY_ORDER_ORIGIN=http://127.0.0.1:28004`. Origins must be
numeric loopback HTTP URLs with a port and no path, credentials, query or
fragment. If the browser received an issuer such as
`http://localhost:8080/realms/gomall`, set `GATEWAY_KEYCLOAK_ISSUER` to that
exact issuer while leaving the JWKS origin numeric. Populate `gomall-gateway`
in the frontend's access-token audiences (fresh **development** realm import
or equivalent config). An expired, wrong-issuer or wrong-audience token
receives 401. Backend-specific audiences must also remain on the same token
where required. Keycloak login and token acquisition are not gateway routes.

## v1 route allowlist

| Method | Path | Auth |
| --- | --- | --- |
| GET | /v1/products, /v1/products/{uuid}, /v1/categories, /v1/categories/{uuid} | public |
| GET | /v1/search, /v1/search/suggest, /v1/recommendations/{uuid} | public |
| GET | /v1/products/{uuid}/reviews | public |
| POST | /v1/products/{uuid}/reviews | buyer |
| GET, DELETE | /v1/carts/{session} | buyer |
| POST | /v1/carts/{session}/items | buyer |
| PUT, DELETE | /v1/carts/{session}/items/{uuid} | buyer |
| GET | /v1/orders, /v1/orders/{uuid}, /v1/orders/checkout/{uuid} | buyer |
| POST | /v1/orders/checkout, /v1/orders/{uuid}/cancel | buyer |
| GET | /v1/shipments/by-order/{uuid}, /v1/returns/{uuid} | buyer |
| POST | /v1/returns | buyer + UUID Idempotency-Key |
| GET | /v1/wishlist | buyer |
| GET, PUT, DELETE | /v1/wishlist/{uuid} | buyer |
| GET, PUT | /v1/me | buyer |
| GET, POST | /v1/me/addresses | buyer |
| PUT, DELETE | /v1/me/addresses/{uuid} | buyer |

UUIDs use the hyphenated form; cart session IDs are 1–128 letters, digits,
hyphens or underscores. Trailing/extra slash, escaped path aliases, private
paths and unlisted methods are not routed. Public payment operations, legacy
direct order creation, `/dapr/*`, `/metrics`, status updates, provider callbacks
and any admin/moderation/warehouse actions stay outside this listener. No
client-selected destination, forwarding or upstream redirects. Route-owned
query parameters only: list pagination/filter keys, Catalog search filters and
wishlist cursor. Client headers are never copied wholesale; a verified bearer
token goes only to the intended authenticated backend; public reads never
forward credentials. The original token retains the backend's JWT subject and
backend authorization still applies.

Write bodies are JSON objects with `Content-Type: application/json` (128 KiB
max); send no body for reads, deletes and wishlist item PUT. A cancellation
may use an empty body or JSON object. Incoming query strings max 2 KiB,
response max 2 MiB, and upstream operations time out after 5 seconds.
`Accept-Language` picks Vietnamese or English (`en` fallback); the gateway
does not translate payloads or choose different origins per locale.

Local-only quota: burst 40 and sustained 10 requests/second per process,
including anonymous requests; protected routes additionally allow 15 burst
and 2/second per verified subject, at most 24 in flight. 429 has Retry-After.
Multiple local processes do not share counters. 502 is upstream
unavailability or an invalid/non-JSON response; 504 is an upstream timeout.
A timed-out checkout may have succeeded; retry with the original checkout
key or poll the operation, not a new key.

Use a same-origin development frontend/server proxy if needed; no CORS or
cookie authentication is enabled. Before any production use, require managed
TLS, independent operator routes, upstream isolation and network policy,
fleet-level quotas, service-specific readiness and rollout/security review.
The local listener does not replace service authentication or a production
ingress.

```sh
go test -count=1 ./app/gateway/...
```

Tests run signed JWT and synthetic HTTP backends only: checkout path/body
forwarding, token/audience/expiry checks, drop caller identity headers,
anonymous credential stripping, body and burst budgets, no private route
forwarding, destination validation, no redirects, and bounded timeout.
