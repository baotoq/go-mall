package biz

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/dapr/durabletask-go/workflow"
	"github.com/google/uuid"
	"go.opentelemetry.io/otel/propagation"
)

// TopicPaymentRequested is the pub/sub topic for payment requests.
const TopicPaymentRequested = "payment.requested"

// NewCreateOrderActivity creates an order row + publishes order.created via
// the transactional outbox in a single ent.Tx.
// Idempotency key: workflow_instance_id (from CheckoutInput.IdempotencyKey).
// Input: CheckoutInput. Output: order ID string.
func NewCreateOrderActivity(uc *OrderUsecase) workflow.Activity {
	return createOrderActivity(uc, true)
}

func createOrderActivity(uc *OrderUsecase, reserve bool) workflow.Activity {
	return func(actx workflow.ActivityContext) (any, error) {
		var in CheckoutInput
		if err := actx.GetInput(&in); err != nil {
			return nil, fmt.Errorf("CreateOrderActivity: decode input: %w", err)
		}
		ctx := actx.Context()
		orderID, err := uc.createForCheckout(ctx, in, reserve)
		if err != nil {
			return nil, fmt.Errorf("CreateOrderActivity: %w", err)
		}
		return orderID, nil
	}
}

// NewPublishPaymentRequestedActivity publishes a payment.requested event via
// the transactional outbox.
// Idempotency: messageID = workflowID+":pay-req:"+attempt. The outbox
// UNIQUE(message_id) constraint + ON CONFLICT DO NOTHING ensures exactly-once
// delivery (Wave 2b adds the constraint migration).
func NewPublishPaymentRequestedActivity(uc *OrderUsecase) workflow.Activity {
	return func(actx workflow.ActivityContext) (any, error) {
		var in PaymentRequestedInput
		if err := actx.GetInput(&in); err != nil {
			// Decode errors are permanent: malformed input cannot be fixed by retry.
			return nil, fmt.Errorf("PublishPaymentRequestedActivity: decode input: %w", err)
		}
		ctx := actx.Context()
		messageID := fmt.Sprintf("%s:pay-req:%d", in.WorkflowID, in.Attempt)
		if err := uc.PublishPaymentRequested(ctx, in, messageID); err != nil {
			return nil, fmt.Errorf("PublishPaymentRequestedActivity: %w", err)
		}
		return nil, nil
	}
}

// NewCancelOrderActivity cancels an order.
// Replay of CANCELLED succeeds. Never claim to have cancelled a paid order.
// On success, records the workflow instance in completed_workflows (best-effort).
func NewCancelOrderActivity(uc *OrderUsecase, completedRepo CompletedWorkflowRepo) workflow.Activity {
	return func(actx workflow.ActivityContext) (any, error) {
		var in cancelInput
		if err := actx.GetInput(&in); err != nil {
			return nil, fmt.Errorf("CancelOrderActivity: decode input: %w", err)
		}
		ctx := actx.Context()
		id, err := uuid.Parse(in.OrderID)
		if err != nil {
			return nil, fmt.Errorf("CancelOrderActivity: parse order id: %w", err)
		}
		_, err = uc.cancel(ctx, id, in.WorkflowID)
		if err != nil {
			return nil, fmt.Errorf("CancelOrderActivity: %w", err)
		}
		if in.WorkflowID != "" {
			if ierr := completedRepo.Insert(ctx, in.WorkflowID, "FAILED"); ierr != nil {
				slog.Default().Warn("completedRepo.Insert", "workflow_id", in.WorkflowID, "err", ierr)
			}
		}
		return nil, nil
	}
}

// NewMarkPaidActivity marks an order as paid.
// MarkPaid (order.go Step 3.5) is idempotent: same payment_id returns the
// existing row without error, preventing FAILED_AFTER_PIVOT on replay.
// On success, records the workflow instance in completed_workflows (best-effort).
func NewMarkPaidActivity(uc *OrderUsecase, completedRepo CompletedWorkflowRepo) workflow.Activity {
	return func(actx workflow.ActivityContext) (any, error) {
		var in markPaidInput
		if err := actx.GetInput(&in); err != nil {
			return nil, fmt.Errorf("MarkPaidActivity: decode input: %w", err)
		}
		ctx := actx.Context()
		id, err := uuid.Parse(in.OrderID)
		if err != nil {
			return nil, fmt.Errorf("MarkPaidActivity: parse order id: %w", err)
		}
		order, err := uc.MarkPaid(ctx, id, in.PaymentID)
		if err != nil {
			return nil, fmt.Errorf("MarkPaidActivity: %w", err)
		}
		if in.WorkflowID != "" {
			if ierr := completedRepo.Insert(ctx, in.WorkflowID, "COMPLETED"); ierr != nil {
				slog.Default().Warn("completedRepo.Insert", "workflow_id", in.WorkflowID, "err", ierr)
			}
		}
		out, err := json.Marshal(order)
		if err != nil {
			return nil, fmt.Errorf("MarkPaidActivity: marshal output: %w", err)
		}
		return string(out), nil
	}
}

func (in CheckoutInput) pendingOrder() *Order {
	items := make([]OrderItem, len(in.Items))
	for i, it := range in.Items {
		items[i] = OrderItem{
			ProductID:  it.ProductID,
			PriceCents: it.PriceCents,
			Quantity:   it.Quantity,
		}
	}
	return &Order{
		DisplayCurrency:    in.DisplayCurrency,
		DisplayLocale:      in.DisplayLocale,
		FXQuoteToken:       in.FXQuoteToken,
		CouponCode:         in.CouponCode,
		CouponQuoteToken:   in.CouponQuoteToken,
		UserID:             in.UserID,
		SessionID:          in.SessionID,
		Items:              items,
		Currency:           in.Currency,
		Status:             "PENDING",
		WorkflowInstanceID: in.IdempotencyKey,
	}
}

// CreateForCheckout creates an order in the context of a checkout workflow.
// The order insert and the order.created outbox event commit atomically in one
// ent.Tx via repo.CreateWithEvent. WorkflowInstanceID is propagated on the
// event for downstream correlation.
// Idempotency: if an order for this workflow instance already exists (Dapr
// replayed the activity after a worker crash), the existing order is returned
// without inserting a duplicate row.
func (uc *OrderUsecase) CreateForCheckout(ctx context.Context, in CheckoutInput) (string, error) {
	return uc.createForCheckout(ctx, in, true)
}

func (uc *OrderUsecase) createForCheckout(ctx context.Context, in CheckoutInput, reserve bool) (string, error) {
	if len(in.Items) == 0 {
		return "", ErrOrderEmptyItems
	}

	// Idempotency guard: return the existing order on Dapr replay.
	if in.IdempotencyKey != "" {
		existing, found, err := uc.repo.GetByWorkflowInstanceID(ctx, in.IdempotencyKey)
		if err != nil {
			return "", err
		}
		if found {
			if existing.UserID != in.UserID {
				return "", ErrCheckoutDuplicateKey
			}
			return existing.ID.String(), nil
		}
	}

	o := in.pendingOrder()
	if err := o.calculateTotals(); err != nil {
		return "", err
	}
	// Check again at persistence time: catalog prices may change while queued.
	if err := validateCatalogPrices(ctx, uc.catalog, o); err != nil {
		return "", err
	}
	if err := o.restoreQuote(in); err != nil {
		return "", err
	}
	created, err := uc.repo.CreateWithEvent(ctx, o, func(ctx context.Context, tx TxExecer, ord *Order) error {
		// Pre-upgrade instances retain the original event shape. Catalog
		// ignores historical envelopes without a reservation request.
		var lines []StockItem
		if reserve {
			lines = stockItems(ord.Items)
		}
		_, err := uc.ob.Publish(ctx, tx, TopicOrderCreated, OrderCreatedEvent{
			Items:              lines,
			OrderID:            ord.ID.String(),
			UserID:             ord.UserID,
			TotalCents:         ord.TotalCents,
			Currency:           ord.Currency,
			WorkflowInstanceID: in.IdempotencyKey,
		})
		return err
	})
	if err != nil {
		return "", err
	}
	return created.ID.String(), nil
}

// paymentRequestedPayload is the JSON body published on payment.requested.
type paymentRequestedPayload struct {
	WorkflowInstanceID string `json:"workflow_instance_id"`
	OrderID            string `json:"order_id"`
	UserID             string `json:"user_id"`
	Amount             int64  `json:"amount"`
	Currency           string `json:"currency"`
	Attempt            int32  `json:"attempt"`
}

// PublishPaymentRequested publishes a payment.requested event via the
// transactional outbox. Opens its own ent.Tx (via repo.RunInTx) so the
// outbox row commits atomically and is isolated from any caller transaction.
// messageID = workflowID+":pay-req:"+attempt ensures idempotent replay
// (UNIQUE outbox id, ON CONFLICT DO NOTHING).
// W3C traceparent is injected into headers from ctx so the payment service
// can continue the trace.
func (uc *OrderUsecase) PublishPaymentRequested(ctx context.Context, in PaymentRequestedInput, messageID string) error {
	headers := make(map[string]string)
	propagation.TraceContext{}.Inject(ctx, propagation.MapCarrier(headers))

	evt := paymentRequestedPayload{
		WorkflowInstanceID: in.WorkflowID,
		OrderID:            in.OrderID,
		UserID:             in.UserID,
		Amount:             in.Amount,
		Currency:           in.Currency,
		Attempt:            in.Attempt,
	}

	return uc.repo.RunInTx(ctx, func(tx TxExecer) error {
		_, err := uc.ob.PublishWithOpts(ctx, tx, TopicPaymentRequested, evt, OutboxPublishOpts{
			MessageID: messageID,
			Headers:   headers,
		})
		return err
	})
}

// CancelForCheckout applies the existing workflow ownership guard and commits
// cancellation and stock release together. Temporal owns history retention.
func (uc *OrderUsecase) CancelForCheckout(ctx context.Context, id uuid.UUID, workflowID string) error {
	if workflowID == "" {
		return ErrOrderCannotCancel
	}
	_, err := uc.cancel(ctx, id, workflowID)
	return err
}
