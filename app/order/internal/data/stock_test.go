//go:build integration

package data_test

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/data"
	"gomall/pkg/outbox"
)

// Run with TEST_DSN pointing at a disposable, empty PostgreSQL database.
func TestTransition_ReleaseAndCancellation_commitTogether(t *testing.T) {
	// Arrange
	dsn := os.Getenv("TEST_DSN")
	require.NotEmpty(t, dsn, "this integration test requires an empty disposable PostgreSQL database")
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	ob, err := outbox.New(db, nil, outbox.DefaultConfig(), slog.Default())
	require.NoError(t, err)
	store, cleanup, err := data.NewData(db, ob, slog.Default())
	require.NoError(t, err)
	t.Cleanup(cleanup)
	repo := data.NewOrderRepo(store, slog.Default())
	ctx := context.Background()
	order, err := repo.Create(ctx, &biz.Order{UserID: "shopper", SessionID: "cart", Currency: "USD", Status: "PENDING"})
	require.NoError(t, err)
	require.NoError(t, repo.RecordReservation(ctx, order.ID))
	fail := errors.New("simulated failure after enqueue")
	emit := func(tx biz.TxExecer) error {
		_, err := ob.Publish(ctx, tx, biz.TopicStockRelease, biz.StockRelease{OrderID: order.ID.String()})
		return err
	}
	count := func() int {
		var got int
		require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM outbox_messages WHERE topic='stock.release' AND payload::jsonb->>'order_id'=$1", order.ID.String()).Scan(&got))
		return got
	}
	// Act: the outbox row and the transition must both roll back.
	_, err = repo.Transition(ctx, order.ID, "PENDING", "CANCELLED", func(tx biz.TxExecer) error {
		if err := emit(tx); err != nil {
			return err
		}
		return fail
	})
	// Assert
	require.ErrorIs(t, err, fail)
	current, err := repo.GetByID(ctx, order.ID)
	require.NoError(t, err)
	assert.Equal(t, "PENDING", current.Status)
	assert.True(t, current.StockReserved)
	assert.Zero(t, count())
	// Act: concurrent requests use unrelated message IDs. Even without the
	// outbox uniqueness safeguard only the transaction winner may enqueue.
	const workers = 8
	results := make(chan error, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() { _, err := repo.Transition(ctx, order.ID, "PENDING", "CANCELLED", emit); results <- err })
	}
	wg.Wait()
	close(results)
	// Assert
	for err := range results {
		require.NoError(t, err)
	}
	assert.Equal(t, 1, count())
	require.NoError(t, repo.RecordReservation(ctx, order.ID))
	current, err = repo.GetByID(ctx, order.ID)
	require.NoError(t, err)
	assert.Equal(t, "CANCELLED", current.Status)
	assert.False(t, current.StockReserved)
	_, err = repo.MarkPaid(ctx, order.ID, "payment", nil)
	require.Error(t, err)
}

func TestMarkPaid_ConfirmationOutbox_rollbackAndReplay(t *testing.T) {
	// Arrange
	dsn := os.Getenv("TEST_DSN")
	require.NotEmpty(t, dsn, "this integration test requires a disposable PostgreSQL database")
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	ob, err := outbox.New(db, nil, outbox.DefaultConfig(), slog.Default())
	require.NoError(t, err)
	store, cleanup, err := data.NewData(db, ob, slog.Default())
	require.NoError(t, err)
	t.Cleanup(cleanup)
	repo := data.NewOrderRepo(store, slog.Default())
	ctx := context.Background()
	row, err := repo.Create(ctx, &biz.Order{UserID: "buyer", SessionID: "cart", Currency: "USD", Status: "PENDING"})
	require.NoError(t, err)
	require.NoError(t, repo.RecordReservation(ctx, row.ID))
	emit := func(tx biz.TxExecer) error {
		_, err := ob.Publish(ctx, tx, biz.TopicOrderConfirmed, biz.OrderConfirmedEvent{OrderID: row.ID.String()})
		return err
	}
	failure := errors.New("interrupted before commit")
	// Act
	_, err = repo.MarkPaid(ctx, row.ID, "payment", func(tx biz.TxExecer) error {
		if err := emit(tx); err != nil {
			return err
		}
		return failure
	})
	// Assert
	require.ErrorIs(t, err, failure)
	pending, err := repo.GetByID(ctx, row.ID)
	require.NoError(t, err)
	assert.Equal(t, "PENDING", pending.Status)
	assert.True(t, pending.StockReserved)
	assert.Empty(t, pending.PaymentID)
	// Also fail when the audit insert rejects, after the outbox has been staged.
	_, err = db.ExecContext(ctx, "ALTER TABLE gomall_audit ADD CONSTRAINT reject_order_paid_test CHECK(next_status <> 'PAID') NOT VALID")
	require.NoError(t, err)
	restore := func() {
		_, err := db.ExecContext(ctx, "ALTER TABLE gomall_audit DROP CONSTRAINT IF EXISTS reject_order_paid_test")
		assert.NoError(t, err)
	}
	defer restore()
	_, err = repo.MarkPaid(ctx, row.ID, "payment", emit)
	require.ErrorContains(t, err, "audit append")
	state, err := repo.GetByID(ctx, row.ID)
	require.NoError(t, err)
	assert.Equal(t, "PENDING", state.Status)
	var rolledBack int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM outbox_messages WHERE topic='order.confirmed' AND payload::jsonb->>'order_id'=$1", row.ID.String()).Scan(&rolledBack))
	assert.Zero(t, rolledBack)
	restore()
	// Act: forward recovery then delivery replay.
	for range 2 {
		paid, err := repo.MarkPaid(ctx, row.ID, "payment", emit)
		require.NoError(t, err)
		assert.Equal(t, "payment", paid.PaymentID)
		assert.Equal(t, "PAID", paid.Status)
	}
	_, err = repo.MarkPaid(ctx, row.ID, "conflicting", emit)
	// Assert
	require.ErrorIs(t, err, biz.ErrPaymentConflict)
	var count int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM outbox_messages WHERE topic='order.confirmed' AND payload::jsonb->>'order_id'=$1", row.ID.String()).Scan(&count))
	assert.Equal(t, 1, count)
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM gomall_audit WHERE resource_id=$1 AND action='order.transition' AND next_status='PAID' AND actor_ref='service:order'", row.ID).Scan(&count))
	assert.Equal(t, 1, count)
}

func TestExpireManualOrders_StaleUnpaidOrders_cancelAndReleaseOnce(t *testing.T) {
	// Arrange
	ctx := context.Background()
	dsn := os.Getenv("TEST_DSN")
	require.NotEmpty(t, dsn, "this integration test requires a disposable PostgreSQL database")
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	ob, err := outbox.New(db, nil, outbox.DefaultConfig(), slog.Default())
	require.NoError(t, err)
	store, cleanup, err := data.NewData(db, ob, slog.Default())
	require.NoError(t, err)
	t.Cleanup(cleanup)
	repo := data.NewOrderRepo(store, slog.Default())
	orders := biz.NewOrderUsecase(repo, data.NewOutboxPublisher(ob), nil)

	cutoff := time.Now().Add(-30 * time.Minute)
	cases := []struct {
		name, status, workflow, payment string
		stale, reserved, expires        bool
	}{
		{name: "reserved manual order", status: "PENDING", stale: true, reserved: true, expires: true},
		{name: "reservation event delayed", status: "PENDING", stale: true, expires: true},
		{name: "fresh manual order", status: "PENDING", reserved: true},
		{name: "workflow awaiting payment", status: "PENDING", workflow: uuid.NewString(), stale: true, reserved: true},
		{name: "already paid", status: "PAID", payment: "completed-payment", stale: true},
		{name: "pending with linked payment", status: "PENDING", payment: "unreconciled-payment", stale: true, reserved: true},
	}
	ids := make([]uuid.UUID, len(cases))
	for i, tc := range cases {
		row, err := repo.Create(ctx, &biz.Order{
			UserID: "shopper", SessionID: "cart", Currency: "USD", Status: "PENDING", TotalCents: 100,
			WorkflowInstanceID: tc.workflow, PaymentID: tc.payment,
		})
		require.NoError(t, err)
		ids[i] = row.ID
		if tc.status == "PAID" {
			_, err := repo.MarkPaid(ctx, row.ID, tc.payment, nil)
			require.NoError(t, err)
		}
		if tc.stale {
			_, err := db.ExecContext(ctx, "UPDATE orders SET created_at=$1 WHERE id=$2", cutoff.Add(-time.Minute), row.ID)
			require.NoError(t, err)
		}
		if tc.reserved {
			require.NoError(t, repo.RecordReservation(ctx, row.ID))
		}
	}

	// Act: two replicas sweep the same database and then replay the sweep.
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- orders.ExpireManualOrders(ctx, cutoff) }()
	}
	for range 2 {
		require.NoError(t, <-results)
	}
	require.NoError(t, orders.ExpireManualOrders(ctx, cutoff))

	// Assert
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			current, err := repo.GetByID(ctx, ids[i])
			require.NoError(t, err)
			var releases int
			err = db.QueryRowContext(ctx, "SELECT count(*) FROM outbox_messages WHERE topic='stock.release' AND payload::jsonb->>'order_id'=$1", ids[i].String()).Scan(&releases)
			require.NoError(t, err)
			if tc.expires {
				assert.Equal(t, "CANCELLED", current.Status)
				assert.False(t, current.StockReserved)
				assert.Equal(t, 1, releases)
			} else {
				assert.Equal(t, tc.status, current.Status)
				assert.Equal(t, tc.reserved, current.StockReserved)
				assert.Zero(t, releases)
			}
		})
	}
}
