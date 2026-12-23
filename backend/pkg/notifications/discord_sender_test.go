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
			name: "webhook with custom username",
			config: DiscordConfig{
				WebhookID: "987654321098765432",
				Token:     "token123456789abcdefghij",
				Username:  "Arcane Bot",
			},
			check: func(url string) bool {
				return assert.Contains(t, url, "username=Arcane+Bot")
			},
		},
		{
			name: "webhook with avatar URL",
			config: DiscordConfig{
				WebhookID: "111222333444555666",
				Token:     "tokenXYZ",
				AvatarURL: "https://example.com/avatar.png",
			},
			check: func(url string) bool {
				return assert.Contains(t, url, "avatar=https%3A%2F%2Fexample.com%2Favatar.png")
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

func TestBuildDiscordURL_WebhookIdTokenSplit(t *testing.T) {
	tests := []struct {
		name      string
		webhookID string
		token     string
		wantID    bool
		wantToken bool
	}{
		{
			name:      "valid webhook ID and token",
			webhookID: "123456789012345678",
			token:     "abcdefghijklmnopqrstuvwxyz",
			wantID:    true,
			wantToken: true,
		},
		{
			name:      "numeric webhook ID",
			webhookID: "999888777666555444",
			token:     "token-with-dashes",
			wantID:    true,
			wantToken: true,
		},
		{
			name:      "long alphanumeric token",
			webhookID: "123456789012345678",
			token:     "aB3dE5gH7jK9mN1pQ4sT6vX8zZ0cF2hJ5",
			wantID:    true,
			wantToken: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := DiscordConfig{
				WebhookID: tt.webhookID,
				Token:     tt.token,
			}

			gotURL, err := BuildDiscordURL(config)
			require.NoError(t, err)

			if tt.wantID {
				assert.Contains(t, gotURL, tt.webhookID)
			}
			if tt.wantToken {
				assert.Contains(t, gotURL, tt.token)
			}

			// Verify format: discord://token@webhookID
			assert.Contains(t, gotURL, "discord://")
			assert.Contains(t, gotURL, "@"+tt.webhookID)
		})
	}
}

func TestBuildDiscordURL_OptionalFields(t *testing.T) {
	tests := []struct {
		name         string
		config       DiscordConfig
		wantUsername bool
		wantAvatar   bool
	}{
		{
			name: "no optional fields",
			config: DiscordConfig{
				WebhookID: "123456789012345678",
				Token:     "token123",
			},
			wantUsername: false,
			wantAvatar:   false,
		},
		{
			name: "only username",
			config: DiscordConfig{
				WebhookID: "123456789012345678",
				Token:     "token123",
				Username:  "Bot Name",
			},
			wantUsername: true,
			wantAvatar:   false,
		},
		{
			name: "only avatar",
			config: DiscordConfig{
				WebhookID: "123456789012345678",
				Token:     "token123",
				AvatarURL: "https://example.com/avatar.png",
			},
			wantUsername: false,
			wantAvatar:   true,
		},
		{
			name: "both username and avatar",
			config: DiscordConfig{
				WebhookID: "123456789012345678",
				Token:     "token123",
				Username:  "My Bot",
				AvatarURL: "https://example.com/bot.png",
			},
			wantUsername: true,
			wantAvatar:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotURL, err := BuildDiscordURL(tt.config)
			require.NoError(t, err)

			if tt.wantUsername {
				assert.Contains(t, gotURL, "username=")
			} else {
				assert.NotContains(t, gotURL, "username=")
			}

			if tt.wantAvatar {
				assert.Contains(t, gotURL, "avatar=")
			} else {
				assert.NotContains(t, gotURL, "avatar=")
			}
		})
	}
}

func TestBuildDiscordURL_URLEncoding(t *testing.T) {
	config := DiscordConfig{
		WebhookID: "123456789012345678",
		Token:     "token123",
		Username:  "Bot with spaces & special chars!",
		AvatarURL: "https://example.com/path/to/avatar.png?size=256",
	}

	gotURL, err := BuildDiscordURL(config)
	require.NoError(t, err)

	assert.Contains(t, gotURL, "username=Bot+with+spaces")
	assert.Contains(t, gotURL, "avatar=https%3A%2F%2F")
}
