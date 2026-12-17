# Optional local Phase 3 apps

| Opt-in variable | App | HTTP | Dapr HTTP | Dapr gRPC | Dev database |
| --- | --- | ---: | ---: | ---: | --- |
| GOMALL_LOCAL_GATEWAY=1 | gateway | 8017 | none | none | none |
| GOMALL_LOCAL_REPORTING=1 | reporting | 8024 | 13524 | 15024 | reporting-db |

```sh
GOMALL_LOCAL_GATEWAY=1 GOMALL_LOCAL_REPORTING=1 make dev
curl -fsS http://127.0.0.1:8017/healthz
```

These apps are independent opt-ins. Both HTTP endpoints are non-proxied:
the processes bind loopback. The standard `GOMALL_E2E_PORT_OFFSET` applies to
all ports, database secrets, Keycloak and the gateway's explicit origins.
The gateway does not change the storefront's default API routing. It uses
numeric loopback for JWKS and the AppHost's Keycloak URL for token issuer.
Use a fresh dev realm import with the `gomall-gateway` and `gomall-reporting`
audiences. Reporting's role is `reporting-admin`; local wiring does not grant
it to any account. If reporting is enabled, the web receives its HTTP URL
as `REPORTING_API_URL`. Use a fresh reporting database; local historical
projection reconciliation and production deployment are not implied.
