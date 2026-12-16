# Working in go-mall

Go-mall is a Kratos v3 monorepo with catalog, cart, order, and payment services.
The Next.js storefront lives in `app/web`. Read the relevant app's `AGENTS.md`
for domain rules and verification commands.

## Local development

Run these commands from the repository root.

| Command | Purpose |
| --- | --- |
| `make init` | Install code-generation tools |
| `make dev` | Start the local stack with Aspire and print the dashboard URL |
| `make build` | Build the Go service binaries |
| `make api` | Regenerate API protobuf, gRPC, HTTP, and OpenAPI output |
| `make config` | Regenerate internal config protobuf output |
| `make generate` | Run Go code generation and tidy the module |
| `make all` | Run API, config, and Go code generation |
| `make test-e2e-smoke` | Run Aspire purchase and API smoke tests |
| `make test-e2e` | Run storefront, HTTP, and gRPC E2E tests on Aspire |
| `make test-e2e-full` | Run the default, saga, and recovery E2E profiles |

From a Go service directory, use `make wire` after provider changes, `make ent`
after schema changes, `make run` to start the service, and `make test` for its Go
tests. Use `go test -run TestFunctionName ./internal/...` for a focused run.
See [README.md](README.md) for prerequisites and ports. For Kubernetes changes,
validate the affected manifests with `kubectl kustomize deploy/k8s/base`.

## Go services

- Define HTTP and gRPC contracts under `api/<service>/v1/`, then run
  `make api`. Make changes to Ent schemas, Wire providers, and protobuf sources
  before regenerating their outputs.
- Keep transport conversion in `internal/service`, business rules and repository
  interfaces in `internal/biz`, and persistence in `internal/data`. The service
  calls biz. Data implements biz interfaces and Wire connects them in
  `cmd/server`. Keep direct data and Ent imports out of service and biz.
- Use `github.com/go-kratos/kratos/v3` and the matching contrib middleware where
  needed. Follow each service's HTTP and gRPC setup in `internal/server`.
  Stable application error reasons come from `api/<service>/v1/error_reason.proto`
  and are passed as `v1.ErrorReason_XXX.String()`.
- For protobuf request constraints, follow Order's `buf.validate` annotations
  and `pkg/server.ProtoValidation()` on HTTP and gRPC. Keep invariants needed
  by direct callers and Dapr workflows in biz. Some services still validate
  requests in their service layer.
- Service config lives in `configs/config.yaml` with protobuf types under
  `internal/conf`. Dapr supplies runtime secrets. Service-specific
  `<SERVICE>_DATABASE_CONNECTION_STRING` keys fall back to
  `DATABASE_CONNECTION_STRING`. Catalog also reads `KEYCLOAK_JWKS_URL`.
  Check the service entry point and `deploy/aspire/apphost.go` for local wiring.
- Order and payment have Dapr Pub/Sub subscribers and transactional
  outbox/inbox paths. Check the subscriber and workflow code when changing
  event handling or payment transitions.

## Go tests

- Use TDD for behavior changes. Confirm the test fails for the intended reason
  before implementing the fix. Exercise public behavior through external test
  packages (`package <pkg>_test`).
- Name tests `TestSubject_Scenario_expected`. Include separate `// Arrange`,
  `// Act`, and `// Assert` sections in tests and table-driven subtests. Use
  a table when cases share setup and assertions.
- Use `testify/assert` for regular checks and `testify/require` when a failed
  assertion would make later lines unsafe. Use `ErrorIs` for sentinel errors,
  `status.Code` for gRPC codes, and `errors.FromError(err).Reason` for Kratos
  error reasons.
- Use hand-written stubs at repository boundaries. For persistence integration
  tests, follow the PostgreSQL Testcontainers setup in
  `app/catalog/internal/data/data_test.go` or `pkg/outbox/outbox_integration_test.go`.
  Test observable outcomes and keep framework behavior and internal call
  sequences out of assertions.
- Pass `context.Background()` unless exercising cancellation or deadlines. Use
  `t.Parallel()` for tests that can safely run independently.

## Agent tools

Start the agent from the repository root. Codex reads the project MCP servers
from `.codex/config.toml` in a trusted checkout. Claude Code reads `.mcp.json`
and may prompt for project-server approval. Restart the agent session after
config changes.

- **Next.js DevTools** can inspect a running Next.js development server. Start
  the stack with `make dev` and use the storefront URL or port shown by Aspire.
  For documentation lookup, use `app/web` as the Next.js project directory.
- **shadcn** reads the registry configuration in `app/web/components.json`.
  Use it to find or inspect registry items before changing the UI.
