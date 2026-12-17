// Package orderread provides a read-only Order contract for verified purchases.
// The caller supplies the verified subject and its own raw access token. No
// service credential or claimed order history is accepted.
package orderread

import (
	"context"
	"crypto/tls"
	"errors"
	"gomall/pkg/observe"
	"net"
	"strings"
	"time"

	orderv1 "gomall/api/order/v1"

	"github.com/go-kratos/kratos/v3/middleware/circuitbreaker"
	kgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

var (
	ErrNotFound     = errors.New("order not found")
	ErrUnauthorized = errors.New("authentication required")
	ErrUnavailable  = errors.New("order service unavailable")
)

type Client struct{ orders orderv1.OrderServiceClient }

func New(address string) (*Client, func(), error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || host == "" || port == "" {
		return nil, nil, errors.New("ORDER_GRPC_ADDR must be host:port")
	}
	opts := []kgrpc.ClientOption{
		kgrpc.WithEndpoint(address), kgrpc.WithTimeout(2 * time.Second), kgrpc.WithMiddleware(observe.Client(), circuitbreaker.Client()),
		kgrpc.WithOptions(grpc.WithDefaultServiceConfig(`{"methodConfig":[{"name":[{"service":"order.v1.OrderService","method":"GetOrder"}],"retryPolicy":{"maxAttempts":2,"initialBackoff":"0.025s","maxBackoff":"0.025s","backoffMultiplier":1.0,"retryableStatusCodes":["UNAVAILABLE"]}}]}`)),
	}
	if !net.ParseIP(host).IsLoopback() && host != "localhost" {
		opts = append(opts, kgrpc.WithTLSConfig(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}))
	}
	conn, err := kgrpc.NewClient(context.Background(), opts...)
	if err != nil {
		return nil, nil, err
	}
	return &Client{orders: orderv1.NewOrderServiceClient(conn)}, func() { _ = conn.Close() }, nil
}

func (c *Client) Get(ctx context.Context, id uuid.UUID, subject, token string) (*orderv1.Order, error) {
	if strings.TrimSpace(subject) == "" || strings.TrimSpace(token) == "" {
		return nil, ErrUnauthorized
	}
	if id == uuid.Nil {
		return nil, ErrNotFound
	}
	ctx = metadata.NewOutgoingContext(ctx, metadata.Pairs("authorization", "Bearer "+token))
	order, err := c.orders.GetOrder(ctx, &orderv1.GetOrderRequest{Id: id.String()})
	switch status.Code(err) {
	case codes.NotFound, codes.PermissionDenied, codes.InvalidArgument:
		return nil, ErrNotFound
	case codes.Unauthenticated:
		return nil, ErrUnauthorized
	case codes.OK:
		if order.GetId() != id.String() || order.GetUserId() != subject {
			return nil, ErrNotFound
		}
		return order, nil
	default:
		return nil, ErrUnavailable
	}
}
