package adminauth_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	jwt "github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"

	"gomall/pkg/adminauth"
)

func TestMiddleware_PrivilegedRoute_requiresSignedOperator(t *testing.T) {
	// Arrange
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	const issuer = "https://keycloak.fixture.invalid/realms/gomall"
	m := adminauth.Middleware(func(*jwt.Token) (any, error) { return &key.PublicKey, nil }, issuer, "catalog-admin")
	server := kratoshttp.NewServer(kratoshttp.Middleware(m))
	server.Route("/").POST("/products", func(ctx kratoshttp.Context) error {
		_, err := ctx.Middleware(func(context.Context, any) (any, error) {
			return nil, ctx.Result(http.StatusNoContent, nil)
		})(ctx, nil)
		return err
	})
	for _, tc := range []struct {
		name   string
		change func(jwt.MapClaims)
		status int
	}{
		{"operator", nil, http.StatusOK},
		{"shopper", func(c jwt.MapClaims) { delete(c, "realm_access") }, http.StatusForbidden},
		{"only base role", func(c jwt.MapClaims) { c["realm_access"] = map[string][]string{"roles": {"gomall-admin"}} }, http.StatusForbidden},
		{"unintended audience", func(c jwt.MapClaims) { c["aud"] = "gomall-wishlist" }, http.StatusUnauthorized},
		{"different issuer", func(c jwt.MapClaims) { c["iss"] = "https://other.fixture.invalid" }, http.StatusUnauthorized},
		{"expired", func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Hour).Unix() }, http.StatusUnauthorized},
		{"missing subject", func(c jwt.MapClaims) { delete(c, "sub") }, http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := jwt.MapClaims{"sub": "catalog-operator", "iss": issuer, "aud": "gomall-admin", "exp": time.Now().Add(time.Hour).Unix(), "realm_access": map[string][]string{"roles": {"gomall-admin", "catalog-admin"}}}
			if tc.change != nil {
				tc.change(c)
			}
			token, err := jwt.NewWithClaims(jwt.SigningMethodRS256, c).SignedString(key)
			require.NoError(t, err)
			r := httptest.NewRequest(http.MethodPost, "/products", nil)
			r.Header.Set("Authorization", "Bearer "+token)
			res := httptest.NewRecorder()
			// Act
			server.ServeHTTP(res, r)
			// Assert
			require.Equal(t, tc.status, res.Code, res.Body.String())
		})
	}
}
