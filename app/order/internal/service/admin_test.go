package service_test

import (
	"context"
	"testing"

	kratosJWT "github.com/go-kratos/kratos/contrib/middleware/jwt/v3"
	"github.com/go-kratos/kratos/v3/errors"
	jwt "github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"

	v1 "gomall/api/order/v1"
	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/service"
)

func TestGetOrderSummary_OperatorGetsOnlyOperationalFields(t *testing.T) {
	// Arrange
	repo := newStubRepo()
	svc := service.NewOrderService(biz.NewOrderUsecase(repo, nil, nil), nil, nil)
	fixture, err := repo.Create(context.Background(), &biz.Order{UserID: "buyer-private", SessionID: "session-private", PaymentID: "payment-private", Currency: "USD", TotalCents: 1250, Status: "DELIVERED"})
	require.NoError(t, err)
	req := &v1.GetOrderSummaryRequest{Id: fixture.ID.String()}

	// Act
	_, deny := svc.GetOrderSummary(context.Background(), req)
	operator := kratosJWT.NewContext(context.Background(), jwt.MapClaims{
		"sub": "clerk", "realm_access": map[string]any{"roles": []any{"gomall-admin", "order-admin"}},
	})
	out, err := svc.GetOrderSummary(operator, req)

	// Assert
	require.True(t, errors.IsForbidden(deny))
	require.NoError(t, err)
	require.Equal(t, v1.OrderStatus_DELIVERED, out.Status)
	body, err := protojson.Marshal(out)
	require.NoError(t, err)
	require.NotContains(t, string(body), "private")
	require.NotContains(t, string(body), "userId")
	require.NotContains(t, string(body), "paymentId")
}
