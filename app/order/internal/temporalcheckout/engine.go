package temporalcheckout

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"gomall/app/order/internal/biz"
)

// Engine owns one isolated namespace and queue. Dapr still transports events.
type Engine struct {
	client client.Client
	queue  string
}

func New(c client.Client, queue string) *Engine { return &Engine{client: c, queue: queue} }

func (e *Engine) Worker(effects Effects, options worker.Options) worker.Worker {
	w := worker.New(e.client, e.queue, options)
	Register(w, effects)
	return w
}

func (e *Engine) Run(ctx context.Context, orders *biz.OrderUsecase, drain time.Duration) error {
	w := e.Worker(orders, worker.Options{WorkerStopTimeout: drain})
	interrupt := make(chan any)
	stop := context.AfterFunc(ctx, func() { close(interrupt) })
	defer stop()
	return w.Run(interrupt)
}

const ownerMemo = "checkout-owner"

func ownerHash(owner string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(owner))) }

func (e *Engine) Start(ctx context.Context, in biz.CheckoutInput, cfg biz.SagaConfig) error {
	if err := ValidateConfig(cfg); err != nil {
		return err
	}
	if in.IdempotencyKey == "" || in.UserID == "" {
		return biz.ErrCheckoutMissingKey
	}
	_, err := e.client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: in.IdempotencyKey, TaskQueue: e.queue,
		WorkflowIDConflictPolicy:                 enumspb.WORKFLOW_ID_CONFLICT_POLICY_FAIL,
		WorkflowIDReusePolicy:                    enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
		WorkflowExecutionErrorWhenAlreadyStarted: true,
		Memo:                                     map[string]any{ownerMemo: ownerHash(in.UserID)},
	}, WorkflowName, in, cfg)
	if temporal.IsWorkflowExecutionAlreadyStartedError(err) {
		return biz.ErrCheckoutDuplicateKey
	}
	return err
}

// Only a missing execution is an orphan. In particular gRPC FailedPrecondition
// (e.g. namespace unavailable) must not make the subscriber ACK a lost signal.
func (e *Engine) Signal(ctx context.Context, id, name string, payload any) error {
	err := e.client.SignalWorkflow(ctx, id, "", name, payload)
	if err == nil {
		return nil
	}
	var missing *serviceerror.NotFound
	if errors.As(err, &missing) {
		return notFound()
	}
	return status.Error(codes.Unavailable, "checkout signal unavailable")
}

func notFound() error { return status.Error(codes.NotFound, "checkout not found") }

// Status checks the owner independently of worker availability and pins all
// subsequent reads to the same run. Closed results are read from history and
// do not require a running worker. No raw Temporal failure is sent to clients.
func (e *Engine) Status(ctx context.Context, id, user string) (biz.CheckoutResult, error) {
	var result biz.CheckoutResult
	if user == "" || id == "" {
		return result, notFound()
	}
	desc, err := e.client.DescribeWorkflowExecution(ctx, id, "")
	if err != nil {
		var missing *serviceerror.NotFound
		if errors.As(err, &missing) {
			return result, notFound()
		}
		return result, status.Error(codes.Unavailable, "checkout metadata unavailable")
	}
	info := desc.GetWorkflowExecutionInfo()
	owner := info.GetMemo().GetFields()[ownerMemo]
	var hash string
	if info.GetType().GetName() != WorkflowName || owner == nil || converter.GetDefaultDataConverter().FromPayload(owner, &hash) != nil || hash != ownerHash(user) {
		return result, notFound()
	}
	runID := info.GetExecution().GetRunId()
	switch info.GetStatus() {
	case enumspb.WORKFLOW_EXECUTION_STATUS_RUNNING:
		progress, err := e.client.QueryWorkflow(ctx, id, runID, ProgressQuery)
		if err != nil || progress.Get(&result) != nil {
			return result, status.Error(codes.Unavailable, "checkout progress unavailable")
		}
	case enumspb.WORKFLOW_EXECUTION_STATUS_COMPLETED:
		if err := e.client.GetWorkflow(ctx, id, runID).Get(ctx, &result); err != nil {
			return result, status.Error(codes.Unavailable, "checkout result unavailable")
		}
	default:
		// Termination/cancellation is not evidence that an attempted charge
		// failed. Avoid presenting it as a retryable business rejection.
		result = biz.CheckoutResult{State: "PAYMENT_RECONCILIATION", LastError: "workflow interrupted; verify order and payment"}
	}
	return result, nil
}
