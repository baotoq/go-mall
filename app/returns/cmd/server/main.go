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

	"gomall/app/returns/internal/data"
	"gomall/app/returns/internal/service"
	"gomall/pkg/orderread"
	"gomall/pkg/outbox"
	"gomall/pkg/secrets"
	"gomall/pkg/server"

	"github.com/MicahParks/keyfunc/v3"
	dapr "github.com/dapr/go-sdk/client"
)

func main() {
	dir := flag.String("conf", "./app/returns/configs", "directory containing config.json")
	flag.Parse()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, *dir); err != nil {
		slog.Error("returns startup or service failure", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, dir string) error {
	logger := bootstrap.NewLogger("returns", "returns", "")
	stopObserve, err := observe.Start("returns", logger)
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
		return errors.New("invalid returns config")
	}
	client, err := dapr.NewClient()
	if err != nil {
		return err
	}
	defer client.Close()
	secret, err := secrets.LoadSecrets(client, slog.Default(), secrets.WithMaxAttempts(12))
	if err != nil {
		return err
	}
	sec := secrets.Parse(secret, "RETURNS_DATABASE_CONNECTION_STRING")
	jwks := secret["RETURNS_KEYCLOAK_JWKS_URL"]
	if jwks == "" {
		jwks = sec.KeycloakJWKSURL
	}
	issuer := os.Getenv("RETURNS_KEYCLOAK_ISSUER")
	if base := os.Getenv("KEYCLOAK_INTERNAL_URL"); issuer == "" && base != "" {
		issuer = strings.TrimSuffix(base, "/") + "/realms/gomall"
	}
	if sec.DatabaseConnectionString == "" || jwks == "" || issuer == "" {
		return errors.New("returns requires database, Keycloak issuer and JWKS")
	}
	allowFailedInit := false
	keys, err := keyfunc.NewDefaultOverrideCtx(ctx, []string{jwks}, keyfunc.Override{
		HTTPTimeout: 5 * time.Second, RateLimitWaitMax: time.Second, NoErrorReturnFirstHTTPReq: &allowFailedInit,
	})
	if err != nil {
		return err
	}
	db, err := sql.Open("postgres", sec.DatabaseConnectionString)
	if err != nil {
		return err
	}
	defer db.Close()
	settings := outbox.DefaultConfig()
	settings.ConsumerID = "returns-v1"
	settings.EnableRelay = os.Getenv("OUTBOX_RELAY_ENABLED") != "false"
	events, err := outbox.New(db, client, settings, slog.Default())
	if err != nil {
		return err
	}
	migrateCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	store, err := data.New(migrateCtx, db, events)
	cancel()
	if err != nil {
		return err
	}
	orders, closeOrders, err := orderread.New(os.Getenv("ORDER_GRPC_ADDR"))
	if err != nil {
		return err
	}
	defer closeOrders()
	if err = events.Start(ctx); err != nil {
		return err
	}
	defer func() {
		shutdown, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_ = events.Stop(shutdown)
	}()
	observe.AddCollector("outbox", events.WriteMetrics)
	srv := &http.Server{
		Addr:              server.ListenAddress(cfg.Address, "GOMALL_HTTP_PORT"),
		Handler:           observe.HTTP(logger, "returns.http", service.New(store, orders, events, keys.Keyfunc, issuer, cfg.Audience)),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second,
	}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	select {
	case <-ctx.Done():
		shutdown, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		return srv.Shutdown(shutdown)
	case err = <-done:
		return err
	}
}
