package server

import "github.com/google/wire"

var ProviderSet = wire.NewSet(NewCartJWTKeyfunc, NewGRPCServer, NewHTTPServer)
