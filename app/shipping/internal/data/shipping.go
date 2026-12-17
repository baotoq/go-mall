package data

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"gomall/app/shipping/internal/biz"
	"gomall/app/shipping/internal/data/ent/schema"
	"gomall/pkg/id"
	"gomall/pkg/outbox"

	"github.com/google/uuid"
	_ "github.com/lib/pq"
)

type Store struct {
	db     *sql.DB
	events *outbox.Client
}

func New(ctx context.Context, db *sql.DB, events *outbox.Client) (*Store, error) {
	if err := schema.Migrate(ctx, db); err != nil {
		return nil, err
	}
	if err := events.Migrate(ctx); err != nil {
		return nil, err
	}
	return &Store{db, events}, nil
}

// Create runs within SubscribeTx. An order has one parcel even if confirmation
// is replayed with another CloudEvent ID after inbox retention expires.
func (s *Store) Create(ctx context.Context, tx *sql.Tx, order biz.Confirmation, label string) error {
	parcel := id.New()
	result, err := tx.ExecContext(ctx, `INSERT INTO shipping_shipments(id,order_id,user_id,tracking_number,status)
 VALUES($1,$2,$3,$4,'SHIPPED') ON CONFLICT(order_id) DO NOTHING`, parcel, order.OrderID, order.UserID, label)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	return s.record(ctx, tx, biz.Created, "SHIPPED", biz.Event{Confirmation: order, ShipmentID: parcel, TrackingNumber: label})
}

func (s *Store) record(ctx context.Context, tx *sql.Tx, topic, status string, event biz.Event) error {
	event.OccurredAt = time.Now().UTC()
	_, err := tx.ExecContext(ctx, `INSERT INTO shipping_tracking_events(shipment_id,status,occurred_at) VALUES($1,$2,$3)`, event.ShipmentID, status, event.OccurredAt)
	if err != nil {
		return err
	}
	_, err = s.events.Publish(ctx, tx, topic, event, outbox.WithMessageID(event.ShipmentID.String()+":"+topic))
	return err
}

func (s *Store) Deliver(ctx context.Context, parcel uuid.UUID) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	evt := biz.Event{ShipmentID: parcel}
	err = tx.QueryRowContext(ctx, `UPDATE shipping_shipments SET status='DELIVERED'
 WHERE id=$1 AND status='SHIPPED' RETURNING order_id,user_id,tracking_number`, parcel).Scan(&evt.OrderID, &evt.UserID, &evt.TrackingNumber)
	if errors.Is(err, sql.ErrNoRows) {
		var exists bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM shipping_shipments WHERE id=$1 AND status='DELIVERED')", parcel).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return biz.ErrNotFound
		}
		return nil
	}
	if err != nil {
		return err
	}
	if err = s.record(ctx, tx, biz.Delivered, "DELIVERED", evt); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ByOrder(ctx context.Context, order uuid.UUID, owner string) (biz.Shipment, error) {
	var result biz.Shipment
	rows, err := s.db.QueryContext(ctx, `SELECT s.id,s.order_id,s.tracking_number,s.status,e.status,e.occurred_at
 FROM shipping_shipments s JOIN shipping_tracking_events e ON s.id=e.shipment_id
 WHERE s.order_id=$1 AND s.user_id=$2 ORDER BY CASE e.status WHEN 'SHIPPED' THEN 0 ELSE 1 END`, order, owner)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var event biz.TrackingEvent
		if err = rows.Scan(&result.ID, &result.OrderID, &result.TrackingNumber, &result.Status, &event.Status, &event.At); err != nil {
			return result, err
		}
		result.Timeline = append(result.Timeline, event)
	}
	if err = rows.Err(); err != nil {
		return result, err
	}
	if len(result.Timeline) == 0 {
		return result, biz.ErrNotFound
	}
	return result, nil
}
