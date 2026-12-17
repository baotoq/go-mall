package server

import (
	"log/slog"

	v1 "gomall/api/order/v1"
	"gomall/app/order/internal/conf"
	"gomall/app/order/internal/service"
	"gomall/pkg/adminauth"
	"gomall/pkg/observe"
	pkgserver "gomall/pkg/server"

	"github.com/go-kratos/kratos/v3/middleware/recovery"
	"github.com/go-kratos/kratos/v3/middleware/selector"
	"github.com/go-kratos/kratos/v3/transport/grpc"
	jwtv5 "github.com/golang-jwt/jwt/v5"
)

func NewGRPCServer(c *conf.Server, key jwtv5.Keyfunc, order *service.OrderService, logger *slog.Logger) *grpc.Server {
	var opts = []grpc.ServerOption{
		grpc.Middleware(
			observe.Server(logger),
			recovery.Recovery(),
			orderJWT(key),
			selector.Server(adminauth.Middleware(key, adminauth.Issuer(), "order-admin")).Prefix("/order.v1.AdminOrderService/").Build(),
			pkgserver.ProtoValidation(),
		),
	}
	if c.Grpc.Network != "" {
		opts = append(opts, grpc.Network(c.Grpc.Network))
	}
	if c.Grpc.Addr != "" {
		opts = append(opts, grpc.Address(c.Grpc.Addr))
	}
	if c.Grpc.Timeout != nil {
		opts = append(opts, grpc.Timeout(c.Grpc.Timeout.AsDuration()))
	}
	srv := grpc.NewServer(opts...)
	v1.RegisterOrderServiceServer(srv, order)
	v1.RegisterAdminOrderServiceServer(srv, order)
	return srv
}
