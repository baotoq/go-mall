package data_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gomall/app/catalog/internal/biz"
	"gomall/app/catalog/internal/data"
	"gomall/app/catalog/internal/server"
	"gomall/pkg/outbox"

	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stockFixture struct {
	db     *sql.DB
	server http.Handler
}

func stockServer(t *testing.T) stockFixture {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open("postgres", testDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(16)
	t.Cleanup(func() { db.Close() })
	ob, err := outbox.New(db, nil, data.ProvideOutboxConfig(), newTestLogger())
	require.NoError(t, err)
	_, err = data.NewData(db, ob)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "TRUNCATE stock_reservations,stock_orders,inbox_states,outbox_messages")
	require.NoError(t, err)
	truncate(t)
	srv := kratoshttp.NewServer(kratoshttp.Timeout(30 * time.Second))
	server.NewStockSubscriber(biz.NewStockUsecase(data.NewStockRepo(ob)), ob, newTestLogger()).Register(srv)
	return stockFixture{db: db, server: srv}
}

func stockProduct(t *testing.T, n int) uuid.UUID {
	t.Helper()
	p, err := testClient.Product.Create().SetName("product").SetSlug(uuid.NewString()).SetStock(n).Save(context.Background())
	require.NoError(t, err)
	return p.ID
}

func stockLeft(t *testing.T, id uuid.UUID) int {
	t.Helper()
	p, err := testClient.Product.Get(context.Background(), id)
	require.NoError(t, err)
	return p.Stock
}

// Deliver through the same loopback-only CloudEvents routes used by Dapr.
func (f stockFixture) deliver(topic, id string, payload any) string {
	route := "/dapr/events/order/created"
	if topic == "stock.release" {
		route = "/dapr/events/stock/release"
	}
	body, err := json.Marshal(map[string]any{"id": id, "topic": topic, "data": payload})
	if err != nil {
		return err.Error()
	}
	req := httptest.NewRequest(http.MethodPost, route, bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:3001"
	rec := httptest.NewRecorder()
	f.server.ServeHTTP(rec, req)
	var ack struct {
		Status string `json:"status"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &ack) != nil {
		return rec.Body.String()
	}
	return ack.Status
}

func (f stockFixture) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, f.db.QueryRowContext(context.Background(), query, args...).Scan(&n))
	return n
}

func TestStock_DuplicateCreateAndRelease_mutatesOnce(t *testing.T) {
	// Arrange
	f := stockServer(t)
	id := stockProduct(t, 3)
	order := biz.StockOrder{OrderID: uuid.New(), WorkflowInstanceID: "wf-1", Items: []biz.StockItem{{ProductID: id, Quantity: 1}, {ProductID: id, Quantity: 1}}}
	msgID := uuid.NewString()

	// Act
	for _, evtID := range []string{msgID, msgID, uuid.NewString()} {
		require.Equal(t, "SUCCESS", f.deliver("order.created", evtID, order))
	}

	// Assert
	assert.Equal(t, 1, stockLeft(t, id))
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM stock_reservations WHERE status='reserved' AND quantity=2"))
	assert.Equal(t, 2, f.count(t, "SELECT count(*) FROM inbox_states WHERE processed_at IS NOT NULL"))
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.RemoteAddr = "127.0.0.1:3001"
	rec := httptest.NewRecorder()
	f.server.ServeHTTP(rec, req)
	assert.Contains(t, rec.Body.String(), "inbox_claims_total 3\n")
	assert.Contains(t, rec.Body.String(), "inbox_dedup_hits_total 1\n")
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM outbox_messages"))
	var payload string
	require.NoError(t, f.db.QueryRowContext(context.Background(), "SELECT payload FROM outbox_messages WHERE topic='stock.reserved'").Scan(&payload))
	var evt biz.StockReserved
	require.NoError(t, json.Unmarshal([]byte(payload), &evt))
	assert.Equal(t, order.OrderID, evt.OrderID)
	assert.Equal(t, order.WorkflowInstanceID, evt.WorkflowInstanceID)
	assert.NotZero(t, evt.ReservedAt)
	assert.Equal(t, []biz.StockItem{{ProductID: id, Quantity: 2}}, evt.Items)

	// Act
	for range 2 {
		require.Equal(t, "SUCCESS", f.deliver("stock.release", uuid.NewString(), map[string]any{"order_id": order.OrderID}))
	}
	require.Equal(t, "SUCCESS", f.deliver("order.created", uuid.NewString(), order))

	// Assert
	assert.Equal(t, 3, stockLeft(t, id))
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM stock_reservations WHERE status='released'"))
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM outbox_messages"))
}

func TestStock_RejectedOrder_noPartialReservation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		absent bool
		reason string
	}{
		{"insufficient", false, "INSUFFICIENT_STOCK"},
		{"missing", true, "PRODUCT_NOT_FOUND"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			f := stockServer(t)
			first, second := stockProduct(t, 1), uuid.New()
			if !tc.absent {
				second = stockProduct(t, 0)
			}
			order := biz.StockOrder{OrderID: uuid.New(), WorkflowInstanceID: "wf-2", Items: []biz.StockItem{{ProductID: first, Quantity: 1}, {ProductID: second, Quantity: 1}}}

			// Act
			for range 2 {
				require.Equal(t, "SUCCESS", f.deliver("order.created", uuid.NewString(), order))
			}

			// Assert
			assert.Equal(t, 1, stockLeft(t, first))
			assert.Zero(t, f.count(t, "SELECT count(*) FROM stock_reservations"))
			assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM outbox_messages"))
			var payload string
			require.NoError(t, f.db.QueryRowContext(context.Background(), "SELECT payload FROM outbox_messages WHERE topic='stock.rejected'").Scan(&payload))
			var evt biz.StockRejected
			require.NoError(t, json.Unmarshal([]byte(payload), &evt))
			assert.Equal(t, tc.reason, evt.Reason)
			assert.Equal(t, second, evt.ProductID)
			assert.Equal(t, order.OrderID, evt.OrderID)
			assert.Equal(t, order.WorkflowInstanceID, evt.WorkflowInstanceID)
			assert.ElementsMatch(t, order.Items, evt.Items)
		})
	}
}

func TestStock_ReleaseBeforeCreate_andLegacyEvents_doNotConsumeStock(t *testing.T) {
	// Arrange
	f := stockServer(t)
	id := stockProduct(t, 2)
	order := biz.StockOrder{OrderID: uuid.New(), Items: []biz.StockItem{{ProductID: id, Quantity: 1}}}

	// Act
	require.Equal(t, "SUCCESS", f.deliver("stock.release", uuid.NewString(), map[string]any{"order_id": order.OrderID}))
	require.Equal(t, "SUCCESS", f.deliver("order.created", uuid.NewString(), order))
	require.Equal(t, "SUCCESS", f.deliver("order.created", uuid.NewString(), map[string]any{"order_id": uuid.New()}))

	// Assert
	assert.Equal(t, 2, stockLeft(t, id))
	assert.Zero(t, f.count(t, "SELECT count(*) FROM stock_reservations"))
	assert.Zero(t, f.count(t, "SELECT count(*) FROM outbox_messages"))
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM stock_orders WHERE status='released'"))
}

func TestStock_ConcurrentCheckouts_onlyOneGetsLastUnit(t *testing.T) {
	// Arrange
	f := stockServer(t)
	id := stockProduct(t, 1)
	const parallel = 50
	start := make(chan struct{})
	done := make(chan string, parallel)

	// Act
	for range parallel {
		go func() {
			<-start
			done <- f.deliver("order.created", uuid.NewString(), biz.StockOrder{OrderID: uuid.New(), Items: []biz.StockItem{{ProductID: id, Quantity: 1}}})
		}()
	}
	close(start)

	// Assert
	for range parallel {
		assert.Equal(t, "SUCCESS", <-done)
	}
	assert.Zero(t, stockLeft(t, id))
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM stock_reservations"))
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM outbox_messages WHERE topic='stock.reserved'"))
	assert.Equal(t, parallel-1, f.count(t, "SELECT count(*) FROM outbox_messages WHERE topic='stock.rejected' AND payload::jsonb->>'reason'='INSUFFICIENT_STOCK'"))
}

func TestStock_OutboxFailure_rollsBackInboxAndReservation(t *testing.T) {
	// Arrange
	f := stockServer(t)
	id := stockProduct(t, 1)
	order := biz.StockOrder{OrderID: uuid.New(), Items: []biz.StockItem{{ProductID: id, Quantity: 1}}}
	eventID := uuid.NewString()
	_, err := f.db.ExecContext(context.Background(), "ALTER TABLE outbox_messages ADD CONSTRAINT simulate_outbox_failure CHECK (topic <> 'stock.reserved')")
	require.NoError(t, err)
	restore := func() {
		_, err := f.db.ExecContext(context.Background(), "ALTER TABLE outbox_messages DROP CONSTRAINT IF EXISTS simulate_outbox_failure")
		assert.NoError(t, err)
	}
	t.Cleanup(restore)

	// Act
	ack := f.deliver("order.created", eventID, order)

	// Assert
	assert.Equal(t, "RETRY", ack)
	assert.Equal(t, 1, stockLeft(t, id))
	assert.Zero(t, f.count(t, "SELECT count(*) FROM inbox_states"))
	assert.Zero(t, f.count(t, "SELECT count(*) FROM stock_orders"))
	assert.Zero(t, f.count(t, "SELECT count(*) FROM stock_reservations"))

	// Act
	restore()
	require.Equal(t, "SUCCESS", f.deliver("order.created", eventID, order))

	// Assert
	assert.Zero(t, stockLeft(t, id))
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM outbox_messages"))
}

func TestStock_DeletionDuringReservation_blocksUntilRelease(t *testing.T) {
	for _, bulk := range []bool{false, true} {
		t.Run(map[bool]string{false: "single", true: "bulk"}[bulk], func(t *testing.T) {
			// Arrange
			ctx := context.Background()
			f := stockServer(t)
			ob, err := outbox.New(f.db, nil, data.ProvideOutboxConfig(), newTestLogger())
			require.NoError(t, err)
			store, err := data.NewData(f.db, ob)
			require.NoError(t, err)
			repo := data.NewProductRepo(store, newTestLogger())
			a, b := stockProduct(t, 2), stockProduct(t, 2)
			order := biz.StockOrder{OrderID: uuid.New(), Items: []biz.StockItem{{ProductID: a, Quantity: 1}, {ProductID: b, Quantity: 1}}}
			require.Equal(t, "SUCCESS", f.deliver("order.created", uuid.NewString(), order))
			remove := func() error {
				if bulk {
					_, err := repo.DeleteAll(ctx)
					return err
				}
				return repo.Delete(ctx, a)
			}
			// Act
			err = remove()
			result := f.deliver("stock.release", uuid.NewString(), order)
			// Assert
			assert.ErrorIs(t, err, biz.ErrProductReserved)
			require.Equal(t, "SUCCESS", result)
			assert.Equal(t, 2, stockLeft(t, b))
			assert.NoError(t, remove())
		})
	}
}
