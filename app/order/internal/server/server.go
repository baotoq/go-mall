package server

import "github.com/google/wire"

var ProviderSet = wire.NewSet(NewOrderJWTKeyfunc, NewGRPCServer, NewHTTPServer, NewOrderSubscriber, NewWorkflowWorker)
