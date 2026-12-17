// Package refunds is the internal contract between Returns and Payment.
// The return UUID doubles as the immutable provider idempotency key.
package refunds

import "github.com/google/uuid"

const (
	Requested = "refund.requested"
	Confirmed = "payment.refunded"
)

type Request struct {
	ReturnID  uuid.UUID `json:"return_id"`
	PaymentID uuid.UUID `json:"payment_id"`
	OrderID   uuid.UUID `json:"order_id"`
	UserID    string    `json:"user_id"`
	Amount    int64     `json:"amount_cents"`
	Currency  string    `json:"currency"`
}

func (r Request) Valid() bool {
	return r.ReturnID != uuid.Nil && r.PaymentID != uuid.Nil && r.OrderID != uuid.Nil && r.UserID != "" && len(r.Currency) == 3 && r.Amount > 0
}

type Receipt struct {
	Request
	Reference string `json:"refund_reference"`
}
