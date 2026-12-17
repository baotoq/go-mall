// Package promotion owns coupon rules and the redemption ledger. It is
// embedded by Order so a redemption and its order share a commit.
package promotion

import (
	"errors"
	"regexp"
	"strings"
	"time"
)

var (
	ErrInvalidRule = errors.New("invalid coupon rule")
	ErrUnavailable = errors.New("coupon is unavailable for this order")
	ErrDuplicate   = errors.New("coupon code already exists")
)

var (
	codePattern     = regexp.MustCompile("^[A-Z0-9][A-Z0-9_-]{2,31}$")
	currencyPattern = regexp.MustCompile("^[A-Z]{3}$")
)

func Normalize(code string) string { return strings.ToUpper(strings.TrimSpace(code)) }
func ValidCode(code string) bool   { return codePattern.MatchString(code) }

type Rule struct {
	Code          string
	Currency      string
	FixedCents    int64
	BasisPoints   int64
	MinimumCents  int64
	StartsAt      time.Time
	ExpiresAt     time.Time
	TotalLimit    int64
	PerBuyerLimit int64
}

func (r Rule) Validate() error {
	if !ValidCode(r.Code) || !currencyPattern.MatchString(r.Currency) ||
		r.FixedCents < 0 || r.BasisPoints < 0 || r.BasisPoints > 10_000 ||
		(r.FixedCents == 0) == (r.BasisPoints == 0) ||
		r.MinimumCents < 0 || r.TotalLimit <= 0 || r.PerBuyerLimit <= 0 || r.PerBuyerLimit > r.TotalLimit ||
		r.StartsAt.IsZero() || !r.ExpiresAt.After(r.StartsAt) {
		return ErrInvalidRule
	}
	return nil
}

func (r Rule) Discount(currency string, subtotal int64, now time.Time) (int64, error) {
	if currency != r.Currency || subtotal < r.MinimumCents || subtotal <= 1 ||
		now.Before(r.StartsAt) || !now.Before(r.ExpiresAt) {
		return 0, ErrUnavailable
	}
	amount := r.FixedCents
	if r.BasisPoints > 0 {
		const scale = 10_000
		amount = subtotal/scale*r.BasisPoints + (subtotal%scale*r.BasisPoints+scale/2)/scale
	}
	if amount == 0 {
		return 0, ErrUnavailable
	}
	// The current payment path requires a strictly positive amount.
	return min(amount, subtotal-1), nil
}
