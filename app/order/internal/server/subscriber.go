package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"gomall/app/order/internal/biz"
	pkgdapr "gomall/pkg/dapr"
	"gomall/pkg/outbox"

	workflowapi "github.com/dapr/durabletask-go/api"
	"github.com/dapr/durabletask-go/workflow"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// raiseEventer is the subset of *workflow.Client used by OrderSubscriber,
// extracted so tests can inject a fake without a live gRPC connection.
type raiseEventer interface {
	RaiseEvent(ctx context.Context, id, eventName string, opts ...workflow.RaiseEventOptions) error
	FetchWorkflowMetadata(ctx context.Context, id string, opts ...workflow.FetchWorkflowMetadataOptions) (*workflow.WorkflowMetadata, error)
}

// paymentResultEvent is the payload received on payment.completed and
// payment.failed topics from the payment service.
type paymentResultEvent struct {
	WorkflowInstanceID string `json:"workflow_instance_id"`
	Attempt            int32  `json:"attempt"`
	PaymentID          string `json:"payment_id,omitempty"`
	OrderID            string `json:"order_id"`
	ReasonCode         string `json:"reason_code,omitempty"`
}

// OrderSubscriber registers Dapr pub/sub handlers on the shared Kratos HTTP
// server so the Dapr sidecar can discover subscriptions and deliver events on
// the same app-port (8000) as the REST API.
type OrderSubscriber struct {
	orders   *biz.OrderUsecase
	wfc      raiseEventer
	temporal biz.TemporalCheckout
	dlq      biz.WorkflowDeadLetterEventRepo
	inbox    *outbox.Client
	log      *slog.Logger
}

// NewOrderSubscriber constructs an OrderSubscriber. Call Register to mount
// routes onto the Kratos HTTP server; Wire wires this via NewHTTPServer.
func NewOrderSubscriber(orders *biz.OrderUsecase, clients *biz.WorkflowClients, dlq biz.WorkflowDeadLetterEventRepo, inbox *outbox.Client, logger *slog.Logger) *OrderSubscriber {
	return &OrderSubscriber{
		orders:   orders,
		wfc:      clients.Dapr,
		temporal: clients.Temporal,
		dlq:      dlq,
		inbox:    inbox,
		log:      logger,
	}
}

// Subscriptions returns the Dapr pub/sub subscriptions served by this subscriber.
// NewHTTPServer aggregates these and registers /dapr/subscribe once.
func (s *OrderSubscriber) Subscriptions() []pkgdapr.Subscription {
	return append([]pkgdapr.Subscription{
		{PubsubName: "pubsub", Topic: biz.TopicStockReserved, Route: "/dapr/events/stock/reserved"},
		{PubsubName: "pubsub", Topic: biz.TopicStockRejected, Route: "/dapr/events/stock/rejected"},
		{PubsubName: "pubsub", Topic: "payment.completed", Route: "/dapr/events/payment/completed"},
		{PubsubName: "pubsub", Topic: "payment.failed", Route: "/dapr/events/payment/failed"},
	}, shipmentTopics...)
}

// Register mounts the Dapr event delivery routes on srv. Routes are wrapped
// with LoopbackOnly so only the sidecar (127.0.0.1) can call them.
// Called from NewHTTPServer before the server starts.
func (s *OrderSubscriber) Register(srv *kratoshttp.Server) {
	s.registerShipments(srv)
	reserved := s.inbox.Subscribe(biz.TopicStockReserved, outbox.TypedHandler(s.stockHandler(true)))
	rejected := s.inbox.Subscribe(biz.TopicStockRejected, outbox.TypedHandler(s.stockHandler(false)))
	srv.HandleFunc("/dapr/events/stock/reserved", pkgdapr.LoopbackOnly(pkgdapr.TopicHandler(reserved)))
	srv.HandleFunc("/dapr/events/stock/rejected", pkgdapr.LoopbackOnly(pkgdapr.TopicHandler(rejected)))
	completedHandler := s.inbox.Subscribe("payment.completed", outbox.TypedHandler(s.handlePaymentCompleted))
	failedHandler := s.inbox.Subscribe("payment.failed", outbox.TypedHandler(s.handlePaymentFailed))

	srv.HandleFunc("/dapr/events/payment/completed", pkgdapr.LoopbackOnly(pkgdapr.TopicHandler(completedHandler)))
	srv.HandleFunc("/dapr/events/payment/failed", pkgdapr.LoopbackOnly(pkgdapr.TopicHandler(failedHandler)))
}

func (s *OrderSubscriber) handlePaymentCompleted(ctx context.Context, evt paymentResultEvent) error {
	if evt.WorkflowInstanceID == "" {
		s.log.Warn("order subscriber: payment.completed missing workflow_instance_id, skipping")
		return nil
	}
	result := biz.PaymentResult{
		OrderID:   evt.OrderID,
		Success:   true,
		PaymentID: evt.PaymentID,
	}
	return s.raisePaymentResult(ctx, "payment.completed", evt, result)
}

func (s *OrderSubscriber) handlePaymentFailed(ctx context.Context, evt paymentResultEvent) error {
	if evt.WorkflowInstanceID == "" {
		s.log.Warn("order subscriber: payment.failed missing workflow_instance_id, skipping")
		return nil
	}
	// Older payment.failed envelopes can predate the producer fallback.
	if evt.ReasonCode == "" {
		evt.ReasonCode = "payment_failed"
	}
	result := biz.PaymentResult{
		OrderID:    evt.OrderID,
		Success:    false,
		ReasonCode: evt.ReasonCode,
	}
	return s.raisePaymentResult(ctx, "payment.failed", evt, result)
}

// raisePaymentResult routes a PaymentResult to the waiting workflow instance.
// On NotFound/FailedPrecondition (workflow gone): inserts DLQ row, increments
// orphan counter, ACKs the message. On other gRPC errors: NACKs (returns error
// → Dapr redelivery). On success: ACKs.
func (s *OrderSubscriber) raisePaymentResult(ctx context.Context, daprTopic string, evt paymentResultEvent, result biz.PaymentResult) error {
	eventName := fmt.Sprintf("payment-result-%d", evt.Attempt)

	err := s.signal(ctx, evt.WorkflowInstanceID, eventName, result)
	if err == nil {
		return nil
	}

	st := status.Convert(err)
	orphan := st.Code() == codes.NotFound || st.Code() == codes.FailedPrecondition
	if s.temporal == nil && st.Code() == codes.Unknown {
		// Dapr can return Unknown from RaiseEvent for a purged instance.
		// Confirm the instance is missing before treating the event as an orphan.
		_, lookupErr := s.wfc.FetchWorkflowMetadata(ctx, evt.WorkflowInstanceID)
		orphan = errors.Is(lookupErr, workflowapi.ErrInstanceNotFound) || status.Code(lookupErr) == codes.NotFound
	}
	if orphan {
		s.log.Warn(fmt.Sprintf("order subscriber: workflow %s not found for topic %s attempt %d, storing DLQ: %v", evt.WorkflowInstanceID, daprTopic, evt.Attempt, err))
		biz.SagaMetrics.RecordOrphanPayment()

		payload, mErr := json.Marshal(evt)
		if mErr != nil {
			s.log.Error(fmt.Sprintf("order subscriber: marshal DLQ payload workflow=%s: %v", evt.WorkflowInstanceID, mErr))
			payload = []byte("{}")
		}
		if dlqErr := s.dlq.Insert(ctx, daprTopic, payload, evt.WorkflowInstanceID, st.Message()); dlqErr != nil {
			return fmt.Errorf("order subscriber: DLQ insert failed for workflow %s: %w", evt.WorkflowInstanceID, dlqErr)
		}
		return nil // ACK
	}

	return fmt.Errorf("order subscriber: RaiseEvent workflow=%s event=%s: %w",
		evt.WorkflowInstanceID, eventName, err)
}

func (s *OrderSubscriber) stockHandler(reserved bool) func(context.Context, biz.StockResult) error {
	return func(ctx context.Context, event biz.StockResult) error {
		event.Reserved = reserved // outcome comes from the subscription, not the payload
		notify, err := s.orders.ApplyStockResult(ctx, event)
		if err != nil || !notify {
			return err
		}
		err = s.signal(ctx, event.WorkflowInstanceID, biz.StockEventName(event.OrderID), event)
		if err == nil {
			return nil
		}
		if status.Code(err) != codes.NotFound && status.Code(err) != codes.FailedPrecondition && !errors.Is(err, workflowapi.ErrInstanceNotFound) {
			return err
		}
		payload, marshalErr := json.Marshal(event)
		if marshalErr != nil {
			return marshalErr
		}
		topic := biz.TopicStockRejected
		if reserved {
			topic = biz.TopicStockReserved
		}
		return s.dlq.Insert(ctx, topic, payload, event.WorkflowInstanceID, err.Error())
	}
}

func (s *OrderSubscriber) signal(ctx context.Context, id, name string, payload any) error {
	if s.temporal != nil {
		return s.temporal.Signal(ctx, id, name, payload)
	}
	return s.wfc.RaiseEvent(ctx, id, name, workflow.WithEventPayload(payload))
}
