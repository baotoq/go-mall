package money_test

import (
	"math"
	"testing"
	"time"

	"gomall/pkg/money"

	"github.com/stretchr/testify/require"
)

func TestFXRates_QuoteRoundingAndExpiry(t *testing.T) {
	now := time.Unix(1_900_000_000, 0).UTC()
	rate := money.FXRate{BaseCurrency: "USD", DisplayCurrency: "JPY", Numerator: 150, Denominator: 1,
		EffectiveAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Minute)}
	table, err := money.NewFXRates([]money.FXRate{rate})
	require.NoError(t, err)

	// Three US cents are 4.5 JPY at the fixed test rate: round once to 5 JPY.
	quote, err := table.Quote(money.New(3, "USD"), "JPY", now)
	require.NoError(t, err)
	require.EqualValues(t, 3, quote.BaseMinorUnits)
	require.EqualValues(t, 5, quote.DisplayMinorUnits)
	require.Zero(t, quote.DisplayFractionDigits)
	require.Equal(t, rate, quote.Rate)
	require.NoError(t, quote.Verify(money.New(3, "USD"), now))

	_, err = table.Quote(money.New(3, "JPY"), "USD", now)
	require.ErrorIs(t, err, money.ErrFXUnavailable)
	_, err = table.Quote(money.New(3, "USD"), "JPY", rate.ExpiresAt)
	require.ErrorIs(t, err, money.ErrFXUnavailable)
	require.ErrorIs(t, quote.Verify(money.New(3, "USD"), rate.ExpiresAt), money.ErrFXUnavailable)
	_, err = table.Quote(money.New(math.MaxInt64, "USD"), "JPY", now)
	require.ErrorIs(t, err, money.ErrOverflow)

	quote.DisplayMinorUnits++
	require.ErrorIs(t, quote.Verify(money.New(3, "USD"), now), money.ErrInvalidFX)
}

func TestFXRates_RequiresExplicitPairAndWindow(t *testing.T) {
	now := time.Unix(1_900_000_000, 0).UTC()
	rate := money.FXRate{BaseCurrency: "USD", DisplayCurrency: "EUR", Numerator: 1, Denominator: 2,
		EffectiveAt: now, ExpiresAt: now.Add(time.Minute)}
	_, err := money.NewFXRates([]money.FXRate{rate, rate})
	require.ErrorIs(t, err, money.ErrInvalidFX)
	rate.Denominator = 0
	_, err = money.NewFXRates([]money.FXRate{rate})
	require.ErrorIs(t, err, money.ErrInvalidFX)
}
