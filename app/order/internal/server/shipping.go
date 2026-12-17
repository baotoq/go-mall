package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"gomall/app/order/internal/biz"
	pkgdapr "gomall/pkg/dapr"
	"gomall/pkg/outbox"

	"github.com/dapr/go-sdk/service/common"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
)

var shipmentTopics = []pkgdapr.Subscription{
	{PubsubName: "pubsub", Topic: "shipment.created", Route: "/dapr/events/shipment/created"},
	{PubsubName: "pubsub", Topic: "shipment.delivered", Route: "/dapr/events/shipment/delivered"},
}

func (s *OrderSubscriber) registerShipments(srv *kratoshttp.Server) {
	for _, binding := range shipmentTopics {
		deliver := s.inbox.Subscribe(binding.Topic, outbox.TypedHandler(func(ctx context.Context, e biz.ShipmentEvent) error {
			return biz.ApplyShipment(ctx, s.orders, e, binding.Topic == "shipment.delivered")
		}))
		// Keep inbox keys distinct from other services using the same local DB.
		handle := func(ctx context.Context, e *common.TopicEvent) (bool, error) {
			if e.ID == "" || e.Topic != binding.Topic {
				return false, errors.New("invalid shipment event")
			}
			event := *e
			event.ID = fmt.Sprintf("order:%x", sha256.Sum256([]byte(binding.Topic+"\x00"+e.ID)))
			return deliver(ctx, &event)
		}
		srv.HandleFunc(binding.Route, pkgdapr.LoopbackOnly(pkgdapr.TopicHandler(handle)))
	}
}
