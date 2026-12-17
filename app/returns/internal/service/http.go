// Package service exposes authenticated RMA operations. The only operation
// allowed to mark a return refunded is the internal payment receipt handler.
package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"gomall/app/returns/internal/biz"
	pkgdapr "gomall/pkg/dapr"
	"gomall/pkg/orderread"
	"gomall/pkg/outbox"
	"gomall/pkg/refunds"
	"gomall/pkg/server"
)

type claims struct {
	jwt.RegisteredClaims
	Realm struct {
		Roles []string `json:"roles"`
	} `json:"realm_access"`
}

func New(store biz.Store, orders biz.Orders, events *outbox.Client, key jwt.Keyfunc, issuer, audience string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", server.Healthz)
	mux.HandleFunc("GET /metrics", pkgdapr.LoopbackOnly(events.Metrics))
	const route = "/dapr/events/payment/refunded"
	subs := []pkgdapr.Subscription{{PubsubName: "pubsub", Topic: refunds.Confirmed, Route: route}}
	mux.HandleFunc("GET /dapr/subscribe", pkgdapr.LoopbackOnly(pkgdapr.SubscribeHandler(subs)))
	handle := events.SubscribeTx(refunds.Confirmed, func(ctx context.Context, tx *sql.Tx, msg outbox.Message) error {
		var receipt refunds.Receipt
		if json.Unmarshal(msg.Payload, &receipt) != nil {
			return nil
		}
		return store.Confirm(ctx, tx, receipt)
	})
	mux.HandleFunc("POST "+route, pkgdapr.LoopbackOnly(pkgdapr.TopicHandler(handle)))
	parser := jwt.NewParser(jwt.WithValidMethods([]string{"RS256"}), jwt.WithExpirationRequired(), jwt.WithIssuer(issuer), jwt.WithAudience(audience))
	protect := func(pattern string, admin bool, h func(http.ResponseWriter, *http.Request, uuid.UUID, string, string)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || raw == "" || key == nil || issuer == "" || audience == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var c claims
			parsed, err := parser.ParseWithClaims(raw, &c, key)
			if err != nil || !parsed.Valid || strings.TrimSpace(c.Subject) == "" || len(c.Subject) > 128 {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if admin && !slices.Contains(c.Realm.Roles, "returns-admin") {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			value := r.PathValue("id")
			if pattern == "POST /v1/returns" {
				value = r.Header.Get("Idempotency-Key")
			}
			id, err := uuid.Parse(value)
			if err != nil || id == uuid.Nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			h(w, r.WithContext(ctx), id, c.Subject, raw)
		})
	}
	protect("POST /v1/returns", false, func(w http.ResponseWriter, r *http.Request, key uuid.UUID, owner, raw string) {
		var input biz.Input
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF || input.Validate() != nil {
			writeError(w, biz.ErrInvalid)
			return
		}
		order, err := orders.Get(r.Context(), input.OrderID, owner, raw)
		if err != nil {
			writeError(w, err)
			return
		}
		result, err := store.Request(r.Context(), key, owner, input, order)
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(result)
	})
	protect("GET /v1/returns/{id}", false, func(w http.ResponseWriter, r *http.Request, id uuid.UUID, owner, _ string) {
		result, err := store.ByID(r.Context(), id, owner)
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	})
	for action, status := range map[string]string{"approve": biz.Approved, "receive": biz.Received} {
		protect("POST /v1/returns/{id}/"+action, true, func(w http.ResponseWriter, r *http.Request, id uuid.UUID, actor, _ string) {
			if err := store.Advance(r.Context(), id, status, actor); err != nil {
				writeError(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}
	return mux
}
func writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, biz.ErrInvalid):
		w.WriteHeader(http.StatusBadRequest)
	case errors.Is(err, biz.ErrConflict):
		w.WriteHeader(http.StatusConflict)
	case errors.Is(err, biz.ErrNotFound), errors.Is(err, orderread.ErrNotFound):
		w.WriteHeader(http.StatusNotFound)
	case errors.Is(err, orderread.ErrUnauthorized):
		w.WriteHeader(http.StatusUnauthorized)
	default:
		w.WriteHeader(http.StatusServiceUnavailable)
	}
}
