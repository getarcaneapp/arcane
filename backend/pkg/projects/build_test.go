package projects

import (
	"testing"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/types/v3"
)

func TestResolveBuildContext_AllowsRemoteGitContext(t *testing.T) {
	svc := composeTypes.ServiceConfig{
		Build: &composeTypes.BuildConfig{
			Context: "https://github.com/getarcaneapp/arcane.git#main:docker/app",
		},
	}

	contextDir, err := ResolveBuildContext("/projects/demo", svc, "web")
	require.NoError(t, err)
	assert.Equal(t, "https://github.com/getarcaneapp/arcane.git#main:docker/app", contextDir)
}

func TestResolveBuildContext_AllowsRemoteGitContextWithoutGitSuffix(t *testing.T) {
	svc := composeTypes.ServiceConfig{
		Build: &composeTypes.BuildConfig{
			Context: "https://git.sr.ht/~jordanreger/nws-alerts#main:docker/app",
		},
	}

	contextDir, err := ResolveBuildContext("/projects/demo", svc, "web")
	require.NoError(t, err)
	assert.Equal(t, "https://git.sr.ht/~jordanreger/nws-alerts#main:docker/app", contextDir)
}

func TestBuildPlatformsFromCompose(t *testing.T) {
	t.Run("uses service platform when build platforms missing", func(t *testing.T) {
		svc := composeTypes.ServiceConfig{
			Platform: "linux/amd64",
			Build: &composeTypes.BuildConfig{
				Context: ".",
			},
		}

		platforms := BuildPlatformsFromCompose(svc)
		assert.Equal(t, []string{"linux/amd64"}, platforms)
	})

	t.Run("keeps explicit build platforms", func(t *testing.T) {
		svc := composeTypes.ServiceConfig{
			Platform: "linux/amd64",
			Build: &composeTypes.BuildConfig{
				Context:   ".",
				Platforms: []string{"linux/arm64"},
			},
		}

		platforms := BuildPlatformsFromCompose(svc)
		assert.Equal(t, []string{"linux/arm64"}, platforms)
	})
}

func TestPrepareServiceBuildRequest_MapsComposeFields(t *testing.T) {
	proj := &composeTypes.Project{WorkingDir: "/tmp/project", Name: "demo"}

	serviceCfg := composeTypes.ServiceConfig{
		Name:     "web",
		Image:    "example/web:latest",
		Platform: "linux/amd64",
		Build: &composeTypes.BuildConfig{
			Context:    ".",
			Dockerfile: "Dockerfile.custom",
			Target:     "prod",
			Args: composeTypes.MappingWithEquals{
				"FOO": new("bar"),
			},
			Tags:      []string{"example/web:sha", "example/web:latest"},
			CacheFrom: []string{"example/cache:latest"},
			CacheTo:   []string{"type=local,dest=/tmp/cache"},
			NoCache:   true,
			Pull:      true,
			Network:   "host",
			Isolation: "default",
			ShmSize:   composeTypes.UnitBytes(64 * 1024 * 1024),
			Ulimits: map[string]*composeTypes.UlimitsConfig{
				"nofile": {Soft: 1024, Hard: 2048},
			},
			Entitlements: []string{"network.host"},
			Privileged:   true,
			ExtraHosts: composeTypes.HostsList{
				"registry.local": {"10.0.0.5"},
			},
			Labels: composeTypes.Labels{
				"com.example.team": "platform",
			},
		},
	}

	req, _, _, err := PrepareServiceBuildRequest(
		"project-id",
		proj,
		"web",
		serviceCfg,
		types.ProjectBuildOptions{}, "",
	)
	require.NoError(t, err)

	assert.Equal(t, "/tmp/project", req.ContextDir)
	assert.Equal(t, "Dockerfile.custom", req.Dockerfile)
	assert.Equal(t, "prod", req.Target)
	assert.Equal(t, map[string]string{"FOO": "bar"}, req.BuildArgs)
	assert.Equal(t, []string{"example/web:latest", "example/web:sha"}, req.Tags)
	assert.Equal(t, []string{"linux/amd64"}, req.Platforms)
	assert.Equal(t, []string{"example/cache:latest"}, req.CacheFrom)
	assert.Equal(t, []string{"type=local,dest=/tmp/cache"}, req.CacheTo)
	assert.True(t, req.NoCache)
	assert.True(t, req.Pull)
	assert.Equal(t, "host", req.Network)
	assert.Equal(t, "default", req.Isolation)
	assert.Equal(t, int64(64*1024*1024), req.ShmSize)
	assert.Equal(t, map[string]string{"nofile": "1024:2048"}, req.Ulimits)
	assert.Equal(t, []string{"network.host"}, req.Entitlements)
	assert.True(t, req.Privileged)
	assert.Equal(t, map[string]string{"com.example.team": "platform"}, req.Labels)
	require.Len(t, req.ExtraHosts, 1)
	assert.Contains(t, req.ExtraHosts[0], "registry.local")
	assert.Contains(t, req.ExtraHosts[0], "10.0.0.5")
}

func TestPrepareServiceBuildRequest_KeepsContainerPaths(t *testing.T) {
	proj := &composeTypes.Project{WorkingDir: "/app/data/projects/demo", Name: "demo"}

	serviceCfg := composeTypes.ServiceConfig{
		Name:  "web",
		Image: "example/web:latest",
		Build: &composeTypes.BuildConfig{
			Context:    ".",
			Dockerfile: "/app/data/projects/demo/Dockerfile.custom",
		},
	}

	req, _, _, err := PrepareServiceBuildRequest(
		"project-id",
		proj,
		"web",
		serviceCfg,
		types.ProjectBuildOptions{}, "",
	)
	require.NoError(t, err)

	assert.Equal(t, "/app/data/projects/demo", req.ContextDir)
	assert.Equal(t, "/app/data/projects/demo/Dockerfile.custom", req.Dockerfile)
}

func TestPrepareServiceBuildRequest_BuildDotKeepsContainerPath(t *testing.T) {
	proj := &composeTypes.Project{WorkingDir: "/app/data/projects/caddy", Name: "caddy"}

	serviceCfg := composeTypes.ServiceConfig{
		Name:  "caddy",
		Image: "caddy",
		Build: &composeTypes.BuildConfig{
			Context: ".",
		},
	}

	req, _, _, err := PrepareServiceBuildRequest(
		"project-id",
		proj,
		"caddy",
		serviceCfg,
		types.ProjectBuildOptions{}, "",
	)
	require.NoError(t, err)

	assert.Equal(t, "/app/data/projects/caddy", req.ContextDir)
	assert.Equal(t, "Dockerfile", req.Dockerfile)
}

func TestPrepareServiceBuildRequest_UsesInlineDockerfile(t *testing.T) {
	proj := &composeTypes.Project{WorkingDir: "/tmp/project", Name: "demo"}

	serviceCfg := composeTypes.ServiceConfig{
		Name:  "web",
		Image: "example/web:latest",
		Build: &composeTypes.BuildConfig{
			Context:          ".",
			DockerfileInline: "FROM alpine:3.20\nRUN echo inline\n",
		},
	}

	req, _, _, err := PrepareServiceBuildRequest(
		"project-id",
		proj,
		"web",
		serviceCfg,
		types.ProjectBuildOptions{}, "",
	)
	require.NoError(t, err)

	assert.Equal(t, "/tmp/project", req.ContextDir)
	assert.Empty(t, req.Dockerfile)
	assert.Equal(t, "FROM alpine:3.20\nRUN echo inline\n", req.DockerfileInline)
}

func TestPrepareServiceBuildRequest_GeneratedImageProviderGuardrails(t *testing.T) {
	proj := &composeTypes.Project{WorkingDir: "/tmp/project", Name: "demo"}

	serviceCfg := composeTypes.ServiceConfig{
		Name: "web",
		Build: &composeTypes.BuildConfig{
			Context: ".",
		},
	}

	_, _, _, err := PrepareServiceBuildRequest(
		"project-id",
		proj,
		"web",
		serviceCfg,
		types.ProjectBuildOptions{Provider: "depot"}, "",
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "must define an image when using depot")

	_, _, _, err = PrepareServiceBuildRequest(
		"project-id",
		proj,
		"web",
		serviceCfg,
		types.ProjectBuildOptions{Provider: "local", Push: new(true)}, "",
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "must define an image when push is enabled")
}
