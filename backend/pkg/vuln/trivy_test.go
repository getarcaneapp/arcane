package vuln

import (
	"encoding/base64"
	"encoding/json/v2"
	"testing"

	"github.com/go-openapi/testify/v2/require"

	mobyRegistry "github.com/moby/moby/api/types/registry"
)

func TestBuildDockerConfigJSON(t *testing.T) {
	tests := []struct {
		auths     map[string]mobyRegistry.AuthConfig
		wantAuths map[string]string
		name      string
	}{
		{
			name: "skips blank credentials",
			auths: map[string]mobyRegistry.AuthConfig{
				"registry.example.com": {Username: "user", Password: "pass"},
				"blank-user.example":   {Username: "", Password: "pass"},
				"blank-pass.example":   {Username: "user", Password: ""},
				"   ":                  {Username: "user", Password: "pass"},
			},
			wantAuths: map[string]string{
				"registry.example.com": base64.StdEncoding.EncodeToString([]byte("user:pass")),
			},
		},
		{
			name: "two registries",
			auths: map[string]mobyRegistry.AuthConfig{
				"registry-a.example.com": {Username: "user-a", Password: "pass-a"},
				"registry-b.example.com": {Username: "user-b", Password: "pass-b"},
			},
			wantAuths: map[string]string{
				"registry-a.example.com": base64.StdEncoding.EncodeToString([]byte("user-a:pass-a")),
				"registry-b.example.com": base64.StdEncoding.EncodeToString([]byte("user-b:pass-b")),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := BuildDockerConfigJSON(tt.auths)
			require.NoError(t, err)
			if len(tt.wantAuths) == 0 {
				require.Nil(t, got)
				return
			}

			var parsed struct {
				Auths map[string]struct {
					Auth string `json:"auth"`
				} `json:"auths"`
			}
			require.NoError(t, json.Unmarshal(got, &parsed))
			require.Len(t, parsed.Auths, len(tt.wantAuths))
			for host, want := range tt.wantAuths {
				require.Equal(t, want, parsed.Auths[host].Auth)
			}
		})
	}
}
