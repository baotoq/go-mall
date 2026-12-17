package data

import (
	"context"
	"database/sql"

	"gomall/app/wishlist/internal/biz"

	"github.com/google/uuid"
	_ "github.com/lib/pq"
)

type Repository struct{ db *sql.DB }

func New(ctx context.Context, db *sql.DB) (*Repository, error) {
	_, err := db.ExecContext(ctx, `
 CREATE TABLE IF NOT EXISTS wishlist_items (
 user_id text NOT NULL, product_id uuid NOT NULL, seq bigint GENERATED ALWAYS AS IDENTITY,
 PRIMARY KEY(user_id,product_id)
 );
 CREATE INDEX IF NOT EXISTS wishlist_items_owner_order ON wishlist_items(user_id,seq DESC);
 `)
	if err != nil {
		return nil, err
	}
	return &Repository{db: db}, nil
}

func (r *Repository) List(ctx context.Context, sub string, before int64) ([]biz.Entry, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT product_id,seq FROM wishlist_items
 WHERE user_id=$1 AND ($2::bigint=0 OR seq<$2) ORDER BY seq DESC LIMIT $3`, sub, before, biz.PageSize+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]biz.Entry, 0, biz.PageSize+1)
	for rows.Next() {
		var e biz.Entry
		if err := rows.Scan(&e.ProductID, &e.Seq); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (r *Repository) Contains(ctx context.Context, sub string, id uuid.UUID) (bool, error) {
	var saved bool
	err := r.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM wishlist_items WHERE user_id=$1 AND product_id=$2)", sub, id).Scan(&saved)
	return saved, err
}

func (r *Repository) Put(ctx context.Context, sub string, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, "INSERT INTO wishlist_items(user_id,product_id) VALUES($1,$2) ON CONFLICT(user_id,product_id) DO NOTHING", sub, id)
	return err
}

func (r *Repository) Remove(ctx context.Context, sub string, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, "DELETE FROM wishlist_items WHERE user_id=$1 AND product_id=$2", sub, id)
	return err
}
