package data_test

import (
	"log/slog"
	"testing"
	"time"

	"gomall/app/catalog/internal/biz"
	"gomall/app/catalog/internal/data"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func BenchmarkProductDetail(b *testing.B) {
	repo := data.NewProductRepo(data.NewTestData(testClient), slog.Default())
	product, err := repo.Save(b.Context(), &biz.Product{Name: "fixture", Slug: uuid.NewString(), PriceCents: 100})
	require.NoError(b, err)
	b.Run("postgres", func(b *testing.B) {
		uc := biz.NewProductUsecase(repo)
		for b.Loop() {
			_, err := uc.Get(b.Context(), product.ID)
			if err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("warm_cache", func(b *testing.B) {
		uc := biz.NewCachedProductUsecase(repo, biz.NewProductDetailCache(time.Minute, 256))
		_, err := uc.ReadDetail(b.Context(), product.ID)
		require.NoError(b, err)
		for b.Loop() {
			_, err := uc.ReadDetail(b.Context(), product.ID)
			if err != nil {
				b.Fatal(err)
			}
		}
	})
}
