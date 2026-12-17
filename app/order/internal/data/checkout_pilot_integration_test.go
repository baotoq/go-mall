package data_test

import (
	"context"
	"database/sql"
	"log/slog"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	workflowservice "go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
	"google.golang.org/protobuf/types/known/durationpb"

	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/data"
	"gomall/pkg/outbox"
)

func TestCheckoutEngine_TemporalPilot_selectsDedicatedNamespaceAndClaims(t *testing.T) {
	// Arrange: isolated local services, no Dapr broker, payment API or Stripe.
	addr, dsn := os.Getenv("GOMALL_TEMPORAL_TEST_ADDR"), os.Getenv("GOMALL_TEMPORAL_TEST_PG_DSN")
	if addr == "" || dsn == "" {
		t.Skip("requires loopback Temporal and disposable PostgreSQL")
	}
	endpoint, err := netip.ParseAddrPort(addr)
	require.NoError(t, err)
	require.True(t, endpoint.Addr().IsLoopback())
	c, err := client.DialContext(t.Context(), client.Options{HostPort: addr, Namespace: "default"})
	require.NoError(t, err)
	t.Cleanup(c.Close)
	space := "gomall-it-" + uuid.NewString()
	_, err = c.WorkflowService().RegisterNamespace(t.Context(), &workflowservice.RegisterNamespaceRequest{
		Namespace: space, WorkflowExecutionRetentionPeriod: durationpb.New(72 * time.Hour),
	})
	require.NoError(t, err)
	db0, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db0.Close() })
	schema := "checkout_pilot_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = db0.ExecContext(t.Context(), "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = db0.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	db, err := sql.Open("postgres", dsn+" search_path="+schema)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	logger := slog.Default()
	events, err := outbox.New(db, nil, outbox.DefaultConfig(), logger)
	require.NoError(t, err)
	storage, clean, err := data.NewData(db, events, logger)
	require.NoError(t, err)
	t.Cleanup(clean)
	t.Setenv("GOMALL_CHECKOUT_ENGINE", "temporal")
	t.Setenv("GOMALL_TEMPORAL_ADDRESS", addr)
	t.Setenv("GOMALL_TEMPORAL_NAMESPACE", space)
	t.Setenv("GOMALL_TEMPORAL_TASK_QUEUE", space+"-queue")

	// Act: actual provider selection and actual Order persistence.
	clients, closeEngine, err := data.ProvideCheckoutClients(storage, nil, biz.ProvideSagaConfig(nil))
	require.NoError(t, err)
	t.Cleanup(closeEngine)
	claim := data.NewIdempotencyKeyRepo(storage, logger)
	key := uuid.NewString()
	require.NoError(t, claim.Put(t.Context(), key, biz.StoredCheckout{CheckoutID: key, UserID: "first", Fingerprint: "request"}))
	require.NoError(t, claim.Put(t.Context(), key, biz.StoredCheckout{CheckoutID: key, UserID: "other", Fingerprint: "other-request"}))
	owner, ok, err := claim.Get(t.Context(), key)

	// Assert: first claim wins and another engine cannot attach to this DB.
	require.Nil(t, clients.Dapr)
	require.NotNil(t, clients.Temporal)
	require.NoError(t, err)
	require.True(t, ok)
	require.True(t, owner.CanStart)
	require.Equal(t, "first", owner.UserID)
	t.Setenv("GOMALL_CHECKOUT_ENGINE", "dapr")
	_, _, err = data.ProvideCheckoutClients(storage, nil, biz.ProvideSagaConfig(nil))
	require.ErrorContains(t, err, "does not match")
}
