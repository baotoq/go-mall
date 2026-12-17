//go:build integration

package service_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	v1 "gomall/api/order/v1"
	"gomall/app/reviews/internal/biz"
	"gomall/app/reviews/internal/data"
	"gomall/app/reviews/internal/service"
	"gomall/pkg/orderread"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var sku = uuid.MustParse("833ce108-db2f-48b5-8c92-cbc6a4cd454d")
var purchased = map[string]string{
	"alice": "70997da6-3170-43ce-8a52-bef8d1d966d2",
	"bob":   "d151bd7a-0648-42e5-872a-e80062673689",
	"carol": "f3aa6195-a462-43e6-8abf-5c3c8283f38b",
}

type fixtures struct{}

func (fixtures) Get(_ context.Context, id uuid.UUID, subject, token string) (*v1.Order, error) {
	if token == "" || id.String() != purchased[subject] {
		return nil, orderread.ErrNotFound
	}
	return &v1.Order{Id: id.String(), UserId: subject, Status: v1.OrderStatus_DELIVERED, Items: []*v1.OrderItem{{ProductId: sku.String(), Quantity: 1}}}, nil
}

func TestReviews_ManualModeration_approvedOnlyRollup(t *testing.T) {
	// Arrange
	dsn := os.Getenv("TEST_DSN")
	require.NotEmpty(t, dsn, "use disposable PostgreSQL TEST_DSN")
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	repo, err := data.New(context.Background(), db)
	require.NoError(t, err)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	keyfn := func(*jwt.Token) (any, error) { return &key.PublicKey, nil }
	auth := func(subject, role string) string {
		t.Helper()
		raw, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
			"sub": subject, "iss": "test", "aud": "gomall-reviews", "exp": time.Now().Add(time.Hour).Unix(), "realm_access": map[string]any{"roles": []string{role}},
		}).SignedString(key)
		require.NoError(t, err)
		return "Bearer " + raw
	}
	app := service.New(biz.New(repo, fixtures{}), keyfn, "test", "gomall-reviews")
	call := func(method, path, authorization string, payload any) *httptest.ResponseRecorder {
		t.Helper()
		b, err := json.Marshal(payload)
		require.NoError(t, err)
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		req.Header.Set("Authorization", authorization)
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		return w
	}
	url := "/v1/products/" + sku.String() + "/reviews"
	const queue = "/v1/moderation/reviews"
	const role = "review-moderator"
	admin := auth("moderator", role)
	buyer := auth("alice", "shopper")
	// Act
	assert.Equal(t, 401, call("POST", url, "", nil).Code)
	assert.Equal(t, 403, call("GET", queue, buyer, nil).Code)
	assert.Equal(t, 400, call("POST", url, buyer, map[string]any{"author": "other"}).Code)
	assert.Equal(t, 403, call("POST", url, buyer, map[string]any{"orderId": purchased["bob"], "rating": 5, "comment": "Wrong buyer"}).Code)
	for _, sample := range []struct {
		name              string
		rating            int
		comment, decision string
	}{
		{"alice", 5, "Good for a paper filter.", "approved"},
		{"bob", 1, "Not for publication.", "rejected"},
		{"carol", 4, "Small enough to pack.", "approved"},
	} {
		input := map[string]any{"orderId": purchased[sample.name], "rating": sample.rating, "comment": sample.comment}
		session := auth(sample.name, "shopper")
		require.Equal(t, 202, call("POST", url, session, input).Code)
		assert.Equal(t, 409, call("POST", url, session, input).Code)
		assert.NotContains(t, call("GET", url, "", nil).Body.String(), sample.comment)
		var pending []biz.Review
		require.NoError(t, json.Unmarshal(call("GET", queue, admin, nil).Body.Bytes(), &pending))
		require.Len(t, pending, 1)
		endpoint := queue + "/" + pending[0].ID.String()
		decision := map[string]string{"decision": sample.decision}
		assert.Equal(t, 403, call("POST", endpoint, session, decision).Code)
		assert.Equal(t, 404, call("POST", endpoint, auth(sample.name, role), decision).Code)
		require.Equal(t, 204, call("POST", endpoint, admin, decision).Code)
		assert.Equal(t, 404, call("POST", endpoint, admin, decision).Code)
	}
	// Assert
	response := call("GET", url, "", nil)
	require.Equal(t, 200, response.Code)
	var summary biz.Summary
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &summary))
	assert.Equal(t, 2, summary.Count)
	assert.Equal(t, 4.5, summary.Average)
	assert.Len(t, summary.Reviews, 2)
	assert.NotContains(t, response.Body.String(), "Not for publication.")
	assert.NotContains(t, response.Body.String(), "alice")
	assert.NotContains(t, response.Body.String(), purchased["alice"])
}
