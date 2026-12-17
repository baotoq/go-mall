//go:build integration

package service_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gomall/app/shipping/internal/biz"
	"gomall/app/shipping/internal/data"
	"gomall/app/shipping/internal/service"
	"gomall/pkg/outbox"
)

// TEST_DSN must point to a disposable, isolated PostgreSQL database.
func TestShipping_ConfirmedOrder_tracksExactlyOneSimulatedDelivery(t *testing.T) {
	// Arrange
	dsn := os.Getenv("TEST_DSN")
	require.NotEmpty(t, dsn, "provide a disposable PostgreSQL TEST_DSN")
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	cfg := outbox.DefaultConfig()
	cfg.ConsumerID = "shipping-v1"
	cfg.EnableRelay = false
	events, err := outbox.New(db, nil, cfg, slog.Default())
	require.NoError(t, err)
	store, err := data.New(context.Background(), db, events)
	require.NoError(t, err)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	keyfn := func(*jwt.Token) (any, error) { return &key.PublicKey, nil }
	token := func(owner, aud, role string) string {
		t.Helper()
		raw, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
			"sub": owner, "iss": "test", "aud": aud, "exp": time.Now().Add(time.Hour).Unix(), "realm_access": map[string]any{"roles": []string{role}},
		}).SignedString(key)
		require.NoError(t, err)
		return "Bearer " + raw
	}
	owner := token("alice", "shipping", "shopper")
	admin := token("operator", "shipping", "shipping-admin")
	app := service.New(store, events, keyfn, "test", "shipping", true)
	order := uuid.NewString()
	path := "/v1/shipments/by-order/" + order
	request := func(method, path, auth string, body []byte) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Authorization", auth)
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		return w
	}
	confirm := func(eventID string) *httptest.ResponseRecorder {
		t.Helper()
		envelope, err := json.Marshal(map[string]any{"id": eventID, "topic": biz.Confirmed, "data": map[string]any{"order_id": order, "user_id": "alice"}})
		require.NoError(t, err)
		return request(http.MethodPost, "/dapr/events/order/confirmed", "", envelope)
	}
	// Act: repeat the same inbox ID and a second confirmation for the same logical order.
	eventID := uuid.NewString()
	for _, id := range []string{eventID, eventID, uuid.NewString()} {
		require.JSONEq(t, `{"status":"SUCCESS"}`, confirm(id).Body.String())
	}
	// Assert
	assert.Equal(t, 401, request("GET", path, "", nil).Code)
	assert.Equal(t, 401, request("GET", path, token("alice", "unrelated", "shopper"), nil).Code)
	assert.Equal(t, 404, request("GET", path, token("bob", "shipping", "shopper"), nil).Code)
	read := request("GET", path, owner, nil)
	require.Equal(t, 200, read.Code)
	var parcel biz.Shipment
	require.NoError(t, json.Unmarshal(read.Body.Bytes(), &parcel))
	require.Len(t, parcel.Timeline, 1)
	assert.Equal(t, "SHIPPED", parcel.Status)
	assert.Equal(t, "DEMO-"+order, parcel.TrackingNumber)
	deliver := "/v1/shipments/" + parcel.ID.String() + "/simulate-delivery"
	assert.Equal(t, 403, request("POST", deliver, owner, nil).Code)
	// A failure to enqueue the event must roll back status AND timeline.
	_, err = db.Exec("ALTER TABLE outbox_messages ADD CONSTRAINT fail_delivery CHECK (topic <> 'shipment.delivered')")
	require.NoError(t, err)
	assert.Equal(t, 503, request("POST", deliver, admin, nil).Code)
	_, err = db.Exec("ALTER TABLE outbox_messages DROP CONSTRAINT fail_delivery")
	require.NoError(t, err)
	read = request("GET", path, owner, nil)
	require.NoError(t, json.Unmarshal(read.Body.Bytes(), &parcel))
	assert.Equal(t, "SHIPPED", parcel.Status)
	require.Len(t, parcel.Timeline, 1)
	for range 2 {
		require.Equal(t, 204, request("POST", deliver, admin, nil).Code)
	}
	read = request("GET", path, owner, nil)
	require.NoError(t, json.Unmarshal(read.Body.Bytes(), &parcel))
	require.Len(t, parcel.Timeline, 2)
	assert.Equal(t, "SHIPPED", parcel.Timeline[0].Status)
	assert.Equal(t, "DELIVERED", parcel.Timeline[1].Status)
	assert.Equal(t, "DELIVERED", parcel.Status)
	for _, topic := range []string{biz.Created, biz.Delivered} {
		var n int
		require.NoError(t, db.QueryRow("SELECT count(*) FROM outbox_messages WHERE topic=$1 AND payload::jsonb->>'order_id'=$2 AND payload::jsonb->>'user_id'='alice'", topic, order).Scan(&n))
		assert.Equal(t, 1, n)
	}
	app = service.New(store, events, keyfn, "test", "shipping", false)
	assert.Equal(t, 404, request("POST", deliver, admin, nil).Code)
}
