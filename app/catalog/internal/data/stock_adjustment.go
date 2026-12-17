package data

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"

	"gomall/app/catalog/internal/biz"
	"gomall/pkg/audit"

	"github.com/google/uuid"
)

const stockAdjustmentSchema = `
CREATE TABLE IF NOT EXISTS catalog_stock_adjustments (
 id uuid PRIMARY KEY,
 product_id uuid NOT NULL,
 operator_ref text NOT NULL,
 delta bigint NOT NULL CHECK(delta <> 0),
 resulting_stock integer NOT NULL CHECK(resulting_stock >= 0)
);
`

func (r *productRepo) ApplyStockAdjustment(ctx context.Context, product uuid.UUID, input biz.StockAdjustment) (biz.StockAdjustmentResult, error) {
	result := biz.StockAdjustmentResult{OperationID: input.OperationID}
	actor := audit.ActorReference(ctx, "catalog")
	if !strings.HasPrefix(actor, "principal:") {
		return result, biz.ErrAdjustmentUnavailable
	}
	if r.data.sqlDB == nil {
		return result, biz.ErrAdjustmentUnavailable
	}
	tx, err := r.data.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	// Claim the operation UUID before locking the SKU. Competing retries see the
	// original response, not the current balance or a second increment.
	claimed, err := tx.ExecContext(ctx, `
 INSERT INTO catalog_stock_adjustments(id,product_id,operator_ref,delta,resulting_stock)
 VALUES($1,$2,$3,$4,0) ON CONFLICT DO NOTHING`, input.OperationID, product, actor, input.Delta)
	if err != nil {
		return result, err
	}
	count, err := claimed.RowsAffected()
	if err != nil {
		return result, err
	}
	if count == 0 {
		var existingProduct uuid.UUID
		var existingActor string
		var existingDelta int64
		err = tx.QueryRowContext(ctx, `SELECT product_id,operator_ref,delta,resulting_stock FROM catalog_stock_adjustments WHERE id=$1`, input.OperationID).
			Scan(&existingProduct, &existingActor, &existingDelta, &result.Stock)
		if err != nil {
			return result, err
		}
		if existingProduct != product || existingActor != actor || existingDelta != input.Delta {
			return result, biz.ErrAdjustmentConflict
		}
		return result, tx.Commit()
	}
	var current int64
	if err = tx.QueryRowContext(ctx, `SELECT stock FROM products WHERE id=$1 FOR UPDATE`, product).Scan(&current); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return result, biz.ErrProductNotFound
		}
		return result, err
	}
	if current < 0 || current > math.MaxInt32 || input.Delta < -current || input.Delta > math.MaxInt32-current {
		return result, biz.ErrAdjustmentBalance
	}
	result.Stock = current + input.Delta
	if _, err = tx.ExecContext(ctx, `UPDATE products SET stock=stock+$2,updated_at=clock_timestamp() WHERE id=$1`, product, input.Delta); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE catalog_stock_adjustments SET resulting_stock=$2 WHERE id=$1`, input.OperationID, result.Stock); err != nil {
		return result, err
	}
	if err = r.data.enqueueProductEvent(ctx, tx, "product.updated", product); err != nil {
		return result, err
	}
	if err = audit.Append(ctx, tx, audit.Record{ID: audit.StableID(audit.StockAdjustment, input.OperationID, ""), Action: audit.StockAdjustment, Resource: product, Related: input.OperationID, Stock: &audit.Stock{Delta: input.Delta, After: result.Stock}}); err != nil {
		return result, err
	}
	return result, tx.Commit()
}
