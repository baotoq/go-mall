package biz_test

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gomall/app/order/internal/biz"
)

// recordingOutbox records Publish and PublishWithOpts calls.
type recordingOutbox struct {
	publishCalls     []publishCall
	publishWithCalls []publishWithOptsCall
}

type publishCall struct {
	topic   string
	payload any
}

type publishWithOptsCall struct {
	topic   string
	payload any
	opts    biz.OutboxPublishOpts
}

func (o *recordingOutbox) Publish(_ context.Context, _ biz.TxExecer, topic string, payload any) (string, error) {
	o.publishCalls = append(o.publishCalls, publishCall{topic: topic, payload: payload})
	return "msg-id", nil
}

func (o *recordingOutbox) PublishWithOpts(_ context.Context, _ biz.TxExecer, topic string, payload any, opts biz.OutboxPublishOpts) (string, error) {
	o.publishWithCalls = append(o.publishWithCalls, publishWithOptsCall{topic: topic, payload: payload, opts: opts})
	return opts.MessageID, nil
}

// --- CreateForCheckout (CreateOrderActivity inner logic) ---

func TestCreateForCheckout_returnsOrderID(t *testing.T) {
	// Arrange
	repo := newStubOrderRepo()
	ob := &recordingOutbox{}
	uc := biz.NewOrderUsecase(repo, ob, catalogPrices{"p1": 500})
	in := biz.CheckoutInput{
		IdempotencyKey: "idem-key-1",
		UserID:         "u1",
		SessionID:      "s1",
		Currency:       "USD",
		Items: []biz.CheckoutItem{
			{ProductID: "p1", Quantity: 2, PriceCents: 500},
		},
		TotalCents: 1000,
	}

	// Act
	orderID, err := uc.CreateForCheckout(context.Background(), in)

	// Assert
	require.NoError(t, err)
	assert.NotEmpty(t, orderID)
	assert.Len(t, ob.publishCalls, 1)
	assert.Equal(t, biz.TopicOrderCreated, ob.publishCalls[0].topic)
}

func TestCreateForCheckout_emptyItemsRejected(t *testing.T) {
	// Arrange
	repo := newStubOrderRepo()
	uc := biz.NewOrderUsecase(repo, &stubOutbox{}, catalogPrices{"p1": 100})
	in := biz.CheckoutInput{
		IdempotencyKey: "idem-key-2",
		UserID:         "u1",
		SessionID:      "s1",
		Currency:       "USD",
		Items:          nil,
	}

	// Act
	_, err := uc.CreateForCheckout(context.Background(), in)

	// Assert
	assert.ErrorIs(t, err, biz.ErrOrderEmptyItems)
}

func TestCreateForCheckout_rejectsOverflowBeforePersistence(t *testing.T) {
	t.Parallel()
	repo := newStubOrderRepo()
	outbox := &recordingOutbox{}
	uc := biz.NewOrderUsecase(repo, outbox, catalogPrices{})
	in := checkoutInput("new-key", "user")
	in.Items = []biz.CheckoutItem{
		{PriceCents: math.MaxInt64, Quantity: 1},
		{PriceCents: 1, Quantity: 1},
	}
	_, err := uc.CreateForCheckout(t.Context(), in)
	require.ErrorContains(t, err, "order total is too large")
	require.Empty(t, repo.orders)
	require.Empty(t, outbox.publishCalls)
}

// --- PublishPaymentRequested ---

func TestPublishPaymentRequested_publishesPaymentRequestedTopic(t *testing.T) {
	// Arrange
	repo := newStubOrderRepo()
	ob := &recordingOutbox{}
	uc := biz.NewOrderUsecase(repo, ob, catalogPrices{"p1": 500})
	in := biz.PaymentRequestedInput{
		WorkflowID: "wf-1",
		OrderID:    "order-1",
		Amount:     1000,
		Currency:   "USD",
		Attempt:    1,
	}
	messageID := "wf-1:pay-req:1"

	// Act
	err := uc.PublishPaymentRequested(context.Background(), in, messageID)

	// Assert
	require.NoError(t, err)
	require.Len(t, ob.publishWithCalls, 1)
	assert.Equal(t, biz.TopicPaymentRequested, ob.publishWithCalls[0].topic)
	assert.Equal(t, messageID, ob.publishWithCalls[0].opts.MessageID)
}

// --- CancelOrderActivity inner logic: Cancel idempotency ---

func TestCancel_alreadyCancelledTreatedAsSuccess(t *testing.T) {
	// Arrange
	repo := newStubOrderRepo()
	uc := biz.NewOrderUsecase(repo, &stubOutbox{}, catalogPrices{"p1": 100})
	created, err := uc.Create(context.Background(), &biz.Order{
		UserID:    "u1",
		SessionID: "s1",
		Items:     []biz.OrderItem{{ProductID: "p1", PriceCents: 100, Quantity: 1}},
	})
	require.NoError(t, err)
	repo.orders[created.ID].Status = "CANCELLED"

	// Act — Cancel on already-cancelled order should succeed (idempotent)
	got, err := uc.Cancel(context.Background(), created.ID)

	// Assert
	require.NoError(t, err)
	assert.Equal(t, "CANCELLED", got.Status)
}

func TestCancel_paidReturnsErrOrderCannotCancel(t *testing.T) {
	// Arrange
	repo := newStubOrderRepo()
	uc := biz.NewOrderUsecase(repo, &stubOutbox{}, catalogPrices{"p1": 100})
	created, err := uc.Create(context.Background(), &biz.Order{
		UserID:    "u1",
		SessionID: "s1",
		Items:     []biz.OrderItem{{ProductID: "p1", PriceCents: 100, Quantity: 1}},
	})
	require.NoError(t, err)
	repo.orders[created.ID].Status = "PAID"

	// Act
	_, err = uc.Cancel(context.Background(), created.ID)

	// Assert
	assert.True(t, errors.Is(err, biz.ErrOrderCannotCancel))
}

// --- MarkPaidActivity inner logic: MarkPaid idempotency ---

func TestMarkPaid_samePaymentIDIsIdempotent(t *testing.T) {
	// Arrange
	repo := newStubOrderRepo()
	uc := biz.NewOrderUsecase(repo, &stubOutbox{}, catalogPrices{"p1": 100})
	created, err := uc.Create(context.Background(), &biz.Order{
		UserID:    "u1",
		SessionID: "s1",
		Items:     []biz.OrderItem{{ProductID: "p1", PriceCents: 100, Quantity: 1}},
	})
	require.NoError(t, err)
	repo.orders[created.ID].Status = "PAID"
	repo.orders[created.ID].PaymentID = "pay-same"

	// Act — same payment_id on already PAID order
	got, err := uc.MarkPaid(context.Background(), created.ID, "pay-same")

	// Assert — idempotent: returns existing order, no error
	require.NoError(t, err)
	assert.Equal(t, "PAID", got.Status)
	assert.Equal(t, "pay-same", got.PaymentID)
}

func TestMarkPaid_differentPaymentIDReturnsConflict(t *testing.T) {
	// Arrange
	repo := newStubOrderRepo()
	uc := biz.NewOrderUsecase(repo, &stubOutbox{}, catalogPrices{"p1": 100})
	created, err := uc.Create(context.Background(), &biz.Order{
		UserID:    "u1",
		SessionID: "s1",
		Items:     []biz.OrderItem{{ProductID: "p1", PriceCents: 100, Quantity: 1}},
	})
	require.NoError(t, err)
	repo.orders[created.ID].Status = "PAID"
	repo.orders[created.ID].PaymentID = "pay-original"

	// Act — different payment_id on already PAID order
	_, err = uc.MarkPaid(context.Background(), created.ID, "pay-different")

	// Assert
	assert.ErrorIs(t, err, biz.ErrPaymentConflict)
}
