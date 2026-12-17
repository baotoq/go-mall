package outbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/dapr/go-sdk/service/common"
	"github.com/google/uuid"
)

// Message is delivered to inbox consumer handlers.
type Message struct {
	ID        string
	Topic     string
	Payload   json.RawMessage
	Headers   map[string]string
	CreatedAt time.Time
}

// Handler processes an inbox message.
type Handler func(ctx context.Context, msg Message) error

// Subscribe wraps handler with inbox deduplication keyed on e.ID.
// The handler must tolerate replay after a crash or a two-minute lease expiry.
// Use SubscribeTx for effects that can commit with the inbox claim.
func (c *Client) Subscribe(topic string, handler Handler) common.TopicEventHandler {
	return func(ctx context.Context, e *common.TopicEvent) (retry bool, err error) {
		messageID := e.ID
		if messageID == "" {
			messageID = uuid.NewString()
			c.log.Warn(fmt.Sprintf("outbox inbox: received event without ID on topic %s; generated fallback %s", topic, messageID))
		}

		var lease time.Time
		err = c.db.QueryRowContext(ctx, leaseInboxSQL, messageID, topic, c.cfg.ConsumerID).Scan(&lease)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return true, err
		}
		c.inboxClaims.Add(1)
		if errors.Is(err, sql.ErrNoRows) {
			var done bool
			if err = c.db.QueryRowContext(ctx, inboxDoneSQL, messageID).Scan(&done); err != nil {
				return true, err
			}
			if done {
				c.dedupHits.Add(1)
			}
			return !done, nil
		}

		// Build the message payload.
		var payload json.RawMessage
		if len(e.RawData) > 0 {
			payload = json.RawMessage(e.RawData)
		} else if e.Data != nil {
			b, marshalErr := json.Marshal(e.Data)
			if marshalErr != nil {
				return true, fmt.Errorf("outbox inbox: marshal payload for %s: %w", messageID, marshalErr)
			}
			payload = json.RawMessage(b)
		}

		headers := map[string]string{
			"cloudevent.id":     e.ID,
			"cloudevent.source": e.Source,
			"cloudevent.type":   e.Type,
		}
		msg := Message{
			ID:        messageID,
			Topic:     topic,
			Payload:   payload,
			Headers:   headers,
			CreatedAt: time.Now(),
		}

		if handlerErr := handler(ctx, msg); handlerErr != nil {
			// Roll back the inbox claim using a fresh context — the handler ctx may be cancelled.
			rollbackCtx, rollbackCancel := context.WithTimeout(context.Background(), 5*time.Second)
			if _, dbErr := c.db.ExecContext(rollbackCtx, inboxRollbackSQL, messageID, lease); dbErr != nil {
				c.log.Error(fmt.Sprintf("outbox inbox: rollback failed for %s: %v", messageID, dbErr))
			}
			rollbackCancel()
			return true, handlerErr
		}

		// Mark done using a fresh context so a cancelled request ctx doesn't orphan the row.
		markCtx, markCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer markCancel()
		result, err := c.db.ExecContext(markCtx, finishLeaseSQL, messageID, lease)
		if err != nil {
			return true, err
		}
		n, err := result.RowsAffected()
		return err != nil || n == 0, err
	}
}
