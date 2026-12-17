package data

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"gomall/app/notification/internal/biz"
	"gomall/app/notification/internal/data/ent/schema"
	"gomall/pkg/id"
	"gomall/pkg/outbox"

	_ "github.com/lib/pq"
)

type Store struct {
	db      *sql.DB
	enabled map[string]bool
}

func New(ctx context.Context, db *sql.DB, ob *outbox.Client, channels map[string]bool) (*Store, error) {
	if err := schema.Migrate(ctx, db); err != nil {
		return nil, err
	}
	if err := ob.Migrate(ctx); err != nil {
		return nil, err
	}
	return &Store{db, channels}, nil
}

func (s *Store) List(ctx context.Context, subject string) ([]biz.Notice, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,topic,title,body,created_at FROM notifications
 WHERE user_id=$1 ORDER BY created_at DESC,id DESC LIMIT 50`, subject)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	notices := []biz.Notice{}
	for rows.Next() {
		var n biz.Notice
		if err := rows.Scan(&n.ID, &n.Topic, &n.Title, &n.Body, &n.CreatedAt); err != nil {
			return nil, err
		}
		notices = append(notices, n)
	}
	return notices, rows.Err()
}

// Receive runs inside the transactional inbox. No sends occur while handling
// the broker request. Business keys deduplicate equivalent event IDs/sources.
func (s *Store) Receive(ctx context.Context, tx *sql.Tx, msg outbox.Message) error {
	var e biz.Event
	if err := json.Unmarshal(msg.Payload, &e); err != nil {
		return err
	}
	e.Topic = msg.Topic
	if err := e.Normalize(); err != nil {
		return err
	}
	if e.Topic == biz.Welcome {
		if _, err := tx.ExecContext(ctx, `INSERT INTO notification_profiles(user_id,locale) VALUES($1,$2) ON CONFLICT DO NOTHING`, e.UserID, e.Locale); err != nil {
			return err
		}
		return s.create(ctx, tx, e)
	}

	// Serialize owner and payment updates for one order. A failure that arrives
	// before order.created stays pending instead of being dropped or guessed.
	if _, err := tx.ExecContext(ctx, `INSERT INTO notification_orders(order_id) VALUES($1) ON CONFLICT DO NOTHING`, e.OrderID); err != nil {
		return err
	}
	var owner string
	var confirmed, pending bool
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(user_id,''),confirmed,pending_failure FROM notification_orders WHERE order_id=$1 FOR UPDATE`, e.OrderID).Scan(&owner, &confirmed, &pending); err != nil {
		return err
	}
	if e.UserID != "" && owner != "" && e.UserID != owner {
		return errors.New("notification order owner conflict")
	}
	if owner == "" {
		owner = e.UserID
	}
	confirmed = confirmed || e.Topic == biz.Confirmed || e.Topic == biz.Shipped
	pending = (pending || e.Topic == biz.Failed) && !confirmed
	if _, err := tx.ExecContext(ctx, `UPDATE notification_orders SET user_id=NULLIF($2,''), confirmed=$3,pending_failure=$4 WHERE order_id=$1`, e.OrderID, owner, confirmed, pending && owner == ""); err != nil {
		return err
	}
	if pending && owner != "" {
		return s.create(ctx, tx, biz.Event{Topic: biz.Failed, UserID: owner, OrderID: e.OrderID})
	}
	if e.Topic == biz.Created || e.Topic == biz.Failed {
		return nil
	}
	return s.create(ctx, tx, e)
}

func (s *Store) create(ctx context.Context, tx *sql.Tx, e biz.Event) error {
	var locale string
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT locale FROM notification_profiles WHERE user_id=$1),'en')`, e.UserID).Scan(&locale); err != nil {
		return err
	}
	n := biz.Render(e, locale)
	n.ID = id.NewString()
	result, err := tx.ExecContext(ctx, `INSERT INTO notifications(id,user_id,topic,entity_id,title,body) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(user_id,topic,entity_id) DO NOTHING`, n.ID, e.UserID, e.Topic, e.OrderID, n.Title, n.Body)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count == 0 {
		return err
	}
	for _, channel := range []string{"email", "webhook"} {
		status := "local"
		if s.enabled[channel] {
			status = "queued"
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO notification_deliveries(id,notification_id,channel,status) VALUES($1,$2,$3,$4)`, id.NewString(), n.ID, channel, status); err != nil {
			return err
		}
	}
	return nil
}

// DeliverOne leases a durable delivery atomically. External I/O happens outside
// a DB transaction. A crashed worker's lease expires; its ID remains stable.
func (s *Store) DeliverOne(ctx context.Context, send func(context.Context, biz.Delivery) error) (bool, error) {
	var d biz.Delivery
	var attempt int
	err := s.db.QueryRowContext(ctx, `WITH candidate AS (
 SELECT id FROM notification_deliveries WHERE status IN ('queued','sending') AND next_attempt<=now()
 AND ((channel='email' AND $1) OR (channel='webhook' AND $2))
 ORDER BY next_attempt,id LIMIT 1 FOR UPDATE SKIP LOCKED)
 UPDATE notification_deliveries d SET status='sending',attempts=d.attempts+1,next_attempt=now()+INTERVAL '1 minute'
 FROM candidate c,notifications n WHERE c.id=d.id AND d.notification_id=n.id
 RETURNING d.id,d.channel,d.attempts,n.user_id,n.id,n.topic,n.title,n.body,n.created_at`, s.enabled["email"], s.enabled["webhook"]).Scan(&d.ID, &d.Channel, &attempt, &d.UserID, &d.Notice.ID, &d.Notice.Topic, &d.Notice.Title, &d.Notice.Body, &d.Notice.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	sendErr := send(ctx, d)
	status := "sent"
	if sendErr != nil {
		status = "queued"
		if attempt >= 5 {
			status = "failed"
		}
	}
	_, err = s.db.ExecContext(ctx, `UPDATE notification_deliveries SET status=$1,next_attempt=now()+(LEAST(300,5*power(2,LEAST(attempts,6)))*INTERVAL '1 second')
 WHERE id=$2 AND status='sending' AND attempts=$3`, status, d.ID, attempt)
	if err != nil {
		return true, err
	}
	if sendErr != nil {
		return true, fmt.Errorf("notification: %s delivery %s attempt %d unsuccessful", d.Channel, d.ID, attempt)
	}
	return true, nil
}
