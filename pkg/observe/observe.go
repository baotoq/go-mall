// Package observe supplies OpenTelemetry tracing and Prometheus exposition for
// Go Mall. It never enables a collector or diagnostics listener implicitly.
package observe

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"sync"
	"time"

	kratosError "github.com/go-kratos/kratos/v3/errors"
	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/transport"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const name = "gomall"

type Collector func(context.Context, io.Writer) error

var state = struct {
	sync.Mutex
	requests map[requestKey]requestStats
	extras   map[string]Collector
}{requests: make(map[requestKey]requestStats), extras: make(map[string]Collector)}

type requestKey struct{ transport, operation, outcome string }
type requestStats struct {
	count   uint64
	elapsed time.Duration
}

func ContextPropagation() propagation.TraceContext { return propagation.TraceContext{} }

func Client() middleware.Middleware {
	return func(next middleware.Handler) middleware.Handler {
		return func(ctx context.Context, in any) (any, error) {
			tr, ok := transport.FromClientContext(ctx)
			if !ok {
				return next(ctx, in)
			}
			ctx, span := otel.Tracer(name).Start(ctx, tr.Operation(), trace.WithSpanKind(trace.SpanKindClient),
				trace.WithAttributes(attribute.String("rpc.system", tr.Kind().String())))
			defer span.End()
			ContextPropagation().Inject(ctx, tr.RequestHeader())
			result, err := next(ctx, in)
			if err != nil {
				span.SetStatus(codes.Error, "upstream request failed")
			}
			return result, err
		}
	}
}

func Server(logger *slog.Logger) middleware.Middleware {
	return func(next middleware.Handler) middleware.Handler {
		return func(ctx context.Context, in any) (any, error) {
			tr, ok := transport.FromServerContext(ctx)
			if !ok {
				return next(ctx, in)
			}
			ctx = ContextPropagation().Extract(ctx, tr.RequestHeader())
			ctx, span := otel.Tracer(name).Start(ctx, tr.Operation(), trace.WithSpanKind(trace.SpanKindServer),
				trace.WithAttributes(attribute.String("rpc.system", tr.Kind().String())))
			defer span.End()
			start := time.Now()
			result, err := next(ctx, in)
			outcome := "ok"
			if err != nil {
				outcome = "server_error"
				if k := kratosError.FromError(err); k != nil && k.Code < 500 {
					outcome = "client_error"
				}
				if outcome == "server_error" {
					span.SetStatus(codes.Error, outcome)
				}
			}
			record(ctx, logger, requestKey{tr.Kind().String(), tr.Operation(), outcome}, time.Since(start))
			return result, err
		}
	}
}

func record(ctx context.Context, logger *slog.Logger, key requestKey, elapsed time.Duration) {
	state.Lock()
	stats := state.requests[key]
	stats.count++
	stats.elapsed += elapsed
	state.requests[key] = stats
	state.Unlock()
	if logger != nil {
		// Attach IDs directly so custom JSON handlers correlate too.
		sc := trace.SpanContextFromContext(ctx)
		attrs := []any{"transport", key.transport, "operation", key.operation, "outcome", key.outcome, "duration_ms", float64(elapsed) / float64(time.Millisecond)}
		if sc.IsValid() {
			attrs = append(attrs, "trace_id", sc.TraceID().String(), "span_id", sc.SpanID().String())
		}
		logger.Info("request complete", attrs...)
	}
}

// AddCollector wires process-owned data. Only the explicit loopback listener
// scrapes it. Existing per-service diagnostic routes keep their own contracts.
func AddCollector(name string, c Collector) {
	state.Lock()
	defer state.Unlock()
	state.extras[name] = c
}

func Metrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	var out bytes.Buffer
	state.Lock()
	fmt.Fprintln(&out, "# TYPE gomall_rpc_requests_total counter")
	for k, v := range state.requests {
		fmt.Fprintf(&out, `gomall_rpc_requests_total{transport=%q,operation=%q,outcome=%q} %d`+"\n", k.transport, k.operation, k.outcome, v.count)
	}
	fmt.Fprintln(&out, "# TYPE gomall_rpc_duration_seconds_total counter")
	for k, v := range state.requests {
		fmt.Fprintf(&out, `gomall_rpc_duration_seconds_total{transport=%q,operation=%q,outcome=%q} %g`+"\n", k.transport, k.operation, k.outcome, v.elapsed.Seconds())
	}
	extras := make([]Collector, 0, len(state.extras))
	for _, extra := range state.extras {
		extras = append(extras, extra)
	}
	state.Unlock()
	for _, collect := range extras {
		if err := collect(ctx, &out); err != nil {
			http.Error(w, "metrics temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write(out.Bytes())
}

func loopback(address string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return errors.New("must be a numeric loopback address with port")
	}
	ip, err := netip.ParseAddr(host)
	n, pErr := strconv.ParseUint(port, 10, 16)
	if err != nil || !ip.Unmap().IsLoopback() || pErr != nil || n == 0 {
		return errors.New("must be a numeric loopback address with port")
	}
	return nil
}

func traceEndpoint(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u == nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/v1/traces") || loopback(u.Host) != nil {
		return "", errors.New("GOMALL_OTLP_ENDPOINT must be an HTTP numeric loopback URL with an explicit port")
	}
	u.Path = "/v1/traces"
	return u.String(), nil
}

func provider(ctx context.Context, service, endpoint string) (*sdktrace.TracerProvider, error) {
	opts := []sdktrace.TracerProviderOption{sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", service)))}
	if endpoint != "" {
		destination, err := traceEndpoint(endpoint)
		if err != nil {
			return nil, err
		}
		client := &http.Client{
			Transport:     &http.Transport{DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext},
			Timeout:       3 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		exporter, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(destination),
			otlptracehttp.WithHTTPClient(client), otlptracehttp.WithHeaders(map[string]string{}),
			otlptracehttp.WithTimeout(3*time.Second),
			otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: false}))
		if err != nil {
			return nil, err
		}
		opts = append(opts, sdktrace.WithBatcher(exporter))
	}
	return sdktrace.NewTracerProvider(opts...), nil
}

// Start creates real trace context even without an exporter. Only GOMALL_
// specific opt-ins can bind a scrape port or send to a local trace collector.
func Start(service string, logger *slog.Logger) (func(), error) {
	addr := os.Getenv("GOMALL_METRICS_ADDR")
	if addr != "" {
		if err := loopback(addr); err != nil {
			return nil, fmt.Errorf("GOMALL_METRICS_ADDR: %w", err)
		}
	}
	p, err := provider(context.Background(), service, os.Getenv("GOMALL_OTLP_ENDPOINT"))
	if err != nil {
		return nil, err
	}
	shutdown := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = p.Shutdown(ctx)
	}
	if addr != "" {
		listener, err := net.Listen("tcp", addr)
		if err != nil {
			shutdown()
			return nil, fmt.Errorf("listen for local metrics: %w", err)
		}
		mux := http.NewServeMux()
		mux.HandleFunc("/metrics", Metrics)
		srv := &http.Server{Handler: mux, ReadHeaderTimeout: 2 * time.Second, WriteTimeout: 4 * time.Second, IdleTimeout: 10 * time.Second}
		go func() {
			if e := srv.Serve(listener); e != nil && !errors.Is(e, http.ErrServerClosed) && logger != nil {
				logger.Error("local metrics listener stopped", "err", e)
			}
		}()
		previous := shutdown
		shutdown = func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = srv.Shutdown(ctx)
			previous()
		}
	}
	otel.SetTracerProvider(p)
	otel.SetTextMapPropagator(ContextPropagation())
	return shutdown, nil
}
