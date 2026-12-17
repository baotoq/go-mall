package server

import (
	"log/slog"

	v1 "gomall/api/order/v1"
	"gomall/app/order/internal/conf"
	"gomall/app/order/internal/service"
	"gomall/pkg/adminauth"
	pkgdapr "gomall/pkg/dapr"
	"gomall/pkg/observe"
	pkgserver "gomall/pkg/server"

	"github.com/go-kratos/kratos/v3/middleware/recovery"
	"github.com/go-kratos/kratos/v3/middleware/selector"
	"github.com/go-kratos/kratos/v3/transport/http"
	jwtv5 "github.com/golang-jwt/jwt/v5"
)

func NewHTTPServer(c *conf.Server, key jwtv5.Keyfunc, order *service.OrderService, sub *OrderSubscriber, logger *slog.Logger) *http.Server {
	var opts = []http.ServerOption{
		http.Middleware(
			observe.Server(logger),
			recovery.Recovery(),
			orderJWT(key),
			selector.Server(adminauth.Middleware(key, adminauth.Issuer(), "order-admin")).Prefix("/order.v1.AdminOrderService/").Build(),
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
	v1.RegisterAdminOrderServiceHTTPServer(srv, order)
	srv.HandleFunc("/healthz", pkgserver.Healthz)
	srv.HandleFunc("/metrics", pkgdapr.LoopbackOnly(sub.inbox.Metrics))
	srv.HandleFunc("/dapr/subscribe", pkgdapr.LoopbackOnly(pkgdapr.SubscribeHandler(sub.Subscriptions())))
	sub.Register(srv)
	observe.AddCollector("saga", sagaCollector(order))
	observe.AddCollector("outbox", sub.inbox.WriteMetrics)
	return srv
}
