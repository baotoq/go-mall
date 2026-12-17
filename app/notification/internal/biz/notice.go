// Package biz owns the notification contract and locale templates.
package biz

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	Welcome   = "user.created"
	Created   = "order.created"
	Confirmed = "order.confirmed"
	Shipped   = "order.shipped"
	Failed    = "payment.failed"
)

type Event struct {
	Topic   string `json:"-"`
	UserID  string `json:"user_id"`
	OrderID string `json:"order_id"`
	Locale  string `json:"locale"`
}

type Notice struct {
	ID        string    `json:"id"`
	Topic     string    `json:"topic"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

type Delivery struct {
	ID      string
	Channel string
	UserID  string
	Notice  Notice
}

func (e *Event) Normalize() error {
	switch e.Topic {
	case "shipment.created":
		e.Topic = Shipped
	case Welcome, Created, Confirmed, Shipped, Failed:
	default:
		return errors.New("unknown notification topic")
	}
	if e.Topic != Welcome {
		id, err := uuid.Parse(e.OrderID)
		if err != nil || id == uuid.Nil {
			return errors.New("invalid order ID")
		}
		e.OrderID = id.String()
	} else {
		e.OrderID = ""
	}
	if e.Topic == Failed {
		// Payment events carry no recipient. Only the Order projection can supply it.
		e.UserID = ""
	} else if strings.TrimSpace(e.UserID) == "" || len(e.UserID) > 128 {
		return errors.New("invalid notification subject")
	}
	e.Locale = language(e.Locale)
	return nil
}

func language(locale string) string {
	switch strings.SplitN(strings.ToLower(locale), "-", 2)[0] {
	case "vi":
		return "vi"
	case "de":
		return "de"
	default:
		return "en"
	}
}

type copyPair struct{ title, body string }

var translations = map[string]map[string]copyPair{
	"en": {
		Welcome:   {"Welcome to GoMall", "Your account is ready."},
		Confirmed: {"Order confirmed", "We confirmed order %s."},
		Shipped:   {"Order shipped", "Order %s is on its way."},
		Failed:    {"Payment attempt failed", "Check the latest payment status for order %s before trying again."},
	},
	"vi": {
		Welcome:   {"Chào mừng bạn đến với GoMall", "Tài khoản của bạn đã sẵn sàng."},
		Confirmed: {"Đơn hàng đã được xác nhận", "GoMall đã xác nhận đơn hàng %s."},
		Shipped:   {"Đơn hàng đang được giao", "Đơn hàng %s đã được gửi đi."},
		Failed:    {"Thanh toán chưa thành công", "Kiểm tra trạng thái thanh toán của đơn %s trước khi thử lại."},
	},
	"de": {
		Welcome:   {"Willkommen bei GoMall", "Dein Konto ist bereit."},
		Confirmed: {"Bestellung bestätigt", "Deine Bestellung %s wurde bestätigt."},
		Shipped:   {"Bestellung versandt", "Deine Bestellung %s ist unterwegs."},
		Failed:    {"Zahlungsversuch fehlgeschlagen", "Prüfe den Zahlungsstatus der Bestellung %s vor einem neuen Versuch."},
	},
}

func Render(e Event, locale string) Notice {
	text := translations[language(locale)][e.Topic]
	body := text.body
	if e.Topic != Welcome {
		body = fmt.Sprintf(body, e.OrderID)
	}
	return Notice{Topic: e.Topic, Title: text.title, Body: body}
}
