package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"github.com/google/uuid"
)

// StockOrder's ID is the order ID, not the broker message ID. Persist a
// decision even for rejections and releases that arrive before order.created.
type StockOrder struct{ ent.Schema }

func (StockOrder) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", uuid.UUID{}).Immutable(),
		field.Enum("status").Values("reserved", "rejected", "released"),
		field.Time("created_at").Default(time.Now).Immutable(),
	}
}
