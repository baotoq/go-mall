# Go Mall local observability

Tracing adds W3C context and correlated JSON request logs by default, but **no
collector and no separate diagnostics listener are enabled by default**. No
request body, query string, bearer token, customer ID or remote IP is exported
by these Go Mall trace adapters. Keep synthetic dev data in local traces.

1. Optionally start a loopback [Jaeger 2.23 development collector](https://www.jaegertracing.io/docs/2.23/getting-started/):
   ```sh
   docker run --rm --name gomall-jaeger \
     -p 127.0.0.1:4318:4318 -p 127.0.0.1:16686:16686 \
     cr.jaegertracing.io/jaegertracing/jaeger:2.23.0
   ```
2. On your dev computer, set `GOMALL_LOCAL_METRICS=1` for Aspire's private
   per-service scrape listeners. If using Jaeger, set
   `GOMALL_OTLP_ENDPOINT=http://127.0.0.1:4318` on the same `make dev` invocation.
   Both are opt-in; leave the trace variable unset for a metrics-only run.
   For a service started directly instead of Aspire, set its
   `GOMALL_METRICS_ADDR=127.0.0.1:<port>` explicitly.
3. Use a [local Prometheus binary](https://prometheus.io/docs/introduction/first_steps/)
   on that host:
   ```sh
   prometheus --web.listen-address=127.0.0.1:9090 \
     --config.file=deploy/observability/prometheus.yml
   curl -fsS http://127.0.0.1:20004/metrics
   ```
   Adjust ports in the config if using a development offset.

The endpoint and scrape listener reject non-loopback addresses. The OTLP
client uses no proxy, ignores credentials in generic OTLP header settings
and does not follow redirects. Do not route these diagnostics through
public ingress. The Compose-equivalent commands above are for disposable
local experiments, not production/Kubernetes installation.

Use `rate(gomall_rpc_requests_total[5m])` for request traffic, and divide the
matching rates of `gomall_rpc_duration_seconds_total` and
`gomall_rpc_requests_total` for mean latency. `saga_stale_pending_orders`
counts persisted workflow-backed orders still PENDING ten minutes after
their last update. Treat it as a triage signal, not proof of a stuck
workflow. Scenario counters are per process and may reflect replay. Queue
age, inbox duplicate counters and saga gauges are included in the private
scrape where relevant; take max per shared database for the same,
unpartitioned queue rather than adding its gauges across instances.

`go test ./pkg/observe ./pkg/dapr` exercises a real local HTTP → gRPC
trace chain, a synthetic loopback OTLP receiver and Prometheus exposition.
It does not require Aspire, Jaeger, Docker or a network destination.
