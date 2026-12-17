package biz

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"gomall/pkg/money"
	"gomall/pkg/pricing"

	workflowapi "github.com/dapr/durabletask-go/api"
	"github.com/dapr/durabletask-go/api/protos"
	"github.com/dapr/durabletask-go/workflow"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// ErrCheckoutMissingKey is returned when Schedule is called without an
// idempotency_key. Service-layer validators should catch this earlier; the
// biz-layer guard exists for direct callers (tests, future internal flows).
var ErrCheckoutMissingKey = errors.New("checkout: idempotency_key required")

// ErrInvalidSagaConfig is returned when the SagaConfig in use is missing
// required values (e.g. MaxPaymentAttempts <= 0) that would cause the saga
// to behave incorrectly.
var ErrInvalidSagaConfig = errors.New("checkout: invalid saga config")

// ErrCheckoutDuplicateKey is returned when an idempotency key is reused with a
// different user_id, or when a key is presented after the workflow has been
// purged (use a new key).
var ErrCheckoutDuplicateKey = errors.New("checkout duplicate key")

// IdempotencyKeyRepo persists checkout idempotency keys so that duplicate
// Schedule calls with the same key + same user return the previously scheduled
// checkout. The data-layer implementation lands in Wave 2b alongside the ent
// schema for idempotency_keys.
type IdempotencyKeyRepo interface {
	// Get returns the stored checkout record for the given key, if any.
	// hit=false means the key has never been seen.
	Get(ctx context.Context, key string) (StoredCheckout, bool, error)
	// Put stores a new idempotency-key entry.
	Put(ctx context.Context, key string, sc StoredCheckout) error
}

// StoredCheckout is the value persisted under an idempotency key.
type StoredCheckout struct {
	CheckoutID  string
	UserID      string
	OrderID     string
	Fingerprint string `json:",omitempty"`
	CanStart    bool   `json:"-"`
}

// TemporalCheckout is the checkout runtime boundary. No workflow import in callers.
type TemporalCheckout interface {
	Start(context.Context, CheckoutInput, SagaConfig) error
	Status(context.Context, string, string) (CheckoutResult, error)
	Signal(context.Context, string, string, any) error
	Run(context.Context, *OrderUsecase, time.Duration) error
}

// WorkflowClients is configured once at startup. Dapr workflow and Temporal
// are never both used to start, query or signal a checkout.
type WorkflowClients struct {
	Dapr     *workflow.Client
	Temporal TemporalCheckout
}

// CheckoutUsecase schedules and queries OrderSaga workflow instances.
type CheckoutUsecase struct {
	fxRates  *money.FXRates
	coupons  CouponService
	policy   pricing.Policy
	wfc      *workflow.Client
	temporal TemporalCheckout
	idemRepo IdempotencyKeyRepo
	log      *slog.Logger
	cfg      SagaConfig
	catalog  CatalogClient
}

// NewCheckoutUsecase constructs a CheckoutUsecase.
func NewCheckoutUsecase(
	wfc *workflow.Client,
	idemRepo IdempotencyKeyRepo,
	cfg SagaConfig,
	logger *slog.Logger,
	catalog CatalogClient,
) *CheckoutUsecase {
	return &CheckoutUsecase{
		wfc:      wfc,
		idemRepo: idemRepo,
		log:      logger,
		cfg:      cfg,
		catalog:  catalog,
	}
}

// Schedule starts a new OrderSaga for the given checkout input.
//
// Delta D duplicate detection (plan v0.4 §3.6):
//  1. Check idempotency-key store; return stored response on hit with matching user_id.
//  2. Call wfc.ScheduleWorkflow with WithInstanceID(idempotencyKey).
//  3. On codes.AlreadyExists (gRPC) or "already exists" string → fetch existing.
//  4. Store new entry on success.
func (uc *CheckoutUsecase) Schedule(ctx context.Context, in CheckoutInput) (checkoutID, orderID string, err error) {
	if in.IdempotencyKey == "" {
		return "", "", ErrCheckoutMissingKey
	}

	if uc.temporal != nil {
		return uc.scheduleTemporal(ctx, in)
	}

	// 1. Check idempotency-key store.
	if uc.idemRepo != nil {
		stored, hit, gerr := uc.idemRepo.Get(ctx, in.IdempotencyKey)
		if gerr != nil {
			uc.log.ErrorContext(ctx, "idem key lookup failed", "err", gerr)
			// non-fatal: proceed to schedule
		} else if hit {
			if stored.UserID != in.UserID {
				// Different user presented the same key — reject.
				return "", "", ErrCheckoutDuplicateKey
			}
			// Same user: return the stored checkout_id (idempotent response).
			if stored.OrderID == "" {
				// OrderID was not yet known when the entry was stored — try
				// to recover it from the workflow's own output.
				return uc.fetchExisting(ctx, stored.CheckoutID, in.UserID)
			}
			return stored.CheckoutID, stored.OrderID, nil
		}
	}

	if err := uc.priceCheckout(ctx, &in); err != nil {
		return "", "", err
	}

	// 2. Schedule the workflow.
	id, schedErr := uc.wfc.ScheduleWorkflow(ctx, stockSagaName,
		workflow.WithInstanceID(in.IdempotencyKey),
		workflow.NewWorkflowOptions(workflowapi.WithEnforceUniqueInstanceID()),
		workflow.WithInput(in),
	)
	if schedErr != nil {
		// 3. Detect duplicate-instance error (Delta D).
		if status.Code(unwrapAll(schedErr)) == codes.AlreadyExists ||
			errors.Is(schedErr, workflowapi.ErrDuplicateInstance) ||
			strings.Contains(schedErr.Error(), "already exists") {
			return uc.fetchExisting(ctx, in.IdempotencyKey, in.UserID)
		}
		return "", "", schedErr
	}

	// 4. Persist idempotency entry.
	if uc.idemRepo != nil {
		if putErr := uc.idemRepo.Put(ctx, in.IdempotencyKey, StoredCheckout{
			CheckoutID: id,
			UserID:     in.UserID,
		}); putErr != nil {
			uc.log.ErrorContext(ctx, "idem key put failed", "err", putErr)
			// non-fatal: the workflow is already scheduled
		}
	}
	return id, "", nil
}

func (uc *CheckoutUsecase) priceCheckout(ctx context.Context, in *CheckoutInput) error {
	if uc.cfg.MaxPaymentAttempts <= 0 {
		return ErrInvalidSagaConfig
	}

	if len(in.Items) == 0 {
		return ErrOrderEmptyItems
	}
	o := in.pendingOrder()
	if err := o.calculateTotals(); err != nil {
		return err
	}
	if err := validateCatalogPrices(ctx, uc.catalog, o); err != nil {
		return err
	}
	if err := o.quote(ctx, uc.policy, uc.coupons, uc.fxRates, in.ExpectedTotalCents); err != nil {
		return err
	}
	in.PriceSnapshot = o.PriceSnapshot
	in.CouponQuoteToken = ""
	in.FXQuoteToken = ""
	in.TotalCents, in.Currency = o.TotalCents, o.Currency

	return nil
}

func (uc *CheckoutUsecase) scheduleTemporal(ctx context.Context, in CheckoutInput) (string, string, error) {
	if in.UserID == "" || uc.idemRepo == nil {
		return "", "", ErrCheckoutMissingKey
	}
	// Bind the claim to the original input, before the server derives a quote.
	raw, err := json.Marshal(in)
	if err != nil {
		return "", "", err
	}
	fingerprint := fmt.Sprintf("%x", sha256.Sum256(raw))
	id := in.IdempotencyKey
	current, hit, err := uc.idemRepo.Get(ctx, id)
	if err != nil {
		return "", "", status.Error(codes.Unavailable, "checkout claim unavailable")
	}
	if !hit {
		if err := uc.priceCheckout(ctx, &in); err != nil {
			return "", "", err
		}
		if err := uc.idemRepo.Put(ctx, id, StoredCheckout{CheckoutID: id, UserID: in.UserID, Fingerprint: fingerprint}); err != nil {
			return "", "", status.Error(codes.Unavailable, "checkout claim unavailable")
		}
		current, hit, err = uc.idemRepo.Get(ctx, id)
		if err != nil || !hit {
			return "", "", status.Error(codes.Unavailable, "checkout claim unavailable")
		}
	} else if current.CheckoutID == id && current.UserID == in.UserID && current.Fingerprint == fingerprint {
		state, lookupErr := uc.temporal.Status(ctx, id, in.UserID)
		if lookupErr == nil {
			return id, state.OrderID, nil
		}
		if status.Code(lookupErr) != codes.NotFound {
			return "", "", lookupErr
		}
		if !current.CanStart {
			return "", "", ErrCheckoutDuplicateKey
		}
		if err := uc.priceCheckout(ctx, &in); err != nil {
			return "", "", err
		}
	}
	if current.CheckoutID != id || current.UserID != in.UserID || current.Fingerprint != fingerprint || !current.CanStart {
		return "", "", ErrCheckoutDuplicateKey
	}
	// Ambiguous start errors are not recoverable by starting in Dapr or changing
	// the ID. An identical retry queries or races the same Temporal workflow ID.
	if err := uc.temporal.Start(ctx, in, uc.cfg); err != nil {
		if errors.Is(err, ErrCheckoutDuplicateKey) {
			return uc.fetchExisting(ctx, id, in.UserID)
		}
		return "", "", err
	}
	return id, "", nil
}

// fetchExisting verifies the workflow owner before returning an existing checkout.
func (uc *CheckoutUsecase) fetchExisting(ctx context.Context, checkoutID, userID string) (string, string, error) {
	res, err := uc.Status(ctx, checkoutID, userID)
	if errors.Is(err, workflowapi.ErrInstanceNotFound) || status.Code(unwrapAll(err)) == codes.NotFound {
		return "", "", ErrCheckoutDuplicateKey
	}
	if err != nil {
		return "", "", err
	}
	return checkoutID, res.OrderID, nil
}

// Status checks ownership against the workflow input, which is recorded when
// Dapr schedules the checkout, before the workflow creates its order.
func (uc *CheckoutUsecase) Status(ctx context.Context, checkoutID, userID string) (CheckoutResult, error) {
	if uc.temporal != nil {
		if checkoutID == "" || userID == "" {
			return CheckoutResult{}, status.Error(codes.NotFound, "checkout not found")
		}
		if uc.idemRepo == nil {
			return CheckoutResult{}, status.Error(codes.Unavailable, "checkout metadata unavailable")
		}
		stored, hit, err := uc.idemRepo.Get(ctx, checkoutID)
		if err != nil {
			return CheckoutResult{}, status.Error(codes.Unavailable, "checkout metadata unavailable")
		}
		if !hit || stored.UserID != userID || stored.Fingerprint == "" || stored.CheckoutID != checkoutID {
			return CheckoutResult{}, status.Error(codes.NotFound, "checkout not found")
		}
		return uc.temporal.Status(ctx, checkoutID, userID)
	}
	meta, err := uc.wfc.FetchWorkflowMetadata(ctx, checkoutID, workflow.WithFetchPayloads(true))
	if err != nil {
		return CheckoutResult{}, err
	}
	var input CheckoutInput
	if meta == nil || userID == "" ||
		json.Unmarshal([]byte(meta.Input.GetValue()), &input) != nil ||
		input.UserID != userID {
		return CheckoutResult{}, workflowapi.ErrInstanceNotFound
	}
	result := CheckoutResult{
		State: workflowStateString(meta),
	}
	if result.State == "RUNNING" {
		var progress CheckoutResult
		if json.Unmarshal([]byte(meta.CustomStatus.GetValue()), &progress) == nil && progress.State != "" {
			result = progress
		}
	}
	if raw := meta.Output.GetValue(); raw != "" {
		var output CheckoutResult
		if err := json.Unmarshal([]byte(raw), &output); err == nil {
			result = output
		} else {
			uc.log.WarnContext(ctx, "checkout Status: decode workflow output failed", "err", err)
		}
	}
	return result, nil
}

// workflowStateString maps a Dapr workflow runtime status to a clean
// CheckoutResult state string.
func workflowStateString(meta *workflow.WorkflowMetadata) string {
	if meta == nil {
		return "UNKNOWN"
	}
	switch meta.RuntimeStatus {
	case protos.OrchestrationStatus_ORCHESTRATION_STATUS_RUNNING:
		return "RUNNING"
	case protos.OrchestrationStatus_ORCHESTRATION_STATUS_COMPLETED:
		return "COMPLETED"
	case protos.OrchestrationStatus_ORCHESTRATION_STATUS_FAILED:
		return "FAILED"
	case protos.OrchestrationStatus_ORCHESTRATION_STATUS_CANCELED:
		return "CANCELED"
	case protos.OrchestrationStatus_ORCHESTRATION_STATUS_TERMINATED:
		return "TERMINATED"
	case protos.OrchestrationStatus_ORCHESTRATION_STATUS_PENDING:
		return "PENDING"
	case protos.OrchestrationStatus_ORCHESTRATION_STATUS_SUSPENDED:
		return "SUSPENDED"
	case protos.OrchestrationStatus_ORCHESTRATION_STATUS_CONTINUED_AS_NEW:
		return "CONTINUED_AS_NEW"
	case protos.OrchestrationStatus_ORCHESTRATION_STATUS_STALLED:
		return "STALLED"
	default:
		return "UNKNOWN"
	}
}

// unwrapAll walks the full error chain (single and multi-error) and returns
// the deepest error. Used to surface wrapped gRPC status codes.
func unwrapAll(err error) error {
	type multiUnwrapper interface{ Unwrap() []error }
	for {
		if next := errors.Unwrap(err); next != nil {
			err = next
			continue
		}
		if mu, ok := err.(multiUnwrapper); ok {
			found := false
			for _, e := range mu.Unwrap() {
				if e != nil {
					err = e
					found = true
					break
				}
			}
			if found {
				continue
			}
		}
		return err
	}
}
