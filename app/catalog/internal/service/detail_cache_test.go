package service_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	v1 "gomall/api/catalog/v1"
	"gomall/app/catalog/internal/biz"
	"gomall/app/catalog/internal/service"

	"github.com/go-kratos/kratos/v3/transport"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
)

type repoReader struct {
	nopProductRepo
	price int64
	reads int
}

func (r *repoReader) FindByID(_ context.Context, id uuid.UUID) (*biz.Product, error) {
	r.reads++
	return &biz.Product{ID: id, Name: "Fixture", PriceCents: r.price, Currency: "USD"}, nil
}

type grpcTransport struct{ transport.Transporter }

func (grpcTransport) Kind() transport.Kind { return transport.KindGRPC }

func TestCatalogDetail_OnlyHTTPReadsUseCache(t *testing.T) {
	repo, productID := &repoReader{price: 100}, uuid.New()
	cache := biz.NewProductDetailCache(time.Second*5, 4)
	uc := biz.NewCachedProductUsecase(repo, cache)
	svc := service.NewCatalogService(uc, nil)
	srv := kratoshttp.NewServer()
	v1.RegisterCatalogServiceHTTPServer(srv, svc)

	httpRead := func() int64 {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/v1/products/"+productID.String(), nil)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		var p v1.Product
		require.NoError(t, protojson.Unmarshal(rec.Body.Bytes(), &p))
		return p.PriceCents
	}

	require.EqualValues(t, 100, httpRead())
	repo.price = 300
	require.EqualValues(t, 100, httpRead())
	require.Equal(t, 1, repo.reads)

	ctx := transport.NewServerContext(t.Context(), grpcTransport{})
	current, err := svc.GetProduct(ctx, &v1.GetProductRequest{Id: productID.String()})
	require.NoError(t, err)
	require.EqualValues(t, 300, current.PriceCents)
	require.Equal(t, 2, repo.reads)
}
