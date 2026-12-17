package ent

import (
	"context"
	"database/sql"
)

// ExecContext makes this Ent transaction usable by pkg/outbox.Publish without
// starting a second SQL transaction. Generated tx.go remains untouched.
func (tx *Tx) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	var result sql.Result
	err := tx.config.driver.Exec(ctx, query, args, &result)
	return result, err
}
