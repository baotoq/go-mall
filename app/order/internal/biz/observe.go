package biz

import (
	"context"
	"errors"
	"time"
)

// PendingSagaOrders reports old, still-pending workflow orders. It is a
// storage-backed signal, not a count of activity or workflow replays.
func (uc *OrderUsecase) PendingSagaOrders(ctx context.Context, cutoff time.Time) (int, error) {
	repo, ok := uc.repo.(interface {
		PendingSagaOrders(context.Context, time.Time) (int, error)
	})
	if !ok {
		return 0, errors.New("order repository does not expose pending workflow orders")
	}
	return repo.PendingSagaOrders(ctx, cutoff)
}
