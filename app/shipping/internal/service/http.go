// Package service exposes order tracking and a disabled-by-default simulated
// carrier callback. The Dapr delivery endpoint is never a public write API.
package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"gomall/app/shipping/internal/biz"
	pkgdapr "gomall/pkg/dapr"
	"gomall/pkg/outbox"
	"gomall/pkg/server"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

type shippingClaims struct {
	jwt.RegisteredClaims
	Realm struct {
		Roles []string `json:"roles"`
	} `json:"realm_access"`
}

func New(store biz.Shipments, events *outbox.Client, key jwt.Keyfunc, issuer, audience string, simulator bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", server.Healthz)
	mux.HandleFunc("GET /metrics", pkgdapr.LoopbackOnly(events.Metrics))
	const route = "/dapr/events/order/confirmed"
	subs := []pkgdapr.Subscription{{PubsubName: "pubsub", Topic: biz.Confirmed, Route: route}}
	mux.HandleFunc("GET /dapr/subscribe", pkgdapr.LoopbackOnly(pkgdapr.SubscribeHandler(subs)))
	carrier := biz.SimulatedCarrier{}
	handle := events.SubscribeTx(biz.Confirmed, func(ctx context.Context, tx *sql.Tx, msg outbox.Message) error {
		var order biz.Confirmation
		if err := json.Unmarshal(msg.Payload, &order); err != nil {
			slog.Warn("ignoring malformed order confirmation")
			return nil
		}
		label, err := carrier.Label(order)
		if err != nil {
			slog.Warn("ignoring invalid order confirmation")
			return nil
		}
		return store.Create(ctx, tx, order, label)
	})
	mux.HandleFunc("POST "+route, pkgdapr.LoopbackOnly(pkgdapr.TopicHandler(handle)))
	parser := jwt.NewParser(jwt.WithValidMethods([]string{"RS256"}), jwt.WithExpirationRequired(), jwt.WithIssuer(issuer), jwt.WithAudience(audience))
	protect := func(pattern string, admin bool, h func(http.ResponseWriter, *http.Request, uuid.UUID, string)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || raw == "" || key == nil || issuer == "" || audience == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var claims shippingClaims
			parsed, err := parser.ParseWithClaims(raw, &claims, key)
			if err != nil || !parsed.Valid || strings.TrimSpace(claims.Subject) == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if admin && !slices.Contains(claims.Realm.Roles, "shipping-admin") {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			id, err := uuid.Parse(r.PathValue("id"))
			if err != nil || id == uuid.Nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			h(w, r.WithContext(ctx), id, claims.Subject)
		})
	}
	protect("GET /v1/shipments/by-order/{id}", false, func(w http.ResponseWriter, r *http.Request, id uuid.UUID, subject string) {
		shipment, err := store.ByOrder(r.Context(), id, subject)
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(shipment)
	})
	if simulator {
		protect("POST /v1/shipments/{id}/simulate-delivery", true, func(w http.ResponseWriter, r *http.Request, id uuid.UUID, _ string) {
			if err := store.Deliver(r.Context(), id); err != nil {
				writeError(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}
	return mux
}

func writeError(w http.ResponseWriter, err error) {
	if errors.Is(err, biz.ErrNotFound) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusServiceUnavailable)
}
