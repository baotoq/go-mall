package biz_test

import (
	"testing"

	"gomall/app/notification/internal/biz"

	"github.com/stretchr/testify/assert"
)

func TestRender_RecipientLocale_localizesWithEnglishFallback(t *testing.T) {
	for _, tc := range []struct{ locale, want string }{{"vi-VN", "Đơn hàng đã được xác nhận"}, {"en-US", "Order confirmed"}, {"de-DE", "Bestellung bestätigt"}, {"it", "Order confirmed"}} {
		t.Run(tc.locale, func(t *testing.T) {
			// Arrange
			item := biz.Event{Topic: "order.confirmed", OrderID: "abc"}
			// Act
			n := biz.Render(item, tc.locale)
			// Assert
			assert.Equal(t, tc.want, n.Title)
			assert.Contains(t, n.Body, "abc")
		})
	}
}
