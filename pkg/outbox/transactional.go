package outbox

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/dapr/go-sdk/service/common"
)

// SubscribeTx is for purely transactional consumers. A crash before commit
// rolls back the inbox claim together with all domain changes and new outbox
// rows. Never call an external service from this handler.
// Set a stable ConsumerID across all replicas of this logical subscriber.
func (c *Client) SubscribeTx(topic string, handle func(context.Context, *sql.Tx, Message) error) common.TopicEventHandler {
	return func(ctx context.Context, e *common.TopicEvent) (bool, error) {
		if e.ID == "" || (e.Topic != "" && e.Topic != topic) {
			return false, errors.New("outbox: missing event ID or wrong topic")
		}
		payload := e.RawData
		if len(payload) == 0 && e.Data != nil {
			b, err := json.Marshal(e.Data)
			if err != nil {
				return false, err
			}
			payload = b
		}
		tx, err := c.db.BeginTx(ctx, nil)
		if err != nil {
			return true, err
		}
		defer tx.Rollback()
		// Aspire can share one database across services. Scope inbox IDs to
		// the consumer and topic without exceeding the 255-byte column limit.
		claimID := fmt.Sprintf("tx:%x", sha256.Sum256([]byte(c.cfg.ConsumerID+"\x00"+topic+"\x00"+e.ID)))
		var processed sql.NullTime
		var inserted bool
		if err = tx.QueryRowContext(ctx, inboxClaimSQL, claimID, topic, c.cfg.ConsumerID).Scan(&processed, &inserted); err != nil {
			return true, err
		}
		c.inboxClaims.Add(1)
		if !inserted {
			if processed.Valid {
				c.dedupHits.Add(1)
				return false, nil
			}
			return true, errors.New("outbox: inbox claim not yet processed")
		}
		msg := Message{ID: e.ID, Topic: topic, Payload: payload, CreatedAt: time.Now()}
		if err = handle(ctx, tx, msg); err != nil {
			return true, err
		}
		if _, err = tx.ExecContext(ctx, inboxMarkDoneSQL, claimID); err != nil {
			return true, err
		}
		if err = tx.Commit(); err != nil {
			return true, err
		}
		return false, nil
	}
}
