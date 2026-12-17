package data_test

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	catalogv1 "gomall/api/catalog/v1"
	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/data"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type catalogServer struct {
	catalogv1.UnimplementedCatalogServiceServer
	attempts atomic.Int32
}

func (server *catalogServer) GetProduct(ctx context.Context, req *catalogv1.GetProductRequest) (*catalogv1.Product, error) {
	switch req.Id {
	case "gone":
		return nil, status.Error(codes.NotFound, "missing")
	case "invalid":
		return nil, status.Error(codes.InvalidArgument, "invalid product ID")
	case "wrong-id":
		return &catalogv1.Product{Id: "other", PriceCents: 250, Currency: "USD"}, nil
	case "retry":
		if server.attempts.Add(1) == 1 {
			return nil, status.Error(codes.Unavailable, "temporary")
		}
	}
	return &catalogv1.Product{Id: req.Id, Name: "Fixture", PriceCents: 250, Currency: "USD"}, nil
}

func TestCatalogClient_GetProduct_handlesTransportOutcomes(t *testing.T) {
	// Arrange
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	server := grpc.NewServer()
	catalogv1.RegisterCatalogServiceServer(server, &catalogServer{})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	t.Setenv("CATALOG_GRPC_ADDR", listener.Addr().String())
	client, cleanup, err := data.NewCatalogClient()
	require.NoError(t, err)
	t.Cleanup(cleanup)
	for _, tc := range []struct {
		id  string
		err error
	}{
		{"valid", nil},
		{"retry", nil},
		{"wrong-id", biz.ErrCatalogUnavailable},
		{"gone", biz.ErrProductUnavailable},
		{"invalid", biz.ErrProductUnavailable},
	} {
		t.Run(tc.id, func(t *testing.T) {
			// Arrange
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()

			// Act
			product, err := client.GetProduct(ctx, tc.id)

			// Assert
			if tc.err != nil {
				require.ErrorIs(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, biz.CatalogProduct{Name: "Fixture", PriceCents: 250, Currency: "USD"}, product)
		})
	}
}
