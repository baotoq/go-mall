// Package biz defines the return eligibility and refund allocation policy.
package biz

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"math/big"
	"slices"

	v1 "gomall/api/order/v1"
	"gomall/pkg/refunds"

	"github.com/google/uuid"
)

var (
	ErrInvalid  = errors.New("invalid return")
	ErrConflict = errors.New("not eligible or state conflict")
	ErrNotFound = errors.New("return not found")
)

const (
	Requested = "REQUESTED"
	Approved  = "APPROVED"
	Received  = "RECEIVED"
	Refunded  = "REFUNDED"
)

type Item struct {
	ProductID uuid.UUID `json:"product_id"`
	Quantity  int32     `json:"quantity"`
}
type Input struct {
	OrderID uuid.UUID `json:"order_id"`
	Items   []Item    `json:"items"`
}
type Return struct {
	ID uuid.UUID `json:"id"`
	Input
	Status   string `json:"status"`
	Amount   int64  `json:"amount_cents"`
	Currency string `json:"currency"`
}

type Orders interface {
	Get(context.Context, uuid.UUID, string, string) (*v1.Order, error)
}
type Store interface {
	Request(context.Context, uuid.UUID, string, Input, *v1.Order) (Return, error)
	ByID(context.Context, uuid.UUID, string) (Return, error)
	Advance(context.Context, uuid.UUID, string, string) error
	Confirm(context.Context, *sql.Tx, refunds.Receipt) error
}

func (i Input) Validate() error {
	if i.OrderID == uuid.Nil || len(i.Items) == 0 || len(i.Items) > 100 {
		return ErrInvalid
	}
	seen := map[uuid.UUID]bool{}
	for _, item := range i.Items {
		if item.Quantity <= 0 || item.ProductID == uuid.Nil || seen[item.ProductID] {
			return ErrInvalid
		}
		seen[item.ProductID] = true
	}
	return nil
}

type line struct{ price, units, offset int64 }

// Quote partitions the charged amount (including tax, discount and original
// shipping) across purchased units in deterministic product-ID order.
// Differences of cumulative floors preserve the last cent on split returns.
// Never multiply large amounts in int64, nor accept shopper-provided prices.
func Quote(o *v1.Order, items []Item, prior map[uuid.UUID]int64) (int64, error) {
	if o.GetStatus() != v1.OrderStatus_DELIVERED || o.TotalCents <= 0 || len(o.Currency) != 3 {
		return 0, ErrConflict
	}
	orderID, err := uuid.Parse(o.Id)
	if err != nil {
		return 0, ErrConflict
	}
	if err = (Input{orderID, items}).Validate(); err != nil {
		return 0, err
	}
	lines := map[uuid.UUID]line{}
	var ids []uuid.UUID
	var gross int64
	for _, row := range o.Items {
		sku, e := uuid.Parse(row.GetProductId())
		if e != nil || sku == uuid.Nil || row.Currency != o.Currency || row.Quantity <= 0 || row.PriceCents <= 0 || row.PriceCents > (math.MaxInt64-gross)/int64(row.Quantity) {
			return 0, ErrConflict
		}
		l, ok := lines[sku]
		if ok && l.price != row.PriceCents {
			return 0, ErrConflict
		}
		if !ok {
			ids = append(ids, sku)
		}
		l.price = row.PriceCents
		l.units += int64(row.Quantity)
		lines[sku] = l
		gross += row.PriceCents * int64(row.Quantity)
	}
	if gross == 0 || o.SubtotalCents != 0 && o.SubtotalCents != gross {
		return 0, ErrConflict
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	var offset int64
	for _, id := range ids {
		l := lines[id]
		l.offset = offset
		lines[id] = l
		offset += l.units * l.price
	}
	floor := func(value int64) int64 {
		n := new(big.Int).Mul(big.NewInt(value), big.NewInt(o.TotalCents))
		return n.Quo(n, big.NewInt(gross)).Int64()
	}
	var total int64
	for _, item := range items {
		l := lines[item.ProductID]
		used := prior[item.ProductID]
		qty := int64(item.Quantity)
		if used < 0 || used > l.units-qty {
			return 0, ErrConflict
		}
		start := l.offset + l.price*used
		total += floor(start+l.price*qty) - floor(start)
	}
	if total <= 0 {
		return 0, ErrConflict
	}
	return total, nil
}
