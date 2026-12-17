package gateway_test

import (
	"context"
	"fmt"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gomall/app/payment/internal/biz"
	"gomall/app/payment/internal/gateway"
	"gomall/pkg/refunds"
	"io"
	"net/http"
	"strings"
	"testing"
)

type refundTransport func(*http.Request) (*http.Response, error)

func (t refundTransport) RoundTrip(req *http.Request) (*http.Response, error) { return t(req) }
func TestRefund_ProviderReply_requiresExactSuccess(t *testing.T) {
	for _, tc := range []struct {
		status, amount string
		ok             bool
	}{{"pending", "47", false}, {"failed", "47", false}, {"succeeded", "45", false}, {"succeeded", "47", true}} {
		t.Run(tc.status+tc.amount, func(t *testing.T) {
			// Arrange
			request := refunds.Request{ReturnID: uuid.New(), OrderID: uuid.New(), PaymentID: uuid.New(), UserID: "buyer", Amount: 47, Currency: "USD"}
			client, err := gateway.NewStripeTest("sk_test_local", "whsec_local", refundTransport(func(r *http.Request) (*http.Response, error) {
				assert.Equal(t, "https://api.stripe.com/v1/refunds", r.URL.String())
				assert.Equal(t, request.ReturnID.String(), r.Header.Get("Idempotency-Key"))
				assert.Equal(t, "pi_test", r.FormValue("payment_intent"))
				assert.Equal(t, "47", r.FormValue("amount"))
				raw := fmt.Sprintf(`{"object":"refund","id":"re_good","payment_intent":"pi_test","currency":"usd","amount":%s,"status":"%s","metadata":{"return_id":"%s"}}`, tc.amount, tc.status, request.ReturnID)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw))}, nil
			}))
			require.NoError(t, err)
			// Act
			id, err := client.Refund(context.Background(), "pi_test", request)
			// Assert
			if !tc.ok {
				assert.ErrorIs(t, err, biz.ErrProviderPending)
				assert.Empty(t, id)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, "re_good", id)
		})
	}
}
