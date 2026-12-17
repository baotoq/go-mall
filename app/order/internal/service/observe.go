package service

import (
	"context"
	"time"
)

func (s *OrderService) PendingSagaOrders(ctx context.Context, cutoff time.Time) (int, error) {
	return s.uc.PendingSagaOrders(ctx, cutoff)
}
