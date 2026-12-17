// Package biz defines a single parcel per paid order. No network carrier or
// customer address is used by the simulated label generator.
package biz

import (
	"context"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	"strings"
	"time"
)

var (
	ErrInvalid  = errors.New("invalid order confirmation")
	ErrNotFound = errors.New("shipment not found")
)

const (
	Confirmed = "order.confirmed"
	Created   = "shipment.created"
	Delivered = "shipment.delivered"
)

type Confirmation struct {
	OrderID uuid.UUID `json:"order_id"`
	UserID  string    `json:"user_id"`
}

type Event struct {
	Confirmation
	ShipmentID     uuid.UUID `json:"shipment_id"`
	TrackingNumber string    `json:"tracking_number"`
	OccurredAt     time.Time `json:"occurred_at"`
}

type TrackingEvent struct {
	Status string    `json:"status"`
	At     time.Time `json:"at"`
}

type Shipment struct {
	ID             uuid.UUID       `json:"id"`
	OrderID        uuid.UUID       `json:"orderId"`
	TrackingNumber string          `json:"trackingNumber"`
	Status         string          `json:"status"`
	Timeline       []TrackingEvent `json:"timeline"`
}

type Shipments interface {
	Create(context.Context, *sql.Tx, Confirmation, string) error
	ByOrder(context.Context, uuid.UUID, string) (Shipment, error)
	Deliver(context.Context, uuid.UUID) error
}

type SimulatedCarrier struct{}

// Label is pure and deterministic. A real carrier requires a separate
// idempotent dispatch step outside the subscriber's database transaction.
func (SimulatedCarrier) Label(order Confirmation) (string, error) {
	if order.OrderID == uuid.Nil || strings.TrimSpace(order.UserID) == "" || len(order.UserID) > 128 {
		return "", ErrInvalid
	}
	return "DEMO-" + order.OrderID.String(), nil
}
