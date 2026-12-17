package biz

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
)

type ShipmentEvent struct {
	OrderID    uuid.UUID `json:"order_id"`
	ShipmentID uuid.UUID `json:"shipment_id"`
	UserID     string    `json:"user_id"`
}

type ShipmentOrders interface {
	GetByID(context.Context, uuid.UUID) (*Order, error)
	UpdateStatus(context.Context, uuid.UUID, string) (*Order, error)
}

// ApplyShipment uses the existing compare-and-set order transitions. A
// delivered event is also evidence of dispatch, so out-of-order delivery
// can safely catch up through SHIPPED. A retry resumes at the persisted state.
func ApplyShipment(ctx context.Context, orders ShipmentOrders, event ShipmentEvent, delivered bool) error {
	if event.OrderID == uuid.Nil || event.ShipmentID == uuid.Nil || strings.TrimSpace(event.UserID) == "" {
		return nil
	}
	order, err := orders.GetByID(ctx, event.OrderID)
	if err != nil {
		return err
	}
	if order.UserID != event.UserID || order.Status == "CANCELLED" || order.Status == "DELIVERED" {
		return nil
	}
	if order.Status == "PAID" {
		order, err = orders.UpdateStatus(ctx, event.OrderID, "SHIPPED")
		if err != nil {
			return err
		}
	}
	if order.Status != "SHIPPED" {
		return errors.New("shipment before order confirmation")
	}
	if delivered {
		_, err = orders.UpdateStatus(ctx, event.OrderID, "DELIVERED")
	}
	return err
}
