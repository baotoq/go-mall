//go:build integration

package e2e_test

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	cart "gomall/api/cart/v1"
	catalog "gomall/api/catalog/v1"
	order "gomall/api/order/v1"
	payment "gomall/api/payment/v1"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestGRPC(t *testing.T) {
	token, sub := os.Getenv("GOMALL_E2E_GRPC_TOKEN"), os.Getenv("GOMALL_E2E_GRPC_SUB")
	require.NotEmpty(t, token, "run via the Playwright gRPC spec")
	require.NotEmpty(t, sub)
	catalogToken := os.Getenv("GOMALL_E2E_CATALOG_TOKEN")
	require.NotEmpty(t, catalogToken)

	for _, tc := range []struct {
		name string
		port int
		run  func(*testing.T, context.Context, *grpc.ClientConn)
	}{
		{"catalog", 9001, func(t *testing.T, ctx context.Context, conn *grpc.ClientConn) {
			client := catalog.NewCatalogServiceClient(conn)
			id := uuid.NewString()
			input := &catalog.CreateCategoryRequest{Name: id, Slug: id}
			_, err := client.CreateCategory(ctx, input)
			require.Equal(t, codes.Unauthenticated, status.Code(err))
			shopper := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
			_, err = client.CreateCategory(shopper, input)
			require.Equal(t, codes.PermissionDenied, status.Code(err))
			auth := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+catalogToken)
			created, err := client.CreateCategory(auth, input)
			require.NoError(t, err)
			t.Cleanup(func() {
				cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_, err := client.DeleteCategory(metadata.AppendToOutgoingContext(cleanup, "authorization", "Bearer "+catalogToken), &catalog.DeleteCategoryRequest{Id: created.Id})
				require.NoError(t, err)
			})
			got, err := client.GetCategory(ctx, &catalog.GetCategoryRequest{Id: created.Id})
			require.NoError(t, err)
			require.Equal(t, input.Name, got.Name)
		}},
		{"cart", 9002, func(t *testing.T, ctx context.Context, conn *grpc.ClientConn) {
			client := cart.NewCartServiceClient(conn)
			session := uuid.NewString()
			input := &cart.AddItemRequest{SessionId: session, ProductId: uuid.NewString(), Name: "Fixture", PriceCents: 1250, Currency: "USD", Quantity: 2}
			_, err := client.AddItem(ctx, input)
			require.Equal(t, codes.Unauthenticated, status.Code(err))
			auth := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
			_, err = client.AddItem(auth, input)
			require.NoError(t, err)
			got, err := client.GetCart(auth, &cart.GetCartRequest{SessionId: session})
			require.NoError(t, err)
			require.EqualValues(t, 2500, got.TotalCents)
			require.Len(t, got.Items, 1)
		}},
		{"order", 9004, func(t *testing.T, ctx context.Context, conn *grpc.ClientConn) {
			client := order.NewOrderServiceClient(conn)
			input := &order.CreateOrderRequest{SessionId: uuid.NewString(), Currency: "USD"}
			_, err := client.CreateOrder(ctx, input)
			require.Equal(t, codes.Unauthenticated, status.Code(err))
			auth := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
			_, err = client.CreateOrder(auth, input)
			require.Equal(t, codes.InvalidArgument, status.Code(err))
			offset, _ := strconv.Atoi(os.Getenv("GOMALL_E2E_PORT_OFFSET"))
			catalogConn, err := grpc.NewClient(fmt.Sprintf("localhost:%d", 9001+offset), grpc.WithTransportCredentials(insecure.NewCredentials()))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, catalogConn.Close()) })
			product, err := catalog.NewCatalogServiceClient(catalogConn).CreateProduct(metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+catalogToken), &catalog.CreateProductRequest{
				Name: "Fixture", Slug: uuid.NewString(), PriceCents: 1250, Currency: "USD", Stock: 12,
			})
			require.NoError(t, err)
			input.Items = []*order.CreateOrderItem{{ProductId: product.Id, Name: product.Name, PriceCents: product.PriceCents, Quantity: 2}}
			created, err := client.CreateOrder(auth, input)
			require.NoError(t, err)
			got, err := client.GetOrder(auth, &order.GetOrderRequest{Id: created.Id})
			require.NoError(t, err)
			require.Equal(t, sub, got.UserId)
			require.EqualValues(t, 2500, got.TotalCents)
			require.Equal(t, order.OrderStatus_PENDING, got.Status)
		}},
		{"payment", 9003, func(t *testing.T, ctx context.Context, conn *grpc.ClientConn) {
			client := payment.NewPaymentServiceClient(conn)
			input := &payment.CreatePaymentRequest{OrderId: uuid.NewString(), UserId: sub, AmountCents: 2500, Currency: "USD", Provider: "test"}
			_, err := client.CreatePayment(ctx, input)
			require.Equal(t, codes.Unauthenticated, status.Code(err))
			auth := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
			created, err := client.CreatePayment(auth, input)
			require.NoError(t, err)
			got, err := client.GetPayment(auth, &payment.GetPaymentRequest{Id: created.Id})
			require.NoError(t, err)
			require.Equal(t, sub, got.UserId)
			require.EqualValues(t, input.AmountCents, got.AmountCents)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			offset, _ := strconv.Atoi(os.Getenv("GOMALL_E2E_PORT_OFFSET"))
			conn, err := grpc.NewClient(fmt.Sprintf("localhost:%d", tc.port+offset), grpc.WithTransportCredentials(insecure.NewCredentials()))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, conn.Close()) })
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			tc.run(t, ctx, conn)
		})
	}
}
