// Package biz defines the aggregate-only co-purchase contract.
package biz

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/google/uuid"
)

const TopicOrderConfirmed = "order.confirmed"
const CandidateLimit = 12

// A pair projection grows quadratically. Bound it independently of the transport.
const MaxUniqueProducts = 200

type Order struct {
	Fingerprint [sha256.Size]byte
	Products    []uuid.UUID
}

type Repository interface {
	Record(context.Context, *sql.Tx, Order) error
	Related(context.Context, uuid.UUID) ([]uuid.UUID, error)
}

func DecodeConfirmed(raw json.RawMessage) (Order, error) {
	// Don't deserialize customer identifiers or any other order data.
	var e struct {
		ID    uuid.UUID `json:"order_id"`
		Items []struct {
			ID uuid.UUID `json:"product_id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &e); err != nil {
		return Order{}, errors.New("invalid confirmed order payload")
	}
	if e.ID == uuid.Nil || len(e.Items) == 0 {
		return Order{}, errors.New("missing order ID or items")
	}
	seen := make(map[uuid.UUID]struct{})
	for _, item := range e.Items {
		if item.ID == uuid.Nil {
			return Order{}, errors.New("missing product ID")
		}
		seen[item.ID] = struct{}{}
		if len(seen) > MaxUniqueProducts {
			return Order{}, errors.New("too many distinct products")
		}
	}
	result := Order{Fingerprint: sha256.Sum256(e.ID[:]), Products: make([]uuid.UUID, 0, len(seen))}
	for id := range seen {
		result.Products = append(result.Products, id)
	}
	slices.SortFunc(result.Products, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return result, nil
}
