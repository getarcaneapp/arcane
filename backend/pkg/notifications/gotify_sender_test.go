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
		wantErr  bool
	}{
		{
			name: "basic config (host + token)",
			config: GotifyConfig{
				Host:  "gotify.example.com",
				Token: "A12345678901234",
			},
			wantErr:  false,
			expected: "gotify://gotify.example.com/A12345678901234?priority=0&useheader=no",
		},
		{
			name: "config with port",
			config: GotifyConfig{
				Host:  "gotify.example.com",
				Port:  8443,
				Token: "A12345678901234",
			},
			wantErr:  false,
			expected: "gotify://gotify.example.com:8443/A12345678901234?priority=0&useheader=no",
		},
		{
			name: "config with path",
			config: GotifyConfig{
				Host:  "gotify.example.com",
				Path:  "/gotify",
				Token: "A12345678901234",
			},
			wantErr:  false,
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
			wantErr:  false,
			expected: "gotify://gotify.example.com:80/mysubpath/A12345678901234?disabletls=yes&priority=5&skiptlsverify=yes&title=My+Title&useheader=yes",
		},
		{
			name: "missing host",
			config: GotifyConfig{
				Token: "A12345678901234",
			},
			wantErr: true,
		},
		{
			name: "missing token",
			config: GotifyConfig{
				Host: "gotify.example.com",
			},
			wantErr: true,
		},
		{
			name: "custom token format",
			config: GotifyConfig{
				Host:  "gotify.example.com",
				Token: "custom_token_123",
			},
			wantErr:  false,
			expected: "gotify://gotify.example.com/custom_token_123?priority=0&useheader=no",
		},
		{
			name: "negative priority valid",
			config: GotifyConfig{
				Host:     "gotify.example.com",
				Token:    "A12345678901234",
				Priority: -1,
			},
			wantErr:  false,
			expected: "gotify://gotify.example.com/A12345678901234?priority=-1&useheader=no",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotURL, err := BuildGotifyURL(tt.config)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.expected, gotURL)
			}
		})
	}
}
