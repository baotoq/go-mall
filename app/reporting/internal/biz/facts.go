// Package biz holds the PII-free facts and analytics result contract.
package biz

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

const OrderConfirmed = "order.confirmed"
const PaymentRefunded = "payment.refunded"

type Order struct {
	Key      [sha256.Size]byte
	At       time.Time
	Currency string
	Total    int64
	Units    map[uuid.UUID]int64
}
type Refund struct {
	Key, OrderKey [sha256.Size]byte
	Currency      string
	Total         int64
}
type CurrencyTotals struct {
	Currency         string `json:"currency"`
	ConfirmedOrders  string `json:"confirmed_orders"`
	OrdersWithRefund string `json:"orders_with_refund"`
	Gross            string `json:"gross_cents"`
	Refunded         string `json:"refunded_cents"`
	Net              string `json:"net_cents"`
	AverageOrder     string `json:"average_order_cents"`
	RefundRate       string `json:"refund_rate"`
}
type TopProduct struct {
	Currency       string    `json:"currency"`
	ProductID      uuid.UUID `json:"product_id"`
	ConfirmedUnits string    `json:"confirmed_units"`
}
type Report struct {
	From                  string           `json:"from"`
	To                    string           `json:"to"`
	Totals                []CurrencyTotals `json:"currencies"`
	TopProducts           []TopProduct     `json:"top_products"`
	Conversion            *string          `json:"conversion_rate"`
	ConversionUnavailable string           `json:"conversion_unavailable_reason"`
}
type Store interface {
	RecordOrder(context.Context, *sql.Tx, Order) error
	RecordRefund(context.Context, *sql.Tx, Refund) error
	Commerce(context.Context, time.Time, time.Time) (Report, error)
}

var isoCurrency = regexp.MustCompile("^[A-Z]{3}$")

func DecodeOrder(raw json.RawMessage) (Order, error) {
	var e struct {
		ID       uuid.UUID `json:"order_id"`
		At       time.Time `json:"confirmed_at"`
		Currency string    `json:"currency"`
		Amount   *int64    `json:"total_cents"`
		Items    []struct {
			ID  uuid.UUID `json:"product_id"`
			Qty int32     `json:"quantity"`
		} `json:"items"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return Order{}, errors.New("invalid order fact")
	}
	e.Currency = strings.ToUpper(e.Currency)
	if e.ID == uuid.Nil || e.At.IsZero() || e.Amount == nil || *e.Amount < 0 || !isoCurrency.MatchString(e.Currency) || len(e.Items) == 0 {
		return Order{}, errors.New("incomplete order fact")
	}
	o := Order{Key: sha256.Sum256(e.ID[:]), At: e.At.UTC(), Currency: e.Currency, Total: *e.Amount, Units: make(map[uuid.UUID]int64)}
	for _, item := range e.Items {
		if item.ID == uuid.Nil || item.Qty <= 0 {
			return Order{}, errors.New("invalid order item")
		}
		o.Units[item.ID] += int64(item.Qty)
	}
	return o, nil
}

func DecodeRefund(raw json.RawMessage) (Refund, error) {
	var e struct {
		ID       uuid.UUID `json:"return_id"`
		OrderID  uuid.UUID `json:"order_id"`
		Currency string    `json:"currency"`
		Amount   int64     `json:"amount_cents"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return Refund{}, errors.New("invalid refund fact")
	}
	e.Currency = strings.ToUpper(e.Currency)
	if e.ID == uuid.Nil || e.OrderID == uuid.Nil || e.Amount <= 0 || !isoCurrency.MatchString(e.Currency) {
		return Refund{}, errors.New("incomplete refund fact")
	}
	return Refund{Key: sha256.Sum256(e.ID[:]), OrderKey: sha256.Sum256(e.OrderID[:]), Currency: e.Currency, Total: e.Amount}, nil
}
