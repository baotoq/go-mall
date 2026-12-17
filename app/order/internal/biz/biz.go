package biz

import (
	"time"

	"gomall/app/order/internal/conf"

	"github.com/dapr/durabletask-go/workflow"
	"github.com/google/wire"
)

var ProviderSet = wire.NewSet(
	NewFXOrderUsecase,
	NewFXCheckoutUsecase,
	ProvideSagaConfig,
	NewWorkflowRegistry,
	NewPurgeService,
	NewReconciliationService,
)

// ProvideSagaConfig converts *conf.Saga (proto Duration fields) to the biz
// SagaConfig value type.
func ProvideSagaConfig(c *conf.Saga) SagaConfig {
	if c == nil {
		return SagaConfig{
			MaxPaymentAttempts:   3,
			PerAttemptTimeout:    60 * time.Second,
			PaymentInitialDelay:  500 * time.Millisecond,
			PaymentBackoffMax:    30 * time.Second,
			MarkPaidRetryMax:     5,
			MarkPaidBudget:       5 * time.Minute,
			MarkPaidInitialDelay: 1 * time.Second,
			MarkPaidBackoffMax:   30 * time.Second,
		}
	}
	cfg := SagaConfig{
		MaxPaymentAttempts: c.MaxPaymentAttempts,
		MarkPaidRetryMax:   c.MarkPaidRetryMax,
	}
	if c.PerAttemptTimeout != nil {
		cfg.PerAttemptTimeout = c.PerAttemptTimeout.AsDuration()
	} else {
		cfg.PerAttemptTimeout = 60 * time.Second
	}
	if c.PaymentInitialDelay != nil {
		cfg.PaymentInitialDelay = c.PaymentInitialDelay.AsDuration()
	} else {
		cfg.PaymentInitialDelay = 500 * time.Millisecond
	}
	if c.PaymentBackoffMax != nil {
		cfg.PaymentBackoffMax = c.PaymentBackoffMax.AsDuration()
	} else {
		cfg.PaymentBackoffMax = 30 * time.Second
	}
	if c.MarkPaidBudget != nil {
		cfg.MarkPaidBudget = c.MarkPaidBudget.AsDuration()
	} else {
		cfg.MarkPaidBudget = 5 * time.Minute
	}
	// TODO: Add mark_paid_initial_delay / mark_paid_backoff_max to conf.proto so
	// these can be tuned without a code change. Until then, use fixed defaults.
	cfg.MarkPaidInitialDelay = 1 * time.Second
	cfg.MarkPaidBackoffMax = 30 * time.Second
	return cfg
}

// NewWorkflowRegistry keeps legacy histories replayable while scheduling stock-aware checkouts.
func NewWorkflowRegistry(uc *OrderUsecase, completedRepo CompletedWorkflowRepo, cfg SagaConfig) (*workflow.Registry, error) {
	r := workflow.NewRegistry()

	if err := r.AddWorkflowN("OrderSaga", legacyOrderSagaWorkflow(cfg)); err != nil {
		return nil, err
	}
	if err := r.AddWorkflowN(stockSagaName, NewOrderSagaWorkflow(cfg)); err != nil {
		return nil, err
	}
	if err := r.AddActivityN(activityCreateStockOrder, NewCreateOrderActivity(uc)); err != nil {
		return nil, err
	}
	if err := r.AddActivityN(activityCreateOrder, createOrderActivity(uc, false)); err != nil {
		return nil, err
	}
	if err := r.AddActivityN(activityPublishPaymentRequested, NewPublishPaymentRequestedActivity(uc)); err != nil {
		return nil, err
	}
	if err := r.AddActivityN(activityCancelOrder, NewCancelOrderActivity(uc, completedRepo)); err != nil {
		return nil, err
	}
	if err := r.AddActivityN(activityMarkPaid, NewMarkPaidActivity(uc, completedRepo)); err != nil {
		return nil, err
	}
	return r, nil
}
