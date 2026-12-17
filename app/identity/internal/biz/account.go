// Package biz owns commerce account data. Keycloak alone owns authentication.
package biz

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"gomall/pkg/money"

	"github.com/google/uuid"
)

var (
	ErrInvalid     = errors.New("invalid account details")
	ErrNotFound    = errors.New("address not found")
	localePattern  = regexp.MustCompile("^[a-z]{2,3}(-[A-Z]{2})?$")
	countryPattern = regexp.MustCompile("^[A-Z]{2}$")
)

type Profile struct {
	DisplayCurrency string `json:"displayCurrency,omitempty"`
	DisplayName     string `json:"displayName"`
	Locale          string `json:"locale"`
}

type AddressInput struct {
	Recipient  string `json:"recipient"`
	Line1      string `json:"line1"`
	Line2      string `json:"line2"`
	City       string `json:"city"`
	Region     string `json:"region"`
	PostalCode string `json:"postalCode"`
	Country    string `json:"country"`
}

type Address struct {
	ID uuid.UUID `json:"id"`
	AddressInput
}

// The subject always comes from the verified access token, never a request body.
type Accounts interface {
	GetProfile(context.Context, string) (Profile, error)
	SaveProfile(context.Context, string, Profile) error
	ListAddresses(context.Context, string) ([]Address, error)
	CreateAddress(context.Context, string, AddressInput) (Address, error)
	UpdateAddress(context.Context, string, Address) error
	DeleteAddress(context.Context, string, uuid.UUID) error
}

func clean(s *string, max int, required bool) bool {
	*s = strings.TrimSpace(*s)
	return (!required || *s != "") && utf8.RuneCountInString(*s) <= max && strings.IndexFunc(*s, unicode.IsControl) == -1
}

func (p *Profile) Normalize() error {
	p.DisplayCurrency = money.FXCurrency(p.DisplayCurrency)
	if _, supported := money.FXFractionDigits(p.DisplayCurrency); p.DisplayCurrency != "" && !supported {
		return ErrInvalid
	}
	p.Locale = strings.TrimSpace(p.Locale)
	if p.Locale == "" {
		p.Locale = "en"
	}
	if !clean(&p.DisplayName, 100, true) || !localePattern.MatchString(p.Locale) {
		return ErrInvalid
	}
	return nil
}

func (a *AddressInput) Normalize() error {
	a.Country = strings.ToUpper(strings.TrimSpace(a.Country))
	if !clean(&a.Recipient, 100, true) || !clean(&a.Line1, 160, true) || !clean(&a.Line2, 160, false) ||
		!clean(&a.City, 100, true) || !clean(&a.Region, 100, false) || !clean(&a.PostalCode, 24, false) ||
		!countryPattern.MatchString(a.Country) {
		return ErrInvalid
	}
	return nil
}
