package outbox

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Include retries that are still backing off. The partial index excludes
// delivered and dead rows. Use the database clock, just like the relay.
const relayStatsSQL = `
SELECT count(*), GREATEST(0, EXTRACT(EPOCH FROM (clock_timestamp() - min(created_at))))::float8
FROM outbox_messages
WHERE processed_at IS NULL`

// Metrics serves Prometheus text on the service's loopback-only scrape route.
// Queue depth and lag are database-wide; inbox counters are process-local.
func (c *Client) Metrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	var out bytes.Buffer
	if err := c.WriteMetrics(ctx, &out); err != nil {
		http.Error(w, "outbox metrics unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write(out.Bytes())
}

// WriteMetrics appends the outbox and inbox samples to a combined scrape.
func (c *Client) WriteMetrics(ctx context.Context, w io.Writer) error {
	var pending int64
	var lag float64
	if err := c.db.QueryRowContext(ctx, relayStatsSQL).Scan(&pending, &lag); err != nil {
		return err
	}
	// Read the numerator first so a concurrent delivery never yields > 1.
	hits, claims := c.dedupHits.Load(), c.inboxClaims.Load()
	var ratio float64
	if claims > 0 {
		ratio = float64(hits) / float64(claims)
	}

	_, err := fmt.Fprintf(w, `# HELP outbox_relay_lag_seconds Age of the oldest pending message, including retries.
# TYPE outbox_relay_lag_seconds gauge
outbox_relay_lag_seconds %g
# HELP outbox_pending_gauge Messages awaiting delivery.
# TYPE outbox_pending_gauge gauge
outbox_pending_gauge %d
# HELP inbox_claims_total Successful inbox lookups, including in-flight and completed duplicates.
# TYPE inbox_claims_total counter
inbox_claims_total %d
# HELP inbox_dedup_hits_total Deliveries skipped because the message was already processed.
# TYPE inbox_dedup_hits_total counter
inbox_dedup_hits_total %d
# HELP inbox_dedup_hit_ratio Fraction of successful inbox lookups that found a completed message since startup.
# TYPE inbox_dedup_hit_ratio gauge
inbox_dedup_hit_ratio %g
`, lag, pending, claims, hits, ratio)
	return err
}
