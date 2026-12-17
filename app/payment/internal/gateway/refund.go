package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"gomall/app/payment/internal/biz"
	"gomall/pkg/refunds"
)

// Refund uses only a previously verified test-mode intent. A non-terminal
// response or mismatched receipt must never be interpreted as a refund.
func (s *StripeTest) Refund(ctx context.Context, intent string, r refunds.Request) (string, error) {
	if !r.Valid() || !strings.HasPrefix(intent, "pi_") || len(intent) <= 3 || r.Amount > 99999999 {
		return "", biz.ErrProviderPending
	}
	form := url.Values{
		"amount":              {strconv.FormatInt(r.Amount, 10)},
		"payment_intent":      {intent},
		"metadata[return_id]": {r.ReturnID.String()},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.stripe.com/v1/refunds", strings.NewReader(form.Encode()))
	if err != nil {
		return "", biz.ErrProviderPending
	}
	req.SetBasicAuth(s.key, "")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Idempotency-Key", r.ReturnID.String())
	req.Header.Set("Stripe-Version", "2026-11-18.endive")
	res, err := s.client.Do(req)
	if err != nil {
		return "", biz.ErrProviderPending
	}
	defer res.Body.Close()
	var reply struct {
		ID, Object, Status, Currency string
		Intent                       string `json:"payment_intent"`
		Amount                       int64
		Live                         bool `json:"livemode"`
		Metadata                     struct {
			ReturnID string `json:"return_id"`
		}
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&reply) != nil ||
		reply.Live || reply.Object != "refund" || reply.Status != "succeeded" || !strings.HasPrefix(reply.ID, "re_") || len(reply.ID) <= 3 || len(reply.ID) > 255 ||
		reply.Intent != intent || reply.Metadata.ReturnID != r.ReturnID.String() || reply.Amount != r.Amount || !strings.EqualFold(reply.Currency, r.Currency) {
		return "", biz.ErrProviderPending
	}
	return reply.ID, nil
}
