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
	reviews := schema.NewTable("product_reviews").
		AddPrimary(&schema.Column{Name: "id", Type: field.TypeUUID}).
		AddColumn(&schema.Column{Name: "order_id", Type: field.TypeUUID}).
		AddColumn(&schema.Column{Name: "product_id", Type: field.TypeUUID}).
		AddColumn(text("author_id", 128)).
		AddColumn(&schema.Column{Name: "rating", Type: field.TypeInt16}).
		AddColumn(text("comment", 1000)).
		AddColumn(text("status", 16)).
		AddColumn(&schema.Column{Name: "submitted_at", Type: field.TypeTime}).
		AddColumn(&schema.Column{Name: "moderated_at", Type: field.TypeTime, Nullable: true}).
		AddColumn(&schema.Column{Name: "moderator_id", Type: field.TypeString, Size: 128, Nullable: true}).
		AddIndex("review_per_customer_product", true, []string{"author_id", "product_id"}).
		AddIndex("public_reviews", false, []string{"product_id", "status", "submitted_at"}).
		AddIndex("pending_reviews", false, []string{"status", "submitted_at"})
	m, err := schema.NewMigrate(entsql.OpenDB(dialect.Postgres, db))
	if err != nil {
		return err
	}
	return m.Create(ctx, reviews)
}
