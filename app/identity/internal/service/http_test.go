package service_test

import (
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"gomall/app/identity/internal/biz"
	"gomall/app/identity/internal/data"
	"gomall/app/identity/internal/service"
	"gomall/pkg/id"
	"gomall/pkg/outbox"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const issuer = "https://auth.example.test/realms/gomall"
const audience = "gomall-identity"

func handler(t *testing.T, accounts biz.Accounts) (http.Handler, func(string, string, string, time.Time) string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	sign := func(sub, iss, aud string, expires time.Time) string {
		c := jwt.RegisteredClaims{Subject: sub, Issuer: iss, Audience: jwt.ClaimStrings{aud}}
		if !expires.IsZero() {
			c.ExpiresAt = jwt.NewNumericDate(expires)
		}
		token, err := jwt.NewWithClaims(jwt.SigningMethodRS256, c).SignedString(key)
		require.NoError(t, err)
		return token
	}
	return service.New(accounts, func(*jwt.Token) (any, error) { return &key.PublicKey, nil }, issuer, audience), sign
}

func request(h http.Handler, token, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	result := httptest.NewRecorder()
	h.ServeHTTP(result, req)
	return result
}

func TestIdentity_InvalidCredentials_areRejected(t *testing.T) {
	h, sign := handler(t, nil)
	future := time.Now().Add(time.Hour)
	for name, token := range map[string]string{
		"anonymous":      "",
		"no subject":     sign("", issuer, audience, future),
		"wrong issuer":   sign("customer", "other", audience, future),
		"wrong audience": sign("customer", issuer, "other", future),
		"expired":        sign("customer", issuer, audience, time.Now().Add(-time.Hour)),
		"no expiry":      sign("customer", issuer, audience, time.Time{}),
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			path := "/v1/me/addresses"
			// Act
			response := request(h, token, "GET", path, "")
			// Assert
			assert.Equal(t, http.StatusUnauthorized, response.Code)
			assert.Contains(t, response.Header().Get("Cache-Control"), "no-store")
		})
	}
	assert.Equal(t, http.StatusOK, request(h, "", "GET", "/healthz", "").Code)
}

func TestIdentity_UnexpectedBody_isRejected(t *testing.T) {
	h, sign := handler(t, nil)
	for _, body := range []string{
		`{"displayName":"Example","user_id":"different"}`,
		`{"displayName":"Example"}{}`, `{"locale":"en"}`,
	} {
		// Arrange
		token := sign("customer", issuer, audience, time.Now().Add(time.Hour))
		// Act
		res := request(h, token, "PUT", "/v1/me", body)
		// Assert
		assert.Equal(t, http.StatusBadRequest, res.Code)
	}
}

func TestIdentity_Accounts_areIsolatedAndTransactional(t *testing.T) {
	// Arrange: run against a disposable local database, never a service database.
	dsn := os.Getenv("IDENTITY_TEST_DSN")
	if dsn == "" {
		t.Skip("requires IDENTITY_TEST_DSN pointing to a disposable PostgreSQL database")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	cfg := outbox.DefaultConfig()
	cfg.EnableRelay = false
	events, err := outbox.New(db, nil, cfg, slog.Default())
	require.NoError(t, err)
	store, err := data.New(t.Context(), db, events)
	require.NoError(t, err)
	_, err = data.New(t.Context(), db, events)
	require.NoError(t, err, "migration should be repeatable")
	h, sign := handler(t, store)
	subject := id.NewString()
	first := sign(subject, issuer, audience, time.Now().Add(time.Hour))
	second := sign(id.NewString(), issuer, audience, time.Now().Add(time.Hour))
	const addresses = "/v1/me/addresses"
	const profile = `{"displayName":"Sample User","locale":"vi-VN","displayCurrency":"VND"}`
	const input = `{"recipient":"Sample User","line1":"Sample Street","city":"Example City","country":"vn"}`
	call := func(token, method, path, body string, status int) string {
		t.Helper()
		res := request(h, token, method, path, body)
		require.Equal(t, status, res.Code, res.Body.String())
		return res.Body.String()
	}

	// Act: two simultaneous first writes must provision a single commerce user.
	responses := make(chan int, 2)
	for range 2 {
		go func() { responses <- request(h, first, "PUT", "/v1/me", profile).Code }()
	}
	for range 2 {
		require.Equal(t, 200, <-responses)
	}
	assert.JSONEq(t, profile, call(first, "GET", "/v1/me", "", 200))
	call(first, "PUT", "/v1/me", `{"displayName":"Sample User","locale":"vi-VN","displayCurrency":"ZZZ"}`, 400)
	assert.JSONEq(t, profile, call(first, "GET", "/v1/me", "", 200))
	assert.JSONEq(t, `{"displayName":"","locale":"en"}`, call(second, "GET", "/v1/me", "", 200))
	var saved biz.Address
	require.NoError(t, json.Unmarshal([]byte(call(first, "POST", addresses, input, 201)), &saved))
	path := addresses + "/" + saved.ID.String()
	assert.Equal(t, "VN", saved.Country)
	call(second, "PUT", path, input, 404)
	call(second, "DELETE", path, "", 404)
	assert.JSONEq(t, `{"addresses":[]}`, call(second, "GET", addresses, "", 200))
	assert.Contains(t, call(first, "GET", addresses, "", 200), saved.ID.String())
	updated := strings.Replace(input, "Example City", "Second City", 1)
	call(first, "PUT", path, updated, 200)
	call(first, "PUT", path, updated, 200)
	assert.Contains(t, call(first, "GET", addresses, "", 200), "Second City")
	call(first, "DELETE", path, "", 204)
	assert.JSONEq(t, `{"addresses":[]}`, call(first, "GET", addresses, "", 200))

	// Assert: one user and exactly three address events, with no profile or address text.
	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM outbox_messages WHERE topic='user.created'
        AND payload::jsonb=jsonb_build_object('user_id',$1::text,'locale','vi-VN')`, subject).Scan(&count))
	assert.Equal(t, 1, count)
	for _, change := range []string{"created", "updated", "deleted"} {
		require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM outbox_messages WHERE topic='address.changed'
            AND payload::jsonb=jsonb_build_object('address_id',$1::text,'user_id',$2::text,'change',$3::text)`, saved.ID.String(), subject, change).Scan(&count))
		assert.Equal(t, 1, count, change)
	}
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM outbox_messages WHERE payload::jsonb->>'user_id'=$1`, subject).Scan(&count))
	assert.Equal(t, 4, count)

	// Arrange a failure only for this fixture's address outbox inserts.
	failSubject := id.NewString()
	constraint := "deny_address_" + strings.ReplaceAll(failSubject, "-", "")
	_, err = db.Exec(fmt.Sprintf(`ALTER TABLE outbox_messages ADD CONSTRAINT %s CHECK
        (topic <> 'address.changed' OR payload::jsonb->>'user_id' <> '%s')`, constraint, failSubject))
	require.NoError(t, err)
	defer func() { _, _ = db.Exec("ALTER TABLE outbox_messages DROP CONSTRAINT " + constraint) }()
	// Act
	failToken := sign(failSubject, issuer, audience, time.Now().Add(time.Hour))
	call(failToken, "POST", addresses, input, 500)
	// Assert: the new user, address and user.created event all roll back.
	require.NoError(t, db.QueryRow(`SELECT
        (SELECT COUNT(*) FROM identity_users WHERE subject=$1)+
        (SELECT COUNT(*) FROM identity_addresses WHERE user_id=$1)+
        (SELECT COUNT(*) FROM outbox_messages WHERE payload::jsonb->>'user_id'=$1)`, failSubject).Scan(&count))
	assert.Zero(t, count)
}
