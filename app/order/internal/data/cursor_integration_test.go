//go:build integration

package data_test

import (
	"database/sql"
	"os"
	"testing"
	"time"

	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/data"
	"gomall/pkg/outbox"
	"log/slog"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestOrderCursor_StableWithNewOrderAndOwnerScoped(t *testing.T) {
	db, repo, _, _ := couponData(t)
	uc := biz.NewOrderUsecase(repo, nil, nil)
	owner := uuid.NewString()
	crossOwner := uuid.NewString()
	tie := time.Now().UTC().Truncate(time.Microsecond)

	// Three same-timestamp rows force the UUID tie-breaker. A foreign order
	// and an order in another status aren't part of this filtered page.
	add := func(user, status string, time time.Time) uuid.UUID {
		t.Helper()
		id := uuid.New()
		_, err := db.ExecContext(t.Context(), `
			INSERT INTO orders(id,user_id,session_id,status,created_at,updated_at,items)
			VALUES ($1,$2,'cart',$3,$4,$4,'[]')`, id, user, status, time)
		require.NoError(t, err)
		return id
	}
	want := make([]uuid.UUID, 0, 3)
	for range 3 {
		want = append(want, add(owner, "PENDING", tie))
	}
	_ = add(crossOwner, "PENDING", tie)
	_ = add(owner, "CANCELLED", tie)

	first, token, err := uc.ListCursor(t.Context(), owner, "PENDING", "", 2)
	require.NoError(t, err)
	require.Len(t, first, 2)
	require.NotEmpty(t, token)

	newlyInserted := add(owner, "PENDING", tie.Add(time.Second))
	second, remaining, err := uc.ListCursor(t.Context(), owner, "PENDING", token, 2)
	require.NoError(t, err)
	require.Len(t, second, 1)
	require.Empty(t, remaining)
	require.ElementsMatch(t, want, []uuid.UUID{first[0].ID, first[1].ID, second[0].ID})
	require.NotEqual(t, newlyInserted, second[0].ID)
	_, _, err = uc.ListCursor(t.Context(), crossOwner, "PENDING", token, 2)
	require.Error(t, err)
	_, _, err = uc.ListCursor(t.Context(), owner, "CANCELLED", token, 2)
	require.Error(t, err)
}

func BenchmarkOrderDeepPage(b *testing.B) {
	dsn := os.Getenv("TEST_DSN")
	require.NotEmpty(b, dsn)
	db, err := sql.Open("postgres", dsn)
	require.NoError(b, err)
	defer db.Close()
	ob, err := outbox.New(db, nil, outbox.DefaultConfig(), slog.Default())
	require.NoError(b, err)
	_, closeDB, err := data.NewData(db, ob, slog.Default())
	require.NoError(b, err)
	defer closeDB()
	owner := uuid.NewString()
	ctx := b.Context()
	_, err = db.ExecContext(ctx, `INSERT INTO orders(id,user_id,session_id,status,created_at,updated_at,items)
		SELECT gen_random_uuid(),$1,'cart','PENDING',now()-i*interval '1 second',now(),'[]'
		FROM generate_series(1,20000) AS t(i)`, owner)
	require.NoError(b, err)
	_, err = db.ExecContext(ctx, "ANALYZE orders")
	require.NoError(b, err)
	const prefix = "SELECT id,items,status,price_snapshot FROM orders WHERE user_id=$1 "
	const order = " ORDER BY created_at DESC,id DESC"
	var boundary uuid.UUID
	var at time.Time
	require.NoError(b, db.QueryRowContext(ctx, "SELECT id,created_at FROM orders WHERE user_id=$1"+order+" LIMIT 1 OFFSET 14999", owner).Scan(&boundary, &at))
	for _, test := range []struct {
		name, query string
		args        []any
	}{
		{"offset", prefix + order + " LIMIT 20 OFFSET 15000", []any{owner}},
		{"keyset", prefix + "AND (created_at,id)<($2,$3)" + order + " LIMIT 20", []any{owner, at, boundary}},
	} {
		b.Run(test.name, func(b *testing.B) {
			for b.Loop() {
				rows, err := db.QueryContext(ctx, test.query, test.args...)
				if err != nil {
					b.Fatal(err)
				}
				count := 0
				for rows.Next() {
					count++
				}
				err = rows.Err()
				_ = rows.Close()
				if err != nil || count != 20 {
					b.Fatalf("query produced %d rows: %v", count, err)
				}
			}
		})
	}
}
