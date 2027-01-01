package projects

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/types/v3"
)

func TestNamespaceDependents(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		enabled  composeTypes.Services
		disabled composeTypes.Services
		profiles []string
		services []string
		podman   map[string]bool
		want     []string
	}{
		{
			name:     "podman-compose containers follow plain depends_on",
			enabled:  composeTypes.Services{"a": {Name: "a"}},
			disabled: composeTypes.Services{"b": {Name: "b", DependsOn: composeTypes.DependsOnConfig{"a": {}}}, "c": {Name: "c", DependsOn: composeTypes.DependsOnConfig{"a": {}}}},
			services: []string{"a"},
			podman:   map[string]bool{"a": true, "b": true},
			want:     []string{"b"},
		},
		{
			name:     "transitive network_mode chain",
			enabled:  composeTypes.Services{"a": {Name: "a"}},
			disabled: composeTypes.Services{"b": {Name: "b", NetworkMode: "service:a"}, "c": {Name: "c", NetworkMode: "service:b"}, "d": {Name: "d"}},
			services: []string{"a"},
			want:     []string{"b", "c"},
		},
		{
			name:     "ipc and pid refs",
			enabled:  composeTypes.Services{"a": {Name: "a"}},
			disabled: composeTypes.Services{"z": {Name: "z", Ipc: "service:a"}, "y": {Name: "y", Pid: "service:a"}, "x": {Name: "x", Ipc: "shareable"}},
			services: []string{"a"},
			want:     []string{"y", "z"},
		},
		{
			name:     "volumes_from service matched and container skipped",
			enabled:  composeTypes.Services{"a": {Name: "a"}},
			disabled: composeTypes.Services{"b": {Name: "b", VolumesFrom: []string{"a:ro"}}, "c": {Name: "c", VolumesFrom: []string{"container:a"}}},
			services: []string{"a"},
			want:     []string{"b"},
		},
		{
			name:     "profile-gated dependent excluded without profile",
			enabled:  composeTypes.Services{"a": {Name: "a"}},
			disabled: composeTypes.Services{"b": {Name: "b", NetworkMode: "service:a", Profiles: []string{"extra"}}},
			services: []string{"a"},
		},
		{
			name:     "profile-gated dependent included with profile",
			enabled:  composeTypes.Services{"a": {Name: "a"}},
			disabled: composeTypes.Services{"b": {Name: "b", NetworkMode: "service:a", Profiles: []string{"extra"}}},
			profiles: []string{"extra"},
			services: []string{"a"},
			want:     []string{"b"},
		},
		{
			name:     "inputs are excluded",
			enabled:  composeTypes.Services{"a": {Name: "a"}, "b": {Name: "b", NetworkMode: "service:a"}},
			disabled: composeTypes.Services{"c": {Name: "c", NetworkMode: "service:b"}},
			services: []string{"a", "b"},
			want:     []string{"c"},
		},
		{
			name:    "depends_on restart pulled in and plain depends_on skipped",
			enabled: composeTypes.Services{"a": {Name: "a"}},
			disabled: composeTypes.Services{
				"b": {Name: "b", DependsOn: composeTypes.DependsOnConfig{"a": {Condition: composeTypes.ServiceConditionStarted, Restart: true}}},
				"c": {Name: "c", DependsOn: composeTypes.DependsOnConfig{"b": {Condition: composeTypes.ServiceConditionHealthy, Restart: true}}},
				"d": {Name: "d", DependsOn: composeTypes.DependsOnConfig{"a": {Condition: composeTypes.ServiceConditionStarted}}},
			},
			services: []string{"a"},
			want:     []string{"b", "c"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			model := &composeTypes.Project{Services: tt.enabled, DisabledServices: tt.disabled, Profiles: tt.profiles}
			assert.Equal(t, tt.want, NamespaceDependents(model, tt.services, tt.podman))
		})
	}
}

func TestPrepareImagesForDeploySharesOnlyEquivalentWork(t *testing.T) {
	t.Parallel()

	project := &composeTypes.Project{
		Services: composeTypes.Services{
			"api": {
				Image:      "app:1",
				PullPolicy: "always",
				Volumes:    []composeTypes.ServiceVolumeConfig{{Type: composeTypes.VolumeTypeImage, Source: "app:1"}},
				PreStart:   []composeTypes.PreStartHook{{Image: "init:1", Platform: "linux/arm64"}, {Image: "init:1"}},
			},
			"worker":  {Image: "app:1", PullPolicy: "always"},
			"arm":     {Image: "app:1", PullPolicy: "always", Platform: "linux/arm64"},
			"db":      {Image: "db:1", PullPolicy: "daily"},
			"replica": {Image: "db:1", PullPolicy: "daily"},
		},
		Jobs: composeTypes.Jobs{"migrate": {Image: "app:1", PullPolicy: "always"}},
	}
	var inspected, pulled []string
	operations := types.ComposeImageOperations{
		Inspect: func(_ context.Context, ref string) (bool, time.Time, error) {
			inspected = append(inspected, ref)
			return true, time.Now(), nil
		},
		Pull: func(_ context.Context, ref string, _ io.Writer) error {
			pulled = append(pulled, ref)
			return nil
		},
	}
	coordinator := &composeCoordinator{}
	for range 2 {
		inspected, pulled = nil, nil
		require.NoError(t, coordinator.PrepareImagesForDeploy(t.Context(), "demo", project, io.Discard, operations, "", false))
		assert.Equal(t, []string{"db:1"}, inspected)
		assert.Equal(t, []string{"app:1", "app:1", "init:1", "init:1"}, pulled)
	}
}

func TestCoordinatorUpdateServicesScopesDependents(t *testing.T) {
	t.Parallel()

	var stopped, upped, created, pulled, calls []string
	var selectedNames []string
	var upPolicies map[string]string
	forceRecreate := false
	coordinator := NewCoordinator(types.ComposeCommands{
		Stop: func(_ context.Context, target types.ComposeTarget) error {
			stopped = target.Services
			calls = append(calls, "stop")
			return nil
		},
		Up: func(ctx context.Context, opts types.ComposeUpOptions) error {
			env, err := ParseComposeEnvOptions(ctx, opts.Project.WorkingDir, EnvMap(opts.Project.Environment))
			require.NoError(t, err)
			assert.False(t, composeUpOptions(opts, 0, env, api.RecreateDiverged).Create.RemoveOrphans)
			upped = opts.Services
			selectedNames = opts.Project.ServiceNames()
			upPolicies = map[string]string{"app": opts.Project.Services["app"].PullPolicy, "pinned": opts.Project.Services["pinned"].PullPolicy}
			forceRecreate = opts.ForceRecreate
			calls = append(calls, "up")
			return nil
		},
		Create: func(_ context.Context, opts types.ComposeCreateOptions) error {
			created = opts.Services
			assert.Equal(t, selectedNames, opts.Project.ServiceNames(), "create reuses the scoped model")
			calls = append(calls, "create")
			return nil
		},
	})

	model := &composeTypes.Project{
		Name:        "stack",
		Environment: composeTypes.Mapping{composeRemoveOrphansKey: "true"},
		Services: composeTypes.Services{
			"app":     {Name: "app", Image: "example.com/app:2"},
			"pinned":  {Name: "pinned", Image: "example.com/pinned:1", PullPolicy: composeTypes.PullPolicyNever},
			"sidecar": {Name: "sidecar", Image: "example.com/sidecar:1", NetworkMode: "service:app"},
			"dormant": {Name: "dormant", Image: "example.com/dormant:1", Pid: "service:app"},
		},
	}
	err := coordinator.UpdateServices(t.Context(), types.ComposeServiceUpdate{
		Project:           model,
		Services:          []string{"app", "pinned"},
		Dependents:        []string{"sidecar"},
		StoppedDependents: []string{"dormant"},
		Images: types.ComposeImageOperations{
			Inspect: func(context.Context, string) (bool, time.Time, error) {
				return true, time.Time{}, nil
			},
			Pull: func(_ context.Context, ref string, _ io.Writer) error {
				pulled = append(pulled, ref)
				return nil
			},
		},
	})
	require.NoError(t, err)

	assert.Equal(t, "true", model.Environment[composeRemoveOrphansKey])
	assert.Equal(t, []string{"example.com/app:2"}, pulled, "pull_policy never is not pulled")
	assert.Equal(t, map[string]string{"app": composeTypes.PullPolicyMissing, "pinned": composeTypes.PullPolicyNever}, upPolicies)
	assert.Equal(t, []string{"app", "pinned", "sidecar"}, stopped)
	assert.Equal(t, []string{"app", "pinned", "sidecar"}, upped, "stopped dependents are not started")
	assert.Equal(t, []string{"app", "dormant", "pinned", "sidecar"}, selectedNames)
	assert.True(t, forceRecreate)
	assert.Equal(t, []string{"dormant"}, created)
	assert.Equal(t, []string{"stop", "up", "create"}, calls, "stopped dependents are recreated after the providers")
}

func TestCoordinatorUpdateServicesKeepsLocalImageWhenPullFails(t *testing.T) {
	t.Parallel()

	var pullErr error = &RegistryPullError{Err: errors.New("pull access denied")}
	local := true
	stopped, upped := false, false
	coordinator := NewCoordinator(types.ComposeCommands{
		Stop: func(context.Context, types.ComposeTarget) error {
			stopped = true
			return nil
		},
		Up: func(context.Context, types.ComposeUpOptions) error {
			upped = true
			return nil
		},
	})
	update := func(keepLocalImages bool) error {
		stopped, upped = false, false
		return coordinator.UpdateServices(t.Context(), types.ComposeServiceUpdate{
			Project:         &composeTypes.Project{Name: "stack", Services: composeTypes.Services{"app": {Name: "app", Image: "local-app:latest"}}},
			Services:        []string{"app"},
			KeepLocalImages: keepLocalImages,
			Images: types.ComposeImageOperations{
				Pull:    func(context.Context, string, io.Writer) error { return pullErr },
				Inspect: func(context.Context, string) (bool, time.Time, error) { return local, time.Time{}, nil },
			},
		})
	}

	require.NoError(t, update(true))
	assert.True(t, stopped)
	assert.True(t, upped)

	require.ErrorContains(t, update(false), "pull access denied")
	assert.False(t, stopped)
	assert.False(t, upped)

	local = false
	require.ErrorContains(t, update(true), "pull access denied", "a missing image still fails")
	assert.False(t, stopped)
	assert.False(t, upped)

	local, pullErr = true, errors.New("vulnerability check refused the image")
	require.ErrorContains(t, update(true), "vulnerability check refused", "only registry pull failures fall back")
	assert.False(t, stopped)
	assert.False(t, upped)
}
