package data_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"gomall/app/catalog/internal/biz"
	"gomall/app/catalog/internal/data"
)

func TestProductRepo_MetadataUpdate_preservesNewerStock(t *testing.T) {
	// Arrange: the operator saw 12, then a concurrent stock operation changed the row.
	truncate(t)
	ctx := context.Background()
	repo := data.NewProductRepo(data.NewTestData(testClient), newTestLogger())
	old, err := repo.Save(ctx, &biz.Product{Name: "Fixture", Slug: "fixture", Stock: 12, Currency: "USD", PriceCents: 900})
	require.NoError(t, err)
	_, err = testClient.Product.UpdateOneID(old.ID).SetStock(7).Save(ctx)
	require.NoError(t, err)
	old.Name, old.PriceCents, old.PreserveStock = "Updated fixture", 800, true

	// Act
	got, err := repo.Update(ctx, old)

	// Assert
	require.NoError(t, err)
	require.Equal(t, 7, got.Stock)
	require.Equal(t, "Updated fixture", got.Name)
	require.EqualValues(t, 800, got.PriceCents)
}
