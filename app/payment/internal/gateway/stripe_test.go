package gateway_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"gomall/app/payment/internal/biz"
	"gomall/app/payment/internal/gateway"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testKey = "sk_test_synthetic_gomall"
const testHook = "whsec_synthetic_gomall"

type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(req *http.Request) (*http.Response, error) { return t(req) }

func TestStripe_InvalidConfig_rejectsLiveOrMissingSecrets(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"sk_live_example", "", "sk_test_"} {
		// Arrange
		// Act
		_, err := gateway.NewStripeTest(key, testHook, nil)
		// Assert
		require.Error(t, err)
	}
	_, err := gateway.NewStripeTest(testKey, "", nil)
	require.Error(t, err)
}

func TestStripe_LostResponse_reusesPaymentIDAndCanonicalAmount(t *testing.T) {
	t.Parallel()
	// Arrange
	p := &biz.Payment{ID: uuid.New(), AmountCents: 1200, Currency: "USD"}
	calls := 0
	client, err := gateway.NewStripeTest(testKey, testHook, transport(func(r *http.Request) (*http.Response, error) {
		calls++
		assert.Equal(t, "https://api.stripe.com/v1/payment_intents", r.URL.String())
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, p.ID.String(), r.Header.Get("Idempotency-Key"))
		require.NoError(t, r.ParseForm())
		assert.Equal(t, "1200", r.Form.Get("amount"))
		assert.Equal(t, "usd", r.Form.Get("currency"))
		assert.Equal(t, p.ID.String(), r.Form.Get("metadata[payment_id]"))
		assert.Equal(t, "pm_card_visa", r.Form.Get("payment_method"))
		if calls == 1 {
			return nil, errors.New("simulated lost response")
		}
		body := fmt.Sprintf(`{"object":"payment_intent","id":"pi_test","livemode":false,"amount":1200,"currency":"usd","metadata":{"payment_id":"%s"}}`, p.ID)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	require.NoError(t, err)

	// Act
	_, first := client.CreateIntent(context.Background(), p)
	id, second := client.CreateIntent(context.Background(), p)

	// Assert
	assert.Error(t, first)
	require.NoError(t, second)
	assert.Equal(t, "pi_test", id)
	assert.Equal(t, 2, calls)
}

func sign(raw []byte, ts int64) string {
	mac := hmac.New(sha256.New, []byte(testHook))
	fmt.Fprintf(mac, "%d.", ts)
	mac.Write(raw)
	return fmt.Sprintf("t=%d,v1=00,v1=%x", ts, mac.Sum(nil))
}

func TestStripe_Webhook_validatesSignatureFreshnessAndEnvelope(t *testing.T) {
	t.Parallel()
	// Arrange
	client, err := gateway.NewStripeTest(testKey, testHook, nil)
	require.NoError(t, err)
	id := uuid.New()
	raw := []byte(fmt.Sprintf(`{"id":"evt_test","livemode":false,"type":"payment_intent.succeeded","data":{"object":{"object":"payment_intent","id":"pi_test","livemode":false,"status":"succeeded","amount":1200,"amount_received":1200,"currency":"usd","metadata":{"payment_id":"%s"}}}}`, id))
	ts := time.Now().Unix()
	for _, tc := range []struct {
		name string
		raw  []byte
		sig  string
	}{
		{"missing", raw, ""},
		{"stale", raw, sign(raw, ts-301)},
		{"future", raw, sign(raw, ts+600)},
		{"tampered", append(append([]byte{}, raw...), ' '), sign(raw, ts)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			// Act
			_, err := client.VerifyWebhook(tc.raw, tc.sig)
			// Assert
			assert.Error(t, err)
		})
	}
	for _, invalid := range []string{
		strings.Replace(string(raw), `"livemode":false`, `"livemode":true`, 1),
		strings.Replace(string(raw), `"amount_received":1200`, `"amount_received":1`, 1),
		strings.Replace(string(raw), `"status":"succeeded"`, `"status":"processing"`, 1),
	} {
		_, err := client.VerifyWebhook([]byte(invalid), sign([]byte(invalid), ts))
		assert.Error(t, err)
	}

	// Act
	result, err := client.VerifyWebhook(raw, sign(raw, ts))

	// Assert
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, id, result.PaymentID)
	assert.Equal(t, "pi_test", result.IntentID)
	assert.Equal(t, "USD", result.Currency)
	assert.Equal(t, int64(1200), result.AmountCents)
	assert.True(t, result.Succeeded)
}
