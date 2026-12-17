package data

import (
	"context"
	"database/sql"
	"errors"

	"gomall/app/identity/internal/biz"
)

func (a *Accounts) CustomerSummary(ctx context.Context, subject string) (biz.CustomerSummary, error) {
	var summary biz.CustomerSummary
	if !biz.ValidSupportSubject(subject) {
		return summary, biz.ErrInvalid
	}
	// Project only these two fields. No query loads an address, display name,
	// contact field or raw subject into the response DTO.
	err := a.db.QueryRowContext(ctx, `SELECT coalesce(p.locale, ''),
 EXISTS(SELECT 1 FROM identity_addresses WHERE user_id=u.subject)
 FROM identity_users u LEFT JOIN identity_customer_profiles p ON p.user_id=u.subject
 WHERE u.subject=$1`, subject).Scan(&summary.Locale, &summary.HasAddresses)
	if errors.Is(err, sql.ErrNoRows) {
		return summary, biz.ErrCustomerSummaryNotFound
	}
	return summary, err
}
