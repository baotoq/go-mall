package data_test

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"gomall/app/order/internal/data"
)

func TestCheckoutEngine_Postgres_fencesFirstBootAndLegacyDB(t *testing.T) {
	dsn := os.Getenv("GOMALL_TEMPORAL_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("requires a disposable local PostgreSQL DSN")
	}
	withSchema := func(t *testing.T, test func(*sql.DB)) {
		t.Helper()
		// Unique schema so this fixture never reads or changes real Order tables.
		base, err := sql.Open("postgres", dsn)
		require.NoError(t, err)
		t.Cleanup(func() { _ = base.Close() })
		schema := "checkout_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		_, err = base.ExecContext(t.Context(), "CREATE SCHEMA "+schema)
		require.NoError(t, err)
		t.Cleanup(func() { _, _ = base.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
		db, err := sql.Open("postgres", dsn+" search_path="+schema)
		require.NoError(t, err)
		t.Cleanup(func() { _ = db.Close() })
		for _, table := range []string{"orders", "idempotency_keys", "completed_workflows"} {
			_, err = db.ExecContext(t.Context(), "CREATE TABLE "+table+" (id int)")
			require.NoError(t, err)
		}
		test(db)
	}
	t.Run("existing Dapr work cannot switch", func(t *testing.T) {
		withSchema(t, func(db *sql.DB) {
			_, err := db.ExecContext(t.Context(), "INSERT INTO orders VALUES (1)")
			require.NoError(t, err)
			require.ErrorContains(t, data.BindCheckoutEngine(t.Context(), db, "temporal:new"), "fresh")
			require.NoError(t, data.BindCheckoutEngine(t.Context(), db, "dapr"))
			require.ErrorContains(t, data.BindCheckoutEngine(t.Context(), db, "temporal:new"), "does not match")
		})
	})
	t.Run("only one concurrent configuration wins", func(t *testing.T) {
		withSchema(t, func(db *sql.DB) {
			results := make(chan error, 2)
			go func() { results <- data.BindCheckoutEngine(t.Context(), db, "dapr") }()
			go func() { results <- data.BindCheckoutEngine(t.Context(), db, "temporal:isolated") }()
			a, b := <-results, <-results
			require.NotEqual(t, a == nil, b == nil)
			var binding string
			require.NoError(t, db.QueryRowContext(t.Context(), "SELECT binding FROM checkout_engine").Scan(&binding))
			require.NoError(t, data.BindCheckoutEngine(t.Context(), db, binding))
			require.ErrorContains(t, data.BindCheckoutEngine(t.Context(), db, "temporal:other"), "does not match")
		})
	})
}
