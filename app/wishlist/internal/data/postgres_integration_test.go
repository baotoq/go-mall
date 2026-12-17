//go:build integration

package data_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"gomall/app/wishlist/internal/biz"
	"gomall/app/wishlist/internal/data"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

func openWishlistTestDB(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	pg, err := postgres.Run(ctx, "postgres:16-alpine", postgres.WithDatabase("wishlist_test"), postgres.WithUsername("test"), postgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(time.Minute)))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, testcontainers.TerminateContainer(pg)) })
	dsn, err := pg.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	db.SetMaxOpenConns(16)
	t.Cleanup(func() { db.Close() })
	return db
}

func TestWishlist_ConcurrentSaves_createOneEntryAndPageByOwner(t *testing.T) {
	// Arrange
	db := openWishlistTestDB(t)
	ctx := context.Background()
	r, err := data.New(ctx, db)
	require.NoError(t, err)
	const qty = 50
	first := uuid.New()
	start := make(chan struct{})
	done := make(chan error, qty)

	// Act
	for range qty {
		go func() { <-start; done <- r.Put(ctx, "alice", first) }()
	}
	close(start)
	for range qty {
		require.NoError(t, <-done)
	}

	// Assert
	items, err := r.List(ctx, "alice", 0)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, first, items[0].ProductID)
	assert.NoError(t, r.Remove(ctx, "bob", first))
	saved, err := r.Contains(ctx, "alice", first)
	require.NoError(t, err)
	assert.True(t, saved)

	// Act
	for range biz.PageSize {
		require.NoError(t, r.Put(ctx, "alice", uuid.New()))
	}
	require.NoError(t, r.Put(ctx, "bob", first))
	require.NoError(t, r.Remove(ctx, "bob", first))
	// Simulate repository restart/fresh connection usage.
	r, err = data.New(ctx, db)
	require.NoError(t, err)
	items, err = r.List(ctx, "alice", 0)

	// Assert
	require.NoError(t, err)
	require.Len(t, items, biz.PageSize+1)
	next, err := r.List(ctx, "alice", items[biz.PageSize-1].Seq)
	require.NoError(t, err)
	require.Len(t, next, 1)
	assert.Equal(t, first, next[0].ProductID)
	bob, err := r.List(ctx, "bob", 0)
	require.NoError(t, err)
	assert.Empty(t, bob)
}
