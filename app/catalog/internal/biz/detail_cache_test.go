package biz_test

import (
	"context"
	"testing"
	"time"

	"gomall/app/catalog/internal/biz"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestProductDetailCache_SkipsAuthoritativeReadsAndInvalidatesWrites(t *testing.T) {
	// Arrange
	repo := newStubProductRepo()
	cache := biz.NewProductDetailCache(2*time.Second, 4)
	uc := biz.NewCachedProductUsecase(repo, cache)
	created, err := uc.Create(t.Context(), &biz.Product{Name: "sample", PriceCents: 123})
	require.NoError(t, err)
	_, err = uc.ReadDetail(t.Context(), created.ID)
	require.NoError(t, err)

	// Act: simulate a change written by a different replica.
	newVersion := *created
	newVersion.PriceCents = 456
	_, err = repo.Update(t.Context(), &newVersion)
	require.NoError(t, err)

	// Assert: cached public detail is allowed to lag; authoritative price never does.
	cached, err := uc.ReadDetail(t.Context(), created.ID)
	require.NoError(t, err)
	require.EqualValues(t, 123, cached.PriceCents)
	current, err := uc.Get(t.Context(), created.ID)
	require.NoError(t, err)
	require.EqualValues(t, 456, current.PriceCents)

	_, err = uc.Update(t.Context(), &newVersion)
	require.NoError(t, err)
	refreshed, err := uc.ReadDetail(t.Context(), created.ID)
	require.NoError(t, err)
	require.EqualValues(t, 456, refreshed.PriceCents)
	require.NoError(t, uc.Delete(t.Context(), created.ID))
	_, err = uc.ReadDetail(t.Context(), created.ID)
	require.ErrorIs(t, err, biz.ErrProductNotFound)
}

func TestProductDetailCache_InFlightReadCannotRefillAfterInvalidation(t *testing.T) {
	// Arrange a slow completed read that fetched the old version.
	cache := biz.NewProductDetailCache(time.Minute, 2)
	repo := newStubProductRepo()
	id := uuid.New()
	inflight := make(chan struct{})
	release := make(chan struct{})
	slow := &blockingProductRepo{ProductRepo: repo, inflight: inflight, release: release, id: id}
	uc := biz.NewCachedProductUsecase(slow, cache)
	oldDone := make(chan int64, 1)
	go func() {
		old, _ := uc.ReadDetail(t.Context(), id)
		oldDone <- old.PriceCents
	}()

	// Act: an invalidation occurs while the read is in flight.
	<-inflight
	cache.Invalidate(id)
	close(release)

	// Assert: only the original caller can observe the in-flight response.
	require.EqualValues(t, 1, <-oldDone)
	reloaded, err := uc.ReadDetail(t.Context(), id)
	require.NoError(t, err)
	require.EqualValues(t, 2, reloaded.PriceCents)
}

type blockingProductRepo struct {
	biz.ProductRepo
	inflight chan struct{}
	release  chan struct{}
	id       uuid.UUID
	calls    int
}

func (r *blockingProductRepo) FindByID(_ context.Context, id uuid.UUID) (*biz.Product, error) {
	r.calls++
	if r.calls == 1 {
		close(r.inflight)
		<-r.release
	}
	return &biz.Product{ID: id, PriceCents: int64(r.calls)}, nil
}
