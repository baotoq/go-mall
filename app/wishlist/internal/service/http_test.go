package service_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gomall/app/wishlist/internal/biz"
	"gomall/app/wishlist/internal/service"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type memory struct {
	saved map[string]map[uuid.UUID]bool
}

func (m *memory) List(_ context.Context, sub string, _ int64) ([]biz.Entry, error) {
	out := make([]biz.Entry, 0)
	for id := range m.saved[sub] {
		out = append(out, biz.Entry{ProductID: id})
	}
	return out, nil
}
func (m *memory) Contains(_ context.Context, sub string, id uuid.UUID) (bool, error) {
	return m.saved[sub][id], nil
}
func (m *memory) Put(_ context.Context, sub string, id uuid.UUID) error {
	if m.saved[sub] == nil {
		m.saved[sub] = make(map[uuid.UUID]bool)
	}
	m.saved[sub][id] = true
	return nil
}
func (m *memory) Remove(_ context.Context, sub string, id uuid.UUID) error {
	delete(m.saved[sub], id)
	return nil
}

func TestWishlist_OwnerAndFreshSignIn_sameListAndPrivate(t *testing.T) {
	// Arrange
	repo := &memory{saved: map[string]map[uuid.UUID]bool{}}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	h := service.New(repo, func(*jwt.Token) (any, error) { return &key.PublicKey, nil }, "fixture-issuer", "fixture-audience")
	id := uuid.NewString()
	token := func(sub, aud string) string {
		claims := jwt.RegisteredClaims{Subject: sub, Audience: jwt.ClaimStrings{aud}, Issuer: "fixture-issuer", IssuedAt: jwt.NewNumericDate(time.Now()), ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)), ID: uuid.NewString()}
		raw, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(key)
		require.NoError(t, err)
		return raw
	}
	call := func(method, path, bearer string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	a, b := token("alice", "fixture-audience"), token("bob", "fixture-audience")
	item := "/v1/wishlist/" + id

	// Act
	assert.Equal(t, http.StatusNoContent, call(http.MethodPut, item, a).Code)
	assert.Equal(t, http.StatusNoContent, call(http.MethodPut, item, a).Code)
	assert.Equal(t, http.StatusNoContent, call(http.MethodDelete, item, b).Code)
	reload := call(http.MethodGet, "/v1/wishlist", token("alice", "fixture-audience"))
	others := call(http.MethodGet, "/v1/wishlist?user_id=alice", b)

	// Assert
	require.Equal(t, http.StatusOK, reload.Code)
	assert.Contains(t, reload.Header().Get("Cache-Control"), "no-store")
	assert.Contains(t, reload.Body.String(), id)
	assert.Equal(t, http.StatusOK, others.Code)
	assert.NotContains(t, others.Body.String(), id)
	assert.Equal(t, http.StatusUnauthorized, call(http.MethodGet, item, "").Code)
	assert.Equal(t, http.StatusUnauthorized, call(http.MethodGet, item, token("alice", "wrong-aud")).Code)
	assert.Equal(t, http.StatusBadRequest, call(http.MethodPut, "/v1/wishlist/bad", a).Code)
	assert.Equal(t, http.StatusNoContent, call(http.MethodDelete, item, a).Code)
	assert.JSONEq(t, `{"saved":false}`, call(http.MethodGet, item, a).Body.String())
}
