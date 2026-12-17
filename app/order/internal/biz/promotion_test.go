package biz_test

import (
	"context"
	"testing"

	v1 "gomall/api/order/v1"
	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/promotion"
	"gomall/pkg/pricing"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/stretchr/testify/require"
)

type couponStub struct {
	amount int64
	err    error
}

func (c *couponStub) Apply(context.Context, string, string, string, int64) (int64, error) {
	return c.amount, c.err
}

func (*couponStub) Issue(context.Context, promotion.Rule) error { return nil }

func TestOrderUsecase_CouponRequiresConfirmedDiscount(t *testing.T) {
	// Arrange: Catalog approves a 100-cent item; 25 cents off and 20% tax
	// makes an explicitly confirmed order of 90 cents.
	repo, ob := newStubOrderRepo(), &recordingOutbox{}
	coupons := &couponStub{amount: 25}
	uc := biz.NewPromotedOrderUsecase(repo, ob, catalogPrices{"p1": 100}, pricing.Policy{TaxBasisPoints: 2000}, coupons)
	o := &biz.Order{UserID: "buyer", SessionID: "cart1", CouponCode: " save ",
		Items: []biz.OrderItem{{ProductID: "p1", PriceCents: 100, Quantity: 1}}}

	// Act: request a quote without accepting it.
	_, err := uc.Create(t.Context(), o)

	// Assert: quote is a non-mutating, server-computed response.
	failure := errors.FromError(err)
	require.Equal(t, v1.ErrorReason_PRICE_CONFIRMATION_REQUIRED.String(), failure.Reason)
	require.Equal(t, "90", failure.Metadata["total_cents"])
	require.Equal(t, "25", failure.Metadata["discount_cents"])
	require.Equal(t, "15", failure.Metadata["tax_cents"])
	require.NotEmpty(t, failure.Metadata["coupon_quote_token"])
	require.Empty(t, repo.orders)
	require.Empty(t, ob.publishCalls)

	// Act: another cart requires its own confirmation, even at the same total.
	total := int64(90)
	o.ExpectedTotalCents, o.CouponQuoteToken = &total, failure.Metadata["coupon_quote_token"]
	o.SessionID = "cart2"
	_, err = uc.Create(t.Context(), o)

	// Assert: no persistence from a quote for another cart.
	require.Equal(t, v1.ErrorReason_PRICE_CONFIRMATION_REQUIRED.String(), errors.FromError(err).Reason)
	require.Empty(t, repo.orders)

	// Act: confirm the original cart, then try an expired coupon.
	o.SessionID = "cart1"
	created, err := uc.Create(t.Context(), o)
	require.NoError(t, err)
	require.EqualValues(t, 90, created.TotalCents)
	require.EqualValues(t, 25, created.PriceSnapshot.DiscountCents)
	require.Equal(t, "SAVE", created.PriceSnapshot.CouponCode)
	coupons.err = promotion.ErrUnavailable
	_, err = uc.Create(t.Context(), o)

	// Assert: expiry does not fall back to a higher amount.
	require.ErrorIs(t, err, biz.ErrCouponUnavailable)
	require.Len(t, repo.orders, 1)
	require.Len(t, ob.publishCalls, 1)
}
