package server

import (
	"context"
	"log/slog"
	"os"

	v1 "gomall/api/catalog/v1"
	"gomall/app/catalog/internal/conf"
	"gomall/app/catalog/internal/search"
	"gomall/app/catalog/internal/service"
	"gomall/pkg/adminauth"
	pkgdapr "gomall/pkg/dapr"
	"gomall/pkg/observe"
	pkgserver "gomall/pkg/server"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/go-kratos/kratos/v3/middleware/recovery"
	"github.com/go-kratos/kratos/v3/middleware/selector"
	"github.com/go-kratos/kratos/v3/transport/http"
)

var publicRoutes = map[string]struct{}{
	v1.OperationCatalogServiceListProducts:   {},
	v1.OperationCatalogServiceGetProduct:     {},
	v1.OperationCatalogServiceListCategories: {},
	v1.OperationCatalogServiceGetCategory:    {},
}

func NewHTTPServer(c *conf.Server, catalog *service.CatalogService, sub *StockSubscriber, engine *search.Engine, logger *slog.Logger) *http.Server {
	jwks, err := keyfunc.NewDefault([]string{c.GetAuth().GetJwksUrl()})
	if err != nil {
		panic(err)
	}
	var opts = []http.ServerOption{
		http.Filter(pkgserver.CORSFilter),
		http.Middleware(
			observe.Server(logger),
			recovery.Recovery(),
			selector.Server(
				adminauth.Middleware(jwks.Keyfunc, adminauth.Issuer(), "catalog-admin"),
			).Match(func(_ context.Context, op string) bool {
				_, public := publicRoutes[op]
				return !public
			}).Build(),
		),
	}
	if c.Http.Network != "" {
		opts = append(opts, http.Network(c.Http.Network))
	}
	if c.Http.Addr != "" {
		opts = append(opts, http.Address(c.Http.Addr))
	}
	if c.Http.Timeout != nil {
		opts = append(opts, http.Timeout(c.Http.Timeout.AsDuration()))
	}
	srv := http.NewServer(opts...)
	v1.RegisterCatalogServiceHTTPServer(srv, catalog)
	registerStockAdjustment(srv, catalog.AdjustAvailableStock)
	srv.HandleFunc("/healthz", pkgserver.Healthz)
	if os.Getenv("GOMALL_ENABLE_LOCAL_FIXTURES") == "1" {
		srv.HandleFunc("/v1/admin/seed", pkgdapr.LoopbackOnly(catalog.HandleSeed))
		srv.HandleFunc("/v1/admin/clean", pkgdapr.LoopbackOnly(catalog.HandleClean))
	}
	srv.HandleFunc("/v1/search", observe.HTTP(logger, "catalog.search", engine))
	srv.HandleFunc("/v1/search/suggest", observe.HTTP(logger, "catalog.suggest", engine))
	sub.Register(srv)
	observe.AddCollector("outbox", sub.inbox.WriteMetrics)
	return srv
}
