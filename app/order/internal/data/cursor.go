package data

import (
	"context"

	"gomall/app/order/internal/biz"
	entorder "gomall/app/order/internal/data/ent/order"

	entsql "entgo.io/ent/dialect/sql"
)

var _ biz.OrderCursorRepo = (*orderRepo)(nil)

func (r *orderRepo) ListByUserCursor(ctx context.Context, user, status string, after *biz.OrderPosition, limit int) ([]*biz.Order, error) {
	q := r.data.db.Order.Query().Where(entorder.UserID(user))
	if status != "" {
		q = q.Where(entorder.Status(status))
	}
	if after != nil {
		// A row comparison enables an index range scan; the equivalent OR
		// condition can leave PostgreSQL filtering through previous pages.
		q = q.Where(func(s *entsql.Selector) {
			s.Where(entsql.P(func(b *entsql.Builder) {
				b.WriteByte('(').Ident(s.C(entorder.FieldCreatedAt)).Comma().Ident(s.C(entorder.FieldID)).
					WriteString(") < (").Arg(after.CreatedAt).Comma().Arg(after.ID).WriteByte(')')
			}))
		})
	}
	rows, err := q.Order(entorder.ByCreatedAt(entsql.OrderDesc()), entorder.ByID(entsql.OrderDesc())).Limit(limit).All(ctx)
	if err != nil {
		return nil, err
	}
	orders := make([]*biz.Order, len(rows))
	for i, row := range rows {
		orders[i] = entToOrder(row)
	}
	return orders, nil
}
