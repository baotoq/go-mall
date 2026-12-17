// Package audit writes narrowly typed records inside the caller's business
// transaction. It has no read API, web endpoint, arbitrary fields or PII.
package audit

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"

	kratosJWT "github.com/go-kratos/kratos/contrib/middleware/jwt/v3"
	"github.com/google/uuid"
)

type Execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

type Action string

const (
	ProductCreated      Action = "catalog.product.created"
	ProductUpdated      Action = "catalog.product.updated"
	StockAdjustment     Action = "catalog.stock.adjusted"
	ProductDeleted      Action = "catalog.product.deleted"
	CategoryCreated     Action = "catalog.category.created"
	CategoryUpdated     Action = "catalog.category.updated"
	CategoryDeleted     Action = "catalog.category.deleted"
	OrderCreated        Action = "order.created"
	OrderTransition     Action = "order.transition"
	PaymentTransition   Action = "payment.transition"
	PaymentReturnRefund Action = "payment.return_refund"
)

type Money struct {
	Cents    int64
	Currency string
}
type Stock struct{ Delta, After int64 }

type Record struct {
	ID       uuid.UUID
	Action   Action
	Resource uuid.UUID
	Related  uuid.UUID
	Previous string
	Next     string
	Amount   *Money
	Stock    *Stock
}

var namespace = uuid.MustParse("2b36094c-3c56-4dd7-bcf2-128ff10b03ae")
var currency = regexp.MustCompile("^[A-Z]{3}$")

// StableID only accepts an allow-listed action and a domain UUID. The extra
// discriminator distinguishes state transitions, never credentials or PII.
func StableID(action Action, resource uuid.UUID, discriminator string) uuid.UUID {
	return uuid.NewSHA1(namespace, []byte(string(action)+"\x00"+resource.String()+"\x00"+discriminator))
}

func Append(ctx context.Context, tx Execer, r Record) error {
	service, err := validate(r)
	if err != nil {
		return err
	}
	var cents any
	var code any
	if r.Amount != nil {
		cents = r.Amount.Cents
		code = strings.ToUpper(r.Amount.Currency)
	}
	var delta, resultingStock any
	if r.Stock != nil {
		delta = r.Stock.Delta
		resultingStock = r.Stock.After
	}
	var related any
	if r.Related != uuid.Nil {
		related = r.Related
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO gomall_audit
 (id,service,action,resource_id,related_id,actor_ref,previous_status,next_status,amount_cents,currency,stock_delta,available_stock)
 VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),NULLIF($8,''),$9,$10,$11,$12) ON CONFLICT(id) DO NOTHING`,
		r.ID, service, r.Action, r.Resource, related, ActorReference(ctx, service), r.Previous, r.Next, cents, code, delta, resultingStock)
	if err != nil {
		return fmt.Errorf("audit append %s: %w", r.Action, err)
	}
	return nil
}

func ActorReference(ctx context.Context, service string) string {
	if claims, ok := kratosJWT.FromContext(ctx); ok {
		sub, err := claims.GetSubject()
		if err == nil && sub != "" {
			issuer, _ := claims.GetIssuer()
			// Claims were verified upstream. Hash the opaque principal rather than
			// copying any email, name, raw claim, JWT or request header to the audit.
			return fmt.Sprintf("principal:%x", sha256.Sum256([]byte(issuer+"\x00"+sub)))
		}
	}
	// Domain callbacks from workflows, broker consumers and demo scripts do not
	// assert a human subject. Never infer a principal from data payloads.
	return "service:" + service
}

func validate(r Record) (string, error) {
	invalid := errors.New("invalid audit record")
	if r.ID == uuid.Nil || r.Resource == uuid.Nil {
		return "", invalid
	}
	if r.Amount != nil && (r.Amount.Cents < 0 || !currency.MatchString(strings.ToUpper(r.Amount.Currency))) {
		return "", invalid
	}
	if r.Action != StockAdjustment && r.Stock != nil {
		return "", invalid
	}
	switch r.Action {
	case StockAdjustment:
		if r.Previous != "" || r.Next != "" || r.Amount != nil || r.Related == uuid.Nil || r.Stock == nil || r.Stock.Delta == 0 || r.Stock.After < 0 {
			return "", invalid
		}
		return "catalog", nil
	case ProductCreated, ProductUpdated, ProductDeleted, CategoryCreated, CategoryUpdated, CategoryDeleted:
		if r.Previous != "" || r.Next != "" || r.Amount != nil || r.Related != uuid.Nil {
			return "", invalid
		}
		return "catalog", nil
	case OrderCreated:
		if r.Previous != "" || r.Next != "PENDING" || r.Amount == nil || r.Related != uuid.Nil {
			return "", invalid
		}
		return "order", nil
	case OrderTransition:
		if !orderState(r.Previous) || !orderState(r.Next) || r.Previous == r.Next || (r.Next == "PAID") != (r.Amount != nil) || r.Related != uuid.Nil {
			return "", invalid
		}
		return "order", nil
	case PaymentTransition:
		if !paymentState(r.Previous) || !paymentState(r.Next) || r.Previous == r.Next || r.Amount == nil || r.Related != uuid.Nil {
			return "", invalid
		}
		return "payment", nil
	case PaymentReturnRefund:
		if r.Previous != "" || r.Next != "" || r.Amount == nil || r.Related == uuid.Nil {
			return "", invalid
		}
		return "payment", nil
	default:
		return "", invalid
	}
}

func orderState(s string) bool {
	switch s {
	case "PENDING", "CANCELLED", "PAID", "SHIPPED", "DELIVERED":
		return true
	}
	return false
}

func paymentState(s string) bool {
	switch s {
	case "PENDING", "FAILED", "COMPLETED", "REFUNDED":
		return true
	}
	return false
}

func Migrate(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Aspire may use the same database for multiple apps during local development.
	// A fixed migration lock serializes otherwise concurrent DDL for this table.
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(61555128744)"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `
 CREATE TABLE IF NOT EXISTS gomall_audit(
  id uuid PRIMARY KEY,
  service text NOT NULL CHECK(service IN ('catalog','order','payment')),
  action text NOT NULL,
  resource_id uuid NOT NULL,
  related_id uuid,
  actor_ref text NOT NULL,
  previous_status text,
  next_status text,
  amount_cents bigint CHECK(amount_cents >= 0),
  currency varchar(3),
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  CHECK ((amount_cents IS NULL) = (currency IS NULL))
 );
 ALTER TABLE gomall_audit ADD COLUMN IF NOT EXISTS stock_delta bigint, ADD COLUMN IF NOT EXISTS available_stock bigint;
 CREATE INDEX IF NOT EXISTS gomall_audit_resource ON gomall_audit(service,resource_id,recorded_at);
 CREATE OR REPLACE FUNCTION gomall_audit_no_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN RAISE EXCEPTION 'audit records are append-only' USING ERRCODE='42501'; END;
 $$;
 CREATE OR REPLACE TRIGGER gomall_audit_immutable BEFORE UPDATE OR DELETE OR TRUNCATE ON gomall_audit
 FOR EACH STATEMENT EXECUTE FUNCTION gomall_audit_no_mutation();
 `); err != nil {
		return err
	}
	return tx.Commit()
}
