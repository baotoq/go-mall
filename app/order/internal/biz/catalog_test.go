package biz_test

import (
	"context"
	"errors"
	"testing"
	"time"

	orderv1 "gomall/api/order/v1"
	"gomall/app/order/internal/biz"

	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type catalogPrices map[string]int64

func (prices catalogPrices) GetProduct(_ context.Context, id string) (biz.CatalogProduct, error) {
	price, ok := prices[id]
	if !ok {
		return biz.CatalogProduct{}, biz.ErrProductUnavailable
	}
	return biz.CatalogProduct{Name: "Catalog " + id, PriceCents: price, Currency: "USD"}, nil
}

type catalogFunc func(context.Context, string) (biz.CatalogProduct, error)

func (f catalogFunc) GetProduct(ctx context.Context, id string) (biz.CatalogProduct, error) {
	return f(ctx, id)
}

func TestOrderUsecase_CreateInvalidQuote_blocksOrderAndEvent(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		catalog  biz.CatalogClient
		currency string
		reason   orderv1.ErrorReason
	}{
		{"missing", catalogPrices{}, "USD", orderv1.ErrorReason_PRODUCT_UNAVAILABLE},
		{"stale price", catalogPrices{"p1": 99}, "USD", orderv1.ErrorReason_PRICE_MISMATCH},
		{"changed currency", catalogPrices{"p1": 100}, "EUR", orderv1.ErrorReason_PRICE_MISMATCH},
		{"unavailable", catalogFunc(func(context.Context, string) (biz.CatalogProduct, error) {
			return biz.CatalogProduct{}, errors.New("unreachable")
		}), "USD", orderv1.ErrorReason_CATALOG_UNAVAILABLE},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange
			repo, ob := newStubOrderRepo(), &recordingOutbox{}
			uc := biz.NewOrderUsecase(repo, ob, tc.catalog)
			order := &biz.Order{Currency: tc.currency, Items: []biz.OrderItem{{ProductID: "p1", PriceCents: 100, Quantity: 1}}}

			// Act
			_, err := uc.Create(context.Background(), order)

			// Assert
			require.Error(t, err)
			assert.Equal(t, tc.reason.String(), kerrors.FromError(err).Reason)
			assert.Empty(t, repo.orders)
			assert.Empty(t, ob.publishCalls)
		})
	}
}

func TestOrderUsecase_CreateDuplicateSKU_validatesEveryLineUnderOneBudget(t *testing.T) {
	t.Parallel()
	// Arrange
	repo, ob := newStubOrderRepo(), &recordingOutbox{}
	var deadlines []time.Time
	catalog := catalogFunc(func(ctx context.Context, id string) (biz.CatalogProduct, error) {
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		deadlines = append(deadlines, deadline)
		return catalogPrices{"p1": 100, "p2": 200}.GetProduct(ctx, id)
	})
	uc := biz.NewOrderUsecase(repo, ob, catalog)
	order := &biz.Order{Items: []biz.OrderItem{
		{ProductID: "p1", PriceCents: 100, Quantity: 2},
		{ProductID: "p2", PriceCents: 200, Quantity: 1},
		{ProductID: "p1", PriceCents: 101, Quantity: 1},
	}}

	// Act
	_, err := uc.Create(context.Background(), order)

	// Assert
	require.ErrorIs(t, err, biz.ErrPriceMismatch)
	require.Len(t, deadlines, 2)
	assert.Equal(t, deadlines[0], deadlines[1])
	assert.LessOrEqual(t, time.Until(deadlines[0]), 500*time.Millisecond)
	assert.Empty(t, repo.orders)
	assert.Empty(t, ob.publishCalls)
}

func TestCheckout_PriceChange_rejectsBeforeSchedulingAndPersisting(t *testing.T) {
	t.Parallel()
	// Arrange
	prices := catalogPrices{"p1": 101}
	repo, ob := newStubOrderRepo(), &recordingOutbox{}
	uc := biz.NewOrderUsecase(repo, ob, prices)
	checkout := biz.NewCheckoutUsecase(nil, nil, defaultSagaCfg(), noopLogger(), prices)
	in := checkoutInput("wf", "u1")

	// Act
	_, _, scheduleErr := checkout.Schedule(context.Background(), in)
	_, createErr := uc.CreateForCheckout(context.Background(), in)

	// Assert
	require.ErrorIs(t, scheduleErr, biz.ErrPriceMismatch)
	require.ErrorIs(t, createErr, biz.ErrPriceMismatch)
	assert.Empty(t, repo.orders)
	assert.Empty(t, ob.publishCalls)
}

func TestCheckout_Replay_preservesCommittedQuote(t *testing.T) {
	t.Parallel()
	// Arrange
	prices := catalogPrices{"p1": 100}
	repo, ob := newStubOrderRepo(), &recordingOutbox{}
	uc := biz.NewOrderUsecase(repo, ob, prices)
	in := checkoutInput("wf", "u1")
	id, err := uc.CreateForCheckout(context.Background(), in)
	require.NoError(t, err)
	prices["p1"] = 200

	// Act
	replayed, err := uc.CreateForCheckout(context.Background(), in)

	// Assert
	require.NoError(t, err)
	assert.Equal(t, id, replayed)
	assert.Len(t, ob.publishCalls, 1)
	require.Len(t, repo.orders, 1)
	for _, o := range repo.orders {
		assert.Equal(t, int64(100), o.TotalCents)
		assert.Equal(t, "Catalog p1", o.Items[0].Name)
	}
}
