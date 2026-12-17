package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"gomall/app/recommendation/internal/biz"
	pkgdapr "gomall/pkg/dapr"
	"gomall/pkg/outbox"
	"gomall/pkg/server"

	"github.com/google/uuid"
)

func New(repo biz.Repository, inbox *outbox.Client, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", server.Healthz)
	mux.HandleFunc("GET /metrics", pkgdapr.LoopbackOnly(inbox.Metrics))
	const route = "/dapr/events/order/confirmed"
	mux.HandleFunc("GET /dapr/subscribe", pkgdapr.LoopbackOnly(pkgdapr.SubscribeHandler([]pkgdapr.Subscription{{PubsubName: "pubsub", Topic: biz.TopicOrderConfirmed, Route: route}})))
	handler := inbox.SubscribeTx(biz.TopicOrderConfirmed, func(ctx context.Context, tx *sql.Tx, msg outbox.Message) error {
		order, err := biz.DecodeConfirmed(msg.Payload)
		if err != nil {
			// The broker cannot fix a malformed, oversized or incompatible order.
			// Never log the body: upstream events may include customer identifiers.
			logger.Warn("ignoring unsupported order.confirmed envelope")
			return nil
		}
		return repo.Record(ctx, tx, order)
	})
	mux.HandleFunc("POST "+route, pkgdapr.LoopbackOnly(pkgdapr.TopicHandler(handler)))
	mux.HandleFunc("GET /v1/recommendations/{product}", func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(r.PathValue("product"))
		if err != nil || id == uuid.Nil {
			http.Error(w, "invalid product id", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		products, err := repo.Related(ctx, id)
		if err != nil {
			http.Error(w, "recommendations unavailable", http.StatusServiceUnavailable)
			return
		}
		if products == nil {
			products = []uuid.UUID{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"product_ids": products})
	})
	return mux
}
