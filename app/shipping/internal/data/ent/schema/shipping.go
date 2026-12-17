// Package schema owns the shipping tables and SQL constraints (Ent migration API).
package schema

import (
	"context"
	"database/sql"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	"entgo.io/ent/schema/field"
)

func Migrate(ctx context.Context, db *sql.DB) error {
	text := func(name string, size int64) *schema.Column {
		return &schema.Column{Name: name, Type: field.TypeString, Size: size}
	}
	id := &schema.Column{Name: "id", Type: field.TypeUUID}
	shipments := schema.NewTable("shipping_shipments").AddPrimary(id).
		AddColumn(&schema.Column{Name: "order_id", Type: field.TypeUUID}).
		AddColumn(text("user_id", 128)).AddColumn(text("tracking_number", 64)).AddColumn(text("status", 16)).
		AddIndex("shipping_order", true, []string{"order_id"}).
		AddIndex("shipping_tracking_number", true, []string{"tracking_number"})
	shipmentID := &schema.Column{Name: "shipment_id", Type: field.TypeUUID}
	tracking := schema.NewTable("shipping_tracking_events").AddPrimary(shipmentID).
		AddPrimary(text("status", 16)).
		AddColumn(&schema.Column{Name: "occurred_at", Type: field.TypeTime}).
		AddForeignKey(&schema.ForeignKey{Symbol: "tracking_shipment", Columns: []*schema.Column{shipmentID}, RefTable: shipments, RefColumns: []*schema.Column{id}, OnDelete: schema.Cascade})
	m, err := schema.NewMigrate(entsql.OpenDB(dialect.Postgres, db))
	if err != nil {
		return err
	}
	return m.Create(ctx, shipments, tracking)
}
