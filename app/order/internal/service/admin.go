package service

import (
	"context"
	"time"

	v1 "gomall/api/order/v1"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
)

// GetOrderSummary is registered only with authenticated operator middleware.
// The DTO deliberately does not include shopper, payment or session identifiers.
func (s *OrderService) GetOrderSummary(ctx context.Context, req *v1.GetOrderSummaryRequest) (*v1.OrderSummary, error) {
	if !isOrderAdmin(ctx) {
		return nil, errors.Forbidden("OPERATOR_REQUIRED", "operator permission required")
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil || id == uuid.Nil {
		return nil, errors.BadRequest(v1.ErrorReason_INVALID_ARGUMENT.String(), "invalid id")
	}
	o, err := s.uc.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return &v1.OrderSummary{
		Id: o.ID.String(), Status: v1.OrderStatus(v1.OrderStatus_value[o.Status]),
		TotalCents: o.TotalCents, Currency: o.Currency, UpdatedAt: o.UpdatedAt.Format(time.RFC3339),
	}, nil
}
