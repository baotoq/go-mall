package biz

import (
	"context"
	"database/sql"
	"time"

	orderv1 "gomall/api/order/v1"
	"gomall/pkg/money"
	"gomall/pkg/pricing"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
)

// TxExecer is the minimal SQL interface satisfied by *sql.Tx.
type TxExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// OutboxPublishOpts carries optional overrides for a Publish call.
// Kept in biz to avoid importing pkg/outbox from biz.
type OutboxPublishOpts struct {
	MessageID string
	Headers   map[string]string
}

// OutboxPublisher writes an event into the transactional outbox.
// TODO: This interface is duplicated across services; extract to pkg/outbox once
// a second consumer exists.
type OutboxPublisher interface {
	Publish(ctx context.Context, tx TxExecer, topic string, payload any) (string, error)
	// PublishWithOpts is like Publish but forwards message-ID and headers for
	// idempotent, trace-correlated delivery (used by saga activities).
	PublishWithOpts(ctx context.Context, tx TxExecer, topic string, payload any, opts OutboxPublishOpts) (string, error)
}

var (
	ErrOrderNotFound     = errors.NotFound(orderv1.ErrorReason_ORDER_NOT_FOUND.String(), "order not found")
	ErrOrderCannotCancel = errors.BadRequest(orderv1.ErrorReason_ORDER_CANNOT_CANCEL.String(), "order cannot be cancelled")
	ErrOrderAlreadyPaid  = errors.BadRequest(orderv1.ErrorReason_ORDER_ALREADY_PAID.String(), "order already paid")
	ErrOrderEmptyItems   = errors.BadRequest(orderv1.ErrorReason_ORDER_EMPTY_ITEMS.String(), "order must have at least one item")
	ErrPaymentConflict   = errors.BadRequest(orderv1.ErrorReason_ORDER_ALREADY_PAID.String(), "order already paid with different payment id")
)

type OrderItem struct {
	ProductID     string
	Name          string
	PriceCents    int64
	Currency      string
	ImageURL      string
	Quantity      int32
	SubtotalCents int64
}

type Order struct {
	DisplayCurrency    string
	DisplayLocale      string
	FXQuoteToken       string
	CouponCode         string
	CouponQuoteToken   string
	ExpectedTotalCents *int64
	PriceSnapshot      *pricing.Snapshot
	ID                 uuid.UUID
	UserID             string
	SessionID          string
	Items              []OrderItem
	TotalCents         int64
	Currency           string
	Status             string
	StockReserved      bool
	PaymentID          string
	WorkflowInstanceID string
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

type OrderRepo interface {
	Create(ctx context.Context, o *Order) (*Order, error)
	CreateWithEvent(ctx context.Context, o *Order, emit func(context.Context, TxExecer, *Order) error) (*Order, error)
	GetByID(ctx context.Context, id uuid.UUID) (*Order, error)
	// GetByWorkflowInstanceID returns the order tied to a Dapr workflow instance.
	// found=false (with nil error) means no such order exists yet.
	GetByWorkflowInstanceID(ctx context.Context, workflowInstanceID string) (*Order, bool, error)
	ListByUser(ctx context.Context, userID, status string, page, pageSize int) ([]*Order, int, error)
	// Transition atomically checks the previous status and commits the optional outbox event.
	Transition(ctx context.Context, id uuid.UUID, from, to string, emit func(TxExecer) error) (*Order, error)
	ListExpiredManualOrderIDs(ctx context.Context, cutoff time.Time, limit int) ([]uuid.UUID, error)
	RecordReservation(ctx context.Context, id uuid.UUID) error
	MarkPaid(ctx context.Context, id uuid.UUID, paymentID string, emit func(TxExecer) error) (*Order, error)
	// RunInTx executes fn inside a new database transaction. Used by saga
	// activities that need to commit outbox rows atomically.
	RunInTx(ctx context.Context, fn func(tx TxExecer) error) error
}

type OrderUsecase struct {
	fxRates *money.FXRates
	coupons CouponService
	policy  pricing.Policy
	repo    OrderRepo
	ob      OutboxPublisher
	catalog CatalogClient
}

func NewOrderUsecase(repo OrderRepo, ob OutboxPublisher, catalog CatalogClient) *OrderUsecase {
	return &OrderUsecase{repo: repo, ob: ob, catalog: catalog}
}

func (uc *OrderUsecase) Create(ctx context.Context, o *Order) (*Order, error) {
	if len(o.Items) == 0 {
		return nil, ErrOrderEmptyItems
	}
	if err := o.calculateTotals(); err != nil {
		return nil, err
	}
	if err := validateCatalogPrices(ctx, uc.catalog, o); err != nil {
		return nil, err
	}
	if err := o.quote(ctx, uc.policy, uc.coupons, uc.fxRates, o.ExpectedTotalCents); err != nil {
		return nil, err
	}
	o.Status = "PENDING"
	return uc.repo.CreateWithEvent(ctx, o, func(ctx context.Context, tx TxExecer, created *Order) error {
		_, err := uc.ob.Publish(ctx, tx, TopicOrderCreated, OrderCreatedEvent{
			OrderID:    created.ID.String(),
			Items:      stockItems(created.Items),
			UserID:     created.UserID,
			TotalCents: created.TotalCents,
			Currency:   created.Currency,
		})
		return err
	})
}

func (o *Order) calculateTotals() error {
	if o.Currency == "" {
		o.Currency = "USD"
	}
	total := money.Zero(o.Currency)
	for i := range o.Items {
		item := &o.Items[i]
		subtotal, next, err := addItemTotal(total, item.PriceCents, item.Quantity)
		if err != nil {
			return err
		}
		item.SubtotalCents = subtotal.Cents
		if item.Currency == "" {
			item.Currency = o.Currency
		}
		total = next
	}
	o.TotalCents = total.Cents
	return nil
}

func addItemTotal(total money.Money, priceCents int64, quantity int32) (money.Money, money.Money, error) {
	reason := orderv1.ErrorReason_INVALID_ARGUMENT.String()
	if quantity <= 0 {
		return money.Money{}, money.Money{}, errors.BadRequest(reason, "item quantity must be greater than zero")
	}
	if priceCents < 0 {
		return money.Money{}, money.Money{}, errors.BadRequest(reason, "item price must be non-negative")
	}
	subtotal, err := money.New(priceCents, total.Currency).Mul(int64(quantity))
	if err == nil {
		var next money.Money
		next, err = total.Add(subtotal)
		if err == nil {
			return subtotal, next, nil
		}
	}
	return money.Money{}, money.Money{}, errors.BadRequest(reason, "order total is too large").WithCause(err)
}

func (uc *OrderUsecase) GetByID(ctx context.Context, id uuid.UUID) (*Order, error) {
	return uc.repo.GetByID(ctx, id)
}

func (uc *OrderUsecase) ListOrders(ctx context.Context, userID, status string, page, pageSize int) ([]*Order, int, error) {
	return uc.repo.ListByUser(ctx, userID, status, page, pageSize)
}

func isValidStatus(s string) bool {
	switch s {
	case "PENDING", "PAID", "SHIPPED", "DELIVERED", "CANCELLED":
		return true
	}
	return false
}

func (uc *OrderUsecase) UpdateStatus(ctx context.Context, id uuid.UUID, status string) (*Order, error) {
	invalid := errors.BadRequest(orderv1.ErrorReason_INVALID_ARGUMENT.String(), "invalid status transition")
	if !isValidStatus(status) {
		return nil, invalid
	}
	if status == "CANCELLED" {
		return uc.Cancel(ctx, id)
	}
	cur, err := uc.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if status == cur.Status {
		return cur, nil
	}
	// Payment confirmation is only accepted through MarkPaid, never as a
	// caller-supplied status change.
	switch {
	case cur.Status == "PAID" && status == "SHIPPED":
	case cur.Status == "SHIPPED" && status == "DELIVERED":
	default:
		return nil, invalid
	}
	return uc.repo.Transition(ctx, id, cur.Status, status, nil)
}

func (uc *OrderUsecase) Cancel(ctx context.Context, id uuid.UUID) (*Order, error) {
	return uc.cancel(ctx, id, "")
}

func (uc *OrderUsecase) cancel(ctx context.Context, id uuid.UUID, workflowID string) (*Order, error) {
	cur, err := uc.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if cur.Status == "CANCELLED" {
		return cur, nil
	}
	// A caller cannot release a workflow's stock behind an in-flight charge.
	if cur.Status != "PENDING" || cur.WorkflowInstanceID != workflowID {
		return nil, ErrOrderCannotCancel
	}
	return uc.repo.Transition(ctx, id, "PENDING", "CANCELLED", func(tx TxExecer) error {
		_, err := uc.ob.PublishWithOpts(ctx, tx, TopicStockRelease, StockRelease{OrderID: id.String()}, OutboxPublishOpts{MessageID: id.String() + ":stock-release"})
		return err
	})
}

func (uc *OrderUsecase) MarkPaid(ctx context.Context, id uuid.UUID, paymentID string) (*Order, error) {
	cur, err := uc.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if cur.Status == "PAID" || cur.Status == "SHIPPED" || cur.Status == "DELIVERED" {
		// Idempotent replay: same payment_id is success; different payment_id is a conflict.
		if cur.PaymentID == paymentID {
			return cur, nil
		}
		return nil, ErrPaymentConflict
	}
	if cur.Status == "CANCELLED" {
		return nil, ErrOrderCannotCancel
	}
	if paymentID == "" {
		return nil, errors.BadRequest(orderv1.ErrorReason_INVALID_ARGUMENT.String(), "missing payment ID")
	}
	return uc.repo.MarkPaid(ctx, id, paymentID, func(tx TxExecer) error {
		// Historical V1 orders never reserved inventory. Record the payment
		// but do not initiate fulfillment until a separate reconciliation.
		if !cur.StockReserved || cur.WorkflowInstanceID == "" {
			return nil
		}
		event := OrderConfirmedEvent{
			OrderID: id.String(), UserID: cur.UserID, Currency: cur.Currency,
			TotalCents: cur.TotalCents, Items: stockItems(cur.Items), ConfirmedAt: time.Now().UTC(),
		}
		_, err := uc.ob.PublishWithOpts(ctx, tx, TopicOrderConfirmed, event, OutboxPublishOpts{MessageID: id.String() + ":order-confirmed"})
		return err
	})
}
