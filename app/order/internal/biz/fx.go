package biz

import (
	"log/slog"
	"regexp"
	"strconv"
	"time"

	v1 "gomall/api/order/v1"
	"gomall/pkg/money"
	"gomall/pkg/pricing"

	"github.com/dapr/durabletask-go/workflow"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

var ErrFXUnavailable = kerrors.Conflict(v1.ErrorReason_FX_UNAVAILABLE.String(), "display currency rate is unavailable or out of date")

var displayLocalePattern = regexp.MustCompile("^[a-z]{2,3}(-[A-Z]{2})?$")

func NewFXOrderUsecase(repo OrderRepo, ob OutboxPublisher, catalog CatalogClient, policy pricing.Policy, coupons CouponService, rates *money.FXRates) *OrderUsecase {
	uc := NewPromotedOrderUsecase(repo, ob, catalog, policy, coupons)
	uc.fxRates = rates
	return uc
}

func NewFXCheckoutUsecase(client *workflow.Client, repo IdempotencyKeyRepo, cfg SagaConfig, logger *slog.Logger, catalog CatalogClient, policy pricing.Policy, coupons CouponService, rates *money.FXRates) *CheckoutUsecase {
	uc := NewPromotedCheckoutUsecase(client, repo, cfg, logger, catalog, policy, coupons)
	uc.fxRates = rates
	return uc
}

func attachFX(snapshot *pricing.Snapshot, o *Order, rates *money.FXRates, now time.Time) error {
	if o.DisplayLocale != "" && !displayLocalePattern.MatchString(o.DisplayLocale) {
		return kerrors.BadRequest(v1.ErrorReason_INVALID_ARGUMENT.String(), "invalid display_locale")
	}
	snapshot.DisplayLocale = o.DisplayLocale
	target := money.FXCurrency(o.DisplayCurrency)
	if target == "" || target == snapshot.Currency {
		return nil
	}
	fx, err := rates.Quote(money.New(snapshot.TotalCents, snapshot.Currency), target, now)
	if err != nil {
		return ErrFXUnavailable
	}
	snapshot.FX = &fx
	return nil
}

func restoreFX(actual, saved *pricing.Snapshot, in CheckoutInput, now time.Time) error {
	if saved.DisplayLocale != in.DisplayLocale || (in.DisplayLocale != "" && !displayLocalePattern.MatchString(in.DisplayLocale)) {
		return ErrPriceMismatch
	}
	actual.DisplayLocale = saved.DisplayLocale
	target := money.FXCurrency(in.DisplayCurrency)
	if target == "" || target == actual.Currency {
		if saved.FX != nil {
			return ErrPriceMismatch
		}
		return nil
	}
	if saved.FX == nil || saved.FX.Rate.DisplayCurrency != target {
		return ErrPriceMismatch
	}
	if err := saved.FX.Verify(money.New(actual.TotalCents, actual.Currency), now); err != nil {
		return ErrFXUnavailable
	}
	actual.FX = saved.FX
	return nil
}

func addFXMetadata(fx *money.FXSnapshot, token string, metadata map[string]string) {
	metadata["fx_quote_token"] = token
	metadata["fx_display_currency"] = fx.Rate.DisplayCurrency
	metadata["fx_display_minor_units"] = strconv.FormatInt(fx.DisplayMinorUnits, 10)
	metadata["fx_display_fraction_digits"] = strconv.Itoa(fx.DisplayFractionDigits)
	metadata["fx_expires_at"] = fx.Rate.ExpiresAt.Format(time.RFC3339Nano)
}
