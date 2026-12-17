package projects

import (
	"path/filepath"
	"testing"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/arcane/v3/pkg/selfcontainer"
)

func TestNewPathMapperForConfiguredDirectory(t *testing.T) {
	ctx := t.Context()

	t.Run("empty configuration uses default without Docker", func(t *testing.T) {
		defaultDir := filepath.Join(t.TempDir(), "projects")
		require.Nil(t, NewPathMapperForConfiguredDirectory(ctx, "", defaultDir, nil))
		require.DirExists(t, defaultDir)
	})

	t.Run("matching paths do not need a mapper", func(t *testing.T) {
		containerDir := t.TempDir()
		pathMapper := NewPathMapperForConfiguredDirectory(ctx, containerDir, containerDir, nil)
		require.Nil(t, pathMapper)
	})

	t.Run("explicit mapping is translated", func(t *testing.T) {
		containerDir := filepath.Join(t.TempDir(), "container")
		hostDir := "/host/path"
		pathMapper := NewPathMapperForConfiguredDirectory(ctx, containerDir+":"+hostDir, containerDir, nil)
		require.NotNil(t, pathMapper)

		source := filepath.Join(containerDir, "0", "stack", "compose.yaml")
		expected := filepath.Join(hostDir, "0", "stack", "compose.yaml")
		translated, _, err := pathMapper.ContainerToHost(source)
		require.NoError(t, err)
		require.Equal(t, filepath.ToSlash(expected), filepath.ToSlash(translated))
	})
}

func TestPathMapper_MatchingMount_NoTranslation(t *testing.T) {
	pm := NewPathMapper("/app/data/projects", "")
	result, _, err := pm.ContainerToHost("/app/data/projects/test/data")
	require.NoError(t, err)
	assert.Equal(t, "/app/data/projects/test/data", result)
}

func TestPathMapper_WindowsMount_Translation(t *testing.T) {
	pm := NewPathMapper("/app/data/projects", "D:/arcane/projects")
	result, _, err := pm.ContainerToHost("/app/data/projects/test/data")
	require.NoError(t, err)
	assert.Equal(t, "D:/arcane/projects/test/data", result)
}

func TestPathMapper_PathOutsidePrefix_NoTranslation(t *testing.T) {
	pm := NewPathMapper("/app/data/projects", "D:/arcane/projects")
	result, mapped, err := pm.ContainerToHost("/etc/hosts")
	require.NoError(t, err)
	assert.False(t, mapped)
	assert.Equal(t, "/etc/hosts", result)
}

func TestPathMapper_PathTraversalPrevention(t *testing.T) {
	pm := NewPathMapper("/app/data/projects", "/host/projects")
	result, _, err := pm.ContainerToHost("/app/data/projects/../../etc/passwd")
	require.NoError(t, err)
	assert.Equal(t, "/app/etc/passwd", result)
}

func TestPathMapper_DotDotPrefixedChildPath(t *testing.T) {
	pm := NewPathMapper("/app/data/projects", "/host/projects")

	result, mapped, err := pm.ContainerToHost("/app/data/projects/..data/app.conf")
	require.NoError(t, err)
	assert.True(t, mapped)
	assert.Equal(t, "/host/projects/..data/app.conf", result)

	result, mapped, err = pm.ContainerToHost("/app/data/projects/..hidden")
	require.NoError(t, err)
	assert.True(t, mapped)
	assert.Equal(t, "/host/projects/..hidden", result)

	// Parent traversal still stays unmapped.
	result, mapped, err = pm.ContainerToHost("/app/data")
	require.NoError(t, err)
	assert.False(t, mapped)
	assert.Equal(t, "/app/data", result)
}

func TestBindVolumeDevice_MountOptionTokens(t *testing.T) {
	tests := []struct {
		name       string
		driver     string
		opts       map[string]string
		wantDevice string
		wantOK     bool
	}{
		{
			name:       "plain bind",
			driver:     "local",
			opts:       map[string]string{"type": "none", "o": "bind", "device": "/srv/data"},
			wantDevice: "/srv/data",
			wantOK:     true,
		},
		{
			name:       "bind with extra options",
			driver:     "local",
			opts:       map[string]string{"type": "none", "o": "ro, bind", "device": "/srv/data"},
			wantDevice: "/srv/data",
			wantOK:     true,
		},
		{
			name:       "rbind option",
			driver:     "local",
			opts:       map[string]string{"type": "none", "o": "rbind,rprivate", "device": "/srv/data"},
			wantDevice: "/srv/data",
			wantOK:     true,
		},
		{
			name:       "nfs host containing bind substring",
			driver:     "local",
			opts:       map[string]string{"type": "nfs", "o": "addr=bind.internal,rw", "device": ":/exports/data"},
			wantDevice: "",
			wantOK:     false,
		},
		{
			name:       "cifs username containing bind substring",
			driver:     "local",
			opts:       map[string]string{"type": "cifs", "o": "username=bindsvc,vers=3.0", "device": "//files/share"},
			wantDevice: "",
			wantOK:     false,
		},
		{
			name:       "nobind option",
			driver:     "local",
			opts:       map[string]string{"type": "none", "o": "nobind", "device": "/srv/data"},
			wantDevice: "",
			wantOK:     false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			device, ok := BindVolumeDevice(tc.driver, tc.opts)
			assert.Equal(t, tc.wantOK, ok)
			assert.Equal(t, tc.wantDevice, device)
		})
	}
}

func TestPathMapper_FromMounts_NestedIndependentMount(t *testing.T) {
	// Reproduces the nested independent-mount bug: a project directory is bind-mounted
	// into Arcane's projects directory from an unrelated host path.
	pm := NewPathMapperFromMounts([]selfcontainer.HostMount{
		{Destination: "/app/data", Source: "/home/user/.arcane/data"},
		{Destination: "/app/data/projects/homeassistant", Source: "/home/user/homeassistant"},
	})
	require.True(t, pm.isNonMatching)

	// Independently-mounted project resolves to its own host path (longest-prefix wins).
	got, _, err := pm.ContainerToHost("/app/data/projects/homeassistant/service_postgresql/postgres_data")
	require.NoError(t, err)
	assert.Equal(t, "/home/user/homeassistant/service_postgresql/postgres_data", got)

	// A project without its own mount still re-bases under /app/data.
	got, _, err = pm.ContainerToHost("/app/data/projects/other/data")
	require.NoError(t, err)
	assert.Equal(t, "/home/user/.arcane/data/projects/other/data", got)
}

func TestPathMapper_FromMounts_NoMatchAndMatchingMounts(t *testing.T) {
	pm := NewPathMapperFromMounts([]selfcontainer.HostMount{
		{Destination: "/app/data", Source: "/host/data"},
	})

	// Path outside every mount is returned unchanged.
	got, mapped, err := pm.ContainerToHost("/etc/hosts")
	require.NoError(t, err)
	assert.False(t, mapped)
	assert.Equal(t, "/etc/hosts", got)

	// A table whose mounts all match (source == destination) needs no translation.
	matching := NewPathMapperFromMounts([]selfcontainer.HostMount{
		{Destination: "/var/run/docker.sock", Source: "/var/run/docker.sock"},
	})
	assert.False(t, matching.isNonMatching)
}

func TestPathMapper_TranslateVolumeSources(t *testing.T) {
	pm := NewPathMapper("/app/data/projects", "C:/User/arcane/projects")

	project := &composeTypes.Project{
		Services: composeTypes.Services{
			"app": {
				Name: "app",
				Volumes: []composeTypes.ServiceVolumeConfig{
					{
						Type:   composeTypes.VolumeTypeBind,
						Source: "/app/data/projects/myproj/data",
						Target: "/data",
					},
					{
						Type:   composeTypes.VolumeTypeVolume,
						Source: "named-vol",
						Target: "/vol",
					},
				},
			},
		},
		Secrets: composeTypes.Secrets{
			"my-secret": {
				File: "/app/data/projects/myproj/secret.txt",
			},
		},
		Configs: composeTypes.Configs{
			"my-config": {
				File: "/app/data/projects/myproj/config.yaml",
			},
		},
	}

	err := pm.TranslateVolumeSources(project, true)
	require.NoError(t, err)

	assert.Equal(t, "C:/User/arcane/projects/myproj/data", project.Services["app"].Volumes[0].Source)
	assert.Equal(t, "named-vol", project.Services["app"].Volumes[1].Source)
	assert.Equal(t, "C:/User/arcane/projects/myproj/secret.txt", project.Secrets["my-secret"].File)
	assert.Equal(t, "C:/User/arcane/projects/myproj/config.yaml", project.Configs["my-config"].File)
}

func TestPathMapper_TranslateVolumeSourcesKeepsArcaneReadFiles(t *testing.T) {
	pm := NewPathMapper("/app/data/swarm/sources", "/host/swarm/sources")
	project := &composeTypes.Project{
		Services: composeTypes.Services{
			"app": {
				Name: "app",
				Volumes: []composeTypes.ServiceVolumeConfig{{
					Type:   composeTypes.VolumeTypeBind,
					Source: "/app/data/swarm/sources/0/stack/data",
					Target: "/data",
				}},
			},
		},
		Secrets: composeTypes.Secrets{
			"secret": {File: "/app/data/swarm/sources/0/stack/secret.txt"},
		},
		Configs: composeTypes.Configs{
			"config": {File: "/app/data/swarm/sources/0/stack/config.yaml"},
		},
	}

	require.NoError(t, pm.TranslateVolumeSources(project, false))
	assert.Equal(t, "/host/swarm/sources/0/stack/data", project.Services["app"].Volumes[0].Source)
	assert.Equal(t, "/app/data/swarm/sources/0/stack/secret.txt", project.Secrets["secret"].File)
	assert.Equal(t, "/app/data/swarm/sources/0/stack/config.yaml", project.Configs["config"].File)
}

func TestPathMapper_TranslateVolumeSourcesDriverOptsDevice(t *testing.T) {
	pm := NewPathMapper("/app/data/projects", "/host/arcane-data/projects")
	project := &composeTypes.Project{
		Volumes: composeTypes.Volumes{
			"bind-backed": {
				Driver:     "local",
				DriverOpts: composeTypes.Options{"type": "none", "o": "bind", "device": "/app/data/projects/myproj/data"},
			},
			"nfs-backed": {
				Driver:     "local",
				DriverOpts: composeTypes.Options{"type": "nfs", "o": "addr=10.0.0.1,rw", "device": ":/exported/path"},
			},
			// compose-go only absolutizes a device when `o` is exactly "bind", so this
			// one stays relative and must be left alone rather than failing the load.
			"unresolved-bind": {
				Driver:     "local",
				DriverOpts: composeTypes.Options{"type": "none", "o": "bind,ro", "device": "data"},
			},
			"plain": {},
		},
	}

	require.NoError(t, pm.TranslateVolumeSources(project, true))
	assert.Equal(t, "/host/arcane-data/projects/myproj/data", project.Volumes["bind-backed"].DriverOpts["device"])
	assert.Equal(t, ":/exported/path", project.Volumes["nfs-backed"].DriverOpts["device"])
	assert.Equal(t, "data", project.Volumes["unresolved-bind"].DriverOpts["device"])
}

func TestRemapEscapedRelativeSources_MountTableTakesPrecedence(t *testing.T) {
	pm := NewPathMapperFromMounts([]selfcontainer.HostMount{
		{Destination: "/app/data", Source: "/docker/112/arcane/arcane-data"},
		{Destination: "/app/data/projects/goclaw/media", Source: "/mnt/media"},
	})
	require.True(t, pm.isNonMatching)

	containerWorkingDir := "/app/data/projects/goclaw"
	project := &composeTypes.Project{
		Services: composeTypes.Services{
			"goclaw": {
				Name: "goclaw",
				Volumes: []composeTypes.ServiceVolumeConfig{
					{Type: composeTypes.VolumeTypeBind, Source: "/app/data/projects/goclaw/media", Target: "/media"},
					{Type: composeTypes.VolumeTypeBind, Source: "/goclaw/data", Target: "/app/data"},
				},
			},
		},
	}
	rawSources := map[string]string{
		("volume:" + "goclaw" + "\x00" + filepath.Clean("/media")):    "./media",
		("volume:" + "goclaw" + "\x00" + filepath.Clean("/app/data")): "../../../../goclaw/data",
	}

	require.NoError(t, pm.TranslateVolumeSources(project, true))
	RemapEscapedRelativeSources(t.Context(), pm, project, containerWorkingDir, rawSources, true)

	volumes := project.Services["goclaw"].Volumes
	assert.Equal(t, "/mnt/media", volumes[0].Source, "nested independent mount must win over the host project directory")
	assert.Equal(t, "/docker/112/goclaw/data", volumes[1].Source)
}
