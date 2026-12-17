package data

import (
	"context"
	"database/sql"
	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"gomall/app/reviews/internal/biz"
	"gomall/app/reviews/internal/data/ent/schema"
	"gomall/pkg/id"
)

type Store struct{ db *sql.DB }

func New(ctx context.Context, db *sql.DB) (*Store, error) {
	if err := schema.Migrate(ctx, db); err != nil {
		return nil, err
	}
	return &Store{db}, nil
}
func (s *Store) Insert(ctx context.Context, product uuid.UUID, author string, input biz.Input) error {
	result, err := s.db.ExecContext(ctx, `INSERT INTO product_reviews(id,order_id,product_id,author_id,rating,comment,status,submitted_at)
 VALUES($1,$2,$3,$4,$5,$6,'pending',NOW()) ON CONFLICT(author_id,product_id) DO NOTHING`, id.New(), input.OrderID, product, author, input.Rating, input.Comment)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return biz.ErrDuplicate
	}
	return err
}

// Window functions compute the aggregate over all approved reviews, not just
// the returned page. Neither author nor order identifiers are selected.
func (s *Store) Public(ctx context.Context, product uuid.UUID) (biz.Summary, error) {
	summary := biz.Summary{Reviews: []biz.Review{}}
	rows, err := s.db.QueryContext(ctx, `SELECT id,product_id,rating,comment,submitted_at,
 COUNT(*) OVER (), (AVG(rating) OVER ())::float8
 FROM product_reviews WHERE product_id=$1 AND status='approved'
 ORDER BY submitted_at DESC,id DESC LIMIT 20`, product)
	if err != nil {
		return summary, err
	}
	defer rows.Close()
	for rows.Next() {
		var r biz.Review
		if err = rows.Scan(&r.ID, &r.ProductID, &r.Rating, &r.Comment, &r.SubmittedAt, &summary.Count, &summary.Average); err != nil {
			return summary, err
		}
		summary.Reviews = append(summary.Reviews, r)
	}
	return summary, rows.Err()
}
func (s *Store) Pending(ctx context.Context, moderator string) ([]biz.Review, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,product_id,rating,comment,submitted_at FROM product_reviews
 WHERE status='pending' AND author_id<>$1 ORDER BY submitted_at,id LIMIT 50`, moderator)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []biz.Review{}
	for rows.Next() {
		var r biz.Review
		if err = rows.Scan(&r.ID, &r.ProductID, &r.Rating, &r.Comment, &r.SubmittedAt); err != nil {
			return nil, err
		}
		result = append(result, r)
	}
	return result, rows.Err()
}
func (s *Store) Decide(ctx context.Context, review uuid.UUID, moderator, decision string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE product_reviews SET status=$1,moderator_id=$2,moderated_at=NOW()
 WHERE id=$3 AND status='pending' AND author_id<>$2`, decision, moderator, review)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return biz.ErrNotFound
	}
	return err
}
