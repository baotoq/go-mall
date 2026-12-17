package biz

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/dapr/durabletask-go/workflow"
)

// checkoutRuntime is the deterministic part of the durable context used by
// checkout. Do not read mutable configuration or external services in replay.
type checkoutRuntime interface {
	ID() string
	GetInput(any) error
	CallActivity(any, ...workflow.CallActivityOption) workflow.Task
	WaitForExternalEvent(string, time.Duration) workflow.Task
	CreateTimer(time.Duration, ...workflow.CreateTimerOption) workflow.Task
	SetCustomStatus(string)
}

func NewOrderSagaWorkflow(cfg SagaConfig) workflow.Workflow {
	return func(ctx *workflow.WorkflowContext) (any, error) { return runStockCheckout(ctx, cfg) }
}

func stockProgress(ctx checkoutRuntime, state, orderID, detail string) {
	raw, _ := json.Marshal(CheckoutResult{State: state, OrderID: orderID, LastError: detail})
	ctx.SetCustomStatus(string(raw))
}

// The instance ID selects the workflow; the order ID selects its reservation.
func StockEventName(orderID string) string { return "stock-result-" + orderID }

func runStockCheckout(ctx checkoutRuntime, cfg SagaConfig) (CheckoutResult, error) {
	var in CheckoutInput
	if err := ctx.GetInput(&in); err != nil {
		return CheckoutResult{}, err
	}
	if cfg.PerAttemptTimeout <= 0 || cfg.MaxPaymentAttempts <= 0 {
		return CheckoutResult{}, ErrInvalidSagaConfig
	}
	var orderID string
	if err := ctx.CallActivity(activityCreateStockOrder, workflow.WithActivityInput(in)).Await(&orderID); err != nil {
		SagaMetrics.RecordFailed()
		return CheckoutResult{State: "FAILED", Reason: "order_create_failed", LastError: err.Error()}, nil
	}
	stockProgress(ctx, "WAITING_FOR_STOCK", orderID, "")
	var stock StockResult
	if err := ctx.WaitForExternalEvent(StockEventName(orderID), cfg.PerAttemptTimeout).Await(&stock); err != nil {
		// No payment activity has run. The release is also a tombstone if it
		// overtakes order.created, or the reservation result arrives late.
		return compensate(ctx, orderID, "stock_timeout", err.Error())
	}
	if stock.OrderID != orderID || stock.WorkflowInstanceID != ctx.ID() {
		return compensate(ctx, orderID, "stock_mismatch", "stock correlation mismatch")
	}
	if !stock.Reserved {
		return compensate(ctx, orderID, "stock_rejected", stock.Reason)
	}
	delay := cfg.PaymentInitialDelay
	for attempt := int32(1); attempt <= cfg.MaxPaymentAttempts; attempt++ {
		stockProgress(ctx, "WAITING_FOR_PAYMENT", orderID, "")
		// Activity retries reuse the same logical outbox ID; only an explicit
		// decline authorizes a distinct payment attempt.
		input := PaymentRequestedInput{WorkflowID: ctx.ID(), OrderID: orderID, UserID: in.UserID, Amount: in.TotalCents, Currency: in.Currency, Attempt: attempt}
		publishErr := ctx.CallActivity(activityPublishPaymentRequested, workflow.WithActivityInput(input),
			workflow.WithActivityRetryPolicy(&workflow.RetryPolicy{MaxAttempts: 3, InitialRetryInterval: time.Second, BackoffCoefficient: 2, MaxRetryInterval: 10 * time.Second})).Await(nil)
		name := fmt.Sprintf("payment-result-%d", attempt)
		var result PaymentResult
		waitErr := publishErr
		if publishErr == nil {
			waitErr = ctx.WaitForExternalEvent(name, cfg.PerAttemptTimeout).Await(&result)
		}
		// A publish acknowledgement or outcome may have been lost. Do not
		// release stock or create another charge. Report the incident, then
		// accept only the original attempt's authoritative result.
		for waitErr != nil || result.OrderID != orderID || (result.Success && result.PaymentID == "") {
			stockProgress(ctx, "PAYMENT_RECONCILIATION", orderID, fmt.Sprintf("verify payment attempt %d before retry or release", attempt))
			result = PaymentResult{}
			waitErr = ctx.WaitForExternalEvent(name, -1).Await(&result)
			if waitErr != nil {
				return CheckoutResult{State: "PAYMENT_RECONCILIATION", OrderID: orderID, LastError: waitErr.Error()}, nil
			}
		}
		if result.Success {
			return confirmPayment(ctx, cfg, orderID, result.PaymentID)
		}
		if attempt == cfg.MaxPaymentAttempts {
			return compensate(ctx, orderID, "payment_exhausted", result.ReasonCode)
		}
		if err := ctx.CreateTimer(delay).Await(nil); err != nil {
			return CheckoutResult{}, err
		}
		if delay < cfg.PaymentBackoffMax {
			delay = min(delay*2, cfg.PaymentBackoffMax)
		}
	}
	return CheckoutResult{}, ErrInvalidSagaConfig
}
