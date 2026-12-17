package biz

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

var ErrCustomerSummaryNotFound = errors.New("customer summary not available")

// CustomerSummary is a purpose-limited redaction, not a commerce profile.
type CustomerSummary struct {
	Locale       string `json:"locale"`
	HasAddresses bool   `json:"hasAddresses"`
}

type SupportAccounts interface {
	CustomerSummary(context.Context, string) (CustomerSummary, error)
}

// The dev Keycloak subject is an opaque UUID. Do not canonicalize the input:
// aliases and transformations would change the scope of the authorized lookup.
func ValidSupportSubject(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id != uuid.Nil && id.String() == s
}
