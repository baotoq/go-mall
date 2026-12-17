package data

import (
	"context"
	"database/sql"

	"gomall/app/recommendation/internal/biz"
	"gomall/pkg/outbox"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

type Repository struct{ db *sql.DB }

func New(ctx context.Context, db *sql.DB, inbox *outbox.Client) (*Repository, error) {
	if _, err := db.ExecContext(ctx, `
 CREATE TABLE IF NOT EXISTS recommendation_orders (fingerprint bytea PRIMARY KEY CHECK(octet_length(fingerprint)=32));
 CREATE TABLE IF NOT EXISTS recommendation_pairs (
    lower_id uuid NOT NULL,
    upper_id uuid NOT NULL,
    purchases bigint NOT NULL CHECK (purchases>0),
    PRIMARY KEY(lower_id,upper_id),
    CHECK (lower_id<upper_id)
 );
 CREATE INDEX IF NOT EXISTS recommendation_pairs_by_upper ON recommendation_pairs(upper_id);
 `); err != nil {
		return nil, err
	}
	if err := inbox.Migrate(ctx); err != nil {
		return nil, err
	}
	return &Repository{db: db}, nil
}

func (r *Repository) Record(ctx context.Context, tx *sql.Tx, order biz.Order) error {
	// The fingerprint decision and pair counts are committed along with the inbox.
	decision, err := tx.ExecContext(ctx, "INSERT INTO recommendation_orders(fingerprint) VALUES ($1) ON CONFLICT DO NOTHING", order.Fingerprint[:])
	if err != nil {
		return err
	}
	count, err := decision.RowsAffected()
	if err != nil || count == 0 || len(order.Products) < 2 {
		return err
	}
	products := make([]string, 0, len(order.Products))
	for _, sku := range order.Products {
		products = append(products, sku.String())
	}
	// Fixed ordering gives concurrent multi-SKU updates a consistent lock order.
	// Unnest parameters rather than binding a separate statement per pair.
	_, err = tx.ExecContext(ctx, `WITH sku AS (SELECT unnest($1::uuid[]) AS id)
 INSERT INTO recommendation_pairs(lower_id,upper_id,purchases)
 SELECT a.id,b.id,1 FROM sku a JOIN sku b ON a.id<b.id ORDER BY a.id,b.id
 ON CONFLICT(lower_id,upper_id) DO UPDATE SET purchases=recommendation_pairs.purchases+1`, pq.Array(products))
	return err
}

func (r *Repository) Related(ctx context.Context, id uuid.UUID) ([]uuid.UUID, error) {
	rows, err := r.db.QueryContext(ctx, `
 SELECT other_id FROM (
   SELECT upper_id AS other_id,purchases FROM recommendation_pairs WHERE lower_id=$1 AND purchases>=2
   UNION ALL
   SELECT lower_id,purchases FROM recommendation_pairs WHERE upper_id=$1 AND purchases>=2
 ) ranked ORDER BY purchases DESC,other_id LIMIT $2`, id, biz.CandidateLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]uuid.UUID, 0, biz.CandidateLimit)
	for rows.Next() {
		var item uuid.UUID
		if err := rows.Scan(&item); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
