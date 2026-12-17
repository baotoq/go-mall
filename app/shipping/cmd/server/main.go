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

	"gomall/app/shipping/internal/data"
	"gomall/app/shipping/internal/service"
	"gomall/pkg/outbox"
	"gomall/pkg/secrets"
	"gomall/pkg/server"

	"github.com/MicahParks/keyfunc/v3"
	dapr "github.com/dapr/go-sdk/client"
)

func main() {
	dir := flag.String("conf", "./app/shipping/configs", "directory containing config.json")
	flag.Parse()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, *dir); err != nil {
		slog.Error("shipping startup or service failure", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, dir string) error {
	logger := bootstrap.NewLogger("shipping", "shipping", "")
	stopObserve, err := observe.Start("shipping", logger)
	if err != nil {
		return err
	}
	defer stopObserve()
	var cfg struct{ Address, Audience, Carrier string }
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, &cfg) != nil || cfg.Address == "" || cfg.Audience == "" || cfg.Carrier != "simulated" {
		return errors.New("invalid shipping config")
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
	sec := secrets.Parse(secret, "SHIPPING_DATABASE_CONNECTION_STRING")
	jwks := secret["SHIPPING_KEYCLOAK_JWKS_URL"]
	if jwks == "" {
		jwks = sec.KeycloakJWKSURL
	}
	issuer := os.Getenv("SHIPPING_KEYCLOAK_ISSUER")
	if base := os.Getenv("KEYCLOAK_INTERNAL_URL"); issuer == "" && base != "" {
		issuer = strings.TrimSuffix(base, "/") + "/realms/gomall"
	}
	if sec.DatabaseConnectionString == "" || jwks == "" || issuer == "" {
		return errors.New("shipping requires database, Keycloak issuer and JWKS")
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
	settings.ConsumerID = "shipping-v1"
	settings.EnableRelay = os.Getenv("OUTBOX_RELAY_ENABLED") != "false"
	events, err := outbox.New(db, client, settings, slog.Default())
	if err != nil {
		return err
	}
	migrateCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	shipments, err := data.New(migrateCtx, db, events)
	cancel()
	if err != nil {
		return err
	}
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
		Handler:           observe.HTTP(logger, "shipping.http", service.New(shipments, events, keys.Keyfunc, issuer, cfg.Audience, os.Getenv("SHIPPING_ENABLE_SIMULATOR") == "true")),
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
