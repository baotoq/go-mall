package biz

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"

	v1 "gomall/api/order/v1"
	"gomall/app/order/internal/promotion"
	"gomall/pkg/pricing"

	"github.com/dapr/durabletask-go/workflow"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

var (
	ErrCouponUnavailable     = kerrors.Conflict(v1.ErrorReason_COUPON_UNAVAILABLE.String(), "coupon is unavailable for this order; review your total before retrying")
	ErrPromotionsUnavailable = kerrors.ServiceUnavailable(v1.ErrorReason_PROMOTIONS_UNAVAILABLE.String(), "coupons are temporarily unavailable")
)

type CouponService interface {
	Apply(ctx context.Context, code, user, currency string, subtotal int64) (int64, error)
	Issue(context.Context, promotion.Rule) error
}

func NewPromotedOrderUsecase(repo OrderRepo, ob OutboxPublisher, catalog CatalogClient, policy pricing.Policy, coupons CouponService) *OrderUsecase {
	uc := NewPricedOrderUsecase(repo, ob, catalog, policy)
	uc.coupons = coupons
	return uc
}

func NewPromotedCheckoutUsecase(client *workflow.Client, repo IdempotencyKeyRepo, cfg SagaConfig, logger *slog.Logger, catalog CatalogClient, policy pricing.Policy, coupons CouponService) *CheckoutUsecase {
	uc := NewPricedCheckoutUsecase(client, repo, cfg, logger, catalog, policy)
	uc.coupons = coupons
	return uc
}

// checkoutConfirmation is an equality check, not authorization or a hold.
// Quotes and eligibility are always recomputed from authoritative data.
func checkoutConfirmation(o *Order, snapshot pricing.Snapshot) string {
	items := make([]CheckoutItem, len(o.Items))
	for i, line := range o.Items {
		items[i] = CheckoutItem{ProductID: line.ProductID, PriceCents: line.PriceCents, Quantity: line.Quantity}
	}
	payload, _ := json.Marshal(struct {
		UserID, SessionID string
		Items             []CheckoutItem
		Quote             pricing.Snapshot
	}{o.UserID, o.SessionID, items, snapshot})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func (uc *OrderUsecase) IssueCoupon(ctx context.Context, rule promotion.Rule) (string, error) {
	if uc.coupons == nil {
		return "", ErrPromotionsUnavailable
	}
	rule.Code = promotion.Normalize(rule.Code)
	if err := uc.coupons.Issue(ctx, rule); err != nil {
		switch {
		case errors.Is(err, promotion.ErrInvalidRule):
			return "", kerrors.BadRequest(v1.ErrorReason_INVALID_ARGUMENT.String(), err.Error())
		case errors.Is(err, promotion.ErrDuplicate):
			return "", kerrors.Conflict(v1.ErrorReason_COUPON_ALREADY_EXISTS.String(), err.Error())
		default:
			return "", ErrPromotionsUnavailable
		}
	}
	return rule.Code, nil
}
