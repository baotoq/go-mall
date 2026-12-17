package data_test

import (
	"context"
	"database/sql"
	"log/slog"
	"testing"
	"time"

	"gomall/app/catalog/internal/biz"
	"gomall/app/catalog/internal/data"
	"gomall/pkg/outbox"

	kratosJWT "github.com/go-kratos/kratos/contrib/middleware/jwt/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStockAdjustment_ConcurrentOperations_auditAndStockCommitTogether(t *testing.T) {
	// Arrange
	db, err := sql.Open("postgres", testDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(16)
	defer db.Close()
	base := context.Background()
	ctx := kratosJWT.NewContext(base, jwt.RegisteredClaims{Issuer: "local-test", Subject: "local-administrator"})
	ob, err := outbox.New(db, nil, outbox.DefaultConfig(), slog.Default())
	require.NoError(t, err)
	store, err := data.NewData(db, ob)
	require.NoError(t, err)
	usecase := biz.NewCachedProductUsecase(data.NewProductRepo(store, slog.Default()), biz.NewProductDetailCache(time.Hour, 16))
	product, err := usecase.Create(ctx, &biz.Product{Name: "stock fixture", Slug: uuid.NewString(), Stock: 5})
	require.NoError(t, err)
	warm, err := usecase.ReadDetail(ctx, product.ID)
	require.NoError(t, err)
	require.Equal(t, 5, warm.Stock)
	first := biz.StockAdjustment{OperationID: uuid.New(), Delta: 3}
	const workers = 24
	start := make(chan struct{})
	done := make(chan error, workers)

	// Act: many requests using one operation ID all return the same balance.
	for range workers {
		go func() {
			<-start
			out, err := usecase.AdjustStock(ctx, product.ID, first)
			if out.Stock != 8 && err == nil {
				err = biz.ErrAdjustmentConflict
			}
			done <- err
		}()
	}
	close(start)
	for range workers {
		require.NoError(t, <-done)
	}

	// Assert
	fresh, err := usecase.ReadDetail(ctx, product.ID)
	require.NoError(t, err)
	assert.Equal(t, 8, fresh.Stock)
	var count int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM gomall_audit WHERE action='catalog.stock.adjusted' AND resource_id=$1", product.ID).Scan(&count))
	assert.Equal(t, 1, count)
	_, err = usecase.AdjustStock(ctx, product.ID, biz.StockAdjustment{OperationID: first.OperationID, Delta: 2})
	require.ErrorIs(t, err, biz.ErrAdjustmentConflict)
	different := kratosJWT.NewContext(base, jwt.RegisteredClaims{Issuer: "local-test", Subject: "different-admin"})
	_, err = usecase.AdjustStock(different, product.ID, first)
	require.ErrorIs(t, err, biz.ErrAdjustmentConflict)

	// Act: unique operations race to remove stock; never create a negative balance.
	for range workers {
		go func() {
			_, err := usecase.AdjustStock(ctx, product.ID, biz.StockAdjustment{OperationID: uuid.New(), Delta: -1})
			done <- err
		}()
	}
	accepted := 0
	for range workers {
		if err := <-done; err == nil {
			accepted++
		} else {
			require.ErrorIs(t, err, biz.ErrAdjustmentBalance)
		}
	}
	assert.Equal(t, 8, accepted)
	fresh, err = usecase.ReadDetail(ctx, product.ID)
	require.NoError(t, err)
	assert.Zero(t, fresh.Stock)
	replay, err := usecase.AdjustStock(ctx, product.ID, first)
	require.NoError(t, err)
	assert.EqualValues(t, 8, replay.Stock, "return the original receipt, not the current balance")

	// Act: trip audit failure after the stock write and product-event enqueue.
	_, err = db.ExecContext(ctx, "ALTER TABLE gomall_audit ADD CONSTRAINT local_stock_audit_fault CHECK(stock_delta IS DISTINCT FROM 11) NOT VALID")
	require.NoError(t, err)
	restore := func() {
		_, err := db.ExecContext(ctx, "ALTER TABLE gomall_audit DROP CONSTRAINT IF EXISTS local_stock_audit_fault")
		assert.NoError(t, err)
	}
	defer restore()
	retry := biz.StockAdjustment{OperationID: uuid.New(), Delta: 11}
	_, err = usecase.AdjustStock(ctx, product.ID, retry)

	// Assert: neither the balance, operation nor downstream event is committed.
	require.ErrorContains(t, err, "audit append")
	fresh, err = usecase.Get(ctx, product.ID)
	require.NoError(t, err)
	assert.Zero(t, fresh.Stock)
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM catalog_stock_adjustments WHERE id=$1", retry.OperationID).Scan(&count))
	assert.Zero(t, count)
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM outbox_messages WHERE topic='product.updated' AND payload::jsonb->>'product_id'=$1", product.ID.String()).Scan(&count))
	assert.Equal(t, 9, count)
	restore()
	recovered, err := usecase.AdjustStock(ctx, product.ID, retry)
	require.NoError(t, err)
	assert.EqualValues(t, 11, recovered.Stock)
}
