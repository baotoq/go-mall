//go:build wireinject
// +build wireinject

package main

import (
	"gomall/app/catalog/internal/biz"
	"gomall/app/catalog/internal/conf"
	"gomall/app/catalog/internal/data"
	"gomall/app/catalog/internal/server"
	"gomall/app/catalog/internal/service"
	"log/slog"

	dapr "github.com/dapr/go-sdk/client"
	"github.com/go-kratos/kratos/v3"
	"github.com/google/wire"
)

func wireApp(*conf.Server, *conf.Data, *slog.Logger, dapr.Client) (*kratos.App, func(), error) {
	panic(wire.Build(server.ProviderSet, data.ProviderSet, biz.ProviderSet, service.ProviderSet, newApp))
}
