package transfer

import (
	"context"
	"errors"
	"slices"
	"testing"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/go-openapi/testify/v2/require"

	kit "kit.getarcane.app"

	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/scheduler/flow/flowtest"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
)

type (
	fakeEnvironment struct {
		Environment
		projects map[string]types.Project
		external map[string]types.Volume
		networks map[string]types.NetworkInspect
		calls    []string
	}
)

func newFakeEnvironment(seeded ...types.Project) *fakeEnvironment {
	f := &fakeEnvironment{
		projects: map[string]types.Project{},
		external: map[string]types.Volume{},
		networks: map[string]types.NetworkInspect{},
	}
	for _, project := range seeded {
		f.projects[project.ID] = project
	}
	return f
}

func (f *fakeEnvironment) Project(_ context.Context, projectID string) (types.Project, error) {
	project, ok := f.projects[projectID]
	if !ok {
		return types.Project{}, errors.New("project not found")
	}
	return project, nil
}

func (f *fakeEnvironment) Volume(_ context.Context, name string) (types.Volume, bool, error) {
	volume, ok := f.external[name]
	return volume, ok, nil
}

func (f *fakeEnvironment) Network(_ context.Context, name string) (types.NetworkInspect, bool, error) {
	network, ok := f.networks[name]
	return network, ok, nil
}

func (f *fakeEnvironment) CreateVolume(_ context.Context, volume types.Volume, _ types.Actor) error {
	f.calls = append(f.calls, "create-volume:"+volume.Name)
	f.external[volume.Name] = volume
	return nil
}

func (f *fakeEnvironment) CreateNetwork(_ context.Context, network types.Network, _ types.Actor) error {
	f.calls = append(f.calls, "create-network:"+network.Name)
	f.networks[network.Name] = types.NetworkInspect{
		Name:       network.Name,
		Driver:     network.Options.Driver,
		IPAM:       kit.FromPtr(network.Options.IPAM),
		Options:    network.Options.Options,
		Labels:     network.Options.Labels,
		EnableIPv6: network.Options.EnableIPv6,
		EnableIPv4: kit.FromPtr(network.Options.EnableIPv4),
		Internal:   network.Options.Internal,
		Attachable: network.Options.Attachable,
	}
	return nil
}

func TestTransferWorkflowDefinitions(t *testing.T) {
	harness := flowtest.New(t, nil)
	require.NoError(t, NewService(Dependencies{}).RegisterWorkflows(harness.Engine))
	flowtest.AssertDefinitions(t, harness)
}

func TestCreateTransferResource(t *testing.T) {
	nfs := types.Volume{
		Name:    "media",
		Driver:  "local",
		Options: map[string]string{"type": "nfs", "o": "addr=10.0.0.5,rw", "device": ":/export/media"},
		Labels:  map[string]string{"tier": "storage"},
	}
	vlan := types.NetworkInspect{
		Name:       "vlan25",
		Driver:     "macvlan",
		EnableIPv4: true,
		Options:    map[string]string{"parent": "eth0.25"},
		IPAM: types.NetworkIPAM{
			Driver: "default",
			Config: []types.NetworkIPAMConfig{{Subnet: "192.168.25.0/24", Gateway: "192.168.25.1", IPRange: "192.168.25.128/25"}},
		},
		Labels: map[string]string{"site": "lab"},
	}
	v6only := types.NetworkInspect{
		Name:       "v6only",
		Driver:     "bridge",
		EnableIPv6: true,
		IPAM: types.NetworkIPAM{
			Driver: "default",
			Config: []types.NetworkIPAMConfig{{Subnet: "fd00:25::/64"}},
		},
	}
	project := types.Project{
		ID:          "app",
		Name:        "app",
		ComposeName: "app",
		Volumes: composeTypes.Volumes{
			"media": {Name: "media", External: true},
			"data":  {Name: "app_data"},
		},
		Networks: composeTypes.Networks{
			"vlan25": {Name: "vlan25", External: true},
			"v6only": {Name: "v6only", External: true},
			"ghost":  {Name: "ghost", External: true},
		},
	}
	tests := []struct {
		wantErr  error
		verify   func(t *testing.T, target *fakeEnvironment)
		request  types.ProjectTransferResource
		name     string
		denied   []string
		onTarget bool
	}{
		{
			name:    "volume keeps driver, options, and labels",
			request: types.ProjectTransferResource{Kind: types.ProjectTransferResourceVolume, Name: "media"},
			verify: func(t *testing.T, target *fakeEnvironment) {
				t.Helper()
				require.Equal(t, nfs, target.external["media"])
			},
		},
		{
			name:    "macvlan network keeps parent and IPAM",
			request: types.ProjectTransferResource{Kind: types.ProjectTransferResourceNetwork, Name: "vlan25"},
			verify: func(t *testing.T, target *fakeEnvironment) {
				t.Helper()
				require.Equal(t, vlan, target.networks["vlan25"])
			},
		},
		{
			name:    "IPv6-only network keeps IPv4 disabled",
			request: types.ProjectTransferResource{Kind: types.ProjectTransferResourceNetwork, Name: "v6only"},
			verify: func(t *testing.T, target *fakeEnvironment) {
				t.Helper()
				require.Equal(t, v6only, target.networks["v6only"])
			},
		},
		{
			name:    "rejects a resource the project does not reference as external",
			request: types.ProjectTransferResource{Kind: types.ProjectTransferResourceVolume, Name: "app_data"},
			wantErr: common.ErrBadRequest,
		},
		{
			name:    "rejects a resource missing on the source",
			request: types.ProjectTransferResource{Kind: types.ProjectTransferResourceNetwork, Name: "ghost"},
			wantErr: common.ErrNotFound,
		},
		{
			name:     "rejects a volume that already exists on the target",
			request:  types.ProjectTransferResource{Kind: types.ProjectTransferResourceVolume, Name: "media"},
			onTarget: true,
			wantErr:  common.ErrConflict,
		},
		{
			name:    "requires create permission on the target",
			request: types.ProjectTransferResource{Kind: types.ProjectTransferResourceNetwork, Name: "vlan25"},
			denied:  []string{authz.PermNetworksCreate},
			wantErr: common.ErrForbidden,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			source, target := newFakeEnvironment(project), newFakeEnvironment()
			source.external["media"] = nfs
			source.networks["vlan25"] = vlan
			source.networks["v6only"] = v6only
			if tc.onTarget {
				target.external["media"] = types.Volume{Name: "media"}
			}
			service := NewService(Dependencies{
				Environment: func(environmentID string) Environment {
					return kit.Ternary(environmentID == "remote", target, source)
				},
				Backups: backupInternal.NewEngine(nil, nil, nil, nil, func(_ context.Context, requester types.BackupRequester) error {
					if slices.Contains(tc.denied, requester.Permission) {
						return errors.New("permission denied")
					}
					return nil
				}),
			})
			err := service.CreateResource(t.Context(), ResourceOptions{
				User:                types.Actor{ID: "user-1", Username: "admin"},
				SourceEnvironmentID: "0",
				ProjectID:           project.ID,
				Request: types.ProjectTransferResource{
					TargetEnvironmentID: "remote",
					Kind:                tc.request.Kind,
					Name:                tc.request.Name,
				},
			})
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				require.Empty(t, target.calls)
				return
			}
			require.NoError(t, err)
			tc.verify(t, target)
		})
	}
}
