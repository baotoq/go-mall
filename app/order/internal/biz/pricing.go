package biz

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	v1 "gomall/api/order/v1"
	"gomall/app/order/internal/promotion"
	"gomall/pkg/money"
	"gomall/pkg/pricing"

	"github.com/dapr/durabletask-go/workflow"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

func NewPricedOrderUsecase(repo OrderRepo, ob OutboxPublisher, catalog CatalogClient, policy pricing.Policy) *OrderUsecase {
	uc := NewOrderUsecase(repo, ob, catalog)
	uc.policy = policy
	return uc
}

func NewPricedCheckoutUsecase(client *workflow.Client, repo IdempotencyKeyRepo, cfg SagaConfig, logger *slog.Logger, catalog CatalogClient, policy pricing.Policy) *CheckoutUsecase {
	uc := NewCheckoutUsecase(client, repo, cfg, logger, catalog)
	uc.policy = policy
	return uc
}

// quote runs only after Catalog approves the merchandise subtotal. Workflow
// scheduling does not consume coupon capacity; the order transaction does.
func (o *Order) quote(ctx context.Context, policy pricing.Policy, coupons CouponService, rates *money.FXRates, expected *int64) error {
	code := promotion.Normalize(o.CouponCode)
	var discount int64
	if code != "" {
		if !promotion.ValidCode(code) || o.UserID == "" {
			return ErrCouponUnavailable
		}
		if coupons == nil {
			return ErrPromotionsUnavailable
		}
		var err error
		discount, err = coupons.Apply(ctx, code, o.UserID, o.Currency, o.TotalCents)
		if errors.Is(err, promotion.ErrUnavailable) {
			return ErrCouponUnavailable
		}
		if err != nil {
			return ErrPromotionsUnavailable
		}
	}
	snapshot, err := pricing.QuoteDiscounted(money.New(o.TotalCents, o.Currency), policy, code, discount)
	if err != nil {
		return kerrors.BadRequest(v1.ErrorReason_INVALID_ARGUMENT.String(), "cannot quote order amount or currency")
	}
	if err := attachFX(&snapshot, o, rates, time.Now()); err != nil {
		return err
	}
	token := ""
	fxToken := ""
	if snapshot.FX != nil {
		fxToken = checkoutConfirmation(o, snapshot)
	}
	if code != "" {
		token = checkoutConfirmation(o, snapshot)
	}
	if (token != "" && o.CouponQuoteToken != token) || (fxToken != "" && o.FXQuoteToken != fxToken) ||
		(expected == nil && (token != "" || fxToken != "" || snapshot.TotalCents != snapshot.SubtotalCents)) ||
		(expected != nil && *expected != snapshot.TotalCents) {
		metadata := map[string]string{
			"currency": snapshot.Currency, "subtotal_cents": strconv.FormatInt(snapshot.SubtotalCents, 10),
			"tax_cents": strconv.FormatInt(snapshot.TaxCents, 10), "shipping_cents": strconv.FormatInt(snapshot.ShippingCents, 10),
			"total_cents": strconv.FormatInt(snapshot.TotalCents, 10), "discount_cents": strconv.FormatInt(snapshot.DiscountCents, 10),
			"coupon_code": code, "coupon_quote_token": token,
		}
		if fxToken != "" {
			addFXMetadata(snapshot.FX, fxToken, metadata)
		}
		return kerrors.Conflict(v1.ErrorReason_PRICE_CONFIRMATION_REQUIRED.String(), "confirm the updated total").WithMetadata(metadata)
	}
	o.PriceSnapshot = &snapshot
	o.TotalCents = snapshot.TotalCents
	return nil
}

// Reconstruct the accepted arithmetic rather than re-reading the mutable
// tax/shipping configuration. The transaction rechecks coupon capacity and expiry.
func (o *Order) restoreQuote(in CheckoutInput) error {
	snapshot := in.PriceSnapshot
	if snapshot == nil {
		if in.TotalCents != o.TotalCents || in.CouponCode != "" || in.DisplayCurrency != "" || in.DisplayLocale != "" {
			return ErrPriceMismatch
		}
		legacy, err := pricing.Quote(money.New(o.TotalCents, o.Currency), pricing.Policy{})
		if err != nil {
			return ErrPriceMismatch
		}
		o.PriceSnapshot = &legacy
		return nil
	}
	policy := pricing.Policy{TaxBasisPoints: snapshot.TaxBasisPoints, ShippingCents: snapshot.ShippingCents, ShippingCurrency: snapshot.Currency}
	actual, err := pricing.QuoteDiscounted(money.New(o.TotalCents, o.Currency), policy, snapshot.CouponCode, snapshot.DiscountCents)
	if err != nil {
		return ErrPriceMismatch
	}
	if err := restoreFX(&actual, snapshot, in, time.Now()); err != nil {
		return err
	}
	if actual != *snapshot || actual.TotalCents != in.TotalCents ||
		actual.CouponCode != promotion.Normalize(in.CouponCode) {
		return ErrPriceMismatch
	}
	o.PriceSnapshot, o.TotalCents = &actual, actual.TotalCents
	return nil
}
