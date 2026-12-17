package service

import (
	"time"

	v1 "gomall/api/order/v1"
	"gomall/pkg/pricing"
)

func fxProto(s *pricing.Snapshot) *v1.FXQuote {
	if s == nil || s.FX == nil {
		return nil
	}
	fx := s.FX
	return &v1.FXQuote{
		BaseCurrency: fx.Rate.BaseCurrency, BaseMinorUnits: fx.BaseMinorUnits, BaseFractionDigits: int32(fx.BaseFractionDigits),
		DisplayCurrency: fx.Rate.DisplayCurrency, DisplayMinorUnits: fx.DisplayMinorUnits, DisplayFractionDigits: int32(fx.DisplayFractionDigits),
		Numerator: fx.Rate.Numerator, Denominator: fx.Rate.Denominator,
		EffectiveAt: fx.Rate.EffectiveAt.Format(time.RFC3339Nano), ExpiresAt: fx.Rate.ExpiresAt.Format(time.RFC3339Nano),
	}
}

func displayLocale(s *pricing.Snapshot) string {
	if s == nil {
		return ""
	}
	return s.DisplayLocale
}
