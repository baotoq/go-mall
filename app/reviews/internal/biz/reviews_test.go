package biz_test

import (
	"context"
	"strings"
	"testing"

	v1 "gomall/api/order/v1"
	"gomall/app/reviews/internal/biz"
	"gomall/pkg/orderread"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type orders struct {
	order *v1.Order
	err   error
}

func (o orders) Get(context.Context, uuid.UUID, string, string) (*v1.Order, error) {
	return o.order, o.err
}

type reviews struct {
	biz.Repository
	saved int
}

func (r *reviews) Insert(_ context.Context, _ uuid.UUID, _ string, _ biz.Input) error {
	r.saved++
	return nil
}

func TestReview_VerifiedPurchase_onlyAcceptsDeliveredSKU(t *testing.T) {
	t.Parallel()
	orderID := uuid.New()
	product := uuid.New()
	for _, tc := range []struct {
		name, owner   string
		id, sku       uuid.UUID
		status        v1.OrderStatus
		failure, want error
	}{
		{"accepted", "buyer", orderID, product, v1.OrderStatus_DELIVERED, nil, nil},
		{"not delivered", "buyer", orderID, product, v1.OrderStatus_SHIPPED, nil, biz.ErrIneligible},
		{"different shopper", "other", orderID, product, v1.OrderStatus_DELIVERED, nil, biz.ErrIneligible},
		{"different order", "buyer", uuid.New(), product, v1.OrderStatus_DELIVERED, nil, biz.ErrIneligible},
		{"different SKU", "buyer", orderID, uuid.New(), v1.OrderStatus_DELIVERED, nil, biz.ErrIneligible},
		{"outage", "buyer", orderID, product, v1.OrderStatus_DELIVERED, orderread.ErrUnavailable, orderread.ErrUnavailable},
		{"missing", "buyer", orderID, product, v1.OrderStatus_DELIVERED, orderread.ErrNotFound, biz.ErrIneligible},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			repo := &reviews{}
			purchase := &v1.Order{Id: tc.id.String(), UserId: tc.owner, Status: tc.status, Items: []*v1.OrderItem{{ProductId: tc.sku.String(), Quantity: 1}}}
			uc := biz.New(repo, orders{purchase, tc.failure})
			// Act
			err := uc.Submit(context.Background(), product, "buyer", "token", biz.Input{OrderID: orderID, Rating: 5, Comment: "Precise grind adjustment."})
			// Assert
			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
				assert.Zero(t, repo.saved)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, 1, repo.saved)
		})
	}
}

func TestReview_BadInput_rejectedBeforeLookup(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		rating  int
		comment string
	}{
		{"zero", 0, "bad"}, {"six", 6, "bad"}, {"empty", 4, "  "}, {"long", 5, strings.Repeat("x", 1001)}, {"invalid", 3, "a\x00b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			uc := biz.New(nil, nil)
			input := biz.Input{OrderID: uuid.New(), Rating: tc.rating, Comment: tc.comment}
			// Act
			err := uc.Submit(context.Background(), uuid.New(), "buyer", "token", input)
			// Assert
			require.ErrorIs(t, err, biz.ErrInvalid)
		})
	}
}
