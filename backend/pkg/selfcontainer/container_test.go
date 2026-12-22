package selfcontainer

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyNetwork "github.com/moby/moby/api/types/network"
	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/updater/labels"
)

func TestCurrentContainerInspectTarget(t *testing.T) {
	t.Run("prefers detected container id over hostname", func(t *testing.T) {
		target, err := CurrentContainerInspectTarget(
			func() (string, error) { return "0123456789ab", nil },
			func() (string, error) { return "rpi4", nil },
		)

		require.NoError(t, err)
		require.Equal(t, "0123456789ab", target)
	})

	t.Run("falls back to hostname when container id unavailable", func(t *testing.T) {
		target, err := CurrentContainerInspectTarget(
			func() (string, error) { return "", errors.New("no container id found") },
			func() (string, error) { return "rpi4", nil },
		)

		require.NoError(t, err)
		require.Equal(t, "rpi4", target)
	})

	t.Run("trims whitespace from detected container id", func(t *testing.T) {
		target, err := CurrentContainerInspectTarget(
			func() (string, error) { return "  0123456789ab  ", nil },
			func() (string, error) { return "rpi4", nil },
		)

		require.NoError(t, err)
		require.Equal(t, "0123456789ab", target)
	})

	t.Run("returns hostname error when fallback fails", func(t *testing.T) {
		target, err := CurrentContainerInspectTarget(
			func() (string, error) { return "", errors.New("no container id found") },
			func() (string, error) { return "", errors.New("hostname unavailable") },
		)

		require.Error(t, err)
		require.Contains(t, err.Error(), "hostname unavailable")
		require.Empty(t, target)
	})
}

func TestInspectCurrentArcaneContainer_FallsBackToLabelWhenHostnameIsSidecar(t *testing.T) {
	dockerClient := newTestDockerClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			_, _ = w.Write([]byte(`[{"Id":"arcane123","Names":["/arcane"],"State":"running","Labels":{"com.getarcaneapp.arcane":"true"}}]`))
		case strings.HasSuffix(r.URL.Path, "/containers/arcane123/json"):
			_, _ = w.Write([]byte("{\"Id\":\"arcane123\",\"Name\":\"/arcane\",\"State\":{\"Running\":true},\"HostConfig\":{\"NetworkMode\":\"container:s" +
				"idecar456\"},\"Config\":{\"Labels\":{\"com.getarcaneapp.arcane\":\"true\"}}}"))
		case strings.HasSuffix(r.URL.Path, "/json"):
			_, _ = w.Write([]byte(`{"Id":"sidecar456","Name":"/ts-arcane","State":{"Running":true},"Config":{"Labels":{}}}`))
		default:
			w.WriteHeader(http.StatusOK)
		}
	})

	got, err := InspectCurrentArcaneContainer(t.Context(), dockerClient)
	require.NoError(t, err)
	assert.Equal(t, "arcane123", got.ID)
}

func TestInspectCurrentArcaneContainer_KeepsUnlabeledHitOverUnrelatedLabeledInstance(t *testing.T) {
	dockerClient := newTestDockerClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			_, _ = w.Write([]byte(`[{"Id":"other789","Names":["/arcane-other"],"State":"running","Labels":{"com.getarcaneapp.arcane":"true"}}]`))
		case strings.HasSuffix(r.URL.Path, "/containers/other789/json"):
			_, _ = w.Write([]byte("{\"Id\":\"other789\",\"Name\":\"/arcane-other\",\"State\":{\"Running\":true},\"HostConfig\":{\"NetworkMode\":\"bridge" +
				"\"},\"Config\":{\"Labels\":{\"com.getarcaneapp.arcane\":\"true\"}}}"))
		case strings.HasSuffix(r.URL.Path, "/json"):
			_, _ = w.Write([]byte(`{"Id":"custom123","Name":"/arcane-custom","State":{"Running":true},"Config":{"Labels":{}}}`))
		default:
			w.WriteHeader(http.StatusOK)
		}
	})

	got, err := InspectCurrentArcaneContainer(t.Context(), dockerClient)
	require.NoError(t, err)
	assert.Equal(t, "custom123", got.ID)
}

func TestRunningInContainerSignals(t *testing.T) {
	const fullID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	noEnv := func(string) string { return "" }
	noPath := func(string) bool { return false }
	noID := func() (string, error) { return "", errors.New("no container ID found") }

	assert.False(t, runningInContainer(noEnv, noPath, noID))
	assert.True(t, runningInContainer(func(k string) string {
		if k == "ARCANE_IN_CONTAINER" {
			return "true"
		}
		return ""
	}, noPath, noID))
	assert.True(t, runningInContainer(noEnv, func(p string) bool { return p == "/.dockerenv" }, noID))
	assert.True(t, runningInContainer(noEnv, func(p string) bool { return p == "/run/.containerenv" }, noID))
	assert.True(t, runningInContainer(noEnv, noPath, func() (string, error) { return fullID, nil }))
}

func TestFindArcaneContainerIDByLabel_DistinguishesAgentAndManager(t *testing.T) {
	dockerClient := newTestDockerClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			filters := r.URL.Query().Get("filters")
			switch {
			case strings.Contains(filters, labels.LabelArcaneAgent+"=true"):
				_, _ = w.Write([]byte(`[{"Id":"agent123","Names":["/arcane-pod-agent"],"State":"running","Labels":{"com.getarcaneapp.arcane.agent":"true"}}]`))
			case strings.Contains(filters, labels.LabelArcane+"=true"):
				_, _ = w.Write([]byte(`[` +
					`{"Id":"upgraded-agent","Names":["/arcane-agent-upgraded"],"State":"running","Labels":{"com.getarcaneapp.arcane":"true","com.getarcaneapp.arcane.agent":"true"}},` +
					`{"Id":"manager456","Names":["/arcane"],"State":"running","Labels":{"com.getarcaneapp.arcane":"true"}}` +
					`]`))
			default:
				_, _ = w.Write([]byte(`[]`))
			}
		case strings.HasSuffix(r.URL.Path, "/containers/agent123/json"):
			_, _ = w.Write([]byte(`{"Id":"agent123","Name":"/arcane-pod-agent","State":{"Running":true},"Config":{"Labels":{"com.getarcaneapp.arcane.agent":"true"}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	t.Setenv("ARCANE_AGENT", "true")
	assert.Equal(t, "agent123", FindArcaneContainerIDByLabel(t.Context(), dockerClient))

	t.Setenv("ARCANE_AGENT", `"t"`)
	assert.Equal(t, "agent123", FindArcaneContainerIDByLabel(t.Context(), dockerClient))

	got, err := InspectCurrentArcaneContainer(t.Context(), dockerClient)
	require.NoError(t, err)
	assert.Equal(t, "agent123", got.ID)

	t.Setenv("ARCANE_AGENT", "false")
	assert.Equal(t, "manager456", FindArcaneContainerIDByLabel(t.Context(), dockerClient))
}

func TestAttachedNetworkMode(t *testing.T) {
	attached := map[string]*mobyNetwork.EndpointSettings{"arcane-proxy": {}, "frontend": {}}

	assert.Equal(t, mobyContainer.NetworkMode("frontend"), AttachedNetworkMode("frontend", attached))
	assert.Empty(t, AttachedNetworkMode("bridge", attached))
	assert.Empty(t, AttachedNetworkMode("default", attached))
	assert.Equal(t, mobyContainer.NetworkMode("container:vpn"), AttachedNetworkMode("container:vpn", attached))
	assert.Equal(t, mobyContainer.NetworkMode("bridge"), AttachedNetworkMode("bridge", nil))
}

func newTestDockerClient(t *testing.T, handler http.HandlerFunc) *mobyClient.Client {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	dockerClient, err := mobyClient.New(
		mobyClient.WithHost("tcp://"+strings.TrimPrefix(server.URL, "http://")),
		mobyClient.WithAPIVersion("1.41"),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = dockerClient.Close() })

	return dockerClient
}
