package server

import (
	v1 "gomall/api/cart/v1"
	"gomall/app/cart/internal/conf"
	"gomall/app/cart/internal/service"
	"gomall/pkg/observe"
	pkgserver "gomall/pkg/server"
	"log/slog"

	"github.com/go-kratos/kratos/v3/middleware/recovery"
	"github.com/go-kratos/kratos/v3/transport/http"
	jwtv5 "github.com/golang-jwt/jwt/v5"
)

func NewHTTPServer(c *conf.Server, key jwtv5.Keyfunc, cart *service.CartService, logger *slog.Logger) *http.Server {
	var opts = []http.ServerOption{
		http.Filter(pkgserver.CORSFilter),
		http.Middleware(
			observe.Server(logger),
			recovery.Recovery(),
			cartJWT(key),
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
	v1.RegisterCartServiceHTTPServer(srv, cart)
	srv.HandleFunc("/healthz", pkgserver.Healthz)
	return srv
}
