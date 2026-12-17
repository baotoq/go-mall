package biz_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"gomall/app/order/internal/biz"
	"gomall/pkg/pricing"
)

type checkoutDriver struct {
	seen         map[string]biz.CheckoutInput
	calls        int
	loseResponse bool
}

func (d *checkoutDriver) Start(_ context.Context, in biz.CheckoutInput, _ biz.SagaConfig) error {
	d.calls++
	d.seen[in.IdempotencyKey] = in
	if d.loseResponse {
		return context.DeadlineExceeded
	}
	return nil
}
func (d *checkoutDriver) Status(_ context.Context, id, user string) (biz.CheckoutResult, error) {
	if in, ok := d.seen[id]; ok && in.UserID == user {
		return biz.CheckoutResult{State: "RUNNING", OrderID: "order"}, nil
	}
	return biz.CheckoutResult{}, status.Error(codes.NotFound, "missing")
}
func (d *checkoutDriver) Signal(context.Context, string, string, any) error {
	panic("unexpected signal")
}
func (d *checkoutDriver) Run(context.Context, *biz.OrderUsecase, time.Duration) error {
	panic("unexpected worker")
}

type checkoutClaim struct {
	saved                             biz.StoredCheckout
	failGet, failPut, concurrentOwner bool
}

func (r *checkoutClaim) Get(context.Context, string) (biz.StoredCheckout, bool, error) {
	if r.failGet {
		return biz.StoredCheckout{}, false, errors.New("lookup failed")
	}
	return r.saved, r.saved.CheckoutID != "", nil
}
func (r *checkoutClaim) Put(_ context.Context, _ string, sc biz.StoredCheckout) error {
	if r.failPut {
		return errors.New("insert failed")
	}
	r.saved = sc
	r.saved.CanStart = true
	if r.concurrentOwner {
		r.saved.UserID = "another"
	}
	return nil
}

func TestTemporalCheckout_ClaimFailure_neverStarts(t *testing.T) {
	for _, tt := range []struct {
		name  string
		claim checkoutClaim
	}{
		{"read error", checkoutClaim{failGet: true}},
		{"write error", checkoutClaim{failPut: true}},
		{"another owner won race", checkoutClaim{concurrentOwner: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			engine := &checkoutDriver{seen: map[string]biz.CheckoutInput{}}
			uc := biz.NewFXCheckoutUsecase(&biz.WorkflowClients{Temporal: engine}, &tt.claim, defaultSagaCfg(), noopLogger(), catalogPrices{"p1": 100}, pricing.Policy{}, nil, nil)
			// Act
			_, _, err := uc.Schedule(t.Context(), checkoutInput(uuid.NewString(), "owner"))
			// Assert
			require.Error(t, err)
			assert.Zero(t, engine.calls)
		})
	}
}

func TestTemporalCheckout_LostAckAndReplays_oneOwnerAndPayload(t *testing.T) {
	// Arrange
	engine := &checkoutDriver{seen: map[string]biz.CheckoutInput{}, loseResponse: true}
	claim := &checkoutClaim{}
	uc := biz.NewFXCheckoutUsecase(&biz.WorkflowClients{Temporal: engine}, claim, defaultSagaCfg(), noopLogger(), catalogPrices{"p1": 100}, pricing.Policy{}, nil, nil)
	in := checkoutInput(uuid.NewString(), "owner")

	// Act
	_, _, err := uc.Schedule(t.Context(), in)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	id, orderID, err := uc.Schedule(t.Context(), in)

	// Assert
	require.NoError(t, err)
	assert.Equal(t, in.IdempotencyKey, id)
	assert.Equal(t, "order", orderID)
	_, err = uc.Status(t.Context(), id, "another")
	assert.Equal(t, codes.NotFound, status.Code(err))
	_, _, err = uc.Schedule(t.Context(), checkoutInput(id, "another"))
	assert.ErrorIs(t, err, biz.ErrCheckoutDuplicateKey)
	changed := checkoutInput(id, "owner")
	changed.Items[0].Quantity++
	_, _, err = uc.Schedule(t.Context(), changed)
	assert.ErrorIs(t, err, biz.ErrCheckoutDuplicateKey)
	// A missing history with an existing order / expired start window is not a new checkout.
	delete(engine.seen, id)
	claim.saved.CanStart = false
	_, _, err = uc.Schedule(t.Context(), in)
	assert.ErrorIs(t, err, biz.ErrCheckoutDuplicateKey)
	assert.Equal(t, 1, engine.calls)
	// A reserved but never started request may be retried inside the safe window.
	claim.saved.CanStart = true
	engine.loseResponse = false
	retryID, _, err := uc.Schedule(t.Context(), in)
	require.NoError(t, err)
	assert.Equal(t, id, retryID)
}
