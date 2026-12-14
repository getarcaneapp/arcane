package projects

import (
	"reflect"
	"testing"

	"github.com/docker/cli/cli/command"
	clitypes "github.com/docker/cli/cli/config/types"
	"github.com/docker/cli/cli/flags"
	"github.com/go-openapi/testify/v2/require"

	mobyRegistry "github.com/moby/moby/api/types/registry"
	mobyClient "github.com/moby/moby/client"
)

func TestWrapDockerCLIWithInspectCompatibility(t *testing.T) {
	t.Setenv("DOCKER_HOST", "tcp://example.com:2375")

	apiClient, err := mobyClient.New(mobyClient.WithHost("tcp://example.com:2375"))
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = apiClient.Close()
	})

	baseCLI, err := command.NewDockerCli(command.WithAPIClient(apiClient))
	require.NoError(t, err)
	require.NoError(t, baseCLI.Initialize(flags.NewClientOptions()))

	wrapped := wrapDockerCLIWithInspectCompatibility(baseCLI)
	require.NotNil(t, wrapped)
	require.NotSame(t, baseCLI, wrapped)
	require.NotEqual(t, reflect.TypeFor[*mobyClient.Client](), reflect.TypeOf(wrapped.Client()))
}

func TestPlainComposeClientCachedPerDockerHost(t *testing.T) {
	first, err := plainComposeClient("tcp://first.example.com:2375")
	require.NoError(t, err)

	again, err := plainComposeClient("tcp://first.example.com:2375")
	require.NoError(t, err)
	require.Same(t, first, again)

	other, err := plainComposeClient("tcp://second.example.com:2375")
	require.NoError(t, err)
	require.NotSame(t, first, other)

	// No configured host: the environment-resolved client is shared too.
	defaultHost, err := plainComposeClient("")
	require.NoError(t, err)
	defaultAgain, err := plainComposeClient("")
	require.NoError(t, err)
	require.Same(t, defaultHost, defaultAgain)
}

func TestBuildComposeAuthConfigs(t *testing.T) {
	authConfigs := buildComposeAuthConfigs(map[string]mobyRegistry.AuthConfig{
		"docker.io": {
			Username:      "docker-user",
			Password:      "docker-token",
			ServerAddress: "https://index.docker.io/v1/",
		},
		"registry.gitlab.com": {
			Username:      "gitlab-user",
			Password:      "gitlab-token",
			ServerAddress: "registry.gitlab.com",
		},
	})

	require.Equal(t, map[string]clitypes.AuthConfig{
		"https://index.docker.io/v1/": {
			Username:      "docker-user",
			Password:      "docker-token",
			ServerAddress: "https://index.docker.io/v1/",
		},
		"registry.gitlab.com": {
			Username:      "gitlab-user",
			Password:      "gitlab-token",
			ServerAddress: "registry.gitlab.com",
		},
	}, authConfigs)
}
