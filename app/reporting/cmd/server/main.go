package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"gomall/pkg/bootstrap"
	"gomall/pkg/observe"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"gomall/app/reporting/internal/data"
	"gomall/app/reporting/internal/service"
	"gomall/pkg/outbox"
	"gomall/pkg/secrets"
	"gomall/pkg/server"

	"github.com/MicahParks/keyfunc/v3"
	dapr "github.com/dapr/go-sdk/client"
)

func main() {
	dir := flag.String("conf", "./app/reporting/configs", "configuration directory")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *dir); err != nil {
		slog.Error("reporting service failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, dir string) error {
	logger := bootstrap.NewLogger("reporting", "reporting", "")
	stopObserve, err := observe.Start("reporting", logger)
	if err != nil {
		return err
	}
	defer stopObserve()

	var cfg struct{ Address, Audience string }
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, &cfg) != nil || cfg.Address == "" || cfg.Audience == "" {
		return errors.New("invalid reporting config")
	}
	client, err := dapr.NewClient()
	if err != nil {
		return err
	}
	defer client.Close()
	values, err := secrets.LoadSecrets(client, slog.Default(), secrets.WithMaxAttempts(12))
	if err != nil {
		return err
	}
	sec := secrets.Parse(values, "REPORTING_DATABASE_CONNECTION_STRING")
	jwks := values["REPORTING_KEYCLOAK_JWKS_URL"]
	if jwks == "" {
		jwks = sec.KeycloakJWKSURL
	}
	issuer := os.Getenv("REPORTING_KEYCLOAK_ISSUER")
	if base := os.Getenv("KEYCLOAK_INTERNAL_URL"); issuer == "" && base != "" {
		issuer = strings.TrimSuffix(base, "/") + "/realms/gomall"
	}
	if sec.DatabaseConnectionString == "" || issuer == "" || jwks == "" {
		return errors.New("reporting requires database, Keycloak issuer and JWKS")
	}
	allowFailure := false
	keys, err := keyfunc.NewDefaultOverrideCtx(ctx, []string{jwks}, keyfunc.Override{HTTPTimeout: 5 * time.Second, NoErrorReturnFirstHTTPReq: &allowFailure})
	if err != nil {
		return err
	}
	db, err := sql.Open("postgres", sec.DatabaseConnectionString)
	if err != nil {
		return err
	}
	defer db.Close()
	settings := outbox.DefaultConfig()
	settings.ConsumerID = "reporting"
	settings.EnableRelay = false // no outgoing event delivery
	ob, err := outbox.New(db, client, settings, slog.Default())
	if err != nil {
		return err
	}
	migration, cancel := context.WithTimeout(ctx, 30*time.Second)
	store, err := data.New(migration, db, ob)
	cancel()
	if err != nil {
		return err
	}
	observe.AddCollector("outbox", ob.WriteMetrics)
	httpSrv := &http.Server{Addr: server.ListenAddress(cfg.Address, "GOMALL_HTTP_PORT"), Handler: observe.HTTP(logger, "reporting.http", service.New(store, ob, keys.Keyfunc, issuer, cfg.Audience, logger)), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	results := make(chan error, 1)
	go func() { results <- httpSrv.ListenAndServe() }()
	select {
	case err := <-results:
		return err
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return httpSrv.Shutdown(drain)
	}
}
