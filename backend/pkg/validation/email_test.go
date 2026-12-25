package validation

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"
)

func TestIsValidUserEmail_AllowsReportedFormats(t *testing.T) {
	t.Parallel()

	validEmails := []string{
		"user@198.51.100.32",
		"user@[IPv6:3ffe::32]",
		"user@localdomain",
		"user@website.日本",
	}

	for _, email := range validEmails {
		t.Run(email, func(t *testing.T) {
			t.Parallel()

			require.True(t, IsValidUserEmail(email),
				"expected %q to be valid", email)
		})
	}
}
