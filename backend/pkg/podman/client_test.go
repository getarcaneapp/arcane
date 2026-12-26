package podman

import (
	"testing"

	"github.com/go-openapi/testify/v2/assert"

	"getarcane.dev/types/v3"
)

func TestDetectFeatures(t *testing.T) {
	tests := []struct {
		name             string
		version          string
		want             Features
		systemdAvailable bool
	}{
		{
			name:             "podman 4 with systemd",
			version:          "4.9.4",
			systemdAvailable: true,
			want:             Features{AutoUpdateMode: types.PodmanAutoUpdateModeSystemd},
		},
		{
			name:    "podman 5.7 without systemd",
			version: "5.7.1",
			want: Features{
				CacheMountPruneSupported: true,
				AutoUpdateMode:           types.PodmanAutoUpdateModeUnavailable,
			},
		},
		{
			name:             "podman 5.8",
			version:          "5.8.0",
			systemdAvailable: true,
			want: Features{
				CacheMountPruneSupported: true,
				QuadletsSupported:        true,
				AutoUpdateMode:           types.PodmanAutoUpdateModeSystemd,
			},
		},
		{
			name:    "podman 6.1 with v prefix",
			version: "v6.1.2",
			want: Features{
				CacheMountPruneSupported: true,
				QuadletsSupported:        true,
				QuadletAppsSupported:     true,
				AutoUpdateMode:           types.PodmanAutoUpdateModeUnavailable,
			},
		},
		{
			name:    "podman 6.2 uses rest",
			version: "6.2.0",
			want: Features{
				CacheMountPruneSupported: true,
				QuadletsSupported:        true,
				QuadletAppsSupported:     true,
				AutoUpdateMode:           types.PodmanAutoUpdateModeREST,
			},
		},
		{
			name:             "invalid version",
			version:          "unknown",
			systemdAvailable: true,
			want:             Features{AutoUpdateMode: types.PodmanAutoUpdateModeSystemd},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, DetectFeatures(tt.version, tt.systemdAvailable))
		})
	}
}
