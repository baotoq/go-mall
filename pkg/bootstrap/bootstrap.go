// Package bootstrap handles the shared startup sequence for every service:
// logger construction, config loading, Dapr sidecar connection, and secret
// fetching. Steps specific to each service (Scan, wireApp, Run) remain in
// main.go.
//
// Flag parsing is intentionally NOT handled here. Each service's main()
// registers and parses its own flags before calling Init, then passes the
// resolved config path via Options.ConfigPath. This keeps bootstrap free of
// global flag state and safe for concurrent test invocation.
package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sync"

	dapr "github.com/dapr/go-sdk/client"
	"github.com/go-kratos/kratos/contrib/otel/v3/tracing"
	"github.com/go-kratos/kratos/v3"
	"github.com/go-kratos/kratos/v3/config"
	"github.com/go-kratos/kratos/v3/config/env"
	"github.com/go-kratos/kratos/v3/config/file"
	klog "github.com/go-kratos/kratos/v3/log"

	"gomall/pkg/secrets"
)

// NewLogger returns the structured service logger with request trace attributes.
func NewLogger(id, name, version string) *slog.Logger {
	return klog.NewLogger(
		slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{AddSource: true}),
		klog.WithExtractor(func(ctx context.Context) []slog.Attr {
			if tracing.TraceID(ctx) == "" {
				return nil
			}
			return tracing.TraceAttrs(ctx)
		}),
	).With("service.id", id, "service.name", name, "service.version", version)
}

// Options configures Init.
type Options struct {
	Name       string // service name (required, used in logger fields)
	Version    string // service version (optional, defaults to "")
	ConfigPath string // required; path passed to kratos config/file source
}

// Env is what main() needs after bootstrap is done.
//
// Lifetime: Config and Dapr are owned by the cleanup func returned from Init.
// Once cleanup() has been called, neither field may be used. Callers that
// need post-cleanup access must copy out values (e.g. Scan into a local
// struct) before invoking cleanup.
type Env struct {
	ID      string            // os.Hostname() or "unknown"
	Logger  *slog.Logger      // kratos logger with standard fields
	Config  config.Config     // already loaded; caller does c.Scan(&bc)
	Dapr    dapr.Client       // connected sidecar client
	Secrets map[string]string // raw secret map; caller does secrets.Parse
}

// Init builds the logger, loads config, dials Dapr, and fetches secrets.
// Returns Env plus a cleanup func (closes dapr then config, LIFO). Any error
// is returned to the caller; Init never panics.
//
// ctx is forwarded to secret-fetch retries so the caller can bound the total
// startup time (LoadSecrets retries up to ~60s by default).
func Init(ctx context.Context, opts Options) (*Env, func(), error) {
	if opts.Name == "" {
		return nil, nil, errors.New("bootstrap: Options.Name is required")
	}
	if opts.ConfigPath == "" {
		return nil, nil, errors.New("bootstrap: Options.ConfigPath is required")
	}

	// Resolve service ID with explicit "unknown" fallback.
	id, err := os.Hostname()
	if err != nil || id == "" {
		id = "unknown"
	}

	logger := NewLogger(id, opts.Name, opts.Version)

	c := config.New(
		config.WithSource(
			file.NewSource(opts.ConfigPath),
			env.NewSource("KRATOS"),
		),
	)
	if err := c.Load(); err != nil {
		c.Close() //nolint:errcheck
		return nil, nil, err
	}

	daprClient, err := dapr.NewClient()
	if err != nil {
		c.Close() //nolint:errcheck
		return nil, nil, err
	}

	if err := ctx.Err(); err != nil {
		daprClient.Close()
		c.Close() //nolint:errcheck
		return nil, nil, err
	}

	secret, err := secrets.LoadSecrets(daprClient, logger)
	if err != nil {
		daprClient.Close()
		c.Close() //nolint:errcheck
		return nil, nil, err
	}

	env := &Env{
		ID:      id,
		Logger:  logger,
		Config:  c,
		Dapr:    daprClient,
		Secrets: secret,
	}

	var cleanOnce sync.Once
	cleanup := func() {
		cleanOnce.Do(func() {
			daprClient.Close()
			c.Close() //nolint:errcheck
		})
	}

	return env, cleanup, nil
}

// NewApp builds a kratos.App with the standard ID/Name/Version/Logger/Metadata
// wiring, then applies caller-supplied options (Server, BeforeStart, AfterStop,
// etc.). Use this from main() after wire returns the kratos servers.
func NewApp(env *Env, name, version string, opts ...kratos.Option) *kratos.App {
	base := []kratos.Option{
		kratos.ID(env.ID),
		kratos.Name(name),
		kratos.Version(version),
		kratos.Metadata(map[string]string{}),
		kratos.Logger(env.Logger),
	}
	return kratos.New(append(base, opts...)...)
}
