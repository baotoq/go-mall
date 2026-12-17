// Package gateway implements the optional Stripe test-mode provider. It never
// accepts card details, a payment method or an API URL from a caller.
package gateway

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"gomall/app/payment/internal/biz"

	"github.com/google/uuid"
)

type StripeTest struct {
	key, signingSecret string
	client             *http.Client
}

func NewStripeTest(key, secret string, transport http.RoundTripper) (*StripeTest, error) {
	if !strings.HasPrefix(key, "sk_test_") || len(key) <= len("sk_test_") || !strings.HasPrefix(secret, "whsec_") || len(secret) <= len("whsec_") {
		return nil, errors.New("Stripe test mode requires a test key and webhook signing secret")
	}
	return &StripeTest{key: key, signingSecret: secret, client: &http.Client{
		Timeout:       5 * time.Second,
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (*StripeTest) Name() string { return biz.StripeTest }

type intent struct {
	ID       string `json:"id"`
	Object   string `json:"object"`
	Live     *bool  `json:"livemode"`
	Amount   int64  `json:"amount"`
	Received int64  `json:"amount_received"`
	Currency string `json:"currency"`
	Metadata struct {
		PaymentID string `json:"payment_id"`
	} `json:"metadata"`
	Status string `json:"status"`
}

func (i intent) valid() bool {
	return i.Live != nil && !*i.Live && i.Object == "payment_intent" && strings.HasPrefix(i.ID, "pi_") && len(i.ID) > 3 && len(i.ID) <= 255 && i.Amount > 0 && len(i.Currency) == 3
}

func (s *StripeTest) CreateIntent(ctx context.Context, p *biz.Payment) (string, error) {
	if p.ID == uuid.Nil || p.AmountCents <= 0 || p.AmountCents > 99999999 || len(p.Currency) != 3 {
		return "", biz.ErrProviderPending
	}
	form := url.Values{
		"amount":                 {strconv.FormatInt(p.AmountCents, 10)},
		"currency":               {strings.ToLower(p.Currency)},
		"metadata[payment_id]":   {p.ID.String()},
		"payment_method_types[]": {"card"},
		"payment_method":         {"pm_card_visa"},
		"confirm":                {"true"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.stripe.com/v1/payment_intents", strings.NewReader(form.Encode()))
	if err != nil {
		return "", biz.ErrProviderPending
	}
	req.SetBasicAuth(s.key, "")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Idempotency-Key", p.ID.String())
	req.Header.Set("Stripe-Version", "2026-11-18.endive")
	res, err := s.client.Do(req)
	if err != nil {
		return "", biz.ErrProviderPending
	}
	defer res.Body.Close()
	// An ambiguous transport/provider error is never a decline. Stripe can
	// return the created intent inside a card_error response on HTTP 402.
	var reply struct {
		intent
		Error struct {
			Intent intent `json:"payment_intent"`
		} `json:"error"`
	}
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusPaymentRequired {
		return "", biz.ErrProviderPending
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&reply); err != nil {
		return "", biz.ErrProviderPending
	}
	i := reply.intent
	if res.StatusCode == http.StatusPaymentRequired {
		i = reply.Error.Intent
	}
	if !i.valid() || i.Metadata.PaymentID != p.ID.String() || i.Amount != p.AmountCents || !strings.EqualFold(i.Currency, p.Currency) {
		return "", biz.ErrProviderPending
	}
	return i.ID, nil
}

// Verify the exact body bytes before decoding. Accept multiple v1 signatures
// during secret rotation, but exactly one timestamp and a bounded clock skew.
func (s *StripeTest) authentic(raw []byte, signature string) bool {
	var timestamp string
	var candidates []string
	for _, field := range strings.Split(signature, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(field), "=")
		switch k {
		case "t":
			if timestamp != "" || v == "" {
				return false
			}
			timestamp = v
		case "v1":
			if len(v) == sha256.Size*2 {
				candidates = append(candidates, v)
			}
		}
	}
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	now := time.Now().Unix()
	if err != nil || ts < now-300 || ts > now+300 {
		return false
	}
	mac := hmac.New(sha256.New, []byte(s.signingSecret))
	mac.Write([]byte(timestamp + "."))
	mac.Write(raw)
	want := mac.Sum(nil)
	for _, candidate := range candidates {
		if sig, err := hex.DecodeString(candidate); err == nil && hmac.Equal(want, sig) {
			return true
		}
	}
	return false
}

func (s *StripeTest) VerifyWebhook(raw []byte, signature string) (*biz.ProviderResult, error) {
	if !s.authentic(raw, signature) {
		return nil, biz.ErrWebhookInvalid
	}
	var event struct {
		ID   string `json:"id"`
		Live *bool  `json:"livemode"`
		Type string `json:"type"`
		Data struct {
			Object json.RawMessage `json:"object"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &event) != nil || event.Live == nil || *event.Live || !strings.HasPrefix(event.ID, "evt_") || event.Type == "" {
		return nil, biz.ErrWebhookInvalid
	}
	switch event.Type {
	case "payment_intent.succeeded", "payment_intent.payment_failed", "payment_intent.canceled":
	default:
		return nil, nil
	}
	var i intent
	if json.Unmarshal(event.Data.Object, &i) != nil || !i.valid() {
		return nil, biz.ErrWebhookInvalid
	}
	id, err := uuid.Parse(i.Metadata.PaymentID)
	if err != nil || id == uuid.Nil {
		return nil, biz.ErrWebhookInvalid
	}
	success := event.Type == "payment_intent.succeeded"
	if (success && (i.Status != "succeeded" || i.Received != i.Amount)) ||
		(!success && i.Received != 0) ||
		(event.Type == "payment_intent.payment_failed" && i.Status != "requires_payment_method") ||
		(event.Type == "payment_intent.canceled" && i.Status != "canceled") {
		return nil, biz.ErrWebhookInvalid
	}
	return &biz.ProviderResult{PaymentID: id, IntentID: i.ID, AmountCents: i.Amount, Currency: strings.ToUpper(i.Currency), Succeeded: success}, nil
}
