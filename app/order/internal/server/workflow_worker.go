package server

import (
	"context"
	"log/slog"
	"time"

	"github.com/dapr/durabletask-go/workflow"

	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/conf"
)

// WorkflowWorker wraps the selected checkout runtime as a kratos transport.Server
// so it participates in the kratos lifecycle (Start / Stop).
type WorkflowWorker struct {
	wfc            *workflow.Client
	temporal       biz.TemporalCheckout
	orders         *biz.OrderUsecase
	temporalCtx    context.Context
	temporalCancel context.CancelFunc
	temporalDone   chan struct{}
	reg            *workflow.Registry
	cancel         context.CancelFunc
	drainTimeout   time.Duration
	log            *slog.Logger
}

// NewWorkflowWorker constructs a WorkflowWorker.
// A nil saga config uses the default drain window.
func NewWorkflowWorker(clients *biz.WorkflowClients, orders *biz.OrderUsecase, reg *workflow.Registry, sagaCfg *conf.Saga, logger *slog.Logger) *WorkflowWorker {
	drain := 30 * time.Second
	if sagaCfg != nil && sagaCfg.DrainTimeout != nil {
		drain = sagaCfg.DrainTimeout.AsDuration()
	}
	w := &WorkflowWorker{
		wfc:          clients.Dapr,
		temporal:     clients.Temporal,
		orders:       orders,
		reg:          reg,
		drainTimeout: drain,
		log:          logger,
	}
	if w.temporal != nil {
		w.temporalCtx, w.temporalCancel = context.WithCancel(context.Background())
		w.temporalDone = make(chan struct{})
	}
	return w
}

// Start blocks until ctx is cancelled. kratos calls Start in a goroutine.
func (w *WorkflowWorker) Start(ctx context.Context) error {
	if w.temporal != nil {
		defer close(w.temporalDone)
		return w.temporal.Run(w.temporalCtx, w.orders, w.drainTimeout)
	}
	workerCtx, cancel := context.WithCancel(context.Background())
	w.cancel = cancel
	w.log.Info("starting Dapr workflow worker")
	if err := w.wfc.StartWorker(workerCtx, w.reg); err != nil {
		cancel()
		return err
	}
	<-ctx.Done()
	return nil
}

// Stop waits up to drainTimeout for in-flight activities to finish, then
// cancels the worker context. Draining first ensures activities are not
// interrupted mid-transaction; idempotency guards (outbox UNIQUE(message_id),
// MarkPaid no-op on same payment_id) cover the residual window.
func (w *WorkflowWorker) Stop(ctx context.Context) error {
	if w.temporal != nil {
		w.temporalCancel()
		select {
		case <-w.temporalDone:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	w.log.Info("stopping Dapr workflow worker (best-effort)")
	select {
	case <-ctx.Done():
	case <-time.After(w.drainTimeout):
	}
	if w.cancel != nil {
		w.cancel()
	}
	return nil
}
