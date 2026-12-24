package notifications

import (
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestBuildGotifyURL(t *testing.T) {
	tests := []struct {
		name     string
		expected string
		config   GotifyConfig
	}{
		{
			name: "config with path",
			config: GotifyConfig{
				Host:  "gotify.example.com",
				Path:  "/gotify",
				Token: "A12345678901234",
			},
			expected: "gotify://gotify.example.com/gotify/A12345678901234?priority=0&useheader=no",
		},
		{
			name: "config with all options",
			config: GotifyConfig{
				Host:               "gotify.example.com",
				Port:               80,
				Path:               "mysubpath",
				Token:              "A12345678901234",
				Priority:           5,
				Title:              "My Title",
				DisableTLS:         true,
				InsecureSkipVerify: true,
				UseHeader:          true,
			},
			expected: "gotify://gotify.example.com:80/mysubpath/A12345678901234?disabletls=yes&priority=5&skiptlsverify=yes&title=My+Title&useheader=yes",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotURL, err := BuildGotifyURL(tt.config)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, gotURL)
		})
	}
}
