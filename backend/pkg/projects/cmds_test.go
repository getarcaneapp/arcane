package projects

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/go-openapi/testify/v2/require"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyNetwork "github.com/moby/moby/api/types/network"
	mobyClient "github.com/moby/moby/client"

	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/types/v3"
)

type (
	composeWaitService struct {
		api.Compose

		polls [][]api.ContainerSummary
	}

	// fakePodmanClient refuses to remove a container while another one requires it.
	fakePodmanClient struct {
		mobyClient.APIClient

		requires   map[string]string
		containers []mobyContainer.Summary
	}
)

func (f *fakePodmanClient) ContainerList(_ context.Context, options mobyClient.ContainerListOptions) (mobyClient.ContainerListResult, error) {
	return mobyClient.ContainerListResult{
		Items: slices.DeleteFunc(slices.Clone(f.containers), func(ctr mobyContainer.Summary) bool {
			for filter := range options.Filters["label"] {
				key, value, exact := strings.Cut(filter, "=")
				if got, ok := ctr.Labels[key]; !ok || (exact && got != value) {
					return true
				}
			}
			return false
		}),
	}, nil
}

func (f *fakePodmanClient) ContainerInspect(_ context.Context, id string, _ mobyClient.ContainerInspectOptions) (mobyClient.ContainerInspectResult, error) {
	ctr := f.containers[slices.IndexFunc(f.containers, func(ctr mobyContainer.Summary) bool { return ctr.ID == id })]
	return mobyClient.ContainerInspectResult{Container: mobyContainer.InspectResponse{
		ID:     ctr.ID,
		Name:   ctr.Names[0],
		Config: &mobyContainer.Config{Labels: ctr.Labels},
	}}, nil
}

func (f *fakePodmanClient) ContainerRename(_ context.Context, id string, options mobyClient.ContainerRenameOptions) (mobyClient.ContainerRenameResult, error) {
	f.containers[slices.IndexFunc(f.containers, func(ctr mobyContainer.Summary) bool { return ctr.ID == id })].Names = []string{"/" + options.NewName}
	return mobyClient.ContainerRenameResult{}, nil
}

func (f *fakePodmanClient) ContainerRemove(_ context.Context, id string, _ mobyClient.ContainerRemoveOptions) (mobyClient.ContainerRemoveResult, error) {
	for _, required := range f.requires {
		if required == id {
			return mobyClient.ContainerRemoveResult{}, errors.New("container has dependent containers which must be removed before it")
		}
	}
	delete(f.requires, id)
	f.containers = slices.DeleteFunc(f.containers, func(ctr mobyContainer.Summary) bool { return ctr.ID == id })
	return mobyClient.ContainerRemoveResult{}, nil
}

func (f *fakePodmanClient) ContainerCreate(_ context.Context, options mobyClient.ContainerCreateOptions) (mobyClient.ContainerCreateResult, error) {
	f.containers = append(f.containers, mobyContainer.Summary{ID: "new", Names: []string{"/" + options.Name}, Labels: options.Config.Labels})
	return mobyClient.ContainerCreateResult{ID: "new"}, nil
}

func (f *fakePodmanClient) NetworkList(context.Context, mobyClient.NetworkListOptions) (mobyClient.NetworkListResult, error) {
	return mobyClient.NetworkListResult{Items: []mobyNetwork.Summary{{Name: "demo-backend"}}}, nil
}

func TestPodmanComposeContainersAreManagedByCompose(t *testing.T) {
	const db, app, web, run, named = "db0000000000", "a00000000000", "eb0000000000", "run000000000", "named0000000"
	podmanCompose := func(id, service, name string) mobyContainer.Summary {
		return mobyContainer.Summary{
			ID:     id,
			Names:  []string{"/" + name},
			Labels: map[string]string{api.ProjectLabel: "demo", api.ServiceLabel: service, podmanComposeProjectLabel: "demo", podmanComposeConfigHashLabel: "hash"},
		}
	}
	podman := &fakePodmanClient{
		requires: map[string]string{app: db, web: app},
		containers: []mobyContainer.Summary{
			podmanCompose(db, "db", "db"), podmanCompose(app, "app", "demo_app_1"), podmanCompose(web, "web", "demo_web_1"),
			podmanCompose(run, "app", "demo_app_tmp42"), podmanCompose(named, "worker", "worker_replaced"), podmanCompose(named+"2", "job", "job_tmp42"),
			{ID: "compose", Names: []string{"/demo-compose-1"}, Labels: map[string]string{api.ProjectLabel: "demo", api.ConfigHashLabel: "hash", api.OneoffLabel: "False"}},
			{ID: "one-off", Names: []string{"/demo-run"}, Labels: map[string]string{api.ProjectLabel: "demo", api.ConfigHashLabel: "hash", api.OneoffLabel: "True"}},
			{ID: "by-hand", Names: []string{"/by-hand"}, Labels: map[string]string{api.ProjectLabel: "demo"}},
		},
	}
	client := &podmanComposeAPIClient{APIClient: podman}
	list := func(labels ...string) []string {
		result, err := client.ContainerList(t.Context(), mobyClient.ContainerListOptions{
			Filters: make(mobyClient.Filters).Add("label", api.ProjectLabel+"=demo").Add("label", labels...),
		})
		require.NoError(t, err)
		var ids []string
		for _, ctr := range result.Items {
			ids = append(ids, ctr.ID)
		}
		return ids
	}

	require.Equal(t, []string{db, app, web, run, named, named + "2", "compose", "one-off"}, list(api.ConfigHashLabel))
	require.Equal(t, []string{db, app, web, named, named + "2", "compose"}, list(api.ConfigHashLabel, api.OneoffLabel+"=False"))

	for _, step := range []struct {
		remove string
		left   []string
	}{
		{remove: db, left: []string{app, web, named, named + "2", "compose"}},
		{remove: app, left: []string{web, named, named + "2", "compose"}},
		{remove: web, left: []string{named, named + "2", "compose"}},
	} {
		_, err := client.ContainerRemove(t.Context(), step.remove, mobyClient.ContainerRemoveOptions{Force: true})
		require.NoError(t, err)
		require.Equal(t, step.left, list(api.ConfigHashLabel, api.OneoffLabel+"=False"))
		require.False(t, slices.ContainsFunc(podman.containers, func(ctr mobyContainer.Summary) bool { return ctr.Names[0] == "/db" }), "the name is free for the replacement")
	}
	require.Equal(t, []string{run, named, named + "2", "compose", "one-off"}, list(api.ConfigHashLabel), "the last dependent takes the ones set aside with it")

	_, err := client.ContainerCreate(t.Context(), mobyClient.ContainerCreateOptions{
		Name:   web + "_demo-web-1",
		Config: &mobyContainer.Config{Labels: map[string]string{api.ProjectLabel: "demo", api.ServiceLabel: "web", api.ContainerNumberLabel: "1"}},
	})
	require.NoError(t, err)
	_, err = client.ContainerRename(t.Context(), "new", mobyClient.ContainerRenameOptions{NewName: "demo-web-1"})
	require.NoError(t, err)
	created := podman.containers[len(podman.containers)-1]
	require.Equal(t, []string{"/demo_web_1"}, created.Names, "podman-compose finds its containers by name")
	require.Equal(t, "demo", created.Labels[podmanComposeProjectLabel])

	_, err = client.ContainerCreate(t.Context(), mobyClient.ContainerCreateOptions{
		Name:   "prod-demo-web-1",
		Config: &mobyContainer.Config{Labels: map[string]string{api.ProjectLabel: "demo", api.ServiceLabel: "web", api.ContainerNumberLabel: "1"}},
	})
	require.NoError(t, err)
	require.Equal(t, []string{"/prod-demo-web-1"}, podman.containers[len(podman.containers)-1].Names, "a container_name is kept")

	const vpn, sidecar = "vpn000000000", "sidecar00000"
	replacement := func(id, service string) mobyContainer.Summary {
		return mobyContainer.Summary{
			ID:     id,
			Names:  []string{"/demo_" + service + "_1"},
			Labels: map[string]string{api.ProjectLabel: "demo", api.ServiceLabel: service, api.ConfigHashLabel: "hash", api.OneoffLabel: "False", podmanComposeProjectLabel: "demo"},
		}
	}
	podman.requires = map[string]string{sidecar: vpn}
	podman.containers = []mobyContainer.Summary{replacement(vpn, "vpn"), replacement(sidecar, "sidecar")}
	_, err = client.ContainerRemove(t.Context(), vpn, mobyClient.ContainerRemoveOptions{Force: true})
	require.NoError(t, err)
	require.Equal(t, []string{sidecar}, list(api.ConfigHashLabel, api.OneoffLabel+"=False"), "Arcane's own replacements are set aside too")
	_, err = client.ContainerRemove(t.Context(), sidecar, mobyClient.ContainerRemoveOptions{Force: true})
	require.NoError(t, err)
	require.Empty(t, podman.containers)

	project, err := usePodmanComposeNetworks(t.Context(), client, &composeTypes.Project{Name: "demo", Networks: composeTypes.Networks{
		"backend": {Name: "demo_backend"},
		"other":   {Name: "demo_other"},
	}})
	require.NoError(t, err)
	require.Equal(t, composeTypes.Networks{"backend": {Name: "demo-backend"}, "other": {Name: "demo_other"}}, project.Networks)
}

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
		upOptions := composeUpOptions(types.ComposeUpOptions{RemoveOrphans: true, ForceRecreate: true}, 0, ComposeEnvOptions{}, api.RecreateDiverged)
		require.True(t, upOptions.Create.RemoveOrphans)
		require.Equal(t, api.RecreateForce, upOptions.Create.Recreate)

		upOptions = composeUpOptions(types.ComposeUpOptions{ForceRecreate: true}, 0, ComposeEnvOptions{}, api.RecreateDiverged)
		require.False(t, upOptions.Create.RemoveOrphans)
		require.Equal(t, api.RecreateForce, upOptions.Create.Recreate)
	})

	t.Run("COMPOSE_REMOVE_ORPHANS / COMPOSE_IGNORE_ORPHANS propagate", func(t *testing.T) {
		upOptions := composeUpOptions(types.ComposeUpOptions{}, 0, ComposeEnvOptions{RemoveOrphans: true, IgnoreOrphans: true}, api.RecreateDiverged)
		require.True(t, upOptions.Create.RemoveOrphans)
		require.True(t, upOptions.Create.IgnoreOrphans)
	})
}

func (s *composeWaitService) Ps(context.Context, string, api.PsOptions) ([]api.ContainerSummary, error) {
	containers := s.polls[0]
	if len(s.polls) > 1 {
		s.polls = s.polls[1:]
	}
	return containers, nil
}

func TestClientWaitForServices(t *testing.T) {
	finished := api.ContainerSummary{Name: "app-migrate-1", State: mobyContainer.StateExited}
	running := api.ContainerSummary{Name: "app-web-1", State: mobyContainer.StateRunning}
	starting := api.ContainerSummary{Name: "app-web-1", State: mobyContainer.StateRunning, Health: mobyContainer.Starting}
	unhealthy := api.ContainerSummary{Name: "app-web-1", State: mobyContainer.StateRunning, Health: mobyContainer.Unhealthy}
	healthy := api.ContainerSummary{Name: "app-web-1", State: mobyContainer.StateRunning, Health: mobyContainer.Healthy}
	failed := api.ContainerSummary{Name: "app-migrate-1", State: mobyContainer.StateExited, ExitCode: 3}

	tests := []struct {
		name    string
		wantErr string
		polls   [][]api.ContainerSummary
	}{
		{name: "one-shot finished cleanly", polls: [][]api.ContainerSummary{{finished, running}}},
		{name: "keeps waiting for health after a one-shot finished", polls: [][]api.ContainerSummary{{finished, starting}, {finished, healthy}}},
		{name: "reports a later failure after a one-shot finished", polls: [][]api.ContainerSummary{{finished, starting}, {finished, unhealthy}}, wantErr: "container app-web-1 is unhealthy"},
		{name: "one-shot failed", polls: [][]api.ContainerSummary{{failed, running}}, wantErr: "container app-migrate-1 exited (3)"},
		{name: "never healthy", polls: [][]api.ContainerSummary{{starting}}, wantErr: "application not healthy after 1m0s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client := &Client{svc: &composeWaitService{polls: tt.polls}}
				err := client.waitForServices(t.Context(), &composeTypes.Project{Name: "app"}, time.Minute)
				if tt.wantErr == "" {
					require.NoError(t, err)
					return
				}
				require.EqualError(t, err, tt.wantErr)
			})
		})
	}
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
