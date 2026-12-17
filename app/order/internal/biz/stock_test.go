package biz_test

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gomall/app/order/internal/biz"
)

func TestOrderCreated_BothEntrypoints_emitReservationItems(t *testing.T) {
	for _, checkout := range []bool{false, true} {
		t.Run(map[bool]string{false: "direct", true: "checkout"}[checkout], func(t *testing.T) {
			// Arrange
			repo, box := newStubOrderRepo(), &recordingOutbox{}
			uc := biz.NewOrderUsecase(repo, box, catalogPrices{"p1": 100})
			// Act
			if checkout {
				_, err := uc.CreateForCheckout(t.Context(), checkoutInput("instance", "user"))
				require.NoError(t, err)
			} else {
				_, err := uc.Create(t.Context(), &biz.Order{Items: []biz.OrderItem{{ProductID: "p1", Quantity: 1, PriceCents: 100}}})
				require.NoError(t, err)
			}
			// Assert
			require.Len(t, box.publishCalls, 1)
			data, err := json.Marshal(box.publishCalls[0].payload)
			require.NoError(t, err)
			var event map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(data, &event))
			assert.JSONEq(t, `[{"product_id":"p1","quantity":1}]`, string(event["items"]))
		})
	}
}

func TestOrderCancel_Replay_emitsOneRelease(t *testing.T) {
	// Arrange
	repo, box := newStubOrderRepo(), &recordingOutbox{}
	uc := biz.NewOrderUsecase(repo, box, catalogPrices{"p1": 100})
	id := uuid.New()
	repo.orders[id] = &biz.Order{ID: id, Status: "PENDING"}
	// Act
	_, err := uc.UpdateStatus(t.Context(), id, "CANCELLED")
	require.NoError(t, err)
	_, err = uc.Cancel(t.Context(), id)
	// Assert
	require.NoError(t, err)
	require.Len(t, box.publishWithCalls, 1)
	assert.Equal(t, "stock.release", box.publishWithCalls[0].topic)
	assert.Equal(t, id.String()+":stock-release", box.publishWithCalls[0].opts.MessageID)
}

func TestOrderStatus_BeforeReservation_deniesManualPayment(t *testing.T) {
	// Arrange
	repo := newStubOrderRepo()
	uc := biz.NewOrderUsecase(repo, &stubOutbox{}, catalogPrices{"p1": 100})
	id := uuid.New()
	repo.orders[id] = &biz.Order{ID: id, Status: "PENDING"}
	// Act
	_, err := uc.UpdateStatus(t.Context(), id, "PAID")
	// Assert
	require.Error(t, err)
	assert.Equal(t, "PENDING", repo.orders[id].Status)
}

func TestStockOutcome_DirectAndWorkflow_correlatesAndReplays(t *testing.T) {
	for _, tc := range []struct {
		name, workflow string
		reserved       bool
		status         string
		releases       int
		notify         bool
	}{
		{"manual accepted", "", true, "PENDING", 0, false},
		{"manual rejected", "", false, "CANCELLED", 1, false},
		{"checkout reserved", "wf", true, "PENDING", 0, true},
		{"checkout rejected", "wf", false, "PENDING", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			repo, box := newStubOrderRepo(), &recordingOutbox{}
			uc := biz.NewOrderUsecase(repo, box, catalogPrices{"p1": 100})
			id := uuid.New()
			repo.orders[id] = &biz.Order{ID: id, Status: "PENDING", WorkflowInstanceID: tc.workflow}
			result := biz.StockResult{OrderID: id.String(), WorkflowInstanceID: tc.workflow, Reserved: tc.reserved}
			// Act: repeat a delivery after a lost wake-up.
			for range 2 {
				notify, err := uc.ApplyStockResult(t.Context(), result)
				require.NoError(t, err)
				assert.Equal(t, tc.notify, notify)
			}
			// Assert
			assert.Equal(t, tc.status, repo.orders[id].Status)
			assert.Equal(t, tc.reserved, repo.orders[id].StockReserved)
			assert.Len(t, box.publishWithCalls, tc.releases)
			if tc.notify {
				_, err := uc.Cancel(t.Context(), id)
				assert.ErrorIs(t, err, biz.ErrOrderCannotCancel)
				_, err = uc.UpdateStatus(t.Context(), id, "PAID")
				assert.Error(t, err)
			}
		})
	}
}

func TestStockOutcome_OtherWorkflow_rejectsWithoutMutation(t *testing.T) {
	// Arrange
	repo, box := newStubOrderRepo(), &recordingOutbox{}
	uc := biz.NewOrderUsecase(repo, box, catalogPrices{"p1": 100})
	id := uuid.New()
	repo.orders[id] = &biz.Order{ID: id, Status: "PENDING", WorkflowInstanceID: "owner"}
	// Act
	wake, err := uc.ApplyStockResult(t.Context(), biz.StockResult{OrderID: id.String(), WorkflowInstanceID: "other", Reserved: true})
	// Assert
	require.Error(t, err)
	assert.False(t, wake)
	assert.False(t, repo.orders[id].StockReserved)
	assert.Empty(t, box.publishWithCalls)
}
