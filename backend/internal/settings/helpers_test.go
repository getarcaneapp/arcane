package settings

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"
)

func TestProjectsDirectoryContainerPaths(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr string
		want    []string
	}{
		{
			name:  "absolute and mapped entries",
			value: `[{"path":"/srv/compose/","enabled":true},{"path":"/opt/stacks:/host/stacks","enabled":false}]`,
			want:  []string{"/srv/compose", "/opt/stacks"},
		},
		{name: "invalid json", value: `{"path":"/srv"}`, wantErr: "JSON array"},
		{name: "relative path", value: `[{"path":"compose","enabled":true}]`, wantErr: "absolute"},
		{name: "duplicate after cleaning", value: `[{"path":"/srv/a","enabled":true},{"path":"/srv/a/","enabled":false}]`, wantErr: "more than once"},
		{name: "nested entries", value: `[{"path":"/srv","enabled":true},{"path":"/srv/a","enabled":true}]`, wantErr: "overlap"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := projectsDirectoryContainerPaths(tt.value)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}
