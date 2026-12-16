package server

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	v1 "gomall/api/order/v1"
	"gomall/app/order/internal/conf"
	"gomall/app/order/internal/service"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestCreateOrderValidationAcrossTransports(t *testing.T) {
	t.Parallel()

	// Invalid requests must be rejected before reaching the use case.
	order := service.NewOrderService(nil, nil, nil)
	cfg := &conf.Server{Http: &conf.Server_HTTP{}, Grpc: &conf.Server_GRPC{}}
	httpServer := NewHTTPServer(cfg, order, &OrderSubscriber{}, slog.Default())
	grpcServer := NewGRPCServer(cfg, order, slog.Default())
	listener := bufconn.Listen(1024 * 1024)
	go func() { _ = grpcServer.Serve(listener) }()
	t.Cleanup(grpcServer.Server.Stop)
	conn, err := grpc.NewClient("passthrough:///order-test",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	client := v1.NewOrderServiceClient(conn)

	cases := []struct {
		name  string
		items []*v1.CreateOrderItem
		want  string
	}{
		{"empty items", nil, "items"},
		{"missing item", []*v1.CreateOrderItem{nil}, "items[0].quantity"},
		{"negative quantity", []*v1.CreateOrderItem{{Quantity: -1}}, "items[0].quantity"},
		{"negative price", []*v1.CreateOrderItem{{PriceCents: -1, Quantity: 1}}, "items[0].price_cents"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			request := &v1.CreateOrderRequest{UserId: "user", SessionId: "session", Items: tt.items}
			body, err := protojson.Marshal(request)
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPost, "/v1/orders", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/protojson")
			req.Header.Set("Accept", "application/protojson")
			res := httptest.NewRecorder()
			httpServer.ServeHTTP(res, req)
			require.Equal(t, http.StatusBadRequest, res.Code)
			require.Contains(t, res.Body.String(), "VALIDATOR")
			require.Contains(t, res.Body.String(), tt.want)

			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			_, err = client.CreateOrder(ctx, request)
			require.Equal(t, codes.InvalidArgument, status.Code(err))
			require.ErrorContains(t, err, tt.want)
		})
	}
}
