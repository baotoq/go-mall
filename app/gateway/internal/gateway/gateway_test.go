package gateway_test

import (
	"crypto/rand"
	"crypto/rsa"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gomall/app/gateway/internal/gateway"
)

const (
	ordered = "550e8400-e29b-41d4-a716-446655440000"
	issuer  = "http://127.0.0.1:8080/realms/gomall"
)

type fixture struct {
	cfg   gateway.Config
	token string
}

func setup(t *testing.T, backend http.HandlerFunc) fixture {
	t.Helper()
	service := httptest.NewServer(backend)
	t.Cleanup(service.Close)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	claims := jwt.RegisteredClaims{Subject: "buyer", Audience: jwt.ClaimStrings{gateway.Audience}, Issuer: issuer, ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}
	raw, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(key)
	require.NoError(t, err)
	return fixture{cfg: gateway.Config{Origins: map[string]string{"catalog": service.URL, "orders": service.URL, "returns": service.URL}, Issuer: issuer, VerifyKey: func(*jwt.Token) (any, error) { return &key.PublicKey, nil }}, token: raw}
}
func jsonReply(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, body)
}

func TestGateway_OrderCheckout_propagatesOnlyVerifiedAuth(t *testing.T) {
	// Arrange
	var seen atomic.Int32
	auth := make(chan string, 2)
	f := setup(t, func(w http.ResponseWriter, r *http.Request) {
		seen.Add(1)
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/v1/orders/checkout", r.URL.Path)
		assert.Equal(t, "vi", r.Header.Get("Accept-Language"))
		auth <- r.Header.Get("Authorization")
		for _, h := range []string{"Cookie", "X-User-Id", "X-Role", "Forwarded", "X-Forwarded-For", "Dapr-Api-Token", "X-Original-URL", "Connection", "X-Custom-Hop"} {
			assert.Empty(t, r.Header.Get(h))
		}
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.JSONEq(t, `{"items":[]}`, string(body))
		w.Header().Set("Set-Cookie", "private=hide")
		w.Header().Set("X-Powered-By", "backend")
		jsonReply(w, `{"checkoutId":"pending"}`)
	})
	h, err := gateway.New(f.cfg)
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodPost, "/v1/orders/checkout", strings.NewReader(`{"items":[]}`))
	r.Header.Set("Authorization", "Bearer "+f.token)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept-Language", "vi-VN,en;q=0.8")
	for _, hdr := range []string{"Cookie", "X-User-Id", "X-Role", "Forwarded", "X-Forwarded-For", "Dapr-Api-Token", "X-Original-URL", "X-Custom-Hop"} {
		r.Header.Set(hdr, "caller-set")
	}
	r.Header.Set("Connection", "X-Custom-Hop")
	r.Host = "caller.invalid"
	w := httptest.NewRecorder()
	// Act
	h.ServeHTTP(w, r)
	// Assert
	require.Equal(t, 200, w.Code, w.Body.String())
	assert.JSONEq(t, `{"checkoutId":"pending"}`, w.Body.String())
	assert.EqualValues(t, 1, seen.Load())
	assert.Equal(t, "Bearer "+f.token, <-auth)
	assert.Empty(t, w.Header().Get("Set-Cookie"))
	assert.Empty(t, w.Header().Get("X-Powered-By"))
	assert.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
}

func TestGateway_PrivateMalformedOrWrongMethod_neverCallsUpstream(t *testing.T) {
	// Arrange
	var seen atomic.Int32
	f := setup(t, func(w http.ResponseWriter, r *http.Request) { seen.Add(1) })
	h, err := gateway.New(f.cfg)
	require.NoError(t, err)
	for _, tc := range []struct {
		method, path string
		code         int
	}{
		{"GET", "/dapr/subscribe", 404}, {"GET", "/metrics", 404}, {"POST", "/webhooks/stripe", 404},
		{"POST", "/v1/admin/seed", 404}, {"POST", "/v1/orders/" + ordered + "/status", 404}, {"POST", "/v1/returns/" + ordered + "/approve", 404},
		{"GET", "/v1/payments", 404}, {"GET", "/v1/moderation/reviews", 404}, {"GET", "/v1/products/../admin/seed", 404},
		{"GET", "/v1/products%2f..%2fmetrics", 404}, {"GET", "/v1/products//" + ordered, 404}, {"GET", "/v1/products/" + ordered + "/", 404},
		{"GET", "http://some.invalid/v1/products", 404}, {"DELETE", "/v1/products/" + ordered, 404}, {"GET", "/v1/products?url=https%3A%2F%2Fsome.invalid", 400},
		{"GET", "/v1/products?page=1&page=2", 400}, {"GET", "/v2/products", 404},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			// Act
			r := httptest.NewRequest(tc.method, tc.path, nil)
			r.Header.Set("Authorization", "Bearer "+f.token)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			// Assert
			assert.Equal(t, tc.code, w.Code, w.Body.String())
		})
	}
	assert.Zero(t, seen.Load())
}

func TestGateway_PublicLocaleRateBudget_stripsIdentityAndThrottles(t *testing.T) {
	// Arrange
	var seen atomic.Int32
	f := setup(t, func(w http.ResponseWriter, r *http.Request) {
		seen.Add(1)
		assert.Empty(t, r.Header.Get("Authorization"))
		assert.Equal(t, "en", r.Header.Get("Accept-Language"))
		assert.Equal(t, "cà phê", r.URL.Query().Get("q"))
		jsonReply(w, `{"products":[]}`)
	})
	f.cfg.Burst = 1
	f.cfg.PerSecond = 0.001
	h, err := gateway.New(f.cfg)
	require.NoError(t, err)
	request := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/v1/search?q=c%C3%A0+ph%C3%AA", nil)
		r.Header.Set("Authorization", "Bearer "+f.token)
		r.Header.Set("Accept-Language", "de-DE")
		r.Header.Set("X-Forwarded-For", "arbitrary")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	// Act
	first, second := request(), request()
	// Assert
	assert.Equal(t, 200, first.Code, first.Body.String())
	assert.Equal(t, 429, second.Code, second.Body.String())
	assert.NotEmpty(t, second.Header().Get("Retry-After"))
	assert.EqualValues(t, 1, seen.Load())
}

func TestGateway_AuthFailureAndBodyLimit_preventForwarding(t *testing.T) {
	// Arrange
	var seen atomic.Int32
	f := setup(t, func(w http.ResponseWriter, r *http.Request) { seen.Add(1) })
	f.cfg.MaxBodyBytes = 16
	h, err := gateway.New(f.cfg)
	require.NoError(t, err)
	for _, tc := range []struct {
		auth, body, ctype string
		code              int
	}{
		{"", "{}", "application/json", 401}, {"nonjwt", "{}", "application/json", 401},
		{f.token, `{"extra":"abcdefghijklmnopqrstuvwxyz"}`, "application/json", 413},
		{f.token, `{}`, "text/plain", 415}, {f.token, `{"bad":`, "application/json", 400},
	} {
		// Act
		r := httptest.NewRequest("POST", "/v1/orders/checkout", strings.NewReader(tc.body))
		r.ContentLength = -1
		if tc.auth != "" {
			r.Header.Set("Authorization", "Bearer "+tc.auth)
		}
		r.Header.Set("Content-Type", tc.ctype)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		// Assert
		assert.Equal(t, tc.code, w.Code, w.Body.String())
	}
	assert.Zero(t, seen.Load())
}

func TestGateway_FixedLocalOrigins_rejectsRemoteAndRedirects(t *testing.T) {
	// Arrange
	var leak atomic.Int32
	unrelated := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leak.Add(1) }))
	t.Cleanup(unrelated.Close)
	f := setup(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, unrelated.URL, http.StatusFound) })
	t.Setenv("HTTP_PROXY", unrelated.URL)
	// Act and assert
	for _, dst := range []string{"https://127.0.0.1:8001", "http://localhost:8001", "http://example.net:8001", "http://127.0.0.1:8001/v1", "http://127.0.0.1:8001?x=1", "http://user:secret@127.0.0.1:8001", "http://127.0.0.1:0"} {
		_, err := gateway.LocalOrigin(dst)
		assert.Error(t, err)
	}
	h, err := gateway.New(f.cfg)
	require.NoError(t, err)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/v1/products", nil))
	assert.Equal(t, 502, w.Code)
	assert.Empty(t, w.Header().Get("Location"))
	assert.Zero(t, leak.Load())
}

func TestGateway_SlowBackend_returnsBoundedTimeout(t *testing.T) {
	// Arrange
	f := setup(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
		}
	})
	f.cfg.Timeout = 25 * time.Millisecond
	h, err := gateway.New(f.cfg)
	require.NoError(t, err)
	// Act
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/v1/products", nil))
	// Assert
	assert.Equal(t, 504, w.Code)
	assert.Contains(t, w.Body.String(), "UPSTREAM_TIMEOUT")
}

func TestGateway_UnauthorizedAudienceAndExpiry_rejectsToken(t *testing.T) {
	// Arrange
	f := setup(t, func(w http.ResponseWriter, r *http.Request) { t.Error("invalid token reached backend") })
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	f.cfg.VerifyKey = func(*jwt.Token) (any, error) { return &key.PublicKey, nil }
	h, err := gateway.New(f.cfg)
	require.NoError(t, err)
	for _, claims := range []jwt.RegisteredClaims{
		{Issuer: issuer, Subject: "buyer", Audience: jwt.ClaimStrings{"gomall-reviews"}, ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
		{Issuer: issuer, Subject: "buyer", Audience: jwt.ClaimStrings{gateway.Audience}, ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Hour))},
		{Issuer: issuer, Subject: "buyer", Audience: jwt.ClaimStrings{gateway.Audience}},
	} {
		raw, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(key)
		require.NoError(t, err)
		// Act
		r := httptest.NewRequest("GET", "/v1/orders/"+ordered, nil)
		r.Header.Set("Authorization", "Bearer "+raw)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		// Assert
		assert.Equal(t, 401, w.Code)
	}
}
