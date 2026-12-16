package server

import (
	"log/slog"

	v1 "gomall/api/order/v1"
	"gomall/app/order/internal/conf"
	"gomall/app/order/internal/service"
	pkgdapr "gomall/pkg/dapr"
	pkgserver "gomall/pkg/server"

	"github.com/go-kratos/kratos/v3/middleware/recovery"
	"github.com/go-kratos/kratos/v3/transport/http"
	jwtv5 "github.com/golang-jwt/jwt/v5"
)

func NewHTTPServer(c *conf.Server, key jwtv5.Keyfunc, order *service.OrderService, sub *OrderSubscriber, logger *slog.Logger) *http.Server {
	var opts = []http.ServerOption{
		http.Middleware(
			recovery.Recovery(),
			orderJWT(key),
			pkgserver.ProtoValidation(),
		),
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
	v1.RegisterOrderServiceHTTPServer(srv, order)
	srv.HandleFunc("/healthz", pkgserver.Healthz)
	srv.HandleFunc("/dapr/subscribe", pkgdapr.LoopbackOnly(pkgdapr.SubscribeHandler(sub.Subscriptions())))
	sub.Register(srv)
	return srv
}
