package integration_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

func database(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	db, err := postgres.Run(ctx, "postgres:17-alpine",
		postgres.WithDatabase("gateway_test"), postgres.WithUsername("tester"), postgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(time.Minute)))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, testcontainers.TerminateContainer(db)) })
	dsn, err := db.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	pool, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	return pool
}
