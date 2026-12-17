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
	"testing"
	"time"

	"gomall/app/reporting/internal/biz"
	"gomall/app/reporting/internal/data"
	"gomall/app/reporting/internal/service"
	"gomall/pkg/outbox"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

func openReportingTestDB(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	pg, err := postgres.Run(ctx, "postgres:16-alpine", postgres.WithDatabase("reporting_test"), postgres.WithUsername("test"), postgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(time.Minute)))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, testcontainers.TerminateContainer(pg)) })
	dsn, err := pg.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	return db
}

func TestReporting_ConfirmedCohort_FactsReplayAndAccess(t *testing.T) {
	// Arrange
	ctx := context.Background()
	db := openReportingTestDB(t)
	cfg := outbox.DefaultConfig()
	cfg.ConsumerID = "reporting"
	inbox, err := outbox.New(db, nil, cfg, slog.Default())
	require.NoError(t, err)
	store, err := data.New(ctx, db, inbox)
	require.NoError(t, err)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	handler := service.New(store, inbox, func(*jwt.Token) (any, error) { return &key.PublicKey, nil }, "test-issuer", "gomall-reporting", slog.Default())
	token := func(audience, role string) string {
		c := jwt.MapClaims{"iss": "test-issuer", "sub": "scenario", "aud": audience, "exp": time.Now().Add(time.Hour).Unix(), "realm_access": map[string]any{"roles": []string{role}}}
		tkn, err := jwt.NewWithClaims(jwt.SigningMethodRS256, c).SignedString(key)
		require.NoError(t, err)
		return tkn
	}
	call := func(path, bearer string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	deliver := func(topic, id string, data map[string]any) {
		t.Helper()
		route := "/dapr/events/order/confirmed"
		if topic == biz.PaymentRefunded {
			route = "/dapr/events/payment/refunded"
		}
		raw, err := json.Marshal(map[string]any{"id": id, "topic": topic, "data": data})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, route, bytes.NewReader(raw))
		req.RemoteAddr = "127.0.0.1:1234"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.JSONEq(t, `{"status":"SUCCESS"}`, rec.Body.String())
	}
	sku, a, b, c, end := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	order := func(id uuid.UUID, currency, when string, amount, quantity int) map[string]any {
		return map[string]any{"order_id": id, "currency": currency, "confirmed_at": when, "total_cents": amount, "items": []map[string]any{{"product_id": sku, "quantity": quantity}}, "user_id": "do-not-retain"}
	}
	refund := func(id, owner uuid.UUID, currency string, amount int) map[string]any {
		return map[string]any{"return_id": id, "order_id": owner, "currency": currency, "amount_cents": amount, "user_id": "do-not-retain", "refund_reference": "do-not-retain"}
	}
	refundA := refund(uuid.New(), a, "USD", 50)
	refundID := uuid.NewString()
	orderA := order(a, "USD", "2026-12-01T00:00:00Z", 500, 2)
	orderID := uuid.NewString()
	other := order(b, "USD", "2026-12-02T00:00:00Z", 803, 3)
	eur := order(c, "EUR", "2026-12-02T04:00:00+07:00", 900, 10)
	excluded := order(end, "USD", "2026-12-03T00:00:00Z", 5000, 100)
	secondPartial := refund(uuid.New(), a, "USD", 10)
	wrongCurrency := refund(uuid.New(), a, "EUR", 888)
	unrelated := refund(uuid.New(), uuid.New(), "EUR", 999)
	const path = "/v1/reports/commerce?from=2026-12-01&to=2026-12-03"
	admin := token("gomall-reporting", "reporting-admin")

	// Act: report auth, reordered refunds, exact duplicates and semantic duplicates.
	assert.Equal(t, http.StatusUnauthorized, call(path, "").Code)
	assert.Equal(t, http.StatusUnauthorized, call(path, token("some-app", "reporting-admin")).Code)
	assert.Equal(t, http.StatusForbidden, call(path, token("gomall-reporting", "customer")).Code)
	assert.Equal(t, http.StatusBadRequest, call("/v1/reports/commerce?from=2020-12-01&to=2026-12-01", admin).Code)
	for _, r := range []map[string]any{refundA, secondPartial, wrongCurrency, unrelated} {
		deliver(biz.PaymentRefunded, uuid.NewString(), r)
	}
	deliver(biz.PaymentRefunded, refundID, refundA)
	deliver(biz.PaymentRefunded, refundID, refundA)
	deliver(biz.OrderConfirmed, orderID, orderA)
	deliver(biz.OrderConfirmed, orderID, orderA)
	deliver(biz.OrderConfirmed, uuid.NewString(), orderA)
	for _, o := range []map[string]any{other, eur, excluded} {
		deliver(biz.OrderConfirmed, uuid.NewString(), o)
	}
	rec := call(path, admin)

	// Assert
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Header().Get("Cache-Control"), "no-store")
	var got biz.Report
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Len(t, got.Totals, 2)
	assert.Equal(t, biz.CurrencyTotals{Currency: "EUR", ConfirmedOrders: "1", OrdersWithRefund: "0", Gross: "900", Refunded: "0", Net: "900", AverageOrder: "900", RefundRate: "0.0000"}, got.Totals[0])
	assert.Equal(t, biz.CurrencyTotals{Currency: "USD", ConfirmedOrders: "2", OrdersWithRefund: "1", Gross: "1303", Refunded: "60", Net: "1243", AverageOrder: "652", RefundRate: "0.5000"}, got.Totals[1])
	assert.Equal(t, []biz.TopProduct{{Currency: "EUR", ProductID: sku, ConfirmedUnits: "10"}, {Currency: "USD", ProductID: sku, ConfirmedUnits: "5"}}, got.TopProducts)
	assert.Nil(t, got.Conversion)
	assert.NotEmpty(t, got.ConversionUnavailable)
	assert.NotContains(t, rec.Body.String(), "do-not-retain")

	// Act: rebuild this isolated projection in a different replay order.
	_, err = db.ExecContext(ctx, `TRUNCATE reporting_order_products,reporting_orders,reporting_refunds,inbox_states`)
	require.NoError(t, err)
	for _, o := range []map[string]any{excluded, orderA, eur, other} {
		deliver(biz.OrderConfirmed, uuid.NewString(), o)
	}
	for _, r := range []map[string]any{unrelated, secondPartial, wrongCurrency, refundA} {
		deliver(biz.PaymentRefunded, uuid.NewString(), r)
	}
	rebuilt := call(path, admin)

	// Assert
	require.Equal(t, http.StatusOK, rebuilt.Code)
	assert.JSONEq(t, rec.Body.String(), rebuilt.Body.String())
}
