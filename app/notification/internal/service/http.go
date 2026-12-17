package service

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"gomall/app/notification/internal/biz"
	"gomall/app/notification/internal/data"
	pkgdapr "gomall/pkg/dapr"
	"gomall/pkg/outbox"
	"gomall/pkg/server"

	"github.com/golang-jwt/jwt/v5"
)

func New(store *data.Store, ob *outbox.Client, key jwt.Keyfunc, issuer, audience string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", server.Healthz)
	mux.HandleFunc("GET /metrics", pkgdapr.LoopbackOnly(ob.Metrics))
	var subs []pkgdapr.Subscription
	for _, topic := range []string{biz.Welcome, biz.Created, biz.Confirmed, biz.Shipped, "shipment.created", biz.Failed} {
		route := "/dapr/events/" + strings.ReplaceAll(topic, ".", "/")
		subs = append(subs, pkgdapr.Subscription{PubsubName: "pubsub", Topic: topic, Route: route})
		mux.HandleFunc("POST "+route, pkgdapr.LoopbackOnly(pkgdapr.TopicHandler(ob.SubscribeTx(topic, store.Receive))))
	}
	mux.HandleFunc("GET /dapr/subscribe", pkgdapr.LoopbackOnly(pkgdapr.SubscribeHandler(subs)))

	parser := jwt.NewParser(jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(issuer), jwt.WithAudience(audience), jwt.WithExpirationRequired())
	mux.HandleFunc("GET /v1/notifications", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || key == nil || issuer == "" || audience == "" {
			unauthorized(w)
			return
		}
		var claims jwt.RegisteredClaims
		token, err := parser.ParseWithClaims(raw, &claims, key)
		if err != nil || !token.Valid || strings.TrimSpace(claims.Subject) == "" || len(claims.Subject) > 128 {
			unauthorized(w)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		notices, err := store.List(ctx, claims.Subject)
		if err != nil {
			http.Error(w, "notifications unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"notifications": notices})
	})
	return mux
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	http.Error(w, "sign in required", http.StatusUnauthorized)
}
