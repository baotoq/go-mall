package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"

	"gomall/app/catalog/internal/biz"
	"gomall/app/catalog/internal/search"
	pkgdapr "gomall/pkg/dapr"
	"gomall/pkg/outbox"

	"github.com/dapr/go-sdk/service/common"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
)

type StockSubscriber struct {
	detailCache *biz.ProductDetailCache
	stock       *biz.StockUsecase
	inbox       *outbox.Client
	log         *slog.Logger
}

func NewStockSubscriber(stock *biz.StockUsecase, inbox *outbox.Client, logger *slog.Logger) *StockSubscriber {
	return &StockSubscriber{stock: stock, inbox: inbox, log: logger}
}

func NewStockSubscriberWithCache(stock *biz.StockUsecase, inbox *outbox.Client, logger *slog.Logger, cache *biz.ProductDetailCache) *StockSubscriber {
	s := NewStockSubscriber(stock, inbox, logger)
	s.detailCache = cache
	return s
}

func (s *StockSubscriber) invalidateAfterCommit(topic string, handle common.TopicEventHandler) common.TopicEventHandler {
	if s.detailCache == nil {
		return handle
	}
	return func(ctx context.Context, event *common.TopicEvent) (bool, error) {
		retry, err := handle(ctx, event)
		if err == nil && !retry {
			// Both stock changes and search events have committed. Release
			// carries only an order ID, so clear the bounded local cache.
			if topic == biz.TopicOrderCreated || topic == biz.TopicStockRelease {
				s.detailCache.Clear()
			} else {
				var body struct {
					ProductID uuid.UUID `json:"product_id"`
				}
				if json.Unmarshal(event.RawData, &body) == nil && body.ProductID != uuid.Nil {
					s.detailCache.Invalidate(body.ProductID)
				} else {
					s.detailCache.Clear()
				}
			}
		}
		return retry, err
	}
}

// Only the pod-local Dapr sidecar may discover and invoke these handlers.
func (s *StockSubscriber) Register(srv *kratoshttp.Server) {
	srv.HandleFunc("/metrics", pkgdapr.LoopbackOnly(s.inbox.Metrics))
	subs := []pkgdapr.Subscription{
		{PubsubName: "pubsub", Topic: "product.created", Route: "/dapr/events/product/created"},
		{PubsubName: "pubsub", Topic: "product.updated", Route: "/dapr/events/product/updated"},
		{PubsubName: "pubsub", Topic: "product.deleted", Route: "/dapr/events/product/deleted"},
		{PubsubName: "pubsub", Topic: biz.TopicOrderCreated, Route: "/dapr/events/order/created"},
		{PubsubName: "pubsub", Topic: biz.TopicStockRelease, Route: "/dapr/events/stock/release"},
	}
	srv.HandleFunc("/dapr/subscribe", pkgdapr.LoopbackOnly(pkgdapr.SubscribeHandler(subs)))
	for _, sub := range subs {
		handler := s.inbox.SubscribeTx(sub.Topic, s.consume)
		srv.HandleFunc(sub.Route, pkgdapr.LoopbackOnly(pkgdapr.TopicHandler(s.invalidateAfterCommit(sub.Topic, handler))))
	}
}

func (s *StockSubscriber) consume(ctx context.Context, tx *sql.Tx, msg outbox.Message) error {
	switch msg.Topic {
	case "product.created", "product.updated", "product.deleted":
		return search.Consume(ctx, tx, msg)
	}
	if msg.Topic == biz.TopicStockRelease {
		var release struct {
			OrderID uuid.UUID `json:"order_id"`
		}
		if err := json.Unmarshal(msg.Payload, &release); err != nil {
			return err
		}
		return s.stock.Release(ctx, tx, release.OrderID)
	}
	var order biz.StockOrder
	if err := json.Unmarshal(msg.Payload, &order); err != nil {
		return err
	}
	if order.Items == nil {
		// Pre-rollout events contained no line items or stock-aware workflow.
		// Replaying them must not reserve stock for already paid orders.
		s.log.Info("ignoring legacy order.created without items", "event_id", msg.ID)
		return nil
	}
	return s.stock.Reserve(ctx, tx, order)
}
