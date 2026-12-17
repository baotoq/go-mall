package data

import (
	"fmt"
	"os"
	"strconv"

	"gomall/pkg/pricing"
)

// NewPricingPolicy reads server-side demo rates once per process. The
// all-zero default adds no fees and supports every catalog currency.
func NewPricingPolicy() (pricing.Policy, error) {
	policy := pricing.Policy{ShippingCurrency: os.Getenv("ORDER_SHIPPING_CURRENCY")}
	for name, value := range map[string]*int64{
		"ORDER_TAX_BPS":        &policy.TaxBasisPoints,
		"ORDER_SHIPPING_CENTS": &policy.ShippingCents,
	} {
		raw := os.Getenv(name)
		if raw == "" {
			continue
		}
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return pricing.Policy{}, fmt.Errorf("%s must be an integer", name)
		}
		*value = n
	}
	return policy, policy.Validate()
}
