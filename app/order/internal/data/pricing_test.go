package data_test

import (
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gomall/app/order/internal/data"
	"gomall/pkg/pricing"
	"testing"
)

func TestPricingPolicy_ServerSettings_validateAtStartup(t *testing.T) {
	for _, tc := range []struct {
		name, bps, shipping, currency string
		valid                         bool
	}{
		{"default", "", "", "", true},
		{"valid", "800", "100", "USD", true},
		{"invalid rate", "-1", "", "", false},
		{"fractional shipping", "", "1.5", "USD", false},
		{"currency required", "", "50", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			t.Setenv("ORDER_TAX_BPS", tc.bps)
			t.Setenv("ORDER_SHIPPING_CENTS", tc.shipping)
			t.Setenv("ORDER_SHIPPING_CURRENCY", tc.currency)

			// Act
			got, err := data.NewPricingPolicy()

			// Assert
			if !tc.valid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tc.name == "default" {
				assert.Equal(t, pricing.Policy{}, got)
			} else {
				assert.Equal(t, pricing.Policy{TaxBasisPoints: 800, ShippingCents: 100, ShippingCurrency: "USD"}, got)
			}
		})
	}
}
