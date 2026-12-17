package biz

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/google/uuid"
)

const (
	TopicOrderCreated  = "order.created"
	TopicStockReserved = "stock.reserved"
	TopicStockRejected = "stock.rejected"
	TopicStockRelease  = "stock.release"
	InsufficientStock  = "INSUFFICIENT_STOCK"
	ProductNotFound    = "PRODUCT_NOT_FOUND"
)

type StockItem struct {
	ProductID uuid.UUID `json:"product_id"`
	Quantity  int64     `json:"quantity"`
}

type StockOrder struct {
	OrderID            uuid.UUID   `json:"order_id"`
	WorkflowInstanceID string      `json:"workflow_instance_id,omitempty"`
	Items              []StockItem `json:"items"`
}

type StockReserved struct {
	StockOrder
	ReservedAt time.Time `json:"reserved_at"`
}

type StockRejected struct {
	StockOrder
	Reason    string    `json:"reason"`
	ProductID uuid.UUID `json:"product_id"`
}

// StockTx is owned by the inbox, including commit and rollback. The repository
// cannot commit a stock mutation independently of the message that caused it.
type StockTx interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

type StockRepo interface {
	Reserve(context.Context, StockTx, StockOrder) error
	Release(context.Context, StockTx, uuid.UUID) error
}

type StockUsecase struct{ repo StockRepo }

func NewStockUsecase(repo StockRepo) *StockUsecase { return &StockUsecase{repo: repo} }

func (uc *StockUsecase) Reserve(ctx context.Context, tx StockTx, order StockOrder) error {
	if order.OrderID == uuid.Nil || len(order.Items) == 0 {
		return errors.New("stock: missing order ID or items")
	}
	// All transactions lock product rows in the same order. Repeated SKU lines
	// must compete for their combined quantity, not the same initial stock.
	quantities := make(map[uuid.UUID]int64, len(order.Items))
	for _, item := range order.Items {
		if item.ProductID == uuid.Nil || item.Quantity <= 0 || item.Quantity > math.MaxInt64-quantities[item.ProductID] {
			return errors.New("stock: invalid product ID or quantity")
		}
		quantities[item.ProductID] += item.Quantity
	}
	order.Items = make([]StockItem, 0, len(quantities))
	for id, qty := range quantities {
		order.Items = append(order.Items, StockItem{ProductID: id, Quantity: qty})
	}
	slices.SortFunc(order.Items, func(a, b StockItem) int { return bytes.Compare(a.ProductID[:], b.ProductID[:]) })
	return uc.repo.Reserve(ctx, tx, order)
}

func (uc *StockUsecase) Release(ctx context.Context, tx StockTx, id uuid.UUID) error {
	if id == uuid.Nil {
		return errors.New("stock: missing order ID")
	}
	return uc.repo.Release(ctx, tx, id)
}
