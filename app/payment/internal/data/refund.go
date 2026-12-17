package data

import (
	"context"
	"database/sql"
	"errors"
	"gomall/app/payment/internal/biz"
	"gomall/pkg/audit"
	"gomall/pkg/outbox"
	"gomall/pkg/refunds"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	"entgo.io/ent/schema/field"
	"github.com/google/uuid"
)

// The refund journal is separate from Payment so multiple partial and
// concurrent requests cannot overwrite each other's provider references.
func migrateRefunds(ctx context.Context, db *sql.DB) error {
	holds := schema.NewTable("payment_return_refunds").
		AddPrimary(&schema.Column{Name: "return_id", Type: field.TypeUUID}).
		AddColumn(&schema.Column{Name: "payment_id", Type: field.TypeUUID}).
		AddColumn(&schema.Column{Name: "amount_cents", Type: field.TypeInt64}).
		AddColumn(&schema.Column{Name: "created_at", Type: field.TypeTime}).
		AddColumn(&schema.Column{Name: "reference", Type: field.TypeString, Size: 255, Nullable: true}).
		AddIndex("payment_return_payment", false, []string{"payment_id"}).
		AddIndex("payment_return_reference", true, []string{"reference"})
	m, err := schema.NewMigrate(entsql.OpenDB(dialect.Postgres, db))
	if err != nil {
		return err
	}
	return m.Create(ctx, holds)
}

// ReserveRefund serializes on the authoritative payment and counts both
// pending and confirmed refunds. A redelivery can't change the reserved sum.
func (repo *paymentRepo) ReserveRefund(ctx context.Context, r refunds.Request) (biz.RefundHold, error) {
	var h biz.RefundHold
	if !r.Valid() {
		return h, biz.ErrPaymentCannotRefund
	}
	tx, err := repo.data.sqlDB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return h, err
	}
	defer tx.Rollback()
	var status string
	var paid int64
	err = tx.QueryRowContext(ctx, `SELECT amount_cents,status,provider,coalesce(provider_intent_id,'') FROM payments
 WHERE id=$1 AND order_id=$2 AND user_id=$3 AND currency=$4 AND coalesce(workflow_instance_id,'')<>'' AND attempt>0 FOR UPDATE`,
		r.PaymentID, r.OrderID.String(), r.UserID, r.Currency).Scan(&paid, &status, &h.Provider, &h.Intent)
	if errors.Is(err, sql.ErrNoRows) {
		return h, biz.ErrPaymentCannotRefund
	}
	if err != nil {
		return h, err
	}
	var paymentID uuid.UUID
	var amount int64
	err = tx.QueryRowContext(ctx, `SELECT payment_id,amount_cents,created_at,reference IS NOT NULL FROM payment_return_refunds WHERE return_id=$1`, r.ReturnID).
		Scan(&paymentID, &amount, &h.CreatedAt, &h.Done)
	if err == nil {
		if paymentID != r.PaymentID || amount != r.Amount || !h.Done && status != "COMPLETED" {
			return h, biz.ErrPaymentCannotRefund
		}
		return h, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return h, err
	}
	if status != "COMPLETED" || h.Provider != "dapr-workflow" && h.Provider != biz.StripeTest {
		return h, biz.ErrPaymentCannotRefund
	}
	var held int64
	if err = tx.QueryRowContext(ctx, `SELECT coalesce(sum(amount_cents),0) FROM payment_return_refunds WHERE payment_id=$1`, r.PaymentID).Scan(&held); err != nil {
		return h, err
	}
	if held < 0 || held > paid || r.Amount > paid-held {
		return h, biz.ErrPaymentCannotRefund
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO payment_return_refunds(return_id,payment_id,amount_cents,created_at)
 VALUES($1,$2,$3,now()) RETURNING created_at`, r.ReturnID, r.PaymentID, r.Amount).Scan(&h.CreatedAt)
	if err != nil {
		return h, err
	}
	return h, tx.Commit()
}

// CompleteRefund persists the provider evidence and confirmation in one
// transaction. Keep the payment COMPLETED until all paid cents are refunded.
func (repo *paymentRepo) CompleteRefund(ctx context.Context, r refunds.Receipt) error {
	if !r.Valid() || r.Reference == "" {
		return biz.ErrPaymentCannotRefund
	}
	tx, err := repo.data.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var paid int64
	var status string
	err = tx.QueryRowContext(ctx, `SELECT amount_cents,status FROM payments WHERE id=$1 AND order_id=$2 AND user_id=$3 AND currency=$4 FOR UPDATE`,
		r.PaymentID, r.OrderID.String(), r.UserID, r.Currency).Scan(&paid, &status)
	if err != nil {
		return err
	}
	var reference sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT reference FROM payment_return_refunds WHERE return_id=$1 AND payment_id=$2 AND amount_cents=$3 FOR UPDATE`, r.ReturnID, r.PaymentID, r.Amount).Scan(&reference)
	if err != nil {
		return err
	}
	if reference.Valid && reference.String == r.Reference {
		return nil
	}
	if reference.Valid || status != "COMPLETED" {
		return biz.ErrPaymentCannotRefund
	}
	if _, err = tx.ExecContext(ctx, `UPDATE payment_return_refunds SET reference=$1 WHERE return_id=$2`, r.Reference, r.ReturnID); err != nil {
		return err
	}
	var total int64
	if err = tx.QueryRowContext(ctx, `SELECT sum(amount_cents) FROM payment_return_refunds WHERE payment_id=$1 AND reference IS NOT NULL`, r.PaymentID).Scan(&total); err != nil {
		return err
	}
	if total > paid {
		return biz.ErrPaymentCannotRefund
	}
	if total == paid {
		if _, err = tx.ExecContext(ctx, `UPDATE payments SET status='REFUNDED',updated_at=now() WHERE id=$1`, r.PaymentID); err != nil {
			return err
		}
	}
	if _, err = repo.data.events.Publish(ctx, tx, refunds.Confirmed, r, outbox.WithMessageID(r.ReturnID.String()+":"+refunds.Confirmed)); err != nil {
		return err
	}
	if err = audit.Append(ctx, tx, audit.Record{ID: audit.StableID(audit.PaymentReturnRefund, r.ReturnID, ""), Action: audit.PaymentReturnRefund, Resource: r.PaymentID, Related: r.ReturnID, Amount: &audit.Money{Cents: r.Amount, Currency: r.Currency}}); err != nil {
		return err
	}
	return tx.Commit()
}
