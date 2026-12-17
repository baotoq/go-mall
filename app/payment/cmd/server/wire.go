//go:build wireinject
// +build wireinject

package main

import (
	"gomall/app/payment/internal/biz"
	"gomall/app/payment/internal/conf"
	"gomall/app/payment/internal/data"
	"gomall/app/payment/internal/server"
	"gomall/app/payment/internal/service"
	"log/slog"

	dapr "github.com/dapr/go-sdk/client"
	"github.com/go-kratos/kratos/v3"
	"github.com/google/wire"
)

func wireApp(*conf.Server, *conf.Data, *conf.Auth, *slog.Logger, dapr.Client, biz.Provider) (*kratos.App, func(), error) {
	panic(wire.Build(server.ProviderSet, data.ProviderSet, biz.ProviderSet, service.ProviderSet, newApp))
}
