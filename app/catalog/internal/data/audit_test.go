package data_test

import (
	"context"
	"database/sql"
	"log/slog"
	"testing"

	"gomall/app/catalog/internal/biz"
	"gomall/app/catalog/internal/data"
	"gomall/pkg/outbox"

	kratosJWT "github.com/go-kratos/kratos/contrib/middleware/jwt/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCatalogAudit_AppendFailure_rollsBackProductAndOutbox(t *testing.T) {
	// Arrange
	db, err := sql.Open("postgres", testDSN)
	require.NoError(t, err)
	defer db.Close()
	ctx := kratosJWT.NewContext(context.Background(), jwt.RegisteredClaims{Subject: "fixture@example.invalid", Issuer: "fixture-jwt"})
	ob, err := outbox.New(db, nil, outbox.DefaultConfig(), slog.Default())
	require.NoError(t, err)
	store, err := data.NewData(db, ob)
	require.NoError(t, err)
	repo := data.NewProductRepo(store, slog.Default())
	label := uuid.NewString()
	product, err := repo.Save(ctx, &biz.Product{Name: "private-fixture", Slug: label, PriceCents: 500, Stock: 1})
	require.NoError(t, err)
	var principal, action string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT actor_ref,action FROM gomall_audit WHERE resource_id=$1", product.ID).Scan(&principal, &action))
	assert.Equal(t, "catalog.product.created", action)
	assert.Regexp(t, "^principal:[a-f0-9]{64}$", principal)
	assert.NotContains(t, principal, "fixture")
	_, err = db.ExecContext(ctx, "ALTER TABLE gomall_audit ADD CONSTRAINT audit_test_reject_update CHECK(action <> 'catalog.product.updated') NOT VALID")
	require.NoError(t, err)
	restore := func() {
		_, err := db.ExecContext(ctx, "ALTER TABLE gomall_audit DROP CONSTRAINT IF EXISTS audit_test_reject_update")
		assert.NoError(t, err)
	}
	defer restore()

	// Act
	product.Name = "also-private"
	_, err = repo.Update(ctx, product)

	// Assert
	require.ErrorContains(t, err, "audit append")
	unchanged, err := repo.FindByID(ctx, product.ID)
	require.NoError(t, err)
	assert.Equal(t, "private-fixture", unchanged.Name)
	var updated int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM outbox_messages WHERE topic='product.updated' AND payload::jsonb->>'product_id'=$1", product.ID.String()).Scan(&updated))
	assert.Zero(t, updated)

	// Act
	restore()
	_, err = repo.Update(ctx, product)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "DELETE FROM gomall_audit WHERE resource_id=$1", product.ID)
	require.ErrorContains(t, err, "append-only")
	_, err = db.ExecContext(ctx, "UPDATE gomall_audit SET actor_ref='not-allowed' WHERE resource_id=$1", product.ID)
	require.ErrorContains(t, err, "append-only")
	_, err = db.ExecContext(ctx, "TRUNCATE gomall_audit")
	require.ErrorContains(t, err, "append-only")

	// Assert
	var records int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM gomall_audit WHERE resource_id=$1 AND actor_ref=$2", product.ID, principal).Scan(&records))
	assert.Equal(t, 2, records)
}
