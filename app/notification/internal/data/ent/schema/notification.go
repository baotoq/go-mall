// Package schema holds the additive PostgreSQL schema for the notification service.
package schema

import (
	"context"
	"database/sql"
)

func Migrate(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `
 CREATE TABLE IF NOT EXISTS notification_profiles (
    user_id text PRIMARY KEY, locale text NOT NULL
 );
 CREATE TABLE IF NOT EXISTS notification_orders (
    order_id uuid PRIMARY KEY, user_id text, confirmed boolean NOT NULL DEFAULT false,
    pending_failure boolean NOT NULL DEFAULT false
 );
 CREATE TABLE IF NOT EXISTS notifications (
    id uuid PRIMARY KEY, user_id text NOT NULL, topic text NOT NULL, entity_id text NOT NULL,
    title text NOT NULL, body text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(user_id,topic,entity_id)
 );
 CREATE INDEX IF NOT EXISTS notification_user_time ON notifications(user_id,created_at DESC,id DESC);
 CREATE TABLE IF NOT EXISTS notification_deliveries (
    id uuid PRIMARY KEY, notification_id uuid NOT NULL REFERENCES notifications(id),
    channel text NOT NULL CHECK (channel IN ('email','webhook')),
    status text NOT NULL CHECK (status IN ('local','queued','sending','sent','failed')),
    attempts int NOT NULL DEFAULT 0, next_attempt timestamptz NOT NULL DEFAULT now(),
    UNIQUE(notification_id,channel)
 );
 CREATE INDEX IF NOT EXISTS notification_due ON notification_deliveries(next_attempt) WHERE status IN ('queued','sending');`)
	return err
}
