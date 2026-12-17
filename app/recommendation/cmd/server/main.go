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
	"syscall"
	"time"

	"gomall/app/recommendation/internal/data"
	"gomall/app/recommendation/internal/service"
	"gomall/pkg/outbox"
	"gomall/pkg/secrets"
	"gomall/pkg/server"

	dapr "github.com/dapr/go-sdk/client"
)

func main() {
	dir := flag.String("conf", "./app/recommendation/configs", "configuration directory")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *dir); err != nil {
		slog.Error("recommendation service failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, dir string) error {
	logger := bootstrap.NewLogger("recommendation", "recommendation", "")
	stopObserve, err := observe.Start("recommendation", logger)
	if err != nil {
		return err
	}
	defer stopObserve()
	var cfg struct{ Address string }
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, &cfg) != nil || cfg.Address == "" {
		return errors.New("invalid recommendation config")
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
	sec := secrets.Parse(values, "RECOMMENDATION_DATABASE_CONNECTION_STRING")
	if sec.DatabaseConnectionString == "" {
		return errors.New("recommendation requires database connection")
	}
	db, err := sql.Open("postgres", sec.DatabaseConnectionString)
	if err != nil {
		return err
	}
	defer db.Close()
	settings := outbox.DefaultConfig()
	settings.ConsumerID = "recommendation"
	settings.EnableRelay = false // projection is inbound only
	ob, err := outbox.New(db, client, settings, slog.Default())
	if err != nil {
		return err
	}
	migration, cancel := context.WithTimeout(ctx, 30*time.Second)
	repo, err := data.New(migration, db, ob)
	cancel()
	if err != nil {
		return err
	}
	observe.AddCollector("outbox", ob.WriteMetrics)
	httpSrv := &http.Server{Addr: server.ListenAddress(cfg.Address, "GOMALL_HTTP_PORT"), Handler: observe.HTTP(logger, "recommendation.http", service.New(repo, ob, slog.Default())), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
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
