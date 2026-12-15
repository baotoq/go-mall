//go:build wireinject
// +build wireinject

package main

import (
	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/conf"
	"gomall/app/order/internal/data"
	"gomall/app/order/internal/server"
	"gomall/app/order/internal/service"
	"log/slog"

	dapr "github.com/dapr/go-sdk/client"
	"github.com/go-kratos/kratos/v3"
	"github.com/google/wire"
)

func wireApp(*conf.Server, *conf.Data, *conf.Saga, *slog.Logger, dapr.Client) (*kratos.App, func(), error) {
	panic(wire.Build(server.ProviderSet, data.ProviderSet, biz.ProviderSet, service.ProviderSet, newApp))
}
