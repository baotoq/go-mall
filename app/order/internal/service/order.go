package service

import (
	"context"

	v1 "gomall/api/order/v1"
	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/conf"

	"github.com/go-kratos/kratos/v3/errors"
)

type OrderService struct {
	v1.UnimplementedOrderServiceServer
	v1.UnimplementedAdminOrderServiceServer
	uc       *biz.OrderUsecase
	checkout *biz.CheckoutUsecase
	sagaCfg  *conf.Saga
}

func NewOrderService(uc *biz.OrderUsecase, checkout *biz.CheckoutUsecase, sagaCfg *conf.Saga) *OrderService {
	return &OrderService{uc: uc, checkout: checkout, sagaCfg: sagaCfg}
}

func (s *OrderService) CreateOrder(ctx context.Context, req *v1.CreateOrderRequest) (*v1.Order, error) {
	userID, err := orderSubject(ctx)
	if err != nil {
		return nil, err
	}
	if req.SessionId == "" {
		return nil, errors.BadRequest(v1.ErrorReason_INVALID_ARGUMENT.String(), "session_id required")
	}
	if len(req.Items) == 0 {
		return nil, errors.BadRequest(v1.ErrorReason_INVALID_ARGUMENT.String(), "items required")
	}
	items := make([]biz.OrderItem, 0, len(req.Items))
	for _, it := range req.Items {
		items = append(items, biz.OrderItem{
			ProductID:  it.GetProductId(),
			Name:       it.GetName(),
			PriceCents: it.GetPriceCents(),
			ImageURL:   it.GetImageUrl(),
			Quantity:   it.GetQuantity(),
		})
	}
	o := &biz.Order{
		DisplayCurrency:    req.DisplayCurrency,
		DisplayLocale:      req.DisplayLocale,
		FXQuoteToken:       req.FxQuoteToken,
		CouponCode:         req.CouponCode,
		CouponQuoteToken:   req.CouponQuoteToken,
		ExpectedTotalCents: req.ExpectedTotalCents,
		UserID:             userID,
		SessionID:          req.SessionId,
		Items:              items,
		Currency:           req.Currency,
	}
	res, err := s.uc.Create(ctx, o)
	if err != nil {
		return nil, err
	}
	return bizToOrder(res), nil
}

func (s *OrderService) GetOrder(ctx context.Context, req *v1.GetOrderRequest) (*v1.Order, error) {
	res, err := s.ownedOrder(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	return bizToOrder(res), nil
}

func (s *OrderService) ListOrders(ctx context.Context, req *v1.ListOrdersRequest) (*v1.ListOrdersResponse, error) {
	userID, err := orderSubject(ctx)
	if err != nil {
		return nil, err
	}
	var statusStr string
	if req.Status != v1.OrderStatus_ORDER_STATUS_UNSPECIFIED {
		statusStr = v1.OrderStatus_name[int32(req.Status)]
	}
	if req.UseCursor || req.Cursor != "" {
		if req.Page != 0 || (req.Status != v1.OrderStatus_ORDER_STATUS_UNSPECIFIED && statusStr == "") {
			return nil, errors.BadRequest(v1.ErrorReason_INVALID_ARGUMENT.String(), "invalid page or status for order cursor")
		}
		orders, next, err := s.uc.ListCursor(ctx, userID, statusStr, req.Cursor, int(req.PageSize))
		if err != nil {
			return nil, err
		}
		resp := &v1.ListOrdersResponse{NextCursor: next}
		for _, order := range orders {
			resp.Orders = append(resp.Orders, bizToOrder(order))
		}
		return resp, nil
	}
	orders, total, err := s.uc.ListOrders(ctx, userID, statusStr, int(req.Page), int(req.PageSize))
	if err != nil {
		return nil, err
	}
	resp := &v1.ListOrdersResponse{Total: int32(total)}
	for _, o := range orders {
		resp.Orders = append(resp.Orders, bizToOrder(o))
	}
	return resp, nil
}

func (s *OrderService) UpdateOrderStatus(ctx context.Context, req *v1.UpdateOrderStatusRequest) (*v1.Order, error) {
	order, err := s.ownedOrder(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	// The payment ledger owns settlement. No public status setter, including
	// an operator's, can substitute for a confirmed payment.
	switch req.Status {
	case v1.OrderStatus_PAID:
		return nil, errors.Forbidden(v1.ErrorReason_INVALID_ARGUMENT.String(), "payment confirmation required")
	case v1.OrderStatus_SHIPPED, v1.OrderStatus_DELIVERED:
		if !isOrderAdmin(ctx) {
			return nil, errors.Forbidden(v1.ErrorReason_INVALID_ARGUMENT.String(), "order operator required")
		}
	}
	statusStr := v1.OrderStatus_name[int32(req.Status)]
	res, err := s.uc.UpdateStatus(ctx, order.ID, statusStr)
	if err != nil {
		return nil, err
	}
	return bizToOrder(res), nil
}

func (s *OrderService) CancelOrder(ctx context.Context, req *v1.CancelOrderRequest) (*v1.Order, error) {
	order, err := s.ownedOrder(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	res, err := s.uc.Cancel(ctx, order.ID)
	if err != nil {
		return nil, err
	}
	return bizToOrder(res), nil
}

func bizToOrder(o *biz.Order) *v1.Order {
	statusVal, ok := v1.OrderStatus_value[o.Status]
	if !ok {
		statusVal = int32(v1.OrderStatus_ORDER_STATUS_UNSPECIFIED)
	}
	items := make([]*v1.OrderItem, 0, len(o.Items))
	for _, it := range o.Items {
		items = append(items, &v1.OrderItem{
			ProductId:     it.ProductID,
			Name:          it.Name,
			PriceCents:    it.PriceCents,
			Currency:      it.Currency,
			ImageUrl:      it.ImageURL,
			Quantity:      it.Quantity,
			SubtotalCents: it.SubtotalCents,
		})
	}
	subtotal, tax, shipping, bps := o.TotalCents, int64(0), int64(0), int64(0)
	var discount int64
	var coupon string
	if quote := o.PriceSnapshot; quote != nil {
		subtotal, tax, shipping, bps = quote.SubtotalCents, quote.TaxCents, quote.ShippingCents, quote.TaxBasisPoints
		discount, coupon = quote.DiscountCents, quote.CouponCode
	}
	return &v1.Order{
		FxQuote: fxProto(o.PriceSnapshot), DisplayLocale: displayLocale(o.PriceSnapshot),
		DiscountCents: discount, CouponCode: coupon,
		SubtotalCents: subtotal, TaxCents: tax, ShippingCents: shipping, TaxBasisPoints: bps,
		Id:         o.ID.String(),
		UserId:     o.UserID,
		SessionId:  o.SessionID,
		Items:      items,
		TotalCents: o.TotalCents,
		Currency:   o.Currency,
		Status:     v1.OrderStatus(statusVal),
		PaymentId:  o.PaymentID,
		CreatedAt:  o.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		UpdatedAt:  o.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
}
