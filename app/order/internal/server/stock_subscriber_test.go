package server_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"gomall/app/order/internal/server"
)

func TestSubscriber_StockEvents_registersBothTopics(t *testing.T) {
	// Arrange
	sub := &server.OrderSubscriber{}
	// Act
	topics := map[string]string{}
	for _, binding := range sub.Subscriptions() {
		topics[binding.Topic] = binding.Route
	}
	// Assert
	assert.Equal(t, "/dapr/events/stock/reserved", topics["stock.reserved"])
	assert.Equal(t, "/dapr/events/stock/rejected", topics["stock.rejected"])
}
