package data

import (
	"context"
	"log/slog"
	"time"

	"gomall/app/catalog/internal/conf"
	"gomall/app/catalog/internal/data/ent"

	"github.com/google/wire"
	_ "github.com/lib/pq"
)

var ProviderSet = wire.NewSet(NewData, NewProductRepo, NewCategoryRepo, NewDaprClient)

type Data struct {
	db *ent.Client
}

func NewData(c *conf.Data, logger *slog.Logger) (*Data, func(), error) {
	client, err := ent.Open(c.Database.Driver, c.Database.Source)
	if err != nil {
		return nil, nil, err
	}
	migrateCtx, migrateCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer migrateCancel()
	if err := client.Schema.Create(migrateCtx); err != nil {
		_ = client.Close()
		return nil, nil, err
	}
	cleanup := func() {
		if err := client.Close(); err != nil {
			logger.Error("close database", "err", err)
		}
	}
	return &Data{db: client}, cleanup, nil
}
