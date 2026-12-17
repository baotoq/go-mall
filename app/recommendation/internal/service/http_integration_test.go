//go:build integration

package service_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gomall/app/recommendation/internal/data"
	"gomall/app/recommendation/internal/service"
	"gomall/pkg/outbox"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

func openProjectionDB(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	pg, err := postgres.Run(ctx, "postgres:16-alpine", postgres.WithDatabase("recs_test"), postgres.WithUsername("test"), postgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(time.Minute)))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, testcontainers.TerminateContainer(pg)) })
	dsn, err := pg.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	db.SetMaxOpenConns(16)
	t.Cleanup(func() { db.Close() })
	return db
}

func TestRecommendations_ConfirmedBaskets_rankUniqueOrdersWithoutCustomerData(t *testing.T) {
	// Arrange
	db := openProjectionDB(t)
	ctx := context.Background()
	cfg := outbox.DefaultConfig()
	cfg.ConsumerID = "recommendation"
	inbox, err := outbox.New(db, nil, cfg, slog.Default())
	require.NoError(t, err)
	repo, err := data.New(ctx, db, inbox)
	require.NoError(t, err)
	handler := service.New(repo, inbox, slog.Default())
	a, b, c, d := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	deliver := func(order, event uuid.UUID, skus ...uuid.UUID) string {
		data := make([]map[string]any, 0, len(skus))
		for _, id := range skus {
			data = append(data, map[string]any{"product_id": id, "quantity": 10})
		}
		envelope := map[string]any{"id": event, "topic": "order.confirmed", "data": map[string]any{"order_id": order, "user_id": "private-buyer", "items": data}}
		body, _ := json.Marshal(envelope)
		req := httptest.NewRequest(http.MethodPost, "/dapr/events/order/confirmed", bytes.NewReader(body))
		req.RemoteAddr = "127.0.0.1:1234"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Body.String()
	}
	list := func(sku uuid.UUID) []uuid.UUID {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/recommendations/"+sku.String(), nil))
		require.Equal(t, http.StatusOK, rec.Code)
		var got struct {
			IDs []uuid.UUID `json:"product_ids"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		assert.NotContains(t, rec.Body.String(), "purchase")
		assert.NotContains(t, rec.Body.String(), "private-buyer")
		return got.IDs
	}

	// Act
	order, event := uuid.New(), uuid.New()
	require.JSONEq(t, `{"status":"SUCCESS"}`, deliver(order, event, a, b, b))
	require.JSONEq(t, `{"status":"SUCCESS"}`, deliver(order, event, a, b, b))
	require.JSONEq(t, `{"status":"SUCCESS"}`, deliver(order, uuid.New(), a, b, b))

	// Assert
	assert.Empty(t, list(a), "replays do not meet two-order support threshold")

	// Act
	start := make(chan struct{})
	done := make(chan string, 4)
	for _, id := range []uuid.UUID{b, b, c, c} {
		go func() { <-start; done <- deliver(uuid.New(), uuid.New(), a, id) }()
	}
	close(start)
	for range 4 {
		require.JSONEq(t, `{"status":"SUCCESS"}`, <-done)
	}
	require.JSONEq(t, `{"status":"SUCCESS"}`, deliver(uuid.New(), uuid.New(), a, d))
	require.JSONEq(t, `{"status":"SUCCESS"}`, deliver(uuid.New(), uuid.New(), a))

	// Assert
	assert.Equal(t, []uuid.UUID{b, c}, list(a))
	assert.Equal(t, []uuid.UUID{a}, list(b))
	assert.Empty(t, list(d))
	var retained string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT string_agg(row::text,'') FROM recommendation_orders row").Scan(&retained))
	assert.NotContains(t, retained, "private-buyer")
	assert.NotContains(t, retained, order.String())
}
