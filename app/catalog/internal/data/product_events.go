package data

import (
	"context"

	"github.com/google/uuid"
	"gomall/app/catalog/internal/data/ent"
	"gomall/app/catalog/internal/search"
	"gomall/pkg/audit"
)

// Product, outbox and dirty marker commit together. The marker covers the window
// before Dapr delivers the event; search falls back to PostgreSQL in that window.
func (d *Data) productEvent(ctx context.Context, tx *ent.Tx, topic string, id uuid.UUID) error {
	var action audit.Action
	switch topic {
	case "product.created":
		action = audit.ProductCreated
	case "product.updated":
		action = audit.ProductUpdated
	case "product.deleted":
		action = audit.ProductDeleted
	}
	if err := audit.Append(ctx, tx, audit.Record{ID: uuid.New(), Action: action, Resource: id}); err != nil {
		return err
	}

	return d.enqueueProductEvent(ctx, tx, topic, id)
}
func (d *Data) enqueueProductEvent(ctx context.Context, tx audit.Execer, topic string, id uuid.UUID) error {
	if d.events == nil {
		return nil
	} // only NewTestData's isolated Ent CRUD fixture
	if _, err := d.events.Publish(ctx, tx, topic, search.Change{ProductID: id}); err != nil {
		return err
	}
	return search.Queue(ctx, tx, id)
}
