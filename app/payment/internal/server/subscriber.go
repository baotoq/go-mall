package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"gomall/app/payment/internal/biz"
	pkgdapr "gomall/pkg/dapr"
	"gomall/pkg/outbox"
	"gomall/pkg/refunds"

	"github.com/dapr/go-sdk/service/common"

	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
)

// paymentRequestedEvent is the payload published on the payment.requested topic.
type paymentRequestedEvent struct {
	WorkflowInstanceID string `json:"workflow_instance_id"`
	OrderID            string `json:"order_id"`
	UserID             string `json:"user_id"`
	Amount             int64  `json:"amount"`
	Currency           string `json:"currency"`
	Attempt            int32  `json:"attempt"`
}

// PaymentSubscriber registers the Dapr pub/sub handler for payment.requested on
// the shared Kratos HTTP server so the Dapr sidecar discovers and delivers
// events on the same app-port (8000) as the REST API.
type PaymentSubscriber struct {
	uc    *biz.PaymentUsecase
	inbox *outbox.Client
	log   *slog.Logger
}

// NewPaymentSubscriber constructs a PaymentSubscriber. Call Register to mount
// routes onto the Kratos HTTP server; Wire wires this via NewHTTPServer.
func NewPaymentSubscriber(uc *biz.PaymentUsecase, inbox *outbox.Client, logger *slog.Logger) *PaymentSubscriber {
	return &PaymentSubscriber{
		uc:    uc,
		inbox: inbox,
		log:   logger,
	}
}

// Subscriptions returns the Dapr pub/sub subscriptions served by this subscriber.
// NewHTTPServer aggregates these and registers /dapr/subscribe once.
func (s *PaymentSubscriber) Subscriptions() []pkgdapr.Subscription {
	return []pkgdapr.Subscription{
		{PubsubName: "pubsub", Topic: refunds.Requested, Route: "/dapr/events/refund/requested"},
		{PubsubName: "pubsub", Topic: "payment.requested", Route: "/dapr/events/payment/requested"},
	}
}

// Register mounts the Dapr event delivery route on srv. The route is wrapped
// with LoopbackOnly so only the sidecar (127.0.0.1) can call it.
// Called from NewHTTPServer before the server starts.
func (s *PaymentSubscriber) Register(srv *kratoshttp.Server) {
	// The refund journal acts as a durable inbox keyed by the return ID.
	// Do not hold a SQL inbox transaction over a provider network call.
	srv.HandleFunc("/dapr/events/refund/requested", pkgdapr.LoopbackOnly(pkgdapr.TopicHandler(s.handleRefund)))
	handler := s.inbox.Subscribe("payment.requested", outbox.TypedHandler(s.handlePaymentRequested))
	srv.HandleFunc("/dapr/events/payment/requested", pkgdapr.LoopbackOnly(pkgdapr.TopicHandler(handler)))
}

func (s *PaymentSubscriber) handlePaymentRequested(ctx context.Context, evt paymentRequestedEvent) error {
	if evt.WorkflowInstanceID == "" {
		s.log.Warn("payment subscriber: missing workflow_instance_id, skipping")
		return nil
	}

	payment, err := s.uc.GetByWorkflowAndAttempt(ctx, evt.WorkflowInstanceID, evt.Attempt)
	if err == nil {
		// A prior submission may have timed out before the intent ID was bound.
		// Resume only from the stored payment, never from redelivered amounts.
		return s.uc.SubmitIntent(ctx, payment)
	}
	if !errors.Is(err, biz.ErrPaymentNotFound) {
		return fmt.Errorf("payment subscriber: idempotency check: %w", err)
	}

	payment, err = s.uc.CreateFromWorkflow(ctx, biz.CreatePaymentInput{
		OrderID:            evt.OrderID,
		UserID:             evt.UserID,
		AmountCents:        evt.Amount,
		Currency:           evt.Currency,
		Provider:           "dapr-workflow",
		WorkflowInstanceID: evt.WorkflowInstanceID,
		Attempt:            evt.Attempt,
	})
	if err != nil {
		return fmt.Errorf("payment subscriber: create from workflow: %w", err)
	}
	return s.uc.SubmitIntent(ctx, payment)
}

func (s *PaymentSubscriber) handleRefund(ctx context.Context, e *common.TopicEvent) (bool, error) {
	var r refunds.Request
	if e.ID == "" || e.Topic != refunds.Requested || json.Unmarshal(e.RawData, &r) != nil || !r.Valid() {
		return false, biz.ErrPaymentCannotRefund
	}
	err := s.uc.RefundReturn(ctx, r)
	if errors.Is(err, biz.ErrPaymentCannotRefund) {
		return false, err
	}
	if err != nil {
		s.log.Warn("refund pending reconciliation", "return_id", r.ReturnID)
		return true, err
	}
	return false, nil
}
