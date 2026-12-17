package data

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/data/ent"
	entidempotency "gomall/app/order/internal/data/ent/idempotencykey"
)

type idempotencyKeyRepo struct {
	data *Data
	log  *slog.Logger
}

// NewIdempotencyKeyRepo creates a new IdempotencyKeyRepo data implementation.
func NewIdempotencyKeyRepo(data *Data, logger *slog.Logger) biz.IdempotencyKeyRepo {
	return &idempotencyKeyRepo{data: data, log: logger}
}

func (r *idempotencyKeyRepo) Get(ctx context.Context, key string) (biz.StoredCheckout, bool, error) {
	row, err := r.data.db.IdempotencyKey.Query().
		Where(entidempotency.Key(key)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return biz.StoredCheckout{}, false, nil
		}
		return biz.StoredCheckout{}, false, err
	}
	var sc biz.StoredCheckout
	if err := json.Unmarshal([]byte(row.ResponseJSON), &sc); err != nil {
		return biz.StoredCheckout{}, false, err
	}
	age := time.Since(row.CreatedAt)
	if sc.Fingerprint != "" && age >= 0 && age < time.Hour {
		// A known order or expired reservation must never restart after history deletion.
		_, found, err := NewOrderRepo(r.data, r.log).GetByWorkflowInstanceID(ctx, key)
		if err != nil {
			return biz.StoredCheckout{}, false, err
		}
		sc.CanStart = !found
	}
	return sc, true, nil
}

func (r *idempotencyKeyRepo) Put(ctx context.Context, key string, sc biz.StoredCheckout) error {
	b, err := json.Marshal(sc)
	if err != nil {
		return err
	}
	// Try to insert; if the key already exists (unique constraint), treat as
	// idempotent success (first writer wins).
	err = r.data.db.IdempotencyKey.Create().
		SetKey(key).
		SetResponseJSON(string(b)).
		SetUserID(sc.UserID).
		Exec(ctx)
	if err != nil && !ent.IsConstraintError(err) {
		return err
	}
	return nil
}
