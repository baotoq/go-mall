// Package schema defines the three commerce tables with Ent's SQL migration API.
// The repository shares a single SQL transaction with the outbox.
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
	subject := text("subject", 128)
	users := schema.NewTable("identity_users").AddPrimary(subject)
	owner := func(table *schema.Table, primary bool) *schema.Table {
		column := text("user_id", 128)
		if primary {
			table.AddPrimary(column)
		} else {
			table.AddColumn(column)
		}
		return table.AddForeignKey(&schema.ForeignKey{
			Symbol: table.Name + "_user", Columns: []*schema.Column{column},
			RefTable: users, RefColumns: []*schema.Column{subject}, OnDelete: schema.Cascade,
		})
	}
	profiles := owner(schema.NewTable("identity_customer_profiles"), true).
		AddColumn(text("display_name", 100)).AddColumn(text("locale", 6)).
		AddColumn(&schema.Column{Name: "display_currency", Type: field.TypeString, Size: 3, Default: ""})
	addresses := owner(schema.NewTable("identity_addresses").AddPrimary(&schema.Column{Name: "id", Type: field.TypeUUID}), false).
		AddColumn(text("recipient", 100)).AddColumn(text("line1", 160)).AddColumn(text("line2", 160)).
		AddColumn(text("city", 100)).AddColumn(text("region", 100)).AddColumn(text("postal_code", 24)).AddColumn(text("country", 2)).
		AddIndex("identity_address_owner", false, []string{"user_id", "id"})
	m, err := schema.NewMigrate(entsql.OpenDB(dialect.Postgres, db))
	if err != nil {
		return err
	}
	return m.Create(ctx, users, profiles, addresses)
}
