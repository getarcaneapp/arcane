package projects

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/go-openapi/testify/v2/require"

	mobyClient "github.com/moby/moby/client"

	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/types/v3"
)

func TestDetachFromHTTPContext(t *testing.T) {
	t.Run("survives parent cancellation", func(t *testing.T) {
		parent, parentCancel := context.WithCancel(t.Context())
		detached, detachedCancel := detachFromHTTPContext(parent, defaultComposeTimeout)
		defer detachedCancel()

		parentCancel()

		require.NoError(t, detached.Err())

		deadline, ok := detached.Deadline()
		require.True(t, ok)
		require.False(t, deadline.IsZero())
	})

	t.Run("app lifecycle context cancels detached work on shutdown", func(t *testing.T) {
		appCtx, cancelApp := context.WithCancel(activity.WithAppLifecycleContext(t.Context()))
		detached, detachedCancel := detachFromHTTPContext(appCtx, defaultComposeTimeout)
		defer detachedCancel()

		cancelApp()

		require.ErrorIs(t, detached.Err(), context.Canceled)
	})
}

func TestComposeStopSkipsWhenNoServicesSpecified(t *testing.T) {
	t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:9")

	err := ComposeStop(t.Context(), types.ComposeTarget{Project: &composeTypes.Project{Name: "test"}})
	require.NoError(t, err)

	err = ComposeStop(t.Context(), types.ComposeTarget{
		Project:  &composeTypes.Project{Name: "test"},
		Services: []string{},
	})
	require.NoError(t, err)
}

func TestComposeUpOptions_RemoveOrphans(t *testing.T) {
	t.Run("removeOrphans is independent of forceRecreate", func(t *testing.T) {
		upOptions := composeUpOptions(types.ComposeUpOptions{RemoveOrphans: true, ForceRecreate: true}, 0, ComposeEnvOptions{})
		require.True(t, upOptions.Create.RemoveOrphans)
		require.Equal(t, api.RecreateForce, upOptions.Create.Recreate)

		upOptions = composeUpOptions(types.ComposeUpOptions{ForceRecreate: true}, 0, ComposeEnvOptions{})
		require.False(t, upOptions.Create.RemoveOrphans)
		require.Equal(t, api.RecreateForce, upOptions.Create.Recreate)
	})

	t.Run("COMPOSE_REMOVE_ORPHANS / COMPOSE_IGNORE_ORPHANS propagate", func(t *testing.T) {
		upOptions := composeUpOptions(types.ComposeUpOptions{}, 0, ComposeEnvOptions{RemoveOrphans: true, IgnoreOrphans: true})
		require.True(t, upOptions.Create.RemoveOrphans)
		require.True(t, upOptions.Create.IgnoreOrphans)
	})
}

func TestApplyPodmanKeepGroups(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/version"):
			_, _ = io.WriteString(w, `{"Platform":{"Name":"Podman Engine"},"ApiVersion":"1.41"}`)
		case strings.HasSuffix(r.URL.Path, "/info"):
			_, _ = io.WriteString(w, `{}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	apiClient, err := mobyClient.New(
		mobyClient.WithHost(server.URL),
		mobyClient.WithAPIVersion("1.41"),
		mobyClient.WithHTTPClient(server.Client()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = apiClient.Close() })

	project := &composeTypes.Project{Name: "demo", Services: composeTypes.Services{
		"app":   {Name: "app", GroupAdd: []string{"keep-groups"}, Annotations: composeTypes.Mapping{"keep": "me"}},
		"other": {Name: "other", GroupAdd: []string{"video"}},
	}}
	got, err := applyPodmanKeepGroups(t.Context(), apiClient, project)
	require.NoError(t, err)
	require.Empty(t, got.Services["app"].GroupAdd)
	require.Equal(t, composeTypes.Mapping{"keep": "me", "run.oci.keep_original_groups": "1"}, got.Services["app"].Annotations)
	require.Equal(t, []string{"video"}, got.Services["other"].GroupAdd)
	require.Equal(t, []string{"keep-groups"}, project.Services["app"].GroupAdd, "input project must not be mutated")
	require.Equal(t, composeTypes.Mapping{"keep": "me"}, project.Services["app"].Annotations, "input annotations must not be mutated")

	project.Services["other"] = composeTypes.ServiceConfig{Name: "other", GroupAdd: []string{"keep-groups", "video"}}
	_, err = applyPodmanKeepGroups(t.Context(), apiClient, project)
	require.ErrorContains(t, err, "not allowed with any other group_add entries")
}
