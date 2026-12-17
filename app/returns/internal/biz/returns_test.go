package biz_test

import (
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "gomall/api/order/v1"
	"gomall/app/returns/internal/biz"
	"math"
	"testing"
)

func TestQuote_PartialQuantities_allocatesChargedTotalExactly(t *testing.T) {
	// Arrange
	sku := uuid.New()
	order := &v1.Order{Id: uuid.NewString(), UserId: "buyer", Status: v1.OrderStatus_DELIVERED, PaymentId: uuid.NewString(), Currency: "USD", TotalCents: 110, SubtotalCents: 120, Items: []*v1.OrderItem{{ProductId: sku.String(), PriceCents: 40, Quantity: 3, Currency: "USD"}}}
	items := []biz.Item{{ProductID: sku, Quantity: 1}}
	// Act
	var sum int64
	for i := int64(0); i < 3; i++ {
		amount, err := biz.Quote(order, items, map[uuid.UUID]int64{sku: i})
		require.NoError(t, err)
		sum += amount
	}
	// Assert
	assert.Equal(t, order.TotalCents, sum)
	_, err := biz.Quote(order, items, map[uuid.UUID]int64{sku: 3})
	assert.ErrorIs(t, err, biz.ErrConflict)
	_, err = biz.Quote(order, append(items, items...), nil)
	assert.ErrorIs(t, err, biz.ErrInvalid)
	_, err = biz.Quote(order, []biz.Item{{ProductID: uuid.New(), Quantity: 1}}, nil)
	assert.ErrorIs(t, err, biz.ErrConflict)
	order.Status = v1.OrderStatus_SHIPPED
	_, err = biz.Quote(order, items, nil)
	assert.ErrorIs(t, err, biz.ErrConflict)
	order.Status = v1.OrderStatus_DELIVERED
	order.Items[0].PriceCents = math.MaxInt64
	_, err = biz.Quote(order, items, nil)
	assert.ErrorIs(t, err, biz.ErrConflict)
}
