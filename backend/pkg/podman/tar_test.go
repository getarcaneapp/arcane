package podman

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/types/v3"
)

func TestBuildTarRejectsInvalidNames(t *testing.T) {
	tests := []struct {
		name  string
		files []types.QuadletFile
	}{
		{name: "empty", files: []types.QuadletFile{{Name: ""}}},
		{name: "parent", files: []types.QuadletFile{{Name: ".."}}},
		{name: "nested path", files: []types.QuadletFile{{Name: "../web.container"}}},
		{name: "absolute path", files: []types.QuadletFile{{Name: "/etc/web.container"}}},
		{name: "duplicate", files: []types.QuadletFile{{Name: "web.container"}, {Name: "web.container"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := buildTar(tt.files)
			require.ErrorIs(t, err, common.ErrBadRequest)
		})
	}
}
