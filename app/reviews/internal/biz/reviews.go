package biz

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	orderv1 "gomall/api/order/v1"
	"gomall/pkg/orderread"
)

var (
	ErrInvalid    = errors.New("invalid review")
	ErrIneligible = errors.New("a delivered purchase of this product is required")
	ErrDuplicate  = errors.New("review already submitted")
	ErrNotFound   = errors.New("review not found")
)

type Input struct {
	OrderID uuid.UUID `json:"orderId"`
	Rating  int       `json:"rating"`
	Comment string    `json:"comment"`
}
type Review struct {
	ID          uuid.UUID `json:"id"`
	ProductID   uuid.UUID `json:"productId"`
	Rating      int       `json:"rating"`
	Comment     string    `json:"comment"`
	SubmittedAt time.Time `json:"submittedAt"`
}
type Summary struct {
	Count   int      `json:"count"`
	Average float64  `json:"average"`
	Reviews []Review `json:"reviews"`
}
type Repository interface {
	Insert(context.Context, uuid.UUID, string, Input) error
	Public(context.Context, uuid.UUID) (Summary, error)
	Pending(context.Context, string) ([]Review, error)
	Decide(context.Context, uuid.UUID, string, string) error
}
type OrderReader interface {
	Get(context.Context, uuid.UUID, string, string) (*orderv1.Order, error)
}
type Reviews struct {
	repo   Repository
	orders OrderReader
}

func New(repo Repository, orders OrderReader) *Reviews { return &Reviews{repo, orders} }

func (r *Reviews) Submit(ctx context.Context, product uuid.UUID, subject, token string, input Input) error {
	input.Comment = strings.TrimSpace(input.Comment)
	if product == uuid.Nil || input.OrderID == uuid.Nil || input.Rating < 1 || input.Rating > 5 || input.Comment == "" ||
		strings.ContainsRune(input.Comment, 0) || utf8.RuneCountInString(input.Comment) > 1000 {
		return ErrInvalid
	}
	if strings.TrimSpace(subject) == "" || strings.TrimSpace(token) == "" {
		return orderread.ErrUnauthorized
	}
	order, err := r.orders.Get(ctx, input.OrderID, subject, token)
	if errors.Is(err, orderread.ErrNotFound) {
		return ErrIneligible
	}
	if err != nil {
		return err
	}
	if order.GetId() != input.OrderID.String() || order.GetUserId() != subject || order.GetStatus() != orderv1.OrderStatus_DELIVERED {
		return ErrIneligible
	}
	for _, item := range order.GetItems() {
		sku, err := uuid.Parse(item.GetProductId())
		if err == nil && sku == product && item.GetQuantity() > 0 {
			return r.repo.Insert(ctx, product, subject, input)
		}
	}
	return ErrIneligible
}

func (r *Reviews) Public(ctx context.Context, id uuid.UUID) (Summary, error) {
	return r.repo.Public(ctx, id)
}
func (r *Reviews) Pending(ctx context.Context, moderator string) ([]Review, error) {
	return r.repo.Pending(ctx, moderator)
}
func (r *Reviews) Decide(ctx context.Context, id uuid.UUID, moderator, decision string) error {
	if decision != "approved" && decision != "rejected" {
		return ErrInvalid
	}
	return r.repo.Decide(ctx, id, moderator, decision)
}
