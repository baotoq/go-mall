//go:build integration

package service_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gomall/app/notification/internal/biz"
	"gomall/app/notification/internal/data"
	"gomall/app/notification/internal/service"
	"gomall/pkg/outbox"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

func database(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	pg, err := postgres.Run(ctx, "postgres:16-alpine", postgres.WithDatabase("notification_test"), postgres.WithUsername("test"), postgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(time.Minute)))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, testcontainers.TerminateContainer(pg)) })
	dsn, err := pg.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	return db
}

func TestNotification_CloudEvents_localizedIsolatedAndDeduplicated(t *testing.T) {
	// Arrange
	ctx := context.Background()
	db := database(t)
	cfg := outbox.DefaultConfig()
	cfg.ConsumerID = "notification"
	ob, err := outbox.New(db, nil, cfg, slog.Default())
	require.NoError(t, err)
	store, err := data.New(ctx, db, ob, nil)
	require.NoError(t, err)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	handler := service.New(store, ob, func(*jwt.Token) (any, error) { return &key.PublicKey, nil }, "issuer", "gomall-notification")
	emit := func(topic, msg string, payload any) {
		t.Helper()
		b, err := json.Marshal(map[string]any{"id": msg, "topic": topic, "data": payload})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/dapr/events/"+strings.ReplaceAll(topic, ".", "/"), bytes.NewReader(b))
		req.RemoteAddr = "127.0.0.1:1234"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.JSONEq(t, `{"status":"SUCCESS"}`, rec.Body.String(), topic)
	}
	list := func(subject string) []biz.Notice {
		t.Helper()
		claims := jwt.RegisteredClaims{Subject: subject, Audience: jwt.ClaimStrings{"gomall-notification"}, Issuer: "issuer", ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute))}
		token, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(key)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodGet, "/v1/notifications?user_id=alice", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		var body struct {
			Notifications []biz.Notice `json:"notifications"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		return body.Notifications
	}
	orderID := uuid.NewString()
	order := map[string]string{"user_id": "alice", "order_id": orderID}
	event := uuid.NewString()

	// Act
	emit("user.created", event, map[string]string{"user_id": "alice", "locale": "vi-VN"})
	emit("user.created", event, map[string]string{"user_id": "alice", "locale": "vi-VN"})
	emit("payment.failed", uuid.NewString(), map[string]string{"order_id": orderID})
	emit("order.created", uuid.NewString(), order)
	emit("order.confirmed", uuid.NewString(), order)
	emit("order.confirmed", uuid.NewString(), order)
	emit("shipment.created", uuid.NewString(), order)
	emit("order.shipped", uuid.NewString(), order)
	emit("payment.failed", uuid.NewString(), map[string]string{"order_id": orderID})
	notices := list("alice")

	// Assert
	require.Len(t, notices, 4)
	assert.Equal(t, "Đơn hàng đang được giao", notices[0].Title)
	assert.Equal(t, "Đơn hàng đã được xác nhận", notices[1].Title)
	assert.Equal(t, biz.Failed, notices[2].Topic)
	assert.Equal(t, biz.Welcome, notices[3].Topic)
	assert.Empty(t, list("bob"))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/notifications", nil))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	var local int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM notification_deliveries WHERE status='local'").Scan(&local))
	assert.Equal(t, 8, local)
}

func TestNotification_TransientFailure_reusesDeliveryIdentity(t *testing.T) {
	// Arrange
	ctx := context.Background()
	db := database(t)
	cfg := outbox.DefaultConfig()
	cfg.ConsumerID = "notification"
	ob, err := outbox.New(db, nil, cfg, slog.Default())
	require.NoError(t, err)
	store, err := data.New(ctx, db, ob, map[string]bool{"webhook": true})
	require.NoError(t, err)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	require.NoError(t, store.Receive(ctx, tx, outbox.Message{Topic: biz.Welcome, Payload: json.RawMessage(`{"user_id":"retry-user"}`)}))
	require.NoError(t, tx.Commit())
	var attempts []string
	fake := func(ctx context.Context, d biz.Delivery) error {
		attempts = append(attempts, d.ID)
		if len(attempts) == 1 {
			return errors.New("temporary")
		}
		return nil
	}

	// Act
	found, err := store.DeliverOne(ctx, fake)
	require.True(t, found)
	require.Error(t, err)
	_, err = db.ExecContext(ctx, "UPDATE notification_deliveries SET next_attempt=now() WHERE status='queued'")
	require.NoError(t, err)
	found, err = store.DeliverOne(ctx, fake)
	require.NoError(t, err)
	require.True(t, found)
	found, err = store.DeliverOne(ctx, fake)

	// Assert
	require.NoError(t, err)
	assert.False(t, found)
	require.Len(t, attempts, 2)
	assert.Equal(t, attempts[0], attempts[1])
}
