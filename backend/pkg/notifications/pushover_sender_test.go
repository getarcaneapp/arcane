package notifications

import (
	"net/url"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestBuildPushoverURL(t *testing.T) {
	tests := []struct {
		check   func(*url.URL)
		name    string
		wantURL string
		wantErr string
		config  PushoverConfig
	}{
		{
			name: "basic config",
			config: PushoverConfig{
				Token: "token123",
				User:  "userKey",
			},
			wantURL: "pushover://:token123@userKey",
		},
		{
			name: "config with devices priority and title",
			config: PushoverConfig{
				Token:    "token123",
				User:     "userKey",
				Devices:  []string{"device1", "device2"},
				Priority: 1,
				Title:    "Container Update",
			},
			check: func(u *url.URL) {
				password, ok := u.User.Password()
				require.True(t, ok)
				assert.Equal(t, "token123", password)
				assert.Equal(t, "userKey", u.Host)

				q := u.Query()
				assert.Equal(t, "device1,device2", q.Get("devices"))
				assert.Equal(t, "1", q.Get("priority"))
				assert.Equal(t, "Container Update", q.Get("title"))
			},
		},
		{
			name: "missing token",
			config: PushoverConfig{
				User: "userKey",
			},
			wantErr: "pushover token is required",
		},
		{
			name: "missing user",
			config: PushoverConfig{
				Token: "token123",
			},
			wantErr: "pushover user key is required",
		},
		{
			name: "invalid priority",
			config: PushoverConfig{
				Token:    "token123",
				User:     "userKey",
				Priority: 3,
			},
			wantErr: "pushover priority must be between -2 and 2",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotURL, err := BuildPushoverURL(tt.config)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}

			require.NoError(t, err)
			if tt.wantURL != "" {
				assert.Equal(t, tt.wantURL, gotURL)
			}
			if tt.check != nil {
				parsed, parseErr := url.Parse(gotURL)
				require.NoError(t, parseErr)
				tt.check(parsed)
			}
		})
	}
}
