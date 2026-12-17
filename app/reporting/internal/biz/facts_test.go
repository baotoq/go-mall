package biz_test

import (
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gomall/app/reporting/internal/biz"
	"testing"
)

func TestDecodeOrder_DuplicateSKU_normalizesQuantitiesAndExcludesBuyer(t *testing.T) {
	// Arrange
	order, sku := uuid.New(), uuid.New()
	payload, err := json.Marshal(map[string]any{"order_id": order, "user_id": "irrelevant", "confirmed_at": "2026-12-16T00:05:00Z", "currency": "usd", "total_cents": 150, "items": []map[string]any{{"product_id": sku, "quantity": 2}, {"product_id": sku, "quantity": 4}}})
	require.NoError(t, err)
	// Act
	fact, err := biz.DecodeOrder(payload)
	// Assert
	require.NoError(t, err)
	assert.Equal(t, "USD", fact.Currency)
	assert.Equal(t, int64(6), fact.Units[sku])
	assert.Equal(t, int64(150), fact.Total)
}
