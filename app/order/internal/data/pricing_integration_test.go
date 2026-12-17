//go:build integration

package data_test

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"testing"
	"time"

	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/data"
	"gomall/pkg/money"
	"gomall/pkg/outbox"
	"gomall/pkg/pricing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Run against a fresh disposable PostgreSQL database.
func TestOrderRepo_PriceSnapshot_survivesOrderReload(t *testing.T) {
	// Arrange
	dsn := os.Getenv("TEST_DSN")
	require.NotEmpty(t, dsn)
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	ob, err := outbox.New(db, nil, outbox.DefaultConfig(), slog.Default())
	require.NoError(t, err)
	store, cleanup, err := data.NewData(db, ob, slog.Default())
	require.NoError(t, err)
	t.Cleanup(cleanup)
	repo := data.NewOrderRepo(store, slog.Default())
	ctx := context.Background()
	quote, err := pricing.Quote(money.New(1000, "USD"), pricing.Policy{TaxBasisPoints: 825, ShippingCents: 220, ShippingCurrency: "USD"})
	require.NoError(t, err)
	now := time.Now().UTC().Truncate(time.Microsecond)
	rates, err := money.NewFXRates([]money.FXRate{{BaseCurrency: "USD", DisplayCurrency: "JPY",
		Numerator: 150, Denominator: 1, EffectiveAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}})
	require.NoError(t, err)
	fx, err := rates.Quote(money.New(quote.TotalCents, quote.Currency), "JPY", now)
	require.NoError(t, err)
	quote.FX, quote.DisplayLocale = &fx, "ja-JP"
	order := &biz.Order{UserID: "shopper", SessionID: "cart", Currency: "USD", Status: "PENDING", TotalCents: quote.TotalCents, PriceSnapshot: &quote}

	// Act
	created, err := repo.CreateWithEvent(ctx, order, func(context.Context, biz.TxExecer, *biz.Order) error { return nil })
	require.NoError(t, err)
	reloaded, err := repo.GetByID(ctx, created.ID)

	// Assert
	require.NoError(t, err)
	require.NotNil(t, reloaded.PriceSnapshot)
	assert.Equal(t, quote, *reloaded.PriceSnapshot)
	assert.Equal(t, int64(1303), reloaded.TotalCents)
	assert.EqualValues(t, 1955, reloaded.PriceSnapshot.FX.DisplayMinorUnits)
}
