package biz

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const manualOrderExpiryBatch = 100

// ExpireManualOrders cancels one batch using the same atomic stock release
// and coupon rollback as customer cancellation.
func (uc *OrderUsecase) ExpireManualOrders(ctx context.Context, cutoff time.Time) error {
	ids, err := uc.repo.ListExpiredManualOrderIDs(ctx, cutoff, manualOrderExpiryBatch)
	if err != nil {
		return err
	}

	var failures error
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return errors.Join(failures, err)
		}
		_, err := uc.Cancel(ctx, id)
		if err != nil && !errors.Is(err, ErrOrderNotFound) && !errors.Is(err, ErrOrderCannotCancel) {
			failures = errors.Join(failures, fmt.Errorf("expire order %s: %w", id, err))
		}
	}
	return failures
}
