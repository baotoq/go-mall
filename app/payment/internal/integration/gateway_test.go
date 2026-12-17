package integration_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"gomall/app/payment/internal/biz"
	"gomall/app/payment/internal/conf"
	"gomall/app/payment/internal/data"
	"gomall/app/payment/internal/gateway"
	"gomall/app/payment/internal/server"
	"gomall/app/payment/internal/service"
	"gomall/pkg/outbox"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const signingSecret = "whsec_gomall_synthetic"

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPaymentGateway_AuthenticatedWebhook_commitsOneOutcomeOnReplay(t *testing.T) {
	// Arrange
	db := database(t)
	log := slog.Default()
	ob, err := outbox.New(db, nil, outbox.DefaultConfig(), log)
	require.NoError(t, err)
	d, closeData, err := data.NewData(db, ob, log)
	require.NoError(t, err)
	t.Cleanup(closeData)
	ctx := context.Background()
	var keys []string
	stripe, err := gateway.NewStripeTest("sk_test_gomall_synthetic", signingSecret, testTransport(func(r *http.Request) (*http.Response, error) {
		key := r.Header.Get("Idempotency-Key")
		keys = append(keys, key)
		if len(keys) == 1 {
			return nil, context.DeadlineExceeded
		}
		result := fmt.Sprintf(`{"id":"pi_%s","object":"payment_intent","livemode":false,"amount":1450,"currency":"usd","metadata":{"payment_id":"%s"}}`, key, key)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(result))}, nil
	}))
	require.NoError(t, err)
	uc := biz.NewPaymentUsecaseWithProvider(data.NewPaymentRepo(d, log), data.NewOutboxPublisher(ob), data.NewIntentStore(d, log), stripe)
	sub := server.NewPaymentSubscriber(uc, ob, log)
	srv := server.NewHTTPServer(&conf.Server{Http: &conf.Server_HTTP{}}, &conf.Auth{}, service.NewPaymentService(uc), sub, log)
	post := func(path, raw, sig string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(raw))
		r.RemoteAddr = "127.0.0.1:6150"
		r.Header.Set("Stripe-Signature", sig)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w
	}
	sign := func(raw string) string {
		ts := time.Now().Unix()
		mac := hmac.New(sha256.New, []byte(signingSecret))
		fmt.Fprintf(mac, "%d.%s", ts, raw)
		return fmt.Sprintf("t=%d,v1=%x", ts, mac.Sum(nil))
	}
	for _, tc := range []struct {
		name, kind, providerStatus, ledgerStatus, topic string
		received                                        int
	}{
		{"success", "succeeded", "succeeded", "COMPLETED", "payment.completed", 1450},
		{"decline", "payment_failed", "requires_payment_method", "FAILED", "payment.failed", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			wf := "workflow-" + tc.name
			request := fmt.Sprintf(`{"id":"request-%s","data":{"workflow_instance_id":"%s","order_id":"order-1","user_id":"test-user","amount":1450,"currency":"USD","attempt":1}}`, wf, wf)
			const route = "/dapr/events/payment/requested"
			if tc.name == "success" {
				assert.JSONEq(t, `{"status":"RETRY"}`, post(route, request, "").Body.String())
				p, err := uc.GetByWorkflowAndAttempt(ctx, wf, 1)
				require.NoError(t, err)
				assert.Equal(t, "PENDING", p.Status)
				assert.Nil(t, p.ProviderIntentID)
			}
			assert.JSONEq(t, `{"status":"SUCCESS"}`, post(route, request, "").Body.String())
			p, err := uc.GetByWorkflowAndAttempt(ctx, wf, 1)
			require.NoError(t, err)
			require.NotNil(t, p.ProviderIntentID)
			assert.Equal(t, "pi_"+p.ID.String(), *p.ProviderIntentID)
			_, err = uc.CompletePayment(ctx, p.ID)
			require.ErrorIs(t, err, biz.ErrPaymentInvalidTransition)
			_, err = uc.FailPayment(ctx, p.ID, "unverified")
			require.ErrorIs(t, err, biz.ErrPaymentInvalidTransition)
			raw := fmt.Sprintf(`{"id":"evt_%s","livemode":false,"type":"payment_intent.%s","data":{"object":{"object":"payment_intent","id":"pi_%s","livemode":false,"metadata":{"payment_id":"%s"},"amount":1450,"currency":"usd","amount_received":%d,"status":"%s"}}}`, tc.name, tc.kind, p.ID, p.ID, tc.received, tc.providerStatus)
			const hook = "/webhooks/stripe"
			assert.Equal(t, http.StatusBadRequest, post(hook, raw, "").Code)
			for _, mismatch := range []string{
				strings.ReplaceAll(raw, ":1450", ":1451"),
				strings.Replace(raw, `"usd"`, `"eur"`, 1),
				strings.Replace(raw, `"pi_`, `"pi_wrong`, 1),
			} {
				assert.Equal(t, http.StatusConflict, post(hook, mismatch, sign(mismatch)).Code)
			}
			// Act
			var wg sync.WaitGroup
			for range 4 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					assert.Equal(t, http.StatusNoContent, post(hook, raw, sign(raw)).Code)
				}()
			}
			wg.Wait()
			// Assert
			saved, err := uc.GetByID(ctx, p.ID)
			require.NoError(t, err)
			assert.Equal(t, tc.ledgerStatus, saved.Status)
			_, err = uc.Refund(ctx, p.ID)
			assert.ErrorIs(t, err, biz.ErrPaymentCannotRefund)
			var count int
			if tc.name == "success" {
				var published string
				require.NoError(t, db.QueryRowContext(ctx, `SELECT payload::jsonb->>'payment_id' FROM outbox_messages WHERE topic=$1 AND payload::jsonb->>'workflow_instance_id'=$2`, tc.topic, wf).Scan(&published))
				assert.Equal(t, p.ID.String(), published)
			}
			require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM outbox_messages WHERE topic=$1 AND payload::jsonb->>'workflow_instance_id'=$2 AND payload::jsonb->>'order_id'='order-1' AND payload::jsonb->>'attempt'='1'`, tc.topic, wf).Scan(&count))
			assert.Equal(t, 1, count)
		})
	}
	// Act and assert: timeout redelivery used one ledger record and provider key.
	require.Len(t, keys, 3)
	assert.Equal(t, keys[0], keys[1])
	assert.NotEqual(t, keys[0], keys[2])
}

func TestPaymentGateway_CrashBeforeIntentBinding_redeliveryResumesOnce(t *testing.T) {
	// Arrange
	ctx := context.Background()
	db := database(t)
	log := slog.Default()
	ob, err := outbox.New(db, nil, outbox.DefaultConfig(), log)
	require.NoError(t, err)
	d, closeData, err := data.NewData(db, ob, log)
	require.NoError(t, err)
	t.Cleanup(closeData)
	var keys []string
	stripe, err := gateway.NewStripeTest("sk_test_synthetic", signingSecret, testTransport(func(r *http.Request) (*http.Response, error) {
		key := r.Header.Get("Idempotency-Key")
		keys = append(keys, key)
		result := fmt.Sprintf(`{"id":"pi_%s","object":"payment_intent","livemode":false,"amount":1450,"currency":"usd","metadata":{"payment_id":"%s"}}`, key, key)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(result))}, nil
	}))
	require.NoError(t, err)
	uc := biz.NewPaymentUsecaseWithProvider(data.NewPaymentRepo(d, log), data.NewOutboxPublisher(ob), data.NewIntentStore(d, log), stripe)
	p, err := uc.CreateFromWorkflow(ctx, biz.CreatePaymentInput{WorkflowInstanceID: "wf", Attempt: 1, OrderID: "order", UserID: "buyer", AmountCents: 1450, Currency: "USD"})
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO inbox_states(message_id,topic,consumer_id,received_at) VALUES ('req','payment.requested','payment',now()-interval '1 hour')`)
	require.NoError(t, err)
	sub := server.NewPaymentSubscriber(uc, ob, log)
	srv := server.NewHTTPServer(&conf.Server{Http: &conf.Server_HTTP{}}, &conf.Auth{}, service.NewPaymentService(uc), sub, log)
	deliver := func() string {
		r := httptest.NewRequest(http.MethodPost, "/dapr/events/payment/requested", strings.NewReader(`{"id":"req","data":{"workflow_instance_id":"wf","attempt":1}}`))
		r.RemoteAddr = "127.0.0.1:6150"
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w.Body.String()
	}
	// Act
	first, second := deliver(), deliver()
	saved, err := uc.GetByID(ctx, p.ID)
	// Assert
	require.NoError(t, err)
	assert.JSONEq(t, `{"status":"SUCCESS"}`, first)
	assert.JSONEq(t, `{"status":"SUCCESS"}`, second)
	assert.Equal(t, []string{p.ID.String()}, keys)
	require.NotNil(t, saved.ProviderIntentID)
	assert.Equal(t, "pi_"+p.ID.String(), *saved.ProviderIntentID)
}

func TestPayment_DeclineWithoutReason_publishesExplicitFailure(t *testing.T) {
	// Arrange
	ctx := context.Background()
	db := database(t)
	log := slog.Default()
	ob, err := outbox.New(db, nil, outbox.DefaultConfig(), log)
	require.NoError(t, err)
	d, cleanup, err := data.NewData(db, ob, log)
	require.NoError(t, err)
	t.Cleanup(cleanup)
	uc := biz.NewPaymentUsecase(data.NewPaymentRepo(d, log), data.NewOutboxPublisher(ob))
	p, err := uc.CreateFromWorkflow(ctx, biz.CreatePaymentInput{WorkflowInstanceID: "wf", Attempt: 1, OrderID: "order", UserID: "buyer", AmountCents: 1450, Currency: "USD", Provider: "dapr-workflow"})
	require.NoError(t, err)
	// Act
	_, err = uc.FailPayment(ctx, p.ID, "")
	// Assert
	require.NoError(t, err)
	var reason string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT payload::jsonb->>'reason_code' FROM outbox_messages WHERE topic='payment.failed'`).Scan(&reason))
	assert.Equal(t, "payment_failed", reason)
}
