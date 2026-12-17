// Package pricing supplies an illustrative, deterministic flat-rate quote.
// It is not a jurisdiction-specific tax provider.
package pricing

import (
	"errors"
	"regexp"

	"gomall/pkg/money"
)

var ErrInvalidQuote = errors.New("invalid pricing policy or subtotal")

var currencyCode = regexp.MustCompile("^[A-Z]{3}$")

// Policy is set by the server. Its zero value preserves merchandise-only totals.
type Policy struct {
	TaxBasisPoints   int64
	ShippingCents    int64
	ShippingCurrency string
}

func (p Policy) Validate() error {
	if p.TaxBasisPoints < 0 || p.TaxBasisPoints > 10_000 || p.ShippingCents < 0 ||
		(p.ShippingCents != 0 && !currencyCode.MatchString(p.ShippingCurrency)) {
		return ErrInvalidQuote
	}
	return nil
}

// Snapshot holds the exact amounts used at checkout; never reprice on reads.
type Snapshot struct {
	FX             *money.FXSnapshot `json:"fx,omitempty"`
	DisplayLocale  string            `json:"display_locale,omitempty"`
	Currency       string            `json:"currency"`
	SubtotalCents  int64             `json:"subtotal_cents"`
	TaxBasisPoints int64             `json:"tax_basis_points"`
	TaxCents       int64             `json:"tax_cents"`
	ShippingCents  int64             `json:"shipping_cents"`
	DiscountCents  int64             `json:"discount_cents,omitempty"`
	CouponCode     string            `json:"coupon_code,omitempty"`
	TotalCents     int64             `json:"total_cents"`
}

// Quote taxes the merchandise subtotal once, rounding half up to a minor
// unit. Shipping is not taxable in this demo. Splitting the product into
// quotient and remainder avoids overflowing on large subtotals.
func Quote(subtotal money.Money, p Policy) (Snapshot, error) {
	return QuoteDiscounted(subtotal, p, "", 0)
}

// QuoteDiscounted taxes net merchandise; retain gross and discount separately.
func QuoteDiscounted(subtotal money.Money, p Policy, code string, discount int64) (Snapshot, error) {
	if p.Validate() != nil || subtotal.IsNegative() ||
		discount < 0 || discount > subtotal.Cents || (discount == 0) != (code == "") || !currencyCode.MatchString(subtotal.Currency) {
		return Snapshot{}, ErrInvalidQuote
	}
	if p.ShippingCents != 0 && p.ShippingCurrency != subtotal.Currency {
		return Snapshot{}, money.ErrCurrencyMismatch
	}
	const scale = 10_000
	net := subtotal.Cents - discount
	tax := (net/scale)*p.TaxBasisPoints +
		((net%scale)*p.TaxBasisPoints+scale/2)/scale
	total, err := money.Sum([]money.Money{money.New(net, subtotal.Currency), money.New(tax, subtotal.Currency), money.New(p.ShippingCents, subtotal.Currency)})
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Currency: subtotal.Currency, SubtotalCents: subtotal.Cents, TaxBasisPoints: p.TaxBasisPoints,
		TaxCents: tax, ShippingCents: p.ShippingCents, TotalCents: total.Cents, DiscountCents: discount, CouponCode: code}, nil
}
