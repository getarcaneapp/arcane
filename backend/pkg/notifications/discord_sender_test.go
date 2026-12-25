package notifications

import (
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestBuildDiscordURL(t *testing.T) {
	tests := []struct {
		check  func(string) bool
		config DiscordConfig
		name   string
	}{
		{
			name: "basic webhook configuration",
			config: DiscordConfig{
				WebhookID: "123456789012345678",
				Token:     "abcdefghijklmnopqrstuvwxyz0123456789",
			},
			check: func(url string) bool {
				return assert.Contains(t, url, "discord://") &&
					assert.Contains(t, url, "abcdefghijklmnopqrstuvwxyz0123456789") &&
					assert.Contains(t, url, "@123456789012345678") &&
					assert.Contains(t, url, "splitlines=no") &&
					assert.NotContains(t, url, "color")
			},
		},
		{
			name: "webhook with username and avatar",
			config: DiscordConfig{
				WebhookID: "123456789012345678",
				Token:     "abcdeftoken",
				Username:  "Custom Bot",
				AvatarURL: "https://cdn.example.com/bot.jpg",
			},
			check: func(url string) bool {
				return assert.Contains(t, url, "avatar=https%3A%2F%2Fcdn.example.com%2Fbot.jpg") &&
					assert.Contains(t, url, "username=Custom+Bot")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotURL, err := BuildDiscordURL(tt.config)
			require.NoError(t, err)
			tt.check(gotURL)
		})
	}
}
