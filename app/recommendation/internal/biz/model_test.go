package biz_test

import (
	"encoding/hex"
	"encoding/json"
	"testing"

	"gomall/app/recommendation/internal/biz"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfirmedOrder_DuplicateLinesAndIdentity_onlyUniqueSKUs(t *testing.T) {
	// Arrange
	first := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	second := uuid.MustParse("22222222-2222-4222-8222-222222222222")
	id := uuid.New()
	raw, err := json.Marshal(map[string]any{"order_id": id, "user_id": "test-person", "items": []map[string]any{{"product_id": second, "quantity": 5}, {"product_id": first}, {"product_id": second}}})
	require.NoError(t, err)

	// Act
	order, err := biz.DecodeConfirmed(raw)

	// Assert
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{first, second}, order.Products)
	assert.NotEmpty(t, order.Fingerprint)
	assert.NotContains(t, hex.EncodeToString(order.Fingerprint[:]), id.String())
}
