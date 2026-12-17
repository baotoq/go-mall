package outbox_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"gomall/pkg/outbox"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/propagation"
)

func TestMetrics_RetryBacklogAndCompletedDuplicate_reportsDatabaseLagAndProcessHits(t *testing.T) {
	// Arrange
	resetTables(t)
	ctx := context.Background()
	client, err := outbox.NewWithPublisher(testDB, &fakePub{}, defaultCfg(), noopLogger())
	require.NoError(t, err)
	_, err = testDB.ExecContext(ctx, `
		INSERT INTO outbox_messages (id, topic, payload, created_at, next_attempt_at, processed_at) VALUES
		('pending', 'test.topic', '{}', NOW() - INTERVAL '2 minutes', NOW() + INTERVAL '10 seconds', NULL),
		('done', 'test.topic', '{}', NOW() - INTERVAL '4 minutes', NOW(), NOW());
		INSERT INTO inbox_states (message_id, topic, consumer_id) VALUES ('busy', 'test.topic', 'other-worker')`)
	require.NoError(t, err)
	deliver := client.Subscribe("test.topic", func(context.Context, outbox.Message) error { return nil })
	for _, id := range []string{"busy", "done", "done", "done"} {
		retry, err := deliver(ctx, &daprTopicEvent{ID: id, RawData: []byte("{}")})
		require.NoError(t, err)
		require.Equal(t, id == "busy", retry)
	}
	w := httptest.NewRecorder()

	// Act
	client.Metrics(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	// Assert
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Header().Get("Content-Type"), "version=0.0.4")
	assert.Regexp(t, `(?m)^outbox_relay_lag_seconds 1[2-9]\d(\.\d+)?$`, w.Body.String())
	assert.Contains(t, w.Body.String(), "outbox_pending_gauge 1\n")
	assert.Contains(t, w.Body.String(), "inbox_claims_total 4\n")
	assert.Contains(t, w.Body.String(), "inbox_dedup_hits_total 2\n")
	assert.Contains(t, w.Body.String(), "inbox_dedup_hit_ratio 0.5\n")
}

func TestMetrics_EmptyQueue_reportsZero(t *testing.T) {
	// Arrange
	resetTables(t)
	client, err := outbox.NewWithPublisher(testDB, &fakePub{}, defaultCfg(), noopLogger())
	require.NoError(t, err)
	w := httptest.NewRecorder()

	// Act
	client.Metrics(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	// Assert
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "outbox_relay_lag_seconds 0\n")
	assert.Contains(t, w.Body.String(), "outbox_pending_gauge 0\n")
	assert.Contains(t, w.Body.String(), "inbox_dedup_hit_ratio 0\n")
}

func TestMetrics_CancelledScrape_doesNotReportFalseZero(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client, err := outbox.NewWithPublisher(testDB, &fakePub{}, defaultCfg(), noopLogger())
	require.NoError(t, err)
	w := httptest.NewRecorder()

	// Act
	client.Metrics(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "/metrics", nil))

	// Assert
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.NotContains(t, w.Body.String(), "outbox_relay_lag_seconds")
}

func TestPublish_ActiveTrace_writesStableCloudEventMetadata(t *testing.T) {
	// Arrange
	resetTables(t)
	ctx := context.Background()
	carrier := propagation.MapCarrier{"traceparent": "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"}
	ctx = (propagation.TraceContext{}).Extract(ctx, carrier)
	client, err := outbox.NewWithPublisher(testDB, &fakePub{}, defaultCfg(), noopLogger())
	require.NoError(t, err)
	tx, err := testDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	headers := map[string]string{"tenant-fixture": "unchanged"}
	// Act
	id, err := client.Publish(ctx, tx, "test.trace", map[string]string{}, outbox.WithHeaders(headers))
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
	// Assert
	var saved string
	require.NoError(t, testDB.QueryRowContext(ctx, "SELECT headers::jsonb ->> 'cloudevent.traceparent' FROM outbox_messages WHERE id=$1", id).Scan(&saved))
	assert.Equal(t, carrier["traceparent"], saved)
	assert.NotContains(t, headers, "cloudevent.traceparent")
}
