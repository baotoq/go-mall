package pricing_test

import (
	"math"
	"testing"

	"gomall/pkg/money"
	"gomall/pkg/pricing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQuote_Calculation_roundsOnceAndChecksBounds(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                             string
		cents, bps, shipping, tax, total int64
		err                              error
	}{
		{"free default", 101, 0, 0, 0, 101, nil},
		{"half cent up", 5, 1000, 0, 1, 6, nil},
		{"below half cent", 4, 1000, 0, 0, 4, nil},
		{"shipping excluded from tax", 1000, 825, 150, 83, 1233, nil},
		{"wide multiplication", 1_000_000_000_000_000_000, 1000, 0, 100_000_000_000_000_000, 1_100_000_000_000_000_000, nil},
		{"tax overflow", math.MaxInt64, 1, 0, 0, 0, money.ErrOverflow},
		{"shipping overflow", math.MaxInt64, 0, 1, 0, 0, money.ErrOverflow},
		{"negative subtotal", -1, 0, 0, 0, 0, pricing.ErrInvalidQuote},
		{"negative shipping", 1, 0, -1, 0, 0, pricing.ErrInvalidQuote},
		{"unsupported rate", 1, 10001, 0, 0, 0, pricing.ErrInvalidQuote},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			policy := pricing.Policy{TaxBasisPoints: tc.bps, ShippingCents: tc.shipping, ShippingCurrency: "USD"}

			// Act
			got, err := pricing.Quote(money.New(tc.cents, "USD"), policy)

			// Assert
			if tc.err != nil {
				require.ErrorIs(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.tax, got.TaxCents)
			assert.Equal(t, tc.total, got.TotalCents)
			assert.Equal(t, tc.shipping, got.ShippingCents)
		})
	}
}

func TestQuote_ShippingCurrencyMismatch_rejectsImplicitConversion(t *testing.T) {
	t.Parallel()
	// Arrange
	rates := pricing.Policy{ShippingCurrency: "USD", ShippingCents: 50}

	// Act
	_, err := pricing.Quote(money.New(1000, "EUR"), rates)

	// Assert
	require.ErrorIs(t, err, money.ErrCurrencyMismatch)
}
