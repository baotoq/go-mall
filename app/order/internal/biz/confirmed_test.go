package biz_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gomall/app/order/internal/biz"
)

func TestMarkPaid_Replay_emitsOneConfirmationForReservedCheckout(t *testing.T) {
	// Arrange
	repo, box := newStubOrderRepo(), &recordingOutbox{}
	uc := biz.NewOrderUsecase(repo, box, catalogPrices{"p1": 100})
	order, err := uc.CreateForCheckout(t.Context(), checkoutInput("wf", "buyer"))
	require.NoError(t, err)
	id := uuid.MustParse(order)
	_, err = uc.ApplyStockResult(t.Context(), biz.StockResult{OrderID: order, WorkflowInstanceID: "wf", Reserved: true})
	require.NoError(t, err)
	// Act
	for range 2 {
		saved, err := uc.MarkPaid(t.Context(), id, "payment")
		require.NoError(t, err)
		assert.Equal(t, "PAID", saved.Status)
	}
	// Assert
	require.Len(t, box.publishWithCalls, 1)
	call := box.publishWithCalls[0]
	assert.Equal(t, "order.confirmed", call.topic)
	assert.Equal(t, order+":order-confirmed", call.opts.MessageID)
	raw, err := json.Marshal(call.payload)
	require.NoError(t, err)
	var event map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &event))
	assert.Len(t, event, 6)
	assert.JSONEq(t, `"`+order+`"`, string(event["order_id"]))
	assert.JSONEq(t, `"buyer"`, string(event["user_id"]))
	assert.JSONEq(t, `100`, string(event["total_cents"]))
	assert.JSONEq(t, `"USD"`, string(event["currency"]))
	assert.JSONEq(t, `[{"product_id":"p1","quantity":1}]`, string(event["items"]))
	var confirmed time.Time
	require.NoError(t, json.Unmarshal(event["confirmed_at"], &confirmed))
	assert.False(t, confirmed.IsZero())
}
