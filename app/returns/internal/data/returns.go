package data

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	v1 "gomall/api/order/v1"
	"gomall/app/returns/internal/biz"
	"gomall/app/returns/internal/data/ent/schema"
	"gomall/pkg/outbox"
	"gomall/pkg/refunds"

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

func (s *Store) Request(ctx context.Context, key uuid.UUID, owner string, input biz.Input, order *v1.Order) (biz.Return, error) {
	var result biz.Return
	if key == uuid.Nil || owner == "" || input.Validate() != nil {
		return result, biz.ErrInvalid
	}
	if order.GetUserId() != owner || input.OrderID.String() != order.GetId() {
		return result, biz.ErrNotFound
	}
	payment, err := uuid.Parse(order.PaymentId)
	if err != nil || payment == uuid.Nil {
		return result, biz.ErrConflict
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	// Lock idempotency key first and order second. Separate lock namespaces
	// prevent cyclic waits and serialize concurrent requests for the same SKU.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(261,hashtext($1))`, owner+":"+key.String()); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(262,hashtext($1))`, input.OrderID.String()); err != nil {
		return result, err
	}
	var existing uuid.UUID
	err = tx.QueryRowContext(ctx, "SELECT id FROM return_request WHERE user_id=$1 AND request_key=$2", owner, key).Scan(&existing)
	if err == nil {
		result, err = read(ctx, tx, existing, owner)
		if err != nil {
			return result, err
		}
		if result.OrderID != input.OrderID || !same(result.Items, input.Items) {
			return biz.Return{}, biz.ErrConflict
		}
		return result, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	prior := map[uuid.UUID]int64{}
	rows, err := tx.QueryContext(ctx, `SELECT i.product_id,sum(i.quantity) FROM return_item i JOIN return_request r ON i.return_id=r.id WHERE r.order_id=$1 GROUP BY i.product_id`, input.OrderID)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var sku uuid.UUID
		var qty int64
		if err = rows.Scan(&sku, &qty); err != nil {
			return result, err
		}
		prior[sku] = qty
	}
	if err = rows.Err(); err != nil {
		return result, err
	}
	amount, err := biz.Quote(order, input.Items, prior)
	if err != nil {
		return result, err
	}
	result = biz.Return{ID: uuid.New(), Input: input, Status: biz.Requested, Amount: amount, Currency: order.Currency}
	_, err = tx.ExecContext(ctx, `INSERT INTO return_request(id,order_id,payment_id,user_id,request_key,status,amount_cents,currency,updated_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,now())`, result.ID, input.OrderID, payment, owner, key, result.Status, amount, order.Currency)
	if err != nil {
		return result, err
	}
	for _, item := range input.Items {
		if _, err = tx.ExecContext(ctx, `INSERT INTO return_item(return_id,product_id,quantity) VALUES($1,$2,$3)`, result.ID, item.ProductID, item.Quantity); err != nil {
			return result, err
		}
	}
	return result, tx.Commit()
}

func same(a, b []biz.Item) bool {
	if len(a) != len(b) {
		return false
	}
	for _, item := range a {
		if !slices.Contains(b, item) {
			return false
		}
	}
	return true
}

type reader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func (s *Store) ByID(ctx context.Context, id uuid.UUID, owner string) (biz.Return, error) {
	return read(ctx, s.db, id, owner)
}
func read(ctx context.Context, db reader, id uuid.UUID, owner string) (biz.Return, error) {
	r := biz.Return{ID: id}
	err := db.QueryRowContext(ctx, `SELECT order_id,status,amount_cents,currency FROM return_request WHERE id=$1 AND user_id=$2`, id, owner).Scan(&r.OrderID, &r.Status, &r.Amount, &r.Currency)
	if errors.Is(err, sql.ErrNoRows) {
		return r, biz.ErrNotFound
	}
	if err != nil {
		return r, err
	}
	rows, err := db.QueryContext(ctx, "SELECT product_id,quantity FROM return_item WHERE return_id=$1 ORDER BY product_id", id)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var item biz.Item
		if err = rows.Scan(&item.ProductID, &item.Quantity); err != nil {
			return r, err
		}
		r.Items = append(r.Items, item)
	}
	return r, rows.Err()
}

func (s *Store) Advance(ctx context.Context, id uuid.UUID, target, actor string) error {
	if strings.TrimSpace(actor) == "" || len(actor) > 128 {
		return biz.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	req := refunds.Request{ReturnID: id}
	var status string
	err = tx.QueryRowContext(ctx, `SELECT status,order_id,payment_id,user_id,amount_cents,currency FROM return_request WHERE id=$1 FOR UPDATE`, id).
		Scan(&status, &req.OrderID, &req.PaymentID, &req.UserID, &req.Amount, &req.Currency)
	if errors.Is(err, sql.ErrNoRows) {
		return biz.ErrNotFound
	}
	if err != nil {
		return err
	}
	switch target {
	case biz.Approved:
		if status != biz.Requested {
			return nil
		} // a later state already proves approval
		_, err = tx.ExecContext(ctx, `UPDATE return_request SET status='APPROVED',approved_by=$1,updated_at=now() WHERE id=$2`, actor, id)
	case biz.Received:
		if status == biz.Received || status == biz.Refunded {
			return nil
		}
		if status != biz.Approved {
			return biz.ErrConflict
		}
		_, err = tx.ExecContext(ctx, `UPDATE return_request SET status='RECEIVED',received_by=$1,updated_at=now() WHERE id=$2`, actor, id)
		if err == nil {
			_, err = s.events.Publish(ctx, tx, refunds.Requested, req, outbox.WithMessageID(id.String()+":"+refunds.Requested))
		}
	default:
		return biz.ErrConflict
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Confirm executes within SubscribeTx. A mismatched or stale receipt cannot
// advance an unrelated request even when the outer event ID is different.
func (s *Store) Confirm(ctx context.Context, tx *sql.Tx, r refunds.Receipt) error {
	if !r.Valid() || strings.TrimSpace(r.Reference) == "" || len(r.Reference) > 255 {
		return nil
	}
	result, err := tx.ExecContext(ctx, `UPDATE return_request SET status='REFUNDED',updated_at=now()
 WHERE id=$1 AND status='RECEIVED' AND order_id=$2 AND payment_id=$3 AND user_id=$4 AND amount_cents=$5 AND currency=$6`,
		r.ReturnID, r.OrderID, r.PaymentID, r.UserID, r.Amount, r.Currency)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO refund_link(return_id,refund_reference) VALUES($1,$2)", r.ReturnID, r.Reference)
	return err
}
