package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"gomall/app/reporting/internal/biz"
	pkgdapr "gomall/pkg/dapr"
	"gomall/pkg/outbox"
	"gomall/pkg/server"

	"github.com/golang-jwt/jwt/v5"
)

type AdminClaims struct {
	jwt.RegisteredClaims
	Realm struct {
		Roles []string `json:"roles"`
	} `json:"realm_access"`
}

func New(store biz.Store, client *outbox.Client, key jwt.Keyfunc, issuer, audience string, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", server.Healthz)
	mux.HandleFunc("GET /metrics", pkgdapr.LoopbackOnly(client.Metrics))
	subscriptions := []pkgdapr.Subscription{
		{PubsubName: "pubsub", Topic: biz.OrderConfirmed, Route: "/dapr/events/order/confirmed"},
		{PubsubName: "pubsub", Topic: biz.PaymentRefunded, Route: "/dapr/events/payment/refunded"},
	}
	mux.HandleFunc("GET /dapr/subscribe", pkgdapr.LoopbackOnly(pkgdapr.SubscribeHandler(subscriptions)))
	for _, sub := range subscriptions {
		deliver := client.SubscribeTx(sub.Topic, func(ctx context.Context, tx *sql.Tx, msg outbox.Message) error {
			if msg.Topic == biz.OrderConfirmed {
				fact, err := biz.DecodeOrder(msg.Payload)
				if err != nil {
					logger.Warn("ignoring invalid order reporting fact")
					return nil
				}
				return store.RecordOrder(ctx, tx, fact)
			}
			fact, err := biz.DecodeRefund(msg.Payload)
			if err != nil {
				logger.Warn("ignoring invalid refund reporting fact")
				return nil
			}
			return store.RecordRefund(ctx, tx, fact)
		})
		mux.HandleFunc("POST "+sub.Route, pkgdapr.LoopbackOnly(pkgdapr.TopicHandler(deliver)))
	}
	parser := jwt.NewParser(jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(issuer), jwt.WithAudience(audience), jwt.WithExpirationRequired())
	mux.HandleFunc("GET /v1/reports/commerce", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || key == nil || issuer == "" || audience == "" {
			unauthorized(w)
			return
		}
		var c AdminClaims
		tok, err := parser.ParseWithClaims(raw, &c, key)
		if err != nil || !tok.Valid || strings.TrimSpace(c.Subject) == "" {
			unauthorized(w)
			return
		}
		if !slices.Contains(c.Realm.Roles, "reporting-admin") {
			http.Error(w, "reporting access required", http.StatusForbidden)
			return
		}
		today := time.Now().UTC().Truncate(24 * time.Hour)
		from, to := today.AddDate(0, 0, -29), today.AddDate(0, 0, 1)
		query := r.URL.Query()
		if query.Get("from") != "" || query.Get("to") != "" {
			start, startErr := time.Parse(time.DateOnly, query.Get("from"))
			end, endErr := time.Parse(time.DateOnly, query.Get("to"))
			if startErr != nil || endErr != nil || !end.After(start) || end.Sub(start) > 366*24*time.Hour {
				http.Error(w, "provide a valid from/to range of at most 366 days", http.StatusBadRequest)
				return
			}
			from, to = start, end
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		report, err := store.Commerce(ctx, from, to)
		if err != nil {
			http.Error(w, "report unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(report)
	})
	return mux
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	http.Error(w, "sign in required", http.StatusUnauthorized)
}
