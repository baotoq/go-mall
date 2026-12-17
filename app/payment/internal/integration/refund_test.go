package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"gomall/app/payment/internal/gateway"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gomall/app/payment/internal/biz"
	"gomall/app/payment/internal/conf"
	"gomall/app/payment/internal/data"
	"gomall/app/payment/internal/server"
	"gomall/app/payment/internal/service"
	"gomall/pkg/outbox"
	"gomall/pkg/refunds"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRefund_DaprRequest_excludesDuplicatesAndOverpayment(t *testing.T) {
	// Arrange
	ctx := context.Background()
	db := database(t)
	logger := slog.Default()
	ob, err := outbox.New(db, nil, outbox.DefaultConfig(), logger)
	require.NoError(t, err)
	d, finish, err := data.NewData(db, ob, logger)
	require.NoError(t, err)
	t.Cleanup(finish)
	uc := biz.NewPaymentUsecase(data.NewPaymentRepo(d, logger), data.NewOutboxPublisher(ob))
	sub := server.NewPaymentSubscriber(uc, ob, logger)
	srv := server.NewHTTPServer(&conf.Server{Http: &conf.Server_HTTP{}}, &conf.Auth{}, service.NewPaymentService(uc), sub, logger)
	req := refunds.Request{ReturnID: uuid.New(), OrderID: uuid.New(), UserID: "buyer", Currency: "USD", Amount: 40}
	p, err := uc.CreateFromWorkflow(ctx, biz.CreatePaymentInput{UserID: req.UserID, OrderID: req.OrderID.String(), Currency: req.Currency, AmountCents: 100, Provider: "dapr-workflow", WorkflowInstanceID: uuid.NewString(), Attempt: 1})
	require.NoError(t, err)
	req.PaymentID = p.ID
	_, err = uc.CompletePayment(ctx, p.ID)
	require.NoError(t, err)
	post := func(r refunds.Request) string {
		body, err := json.Marshal(r)
		require.NoError(t, err)
		raw := fmt.Sprintf(`{"id":"%s","topic":"refund.requested","data":%s}`, uuid.NewString(), body)
		request := httptest.NewRequest(http.MethodPost, "/dapr/events/refund/requested", strings.NewReader(raw))
		request.RemoteAddr = "127.0.0.1:6256"
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, request)
		return w.Body.String()
	}
	// Act
	_, err = uc.Refund(ctx, p.ID)
	assert.ErrorIs(t, err, biz.ErrPaymentCannotRefund)
	bad := req
	bad.UserID = "other"
	assert.Contains(t, post(bad), "DROP")
	assert.Contains(t, post(req), "SUCCESS")
	assert.Contains(t, post(req), "SUCCESS")
	p, err = uc.GetByID(ctx, p.ID)
	require.NoError(t, err)
	assert.Equal(t, "COMPLETED", p.Status)
	req.Amount = 41
	assert.Contains(t, post(req), "DROP")
	req.ReturnID = uuid.New()
	req.Amount = 61
	assert.Contains(t, post(req), "DROP")
	req.Amount = 60
	assert.Contains(t, post(req), "SUCCESS")
	assert.Contains(t, post(req), "SUCCESS")
	// Assert
	p, err = uc.GetByID(ctx, p.ID)
	require.NoError(t, err)
	assert.Equal(t, "REFUNDED", p.Status)
	var count int
	var sum int64
	require.NoError(t, db.QueryRow(`SELECT count(*),coalesce(sum((payload::jsonb->>'amount_cents')::bigint),0) FROM outbox_messages WHERE topic='payment.refunded' AND payload::jsonb->>'payment_id'=$1`, p.ID.String()).Scan(&count, &sum))
	assert.Equal(t, 2, count)
	assert.EqualValues(t, 100, sum)
}

func TestRefund_StripeTimeout_keepsHoldAndReplaysSameKey(t *testing.T) {
	// Arrange
	ctx := context.Background()
	db := database(t)
	logger := slog.Default()
	ob, err := outbox.New(db, nil, outbox.DefaultConfig(), logger)
	require.NoError(t, err)
	d, finish, err := data.NewData(db, ob, logger)
	require.NoError(t, err)
	t.Cleanup(finish)
	req := refunds.Request{PaymentID: uuid.New(), ReturnID: uuid.New(), OrderID: uuid.New(), UserID: "buyer", Currency: "USD", Amount: 100}
	_, err = db.Exec(`INSERT INTO payments(id,order_id,user_id,amount_cents,currency,status,provider,provider_intent_id,workflow_instance_id,attempt,created_at,updated_at)
 VALUES($1,$2,$3,100,'USD','COMPLETED','stripe-test','pi_return',$4,1,now(),now())`, req.PaymentID, req.OrderID.String(), req.UserID, uuid.NewString())
	require.NoError(t, err)
	var keys []string
	stripe, err := gateway.NewStripeTest("sk_test_gomall_synthetic", signingSecret, testTransport(func(r *http.Request) (*http.Response, error) {
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		if len(keys) == 1 {
			return nil, context.DeadlineExceeded
		}
		body := fmt.Sprintf(`{"id":"re_gomall","object":"refund","amount":100,"payment_intent":"pi_return","currency":"usd","status":"succeeded","metadata":{"return_id":"%s"}}`, req.ReturnID)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	require.NoError(t, err)
	uc := biz.NewPaymentUsecaseWithProvider(data.NewPaymentRepo(d, logger), data.NewOutboxPublisher(ob), data.NewIntentStore(d, logger), stripe)
	// Act
	require.ErrorIs(t, uc.RefundReturn(ctx, req), biz.ErrProviderPending)
	other := req
	other.ReturnID = uuid.New()
	assert.ErrorIs(t, uc.RefundReturn(ctx, other), biz.ErrPaymentCannotRefund)
	p, err := uc.GetByID(ctx, req.PaymentID)
	require.NoError(t, err)
	assert.Equal(t, "COMPLETED", p.Status)
	// Force an outbox failure after provider success. Receipt and status must roll back.
	_, err = db.Exec(`ALTER TABLE outbox_messages ADD CONSTRAINT block_refund CHECK(topic <> 'payment.refunded') NOT VALID`)
	require.NoError(t, err)
	require.Error(t, uc.RefundReturn(ctx, req))
	_, err = db.Exec(`ALTER TABLE outbox_messages DROP CONSTRAINT block_refund`)
	require.NoError(t, err)
	p, err = uc.GetByID(ctx, req.PaymentID)
	require.NoError(t, err)
	assert.Equal(t, "COMPLETED", p.Status)
	require.NoError(t, uc.RefundReturn(ctx, req))
	require.NoError(t, uc.RefundReturn(ctx, req))
	// Assert
	assert.Equal(t, []string{req.ReturnID.String(), req.ReturnID.String(), req.ReturnID.String()}, keys)
	p, err = uc.GetByID(ctx, req.PaymentID)
	require.NoError(t, err)
	assert.Equal(t, "REFUNDED", p.Status)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM outbox_messages WHERE topic='payment.refunded' AND payload::jsonb->>'payment_id'=$1`, req.PaymentID.String()).Scan(&count))
	assert.Equal(t, 1, count)
	var amount int64
	var actor string
	require.NoError(t, db.QueryRow(`SELECT count(*),coalesce(sum(amount_cents),0),min(actor_ref) FROM gomall_audit WHERE action='payment.return_refund' AND related_id=$1 AND resource_id=$2`, req.ReturnID, req.PaymentID).Scan(&count, &amount, &actor))
	assert.Equal(t, 1, count)
	assert.Equal(t, req.Amount, amount)
	assert.Equal(t, "service:payment", actor)
}
