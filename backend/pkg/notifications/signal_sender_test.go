package notifications

import (
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestBuildSignalURL(t *testing.T) {
	tests := []struct {
		check  func(string) bool
		name   string
		config SignalConfig
	}{
		{
			name: "basic auth configuration",
			config: SignalConfig{
				Host:       "signal.example.com",
				Port:       8080,
				User:       "admin",
				Password:   "secret",
				Source:     "+1234567890",
				Recipients: []string{"+0987654321"},
			},
			check: func(url string) bool {
				return assert.Contains(t, url, "signal://admin:secret@signal.example.com:8080/+1234567890/+0987654321")
			},
		},
		{
			name: "token auth configuration",
			config: SignalConfig{
				Host:       "signal.example.com",
				Port:       8080,
				Token:      "auth-token-123",
				Source:     "+1234567890",
				Recipients: []string{"+0987654321"},
			},
			check: func(url string) bool {
				return assert.Contains(t, url, "signal://signal.example.com:8080/+1234567890/+0987654321") &&
					assert.Contains(t, url, "token=auth-token-123")
			},
		},
		{
			name: "multiple recipients",
			config: SignalConfig{
				Host:       "signal.example.com",
				Port:       8080,
				Token:      "token123",
				Source:     "+1111111111",
				Recipients: []string{"+2222222222", "+3333333333", "+4444444444"},
			},
			check: func(url string) bool {
				return assert.Contains(t, url, "/+1111111111/+2222222222/+3333333333/+4444444444")
			},
		},
		{
			name: "with DisableTLS",
			config: SignalConfig{
				Host:       "signal.example.com",
				Port:       8080,
				Token:      "token123",
				Source:     "+1234567890",
				Recipients: []string{"+0987654321"},
				DisableTLS: true,
			},
			check: func(url string) bool {
				return assert.Contains(t, url, "disabletls=Yes")
			},
		},
		{
			name: "NotifySelf defaults to true (omitted in shoutrrr URL)",
			config: SignalConfig{
				Host:       "signal.example.com",
				Port:       8080,
				Token:      "token123",
				Source:     "+1234567890",
				Recipients: []string{"+0987654321"},
			},
			check: func(url string) bool {
				return assert.NotContains(t, url, "notifyself=")
			},
		},
		{
			name: "NotifySelf explicitly false (included as notifyself=No)",
			config: SignalConfig{
				Host:       "signal.example.com",
				Port:       8080,
				Token:      "token123",
				Source:     "+1234567890",
				Recipients: []string{"+0987654321"},
				NotifySelf: new(false),
			},
			check: func(url string) bool {
				return assert.Contains(t, url, "notifyself=No")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotURL, err := BuildSignalURL(tt.config)
			require.NoError(t, err)
			tt.check(gotURL)
		})
	}
}
