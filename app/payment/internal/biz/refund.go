package biz

import (
	"context"
	"time"

	"gomall/pkg/refunds"
)

// RefundStore is implemented by the payment ledger. The reservation survives
// process death and counts against refundable balance before gateway I/O.
type RefundStore interface {
	ReserveRefund(context.Context, refunds.Request) (RefundHold, error)
	CompleteRefund(context.Context, refunds.Receipt) error
}
type RefundHold struct {
	Provider, Intent string
	CreatedAt        time.Time
	Done             bool
}
type RefundProvider interface {
	Refund(context.Context, string, refunds.Request) (string, error)
}

// RefundReturn is the internal, amount-aware counterpart to RefundPayment.
// The legacy public ledger endpoint cannot authorize a workflow refund.
func (uc *PaymentUsecase) RefundReturn(ctx context.Context, r refunds.Request) error {
	if !r.Valid() {
		return ErrPaymentCannotRefund
	}
	store, ok := uc.repo.(RefundStore)
	if !ok {
		return ErrProviderPending
	}
	hold, err := store.ReserveRefund(ctx, r)
	if err != nil || hold.Done {
		return err
	}
	var ref string
	switch hold.Provider {
	case "dapr-workflow":
		ref = "ledger:" + r.ReturnID.String()
	case StripeTest:
		gateway, enabled := uc.provider.(RefundProvider)
		age := time.Since(hold.CreatedAt)
		if !enabled || uc.provider.Name() != StripeTest || hold.Intent == "" || age < -time.Minute || age >= 23*time.Hour {
			return ErrProviderPending
		}
		ref, err = gateway.Refund(ctx, hold.Intent, r)
		if err != nil || ref == "" {
			return ErrProviderPending
		}
	default:
		return ErrPaymentCannotRefund
	}
	return store.CompleteRefund(ctx, refunds.Receipt{Request: r, Reference: ref})
}
