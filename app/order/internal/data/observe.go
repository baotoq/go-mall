package data

import (
	"context"
	"time"

	entorder "gomall/app/order/internal/data/ent/order"
)

func (r *orderRepo) PendingSagaOrders(ctx context.Context, cutoff time.Time) (int, error) {
	return r.data.db.Order.Query().Where(
		entorder.Status("PENDING"),
		entorder.WorkflowInstanceIDNotNil(),
		entorder.UpdatedAtLT(cutoff),
	).Count(ctx)
}
