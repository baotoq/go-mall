package data

import (
	"context"
	"database/sql"
	"errors"

	"gomall/app/identity/internal/biz"
	"gomall/app/identity/internal/data/ent/schema"
	"gomall/pkg/id"
	"gomall/pkg/outbox"

	"github.com/google/uuid"
	_ "github.com/lib/pq"
)

type Accounts struct {
	db     *sql.DB
	events *outbox.Client
}

func New(ctx context.Context, db *sql.DB, events *outbox.Client) (*Accounts, error) {
	if err := schema.Migrate(ctx, db); err != nil {
		return nil, err
	}
	if err := events.Migrate(ctx); err != nil {
		return nil, err
	}
	return &Accounts{db, events}, nil
}

func (a *Accounts) write(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// The unique subject serializes concurrent first writes. Only the winner emits
// user.created, and both the identity and the event roll back on any error.
func (a *Accounts) ensureUser(ctx context.Context, tx *sql.Tx, subject, locale string) error {
	result, err := tx.ExecContext(ctx, "INSERT INTO identity_users(subject) VALUES($1) ON CONFLICT DO NOTHING", subject)
	if err != nil {
		return err
	}
	created, err := result.RowsAffected()
	if err != nil || created == 0 {
		return err
	}
	_, err = a.events.Publish(ctx, tx, "user.created", map[string]string{"user_id": subject, "locale": locale})
	return err
}

func (a *Accounts) GetProfile(ctx context.Context, subject string) (biz.Profile, error) {
	var p biz.Profile
	err := a.db.QueryRowContext(ctx, "SELECT display_name,locale,display_currency FROM identity_customer_profiles WHERE user_id=$1", subject).Scan(&p.DisplayName, &p.Locale, &p.DisplayCurrency)
	if errors.Is(err, sql.ErrNoRows) {
		return biz.Profile{Locale: "en"}, nil
	}
	return p, err
}

func (a *Accounts) SaveProfile(ctx context.Context, subject string, p biz.Profile) error {
	return a.write(ctx, func(tx *sql.Tx) error {
		if err := a.ensureUser(ctx, tx, subject, p.Locale); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO identity_customer_profiles(user_id,display_name,locale,display_currency) VALUES ($1,$2,$3,$4)
            ON CONFLICT(user_id) DO UPDATE SET display_name=EXCLUDED.display_name, locale=EXCLUDED.locale, display_currency=EXCLUDED.display_currency`, subject, p.DisplayName, p.Locale, p.DisplayCurrency)
		return err
	})
}

func (a *Accounts) ListAddresses(ctx context.Context, subject string) ([]biz.Address, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT id,recipient,line1,line2,city,region,postal_code,country
        FROM identity_addresses WHERE user_id=$1 ORDER BY id`, subject)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []biz.Address{}
	for rows.Next() {
		var p biz.Address
		if err = rows.Scan(&p.ID, &p.Recipient, &p.Line1, &p.Line2, &p.City, &p.Region, &p.PostalCode, &p.Country); err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}

func (a *Accounts) changed(ctx context.Context, tx *sql.Tx, subject string, addressID uuid.UUID, change string) error {
	_, err := a.events.Publish(ctx, tx, "address.changed", map[string]string{
		"user_id": subject, "address_id": addressID.String(), "change": change,
	})
	return err
}

func (a *Accounts) CreateAddress(ctx context.Context, subject string, p biz.AddressInput) (biz.Address, error) {
	address := biz.Address{ID: id.New(), AddressInput: p}
	err := a.write(ctx, func(tx *sql.Tx) error {
		if err := a.ensureUser(ctx, tx, subject, "en"); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO identity_addresses(id,user_id,recipient,line1,line2,city,region,postal_code,country)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, address.ID, subject, p.Recipient, p.Line1, p.Line2, p.City, p.Region, p.PostalCode, p.Country)
		if err != nil {
			return err
		}
		return a.changed(ctx, tx, subject, address.ID, "created")
	})
	return address, err
}

func (a *Accounts) UpdateAddress(ctx context.Context, subject string, p biz.Address) error {
	return a.write(ctx, func(tx *sql.Tx) error {
		var old biz.AddressInput
		err := tx.QueryRowContext(ctx, `SELECT recipient,line1,line2,city,region,postal_code,country FROM identity_addresses
            WHERE user_id=$1 AND id=$2 FOR UPDATE`, subject, p.ID).
			Scan(&old.Recipient, &old.Line1, &old.Line2, &old.City, &old.Region, &old.PostalCode, &old.Country)
		if errors.Is(err, sql.ErrNoRows) {
			return biz.ErrNotFound
		}
		if err != nil || old == p.AddressInput {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE identity_addresses SET recipient=$3,line1=$4,line2=$5,city=$6,region=$7,postal_code=$8,country=$9
            WHERE user_id=$1 AND id=$2`, subject, p.ID, p.Recipient, p.Line1, p.Line2, p.City, p.Region, p.PostalCode, p.Country)
		if err != nil {
			return err
		}
		return a.changed(ctx, tx, subject, p.ID, "updated")
	})
}

func (a *Accounts) DeleteAddress(ctx context.Context, subject string, addressID uuid.UUID) error {
	return a.write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "DELETE FROM identity_addresses WHERE user_id=$1 AND id=$2", subject, addressID)
		if err != nil {
			return err
		}
		removed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if removed == 0 {
			return biz.ErrNotFound
		}
		return a.changed(ctx, tx, subject, addressID, "deleted")
	})
}
