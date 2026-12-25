package notifications

import (
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestBuildNtfyURL(t *testing.T) {
	tests := []struct {
		check  func(string) bool
		name   string
		config NtfyConfig
	}{
		{
			name: "basic config with default host",
			config: NtfyConfig{
				Topic:    "test-topic",
				Cache:    true,
				Firebase: true,
			},
			check: func(url string) bool {
				return url == "ntfy://ntfy.sh/test-topic?cache=yes&firebase=yes&markdown=yes"
			},
		},
		{
			name: "config with title priority tags and app URL",
			config: NtfyConfig{
				Host:     "ntfy.sh",
				Topic:    "alerts",
				Title:    "Arcane Update",
				Priority: "high",
				Tags:     []string{"warning", "server"},
				AppURL:   `https://arcane.example.com/a,b;c?q="x"`,
				Cache:    true,
				Firebase: true,
			},
			check: func(url string) bool {
				return url == "ntfy://ntfy.sh/alerts?actions=view%2C+Open+Arcane%2C+%22https%3A%2F%2Farcane.example.com%2Fa%2Cb%3Bc%3Fq%3D%5C%22x%5C%22%22"+
					"&cache=yes&firebase=yes&markdown=yes&priority=high&tags=warning%2Cserver&title=Arcane+Update"
			},
		},
		{
			name: "config with all options",
			config: NtfyConfig{
				Host:                   "ntfy.example.com",
				Port:                   8080,
				Topic:                  "test",
				Username:               "user",
				Password:               "pass",
				Title:                  "Arcane Alert",
				Priority:               "max",
				Tags:                   []string{"urgent"},
				Icon:                   "https://example.com/icon.png",
				Cache:                  false,
				Firebase:               false,
				DisableTLSVerification: true,
			},
			check: func(url string) bool {
				return url == "ntfy://user:pass@ntfy.example.com:8080/test?cache=no&firebase=no&icon=htt"+
					"ps%3A%2F%2Fexample.com%2Ficon.png&markdown=yes&priority=max&skiptlsverify=yes&tags=urgent&title=Arcane+Alert"
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotURL, err := BuildNtfyURL(tt.config)
			require.NoError(t, err)
			assert.True(t, tt.check(gotURL), "URL mismatch: %s", gotURL)
		})
	}
}
