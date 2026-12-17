package biz

import "time"

const TopicOrderCreated = "order.created"

type OrderCreatedEvent struct {
	Items              []StockItem `json:"items,omitempty"`
	OrderID            string      `json:"order_id"`
	UserID             string      `json:"user_id"`
	TotalCents         int64       `json:"total_cents"`
	Currency           string      `json:"currency"`
	WorkflowInstanceID string      `json:"workflow_instance_id,omitempty"`
}

const (
	TopicStockRelease  = "stock.release"
	TopicStockReserved = "stock.reserved"
	TopicStockRejected = "stock.rejected"
)

type StockItem struct {
	ProductID string `json:"product_id"`
	Quantity  int32  `json:"quantity"`
}

func stockItems(items []OrderItem) []StockItem {
	out := make([]StockItem, len(items))
	for i, v := range items {
		out[i] = StockItem{ProductID: v.ProductID, Quantity: v.Quantity}
	}
	return out
}

type StockRelease struct {
	OrderID string `json:"order_id"`
}

type StockResult struct {
	OrderID            string `json:"order_id"`
	WorkflowInstanceID string `json:"workflow_instance_id,omitempty"`
	Reserved           bool   `json:"reserved"`
	Reason             string `json:"reason,omitempty"`
}

const TopicOrderConfirmed = "order.confirmed"

// OrderConfirmedEvent is the fulfillment boundary; no credential, address,
// provider token, or client-supplied price is included.
type OrderConfirmedEvent struct {
	OrderID     string      `json:"order_id"`
	UserID      string      `json:"user_id"`
	TotalCents  int64       `json:"total_cents"`
	Currency    string      `json:"currency"`
	Items       []StockItem `json:"items"`
	ConfirmedAt time.Time   `json:"confirmed_at"`
}
