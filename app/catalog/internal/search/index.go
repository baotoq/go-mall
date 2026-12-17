// Package search is the optional, self-hosted catalog search projection.
package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gomall/pkg/outbox"
)

type Change struct {
	ProductID uuid.UUID `json:"product_id"`
}
type execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func Queue(ctx context.Context, tx execer, id uuid.UUID) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO catalog_search_queue(product_id) VALUES($1)
    ON CONFLICT(product_id) DO UPDATE SET revision=catalog_search_queue.revision+1`, id)
	return err
}

// Consume runs inside SubscribeTx. Never replay old product snapshots: re-read
// the latest catalog row, or issue an idempotent delete if it has disappeared.
func Consume(ctx context.Context, tx *sql.Tx, msg outbox.Message) error {
	var event Change
	if json.Unmarshal(msg.Payload, &event) != nil || event.ProductID == uuid.Nil {
		return errors.New("invalid product event")
	}
	return Queue(ctx, tx, event.ProductID)
}

type Engine struct {
	db     *sql.DB
	index  *Meili
	ready  atomic.Bool
	cancel context.CancelFunc
	done   chan struct{}
}

func New(db *sql.DB, index *Meili) *Engine {
	return &Engine{db: db, index: index, done: make(chan struct{})}
}

// Provide starts no worker without an explicit endpoint. On transient failures
// the worker retries without taking down catalog reads or blocking startup.
func Provide(db *sql.DB, logger *slog.Logger) (*Engine, func(), error) {
	url := os.Getenv("MEILISEARCH_URL")
	if url == "" {
		return New(db, nil), func() {}, nil
	}
	index, err := NewMeili(url, os.Getenv("MEILISEARCH_API_KEY"))
	if err != nil {
		return nil, nil, err
	}
	engine := New(db, index)
	ctx, cancel := context.WithCancel(context.Background())
	engine.cancel = cancel
	go engine.run(ctx, logger)
	return engine, func() { engine.cancel(); <-engine.done }, nil
}

func (e *Engine) run(ctx context.Context, logger *slog.Logger) {
	defer close(e.done)
	prepared := false
	for ctx.Err() == nil {
		deadline, cancel := context.WithTimeout(ctx, 15*time.Second)
		var err error
		if !prepared {
			err = e.Prepare(deadline)
			prepared = err == nil
		}
		if err == nil {
			err = e.Sync(deadline)
		}
		cancel()
		delay := time.Second
		if err != nil && ctx.Err() == nil {
			logger.Warn("catalog search indexing deferred", "error", err)
			delay = 10 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (e *Engine) Prepare(ctx context.Context) error {
	if err := e.index.prepare(ctx); err != nil {
		return err
	}
	if _, err := e.db.ExecContext(ctx, `INSERT INTO catalog_search_queue(product_id) SELECT id FROM products ON CONFLICT DO NOTHING`); err != nil {
		return err
	}
	e.ready.Store(true)
	return nil
}

// Sync serializes batches across replicas. The advisory lock only blocks other
// indexers, never product writers. The revision guard retains concurrent edits.
func (e *Engine) Sync(ctx context.Context) error {
	tx, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var acquired bool
	if err = tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(742715901)").Scan(&acquired); err != nil || !acquired {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT product_id,revision FROM catalog_search_queue ORDER BY product_id LIMIT 100")
	if err != nil {
		return err
	}
	defer rows.Close()
	dirty := map[string]int64{}
	var ids []string
	for rows.Next() {
		var id string
		var rev int64
		if err = rows.Scan(&id, &rev); err != nil {
			return err
		}
		dirty[id] = rev
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil || len(ids) == 0 {
		return err
	}
	docs, err := load(ctx, tx, "WHERE id=ANY($1::uuid[])", pq.Array(ids))
	if err != nil {
		return err
	}
	found := map[string]bool{}
	for _, doc := range docs {
		found[doc.ID.String()] = true
	}
	var removed []string
	for _, id := range ids {
		if !found[id] {
			removed = append(removed, id)
		}
	}
	if err = e.index.apply(ctx, docs, removed); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err = tx.ExecContext(ctx, "DELETE FROM catalog_search_queue WHERE product_id=$1 AND revision=$2", id, dirty[id]); err != nil {
			return err
		}
	}
	return tx.Commit()
}
