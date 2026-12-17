package server

import (
	v1 "gomall/api/payment/v1"
	"gomall/app/payment/internal/conf"
	"gomall/app/payment/internal/service"
	"gomall/pkg/observe"
	"log/slog"

	"github.com/MicahParks/keyfunc/v3"
	kratosJWT "github.com/go-kratos/kratos/contrib/middleware/jwt/v3"
	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/middleware/recovery"
	"github.com/go-kratos/kratos/v3/transport/grpc"
	jwtv5 "github.com/golang-jwt/jwt/v5"
)

func NewGRPCServer(c *conf.Server, auth *conf.Auth, payment *service.PaymentService, logger *slog.Logger) *grpc.Server {
	mw := []middleware.Middleware{observe.Server(logger), recovery.Recovery()}
	if auth.JwksURL != "" {
		jwks, err := keyfunc.NewDefault([]string{auth.JwksURL})
		if err != nil {
			panic(err)
		}
		mw = append(mw, kratosJWT.Server(jwks.Keyfunc, kratosJWT.WithSigningMethod(jwtv5.SigningMethodRS256)))
	}
	var opts = []grpc.ServerOption{
		grpc.Middleware(mw...),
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
	v1.RegisterPaymentServiceServer(srv, payment)
	return srv
}
