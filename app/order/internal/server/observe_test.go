package server

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type backlogFunc func(context.Context, time.Time) (int, error)

func (f backlogFunc) PendingSagaOrders(ctx context.Context, cutoff time.Time) (int, error) {
	return f(ctx, cutoff)
}

func TestSagaCollector_StaleRows_exposesDatabaseGauge(t *testing.T) {
	// Arrange
	t.Parallel()
	var body bytes.Buffer
	now := time.Now()
	collect := sagaCollector(backlogFunc(func(_ context.Context, cutoff time.Time) (int, error) {
		assert.WithinDuration(t, now.Add(-10*time.Minute), cutoff, time.Second)
		return 2, nil
	}))
	// Act
	err := collect(context.Background(), &body)
	// Assert
	require.NoError(t, err)
	assert.Contains(t, body.String(), "saga_stale_pending_orders 2\n")
	assert.Contains(t, body.String(), "saga_compensation_failures_total ")
}

func TestSagaCollector_UnavailableStorage_reportsFailureRatherThanZero(t *testing.T) {
	// Arrange
	t.Parallel()
	var body bytes.Buffer
	want := errors.New("db unavailable")
	collect := sagaCollector(backlogFunc(func(context.Context, time.Time) (int, error) { return 0, want }))
	// Act
	err := collect(context.Background(), &body)
	// Assert
	assert.ErrorIs(t, err, want)
	assert.Empty(t, body.String())
}
