# go-mall

A microservice e-commerce monorepo built with [go-kratos](https://github.com/go-kratos/kratos), [Dapr](https://dapr.io/), and a [Next.js](https://nextjs.org/) BFF frontend.

## Services

| Service | Domain | Port (HTTP) | Port (gRPC) |
|---------|--------|-------------|-------------|
| `catalog` | Products & categories (CRUD, search, pagination) | 8001 | 9001 |
| `cart` | Session-based shopping carts | 8002 | 9002 |
| `order` | Order lifecycle (PENDING → PAID → SHIPPED → DELIVERED/CANCELLED) | 8004 | 9004 |
| `payment` | Payment record ledger | 8003 | 9003 |
| `identity` | Customer profiles and addresses | 8005 | — |
| `shipping` | Shipments and development carrier simulator | 8007 | — |
| `notification` | In-app notifications and local delivery capture | 8008 | — |
| `web` | Next.js BFF + storefront | 3000 | — |

## Tech Stack

- **Go services:** Kratos v3, Ent, PostgreSQL, Google Wire, Dapr sidecar
- **Frontend:** Next.js (App Router), TypeScript, Tailwind CSS, shadcn/ui
- **Infrastructure:** Kubernetes (Helm), Dapr, Keycloak (JWT), Redis
- **Local dev:** Aspire Go AppHost + Docker Desktop or OrbStack

## Prerequisites

- Go 1.27.5 or newer
- Node.js 24.15 or a newer Node 24 release, and npm
- Docker Desktop or OrbStack
- [Aspire CLI 17.0.1 or later](https://aspire.dev/get-started/install-cli/)
- Dapr CLI and a local 1.19.3 runtime. Install the runtime with `dapr init --slim --runtime-version 1.19.3`.

## Getting Started

### Install tools

```bash
make init        # installs protoc plugins, wire, ent CLI
```

### Local development with Aspire

Copy `app/web/.env.example` to `app/web/.env` if it does not exist, then set
`AUTH_SECRET` to the output of `openssl rand -base64 32`.

```bash
make dev
```

Open the dashboard link printed by Aspire. The storefront is available at
`http://localhost:3000`. Aspire starts the Go services above, Next.js, a Dapr sidecar
for each Go service, Dapr placement and scheduler, PostgreSQL, Redis, Keycloak,
and pgAdmin. Identity, Shipping and Notification use their own local PostgreSQL
databases rather than polling the legacy shared development queue. Their Dapr
gRPC ports are 15007, 15009 and 15010 respectively; the public app APIs
are HTTP-only. Shipping simulation is local-only and still requires the
`shipping-admin` role. Notification email/webhook deliveries stay local capture.
If you installed `daprd` to a custom location, set `DAPRD_PATH` to its absolute
path. The containers use development credentials and ephemeral storage.

| Resource | Local port |
|----------|------------|
| PostgreSQL | 5432 |
| Redis | 6379 |
| Keycloak | 8080 |
| pgAdmin | 5050 |

The [Go AppHost guide](https://aspire.dev/app-host/go-apphost/) describes the
preview Go AppHost and the generated SDK. Run
`aspire restore --apphost deploy/aspire/apphost.go` to regenerate
`deploy/aspire/.aspire/` on demand. Aspire also restores it during startup.

To attach Delve to a running Go service, use the Aspire and Go extensions in VS
Code and select **Attach debugger** on the service in the Aspire view. See the
[Go debugging guide](https://aspire.dev/integrations/frameworks/go/go-host/?aspire-lang=go).

### End-to-end tests

With the local development ports free, run from the repo root.

```bash
npm --prefix app/web ci
npm --prefix app/web exec -- playwright install chromium
make test-e2e-full
```

`make test-e2e-smoke` runs the pull request cases. `make test-e2e` runs the
storefront, HTTP, and gRPC cases. `make test-e2e-full` adds the Dapr saga,
recovery, Temporal and pricing profiles. Each uses a fresh Aspire stack.
Install the Temporal CLI or set `GOMALL_E2E_TEMPORAL_BIN` to its executable. Recovery
restarts the Order resource and injects faults into its disposable database.
Use `DAPRD_PATH` for a custom runtime path or `ASPIRE` for a custom CLI path.
See the [test plan and coverage inventory](docs/e2e-test-plan.md) for the cases
and their CI entry points.

If Aspire is already running, expand `web` in the dashboard and select
**Start** on `web-e2e` to run a public, non-mutating storefront smoke test.
Run the CLI targets above for the full E2E suite, which owns its fixture
database and temporary Keycloak test operator. Normal AppHost runs do not
enable Catalog Seed/Clean routes or grant operator privileges. See the
[Admin app notes](docs/features/P3.3-admin-app.md) for local setup.

### Code generation

```bash
make api         # generate Go/gRPC/HTTP code + OpenAPI from proto files
make config      # generate Go structs from internal conf.proto files
make generate    # run go generate ./... + go mod tidy (wire + ent)
make all         # api + config + generate
```

### Build

```bash
make build       # builds all service binaries → ./bin/
```

### Per-service commands (run from `app/<service>/`)

```bash
make wire        # regenerate wire_gen.go
make ent         # regenerate ent ORM from schema
make run         # go run ./cmd/server
make test        # go test -v ./...
```

### Run a single test

```bash
cd app/catalog && go test -v -run TestFunctionName ./internal/...
```

## Architecture

Each Go service follows the [Kratos v3 layout](https://go-kratos.dev/docs/intro/layout/) under `app/<service>`. The monorepo keeps protobuf contracts shared under `api/<service>/v1`.

For protobuf HTTP endpoints, send `Accept: application/protojson` and use `Content-Type: application/protojson` for requests with a body. The web app sends both headers where needed. Deploy the updated web app and Go services together.

```
api/<service>/v1/        ← protobuf contracts (source of truth)
  └─ *.pb.go, *_grpc.pb.go, *_http.pb.go  (generated)

app/<service>/
  cmd/server/            ← entrypoint + Wire DI wiring
  internal/
    conf/                ← config proto → generated conf.pb.go
    server/              ← HTTP + gRPC server setup
    service/             ← implements generated proto server interface
    biz/                 ← domain logic, repo interfaces (no infra deps)
    data/                ← repo implementations, ent ORM client, Dapr client
      ent/schema/        ← ent schema definitions (source of truth for DB)
      ent/               ← generated ORM code (do not edit by hand)
```

**Dependency rule:** `service → biz → data`. `biz` defines interfaces; `data` implements them.

### Cross-service calls

The storefront reads the signed-in cart and starts `POST /v1/orders/checkout`.
It saves the checkout ID for that account and cart so a reload can resume
`GET /v1/orders/checkout/{id}`. After stock reservation and payment, it checks
the persisted order and payment ID before clearing an unchanged cart.
For local development, [complete the ledger payment](app/order/README.md#dev-mode-quickstart)
from a trusted client. The storefront has no settlement credentials.

### Authentication

Catalog read endpoints are public. Catalog writes and all Order RPCs require a Keycloak JWT. Order uses its subject to scope access to the customer’s orders and checkouts. The Dapr secret store supplies `KEYCLOAK_JWKS_URL`, with `ORDER_KEYCLOAK_JWKS_URL` taking precedence for Order.

The base Catalog and Order deployments expect the admin token issuer
`http://keycloak/realms/gomall`. Set `ADMIN_KEYCLOAK_ISSUER` on both deployments
to the realm's exact issuer when using a different Keycloak hostname.
Supply `KEYCLOAK_JWKS_URL` and a private `PAYMENT_INTERNAL_TOKEN` in the Dapr
secret store before exposing the Payment service.

### Dapr

Each service expects a Dapr sidecar (gRPC on `DAPR_GRPC_PORT`, default `50001`). Dapr is used for:
- **Secret store** — DB credentials and Keycloak URL injected at startup
- **Pub/Sub** — Redis-backed messaging
- **Workflow state** — PostgreSQL-backed state for order workflows

Services retry the sidecar 12× at 5s intervals (60s total) and panic on failure.

## Project Structure

```
api/            ← protobuf definitions
app/            ← service implementations + web frontend
deploy/
  aspire/       ← local AppHost and Dapr components
  helm/         ← Helm chart (Postgres, Redis, pgAdmin)
  k8s/          ← Kubernetes manifests + Dapr component configs
  keycloak/     ← Keycloak realm config
pkg/            ← shared Go packages
third_party/    ← vendored proto imports (google, validate)
```
