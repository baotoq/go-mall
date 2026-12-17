// Package schema owns the RMA tables, migrated with Ent's schema API.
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
	uuid := func(name string) *schema.Column { return &schema.Column{Name: name, Type: field.TypeUUID} }
	id := uuid("id")
	requests := schema.NewTable("return_request").AddPrimary(id).
		AddColumn(uuid("order_id")).AddColumn(uuid("payment_id")).AddColumn(uuid("request_key")).
		AddColumn(text("user_id", 128)).AddColumn(text("status", 16)).AddColumn(text("currency", 3)).
		AddColumn(&schema.Column{Name: "amount_cents", Type: field.TypeInt64}).
		AddColumn(&schema.Column{Name: "updated_at", Type: field.TypeTime}).
		AddColumn(&schema.Column{Name: "approved_by", Type: field.TypeString, Size: 128, Nullable: true}).
		AddColumn(&schema.Column{Name: "received_by", Type: field.TypeString, Size: 128, Nullable: true}).
		AddIndex("return_owner_key", true, []string{"user_id", "request_key"}).
		AddIndex("return_order", false, []string{"order_id"})
	itemsID, linkID := uuid("return_id"), uuid("return_id")
	fk := func(symbol string, col *schema.Column) *schema.ForeignKey {
		return &schema.ForeignKey{Symbol: symbol, Columns: []*schema.Column{col}, RefTable: requests, RefColumns: []*schema.Column{id}}
	}
	items := schema.NewTable("return_item").AddPrimary(itemsID).AddPrimary(uuid("product_id")).
		AddColumn(&schema.Column{Name: "quantity", Type: field.TypeInt32}).AddForeignKey(fk("return_item_request", itemsID))
	links := schema.NewTable("refund_link").AddPrimary(linkID).AddColumn(text("refund_reference", 255)).
		AddIndex("refund_reference_unique", true, []string{"refund_reference"}).AddForeignKey(fk("refund_link_request", linkID))
	m, err := schema.NewMigrate(entsql.OpenDB(dialect.Postgres, db))
	if err != nil {
		return err
	}
	return m.Create(ctx, requests, items, links)
}
