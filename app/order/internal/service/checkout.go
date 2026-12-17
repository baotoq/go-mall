package service

import (
	"context"
	"errors"
	"net/http"

	v1 "gomall/api/order/v1"
	"gomall/app/order/internal/biz"

	workflowapi "github.com/dapr/durabletask-go/api"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *OrderService) Checkout(ctx context.Context, req *v1.CheckoutRequest) (*v1.CheckoutResponse, error) {
	userID, err := orderSubject(ctx)
	if err != nil {
		return nil, err
	}
	if s.sagaCfg == nil || !s.sagaCfg.Enabled {
		return nil, kerrors.New(int(http.StatusNotImplemented), v1.ErrorReason_ER_UNSPECIFIED.String(), "checkout via saga is disabled")
	}

	if _, err := uuid.Parse(req.IdempotencyKey); err != nil {
		return nil, kerrors.BadRequest(v1.ErrorReason_INVALID_ARGUMENT.String(), "idempotency_key must be a valid UUID")
	}

	if len(req.Items) == 0 {
		return nil, kerrors.BadRequest(v1.ErrorReason_ORDER_EMPTY_ITEMS.String(), "items required")
	}

	items := make([]biz.CheckoutItem, 0, len(req.Items))
	for _, it := range req.Items {
		if it.GetQuantity() <= 0 {
			return nil, kerrors.BadRequest(v1.ErrorReason_INVALID_ARGUMENT.String(), "item quantity must be > 0")
		}
		if it.PriceCents <= 0 {
			return nil, kerrors.BadRequest(v1.ErrorReason_INVALID_ARGUMENT.String(), "item price_cents must be > 0")
		}
		items = append(items, biz.CheckoutItem{
			ProductID:  it.ProductId,
			Quantity:   it.Quantity,
			PriceCents: it.PriceCents,
		})
	}

	checkoutID, orderID, err := s.checkout.Schedule(ctx, biz.CheckoutInput{
		DisplayCurrency:    req.DisplayCurrency,
		DisplayLocale:      req.DisplayLocale,
		FXQuoteToken:       req.FxQuoteToken,
		CouponCode:         req.CouponCode,
		CouponQuoteToken:   req.CouponQuoteToken,
		ExpectedTotalCents: req.ExpectedTotalCents,
		IdempotencyKey:     req.IdempotencyKey,
		UserID:             userID,
		SessionID:          req.SessionId,
		Currency:           req.Currency,
		Items:              items,
	})
	if err != nil {
		if errors.Is(err, biz.ErrCheckoutDuplicateKey) {
			return nil, kerrors.Conflict(v1.ErrorReason_CHECKOUT_DUPLICATE_KEY.String(), err.Error())
		}
		return nil, err
	}

	return &v1.CheckoutResponse{CheckoutId: checkoutID, OrderId: orderID}, nil
}

func (s *OrderService) GetCheckoutStatus(ctx context.Context, req *v1.GetCheckoutStatusRequest) (*v1.GetCheckoutStatusResponse, error) {
	userID, err := orderSubject(ctx)
	if err != nil {
		return nil, err
	}
	if req.CheckoutId == "" {
		return nil, kerrors.BadRequest(v1.ErrorReason_INVALID_ARGUMENT.String(), "checkout_id required")
	}

	res, err := s.checkout.Status(ctx, req.CheckoutId, userID)
	if err != nil {
		if isNotFound(err) {
			return nil, kerrors.NotFound(v1.ErrorReason_CHECKOUT_NOT_FOUND.String(), "checkout not found")
		}
		return nil, err
	}

	return &v1.GetCheckoutStatusResponse{
		State:     res.State,
		OrderId:   res.OrderID,
		PaymentId: res.PaymentID,
		Attempts:  0,
		Error:     res.LastError,
	}, nil
}

// isNotFound returns true when err is or wraps a gRPC NotFound status.
func isNotFound(err error) bool {
	if errors.Is(err, workflowapi.ErrInstanceNotFound) {
		return true
	}
	if err == nil {
		return false
	}
	for e := err; e != nil; e = errors.Unwrap(e) {
		if st, ok := status.FromError(e); ok && st.Code() == codes.NotFound {
			return true
		}
	}
	return false
}
