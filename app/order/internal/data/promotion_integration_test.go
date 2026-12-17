//go:build integration

package data_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	v1 "gomall/api/order/v1"
	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/data"
	"gomall/app/order/internal/promotion"
	"gomall/pkg/money"
	"gomall/pkg/outbox"
	"gomall/pkg/pricing"

	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func couponData(t *testing.T) (*sql.DB, biz.OrderRepo, biz.OutboxPublisher, biz.CouponService) {
	t.Helper()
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
	return db, data.NewOrderRepo(store, slog.Default()), data.NewOutboxPublisher(ob), data.NewCouponService(store)
}

func issueFixture(t *testing.T, coupons biz.CouponService, total, perBuyer int64, expired bool) string {
	t.Helper()
	code := "T-" + promotion.Normalize(uuid.NewString()[:8])
	now := time.Now()
	expiry := now.Add(time.Hour)
	if expired {
		expiry = now.Add(-time.Minute)
	}
	require.NoError(t, coupons.Issue(t.Context(), promotion.Rule{Code: code, Currency: "USD",
		FixedCents: 25, StartsAt: now.Add(-time.Hour), ExpiresAt: expiry, TotalLimit: total, PerBuyerLimit: perBuyer}))
	return code
}

func couponSnapshot(t *testing.T, code string) pricing.Snapshot {
	t.Helper()
	s, err := pricing.QuoteDiscounted(money.New(100, "USD"), pricing.Policy{TaxBasisPoints: 2000}, code, 25)
	require.NoError(t, err)
	return s
}

type couponCatalog struct{}

func (couponCatalog) GetProduct(context.Context, string) (biz.CatalogProduct, error) {
	return biz.CatalogProduct{PriceCents: 100, Currency: "USD"}, nil
}

func TestPromotion_RedemptionTransactionCapAndCancellation(t *testing.T) {
	// Arrange: eight authenticated buyers contend for a single coupon use.
	db, repo, ob, coupons := couponData(t)
	code := issueFixture(t, coupons, 1, 1, false)
	policy := pricing.Policy{TaxBasisPoints: 2000}
	uc := biz.NewPromotedOrderUsecase(repo, ob, couponCatalog{}, policy, coupons)
	orders := make([]*biz.Order, 8)
	for i := range orders {
		o := &biz.Order{UserID: fmt.Sprintf("buyer-%d", i), SessionID: "cart", CouponCode: code,
			Items: []biz.OrderItem{{ProductID: "p1", PriceCents: 100, Quantity: 1}}}
		_, err := uc.Create(t.Context(), o)
		require.Equal(t, v1.ErrorReason_PRICE_CONFIRMATION_REQUIRED.String(), kerrors.FromError(err).Reason)
		total := int64(90)
		o.ExpectedTotalCents, o.CouponQuoteToken = &total, kerrors.FromError(err).Metadata["coupon_quote_token"]
		orders[i] = o
	}

	// Act: confirmation does not hold capacity and may fail when it runs.
	type attempt struct {
		order *biz.Order
		err   error
	}
	start, results := make(chan struct{}), make(chan attempt, len(orders))
	var group sync.WaitGroup
	for _, order := range orders {
		group.Go(func() { <-start; o, err := uc.Create(t.Context(), order); results <- attempt{o, err} })
	}
	close(start)
	group.Wait()
	close(results)

	// Assert: one discounted order and redemption, no silently repriced orders.
	var committed *biz.Order
	for result := range results {
		if result.err != nil {
			require.ErrorIs(t, result.err, biz.ErrCouponUnavailable)
		} else {
			require.Nil(t, committed)
			committed = result.order
			require.EqualValues(t, 90, committed.TotalCents)
		}
	}
	require.NotNil(t, committed)
	var count int
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM promotion_redemptions WHERE coupon_code=$1", code).Scan(&count))
	require.Equal(t, 1, count)
	for _, o := range orders {
		customerOrders, _, err := repo.ListByUser(t.Context(), o.UserID, "", 1, 20)
		require.NoError(t, err)
		if o.UserID != committed.UserID {
			require.Empty(t, customerOrders)
		}
	}

	// Replaying the same redemption is not a second use, even at the cap.
	tx, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer tx.Rollback()
	require.NoError(t, promotion.Redeem(t.Context(), tx, code, committed.UserID, "USD", 100, 25, committed.ID))
	require.NoError(t, tx.Commit())

	// A committed cancellation releases the cap; replaying cancellation is harmless.
	for range 2 {
		_, err := uc.Cancel(t.Context(), committed.ID)
		require.NoError(t, err)
	}
	redeemed, err := uc.Create(t.Context(), orders[0])
	require.NoError(t, err)
	require.NotEqual(t, committed.ID, redeemed.ID)
	require.EqualValues(t, 90, redeemed.TotalCents)
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM promotion_redemptions WHERE coupon_code=$1 AND released_at IS NOT NULL", code).Scan(&count))
	require.Equal(t, 1, count)
}

func TestPromotion_PerBuyerLimitAndOutboxRollback(t *testing.T) {
	db, repo, _, coupons := couponData(t)
	code := issueFixture(t, coupons, 10, 1, false)
	quote := couponSnapshot(t, code)
	o := &biz.Order{UserID: "one", SessionID: "cart", Currency: "USD", Status: "PENDING", PriceSnapshot: &quote, TotalCents: quote.TotalCents}

	// A failure after reserving the coupon rolls back both order and ledger.
	outboxErr := errors.New("outbox fixture failure")
	_, err := repo.CreateWithEvent(t.Context(), o, func(context.Context, biz.TxExecer, *biz.Order) error { return outboxErr })
	require.ErrorIs(t, err, outboxErr)
	var count int
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM promotion_redemptions WHERE coupon_code=$1", code).Scan(&count))
	require.Zero(t, count)

	_, err = repo.Create(t.Context(), o)
	require.NoError(t, err)
	_, err = repo.Create(t.Context(), o)
	require.ErrorIs(t, err, biz.ErrCouponUnavailable)
	o.UserID = "two"
	_, err = repo.Create(t.Context(), o)
	require.NoError(t, err)
}

func TestPromotion_WorkflowReplayAndExpiry(t *testing.T) {
	_, repo, ob, coupons := couponData(t)
	uc := biz.NewPromotedOrderUsecase(repo, ob, couponCatalog{}, pricing.Policy{}, coupons)
	for _, expired := range []bool{false, true} {
		code := issueFixture(t, coupons, 1, 1, expired)
		quote := couponSnapshot(t, code)
		in := biz.CheckoutInput{IdempotencyKey: uuid.NewString(), UserID: "buyer", SessionID: "cart",
			Currency: "USD", CouponCode: code, TotalCents: quote.TotalCents, PriceSnapshot: &quote,
			Items: []biz.CheckoutItem{{ProductID: "p1", Quantity: 1, PriceCents: 100}}}
		id, err := uc.CreateForCheckout(t.Context(), in)
		if expired {
			require.ErrorIs(t, err, biz.ErrCouponUnavailable)
			require.Empty(t, id)
			_, exists, err := repo.GetByWorkflowInstanceID(t.Context(), in.IdempotencyKey)
			require.NoError(t, err)
			require.False(t, exists)
		} else {
			require.NoError(t, err)
			replayed, err := uc.CreateForCheckout(t.Context(), in)
			require.NoError(t, err)
			require.Equal(t, id, replayed)
			in.UserID = "other"
			_, err = uc.CreateForCheckout(t.Context(), in)
			require.ErrorIs(t, err, biz.ErrCheckoutDuplicateKey)
		}
	}
}
