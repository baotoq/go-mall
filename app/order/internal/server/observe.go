package server

import (
	"context"
	"fmt"
	"io"
	"time"

	"gomall/app/order/internal/biz"
	"gomall/pkg/observe"
)

type sagaBacklog interface {
	PendingSagaOrders(context.Context, time.Time) (int, error)
}

func sagaCollector(orders sagaBacklog) observe.Collector {
	return func(ctx context.Context, w io.Writer) error {
		stale, err := orders.PendingSagaOrders(ctx, time.Now().Add(-10*time.Minute))
		if err != nil {
			return err
		}
		m := biz.SagaMetrics.Snapshot()
		_, err = fmt.Fprintf(w, `# TYPE saga_stale_pending_orders gauge
saga_stale_pending_orders %d
# TYPE saga_attempts_total counter
saga_attempts_total{outcome="completed"} %d
saga_attempts_total{outcome="failed"} %d
saga_attempts_total{outcome="failed_after_pivot"} %d
# TYPE saga_compensations_total counter
saga_compensations_total %d
# TYPE saga_compensation_failures_total counter
saga_compensation_failures_total %d
# TYPE saga_orphan_payment_total counter
saga_orphan_payment_total %d
# TYPE saga_reconciliation_drift_total counter
saga_reconciliation_drift_total %d
`, stale, m.AttemptsCompleted, m.AttemptsFailed, m.AttemptsFailedAfterPivot,
			m.Compensations, m.CompensationFailures, m.OrphanPayments, m.ReconcileDrift)
		return err
	}
}
