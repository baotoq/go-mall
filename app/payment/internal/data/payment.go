package data

import (
	"context"
	"log/slog"

	"gomall/app/payment/internal/biz"
	"gomall/app/payment/internal/data/ent"
	entpayment "gomall/app/payment/internal/data/ent/payment"
	"gomall/pkg/audit"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
)

type paymentRepo struct {
	data *Data
	log  *slog.Logger
}

func NewPaymentRepo(data *Data, logger *slog.Logger) biz.PaymentRepo {
	return &paymentRepo{data: data, log: logger}
}

func (r *paymentRepo) Create(ctx context.Context, p *biz.Payment) (*biz.Payment, error) {
	q := r.data.db.Payment.Create().
		SetOrderID(p.OrderID).
		SetUserID(p.UserID).
		SetAmountCents(p.AmountCents).
		SetProvider(p.Provider).
		SetStatus(p.Status).
		SetAttempt(p.Attempt)
	// Currency defaults to "USD" via the ent schema when not set; callers in
	// the saga path always populate this field, making the branch below always
	// true in practice. The guard is kept so that the schema default fires
	// correctly when currency is omitted (SetCurrency("") would store "" instead
	// of the schema default).
	if p.Currency != "" {
		q = q.SetCurrency(p.Currency)
	}
	if p.WorkflowInstanceID != nil {
		q = q.SetWorkflowInstanceID(*p.WorkflowInstanceID)
	}
	result, err := q.Save(ctx)
	if err != nil {
		return nil, err
	}
	return entToPayment(result), nil
}

func (r *paymentRepo) GetByID(ctx context.Context, id uuid.UUID) (*biz.Payment, error) {
	p, err := r.data.db.Payment.Query().
		Where(entpayment.ID(id)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, biz.ErrPaymentNotFound
		}
		return nil, err
	}
	return entToPayment(p), nil
}

func (r *paymentRepo) List(ctx context.Context, userID, orderID string, page, pageSize int) ([]*biz.Payment, int, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize

	query := r.data.db.Payment.Query()
	if userID != "" || orderID == "" {
		query.Where(entpayment.UserID(userID))
	}
	if orderID != "" {
		query.Where(entpayment.OrderID(orderID))
	}
	total, err := query.Clone().Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	payments, err := query.Order(entpayment.ByCreatedAt(), entpayment.ByID()).
		Offset(offset).
		Limit(pageSize).
		All(ctx)
	if err != nil {
		return nil, 0, err
	}

	result := make([]*biz.Payment, 0, len(payments))
	for _, p := range payments {
		result = append(result, entToPayment(p))
	}
	return result, total, nil
}

func (r *paymentRepo) UpdateStatus(ctx context.Context, id uuid.UUID, status string) (*biz.Payment, error) {
	return r.UpdateStatusInTx(ctx, id, status, func(_ context.Context, _ biz.TxExecer, p *biz.Payment) error {
		if p.Status != "COMPLETED" || status != "REFUNDED" || p.Provider == biz.StripeTest || p.WorkflowInstanceID != nil {
			return biz.ErrPaymentInvalidTransition
		}
		return nil
	})
}

func (r *paymentRepo) GetByWorkflowAndAttempt(ctx context.Context, workflowInstanceID string, attempt int32) (*biz.Payment, error) {
	p, err := r.data.db.Payment.Query().
		Where(
			entpayment.WorkflowInstanceID(workflowInstanceID),
			entpayment.Attempt(attempt),
		).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, biz.ErrPaymentNotFound
		}
		return nil, err
	}
	return entToPayment(p), nil
}

// UpdateStatusInTx claims the observed state before writing the outbox event.
// Only one concurrent transition can commit for that state.
func (r *paymentRepo) UpdateStatusInTx(ctx context.Context, id uuid.UUID, status string, emit func(ctx context.Context, tx biz.TxExecer, p *biz.Payment) error) (*biz.Payment, error) {
	sqlTx, err := r.data.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = sqlTx.Rollback() }()

	drv := entsql.NewDriver(dialect.Postgres, entsql.Conn{ExecQuerier: sqlTx})
	txClient := ent.NewClient(ent.Driver(drv))

	p, err := txClient.Payment.Query().
		Where(entpayment.ID(id)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, biz.ErrPaymentNotFound
		}
		return nil, err
	}
	bizP := entToPayment(p)

	affected, err := txClient.Payment.Update().
		Where(entpayment.ID(id), entpayment.Status(p.Status)).SetStatus(status).Save(ctx)
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, biz.ErrPaymentInvalidTransition
	}
	if err := emit(ctx, sqlTx, bizP); err != nil {
		return nil, err
	}
	updated, err := txClient.Payment.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	if err = audit.Append(ctx, sqlTx, audit.Record{ID: audit.StableID(audit.PaymentTransition, id, p.Status+":"+status), Action: audit.PaymentTransition, Resource: id, Previous: p.Status, Next: status, Amount: &audit.Money{Cents: p.AmountCents, Currency: p.Currency}}); err != nil {
		return nil, err
	}
	if err := sqlTx.Commit(); err != nil {
		return nil, err
	}
	return entToPayment(updated), nil
}

func entToPayment(p *ent.Payment) *biz.Payment {
	return &biz.Payment{
		ID:                 p.ID,
		OrderID:            p.OrderID,
		UserID:             p.UserID,
		AmountCents:        p.AmountCents,
		Currency:           p.Currency,
		Status:             p.Status,
		Provider:           p.Provider,
		ProviderIntentID:   p.ProviderIntentID,
		WorkflowInstanceID: p.WorkflowInstanceID,
		Attempt:            p.Attempt,
		CreatedAt:          p.CreatedAt,
		UpdatedAt:          p.UpdatedAt,
	}
}

// NewIntentStore is the narrow write interface for the provider binding.
func NewIntentStore(data *Data, logger *slog.Logger) biz.IntentStore {
	return &paymentRepo{data: data, log: logger}
}

func (r *paymentRepo) BindIntent(ctx context.Context, id uuid.UUID, intentID string) error {
	n, err := r.data.db.Payment.Update().Where(
		entpayment.ID(id), entpayment.Status("PENDING"),
		entpayment.ProviderIntentIDIsNil(),
	).SetProviderIntentID(intentID).Save(ctx)
	if err != nil || n > 0 {
		return err
	}
	p, err := r.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if p.ProviderIntentID != nil && *p.ProviderIntentID == intentID {
		return nil
	}
	return biz.ErrWebhookMismatch
}
