package biz_test

import (
	"strings"
	"testing"

	"gomall/app/identity/internal/biz"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProfile_Normalize_rejectsInvalidFields(t *testing.T) {
	for _, test := range []struct{ name, display, locale string }{
		{"blank", "   ", "en"}, {"too long", strings.Repeat("a", 101), "en"},
		{"invalid locale", "Sample", "invalid!"}, {"control character", "a\nb", "vi-VN"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			profile := biz.Profile{DisplayName: test.display, Locale: test.locale}
			// Act
			err := profile.Normalize()
			// Assert
			require.ErrorIs(t, err, biz.ErrInvalid)
		})
	}
}

func TestAddress_Normalize_validatesRequiredFields(t *testing.T) {
	// Arrange
	address := biz.AddressInput{Recipient: "  Sample  ", Line1: " Test street ", City: "Example", Country: " vn "}
	// Act
	err := address.Normalize()
	// Assert
	require.NoError(t, err)
	assert.Equal(t, "VN", address.Country)
	assert.Equal(t, "Sample", address.Recipient)
	address.Country = "XYZ"
	require.ErrorIs(t, address.Normalize(), biz.ErrInvalid)
	address.Country = "VN"
	address.City = " "
	require.ErrorIs(t, address.Normalize(), biz.ErrInvalid)
}
