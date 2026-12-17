package money

import (
	"errors"
	"math/big"
	"strings"
	"time"
)

var (
	ErrFXUnavailable = errors.New("FX pair is unsupported or its configured rate is not current")
	ErrInvalidFX     = errors.New("invalid FX rate or snapshot")
)

func FXFractionDigits(currency string) (int, bool) {
	switch currency {
	case "USD", "EUR", "GBP", "CAD", "AUD", "CHF", "SGD":
		return 2, true
	case "JPY", "VND", "KRW":
		return 0, true
	case "KWD":
		return 3, true
	default:
		return 0, false
	}
}

func FXCurrency(code string) string { return strings.ToUpper(strings.TrimSpace(code)) }

// FXRate is in display major units per base major unit. Never use floating
// point or fetch market data in this deterministic display-only provider.
type FXRate struct {
	BaseCurrency    string    `json:"base_currency"`
	DisplayCurrency string    `json:"display_currency"`
	Numerator       int64     `json:"numerator"`
	Denominator     int64     `json:"denominator"`
	EffectiveAt     time.Time `json:"effective_at"`
	ExpiresAt       time.Time `json:"expires_at"`
}

type FXSnapshot struct {
	BaseMinorUnits        int64  `json:"base_minor_units"`
	BaseFractionDigits    int    `json:"base_fraction_digits"`
	DisplayMinorUnits     int64  `json:"display_minor_units"`
	DisplayFractionDigits int    `json:"display_fraction_digits"`
	Rate                  FXRate `json:"rate"`
}

type fxPair struct{ base, display string }

type FXRates struct{ pairs map[fxPair]FXRate }

func NewFXRates(rates []FXRate) (*FXRates, error) {
	table := &FXRates{pairs: make(map[fxPair]FXRate, len(rates))}
	for _, r := range rates {
		r.BaseCurrency, r.DisplayCurrency = FXCurrency(r.BaseCurrency), FXCurrency(r.DisplayCurrency)
		r.EffectiveAt, r.ExpiresAt = r.EffectiveAt.UTC(), r.ExpiresAt.UTC()
		if err := r.validate(); err != nil {
			return nil, err
		}
		key := fxPair{r.BaseCurrency, r.DisplayCurrency}
		if _, duplicate := table.pairs[key]; duplicate {
			return nil, ErrInvalidFX
		}
		table.pairs[key] = r
	}
	return table, nil
}

func (r FXRate) validate() error {
	_, validBase := FXFractionDigits(r.BaseCurrency)
	_, validDisplay := FXFractionDigits(r.DisplayCurrency)
	if !validBase || !validDisplay || r.BaseCurrency == r.DisplayCurrency ||
		r.Numerator <= 0 || r.Denominator <= 0 || r.EffectiveAt.IsZero() || !r.ExpiresAt.After(r.EffectiveAt) {
		return ErrInvalidFX
	}
	return nil
}

func (t *FXRates) Quote(base Money, display string, now time.Time) (FXSnapshot, error) {
	if t == nil {
		return FXSnapshot{}, ErrFXUnavailable
	}
	rate, ok := t.pairs[fxPair{base.Currency, FXCurrency(display)}]
	if !ok {
		return FXSnapshot{}, ErrFXUnavailable
	}
	return rate.convert(base, now)
}

func (s FXSnapshot) Verify(base Money, now time.Time) error {
	actual, err := s.Rate.convert(base, now)
	if err != nil {
		return err
	}
	if s.DisplayMinorUnits != actual.DisplayMinorUnits || s.BaseMinorUnits != actual.BaseMinorUnits ||
		s.DisplayFractionDigits != actual.DisplayFractionDigits || s.BaseFractionDigits != actual.BaseFractionDigits {
		return ErrInvalidFX
	}
	return nil
}

func (r FXRate) convert(base Money, now time.Time) (FXSnapshot, error) {
	if r.validate() != nil || base.Currency != r.BaseCurrency || base.Cents < 0 {
		return FXSnapshot{}, ErrInvalidFX
	}
	if now.Before(r.EffectiveAt) || !now.Before(r.ExpiresAt) {
		return FXSnapshot{}, ErrFXUnavailable
	}
	baseDigits, _ := FXFractionDigits(r.BaseCurrency)
	displayDigits, _ := FXFractionDigits(r.DisplayCurrency)
	scale := [...]int64{1, 10, 100, 1000}
	num := new(big.Int).Mul(big.NewInt(base.Cents), big.NewInt(r.Numerator))
	num.Mul(num, big.NewInt(scale[displayDigits]))
	den := new(big.Int).Mul(big.NewInt(r.Denominator), big.NewInt(scale[baseDigits]))
	whole, remainder := new(big.Int), new(big.Int)
	whole.QuoRem(num, den, remainder)
	if remainder.Lsh(remainder, 1).Cmp(den) >= 0 {
		whole.Add(whole, big.NewInt(1))
	}
	if !whole.IsInt64() {
		return FXSnapshot{}, ErrOverflow
	}
	return FXSnapshot{BaseMinorUnits: base.Cents, DisplayMinorUnits: whole.Int64(),
		BaseFractionDigits: baseDigits, DisplayFractionDigits: displayDigits, Rate: r}, nil
}
