package data

import (
	"context"
	"gomall/pkg/observe"
	"os"

	catalogv1 "gomall/api/catalog/v1"
	"gomall/app/order/internal/biz"

	"github.com/go-kratos/kratos/v3/middleware/circuitbreaker"
	kgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type catalogClient struct {
	products catalogv1.CatalogServiceClient
}

// Only the read-only product lookup may retry. Both attempts share the
// caller's single deadline for all products in the order.
const catalogRetry = `{
  "methodConfig": [{
    "name": [{"service":"catalog.v1.CatalogService","method":"GetProduct"}],
    "retryPolicy": {
      "maxAttempts":2, "initialBackoff":"0.025s", "maxBackoff":"0.025s",
      "backoffMultiplier":1.0, "retryableStatusCodes":["UNAVAILABLE"]
    }
  }]
}`

func NewCatalogClient() (biz.CatalogClient, func(), error) {
	address := os.Getenv("CATALOG_GRPC_ADDR")
	if address == "" {
		address = "catalog:9000" // Kubernetes service; Aspire supplies its loopback endpoint.
	}
	conn, err := kgrpc.NewClient(context.Background(),
		kgrpc.WithEndpoint(address),
		kgrpc.WithTimeout(biz.CatalogBudget),
		kgrpc.WithMiddleware(observe.Client(), circuitbreaker.Client()),
		kgrpc.WithOptions(grpc.WithDefaultServiceConfig(catalogRetry)),
	)
	if err != nil {
		return nil, nil, err
	}
	return &catalogClient{products: catalogv1.NewCatalogServiceClient(conn)}, func() { _ = conn.Close() }, nil
}

func (client *catalogClient) GetProduct(ctx context.Context, id string) (biz.CatalogProduct, error) {
	product, err := client.products.GetProduct(ctx, &catalogv1.GetProductRequest{Id: id})
	switch status.Code(err) {
	case codes.NotFound, codes.InvalidArgument:
		return biz.CatalogProduct{}, biz.ErrProductUnavailable
	case codes.OK:
		if product.GetId() != id || product.GetCurrency() == "" || product.GetPriceCents() < 0 {
			return biz.CatalogProduct{}, biz.ErrCatalogUnavailable
		}
		return biz.CatalogProduct{
			Name: product.GetName(), ImageURL: product.GetImageUrl(),
			PriceCents: product.GetPriceCents(), Currency: product.GetCurrency(),
		}, nil
	default:
		return biz.CatalogProduct{}, err
	}
}
