package biz

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

const StripeTest = "stripe-test"

var (
	ErrWebhookInvalid  = errors.New("invalid payment event")
	ErrWebhookMismatch = errors.New("payment event does not match ledger")
	ErrProviderPending = errors.New("gateway payment requires reconciliation")
)

// Provider only receives persisted, server-derived checkout payments. A
// request being accepted by the gateway is not a terminal payment outcome.
type Provider interface {
	Name() string
	CreateIntent(context.Context, *Payment) (string, error)
	VerifyWebhook(raw []byte, signature string) (*ProviderResult, error)
}

type IntentStore interface {
	BindIntent(context.Context, uuid.UUID, string) error
}

type ProviderResult struct {
	PaymentID   uuid.UUID
	IntentID    string
	AmountCents int64
	Currency    string
	Succeeded   bool
}

func NewPaymentUsecaseWithProvider(repo PaymentRepo, ob OutboxPublisher, intents IntentStore, provider Provider) *PaymentUsecase {
	return &PaymentUsecase{repo: repo, outbox: ob, provider: provider, intents: intents}
}

func (uc *PaymentUsecase) GatewayEnabled() bool { return uc.provider != nil }

// SubmitIntent also handles redelivery after a timeout or a failed DB bind:
// the same persisted payment always supplies the same provider idempotency key.
func (uc *PaymentUsecase) SubmitIntent(ctx context.Context, p *Payment) error {
	if p.Status != "PENDING" || p.ProviderIntentID != nil || p.Provider == "dapr-workflow" {
		return nil
	}
	if uc.provider == nil || p.Provider != uc.provider.Name() {
		// A restart in ledger-only mode must not ACK an unsubmitted intent.
		if p.Provider == StripeTest {
			return ErrProviderPending
		}
		return nil
	}
	if p.ID == uuid.Nil || p.WorkflowInstanceID == nil || *p.WorkflowInstanceID == "" || p.Attempt <= 0 || p.AmountCents <= 0 || len(p.Currency) != 3 || p.CreatedAt.IsZero() || time.Since(p.CreatedAt) >= 23*time.Hour {
		// Don't retry after the provider's idempotency retention window.
		return ErrProviderPending
	}
	id, err := uc.provider.CreateIntent(ctx, p)
	if err != nil || id == "" {
		return ErrProviderPending
	}
	return uc.intents.BindIntent(ctx, p.ID, id)
}

func (uc *PaymentUsecase) HandleWebhook(ctx context.Context, raw []byte, signature string) error {
	if uc.provider == nil {
		return ErrWebhookInvalid
	}
	result, err := uc.provider.VerifyWebhook(raw, signature)
	if err != nil {
		return ErrWebhookInvalid
	}
	if result == nil {
		return nil // authenticated, unrelated notification
	}
	p, err := uc.repo.GetByID(ctx, result.PaymentID)
	if err != nil {
		return err
	}
	if p.Provider != uc.provider.Name() || p.WorkflowInstanceID == nil || p.AmountCents != result.AmountCents || !strings.EqualFold(p.Currency, result.Currency) {
		return ErrWebhookMismatch
	}
	if p.ProviderIntentID == nil {
		return ErrProviderPending // webhook raced CreateIntent
	}
	if *p.ProviderIntentID != result.IntentID {
		return ErrWebhookMismatch
	}

	status := "FAILED"
	if result.Succeeded {
		status = "COMPLETED"
	}
	if p.Status == status {
		return nil
	}
	if p.Status != "PENDING" {
		return ErrWebhookMismatch
	}

	// The repository conditionally claims PENDING and emits the corresponding
	// order event in the same transaction. Two verified deliveries may race.
	_, err = uc.transition(ctx, p.ID, status, "provider_declined", true)
	if errors.Is(err, ErrPaymentInvalidTransition) {
		latest, lookupErr := uc.repo.GetByID(ctx, p.ID)
		if lookupErr != nil {
			return lookupErr
		}
		if latest.Status == status {
			return nil
		}
		return ErrWebhookMismatch
	}
	return err
}
