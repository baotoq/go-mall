package data

import (
	"context"
	"database/sql"
	"time"

	"gomall/app/reporting/internal/biz"
	"gomall/pkg/outbox"

	"github.com/lib/pq"
)

type Store struct{ db *sql.DB }

func New(ctx context.Context, db *sql.DB, inbox *outbox.Client) (*Store, error) {
	if _, err := db.ExecContext(ctx, `
 CREATE TABLE IF NOT EXISTS reporting_orders (
  key bytea PRIMARY KEY CHECK(octet_length(key)=32),
  confirmed_at timestamptz NOT NULL,
  currency varchar(3) NOT NULL,
  total bigint NOT NULL CHECK(total>=0)
 );
 CREATE INDEX IF NOT EXISTS reporting_orders_by_time ON reporting_orders(confirmed_at);
 CREATE TABLE IF NOT EXISTS reporting_order_products (
  order_key bytea NOT NULL REFERENCES reporting_orders(key) ON DELETE CASCADE,
  product_id uuid NOT NULL,
  quantity bigint NOT NULL CHECK(quantity>0),
  PRIMARY KEY(order_key,product_id)
 );
 CREATE TABLE IF NOT EXISTS reporting_refunds (
  key bytea PRIMARY KEY CHECK(octet_length(key)=32),
  order_key bytea NOT NULL CHECK(octet_length(order_key)=32),
  currency varchar(3) NOT NULL,
  total bigint NOT NULL CHECK(total>0)
 );
 CREATE INDEX IF NOT EXISTS reporting_refunds_by_order ON reporting_refunds(order_key,currency);
 `); err != nil {
		return nil, err
	}
	if err := inbox.Migrate(ctx); err != nil {
		return nil, err
	}
	return &Store{db}, nil
}

func (s *Store) RecordOrder(ctx context.Context, tx *sql.Tx, o biz.Order) error {
	inserted, err := tx.ExecContext(ctx, `INSERT INTO reporting_orders(key,confirmed_at,currency,total) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, o.Key[:], o.At, o.Currency, o.Total)
	if err != nil {
		return err
	}
	n, err := inserted.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	skus := make([]string, 0, len(o.Units))
	quantities := make([]int64, 0, len(o.Units))
	for id, qty := range o.Units {
		skus = append(skus, id.String())
		quantities = append(quantities, qty)
	}
	_, err = tx.ExecContext(ctx, `
 INSERT INTO reporting_order_products(order_key,product_id,quantity)
 SELECT $1,sku,qty FROM unnest($2::uuid[],$3::bigint[]) t(sku,qty)
 `, o.Key[:], pq.Array(skus), pq.Array(quantities))
	return err
}

func (s *Store) RecordRefund(ctx context.Context, tx *sql.Tx, r biz.Refund) error {
	// Refunds can arrive before order.confirmed, hence no FK to reporting_orders.
	_, err := tx.ExecContext(ctx, `INSERT INTO reporting_refunds(key,order_key,currency,total) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, r.Key[:], r.OrderKey[:], r.Currency, r.Total)
	return err
}

func (s *Store) Commerce(ctx context.Context, from, to time.Time) (biz.Report, error) {
	result := biz.Report{From: from.Format(time.DateOnly), To: to.Format(time.DateOnly), Totals: []biz.CurrencyTotals{}, TopProducts: []biz.TopProduct{}, ConversionUnavailable: "no storefront visit denominator"}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	result.Totals, err = totals(ctx, tx, from, to)
	if err != nil {
		return result, err
	}
	result.TopProducts, err = top(ctx, tx, from, to)
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}

func totals(ctx context.Context, tx *sql.Tx, from, to time.Time) ([]biz.CurrencyTotals, error) {
	rows, err := tx.QueryContext(ctx, `
 WITH orders AS (
  SELECT key,currency,total FROM reporting_orders WHERE confirmed_at >= $1 AND confirmed_at < $2
 ), by_order AS (
  SELECT o.key,SUM(r.total) AS total FROM orders o
  JOIN reporting_refunds r ON r.order_key=o.key AND r.currency=o.currency GROUP BY o.key
 )
 SELECT o.currency, count(*)::text, count(r.key)::text, sum(o.total)::text,
        coalesce(sum(r.total),0)::text, (sum(o.total)-coalesce(sum(r.total),0))::text,
        round(avg(o.total))::text, round(count(r.key)::numeric/count(*),4)::text
 FROM orders o LEFT JOIN by_order r ON r.key=o.key GROUP BY o.currency ORDER BY o.currency
 `, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []biz.CurrencyTotals{}
	for rows.Next() {
		var row biz.CurrencyTotals
		if err := rows.Scan(&row.Currency, &row.ConfirmedOrders, &row.OrdersWithRefund, &row.Gross, &row.Refunded, &row.Net, &row.AverageOrder, &row.RefundRate); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func top(ctx context.Context, tx *sql.Tx, from, to time.Time) ([]biz.TopProduct, error) {
	rows, err := tx.QueryContext(ctx, `
 WITH counts AS (
  SELECT o.currency,p.product_id,sum(p.quantity) AS units
  FROM reporting_orders o JOIN reporting_order_products p ON p.order_key=o.key
  WHERE o.confirmed_at >= $1 AND o.confirmed_at < $2 GROUP BY o.currency,p.product_id
 ), ranked AS (
  SELECT *,ROW_NUMBER() OVER(PARTITION BY currency ORDER BY units DESC,product_id) AS rank FROM counts
 )
 SELECT currency,product_id,units::text FROM ranked WHERE rank <= 10 ORDER BY currency,rank
 `, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []biz.TopProduct{}
	for rows.Next() {
		var row biz.TopProduct
		if err := rows.Scan(&row.Currency, &row.ProductID, &row.ConfirmedUnits); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}
