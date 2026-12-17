package server

import (
	v1 "gomall/api/payment/v1"
	"gomall/app/payment/internal/conf"
	"gomall/app/payment/internal/service"
	pkgdapr "gomall/pkg/dapr"
	"gomall/pkg/observe"
	pkgserver "gomall/pkg/server"
	"log/slog"

	"github.com/MicahParks/keyfunc/v3"
	kratosJWT "github.com/go-kratos/kratos/contrib/middleware/jwt/v3"
	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/middleware/recovery"
	"github.com/go-kratos/kratos/v3/transport/http"
	jwtv5 "github.com/golang-jwt/jwt/v5"
)

func NewHTTPServer(c *conf.Server, auth *conf.Auth, payment *service.PaymentService, sub *PaymentSubscriber, logger *slog.Logger) *http.Server {
	mw := []middleware.Middleware{observe.Server(logger), recovery.Recovery()}
	if auth.JwksURL != "" {
		jwks, err := keyfunc.NewDefault([]string{auth.JwksURL})
		if err != nil {
			panic(err)
		}
		mw = append(mw, kratosJWT.Server(jwks.Keyfunc, kratosJWT.WithSigningMethod(jwtv5.SigningMethodRS256)))
	}
	var opts = []http.ServerOption{
		http.Middleware(mw...),
	}
	if c.Http.Network != "" {
		opts = append(opts, http.Network(c.Http.Network))
	}
	if c.Http.Addr != "" {
		opts = append(opts, http.Address(c.Http.Addr))
	}
	if c.Http.Timeout != nil {
		opts = append(opts, http.Timeout(c.Http.Timeout.AsDuration()))
	}
	srv := http.NewServer(opts...)
	v1.RegisterPaymentServiceHTTPServer(srv, payment)
	srv.HandleFunc("/healthz", pkgserver.Healthz)
	srv.HandleFunc("/metrics", pkgdapr.LoopbackOnly(sub.inbox.Metrics))
	srv.HandleFunc("/dapr/subscribe", pkgdapr.LoopbackOnly(pkgdapr.SubscribeHandler(sub.Subscriptions())))
	sub.Register(srv)
	observe.AddCollector("outbox", sub.inbox.WriteMetrics)
	if sub.uc.GatewayEnabled() {
		srv.HandleFunc("/webhooks/stripe", observe.HTTP(logger, "payment.stripe_webhook", StripeWebhook(sub.uc)))
	}
	return srv
}
