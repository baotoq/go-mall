package main

import (
	"context"
	"errors"
	"fmt"
	"gomall/pkg/bootstrap"
	"gomall/pkg/observe"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gomall/app/gateway/internal/gateway"

	"github.com/MicahParks/keyfunc/v3"
	"golang.org/x/time/rate"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("gateway service failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	logger := bootstrap.NewLogger("gateway", "gateway", "")
	stopObserve, err := observe.Start("gateway", logger)
	if err != nil {
		return err
	}
	defer stopObserve()

	env := func(key, value string) string {
		if s := os.Getenv(key); s != "" {
			return s
		}
		return value
	}
	port, err := strconv.Atoi(env("GOMALL_HTTP_PORT", "8017"))
	if err != nil || port < 1 || port > 65535 {
		return errors.New("invalid GOMALL_HTTP_PORT")
	}
	origin, err := gateway.LocalOrigin(env("GATEWAY_KEYCLOAK_ORIGIN", "http://127.0.0.1:8080"))
	if err != nil {
		return fmt.Errorf("GATEWAY_KEYCLOAK_ORIGIN: %w", err)
	}
	issuer := env("GATEWAY_KEYCLOAK_ISSUER", strings.TrimSuffix(env("KEYCLOAK_INTERNAL_URL", origin.String()), "/")+"/realms/gomall")
	jwks := origin.String() + "/realms/gomall/protocol/openid-connect/certs"
	allowFirstFailure := false
	keys, err := keyfunc.NewDefaultOverrideCtx(ctx, []string{jwks}, keyfunc.Override{
		Client: &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: time.Second}).DialContext},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		HTTPTimeout: 3 * time.Second, RateLimitWaitMax: time.Second, RefreshUnknownKID: rate.NewLimiter(rate.Every(30*time.Second), 1),
		NoErrorReturnFirstHTTPReq: &allowFirstFailure,
	})
	if err != nil {
		return fmt.Errorf("could not load the local Keycloak verification keys: %w", err)
	}
	listen := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	origins := map[string]string{
		"catalog":        env("GATEWAY_CATALOG_ORIGIN", "http://127.0.0.1:8001"),
		"cart":           env("GATEWAY_CART_ORIGIN", "http://127.0.0.1:8002"),
		"orders":         env("GATEWAY_ORDER_ORIGIN", "http://127.0.0.1:8004"),
		"identity":       env("GATEWAY_IDENTITY_ORIGIN", "http://127.0.0.1:8005"),
		"shipping":       env("GATEWAY_SHIPPING_ORIGIN", "http://127.0.0.1:8007"),
		"reviews":        env("GATEWAY_REVIEWS_ORIGIN", "http://127.0.0.1:8013"),
		"wishlist":       env("GATEWAY_WISHLIST_ORIGIN", "http://127.0.0.1:8014"),
		"recommendation": env("GATEWAY_RECOMMENDATION_ORIGIN", "http://127.0.0.1:8015"),
		"returns":        env("GATEWAY_RETURNS_ORIGIN", "http://127.0.0.1:8016"),
	}
	for key, raw := range origins {
		u, err := gateway.LocalOrigin(raw)
		if err != nil {
			return fmt.Errorf("invalid %s origin: %w", key, err)
		}
		if u.Port() == strconv.Itoa(port) {
			return errors.New("gateway and backend must not share a port")
		}
	}
	handler, err := gateway.New(gateway.Config{Origins: origins, Issuer: issuer, VerifyKey: keys.Keyfunc})
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: listen, Handler: observe.HTTP(logger, "gateway.http", handler), MaxHeaderBytes: 16 << 10, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 12 * time.Second, IdleTimeout: 30 * time.Second}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	slog.Info("gateway listening locally", "address", listen)
	select {
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	case err = <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
