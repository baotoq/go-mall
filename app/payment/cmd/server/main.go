package main

import (
	"flag"
	"log/slog"
	"os"

	"gomall/app/payment/internal/conf"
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

func newApp(logger *slog.Logger, gs *grpc.Server, hs *http.Server, ob *outbox.Client) *kratos.App {
	return kratos.New(
		kratos.ID(id),
		kratos.Name(Name),
		kratos.Version(Version),
		kratos.Metadata(map[string]string{}),
		kratos.Logger(logger),
		kratos.Server(gs, hs),
		kratos.BeforeStart(ob.Start),
		kratos.AfterStop(ob.Stop),
	)
}

func main() {
	flag.Parse()
	logger := bootstrap.NewLogger(id, Name, Version)
	klog.SetDefault(logger)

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
	secret, err := secrets.LoadSecrets(daprClient, logger)
	if err != nil {
		panic(err)
	}

	var bc conf.Bootstrap
	if err := c.Scan(&bc); err != nil {
		panic(err)
	}

	bc.Server.Http.Addr = pkgserver.ListenAddress(bc.Server.Http.Addr, "GOMALL_HTTP_PORT")
	bc.Server.Grpc.Addr = pkgserver.ListenAddress(bc.Server.Grpc.Addr, "GOMALL_GRPC_PORT")

	sec := secrets.Parse(secret, "PAYMENT_DATABASE_CONNECTION_STRING")
	bc.Data.Database.Source = sec.DatabaseConnectionString
	auth := &conf.Auth{}
	if sec.KeycloakJWKSURL != "" {
		auth.JwksURL = sec.KeycloakJWKSURL
	}
	if sec.PaymentInternalToken != "" {
		auth.InternalToken = sec.PaymentInternalToken
	}

	app, cleanup, err := wireApp(bc.Server, bc.Data, auth, logger, daprClient)
	if err != nil {
		panic(err)
	}
	defer cleanup()

	if err := app.Run(); err != nil {
		panic(err)
	}
}
