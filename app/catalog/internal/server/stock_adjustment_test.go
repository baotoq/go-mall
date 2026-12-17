package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gomall/app/catalog/internal/biz"
	"gomall/pkg/adminauth"

	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStockAdjustmentRoute_RequiresSignedCatalogOperator(t *testing.T) {
	// Arrange
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	signer := func(*jwt.Token) (any, error) { return &key.PublicKey, nil }
	srv := kratoshttp.NewServer(kratoshttp.Middleware(adminauth.Middleware(signer, "fixture", "catalog-admin")))
	product, operation := uuid.New(), uuid.New()
	count := 0
	registerStockAdjustment(srv, func(_ context.Context, supplied uuid.UUID, input biz.StockAdjustment) (biz.StockAdjustmentResult, error) {
		count++
		assert.Equal(t, product, supplied)
		assert.Equal(t, operation, input.OperationID)
		assert.EqualValues(t, -2, input.Delta)
		return biz.StockAdjustmentResult{OperationID: operation, Stock: 5}, nil
	})
	path := "/v1/admin/products/" + product.String() + "/stock-adjustments"
	call := func(roles []string, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		if roles != nil {
			token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": "fixture", "aud": "gomall-admin", "sub": "admin", "exp": time.Now().Add(time.Minute).Unix(), "realm_access": map[string]any{"roles": roles}})
			raw, err := token.SignedString(key)
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer "+raw)
		}
		res := httptest.NewRecorder()
		srv.ServeHTTP(res, req)
		return res
	}
	body, err := json.Marshal(biz.StockAdjustment{OperationID: operation, Delta: -2})
	require.NoError(t, err)

	// Act/Assert
	assert.Equal(t, http.StatusUnauthorized, call(nil, string(body)).Code)
	assert.Equal(t, http.StatusForbidden, call([]string{"gomall-admin"}, string(body)).Code)
	assert.Equal(t, http.StatusForbidden, call([]string{"catalog-admin"}, string(body)).Code)
	assert.Equal(t, http.StatusBadRequest, call([]string{"gomall-admin", "catalog-admin"}, `{"absolute":5}`).Code)
	result := call([]string{"gomall-admin", "catalog-admin"}, string(body))
	assert.Equal(t, http.StatusOK, result.Code, result.Body.String())
	assert.Contains(t, result.Body.String(), `"stock":5`)
	assert.Equal(t, 1, count)
}
