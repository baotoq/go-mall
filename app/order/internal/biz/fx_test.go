package biz_test

import (
	"testing"
	"time"

	"gomall/app/order/internal/biz"
	"gomall/pkg/money"
	"gomall/pkg/pricing"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/stretchr/testify/require"
)

func TestOrderUsecase_ConfirmsFXButPersistsBase(t *testing.T) {
	// Arrange: a static test rate, unrelated to any market price.
	now := time.Now().UTC()
	rate := money.FXRate{BaseCurrency: "USD", DisplayCurrency: "VND", Numerator: 20_000, Denominator: 1,
		EffectiveAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}
	rates, err := money.NewFXRates([]money.FXRate{rate})
	require.NoError(t, err)
	repo, ob := newStubOrderRepo(), &recordingOutbox{}
	uc := biz.NewFXOrderUsecase(repo, ob, catalogPrices{"p1": 100}, pricing.Policy{}, nil, rates)
	order := &biz.Order{UserID: "buyer", SessionID: "cart", DisplayCurrency: "VND", DisplayLocale: "vi-VN",
		Items: []biz.OrderItem{{ProductID: "p1", PriceCents: 100, Quantity: 1}}}

	// Act: no token yet; user is offered a preview.
	_, err = uc.Create(t.Context(), order)

	// Assert: quote didn't create anything, even though base total is unchanged.
	meta := errors.FromError(err).Metadata
	require.NotEmpty(t, meta["fx_quote_token"])
	require.Equal(t, "20000", meta["fx_display_minor_units"])
	require.Equal(t, "100", meta["total_cents"])
	require.Empty(t, repo.orders)

	// Act: confirm the exact quote, then exercise a rotated static rate.
	total := int64(100)
	order.ExpectedTotalCents, order.FXQuoteToken = &total, meta["fx_quote_token"]
	created, err := uc.Create(t.Context(), order)
	require.NoError(t, err)
	rate.Numerator = 21_000
	updatedRates, err := money.NewFXRates([]money.FXRate{rate})
	require.NoError(t, err)
	uc = biz.NewFXOrderUsecase(repo, ob, catalogPrices{"p1": 100}, pricing.Policy{}, nil, updatedRates)
	_, err = uc.Create(t.Context(), order)

	// Assert: the new rate needs confirmation; old receipt and charge don't change.
	require.Equal(t, "21000", errors.FromError(err).Metadata["fx_display_minor_units"])
	require.Len(t, repo.orders, 1)
	require.Len(t, ob.publishCalls, 1)
	require.EqualValues(t, 100, ob.publishCalls[0].payload.(biz.OrderCreatedEvent).TotalCents)
	require.Equal(t, "USD", created.Currency)
	require.Equal(t, "vi-VN", created.PriceSnapshot.DisplayLocale)
	require.EqualValues(t, 20_000, created.PriceSnapshot.FX.DisplayMinorUnits)
	order.DisplayCurrency = "EUR"
	_, err = uc.Create(t.Context(), order)
	require.ErrorIs(t, err, biz.ErrFXUnavailable)
	require.Len(t, repo.orders, 1)
}

func TestCheckout_FXExpiresWhileQueued(t *testing.T) {
	// Arrange a quote that was valid when scheduled but is now expired.
	asOf := time.Now().UTC().Add(-time.Hour)
	rates, err := money.NewFXRates([]money.FXRate{{BaseCurrency: "USD", DisplayCurrency: "JPY",
		Numerator: 150, Denominator: 1, EffectiveAt: asOf.Add(-time.Minute), ExpiresAt: asOf.Add(time.Minute)}})
	require.NoError(t, err)
	in := checkoutInput("fx-case", "buyer")
	in.DisplayCurrency = "JPY"
	quote, err := pricing.Quote(money.New(100, "USD"), pricing.Policy{})
	require.NoError(t, err)
	fx, err := rates.Quote(money.New(100, "USD"), "JPY", asOf)
	require.NoError(t, err)
	quote.FX = &fx
	in.PriceSnapshot, in.TotalCents = &quote, quote.TotalCents
	repo, ob := newStubOrderRepo(), &recordingOutbox{}
	uc := biz.NewOrderUsecase(repo, ob, catalogPrices{"p1": 100})

	// Act / Assert: don't persist or schedule payment from a stale snapshot.
	_, err = uc.CreateForCheckout(t.Context(), in)
	require.ErrorIs(t, err, biz.ErrFXUnavailable)
	require.Empty(t, repo.orders)
	require.Empty(t, ob.publishCalls)
}
