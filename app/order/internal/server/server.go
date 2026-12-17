package server

import "github.com/google/wire"

var ProviderSet = wire.NewSet(NewManualOrderExpiry, NewOrderJWTKeyfunc, NewGRPCServer, NewHTTPServer, NewOrderSubscriber, NewWorkflowWorker)
