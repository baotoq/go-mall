package temporalcheckout_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"

	"gomall/app/order/internal/biz"
	tc "gomall/app/order/internal/temporalcheckout"
)

type testEffects struct {
	orderID                        string
	publishErr, markErr, cancelErr error
	emitted                        map[string]biz.PaymentRequestedInput
	paid, cancelled                int
}

func (e *testEffects) CreateForCheckout(context.Context, biz.CheckoutInput) (string, error) {
	return e.orderID, nil
}
func (e *testEffects) PublishPaymentRequested(_ context.Context, req biz.PaymentRequestedInput, key string) error {
	// Model the outbox's UNIQUE key even when a committed write loses its acknowledgement.
	e.emitted[key] = req
	return e.publishErr
}
func (e *testEffects) CancelForCheckout(context.Context, uuid.UUID, string) error {
	if e.cancelErr == nil {
		e.cancelled++
	}
	return e.cancelErr
}
func (e *testEffects) MarkPaid(context.Context, uuid.UUID, string) (*biz.Order, error) {
	if e.markErr == nil {
		e.paid++
	}
	return nil, e.markErr
}

func TestTemporalCheckout_DurableStockAndPayment_preservesPivot(t *testing.T) {
	for _, tt := range []struct {
		name, state, stockCode, publicError                                             string
		missingStock, rejected, brokenPublish, declined, late, brokenMark, brokenCancel bool
		attempts, cancel, paid                                                          int
	}{
		{name: "reserved and paid", state: "COMPLETED", attempts: 1, paid: 1},
		{name: "stock timeout", state: "FAILED", missingStock: true, cancel: 1},
		{name: "stock rejected", state: "FAILED", rejected: true, cancel: 1,
			stockCode: "INSUFFICIENT_STOCK", publicError: "INSUFFICIENT_STOCK"},
		{name: "SKU removed", state: "FAILED", rejected: true, cancel: 1,
			stockCode: "PRODUCT_NOT_FOUND", publicError: "PRODUCT_NOT_FOUND"},
		{name: "redact unknown stock diagnostic", state: "FAILED", rejected: true, cancel: 1,
			stockCode: "sensitive storage error", publicError: "STOCK_REJECTED"},
		{name: "release unavailable", state: "FAILED_COMPENSATION", rejected: true, brokenCancel: true},
		{name: "declines only", state: "FAILED", declined: true, attempts: 2, cancel: 1},
		{name: "late result after timeout", state: "COMPLETED", late: true, attempts: 1, paid: 1},
		{name: "publish ack lost", state: "COMPLETED", brokenPublish: true, late: true, attempts: 1, paid: 1},
		{name: "post pivot failure", state: "FAILED_AFTER_PIVOT", brokenMark: true, attempts: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			id, order, payment := uuid.NewString(), uuid.NewString(), uuid.NewString()
			in := biz.CheckoutInput{IdempotencyKey: id, UserID: "customer", Currency: "USD", TotalCents: 100, Items: []biz.CheckoutItem{{ProductID: "sku", PriceCents: 100, Quantity: 1}}}
			cfg := biz.ProvideSagaConfig(nil)
			cfg.MaxPaymentAttempts = 2
			cfg.PerAttemptTimeout = 10 * time.Second
			effects := &testEffects{orderID: order, emitted: make(map[string]biz.PaymentRequestedInput)}
			err := errors.New("sensitive storage error")
			if tt.brokenPublish {
				effects.publishErr = err
			}
			if tt.brokenMark {
				effects.markErr = err
			}
			if tt.brokenCancel {
				effects.cancelErr = err
			}
			tc.Register(env, effects)
			env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: id})
			if !tt.missingStock {
				env.RegisterDelayedCallback(func() {
					env.SignalWorkflow(biz.StockEventName(order), biz.StockResult{OrderID: order, WorkflowInstanceID: id, Reserved: !tt.rejected, Reason: tt.stockCode})
				}, time.Second)
			}
			paid := biz.PaymentResult{OrderID: order, Success: true, PaymentID: payment}
			switch {
			case tt.declined:
				declined := biz.PaymentResult{OrderID: order, ReasonCode: "declined"}
				env.RegisterDelayedCallback(func() {
					env.SignalWorkflow("payment-result-1", declined)
					env.SignalWorkflow("payment-result-1", declined)
				}, 2*time.Second)
				env.RegisterDelayedCallback(func() { env.SignalWorkflow("payment-result-2", declined) }, 5*time.Second)
			case tt.late:
				env.RegisterDelayedCallback(func() {
					state, err := env.QueryWorkflow(tc.ProgressQuery)
					require.NoError(t, err)
					var progress biz.CheckoutResult
					require.NoError(t, state.Get(&progress))
					assert.Equal(t, "PAYMENT_RECONCILIATION", progress.State)
					env.SignalWorkflow("payment-result-2", biz.PaymentResult{OrderID: order, ReasonCode: "declined"})
					env.SignalWorkflow("payment-result-1", biz.PaymentResult{OrderID: "other", Success: true, PaymentID: payment})
					env.SignalWorkflow("payment-result-1", biz.PaymentResult{OrderID: order})
					env.SignalWorkflow("payment-result-1", paid)
				}, 20*time.Second)
			case !tt.missingStock && !tt.rejected:
				env.RegisterDelayedCallback(func() { env.SignalWorkflow("payment-result-1", paid); env.SignalWorkflow("payment-result-1", paid) }, 2*time.Second)
			}

			// Act
			env.ExecuteWorkflow(tc.WorkflowName, in, cfg)

			// Assert
			require.NoError(t, env.GetWorkflowError())
			var got biz.CheckoutResult
			require.NoError(t, env.GetWorkflowResult(&got))
			assert.Equal(t, tt.state, got.State)
			assert.Equal(t, order, got.OrderID)
			assert.NotContains(t, got.LastError, "sensitive")
			if tt.publicError != "" {
				assert.Equal(t, tt.publicError, got.LastError)
			}
			assert.Equal(t, tt.cancel, effects.cancelled)
			assert.Equal(t, tt.paid, effects.paid)
			assert.Len(t, effects.emitted, tt.attempts)
			if tt.attempts > 0 {
				assert.Equal(t, biz.PaymentRequestedInput{WorkflowID: id, OrderID: order, UserID: "customer", Amount: 100, Currency: "USD", Attempt: 1}, effects.emitted[id+":pay-req:1"])
			}
		})
	}
}
