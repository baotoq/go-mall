package temporalcheckout_test

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/temporalcheckout"
)

// Record every invocation without deduplication: a second order, payment
// request, confirmation, or unexpected release must be visible to the test.
type restartEffects struct {
	orderID uuid.UUID
	mu      sync.Mutex
	calls   []string
}

func (r *restartEffects) record(call string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, call)
}

func (r *restartEffects) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

func (r *restartEffects) CreateForCheckout(_ context.Context, in biz.CheckoutInput) (string, error) {
	r.record("create:" + in.IdempotencyKey)
	return r.orderID.String(), nil
}

func (r *restartEffects) PublishPaymentRequested(_ context.Context, in biz.PaymentRequestedInput, key string) error {
	r.record(fmt.Sprintf("publish:%s:%s:%d:%d:%s", key, in.OrderID, in.Attempt, in.Amount, in.Currency))
	return nil
}

func (r *restartEffects) CancelForCheckout(context.Context, uuid.UUID, string) error {
	r.record("cancel")
	return nil
}

func (r *restartEffects) MarkPaid(_ context.Context, id uuid.UUID, paymentID string) (*biz.Order, error) {
	r.record("paid:" + id.String() + ":" + paymentID)
	return &biz.Order{ID: id, Status: "PAID", PaymentID: paymentID}, nil
}

func TestTemporalCheckout_WorkerRestart_resumesOriginalRunWithoutRepublishing(t *testing.T) {
	// Arrange: real Temporal, isolated task queue, no database, broker or payment provider.
	addr := os.Getenv("GOMALL_TEMPORAL_TEST_ADDR")
	if addr == "" {
		t.Skip("set GOMALL_TEMPORAL_TEST_ADDR to a loopback Temporal dev server")
	}
	endpoint, err := netip.ParseAddrPort(addr)
	require.NoError(t, err)
	require.True(t, endpoint.Addr().IsLoopback() && endpoint.Port() != 0, "loopback dev server required")
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	c, err := client.DialContext(ctx, client.Options{
		HostPort: endpoint.String(), Namespace: "default",
		ConnectionOptions: client.ConnectionOptions{DialOptions: []grpc.DialOption{grpc.WithNoProxy()}},
	})
	require.NoError(t, err)
	defer c.Close()
	id, buyer := uuid.NewString(), uuid.NewString()
	orderID, paymentID := uuid.New(), uuid.NewString()
	in := biz.CheckoutInput{
		IdempotencyKey: id, UserID: buyer, SessionID: uuid.NewString(), Currency: "USD", TotalCents: 200,
		Items: []biz.CheckoutItem{{ProductID: uuid.NewString(), Quantity: 2, PriceCents: 100}},
	}
	cfg := biz.ProvideSagaConfig(nil)
	queue := "gomall-restart-" + id
	engine := temporalcheckout.New(c, queue)
	before, after := &restartEffects{orderID: orderID}, &restartEffects{orderID: orderID}
	first := engine.Worker(before, worker.Options{Identity: "before-" + id})
	require.NoError(t, first.Start())
	stopFirst := sync.OnceFunc(first.Stop)
	defer stopFirst()

	// Act: ensure the server has committed both activity completions. A local
	// callback or WAITING_FOR_PAYMENT alone need not imply durable publication.
	require.NoError(t, engine.Start(ctx, in, cfg))
	runID := c.GetWorkflow(ctx, id, "").GetRunID()
	require.NotEmpty(t, runID)
	require.Eventually(t, func() bool {
		s, err := engine.Status(ctx, id, buyer)
		return err == nil && s.State == "WAITING_FOR_STOCK" && s.OrderID == orderID.String()
	}, 20*time.Second, 100*time.Millisecond)
	_, err = engine.Status(ctx, id, uuid.NewString())
	require.Equal(t, codes.NotFound, status.Code(err))
	require.ErrorIs(t, engine.Start(ctx, in, cfg), biz.ErrCheckoutDuplicateKey)
	require.NoError(t, engine.Signal(ctx, id, biz.StockEventName(orderID.String()), biz.StockResult{
		WorkflowInstanceID: id, OrderID: orderID.String(), Reserved: true,
	}))
	history := c.GetWorkflowHistory(ctx, id, runID, true, enumspb.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
	for completed := 0; completed < 2; {
		require.True(t, history.HasNext(), "checkout closed before payment publication")
		event, err := history.Next()
		require.NoError(t, err)
		if event.GetActivityTaskCompletedEventAttributes() != nil {
			completed++
		}
	}
	stopFirst()
	require.Equal(t, []string{
		"create:" + id, "publish:" + id + ":pay-req:1:" + orderID.String() + ":1:200:USD",
	}, before.snapshot())

	// Duplicate success signals arrive while no worker is polling this queue.
	paid := biz.PaymentResult{OrderID: orderID.String(), PaymentID: paymentID, Success: true}
	for range 2 {
		require.NoError(t, engine.Signal(ctx, id, "payment-result-1", paid))
	}
	resumed := temporalcheckout.New(c, queue)
	second := resumed.Worker(after, worker.Options{Identity: "after-" + id})
	require.NoError(t, second.Start())
	defer second.Stop()

	// Assert: the original run finishes on the new worker. Neither replay nor
	// a duplicate Start after completion may publish a second payment request.
	require.NoError(t, c.GetWorkflow(ctx, id, runID).Get(ctx, nil))
	got, err := resumed.Status(ctx, id, buyer)
	require.NoError(t, err)
	assert.Equal(t, "COMPLETED", got.State)
	assert.Equal(t, orderID.String(), got.OrderID)
	assert.Equal(t, paymentID, got.PaymentID)
	require.ErrorIs(t, resumed.Start(ctx, in, cfg), biz.ErrCheckoutDuplicateKey)
	assert.Equal(t, runID, c.GetWorkflow(ctx, id, "").GetRunID())
	assert.Equal(t, []string{"paid:" + orderID.String() + ":" + paymentID}, after.snapshot())
}

func TestTemporalCheckout_ClosedStockRejection_preservesPublicReason(t *testing.T) {
	// Arrange: use a real Temporal namespace and observe side effects at the worker boundary.
	addr := os.Getenv("GOMALL_TEMPORAL_TEST_ADDR")
	if addr == "" {
		t.Skip("set GOMALL_TEMPORAL_TEST_ADDR to a loopback Temporal dev server")
	}
	endpoint, err := netip.ParseAddrPort(addr)
	require.NoError(t, err)
	require.True(t, endpoint.Addr().IsLoopback() && endpoint.Port() != 0)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	c, err := client.DialContext(ctx, client.Options{
		HostPort: endpoint.String(), Namespace: "default",
		ConnectionOptions: client.ConnectionOptions{DialOptions: []grpc.DialOption{grpc.WithNoProxy()}},
	})
	require.NoError(t, err)
	defer c.Close()
	id, buyer, order := uuid.NewString(), uuid.NewString(), uuid.New()
	queue := "gomall-rejected-" + id
	engine := temporalcheckout.New(c, queue)
	effects := &restartEffects{orderID: order}
	runner := engine.Worker(effects, worker.Options{})
	require.NoError(t, runner.Start())
	stop := sync.OnceFunc(runner.Stop)
	defer stop()
	in := biz.CheckoutInput{
		IdempotencyKey: id, UserID: buyer, SessionID: uuid.NewString(), Currency: "USD", TotalCents: 200,
		Items: []biz.CheckoutItem{{ProductID: uuid.NewString(), Quantity: 2, PriceCents: 100}},
	}
	require.NoError(t, engine.Start(ctx, in, biz.ProvideSagaConfig(nil)))

	// Act: reject the stock reservation, then stop the worker after history closes.
	require.NoError(t, engine.Signal(ctx, id, biz.StockEventName(order.String()), biz.StockResult{
		WorkflowInstanceID: id, OrderID: order.String(), Reason: "INSUFFICIENT_STOCK",
	}))
	require.NoError(t, c.GetWorkflow(ctx, id, "").Get(ctx, nil))
	stop()

	// Assert: the terminal reason comes from the server even without a worker, and no payment was requested.
	got, err := engine.Status(ctx, id, buyer)
	require.NoError(t, err)
	assert.Equal(t, "FAILED", got.State)
	assert.Equal(t, "INSUFFICIENT_STOCK", got.LastError)
	assert.Equal(t, order.String(), got.OrderID)
	assert.Empty(t, got.PaymentID)
	assert.Equal(t, []string{"create:" + id, "cancel"}, effects.snapshot())
}
