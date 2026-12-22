package volumes

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyClient "github.com/moby/moby/client"

	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/types/v3"
)

func testPullImage(dockerClient *mobyClient.Client) PullImage {
	return func(ctx context.Context, image string, progress io.Writer, _ types.Actor, _ []types.ContainerRegistryCredential) error {
		return errors.Join(imageref.Pull(ctx, dockerClient, image, mobyClient.ImagePullOptions{}, progress))
	}
}

func TestResolveHelperImage_UsesLocalToolsImage(t *testing.T) {
	var pullCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, map[string]any{"Id": "tools-image"})) {
				return
			}
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/images/create"):
			pullCalls.Add(1)
			assert.Equal(t, "0.11.0", r.URL.Query().Get("tag"))
			_, err := w.Write([]byte(`{"status":"pulled"}`))
			if !assert.NoError(t, err) {
				return
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	dockerClient := newTestDockerClient(t, server)
	image, err := ResolveHelperImage(t.Context(), dockerClient, ToolsImage{}, testPullImage(dockerClient))

	require.NoError(t, err)
	require.Equal(t, ToolsImage{}.Reference(), image)
	require.Zero(t, pullCalls.Load())

	image, err = ResolveHelperImage(t.Context(), dockerClient, ToolsImage{Version: "0.11.0", AlwaysPull: true}, testPullImage(dockerClient))
	require.NoError(t, err)
	require.Equal(t, "ghcr.io/getarcaneapp/tools:0.11.0", image)
	require.EqualValues(t, 1, pullCalls.Load())
}

func TestResolveHelperImage_PullsToolsImageWhenMissing(t *testing.T) {
	var pullCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			http.NotFound(w, r)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/images/create"):
			pullCalls.Add(1)
			if !assert.Equal(t, "ghcr.io/getarcaneapp/tools", r.URL.Query().Get("fromImage")) {
				return
			}
			if !assert.Equal(t, "latest", r.URL.Query().Get("tag")) {
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, err := w.Write([]byte("{\"status\":\"pulled\"}\n"))
			if !assert.NoError(t, err) {
				return
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	dockerClient := newTestDockerClient(t, server)
	image, err := ResolveHelperImage(t.Context(), dockerClient, ToolsImage{}, testPullImage(dockerClient))

	require.NoError(t, err)
	require.Equal(t, ToolsImage{}.Reference(), image)
	require.EqualValues(t, 1, pullCalls.Load())
}

func TestResolveHelperImage_FallsBackToArcaneRuntimeWhenToolsPullFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			http.NotFound(w, r)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/images/create"):
			http.Error(w, "pull failed", http.StatusInternalServerError)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{
				{ID: "arcane-container", Image: "arcane:local", State: mobyContainer.StateRunning},
			})) {
				return
			}
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/containers/arcane-container/") && strings.HasSuffix(r.URL.Path, "/json"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, mobyContainer.InspectResponse{
				ID: "arcane-container",
				Config: &mobyContainer.Config{
					Image: "arcane:local",
				},
			})) {
				return
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	dockerClient := newTestDockerClient(t, server)
	image, err := ResolveHelperImage(t.Context(), dockerClient, ToolsImage{}, testPullImage(dockerClient))

	require.NoError(t, err)
	require.Equal(t, "arcane:local", image)
}

func TestResolveHelperImage_ReturnsPullErrorWhenNoFallbackExists(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			http.NotFound(w, r)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/images/create"):
			http.Error(w, "pull failed", http.StatusInternalServerError)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{})) {
				return
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	dockerClient := newTestDockerClient(t, server)
	image, err := ResolveHelperImage(t.Context(), dockerClient, ToolsImage{}, testPullImage(dockerClient))

	require.Error(t, err)
	require.Empty(t, image)
	require.ErrorContains(t, err, "failed to resolve helper image")
	require.ErrorContains(t, err, "pull failed")
}

func TestIsHelperContainerUnlabeled(t *testing.T) {
	tests := []struct {
		name    string
		summary mobyContainer.Summary
		want    bool
	}{
		{
			name: "unlabeled helper signature matches",
			summary: mobyContainer.Summary{
				Labels: map[string]string{
					selfcontainer.InternalResourceLabel: "true",
				},
				Command: "sleep infinity",
				Mounts: []mobyContainer.MountPoint{
					{Destination: "/volume"},
				},
			},
			want: true,
		},
		{
			name: "internal trivy-like helper is not treated as an unlabeled volume helper",
			summary: mobyContainer.Summary{
				Labels: map[string]string{
					selfcontainer.InternalResourceLabel: "true",
				},
				Command: "trivy image --quiet alpine:latest",
				Mounts: []mobyContainer.MountPoint{
					{Destination: "/var/run/docker.sock"},
				},
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, IsHelperContainer(tt.summary))
		})
	}
}

func TestIsHelperContainerUsesExplicitHelperLabel(t *testing.T) {
	tests := []struct {
		name    string
		summary mobyContainer.Summary
		want    bool
	}{
		{
			name: "new helper label matches",
			summary: mobyContainer.Summary{
				Labels: map[string]string{
					selfcontainer.InternalResourceLabel: "true",
					ContainerLabel:                      "true",
				},
			},
			want: true,
		},
		{
			name: "generic internal volume mount does not match",
			summary: mobyContainer.Summary{
				Labels: map[string]string{
					selfcontainer.InternalResourceLabel: "true",
				},
				Mounts: []mobyContainer.MountPoint{
					{Destination: "/volume"},
				},
			},
			want: false,
		},
		{
			name: "unlabeled helper still matches",
			summary: mobyContainer.Summary{
				Labels: map[string]string{
					selfcontainer.InternalResourceLabel: "true",
				},
				Command: "sleep infinity",
				Mounts: []mobyContainer.MountPoint{
					{Destination: "/volume"},
				},
			},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, IsHelperContainer(tt.summary))
		})
	}
}
