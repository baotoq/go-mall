package biz_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/dapr/durabletask-go/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gomall/app/order/internal/biz"
)

type step struct {
	value any
	err   error
}

func (s step) Await(out any) error {
	if s.err != nil || out == nil {
		return s.err
	}
	raw, err := json.Marshal(s.value)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}
func (s step) TaskExecutionId() string { return "" }

type checkoutScript struct {
	t          *testing.T
	activities []string
	progress   []string
	events     map[string][]step
	failures   map[string]error
}

func (s *checkoutScript) ID() string { return "wf" }
func (s *checkoutScript) GetInput(target any) error {
	*target.(*biz.CheckoutInput) = checkoutInput("wf", "user")
	return nil
}
func (s *checkoutScript) SetCustomStatus(raw string) {
	var result biz.CheckoutResult
	require.NoError(s.t, json.Unmarshal([]byte(raw), &result))
	s.progress = append(s.progress, result.State)
}
func (s *checkoutScript) CallActivity(name any, _ ...workflow.CallActivityOption) workflow.Task {
	n := name.(string)
	s.activities = append(s.activities, n)
	if n == "CreateStockOrderActivity" {
		return step{value: "order"}
	}
	return step{err: s.failures[n]}
}
func (s *checkoutScript) WaitForExternalEvent(name string, _ time.Duration) workflow.Task {
	queue := s.events[name]
	require.NotEmpty(s.t, queue, "unexpected wait for %q", name)
	s.events[name] = queue[1:]
	return queue[0]
}
func (s *checkoutScript) CreateTimer(time.Duration, ...workflow.CreateTimerOption) workflow.Task {
	return step{}
}

func TestCheckout_StockAndPayment_preservePivot(t *testing.T) {
	reserved := step{value: biz.StockResult{Reserved: true, OrderID: "order", WorkflowInstanceID: "wf"}}
	rejected := step{value: biz.StockResult{OrderID: "order", WorkflowInstanceID: "wf", Reason: "INSUFFICIENT_STOCK"}}
	mismatch := step{value: biz.StockResult{Reserved: true, OrderID: "other", WorkflowInstanceID: "wf"}}
	paid := step{value: biz.PaymentResult{OrderID: "order", PaymentID: "payment", Success: true}}
	decline := step{value: biz.PaymentResult{OrderID: "order", ReasonCode: "declined"}}
	timeout := step{err: workflow.ErrTaskCanceled}
	const create = "CreateStockOrderActivity"
	const cancel = "CancelOrderActivity"
	const pay = "PublishPaymentRequestedActivity"
	const mark = "MarkPaidActivity"
	for _, tc := range []struct {
		name           string
		stock          step
		first          []step
		second         []step
		failure        string
		state, reason  string
		actions        []string
		reconciliation bool
	}{
		{"not enough stock", rejected, nil, nil, "", "FAILED", "stock_rejected", []string{create, cancel}, false},
		{"other order", mismatch, nil, nil, "", "FAILED", "stock_mismatch", []string{create, cancel}, false},
		{"late reservation", timeout, nil, nil, "", "FAILED", "stock_timeout", []string{create, cancel}, false},
		{"paid once despite duplicates", reserved, []step{paid, paid}, nil, "", "COMPLETED", "", []string{create, pay, mark}, false},
		{"declines exhaust attempts", reserved, []step{decline, decline}, []step{decline}, "", "FAILED", "payment_exhausted", []string{create, pay, pay, cancel}, false},
		{"second attempt paid", reserved, []step{decline, decline}, []step{paid}, "", "COMPLETED", "", []string{create, pay, pay, mark}, false},
		{"late success after timeout", reserved, []step{timeout, paid}, nil, "", "COMPLETED", "", []string{create, pay, mark}, true},
		{"ambiguous publication", reserved, []step{paid}, nil, pay, "COMPLETED", "", []string{create, pay, mark}, true},
		{"other payment ignored", reserved, []step{{value: biz.PaymentResult{OrderID: "other", Success: true, PaymentID: "wrong"}}, paid}, nil, "", "COMPLETED", "", []string{create, pay, mark}, true},
		{"post pivot retries exhausted", reserved, []step{paid}, nil, mark, "FAILED_AFTER_PIVOT", "", []string{create, pay, mark}, false},
		{"failed release", rejected, nil, nil, cancel, "FAILED_COMPENSATION", "compensation_failed", []string{create, cancel}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			cfg := defaultSagaCfg()
			cfg.MaxPaymentAttempts = 2
			cfg.MarkPaidInitialDelay = time.Second
			cfg.MarkPaidBackoffMax = 10 * time.Second
			runtime := &checkoutScript{t: t, events: map[string][]step{"stock-result-order": {tc.stock, tc.stock}, "payment-result-1": tc.first, "payment-result-2": tc.second}, failures: map[string]error{tc.failure: errors.New("storage unavailable")}}
			// Act
			got, err := biz.RunStockCheckoutForTest(runtime, cfg)
			// Assert
			require.NoError(t, err)
			assert.Equal(t, tc.state, got.State)
			assert.Equal(t, tc.reason, got.Reason)
			assert.Equal(t, tc.actions, runtime.activities)
			if got.State == "COMPLETED" || got.State == "FAILED_AFTER_PIVOT" {
				assert.Equal(t, "payment", got.PaymentID)
			}
			if tc.reconciliation {
				assert.Contains(t, runtime.progress, "PAYMENT_RECONCILIATION")
			}
		})
	}
}
