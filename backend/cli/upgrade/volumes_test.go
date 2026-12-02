package upgrade

import (
	"testing"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	"github.com/stretchr/testify/require"
)

func TestPreserveWindowsVolumeBinds(t *testing.T) {
	pipe := `\\.\pipe\docker_engine:\\.\pipe\docker_engine`
	mountPoints := []mobyContainer.MountPoint{
		{Type: mobyMount.TypeNamedPipe, Source: `\\.\pipe\docker_engine`, Destination: `\\.\pipe\docker_engine`},
		{Type: mobyMount.TypeVolume, Name: "arcane-agent-data", Destination: `c:\app\data`, RW: true},
	}

	t.Run("named volume bind is kept as is", func(t *testing.T) {
		binds, mounts, err := preserveWindowsVolumeBinds([]string{pipe, `arcane-agent-data:C:\app\data`}, nil, mountPoints)
		require.NoError(t, err)
		require.Equal(t, []string{pipe, `arcane-agent-data:C:\app\data`}, binds)
		require.Empty(t, mounts)
	})

	t.Run("forward-slash volume bind matches backslash destination", func(t *testing.T) {
		binds, mounts, err := preserveWindowsVolumeBinds([]string{pipe, "arcane-agent-data:C:/app/data/"}, nil, mountPoints)
		require.NoError(t, err)
		require.Equal(t, []string{pipe, "arcane-agent-data:C:/app/data/"}, binds)
		require.Empty(t, mounts)
	})

	t.Run("anonymous volume bind gets its name", func(t *testing.T) {
		binds, _, err := preserveWindowsVolumeBinds([]string{pipe, `C:\app\data`}, nil, mountPoints)
		require.NoError(t, err)
		require.Equal(t, []string{pipe, `arcane-agent-data:C:\app\data`}, binds)
	})

	t.Run("image-declared volume becomes a bind", func(t *testing.T) {
		binds, mounts, err := preserveWindowsVolumeBinds([]string{pipe}, nil, mountPoints)
		require.NoError(t, err)
		require.Equal(t, []string{pipe, `arcane-agent-data:c:\app\data`}, binds)
		require.Empty(t, mounts)
	})

	t.Run("read-only image-declared volume keeps ro option", func(t *testing.T) {
		roMounts := []mobyContainer.MountPoint{
			{Type: mobyMount.TypeVolume, Name: "arcane-ro", Destination: `c:\app\ro`, RW: false},
		}
		binds, mounts, err := preserveWindowsVolumeBinds([]string{pipe}, nil, roMounts)
		require.NoError(t, err)
		require.Equal(t, []string{pipe, `arcane-ro:c:\app\ro:ro`}, binds)
		require.Empty(t, mounts)
	})

	t.Run("volume given through mounts keeps its mount", func(t *testing.T) {
		in := []mobyMount.Mount{{Type: mobyMount.TypeVolume, Source: "old", Target: `C:\app\data`}}
		binds, mounts, err := preserveWindowsVolumeBinds([]string{pipe}, in, mountPoints)
		require.NoError(t, err)
		require.Equal(t, []string{pipe}, binds)
		require.Equal(t, "arcane-agent-data", mounts[0].Source)
		require.Equal(t, "old", in[0].Source)
	})

	t.Run("volume without name fails", func(t *testing.T) {
		_, _, err := preserveWindowsVolumeBinds(nil, nil, []mobyContainer.MountPoint{
			{Type: mobyMount.TypeVolume, Destination: `C:\app\data`, RW: true},
		})
		require.Error(t, err)
	})
}

func TestSplitWindowsBind(t *testing.T) {
	require.Equal(t, []string{"vol", `C:\app\data`, "ro"}, splitWindowsBind(`vol:C:\app\data:ro`))
	require.Equal(t, []string{"vol", "C:/app/data", "ro"}, splitWindowsBind("vol:C:/app/data:ro"))
	require.Equal(t, []string{`D:\host`, `C:\app\data`}, splitWindowsBind(`D:\host:C:\app\data`))
	require.Equal(t, []string{"D:/host", "C:/app/data"}, splitWindowsBind("D:/host:C:/app/data"))
	require.Equal(t, []string{`C:\app\data`}, splitWindowsBind(`C:\app\data`))
}
