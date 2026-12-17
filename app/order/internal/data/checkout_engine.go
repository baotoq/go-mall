package data

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/dapr/durabletask-go/workflow"
	workflowservice "go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
	"google.golang.org/grpc"

	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/temporalcheckout"
)

// BindCheckoutEngine permanently chooses one checkout engine per Order database.
// The transaction lock serializes first boots even when no fence table exists.
func BindCheckoutEngine(ctx context.Context, db *sql.DB, binding string) error {
	if binding != "dapr" && (!strings.HasPrefix(binding, "temporal:") || len(binding) == len("temporal:")) {
		return errors.New("invalid checkout engine binding")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('gomall.order.checkout-engine-v1'))`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS checkout_engine (singleton boolean PRIMARY KEY CHECK (singleton), binding text NOT NULL)`); err != nil {
		return err
	}
	var current string
	err = tx.QueryRowContext(ctx, `SELECT binding FROM checkout_engine WHERE singleton`).Scan(&current)
	switch {
	case err == nil:
		if current != binding {
			return errors.New("checkout engine does not match this database; use an isolated database")
		}
	case errors.Is(err, sql.ErrNoRows):
		if binding != "dapr" {
			var existing bool
			err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM orders) OR EXISTS (SELECT 1 FROM idempotency_keys) OR EXISTS (SELECT 1 FROM completed_workflows)`).Scan(&existing)
			if err != nil {
				return err
			}
			if existing {
				return errors.New("Temporal requires a fresh Order database")
			}
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO checkout_engine (singleton,binding) VALUES (TRUE,$1)`, binding); err != nil {
			return err
		}
	default:
		return err
	}
	return tx.Commit()
}

// ProvideCheckoutClients chooses once and never falls back to a different engine.
func ProvideCheckoutClients(d *Data, wfc *workflow.Client, cfg biz.SagaConfig) (*biz.WorkflowClients, func(), error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mode := os.Getenv("GOMALL_CHECKOUT_ENGINE")
	switch mode {
	case "", "dapr":
		if err := BindCheckoutEngine(ctx, d.sqlDB, "dapr"); err != nil {
			return nil, nil, fmt.Errorf("bind Dapr checkout: %w", err)
		}
		return &biz.WorkflowClients{Dapr: wfc}, func() {}, nil
	case "temporal":
		addr, namespace, queue := os.Getenv("GOMALL_TEMPORAL_ADDRESS"), os.Getenv("GOMALL_TEMPORAL_NAMESPACE"), os.Getenv("GOMALL_TEMPORAL_TASK_QUEUE")
		if err := temporalcheckout.ValidateConfig(cfg); err != nil {
			return nil, nil, err
		}
		if err := validateTemporalPilot(addr, namespace, queue); err != nil {
			return nil, nil, err
		}
		c, err := client.DialContext(ctx, client.Options{HostPort: addr, Namespace: namespace,
			ConnectionOptions: client.ConnectionOptions{DialOptions: []grpc.DialOption{grpc.WithNoProxy()}}})
		if err != nil {
			return nil, nil, errors.New("cannot connect to configured local Temporal server")
		}
		ns, err := c.WorkflowService().DescribeNamespace(ctx, &workflowservice.DescribeNamespaceRequest{Namespace: namespace})
		if err != nil || ns.GetNamespaceInfo().GetId() == "" || ns.GetConfig().GetWorkflowExecutionRetentionTtl().AsDuration() < 24*time.Hour {
			c.Close()
			return nil, nil, errors.New("Temporal requires a dedicated namespace with at least 24 hours retention")
		}
		if err = BindCheckoutEngine(ctx, d.sqlDB, "temporal:"+ns.GetNamespaceInfo().GetId()); err != nil {
			c.Close()
			return nil, nil, fmt.Errorf("bind Temporal checkout: %w", err)
		}
		return &biz.WorkflowClients{Temporal: temporalcheckout.New(c, queue)}, c.Close, nil
	default:
		return nil, nil, errors.New("GOMALL_CHECKOUT_ENGINE must be dapr or temporal")
	}
}

func validateTemporalPilot(addr, namespace, queue string) error {
	host, port, err := net.SplitHostPort(addr)
	p, portErr := strconv.Atoi(port)
	ip := net.ParseIP(host)
	if err != nil || portErr != nil || p < 1 || p > 65535 || ip == nil || !ip.IsLoopback() ||
		!strings.HasPrefix(namespace, "gomall-") || len(namespace) <= len("gomall-") ||
		!strings.HasPrefix(queue, "gomall-") || len(queue) <= len("gomall-") {
		return errors.New("Temporal pilot needs a loopback IP, and explicit gomall-* namespace and task queue")
	}
	return nil
}
