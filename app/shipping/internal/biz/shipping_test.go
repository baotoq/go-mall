package biz_test

import (
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gomall/app/shipping/internal/biz"
	"testing"
)

func TestSimulatedCarrier_Redelivery_returnsSameTrackingNumber(t *testing.T) {
	t.Parallel()
	// Arrange
	carrier := biz.SimulatedCarrier{}
	order := biz.Confirmation{OrderID: uuid.New(), UserID: "shopper"}
	// Act
	first, err := carrier.Label(order)
	require.NoError(t, err)
	again, err := carrier.Label(order)
	// Assert
	require.NoError(t, err)
	assert.Equal(t, first, again)
	assert.Contains(t, first, "DEMO-")
}

func TestSimulatedCarrier_InvalidOrder_refusesLabel(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		order biz.Confirmation
	}{
		{"no owner", biz.Confirmation{OrderID: uuid.New()}},
		{"no order", biz.Confirmation{UserID: "buyer"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			carrier := biz.SimulatedCarrier{}
			// Act
			_, err := carrier.Label(tc.order)
			// Assert
			require.ErrorIs(t, err, biz.ErrInvalid)
		})
	}
}
