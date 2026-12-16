package service

import (
	"context"

	v1 "gomall/api/order/v1"
	"gomall/app/order/internal/biz"

	kratosJWT "github.com/go-kratos/kratos/contrib/middleware/jwt/v3"
	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
)

func orderSubject(ctx context.Context) (string, error) {
	if claims, ok := kratosJWT.FromContext(ctx); ok {
		if subject, err := claims.GetSubject(); err == nil && subject != "" {
			return subject, nil
		}
	}
	return "", kratosJWT.ErrTokenInvalid
}

func (s *OrderService) ownedOrder(ctx context.Context, rawID string) (*biz.Order, error) {
	subject, err := orderSubject(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(rawID)
	if err != nil {
		return nil, errors.BadRequest(v1.ErrorReason_INVALID_ARGUMENT.String(), "invalid id")
	}
	order, err := s.uc.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if order.UserID != subject {
		return nil, biz.ErrOrderNotFound
	}
	return order, nil
}
