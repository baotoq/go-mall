package data

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/data/ent"
	entorder "gomall/app/order/internal/data/ent/order"
	"gomall/app/order/internal/data/ent/schema"
	"gomall/app/order/internal/promotion"
	"gomall/pkg/audit"
	"gomall/pkg/money"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
)

func (r *orderRepo) GetByWorkflowInstanceID(ctx context.Context, workflowInstanceID string) (*biz.Order, bool, error) {
	o, err := r.data.db.Order.Query().
		Where(entorder.WorkflowInstanceID(workflowInstanceID)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return entToOrder(o), true, nil
}

type orderRepo struct {
	data *Data
	log  *slog.Logger
}

func NewOrderRepo(data *Data, logger *slog.Logger) biz.OrderRepo {
	return &orderRepo{data: data, log: logger}
}

func (r *orderRepo) Create(ctx context.Context, o *biz.Order) (*biz.Order, error) {
	return r.CreateWithEvent(ctx, o, nil)
}

func (r *orderRepo) CreateWithEvent(ctx context.Context, o *biz.Order, emit func(context.Context, biz.TxExecer, *biz.Order) error) (*biz.Order, error) {
	sqlTx, err := r.data.sqlDB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer func() { _ = sqlTx.Rollback() }()

	drv := entsql.NewDriver(dialect.Postgres, entsql.Conn{ExecQuerier: sqlTx})
	txClient := ent.NewClient(ent.Driver(drv))

	q := txClient.Order.Create().
		SetUserID(o.UserID).
		SetSessionID(o.SessionID).
		SetItems(bizItemsToSchema(o.Items)).
		SetTotalCents(o.TotalCents).
		SetCurrency(o.Currency).
		SetStatus(o.Status)
	if o.PriceSnapshot != nil {
		q = q.SetPriceSnapshot(o.PriceSnapshot)
	}
	if o.PaymentID != "" {
		q = q.SetPaymentID(o.PaymentID)
	}
	if o.WorkflowInstanceID != "" {
		q = q.SetWorkflowInstanceID(o.WorkflowInstanceID)
	}
	result, err := q.Save(ctx)
	if err != nil {
		return nil, err
	}
	created := entToOrder(result)

	if snapshot := created.PriceSnapshot; snapshot != nil && snapshot.CouponCode != "" {
		if err := promotion.Redeem(ctx, sqlTx, snapshot.CouponCode, created.UserID,
			snapshot.Currency, snapshot.SubtotalCents, snapshot.DiscountCents, created.ID); err != nil {
			if errors.Is(err, promotion.ErrUnavailable) {
				return nil, biz.ErrCouponUnavailable
			}
			return nil, err
		}
	}
	if snapshot := created.PriceSnapshot; snapshot != nil && snapshot.FX != nil {
		if err := snapshot.FX.Verify(money.New(created.TotalCents, created.Currency), time.Now()); err != nil {
			return nil, biz.ErrFXUnavailable
		}
	}
	if emit != nil {
		if err := emit(ctx, sqlTx, created); err != nil {
			return nil, err
		}
	}

	if err := audit.Append(ctx, sqlTx, audit.Record{ID: audit.StableID(audit.OrderCreated, created.ID, ""), Action: audit.OrderCreated, Resource: created.ID, Next: created.Status, Amount: &audit.Money{Cents: created.TotalCents, Currency: created.Currency}}); err != nil {
		return nil, err
	}

	if err := sqlTx.Commit(); err != nil {
		return nil, err
	}
	return created, nil
}

func (r *orderRepo) GetByID(ctx context.Context, id uuid.UUID) (*biz.Order, error) {
	o, err := r.data.db.Order.Query().
		Where(entorder.ID(id)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, biz.ErrOrderNotFound
		}
		return nil, err
	}
	return entToOrder(o), nil
}

func (r *orderRepo) ListByUser(ctx context.Context, userID, status string, page, pageSize int) ([]*biz.Order, int, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize

	q := r.data.db.Order.Query().Where(entorder.UserID(userID))
	if status != "" {
		q = q.Where(entorder.Status(status))
	}

	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, 0, err
	}

	orders, err := q.Offset(offset).Limit(pageSize).All(ctx)
	if err != nil {
		return nil, 0, err
	}

	result := make([]*biz.Order, 0, len(orders))
	for _, o := range orders {
		result = append(result, entToOrder(o))
	}
	return result, total, nil
}

func (r *orderRepo) ListExpiredManualOrderIDs(ctx context.Context, cutoff time.Time, limit int) ([]uuid.UUID, error) {
	return r.data.db.Order.Query().
		Where(
			entorder.Status("PENDING"),
			entorder.CreatedAtLTE(cutoff),
			entorder.Or(entorder.WorkflowInstanceIDIsNil(), entorder.WorkflowInstanceID("")),
			entorder.Or(entorder.PaymentIDIsNil(), entorder.PaymentID("")),
		).
		Order(entorder.ByCreatedAt(), entorder.ByID()).
		Limit(limit).
		IDs(ctx)
}

func (r *orderRepo) RecordReservation(ctx context.Context, id uuid.UUID) error {
	_, err := r.data.db.Order.Update().Where(entorder.ID(id), entorder.Status("PENDING"), entorder.StockReserved(false)).SetStockReserved(true).Save(ctx)
	return err
}

func (r *orderRepo) Transition(ctx context.Context, id uuid.UUID, from, to string, emit func(biz.TxExecer) error) (*biz.Order, error) {
	return r.transition(ctx, id, from, to, "", emit)
}

func (r *orderRepo) transition(ctx context.Context, id uuid.UUID, from, to, paymentID string, emit func(biz.TxExecer) error) (*biz.Order, error) {
	tx, err := r.data.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	drv := entsql.NewDriver(dialect.Postgres, entsql.Conn{ExecQuerier: tx})
	client := ent.NewClient(ent.Driver(drv))
	change := client.Order.Update().Where(entorder.ID(id), entorder.Status(from)).SetStatus(to)
	if paymentID != "" {
		change = change.SetPaymentID(paymentID)
	}
	if to == "CANCELLED" {
		change = change.SetStockReserved(false)
	}
	n, err := change.Save(ctx)
	if err != nil {
		return nil, err
	}
	row, err := client.Order.Get(ctx, id)
	if ent.IsNotFound(err) {
		return nil, biz.ErrOrderNotFound
	}
	if err != nil {
		return nil, err
	}
	if n == 0 && paymentID != "" && row.Status == "PAID" && row.PaymentID != paymentID {
		return nil, biz.ErrPaymentConflict
	}
	if n == 0 && row.Status != to {
		return nil, biz.ErrOrderCannotCancel
	}
	if n != 0 && to == "CANCELLED" && row.PriceSnapshot != nil && row.PriceSnapshot.CouponCode != "" {
		if err := promotion.Release(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	if n != 0 && emit != nil {
		if err := emit(tx); err != nil {
			return nil, err
		}
	}
	if n != 0 {
		var amount *audit.Money
		if to == "PAID" {
			amount = &audit.Money{Cents: row.TotalCents, Currency: row.Currency}
		}
		if err := audit.Append(ctx, tx, audit.Record{ID: audit.StableID(audit.OrderTransition, id, from+":"+to), Action: audit.OrderTransition, Resource: id, Previous: from, Next: to, Amount: amount}); err != nil {
			return nil, err
		}
	}

	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return entToOrder(row), nil
}

func (r *orderRepo) RunInTx(ctx context.Context, fn func(tx biz.TxExecer) error) error {
	sqlTx, err := r.data.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = sqlTx.Rollback() }()
	if err := fn(sqlTx); err != nil {
		return err
	}
	return sqlTx.Commit()
}

func (r *orderRepo) MarkPaid(ctx context.Context, id uuid.UUID, paymentID string, emit func(biz.TxExecer) error) (*biz.Order, error) {
	return r.transition(ctx, id, "PENDING", "PAID", paymentID, emit)
}

func bizItemsToSchema(items []biz.OrderItem) []schema.OrderItem {
	out := make([]schema.OrderItem, len(items))
	for i, it := range items {
		out[i] = schema.OrderItem{
			ProductID:     it.ProductID,
			Name:          it.Name,
			PriceCents:    it.PriceCents,
			Currency:      it.Currency,
			ImageURL:      it.ImageURL,
			Quantity:      it.Quantity,
			SubtotalCents: it.SubtotalCents,
		}
	}
	return out
}

func schemaItemsToBiz(items []schema.OrderItem) []biz.OrderItem {
	out := make([]biz.OrderItem, len(items))
	for i, it := range items {
		out[i] = biz.OrderItem{
			ProductID:     it.ProductID,
			Name:          it.Name,
			PriceCents:    it.PriceCents,
			Currency:      it.Currency,
			ImageURL:      it.ImageURL,
			Quantity:      it.Quantity,
			SubtotalCents: it.SubtotalCents,
		}
	}
	return out
}

func entToOrder(o *ent.Order) *biz.Order {
	wid := ""
	if o.WorkflowInstanceID != nil {
		wid = *o.WorkflowInstanceID
	}
	return &biz.Order{
		ID:                 o.ID,
		UserID:             o.UserID,
		SessionID:          o.SessionID,
		Items:              schemaItemsToBiz(o.Items),
		TotalCents:         o.TotalCents,
		PriceSnapshot:      o.PriceSnapshot,
		Currency:           o.Currency,
		Status:             o.Status,
		StockReserved:      o.StockReserved,
		PaymentID:          o.PaymentID,
		WorkflowInstanceID: wid,
		CreatedAt:          o.CreatedAt,
		UpdatedAt:          o.UpdatedAt,
	}
}
