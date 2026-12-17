package biz_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gomall/app/order/internal/biz"
)

type shippingOrders struct {
	current     biz.Order
	transitions []string
}

func (r *shippingOrders) GetByID(context.Context, uuid.UUID) (*biz.Order, error) {
	return &r.current, nil
}
func (r *shippingOrders) UpdateStatus(_ context.Context, _ uuid.UUID, status string) (*biz.Order, error) {
	r.transitions = append(r.transitions, status)
	r.current.Status = status
	return &r.current, nil
}

func TestShipment_DeliveredBeforeCreated_advancesOnlyOnce(t *testing.T) {
	t.Parallel()
	// Arrange
	order := biz.Order{ID: uuid.New(), UserID: "buyer", Status: "PAID"}
	store := &shippingOrders{current: order}
	event := biz.ShipmentEvent{OrderID: order.ID, ShipmentID: uuid.New(), UserID: order.UserID}
	// Act
	for _, delivered := range []bool{true, false, true} {
		require.NoError(t, biz.ApplyShipment(context.Background(), store, event, delivered))
	}
	// Assert
	assert.Equal(t, []string{"SHIPPED", "DELIVERED"}, store.transitions)
	assert.Equal(t, "DELIVERED", store.current.Status)
}
func TestShipment_IneligibleOrder_preservesState(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		status, subject string
		retry           bool
	}{
		{"PAID", "other", false}, {"CANCELLED", "buyer", false}, {"PENDING", "buyer", true},
	} {
		t.Run(tc.status, func(t *testing.T) {
			// Arrange
			order := biz.Order{ID: uuid.New(), UserID: "buyer", Status: tc.status}
			store := &shippingOrders{current: order}
			event := biz.ShipmentEvent{OrderID: order.ID, ShipmentID: uuid.New(), UserID: tc.subject}
			// Act
			err := biz.ApplyShipment(context.Background(), store, event, true)
			// Assert
			if tc.retry {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Empty(t, store.transitions)
		})
	}
}
