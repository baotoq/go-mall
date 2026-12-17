package service_test

import (
	"context"
	"testing"

	v1 "gomall/api/order/v1"
	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/promotion"
	"gomall/app/order/internal/service"
	"gomall/pkg/pricing"

	kratosJWT "github.com/go-kratos/kratos/contrib/middleware/jwt/v3"
	"github.com/go-kratos/kratos/v3/errors"
	jwtv5 "github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

type issueRecorder struct {
	rules []promotion.Rule
}

func (r *issueRecorder) Issue(_ context.Context, rule promotion.Rule) error {
	r.rules = append(r.rules, rule)
	return rule.Validate()
}

func (*issueRecorder) Apply(context.Context, string, string, string, int64) (int64, error) {
	return 0, promotion.ErrUnavailable
}

func TestIssueCoupon_RequiresPromotionOperator(t *testing.T) {
	// Arrange
	recorder := &issueRecorder{}
	s := service.NewOrderService(biz.NewPromotedOrderUsecase(nil, nil, nil, pricing.Policy{}, recorder), nil, nil)
	req := &v1.IssueCouponRequest{Code: "save25", Currency: "USD", FixedCents: 25, TotalLimit: 10, PerBuyerLimit: 1,
		StartsAt: "2030-01-01T00:00:00Z", ExpiresAt: "2030-02-01T00:00:00Z"}

	// Act / Assert: authenticated customers and unrelated operators cannot issue.
	_, err := s.IssueCoupon(t.Context(), req)
	require.Error(t, err)
	ctxForRole := func(role string) context.Context {
		return kratosJWT.NewContext(t.Context(), jwtv5.MapClaims{"sub": "actor", "realm_access": map[string]any{"roles": []any{role}}})
	}
	_, err = s.IssueCoupon(ctxForRole("order-admin"), req)
	require.EqualValues(t, 403, errors.Code(err))
	require.Empty(t, recorder.rules)

	// Act / Assert: the required operator can issue a validated rule.
	result, err := s.IssueCoupon(ctxForRole("promotion-admin"), req)
	require.NoError(t, err)
	require.Equal(t, "SAVE25", result.Code)
	require.Len(t, recorder.rules, 1)
}
