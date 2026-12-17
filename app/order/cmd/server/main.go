package main

import (
	"flag"
	"gomall/pkg/observe"
	"log/slog"
	"os"

	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/conf"
	"gomall/app/order/internal/server"
	"gomall/pkg/bootstrap"
	"gomall/pkg/outbox"
	"gomall/pkg/secrets"
	pkgserver "gomall/pkg/server"

	dapr "github.com/dapr/go-sdk/client"
	"github.com/go-kratos/kratos/v3"
	"github.com/go-kratos/kratos/v3/config"
	"github.com/go-kratos/kratos/v3/config/env"
	"github.com/go-kratos/kratos/v3/config/file"
	klog "github.com/go-kratos/kratos/v3/log"
	"github.com/go-kratos/kratos/v3/transport"
	"github.com/go-kratos/kratos/v3/transport/grpc"
	"github.com/go-kratos/kratos/v3/transport/http"

	_ "go.uber.org/automaxprocs"
)

// go build -ldflags "-X main.Version=x.y.z"
var (
	Name    string
	Version string

	flagconf string
	id, _    = os.Hostname()
)

func init() {
	flag.StringVar(&flagconf, "conf", "../../configs", "config path, eg: -conf config.yaml")
}

func newApp(logger *slog.Logger, gs *grpc.Server, hs *http.Server, ob *outbox.Client, ww *server.WorkflowWorker, ps *biz.PurgeService, rs *biz.ReconciliationService, clients *biz.WorkflowClients, expiry *server.ManualOrderExpiry) *kratos.App {
	servers := []transport.Server{hs, gs, ww, expiry}
	if clients.Temporal == nil {
		servers = append(servers, ps)
	}
	return kratos.New(
		kratos.ID(id),
		kratos.Name(Name),
		kratos.Version(Version),
		kratos.Metadata(map[string]string{}),
		kratos.Logger(logger),
		kratos.Server(append(servers, rs)...),
		kratos.BeforeStart(ob.Start),
		kratos.AfterStop(ob.Stop),
	)
}

func main() {
	flag.Parse()
	logger := bootstrap.NewLogger(id, Name, Version)
	klog.SetDefault(logger)
	stopObserve, err := observe.Start("order", logger)
	if err != nil {
		panic(err)
	}
	defer stopObserve()

	c := config.New(
		config.WithSource(
			file.NewSource(flagconf),
			env.NewSource("KRATOS"),
		),
	)
	defer c.Close()

	if err := c.Load(); err != nil {
		panic(err)
	}

	daprClient, err := dapr.NewClient()
	if err != nil {
		panic(err)
	}
	defer daprClient.Close()
	secret, err := secrets.LoadSecrets(daprClient, logger, secrets.WithMaxAttempts(12))
	if err != nil {
		panic(err)
	}

	var bc conf.Bootstrap
	if err := c.Scan(&bc); err != nil {
		panic(err)
	}

	bc.Server.Http.Addr = pkgserver.ListenAddress(bc.Server.Http.Addr, "GOMALL_HTTP_PORT")
	bc.Server.Grpc.Addr = pkgserver.ListenAddress(bc.Server.Grpc.Addr, "GOMALL_GRPC_PORT")

	sec := secrets.Parse(secret, "ORDER_DATABASE_CONNECTION_STRING")
	bc.Data.Database.Source = sec.DatabaseConnectionString
	bc.Server.Auth = &conf.Server_Auth{JwksUrl: secret["ORDER_KEYCLOAK_JWKS_URL"]}
	if bc.Server.Auth.JwksUrl == "" {
		bc.Server.Auth.JwksUrl = sec.KeycloakJWKSURL
	}
	if bc.Data.Workflow == nil {
		bc.Data.Workflow = &conf.Data_Workflow{}
	}
	bc.Data.Workflow.WorkflowstoreConnectionString = sec.WorkflowstoreConnectionString

	app, cleanup, err := wireApp(bc.Server, bc.Data, bc.Saga, logger, daprClient)
	if err != nil {
		panic(err)
	}
	defer cleanup()

	if err := app.Run(); err != nil {
		panic(err)
	}
}
