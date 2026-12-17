package data

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"gomall/app/catalog/internal/biz"
	"gomall/pkg/outbox"

	"github.com/google/uuid"
)

type stockRepo struct{ ob *outbox.Client }

func NewStockRepo(ob *outbox.Client) biz.StockRepo { return &stockRepo{ob: ob} }

// A unique stock_orders row serializes create vs. release even when their
// envelope IDs differ. Its lifetime is not tied to inbox/outbox retention.
func (r *stockRepo) Reserve(ctx context.Context, tx biz.StockTx, order biz.StockOrder) error {
	result, err := tx.ExecContext(ctx, `INSERT INTO stock_orders (id,status,created_at) VALUES ($1,'reserved',NOW()) ON CONFLICT (id) DO NOTHING`, order.OrderID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}

	// Lock and validate every line before writing any. A business rejection
	// commits only the decision and outbox event; a technical error rolls back
	// both along with the inbox claim.
	for _, item := range order.Items {
		var available int64
		err := tx.QueryRowContext(ctx, `SELECT stock FROM products WHERE id=$1 FOR UPDATE`, item.ProductID).Scan(&available)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return r.reject(ctx, tx, order, item.ProductID, biz.ProductNotFound)
		case err != nil:
			return err
		case available < item.Quantity:
			return r.reject(ctx, tx, order, item.ProductID, biz.InsufficientStock)
		}
	}
	for _, item := range order.Items {
		if _, err := tx.ExecContext(ctx, `UPDATE products SET stock=stock-$2,updated_at=NOW() WHERE id=$1`, item.ProductID, item.Quantity); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO stock_reservations (id,order_id,product_id,quantity,status,created_at)
   VALUES ($1,$2,$3,$4,'reserved',NOW())`, uuid.New(), order.OrderID, item.ProductID, item.Quantity); err != nil {
			return err
		}
	}
	_, err = r.ob.Publish(ctx, tx, biz.TopicStockReserved, biz.StockReserved{StockOrder: order, ReservedAt: time.Now().UTC()})
	return err
}

func (r *stockRepo) reject(ctx context.Context, tx biz.StockTx, order biz.StockOrder, id uuid.UUID, reason string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE stock_orders SET status='rejected' WHERE id=$1`, order.OrderID); err != nil {
		return err
	}
	_, err := r.ob.Publish(ctx, tx, biz.TopicStockRejected, biz.StockRejected{StockOrder: order, ProductID: id, Reason: reason})
	return err
}

func (r *stockRepo) Release(ctx context.Context, tx biz.StockTx, id uuid.UUID) error {
	// A release arriving first installs a tombstone. On conflict only an active
	// reservation can transition to released, so later replays never add stock.
	result, err := tx.ExecContext(ctx, `INSERT INTO stock_orders (id,status,created_at) VALUES ($1,'released',NOW())
 ON CONFLICT (id) DO UPDATE SET status='released' WHERE stock_orders.status='reserved'`, id)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT product_id,quantity FROM stock_reservations WHERE order_id=$1 AND status='reserved' ORDER BY product_id`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	var items []biz.StockItem
	for rows.Next() {
		var item biz.StockItem
		if err := rows.Scan(&item.ProductID, &item.Quantity); err != nil {
			return err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, item := range items {
		res, err := tx.ExecContext(ctx, `UPDATE products SET stock=stock+$2,updated_at=NOW() WHERE id=$1`, item.ProductID, item.Quantity)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("stock: cannot restore missing product %s", item.ProductID)
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE stock_reservations SET status='released' WHERE order_id=$1 AND status='reserved'`, id)
	return err
}
