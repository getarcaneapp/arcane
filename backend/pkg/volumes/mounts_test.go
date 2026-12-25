package volumes

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
)

func TestPreserveMountsWindows(t *testing.T) {
	pipe := `\\.\pipe\docker_engine:\\.\pipe\docker_engine`
	mountPoints := []mobyContainer.MountPoint{
		{Type: mobyMount.TypeNamedPipe, Source: `\\.\pipe\docker_engine`, Destination: `\\.\pipe\docker_engine`},
		{Type: mobyMount.TypeVolume, Name: "arcane-agent-data", Destination: `c:\app\data`, RW: true},
	}

	t.Run("named volume bind is kept as is", func(t *testing.T) {
		binds, mounts, err := PreserveMounts(t.Context(), PreserveMountsOptions{
			Platform:    "windows",
			Binds:       []string{pipe, `arcane-agent-data:C:\app\data`},
			MountPoints: mountPoints,
		})
		require.NoError(t, err)
		require.Equal(t, []string{pipe, `arcane-agent-data:C:\app\data`}, binds)
		require.Empty(t, mounts)
	})

	t.Run("forward-slash volume bind matches backslash destination", func(t *testing.T) {
		binds, mounts, err := PreserveMounts(t.Context(), PreserveMountsOptions{
			Platform:    "windows",
			Binds:       []string{pipe, "arcane-agent-data:C:/app/data/"},
			MountPoints: mountPoints,
		})
		require.NoError(t, err)
		require.Equal(t, []string{pipe, "arcane-agent-data:C:/app/data/"}, binds)
		require.Empty(t, mounts)
	})

	t.Run("anonymous volume bind gets its name", func(t *testing.T) {
		binds, _, err := PreserveMounts(t.Context(), PreserveMountsOptions{
			Platform:    "windows",
			Binds:       []string{pipe, `C:\app\data`},
			MountPoints: mountPoints,
		})
		require.NoError(t, err)
		require.Equal(t, []string{pipe, `arcane-agent-data:C:\app\data`}, binds)
	})

	t.Run("image-declared volume becomes a bind", func(t *testing.T) {
		binds, mounts, err := PreserveMounts(t.Context(), PreserveMountsOptions{
			Platform:    "windows",
			Binds:       []string{pipe},
			MountPoints: mountPoints,
		})
		require.NoError(t, err)
		require.Equal(t, []string{pipe, `arcane-agent-data:c:\app\data`}, binds)
		require.Empty(t, mounts)
	})

	t.Run("read-only image-declared volume keeps ro option", func(t *testing.T) {
		binds, mounts, err := PreserveMounts(t.Context(), PreserveMountsOptions{
			Platform: "windows",
			Binds:    []string{pipe},
			MountPoints: []mobyContainer.MountPoint{
				{Type: mobyMount.TypeVolume, Name: "arcane-ro", Destination: `c:\app\ro`, RW: false},
			},
		})
		require.NoError(t, err)
		require.Equal(t, []string{pipe, `arcane-ro:c:\app\ro:ro`}, binds)
		require.Empty(t, mounts)
	})

	t.Run("volume given through mounts keeps its mount", func(t *testing.T) {
		in := []mobyMount.Mount{{Type: mobyMount.TypeVolume, Source: "old", Target: `C:\app\data`}}
		binds, mounts, err := PreserveMounts(t.Context(), PreserveMountsOptions{
			Platform:    "windows",
			Binds:       []string{pipe},
			Mounts:      in,
			MountPoints: mountPoints,
		})
		require.NoError(t, err)
		require.Equal(t, []string{pipe}, binds)
		require.Equal(t, "arcane-agent-data", mounts[0].Source)
		require.Equal(t, "old", in[0].Source)
	})

	t.Run("volume without name fails", func(t *testing.T) {
		_, _, err := PreserveMounts(t.Context(), PreserveMountsOptions{
			Platform: "windows",
			MountPoints: []mobyContainer.MountPoint{
				{Type: mobyMount.TypeVolume, Destination: `C:\app\data`, RW: true},
			},
		})
		require.Error(t, err)
	})
}
