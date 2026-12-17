package service

import (
	"context"
	"time"

	v1 "gomall/api/order/v1"
	"gomall/app/order/internal/promotion"

	"github.com/go-kratos/kratos/v3/errors"
)

func (s *OrderService) IssueCoupon(ctx context.Context, req *v1.IssueCouponRequest) (*v1.IssueCouponResponse, error) {
	if _, err := orderSubject(ctx); err != nil {
		return nil, err
	}
	if !hasRealmRole(ctx, "promotion-admin") {
		return nil, errors.Forbidden(v1.ErrorReason_INVALID_ARGUMENT.String(), "promotion operator required")
	}
	start, startErr := time.Parse(time.RFC3339, req.StartsAt)
	end, endErr := time.Parse(time.RFC3339, req.ExpiresAt)
	if startErr != nil || endErr != nil {
		return nil, errors.BadRequest(v1.ErrorReason_INVALID_ARGUMENT.String(), "use RFC3339 coupon start and expiry")
	}
	code, err := s.uc.IssueCoupon(ctx, promotion.Rule{Code: req.Code, Currency: req.Currency,
		FixedCents: req.FixedCents, BasisPoints: req.BasisPoints, MinimumCents: req.MinimumCents,
		StartsAt: start, ExpiresAt: end, TotalLimit: req.TotalLimit, PerBuyerLimit: req.PerBuyerLimit})
	if err != nil {
		return nil, err
	}
	return &v1.IssueCouponResponse{Code: code}, nil
}
