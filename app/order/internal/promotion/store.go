package promotion

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

type Store struct{ db *sql.DB }

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// Migrate runs after the Order table is available. Coupon rules are immutable;
// issue a fresh code to change a rule instead of altering accepted quotes.
func (s *Store) Migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS promotion_rules (
    id uuid PRIMARY KEY,
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    fixed_cents bigint NOT NULL CHECK (fixed_cents >= 0),
    basis_points bigint NOT NULL CHECK (basis_points BETWEEN 0 AND 10000),
    minimum_cents bigint NOT NULL CHECK (minimum_cents >= 0),
    CHECK ((fixed_cents > 0) <> (basis_points > 0))
);
CREATE TABLE IF NOT EXISTS promotion_coupons (
    code text PRIMARY KEY CHECK (code ~ '^[A-Z0-9][A-Z0-9_-]{2,31}$'),
    rule_id uuid NOT NULL UNIQUE REFERENCES promotion_rules(id),
    starts_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL CHECK (expires_at > starts_at),
    total_limit bigint NOT NULL CHECK (total_limit > 0),
    per_buyer_limit bigint NOT NULL CHECK (per_buyer_limit > 0 AND per_buyer_limit <= total_limit)
);
CREATE TABLE IF NOT EXISTS promotion_redemptions (
    coupon_code text NOT NULL REFERENCES promotion_coupons(code),
    order_id uuid NOT NULL UNIQUE REFERENCES orders(id),
    user_id text NOT NULL CHECK (user_id <> ''),
    discount_cents bigint NOT NULL CHECK (discount_cents > 0),
    redeemed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    released_at timestamptz,
    PRIMARY KEY(coupon_code, order_id)
);
CREATE INDEX IF NOT EXISTS promotion_redemptions_active
    ON promotion_redemptions(coupon_code, user_id) WHERE released_at IS NULL;
`)
	return err
}

func (s *Store) Issue(ctx context.Context, r Rule) error {
	r.Code = Normalize(r.Code)
	if err := r.Validate(); err != nil {
		return err
	}
	// PostgreSQL stores timestamps at microsecond precision.
	r.StartsAt, r.ExpiresAt = r.StartsAt.Truncate(time.Microsecond), r.ExpiresAt.Truncate(time.Microsecond)
	if !r.ExpiresAt.After(r.StartsAt) {
		return ErrInvalidRule
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id := uuid.New()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO promotion_rules(id,currency,fixed_cents,basis_points,minimum_cents) VALUES ($1,$2,$3,$4,$5)`,
		id, r.Currency, r.FixedCents, r.BasisPoints, r.MinimumCents); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `
		INSERT INTO promotion_coupons(code,rule_id,starts_at,expires_at,total_limit,per_buyer_limit)
		VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (code) DO NOTHING`,
		r.Code, id, r.StartsAt, r.ExpiresAt, r.TotalLimit, r.PerBuyerLimit)
	if err != nil {
		return err
	}
	if rows, err := result.RowsAffected(); err != nil {
		return err
	} else if rows == 0 {
		return ErrDuplicate
	}
	return tx.Commit()
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

const selectRule = `
	SELECT c.code,r.currency,r.fixed_cents,r.basis_points,r.minimum_cents,
	       c.starts_at,c.expires_at,c.total_limit,c.per_buyer_limit
	  FROM promotion_coupons c JOIN promotion_rules r ON r.id=c.rule_id WHERE c.code=$1`

func getRule(ctx context.Context, q queryer, code string, lock bool) (Rule, error) {
	var r Rule
	query := selectRule
	if lock {
		query += " FOR UPDATE OF c"
	}
	err := q.QueryRowContext(ctx, query, code).Scan(&r.Code, &r.Currency, &r.FixedCents,
		&r.BasisPoints, &r.MinimumCents, &r.StartsAt, &r.ExpiresAt, &r.TotalLimit, &r.PerBuyerLimit)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrUnavailable
	}
	return r, err
}

func checkAvailability(ctx context.Context, q queryer, r Rule, user, currency string, subtotal int64) (int64, error) {
	var now time.Time
	var total, buyer int64
	if err := q.QueryRowContext(ctx, `
		SELECT clock_timestamp(),count(*),count(*) FILTER (WHERE user_id=$2)
		FROM promotion_redemptions WHERE coupon_code=$1 AND released_at IS NULL`,
		r.Code, user).Scan(&now, &total, &buyer); err != nil {
		return 0, err
	}
	if total >= r.TotalLimit || buyer >= r.PerBuyerLimit {
		return 0, ErrUnavailable
	}
	return r.Discount(currency, subtotal, now)
}

// Apply quotes an authenticated buyer's validated cart, without reserving
// capacity. Only Redeem makes that quote binding and rechecks all limits.
func (s *Store) Apply(ctx context.Context, code, user, currency string, subtotal int64) (int64, error) {
	if !ValidCode(code) || user == "" {
		return 0, ErrUnavailable
	}
	r, err := getRule(ctx, s.db, code, false)
	if err != nil {
		return 0, err
	}
	return checkAvailability(ctx, s.db, r, user, currency, subtotal)
}

// Redeem requires the same read-committed transaction as the inserted order.
// The coupon lock serializes contenders, and the next statement sees committed
// redemptions after a lock wait. Replaying the same matching row is a no-op.
func Redeem(ctx context.Context, tx *sql.Tx, code, user, currency string, subtotal, discount int64, orderID uuid.UUID) error {
	if !ValidCode(code) || user == "" || discount <= 0 || orderID == uuid.Nil {
		return ErrUnavailable
	}
	r, err := getRule(ctx, tx, code, true)
	if err != nil {
		return err
	}
	var priorUser string
	var priorAmount int64
	var released sql.NullTime
	err = tx.QueryRowContext(ctx, `
		SELECT user_id,discount_cents,released_at
		FROM promotion_redemptions WHERE coupon_code=$1 AND order_id=$2`, code, orderID).
		Scan(&priorUser, &priorAmount, &released)
	switch {
	case err == nil:
		if priorUser == user && priorAmount == discount && !released.Valid {
			return nil
		}
		return ErrUnavailable
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}

	amount, err := checkAvailability(ctx, tx, r, user, currency, subtotal)
	if err != nil {
		return err
	}
	if amount != discount {
		return ErrUnavailable
	}
	// Also acquire the order's actual owner from the caller transaction. A
	// successful insertion cannot be attributed to a different buyer.
	result, err := tx.ExecContext(ctx, `
		INSERT INTO promotion_redemptions(coupon_code,order_id,user_id,discount_cents)
		SELECT $1,id,user_id,$4 FROM orders WHERE id=$2 AND user_id=$3 AND status='PENDING'`, code, orderID, user, discount)
	if err != nil {
		return err
	}
	if rows, err := result.RowsAffected(); err != nil {
		return err
	} else if rows != 1 {
		return ErrUnavailable
	}
	return nil
}

// Release frees capacity only when Order has actually transitioned to
// CANCELLED in this transaction. Retain the original redemption for audit.
func Release(ctx context.Context, tx *sql.Tx, orderID uuid.UUID) error {
	_, err := tx.ExecContext(ctx, `UPDATE promotion_redemptions SET released_at=clock_timestamp()
		WHERE order_id=$1 AND released_at IS NULL AND
		      EXISTS (SELECT 1 FROM orders WHERE id=$1 AND status='CANCELLED')`, orderID)
	return err
}
