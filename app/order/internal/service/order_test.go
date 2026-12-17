package service_test

import (
	"context"
	"testing"
	"time"

	kratosJWT "github.com/go-kratos/kratos/contrib/middleware/jwt/v3"
	"github.com/go-kratos/kratos/v3/errors"
	jwtv5 "github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "gomall/api/order/v1"
	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/conf"
	"gomall/app/order/internal/service"
)

type stubOrderRepo struct {
	orders map[uuid.UUID]*biz.Order
}

func newStubRepo() *stubOrderRepo {
	return &stubOrderRepo{orders: make(map[uuid.UUID]*biz.Order)}
}

func (r *stubOrderRepo) Create(_ context.Context, o *biz.Order) (*biz.Order, error) {
	o.ID = uuid.New()
	o.CreatedAt = time.Now()
	o.UpdatedAt = time.Now()
	cp := *o
	r.orders[cp.ID] = &cp
	return &cp, nil
}

func (r *stubOrderRepo) CreateWithEvent(ctx context.Context, o *biz.Order, emit func(context.Context, biz.TxExecer, *biz.Order) error) (*biz.Order, error) {
	created, err := r.Create(ctx, o)
	if err != nil {
		return nil, err
	}
	if err := emit(ctx, nil, created); err != nil {
		return nil, err
	}
	return created, nil
}

type stubOutbox struct{}

func (s *stubOutbox) Publish(_ context.Context, _ biz.TxExecer, _ string, _ any) (string, error) {
	return "stub-id", nil
}

func (r *stubOrderRepo) GetByID(_ context.Context, id uuid.UUID) (*biz.Order, error) {
	o, ok := r.orders[id]
	if !ok {
		return nil, biz.ErrOrderNotFound
	}
	cp := *o
	return &cp, nil
}

func (r *stubOrderRepo) ListByUser(_ context.Context, userID, status string, _, _ int) ([]*biz.Order, int, error) {
	var out []*biz.Order
	for _, o := range r.orders {
		if o.UserID != userID {
			continue
		}
		if status != "" && o.Status != status {
			continue
		}
		cp := *o
		out = append(out, &cp)
	}
	return out, len(out), nil
}

func (r *stubOrderRepo) ListExpiredManualOrderIDs(_ context.Context, cutoff time.Time, limit int) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	for id, order := range r.orders {
		if order.Status == "PENDING" && order.WorkflowInstanceID == "" && order.PaymentID == "" && !order.CreatedAt.After(cutoff) {
			ids = append(ids, id)
			if len(ids) == limit {
				break
			}
		}
	}
	return ids, nil
}

func (r *stubOrderRepo) RecordReservation(_ context.Context, id uuid.UUID) error {
	r.orders[id].StockReserved = true
	return nil
}

func (r *stubOrderRepo) Transition(_ context.Context, id uuid.UUID, from, status string, emit func(biz.TxExecer) error) (*biz.Order, error) {
	o, ok := r.orders[id]
	if !ok {
		return nil, biz.ErrOrderNotFound
	}
	if o.Status != from {
		return nil, biz.ErrOrderCannotCancel
	}
	if emit != nil {
		if err := emit(nil); err != nil {
			return nil, err
		}
	}
	if status == "CANCELLED" {
		o.StockReserved = false
	}
	o.Status = status
	o.UpdatedAt = time.Now()
	cp := *o
	return &cp, nil
}

func (r *stubOrderRepo) MarkPaid(_ context.Context, id uuid.UUID, paymentID string, emit func(biz.TxExecer) error) (*biz.Order, error) {
	o, ok := r.orders[id]
	if !ok {
		return nil, biz.ErrOrderNotFound
	}
	if emit != nil {
		if err := emit(nil); err != nil {
			return nil, err
		}
	}
	o.PaymentID = paymentID
	o.Status = "PAID"
	o.UpdatedAt = time.Now()
	cp := *o
	return &cp, nil
}

func (r *stubOrderRepo) GetByWorkflowInstanceID(_ context.Context, workflowInstanceID string) (*biz.Order, bool, error) {
	for _, o := range r.orders {
		if o.WorkflowInstanceID == workflowInstanceID {
			cp := *o
			return &cp, true, nil
		}
	}
	return nil, false, nil
}

func (r *stubOrderRepo) RunInTx(_ context.Context, fn func(biz.TxExecer) error) error {
	return fn(nil)
}

func (s *stubOutbox) PublishWithOpts(_ context.Context, _ biz.TxExecer, _ string, _ any, _ biz.OutboxPublishOpts) (string, error) {
	return "stub-id", nil
}

type catalogFixture struct{}

func (catalogFixture) GetProduct(_ context.Context, id string) (biz.CatalogProduct, error) {
	if id != "p1" {
		return biz.CatalogProduct{}, biz.ErrProductUnavailable
	}
	return biz.CatalogProduct{PriceCents: 100, Currency: "USD", Name: "Widget"}, nil
}

func newSvc(repo *stubOrderRepo) *service.OrderService {
	return service.NewOrderService(biz.NewOrderUsecase(repo, &stubOutbox{}, catalogFixture{}), nil, nil)
}

func TestOrderService_CreateOrder_validatesEmptyItems(t *testing.T) {
	svc := newSvc(newStubRepo())
	_, err := svc.CreateOrder(orderCaller("u1"), &v1.CreateOrderRequest{
		UserId: "u1", SessionId: "s1",
	})
	assert.Error(t, err)
}

func TestOrderService_CreateOrder_persistsAndReturnsPending(t *testing.T) {
	svc := newSvc(newStubRepo())
	got, err := svc.CreateOrder(orderCaller("u1"), &v1.CreateOrderRequest{
		UserId:    "u1",
		SessionId: "s1",
		Currency:  "USD",
		Items: []*v1.CreateOrderItem{
			{ProductId: "p1", Name: "Widget", PriceCents: 100, Quantity: 2},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, v1.OrderStatus_PENDING, got.Status)
	assert.Equal(t, int64(200), got.TotalCents)
}

func TestOrderService_GetOrder_invalidUUIDRejected(t *testing.T) {
	svc := newSvc(newStubRepo())
	_, err := svc.GetOrder(orderCaller("u1"), &v1.GetOrderRequest{Id: "not-a-uuid"})
	assert.Error(t, err)
}

func TestOrderService_GetOrder_notFoundPropagates(t *testing.T) {
	svc := newSvc(newStubRepo())
	_, err := svc.GetOrder(orderCaller("u1"), &v1.GetOrderRequest{Id: uuid.NewString()})
	assert.Error(t, err)
}

func TestOrderService_UpdateOrderStatus_enforcesSettlementAndShippingAuthority(t *testing.T) {
	for _, tc := range []struct {
		name, role, from string
		to               v1.OrderStatus
		allowed          bool
	}{
		{"buyer cannot settle", "shopper", "PENDING", v1.OrderStatus_PAID, false},
		{"admin cannot settle", "order-admin", "PENDING", v1.OrderStatus_PAID, false},
		{"buyer cannot ship", "shopper", "PAID", v1.OrderStatus_SHIPPED, false},
		{"buyer cannot deliver", "shopper", "SHIPPED", v1.OrderStatus_DELIVERED, false},
		{"order operator ships", "order-admin", "PAID", v1.OrderStatus_SHIPPED, true},
		{"order operator delivers", "order-admin", "SHIPPED", v1.OrderStatus_DELIVERED, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			repo := newStubRepo()
			svc := newSvc(repo)
			id := uuid.New()
			repo.orders[id] = &biz.Order{ID: id, UserID: "buyer", StockReserved: true, Status: tc.from}
			claims := jwtv5.MapClaims{"sub": "buyer", "realm_access": map[string]any{"roles": []any{tc.role}}}
			ctx := kratosJWT.NewContext(t.Context(), claims)
			// Act
			got, err := svc.UpdateOrderStatus(ctx, &v1.UpdateOrderStatusRequest{Id: id.String(), Status: tc.to})
			// Assert
			if !tc.allowed {
				require.Error(t, err)
				assert.Equal(t, int32(403), errors.FromError(err).Code)
				assert.Equal(t, tc.from, repo.orders[id].Status)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.to, got.Status)
		})
	}
}

func TestOrderService_CancelOrder_pendingOrder(t *testing.T) {
	repo := newStubRepo()
	svc := newSvc(repo)
	created, err := svc.CreateOrder(orderCaller("u1"), &v1.CreateOrderRequest{
		UserId: "u1", SessionId: "s1",
		Items: []*v1.CreateOrderItem{{ProductId: "p1", PriceCents: 100, Quantity: 1}},
	})
	require.NoError(t, err)

	got, err := svc.CancelOrder(orderCaller("u1"), &v1.CancelOrderRequest{Id: created.Id})
	require.NoError(t, err)
	assert.Equal(t, v1.OrderStatus_CANCELLED, got.Status)
}

func TestOrderService_ListOrders_returnsList(t *testing.T) {
	repo := newStubRepo()
	svc := newSvc(repo)
	_, err := svc.CreateOrder(orderCaller("u1"), &v1.CreateOrderRequest{
		UserId: "u1", SessionId: "s1",
		Items: []*v1.CreateOrderItem{{ProductId: "p1", PriceCents: 100, Quantity: 1}},
	})
	require.NoError(t, err)

	got, err := svc.ListOrders(orderCaller("u1"), &v1.ListOrdersRequest{UserId: "u1", Page: 1, PageSize: 10})
	require.NoError(t, err)
	assert.Equal(t, int32(1), got.Total)
	assert.Len(t, got.Orders, 1)
}

func orderCaller(subject string) context.Context {
	return kratosJWT.NewContext(context.Background(), jwtv5.MapClaims{"sub": subject})
}

func TestOrderService_OrderOwnership_usesAuthenticatedSubject(t *testing.T) {
	t.Parallel()

	// Arrange
	svc := newSvc(newStubRepo())
	owner := orderCaller("owner")
	other := orderCaller("other")
	input := &v1.CreateOrderRequest{
		UserId: "other", SessionId: "session", Currency: "USD",
		Items: []*v1.CreateOrderItem{{ProductId: "p1", Name: "Item", PriceCents: 100, Quantity: 1}},
	}

	// Act
	created, err := svc.CreateOrder(owner, input)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "owner", created.GetUserId())
	_, err = svc.GetOrder(other, &v1.GetOrderRequest{Id: created.GetId()})
	require.Error(t, err)
	assert.Equal(t, v1.ErrorReason_ORDER_NOT_FOUND.String(), errors.FromError(err).Reason)
	_, err = svc.UpdateOrderStatus(other, &v1.UpdateOrderStatusRequest{Id: created.GetId(), Status: v1.OrderStatus_PAID})
	require.Error(t, err)
	assert.Equal(t, v1.ErrorReason_ORDER_NOT_FOUND.String(), errors.FromError(err).Reason)
	_, err = svc.CancelOrder(other, &v1.CancelOrderRequest{Id: created.GetId()})
	require.Error(t, err)
	assert.Equal(t, v1.ErrorReason_ORDER_NOT_FOUND.String(), errors.FromError(err).Reason)
	ownerList, err := svc.ListOrders(owner, &v1.ListOrdersRequest{})
	require.NoError(t, err)
	require.Len(t, ownerList.GetOrders(), 1)
	assert.Equal(t, v1.OrderStatus_PENDING, ownerList.GetOrders()[0].GetStatus())
	otherList, err := svc.ListOrders(other, &v1.ListOrdersRequest{UserId: "owner"})
	require.NoError(t, err)
	assert.Empty(t, otherList.GetOrders())
}

func TestOrderService_CreateOrderStalePrice_rejectsBeforePersistence(t *testing.T) {
	t.Parallel()

	// Arrange
	repo := newStubRepo()
	svc := newSvc(repo)
	request := &v1.CreateOrderRequest{
		SessionId: "s1", Currency: "USD",
		Items: []*v1.CreateOrderItem{{ProductId: "p1", PriceCents: 99, Quantity: 2}},
	}

	// Act
	_, err := svc.CreateOrder(orderCaller("owner"), request)

	// Assert
	require.Error(t, err)
	assert.Equal(t, v1.ErrorReason_PRICE_MISMATCH.String(), errors.FromError(err).Reason)
	assert.Empty(t, repo.orders)
}

func TestOrderService_CheckoutStalePrice_rejectsBeforeScheduling(t *testing.T) {
	t.Parallel()
	// Arrange
	uc := biz.NewCheckoutUsecase(nil, nil, biz.SagaConfig{MaxPaymentAttempts: 3}, nil, catalogFixture{})
	svc := service.NewOrderService(nil, uc, &conf.Saga{Enabled: true})
	req := &v1.CheckoutRequest{
		IdempotencyKey: uuid.NewString(), SessionId: "s1", Currency: "USD",
		Items: []*v1.OrderItem{{ProductId: "p1", PriceCents: 99, Quantity: 2}},
	}

	// Act
	_, err := svc.Checkout(orderCaller("owner"), req)

	// Assert
	require.Error(t, err)
	assert.Equal(t, v1.ErrorReason_PRICE_MISMATCH.String(), errors.FromError(err).Reason)
}
