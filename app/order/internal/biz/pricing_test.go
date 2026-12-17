package biz_test

import (
	"context"
	"testing"

	v1 "gomall/api/order/v1"
	"gomall/app/order/internal/biz"
	"gomall/pkg/money"
	"gomall/pkg/pricing"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOrderUsecase_Fees_requireConfirmationAndPersistQuotedTotal(t *testing.T) {
	t.Parallel()
	// Arrange
	repo, ob := newStubOrderRepo(), &recordingOutbox{}
	policy := pricing.Policy{TaxBasisPoints: 825, ShippingCents: 100, ShippingCurrency: "USD"}
	uc := biz.NewPricedOrderUsecase(repo, ob, catalogPrices{"p1": 100}, policy)
	o := &biz.Order{Items: []biz.OrderItem{{ProductID: "p1", PriceCents: 100, Quantity: 2}}}

	// Act
	_, err := uc.Create(context.Background(), o)

	// Assert
	require.Error(t, err)
	assert.Equal(t, v1.ErrorReason_PRICE_CONFIRMATION_REQUIRED.String(), errors.FromError(err).Reason)
	assert.Equal(t, "317", errors.FromError(err).Metadata["total_cents"])
	assert.Empty(t, repo.orders)
	assert.Empty(t, ob.publishCalls)

	// Act
	expected := int64(317)
	o.ExpectedTotalCents = &expected
	created, err := uc.Create(context.Background(), o)

	// Assert
	require.NoError(t, err)
	require.NotNil(t, created.PriceSnapshot)
	assert.Equal(t, int64(17), created.PriceSnapshot.TaxCents)
	assert.Equal(t, int64(317), created.TotalCents)
	require.Len(t, ob.publishCalls, 1)
	assert.Equal(t, int64(317), ob.publishCalls[0].payload.(biz.OrderCreatedEvent).TotalCents)
}

func TestCheckout_ScheduledQuote_keepsConfirmedAmountAcrossConfigChange(t *testing.T) {
	t.Parallel()
	// Arrange
	repo, ob := newStubOrderRepo(), &recordingOutbox{}
	uc := biz.NewPricedOrderUsecase(repo, ob, catalogPrices{"p1": 100}, pricing.Policy{TaxBasisPoints: 1000})
	in := checkoutInput("wf", "u1")
	quote, err := pricing.Quote(money.New(100, "USD"), pricing.Policy{TaxBasisPoints: 500})
	require.NoError(t, err)
	in.PriceSnapshot = &quote
	in.TotalCents = quote.TotalCents

	// Act
	_, err = uc.CreateForCheckout(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Len(t, repo.orders, 1)
	for _, o := range repo.orders {
		assert.Equal(t, int64(105), o.TotalCents)
		assert.Equal(t, quote, *o.PriceSnapshot)
	}
}

func TestCheckout_MismatchedWorkflowTotal_rejectsBeforePublishing(t *testing.T) {
	t.Parallel()
	// Arrange
	repo, ob := newStubOrderRepo(), &recordingOutbox{}
	uc := biz.NewOrderUsecase(repo, ob, catalogPrices{"p1": 100})
	in := checkoutInput("wf", "u1")
	quote, err := pricing.Quote(money.New(100, "USD"), pricing.Policy{TaxBasisPoints: 500})
	require.NoError(t, err)
	in.PriceSnapshot = &quote

	// Act
	_, err = uc.CreateForCheckout(context.Background(), in)

	// Assert
	require.ErrorIs(t, err, biz.ErrPriceMismatch)
	assert.Empty(t, repo.orders)
	assert.Empty(t, ob.publishCalls)
}
