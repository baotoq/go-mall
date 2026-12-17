package biz

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

// ApplyStockResult checks both correlation keys before mutating an order or
// waking a workflow. A repeated reservation still returns true for a pending
// checkout: the previous database write may have succeeded but RaiseEvent failed.
func (uc *OrderUsecase) ApplyStockResult(ctx context.Context, event StockResult) (bool, error) {
	id, err := uuid.Parse(event.OrderID)
	if err != nil {
		return false, fmt.Errorf("stock: invalid order id: %w", err)
	}
	order, err := uc.repo.GetByID(ctx, id)
	if err != nil {
		return false, err
	}
	if order.WorkflowInstanceID != event.WorkflowInstanceID {
		return false, fmt.Errorf("stock: workflow does not match order %s", id)
	}
	if order.Status != "PENDING" {
		return false, nil
	}
	if event.Reserved {
		if !order.StockReserved {
			if err := uc.repo.RecordReservation(ctx, id); err != nil {
				return false, err
			}
		}
	} else if order.StockReserved {
		return false, fmt.Errorf("stock: conflicting decision for order %s", id)
	} else if order.WorkflowInstanceID == "" {
		_, err = uc.Cancel(ctx, id)
		return false, err
	}
	return order.WorkflowInstanceID != "", nil
}
