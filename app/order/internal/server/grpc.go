package server

import (
	"log/slog"

	v1 "gomall/api/order/v1"
	"gomall/app/order/internal/conf"
	"gomall/app/order/internal/service"
	pkgserver "gomall/pkg/server"

	"github.com/go-kratos/kratos/v3/middleware/recovery"
	"github.com/go-kratos/kratos/v3/transport/grpc"
	jwtv5 "github.com/golang-jwt/jwt/v5"
)

func NewGRPCServer(c *conf.Server, key jwtv5.Keyfunc, order *service.OrderService, logger *slog.Logger) *grpc.Server {
	var opts = []grpc.ServerOption{
		grpc.Middleware(
			recovery.Recovery(),
			orderJWT(key),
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
	return srv
}
