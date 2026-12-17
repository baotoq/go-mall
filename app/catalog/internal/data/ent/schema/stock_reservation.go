package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// StockReservation is one normalized SKU line. Keep released rows for audit.
type StockReservation struct{ ent.Schema }

func (StockReservation) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", uuid.UUID{}).Default(uuid.New),
		field.UUID("order_id", uuid.UUID{}).Immutable(),
		field.UUID("product_id", uuid.UUID{}).Immutable(),
		field.Int64("quantity").Positive().Immutable(),
		field.Enum("status").Values("reserved", "released"),
		field.Time("created_at").Default(time.Now).Immutable(),
	}
}

func (StockReservation) Indexes() []ent.Index {
	return []ent.Index{index.Fields("order_id", "product_id").Unique()}
}
