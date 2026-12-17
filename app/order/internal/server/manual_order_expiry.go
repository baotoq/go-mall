package server

import (
	"context"
	"log/slog"
	"time"

	"gomall/app/order/internal/biz"
)

const (
	manualOrderHoldDuration  = 30 * time.Minute
	manualOrderSweepInterval = time.Minute
	manualOrderSweepTimeout  = 20 * time.Second
)

type ManualOrderExpiry struct {
	orders  *biz.OrderUsecase
	log     *slog.Logger
	stopped context.Context
	stop    context.CancelFunc
}

func NewManualOrderExpiry(orders *biz.OrderUsecase, logger *slog.Logger) *ManualOrderExpiry {
	stopped, stop := context.WithCancel(context.Background())
	return &ManualOrderExpiry{orders: orders, log: logger, stopped: stopped, stop: stop}
}

func (s *ManualOrderExpiry) Start(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	unregister := context.AfterFunc(s.stopped, cancel)
	defer unregister()

	ticker := time.NewTicker(manualOrderSweepInterval)
	defer ticker.Stop()
	for runCtx.Err() == nil {
		sweepCtx, finish := context.WithTimeout(runCtx, manualOrderSweepTimeout)
		err := s.orders.ExpireManualOrders(sweepCtx, time.Now().Add(-manualOrderHoldDuration))
		finish()
		if err != nil && runCtx.Err() == nil {
			s.log.Error("expire unpaid manual orders", "err", err)
		}
		select {
		case <-runCtx.Done():
			return nil
		case <-ticker.C:
		}
	}
	return nil
}

func (s *ManualOrderExpiry) Stop(context.Context) error {
	s.stop()
	return nil
}
