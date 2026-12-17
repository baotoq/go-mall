package delivery_test

import (
	"context"
	"testing"

	"gomall/app/notification/internal/biz"
	"gomall/app/notification/internal/delivery"

	"github.com/stretchr/testify/require"
)

func TestSender_DisabledChannels_neverAttemptDispatch(t *testing.T) {
	// Arrange
	sender, err := delivery.New(false, false, nil)
	require.NoError(t, err)
	// Act
	emailErr := sender.Send(context.Background(), biz.Delivery{Channel: "email"})
	webhookErr := sender.Send(context.Background(), biz.Delivery{Channel: "webhook"})
	// Assert
	require.Error(t, emailErr)
	require.Error(t, webhookErr)
}

func TestSender_MissingOrUnsafeSettings_rejectedBeforeSending(t *testing.T) {
	// Arrange
	secret := map[string]string{"NOTIFICATION_WEBHOOK_URL": "http://example.invalid"}
	// Act
	_, emailErr := delivery.New(true, false, secret)
	_, webhookErr := delivery.New(false, true, secret)
	// Assert
	require.Error(t, emailErr)
	require.Error(t, webhookErr)
}
