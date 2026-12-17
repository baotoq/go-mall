package data

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"gomall/pkg/money"
)

func NewFXRates() (*money.FXRates, error) {
	var rates []money.FXRate
	if raw := strings.TrimSpace(os.Getenv("ORDER_FX_RATES_JSON")); raw != "" {
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&rates); err != nil || rates == nil || decoder.Decode(new(any)) != io.EOF {
			return nil, errors.New("ORDER_FX_RATES_JSON must be a JSON array of rate objects")
		}
	}
	return money.NewFXRates(rates)
}
