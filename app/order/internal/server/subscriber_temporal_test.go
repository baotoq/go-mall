package server

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"gomall/app/order/internal/biz"
)

type testTemporalSignals struct {
	biz.TemporalCheckout
	id, name string
	body     any
	err      error
}

func (c *testTemporalSignals) Signal(_ context.Context, id, name string, body any) error {
	c.id, c.name, c.body = id, name, body
	return c.err
}

func TestOrderSubscriber_TemporalSelected_onlySignalsSelectedEngine(t *testing.T) {
	for _, code := range []codes.Code{codes.OK, codes.Unavailable, codes.NotFound} {
		t.Run(code.String(), func(t *testing.T) {
			// Arrange: no Dapr worker client is available in Temporal mode.
			selected := &testTemporalSignals{err: status.Error(code, "test")}
			dlq := &fakeDLQ{}
			s := &OrderSubscriber{temporal: selected, dlq: dlq, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
			event := paymentResultEvent{WorkflowInstanceID: "checkout", OrderID: "order", Attempt: 2, PaymentID: "payment"}
			// Act
			err := s.handlePaymentCompleted(t.Context(), event)
			// Assert
			require.Equal(t, "checkout", selected.id)
			require.Equal(t, "payment-result-2", selected.name)
			require.Equal(t, biz.PaymentResult{OrderID: "order", PaymentID: "payment", Success: true}, selected.body)
			if code == codes.Unavailable {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			if code == codes.NotFound {
				require.Len(t, dlq.calls, 1)
			} else {
				require.Empty(t, dlq.calls)
			}
		})
	}
}

type testTemporalWorker struct {
	biz.TemporalCheckout
	started chan struct{}
}

func (w *testTemporalWorker) Run(ctx context.Context, _ *biz.OrderUsecase, _ time.Duration) error {
	close(w.started)
	<-ctx.Done()
	return nil
}

func TestWorkflowWorker_TemporalShutdown_cancelsAndJoinsWhenAppContextIsStillOpen(t *testing.T) {
	// Arrange: Kratos calls Stop with a separate context from Start.
	selected := &testTemporalWorker{started: make(chan struct{})}
	w := NewWorkflowWorker(&biz.WorkflowClients{Temporal: selected}, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	done := make(chan error, 1)
	go func() { done <- w.Start(context.Background()) }()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	select {
	case <-selected.started:
	case <-ctx.Done():
		t.Fatal("worker never started")
	}
	// Act and assert.
	require.NoError(t, w.Stop(ctx))
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("worker never exited")
	}
}
