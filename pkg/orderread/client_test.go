package orderread_test

import (
	"context"
	"net"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	orderv1 "gomall/api/order/v1"
	"gomall/pkg/orderread"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type orderFixture struct {
	orderv1.UnimplementedOrderServiceServer
}

func (*orderFixture) GetOrder(ctx context.Context, r *orderv1.GetOrderRequest) (*orderv1.Order, error) {
	tokens := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(tokens) != 1 {
		return nil, status.Error(codes.Unauthenticated, "authorization required")
	}
	switch tokens[0] {
	case "Bearer missing":
		return nil, status.Error(codes.NotFound, "missing")
	case "Bearer wrong-id":
		return &orderv1.Order{Id: uuid.NewString(), UserId: "buyer"}, nil
	case "Bearer valid":
		return &orderv1.Order{Id: r.Id, UserId: "buyer", Status: orderv1.OrderStatus_DELIVERED, Items: []*orderv1.OrderItem{{ProductId: "sku", Quantity: 2}}}, nil
	case "Bearer outage":
		return nil, status.Error(codes.Unavailable, "offline")
	default:
		return nil, status.Error(codes.Unauthenticated, "invalid")
	}
}

func TestReadOrder_MatchingSession_onlyReturnsOwnOrder(t *testing.T) {
	t.Parallel()
	// Arrange
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv := grpc.NewServer()
	orderv1.RegisterOrderServiceServer(srv, &orderFixture{})
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(srv.Stop)
	client, closeClient, err := orderread.New(listener.Addr().String())
	require.NoError(t, err)
	t.Cleanup(closeClient)
	for _, tc := range []struct {
		token, subject string
		want           error
	}{
		{"valid", "buyer", nil}, {"valid", "other", orderread.ErrNotFound}, {"missing", "buyer", orderread.ErrNotFound},
		{"wrong-id", "buyer", orderread.ErrNotFound}, {"bad", "buyer", orderread.ErrUnauthorized}, {"outage", "buyer", orderread.ErrUnavailable},
	} {
		t.Run(tc.token+"_"+tc.subject, func(t *testing.T) {
			// Arrange
			id := uuid.New()
			// Act
			order, err := client.Get(context.Background(), id, tc.subject, tc.token)
			// Assert
			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
				assert.Nil(t, order)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, id.String(), order.Id)
			assert.Equal(t, orderv1.OrderStatus_DELIVERED, order.Status)
			require.Len(t, order.Items, 1)
			assert.EqualValues(t, 2, order.Items[0].Quantity)
		})
	}
}
