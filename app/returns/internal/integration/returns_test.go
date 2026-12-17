package integration_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	v1 "gomall/api/order/v1"
	"gomall/app/returns/internal/biz"
	"gomall/app/returns/internal/data"
	"gomall/app/returns/internal/service"
	"gomall/pkg/outbox"
	"gomall/pkg/refunds"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type orders struct{ order *v1.Order }

func (o orders) Get(_ context.Context, _ uuid.UUID, _ string, _ string) (*v1.Order, error) {
	return o.order, nil
}

func TestReturn_HTTP_authorizesAndPersistsOneRefund(t *testing.T) {
	// Arrange
	ctx := context.Background()
	db := database(t)
	settings := outbox.DefaultConfig()
	settings.ConsumerID = "returns-v1"
	ob, err := outbox.New(db, nil, settings, slog.Default())
	require.NoError(t, err)
	store, err := data.New(ctx, db, ob)
	require.NoError(t, err)
	sku := uuid.NewString()
	order := &v1.Order{Id: uuid.NewString(), UserId: "buyer", Status: v1.OrderStatus_DELIVERED, PaymentId: uuid.NewString(), Currency: "USD", TotalCents: 199, SubtotalCents: 200,
		Items: []*v1.OrderItem{{ProductId: sku, PriceCents: 100, Quantity: 2, Currency: "USD"}}}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	token := func(user, role string) string {
		claims := jwt.MapClaims{"sub": user, "iss": "test", "aud": "gomall-returns", "exp": time.Now().Add(time.Hour).Unix(), "realm_access": map[string]any{"roles": []string{role}}}
		raw, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(key)
		require.NoError(t, err)
		return raw
	}
	buyer, other, admin := token("buyer", "shopper"), token("other", "shopper"), token("staff", "returns-admin")
	httpAPI := service.New(store, orders{order}, ob, func(*jwt.Token) (any, error) { return &key.PublicKey, nil }, "test", "gomall-returns")
	call := func(method, path, body, raw, idem string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if raw != "" {
			r.Header.Set("Authorization", "Bearer "+raw)
		}
		if idem != "" {
			r.Header.Set("Idempotency-Key", idem)
		}
		if strings.HasPrefix(path, "/dapr/") {
			r.RemoteAddr = "127.0.0.1:12123"
		}
		w := httptest.NewRecorder()
		httpAPI.ServeHTTP(w, r)
		return w
	}
	const path = "/v1/returns"
	input := fmt.Sprintf(`{"order_id":"%s","items":[{"product_id":"%s","quantity":1}]}`, order.Id, sku)
	idem := uuid.NewString()
	// Act
	assert.Equal(t, 401, call("POST", path, input, "", idem).Code)
	assert.Equal(t, 404, call("POST", path, input, other, idem).Code)
	assert.Equal(t, 400, call("POST", path, input, buyer, "").Code)
	w := call("POST", path, input, buyer, idem)
	require.Equal(t, 201, w.Code)
	var request biz.Return
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &request))
	assert.Equal(t, biz.Requested, request.Status)
	assert.EqualValues(t, 99, request.Amount)
	assert.JSONEq(t, w.Body.String(), call("POST", path, input, buyer, idem).Body.String())
	assert.Equal(t, 409, call("POST", path, strings.Replace(input, "quantity\":1", "quantity\":2", 1), buyer, idem).Code)
	url := path + "/" + request.ID.String()
	assert.Equal(t, 404, call("GET", url, "", other, "").Code)
	assert.Equal(t, 403, call("POST", url+"/approve", "", buyer, "").Code)
	assert.Equal(t, 409, call("POST", url+"/receive", "", admin, "").Code)
	for _, action := range []string{"approve", "approve", "receive", "receive"} {
		require.Equal(t, 204, call("POST", url+"/"+action, "", admin, "").Code)
	}
	var count int
	var raw []byte
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM outbox_messages WHERE topic='refund.requested' AND payload::jsonb->>'return_id'=$1`, request.ID.String()).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, db.QueryRow(`SELECT payload FROM outbox_messages WHERE topic='refund.requested' AND payload::jsonb->>'return_id'=$1`, request.ID.String()).Scan(&raw))
	var receipt refunds.Receipt
	require.NoError(t, json.Unmarshal(raw, &receipt))
	receipt.Reference = "ledger:" + request.ID.String()
	assert.Equal(t, order.PaymentId, receipt.PaymentID.String())
	send := func(r refunds.Receipt) {
		body, err := json.Marshal(r)
		require.NoError(t, err)
		event := fmt.Sprintf(`{"id":"%s","topic":"payment.refunded","data":%s}`, uuid.NewString(), body)
		w := call("POST", "/dapr/events/payment/refunded", event, "", "")
		require.Contains(t, w.Body.String(), "SUCCESS")
	}
	wrong := receipt
	wrong.Amount++
	send(wrong)
	assert.Contains(t, call("GET", url, "", buyer, "").Body.String(), "RECEIVED")
	send(receipt)
	send(receipt)
	// Assert
	assert.Contains(t, call("GET", url, "", buyer, "").Body.String(), "REFUNDED")
	require.NoError(t, db.QueryRow("SELECT count(*) FROM refund_link WHERE return_id=$1", request.ID).Scan(&count))
	assert.Equal(t, 1, count)
	// Eight concurrent requests race for one remaining unit.
	codes := make(chan int, 8)
	for range 8 {
		go func() { codes <- call(http.MethodPost, path, input, buyer, uuid.NewString()).Code }()
	}
	results := map[int]int{}
	for range 8 {
		results[<-codes]++
	}
	assert.Equal(t, map[int]int{201: 1, 409: 7}, results)
}
