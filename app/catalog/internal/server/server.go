package server

import (
	"github.com/google/wire"
	"gomall/app/catalog/internal/search"
)

var ProviderSet = wire.NewSet(search.Provide, NewGRPCServer, NewHTTPServer, NewStockSubscriberWithCache)
