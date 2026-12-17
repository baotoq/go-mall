package server_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	v1 "gomall/api/cart/v1"
	"gomall/app/cart/internal/biz"
	"gomall/app/cart/internal/conf"
	"gomall/app/cart/internal/server"
	"gomall/app/cart/internal/service"

	jwtv5 "github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

// Embed the unused methods so an unexpected write never silently succeeds.
type readOnlyCart struct{ biz.CartRepo }

func (readOnlyCart) FindOrCreateBySession(_ context.Context, sessionID string) (*biz.Cart, error) {
	return &biz.Cart{SessionID: sessionID}, nil
}

func TestCartAuth_AcrossTransports_requiresValidSubject(t *testing.T) {
	t.Parallel()
	// Arrange
	cfg := &conf.Server{Http: &conf.Server_HTTP{}, Grpc: &conf.Server_GRPC{}}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	keyfunc := func(*jwtv5.Token) (any, error) { return &key.PublicKey, nil }
	token := func(k *rsa.PrivateKey, sub string, expires time.Time) string {
		t.Helper()
		claims := jwtv5.MapClaims{"sub": sub}
		if !expires.IsZero() {
			claims["exp"] = jwtv5.NewNumericDate(expires)
		}
		signed, err := jwtv5.NewWithClaims(jwtv5.SigningMethodRS256, claims).SignedString(k)
		require.NoError(t, err)
		return "Bearer " + signed
	}
	svc := service.NewCartService(biz.NewCartUsecase(readOnlyCart{}))
	hs := server.NewHTTPServer(cfg, keyfunc, svc, slog.Default())
	gs := server.NewGRPCServer(cfg, keyfunc, svc, slog.Default())
	listener := bufconn.Listen(1024 * 1024)
	go func() { _ = gs.Serve(listener) }()
	t.Cleanup(gs.Server.Stop)
	conn, err := grpc.NewClient("passthrough:///cart-test", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	client := v1.NewCartServiceClient(conn)
	future := time.Now().Add(time.Hour)
	for _, tc := range []struct {
		name, auth string
		httpCode   int
		grpcCode   codes.Code
	}{
		{"no token", "", 401, codes.Unauthenticated},
		{"wrong signature", token(other, "shopper", future), 401, codes.Unauthenticated},
		{"expired", token(key, "shopper", time.Now().Add(-time.Hour)), 401, codes.Unauthenticated},
		{"no expiry", token(key, "shopper", time.Time{}), 401, codes.Unauthenticated},
		{"empty subject", token(key, "", future), 401, codes.Unauthenticated},
		{"valid", token(key, "shopper", future), 200, codes.OK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			req := httptest.NewRequest(http.MethodGet, "/v1/carts/session", nil)
			res := httptest.NewRecorder()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
				ctx = metadata.AppendToOutgoingContext(ctx, "authorization", tc.auth)
			}
			// Act
			hs.ServeHTTP(res, req)
			cart, err := client.GetCart(ctx, &v1.GetCartRequest{SessionId: "session"})
			// Assert
			assert.Equal(t, tc.httpCode, res.Code)
			assert.Equal(t, tc.grpcCode, status.Code(err))
			if tc.grpcCode == codes.OK {
				require.NotNil(t, cart)
				assert.Equal(t, "session", cart.SessionId)
			}
		})
	}
	t.Run("writes require authentication before payload validation", func(t *testing.T) {
		// Arrange
		req := httptest.NewRequest(http.MethodPost, "/v1/carts/session/items", bytes.NewBufferString("{}"))
		req.Header.Set("Content-Type", "application/protojson")
		res := httptest.NewRecorder()
		// Act
		hs.ServeHTTP(res, req)
		_, err := client.AddItem(context.Background(), &v1.AddItemRequest{SessionId: "session"})
		// Assert
		assert.Equal(t, http.StatusUnauthorized, res.Code)
		assert.Equal(t, codes.Unauthenticated, status.Code(err))
	})
}

func TestCartJWTKeyfunc_MissingConfiguration_failsClosed(t *testing.T) {
	t.Parallel()
	// Arrange
	cfg := &conf.Server{}
	// Act
	_, _, err := server.NewCartJWTKeyfunc(cfg)
	// Assert
	require.ErrorContains(t, err, "CART_KEYCLOAK_JWKS_URL")
}
