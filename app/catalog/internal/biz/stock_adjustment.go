package biz

import (
	"context"
	"math"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
)

var (
	ErrAdjustmentInput       = errors.BadRequest("INVALID_STOCK_ADJUSTMENT", "provide a valid operation UUID and a nonzero signed stock delta")
	ErrAdjustmentConflict    = errors.Conflict("STOCK_OPERATION_CONFLICT", "this operation ID was already used for a different stock adjustment")
	ErrAdjustmentBalance     = errors.Conflict("STOCK_BALANCE_OUT_OF_RANGE", "adjustment would put available stock outside the allowed range")
	ErrAdjustmentUnavailable = errors.ServiceUnavailable("STOCK_ADJUSTMENT_UNAVAILABLE", "stock adjustment unavailable")
)

type StockAdjustment struct {
	OperationID uuid.UUID `json:"operation_id"`
	Delta       int64     `json:"delta"`
}

type StockAdjustmentResult struct {
	OperationID uuid.UUID `json:"operation_id"`
	Stock       int64     `json:"stock"`
}

type stockAdjuster interface {
	ApplyStockAdjustment(context.Context, uuid.UUID, StockAdjustment) (StockAdjustmentResult, error)
}

func (uc *ProductUsecase) AdjustStock(ctx context.Context, product uuid.UUID, request StockAdjustment) (StockAdjustmentResult, error) {
	if product == uuid.Nil || request.OperationID == uuid.Nil || request.Delta == 0 || request.Delta < -math.MaxInt32 || request.Delta > math.MaxInt32 {
		return StockAdjustmentResult{}, ErrAdjustmentInput
	}
	repo, ok := uc.repo.(stockAdjuster)
	if !ok {
		return StockAdjustmentResult{}, ErrAdjustmentUnavailable
	}
	after, err := repo.ApplyStockAdjustment(ctx, product, request)
	if err == nil {
		uc.detailCache.Invalidate(product)
	}
	return after, err
}
