// Package temporalcheckout implements the optional, isolated checkout worker.
// Workflow and activity names are history contracts: introduce another name for
// incompatible changes, and drain old histories before removing their worker.
package temporalcheckout

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"gomall/app/order/internal/biz"
)

const (
	WorkflowName   = "gomall.checkout.v1"
	ProgressQuery  = "progress"
	createOrder    = WorkflowName + ".create"
	requestPayment = WorkflowName + ".request-payment"
	markPaid       = WorkflowName + ".mark-paid"
	cancelOrder    = WorkflowName + ".cancel"
)

// Effects is implemented by the existing Order use case. No money moves through
// Temporal: the payment service still consumes the transactional outbox.
type Effects interface {
	CreateForCheckout(context.Context, biz.CheckoutInput) (string, error)
	PublishPaymentRequested(context.Context, biz.PaymentRequestedInput, string) error
	MarkPaid(context.Context, uuid.UUID, string) (*biz.Order, error)
	CancelForCheckout(context.Context, uuid.UUID, string) error
}

type registry interface {
	RegisterWorkflowWithOptions(any, workflow.RegisterOptions)
	RegisterActivityWithOptions(any, activity.RegisterOptions)
}

// Register is shared by the SDK test suite and the real worker.
func Register(r registry, effects Effects) {
	r.RegisterWorkflowWithOptions(checkout, workflow.RegisterOptions{Name: WorkflowName})
	r.RegisterActivityWithOptions(effects.CreateForCheckout, activity.RegisterOptions{Name: createOrder})
	r.RegisterActivityWithOptions(func(ctx context.Context, in biz.PaymentRequestedInput) error {
		key := fmt.Sprintf("%s:pay-req:%d", in.WorkflowID, in.Attempt)
		return effects.PublishPaymentRequested(ctx, in, key)
	}, activity.RegisterOptions{Name: requestPayment})
	r.RegisterActivityWithOptions(func(ctx context.Context, id uuid.UUID, paymentID string) error {
		_, err := effects.MarkPaid(ctx, id, paymentID)
		return err
	}, activity.RegisterOptions{Name: markPaid})
	r.RegisterActivityWithOptions(effects.CancelForCheckout, activity.RegisterOptions{Name: cancelOrder})
}

// ValidateConfig rejects unusable or unbounded retry policies before activation.
func ValidateConfig(c biz.SagaConfig) error {
	if c.PerAttemptTimeout <= 0 || c.MaxPaymentAttempts <= 0 || c.MaxPaymentAttempts > 20 ||
		c.PaymentInitialDelay <= 0 || c.PaymentBackoffMax < c.PaymentInitialDelay || c.PaymentBackoffMax > time.Hour ||
		c.MarkPaidRetryMax <= 0 || c.MarkPaidBudget <= 0 || c.MarkPaidInitialDelay <= 0 || c.MarkPaidBackoffMax < c.MarkPaidInitialDelay {
		return biz.ErrInvalidSagaConfig
	}
	return nil
}

// All orchestration decisions, including timeouts and backoff, use recorded
// input and deterministic SDK operations. Activities alone access storage.
func checkout(ctx workflow.Context, in biz.CheckoutInput, cfg biz.SagaConfig) (biz.CheckoutResult, error) {
	id := workflow.GetInfo(ctx).WorkflowExecution.ID
	var result biz.CheckoutResult
	if id != in.IdempotencyKey || in.UserID == "" || ValidateConfig(cfg) != nil {
		return result, temporal.NewNonRetryableApplicationError("invalid checkout", "InvalidCheckout", nil)
	}
	result.State = "RUNNING"
	if err := workflow.SetQueryHandler(ctx, ProgressQuery, func() (biz.CheckoutResult, error) { return result, nil }); err != nil {
		return result, err
	}
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 15 * time.Second, ScheduleToCloseTimeout: time.Minute,
		RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 3, InitialInterval: time.Second, MaximumInterval: 10 * time.Second},
	})
	err := workflow.ExecuteActivity(ctx, createOrder, in).Get(ctx, &result.OrderID)
	order, parseErr := uuid.Parse(result.OrderID)
	if err != nil || parseErr != nil {
		// A timed out activity may have committed an order/outbox row.
		result.State, result.Reason, result.LastError = "FAILED", "order_create_failed", "check order and reservation by checkout ID"
		return result, nil
	}
	compensate := func(reason string) (biz.CheckoutResult, error) {
		result.State, result.Reason = "FAILED", reason
		if err := workflow.ExecuteActivity(ctx, cancelOrder, order, id).Get(ctx, nil); err != nil {
			result.State, result.LastError = "FAILED_COMPENSATION", "check cancellation and reservation"
		}
		return result, nil
	}
	result.State = "WAITING_FOR_STOCK"
	var stock biz.StockResult
	stockEvents := workflow.GetSignalChannel(ctx, biz.StockEventName(result.OrderID))
	received, _ := stockEvents.ReceiveWithTimeout(ctx, cfg.PerAttemptTimeout, &stock)
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if !received {
		return compensate("stock_timeout")
	}
	if stock.WorkflowInstanceID != id || stock.OrderID != result.OrderID {
		return compensate("stock_mismatch")
	}
	if !stock.Reserved {
		// Keep the Dapr API's known stock codes, but do not surface arbitrary
		// internal error text from an event. This changes only the result,
		// not activity/timer commands or how existing histories replay.
		switch stock.Reason {
		case "INSUFFICIENT_STOCK", "PRODUCT_NOT_FOUND":
			result.LastError = stock.Reason
		default:
			result.LastError = "STOCK_REJECTED"
		}
		return compensate("stock_rejected")
	}

	delay := cfg.PaymentInitialDelay
	for attempt := int32(1); ; attempt++ {
		req := biz.PaymentRequestedInput{WorkflowID: id, OrderID: result.OrderID, UserID: in.UserID, Amount: in.TotalCents, Currency: in.Currency, Attempt: attempt}
		result.State = "WAITING_FOR_PAYMENT"
		published := workflow.ExecuteActivity(ctx, requestPayment, req).Get(ctx, nil) == nil
		payments := workflow.GetSignalChannel(ctx, fmt.Sprintf("payment-result-%d", attempt))
		var payment biz.PaymentResult
		accepted := false
		if published {
			result.State = "WAITING_FOR_PAYMENT"
			accepted, _ = payments.ReceiveWithTimeout(ctx, cfg.PerAttemptTimeout, &payment)
		}
		// A lost publish ACK, a timeout or malformed data is NOT a decline.
		// Keep stock and wait for the original attempt's authoritative outcome.
		for !accepted || !validResult(payment, result.OrderID) {
			result.State = "PAYMENT_RECONCILIATION"
			result.LastError = fmt.Sprintf("verify payment attempt %d before retry or release", attempt)
			if err := workflow.Await(ctx, func() bool { return payments.Len() > 0 }); err != nil {
				return result, err
			}
			payment = biz.PaymentResult{}
			accepted = payments.ReceiveAsync(&payment)
		}
		result.LastError = ""
		if payment.Success {
			result.PaymentID = payment.PaymentID
			result.State = "WAITING_FOR_PAYMENT"
			markCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
				StartToCloseTimeout: min(15*time.Second, cfg.MarkPaidBudget), ScheduleToCloseTimeout: cfg.MarkPaidBudget,
				RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: cfg.MarkPaidRetryMax, InitialInterval: cfg.MarkPaidInitialDelay, MaximumInterval: cfg.MarkPaidBackoffMax},
			})
			if err := workflow.ExecuteActivity(markCtx, markPaid, order, payment.PaymentID).Get(markCtx, nil); err != nil {
				result.State, result.LastError = "FAILED_AFTER_PIVOT", "payment succeeded; verify order confirmation"
				return result, nil
			}
			result.State = "COMPLETED"
			return result, nil
		}
		if attempt >= cfg.MaxPaymentAttempts {
			return compensate("payment_exhausted")
		}
		result.State = "WAITING_FOR_PAYMENT"
		if err := workflow.Sleep(ctx, delay); err != nil {
			return result, err
		}
		delay = min(2*delay, cfg.PaymentBackoffMax)
	}
}

func validResult(p biz.PaymentResult, orderID string) bool {
	if p.OrderID != orderID {
		return false
	}
	if !p.Success {
		return p.ReasonCode != "" && p.PaymentID == ""
	}
	id, err := uuid.Parse(p.PaymentID)
	return err == nil && id != uuid.Nil && p.ReasonCode == ""
}
