// Package biz defines the wishlist repository contract.
package biz

import (
	"context"

	"github.com/google/uuid"
)

const PageSize = 24

type Entry struct {
	ProductID uuid.UUID `json:"product_id"`
	Seq       int64     `json:"-"`
}

type Repository interface {
	List(ctx context.Context, subject string, before int64) ([]Entry, error)
	Contains(ctx context.Context, subject string, product uuid.UUID) (bool, error)
	Put(ctx context.Context, subject string, product uuid.UUID) error
	Remove(ctx context.Context, subject string, product uuid.UUID) error
}
