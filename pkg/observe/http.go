package observe

import (
	"log/slog"
	"net/http"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// HTTP instruments an explicitly named raw handler without collecting URL
// parameters, payload, authentication tokens or headers other than W3C trace context.
func HTTP(logger *slog.Logger, operation string, next http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := ContextPropagation().Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		ctx, span := otel.Tracer(name).Start(ctx, operation, trace.WithSpanKind(trace.SpanKindServer))
		defer span.End()
		start := time.Now()
		result := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(result, r.WithContext(ctx))
		outcome := "ok"
		if result.status >= 500 {
			outcome = "server_error"
			span.SetStatus(codes.Error, "server_error")
		} else if result.status >= 400 {
			outcome = "client_error"
		}
		record(ctx, logger, requestKey{"http", operation, outcome}, time.Since(start))
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *statusWriter) WriteHeader(status int) {
	if !w.wrote && (status >= 200 || status == http.StatusSwitchingProtocols) {
		w.status = status
		w.wrote = true
	}
	w.ResponseWriter.WriteHeader(status)
}
func (w *statusWriter) Write(p []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}
