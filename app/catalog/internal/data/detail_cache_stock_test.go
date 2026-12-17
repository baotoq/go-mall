package data_test

import (
	"testing"
	"time"

	"gomall/app/catalog/internal/biz"
	"gomall/app/catalog/internal/data"
	"gomall/app/catalog/internal/server"
	"gomall/pkg/outbox"

	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestProductDetailCache_StockCommitAndReleaseInvalidate(t *testing.T) {
	f := stockServer(t)
	ob, err := outbox.New(f.db, nil, data.ProvideOutboxConfig(), newTestLogger())
	require.NoError(t, err)
	srv := kratoshttp.NewServer()
	cache := biz.NewProductDetailCache(15*time.Second, 8)
	server.NewStockSubscriberWithCache(biz.NewStockUsecase(data.NewStockRepo(ob)), ob, newTestLogger(), cache).Register(srv)
	f.server = srv
	uc := biz.NewCachedProductUsecase(data.NewProductRepo(data.NewTestData(testClient), newTestLogger()), cache)
	id := stockProduct(t, 3)

	read := func() int {
		t.Helper()
		p, err := uc.ReadDetail(t.Context(), id)
		require.NoError(t, err)
		return p.Stock
	}

	// Prime the public cache, then run the same fenced Dapr handlers as production.
	require.Equal(t, 3, read())
	order := biz.StockOrder{OrderID: uuid.New(), Items: []biz.StockItem{{ProductID: id, Quantity: 2}}}
	require.Equal(t, "SUCCESS", f.deliver("order.created", uuid.NewString(), order))
	require.Equal(t, 1, read())
	require.Equal(t, "SUCCESS", f.deliver("stock.release", uuid.NewString(), map[string]any{"order_id": order.OrderID}))
	require.Equal(t, 3, read())
}
