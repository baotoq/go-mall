package promotion_test

import (
	"math"
	"testing"
	"time"

	"gomall/app/order/internal/promotion"

	"github.com/stretchr/testify/require"
)

func TestRuleDiscount_ValidatesWindowAndComputesWithoutOverflow(t *testing.T) {
	now := time.Unix(1_900_000_000, 0)
	rule := promotion.Rule{Code: "SAMPLE", Currency: "USD", BasisPoints: 5000,
		StartsAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Minute), MinimumCents: 500,
		TotalLimit: 10, PerBuyerLimit: 1}

	t.Run("rate and rounding", func(t *testing.T) {
		amount, err := rule.Discount("USD", 501, now)
		require.NoError(t, err)
		require.EqualValues(t, 251, amount)
		amount, err = rule.Discount("USD", math.MaxInt64, now)
		require.NoError(t, err)
		require.EqualValues(t, math.MaxInt64/2+1, amount)
	})
	t.Run("expiry is exclusive", func(t *testing.T) {
		_, err := rule.Discount("USD", 1000, rule.ExpiresAt)
		require.ErrorIs(t, err, promotion.ErrUnavailable)
	})
	t.Run("wrong currency and subtotal", func(t *testing.T) {
		_, err := rule.Discount("EUR", 1000, now)
		require.ErrorIs(t, err, promotion.ErrUnavailable)
		_, err = rule.Discount("USD", 499, now)
		require.ErrorIs(t, err, promotion.ErrUnavailable)
	})
	t.Run("cannot introduce unsupported free checkout", func(t *testing.T) {
		r := rule
		r.BasisPoints, r.FixedCents = 0, 5000
		amount, err := r.Discount("USD", 1000, now)
		require.NoError(t, err)
		require.EqualValues(t, 999, amount)
	})
}
