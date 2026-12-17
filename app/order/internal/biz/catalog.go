package biz

import (
	"context"
	"errors"
	"time"

	orderv1 "gomall/api/order/v1"

	kerrors "github.com/go-kratos/kratos/v3/errors"
)

// CatalogBudget caps all lookups and retries for one quote, not each line.
const CatalogBudget = 500 * time.Millisecond

var (
	ErrPriceMismatch      = kerrors.Conflict(orderv1.ErrorReason_PRICE_MISMATCH.String(), "product price or currency changed")
	ErrProductUnavailable = kerrors.Conflict(orderv1.ErrorReason_PRODUCT_UNAVAILABLE.String(), "product is no longer available")
	ErrCatalogUnavailable = kerrors.ServiceUnavailable(orderv1.ErrorReason_CATALOG_UNAVAILABLE.String(), "cannot verify catalog prices")
)

type CatalogProduct struct {
	Name, ImageURL string
	PriceCents     int64
	Currency       string
}

type CatalogClient interface {
	GetProduct(ctx context.Context, id string) (CatalogProduct, error)
}

// validateCatalogPrices runs before opening the order transaction. The
// snapshot lives only for this request so two lines cannot observe different
// prices for the same SKU. Stock availability is decided during reservation.
func validateCatalogPrices(ctx context.Context, catalog CatalogClient, order *Order) error {
	ctx, cancel := context.WithTimeout(ctx, CatalogBudget)
	defer cancel()
	products := make(map[string]CatalogProduct)
	for i := range order.Items {
		item := &order.Items[i]
		if item.ProductID == "" {
			return ErrProductUnavailable
		}
		product, ok := products[item.ProductID]
		if !ok {
			if err := ctx.Err(); err != nil {
				return ErrCatalogUnavailable
			}
			var err error
			product, err = catalog.GetProduct(ctx, item.ProductID)
			if errors.Is(err, ErrProductUnavailable) {
				return ErrProductUnavailable
			}
			if err != nil {
				return ErrCatalogUnavailable
			}
			products[item.ProductID] = product
		}
		if product.PriceCents != item.PriceCents || product.Currency != order.Currency || item.Currency != order.Currency {
			return ErrPriceMismatch
		}
		item.Name, item.ImageURL = product.Name, product.ImageURL
	}
	if err := ctx.Err(); err != nil {
		return ErrCatalogUnavailable
	}
	return nil
}
