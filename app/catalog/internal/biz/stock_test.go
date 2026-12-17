package biz_test

import (
	"context"
	"testing"

	"gomall/app/catalog/internal/biz"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stockStub struct {
	reserved []biz.StockItem
}

func (s *stockStub) Reserve(_ context.Context, _ biz.StockTx, order biz.StockOrder) error {
	s.reserved = order.Items
	return nil
}
func (s *stockStub) Release(context.Context, biz.StockTx, uuid.UUID) error { return nil }

func TestStockUsecase_RepeatedProducts_aggregatesInLockOrder(t *testing.T) {
	// Arrange
	first := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	second := uuid.MustParse("22222222-2222-4222-8222-222222222222")
	repo := &stockStub{}
	uc := biz.NewStockUsecase(repo)
	order := biz.StockOrder{OrderID: uuid.New(), Items: []biz.StockItem{{ProductID: second, Quantity: 1}, {ProductID: first, Quantity: 1}, {ProductID: second, Quantity: 2}}}

	// Act
	err := uc.Reserve(context.Background(), nil, order)

	// Assert
	require.NoError(t, err)
	assert.Equal(t, []biz.StockItem{{ProductID: first, Quantity: 1}, {ProductID: second, Quantity: 3}}, repo.reserved)
}

func TestStockUsecase_InvalidOrder_noReservation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		order biz.StockOrder
	}{
		{"missing ID", biz.StockOrder{Items: []biz.StockItem{{ProductID: uuid.New(), Quantity: 1}}}},
		{"no lines", biz.StockOrder{OrderID: uuid.New(), Items: []biz.StockItem{}}},
		{"missing SKU", biz.StockOrder{OrderID: uuid.New(), Items: []biz.StockItem{{Quantity: 1}}}},
		{"negative", biz.StockOrder{OrderID: uuid.New(), Items: []biz.StockItem{{ProductID: uuid.New(), Quantity: -1}}}},
		{"zero", biz.StockOrder{OrderID: uuid.New(), Items: []biz.StockItem{{ProductID: uuid.New()}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			repo := &stockStub{}
			uc := biz.NewStockUsecase(repo)

			// Act
			err := uc.Reserve(context.Background(), nil, tc.order)

			// Assert
			require.Error(t, err)
			assert.Nil(t, repo.reserved)
		})
	}
}
