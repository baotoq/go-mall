package observe

import (
	"bytes"
	"context"
	"encoding/hex"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	catalogv1 "gomall/api/catalog/v1"
	"gomall/pkg/bootstrap"

	kgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

type catalogStub struct {
	catalogv1.UnimplementedCatalogServiceServer
	call func(context.Context, *catalogv1.ListCategoriesRequest) (*catalogv1.ListCategoriesResponse, error)
}

func (s catalogStub) ListCategories(ctx context.Context, r *catalogv1.ListCategoriesRequest) (*catalogv1.ListCategoriesResponse, error) {
	return s.call(ctx, r)
}

func TestTrace_HTTPToGRPC_correlatesSpansAndScrape(t *testing.T) {
	// Arrange: genuine Kratos transports and a fake loopback OTLP collector.
	traces := make(chan *v1.ExportTraceServiceRequest, 8)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/traces", r.URL.Path)
		assert.Empty(t, r.Header.Get("Authorization"))
		var msg v1.ExportTraceServiceRequest
		raw, err := io.ReadAll(r.Body)
		if !assert.NoError(t, err) || !assert.NoError(t, proto.Unmarshal(raw, &msg)) {
			w.WriteHeader(400)
			return
		}
		traces <- &msg
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(200)
	}))
	defer collector.Close()
	ctx := context.Background()
	sdk, err := provider(ctx, "integration", collector.URL)
	require.NoError(t, err)
	otel.SetTracerProvider(sdk)
	defer sdk.Shutdown(ctx)
	logger := bootstrap.NewLogger("synthetic", "integration", "")
	// A buffer under a JSON logger lets us check the trace/log contract.
	var log bytes.Buffer
	capture := slog.New(slog.NewJSONHandler(&log, nil))
	grpcListener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	grpc := kgrpc.NewServer(kgrpc.Listener(grpcListener), kgrpc.Endpoint(&url.URL{Scheme: "grpc", Host: grpcListener.Addr().String()}), kgrpc.Middleware(Server(logger)))
	catalogv1.RegisterCatalogServiceServer(grpc, catalogStub{call: func(context.Context, *catalogv1.ListCategoriesRequest) (*catalogv1.ListCategoriesResponse, error) {
		return &catalogv1.ListCategoriesResponse{}, nil
	}})
	done := make(chan error, 1)
	go func() { done <- grpc.Start(ctx) }()
	t.Cleanup(func() { _ = grpc.Stop(ctx); assert.NoError(t, <-done) })
	conn, err := kgrpc.NewClient(ctx, kgrpc.WithEndpoint(grpcListener.Addr().String()), kgrpc.WithMiddleware(Client()))
	require.NoError(t, err)
	defer conn.Close()
	client := catalogv1.NewCatalogServiceClient(conn)
	app := khttp.NewServer(khttp.Middleware(Server(capture)))
	catalogv1.RegisterCatalogServiceHTTPServer(app, catalogStub{call: func(ctx context.Context, req *catalogv1.ListCategoriesRequest) (*catalogv1.ListCategoriesResponse, error) {
		return client.ListCategories(ctx, req)
	}})
	const traceID = "0af7651916cd43dd8448eb211c80319c"
	const parent = "b7ad6b7169203331"
	req := httptest.NewRequest("GET", "/v1/categories?secret=not-for-tracing", nil)
	req.Header.Set("Traceparent", "00-"+traceID+"-"+parent+"-01")
	req.Header.Set("Authorization", "Bearer not-for-tracing")
	response := httptest.NewRecorder()

	// Act.
	app.ServeHTTP(response, req)
	require.NoError(t, sdk.ForceFlush(ctx))
	metrics := httptest.NewRecorder()
	Metrics(metrics, httptest.NewRequest("GET", "/metrics", nil))

	// Assert parent chain, log correlation and bounded operation labels.
	require.Equal(t, 200, response.Code, response.Body.String())
	var observed []*v1.ExportTraceServiceRequest
	for len(traces) > 0 {
		observed = append(observed, <-traces)
	}
	encoded := false
	childrenByParent := map[string]string{}
	for _, batch := range observed {
		for _, resource := range batch.ResourceSpans {
			for _, scope := range resource.ScopeSpans {
				for _, s := range scope.Spans {
					assert.Equal(t, traceID, hex.EncodeToString(s.TraceId))
					childrenByParent[hex.EncodeToString(s.ParentSpanId)] = hex.EncodeToString(s.SpanId)
					raw, _ := proto.Marshal(s)
					assert.NotContains(t, string(raw), "not-for-tracing")
					encoded = true
				}
			}
		}
	}
	require.True(t, encoded)
	httpSpan := childrenByParent[parent]
	grpcClientSpan := childrenByParent[httpSpan]
	require.NotEmpty(t, childrenByParent[grpcClientSpan])
	assert.NotEmpty(t, httpSpan)
	assert.NotEmpty(t, grpcClientSpan)
	assert.Contains(t, log.String(), httpSpan)
	assert.Contains(t, log.String(), traceID)
	assert.Contains(t, metrics.Body.String(), `gomall_rpc_requests_total{transport="http",operation="/catalog.v1.CatalogService/ListCategories",outcome="ok"} 1`)
	assert.Contains(t, metrics.Body.String(), `gomall_rpc_requests_total{transport="grpc",operation="/catalog.v1.CatalogService/ListCategories",outcome="ok"} 1`)
}

func TestTrace_DisabledOrRemoteConfiguration_staysLocal(t *testing.T) {
	// Arrange and Act.
	for _, address := range []string{"https://external.example:443", "http://localhost:4318", "http://0.0.0.0:4318", "http://127.0.0.1:4318/elsewhere", "http://user@127.0.0.1:4318", "http://127.0.0.1:4318?token=secret"} {
		_, err := traceEndpoint(address)
		// Assert.
		assert.Error(t, err, address)
	}
	for _, address := range []string{"0.0.0.0:20001", "not-an-address", "127.0.0.1:0", "127.0.0.1:65536"} {
		assert.Error(t, loopback(address), address)
	}
	got, err := traceEndpoint("http://[::1]:4318")
	require.NoError(t, err)
	assert.Equal(t, "http://[::1]:4318/v1/traces", got)

	// Ambient vendor settings must not opt-in anything.
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://external.invalid:443")
	t.Setenv("GOMALL_OTLP_ENDPOINT", "")
	t.Setenv("GOMALL_METRICS_ADDR", "")
	stop, err := Start("no-export", nil)
	require.NoError(t, err)
	defer stop()
	_, span := otel.Tracer("test").Start(context.Background(), "test")
	assert.True(t, span.SpanContext().IsValid())
	span.End()
}

func TestStart_ExplicitLoopback_servesPrometheusOnlyOnPrivateMux(t *testing.T) {
	// Arrange
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := listener.Addr().String()
	require.NoError(t, listener.Close())
	t.Setenv("GOMALL_METRICS_ADDR", addr)
	t.Setenv("GOMALL_OTLP_ENDPOINT", "")
	AddCollector("private_fixture", func(_ context.Context, w io.Writer) error {
		_, err := io.WriteString(w, "fixture_pending 2\n")
		return err
	})
	t.Cleanup(func() { state.Lock(); delete(state.extras, "private_fixture"); state.Unlock() })

	// Act
	stop, err := Start("local-only", nil)
	require.NoError(t, err)
	defer stop()
	client := &http.Client{Transport: &http.Transport{}, Timeout: 2 * time.Second}
	defer client.CloseIdleConnections()
	response, err := client.Get("http://" + addr + "/metrics")
	require.NoError(t, err)
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	missing, err := client.Get("http://" + addr + "/v1/orders")
	require.NoError(t, err)
	defer missing.Body.Close()

	// Assert
	assert.Equal(t, 200, response.StatusCode)
	assert.Contains(t, response.Header.Get("Content-Type"), "version=0.0.4")
	assert.Contains(t, string(body), "fixture_pending 2")
	assert.Equal(t, 404, missing.StatusCode)
}
