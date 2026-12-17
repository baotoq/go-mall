package data

import (
	"context"
	"database/sql"
	"os"
	"time"

	"gomall/app/catalog/internal/conf"
	"gomall/app/catalog/internal/data/ent"
	"gomall/app/catalog/internal/data/ent/schema"
	"gomall/pkg/audit"
	"gomall/pkg/outbox"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/google/wire"
	_ "github.com/lib/pq"
)

var ProviderSet = wire.NewSet(ProvideProductDetailCache, NewData, NewProductRepo, NewCategoryRepo, ProvideSQLDB, ProvideOutboxConfig, outbox.ProviderSet, NewStockRepo)

type Data struct {
	db     *ent.Client
	sqlDB  *sql.DB
	events *outbox.Client
}

func ProvideSQLDB(c *conf.Data) (*sql.DB, func(), error) {
	db, err := sql.Open(c.Database.Driver, c.Database.Source)
	if err != nil {
		return nil, nil, err
	}
	return db, func() { _ = db.Close() }, nil
}

func ProvideOutboxConfig() outbox.Config {
	cfg := outbox.DefaultConfig()
	cfg.ConsumerID = "catalog-stock"
	cfg.EnableRelay = os.Getenv("OUTBOX_RELAY_ENABLED") != "false"
	return cfg
}

func NewData(db *sql.DB, ob *outbox.Client) (*Data, error) {
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := client.Schema.Create(ctx); err != nil {
		return nil, err
	}
	if err := audit.Migrate(ctx, db); err != nil {
		return nil, err
	}
	if err := ob.Migrate(ctx); err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, schema.CatalogSearchQueue); err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, stockAdjustmentSchema); err != nil {
		return nil, err
	}
	return &Data{db: client, sqlDB: db, events: ob}, nil
}
