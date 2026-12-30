package podman

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	"kit.getarcane.app/docker/compat"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/notifications"
	"getarcane.dev/arcane/v3/pkg/podman"
	"getarcane.dev/types/v3"
)

type (
	fakeSystemd struct {
		startErr     error
		owners       map[uint32]string
		availability types.PodmanSystemdAvailability
		statuses     []types.PodmanUnitStatus
		loaded       []string
		calls        []string
	}

	testHost struct {
		systemd  *fakeSystemd
		routes   map[string]http.HandlerFunc
		engine   string
		version  string
		notified [][]notifications.ContainerUpdateBatchEntry
		rootless bool
	}
)

func (f *fakeSystemd) Availability(context.Context) types.PodmanSystemdAvailability {
	return f.availability
}

func (f *fakeSystemd) Start(_ context.Context, unit string) error {
	f.calls = append(f.calls, "start "+unit)
	return f.startErr
}

func (f *fakeSystemd) Stop(_ context.Context, unit string) error {
	f.calls = append(f.calls, "stop "+unit)
	return nil
}

func (f *fakeSystemd) Restart(_ context.Context, unit string) error {
	f.calls = append(f.calls, "restart "+unit)
	return nil
}

func (f *fakeSystemd) Reload(context.Context) error {
	return nil
}

func (f *fakeSystemd) UnitStatus(_ context.Context, unit string) (types.PodmanUnitStatus, error) {
	if len(f.statuses) == 0 {
		if !slices.Contains(f.loaded, unit) {
			return types.PodmanUnitStatus{}, common.Classify(common.ErrNotFound, errors.New(unit+" not found"))
		}
		return types.PodmanUnitStatus{
			Name:      unit,
			LoadState: "loaded",
		}, nil
	}
	status := f.statuses[0]
	if len(f.statuses) > 1 {
		f.statuses = f.statuses[1:]
	}
	return types.PodmanUnitStatus{
		Name:        unit,
		LoadState:   status.LoadState,
		ActiveState: status.ActiveState,
		SubState:    status.SubState,
	}, nil
}

func (f *fakeSystemd) QuadletInvocation(context.Context, types.Quadlet) (string, error) {
	return "", common.ErrNotFound
}

func (f *fakeSystemd) UnitByPID(_ context.Context, pid uint32) (string, error) {
	unit, ok := f.owners[pid]
	if !ok {
		return "", common.Classify(common.ErrNotFound, errors.New("no unit for process"))
	}
	return unit, nil
}

func newTestServer(t *testing.T, host *testHost) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch path := strings.TrimPrefix(r.URL.Path, "/v4.0.0/libpod"); path {
		case "/version":
			_, _ = w.Write([]byte(`{"Version":"` + host.version + `","ApiVersion":"` + host.version + `"}`))
		case "/info":
			_, _ = w.Write([]byte(`{"host":{"security":{"rootless":` + strconv.FormatBool(host.rootless) + `}}}`))
		default:
			route, ok := host.routes[path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			route(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func newTestService(t *testing.T, host *testHost) *Service {
	t.Helper()

	server := newTestServer(t, host)
	return NewService(Config{
		ProbeTimeout: func() time.Duration { return time.Minute },
		Engine: func(context.Context) (compat.EngineCompatibilityInfo, error) {
			return compat.EngineCompatibilityInfo{Name: host.engine}, nil
		},
		Host: func() (string, error) {
			return server.URL, nil
		},
		NewSystemd: func(rootless bool) podman.Systemd {
			assert.Equal(t, host.rootless, rootless)
			return host.systemd
		},
		NotifyUpdates: func(_ context.Context, entries []notifications.ContainerUpdateBatchEntry) error {
			host.notified = append(host.notified, entries)
			return nil
		},
	})
}

func TestServiceAutoUpdateSystemdMode(t *testing.T) {
	systemd := &fakeSystemd{
		availability: types.PodmanSystemdAvailability{Available: true, Scope: types.PodmanSystemdScopeSystem},
		statuses: []types.PodmanUnitStatus{
			{
				LoadState:   "loaded",
				ActiveState: "inactive",
				SubState:    "dead",
			},
		},
	}
	host := &testHost{
		engine:  "podman",
		version: "6.1.0",
		systemd: systemd,
	}
	svc := newTestService(t, host)

	_, err := svc.AutoUpdate(t.Context(), types.PodmanAutoUpdateOptions{DryRun: true})
	require.ErrorIs(t, err, common.ErrBadRequest)
	assert.Empty(t, systemd.calls)

	result, err := svc.AutoUpdate(t.Context(), types.PodmanAutoUpdateOptions{})
	require.NoError(t, err)
	assert.Equal(t, []string{"start podman-auto-update.service"}, systemd.calls)
	assert.Equal(t, types.PodmanAutoUpdateModeSystemd, result.Mode)
	assert.Empty(t, result.Errors)
	require.NotNil(t, result.Unit)
	assert.Equal(t, "inactive", result.Unit.ActiveState)
	assert.Empty(t, host.notified)
}

func TestServiceAutoUpdateSystemdFailureReported(t *testing.T) {
	tests := []struct {
		startErr error
		wantErr  error
		name     string
	}{
		{
			name:     "failed job reported as result",
			startErr: common.Classify(common.ErrConflict, errors.New("start systemd unit podman-auto-update.service: job failed")),
		},
		{
			name:     "bus error propagates",
			startErr: common.Classify(common.ErrUnavailable, errors.New("connect to systemd bus")),
			wantErr:  common.ErrUnavailable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newTestService(t, &testHost{
				engine:  "podman",
				version: "5.8.0",
				systemd: &fakeSystemd{
					startErr:     tt.startErr,
					availability: types.PodmanSystemdAvailability{Available: true},
					statuses: []types.PodmanUnitStatus{
						{ActiveState: "failed", SubState: "failed"},
					},
				},
			})

			result, err := svc.AutoUpdate(t.Context(), types.PodmanAutoUpdateOptions{})
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, types.PodmanAutoUpdateModeSystemd, result.Mode)
			assert.Equal(t, []string{"podman-auto-update.service failed: failed"}, result.Errors)
			require.NotNil(t, result.Unit)
			assert.Equal(t, "failed", result.Unit.ActiveState)
		})
	}
}

func TestServiceContainerUnitAction(t *testing.T) {
	tests := []struct {
		name    string
		ref     string
		inspect string
		want    []string
		status  int
		handled bool
	}{
		{
			name:    "unique id prefix",
			ref:     "abc123",
			inspect: `{"Config":{"Labels":{"PODMAN_SYSTEMD_UNIT":"web.service"}},"State":{"ConmonPid":101}}`,
			want:    []string{"stop web.service"},
			handled: true,
		},
		{
			name:    "name with slash",
			ref:     "/web",
			inspect: `{"Config":{"Labels":{"PODMAN_SYSTEMD_UNIT":"web.service"}},"State":{"ConmonPid":101}}`,
			want:    []string{"stop web.service"},
			handled: true,
		},
		{
			name:    "unlabelled container",
			ref:     "abc",
			inspect: `{"State":{"ConmonPid":105}}`,
		},
		{
			name:    "template instance",
			ref:     "cd1",
			inspect: `{"Config":{"Labels":{"PODMAN_SYSTEMD_UNIT":"worker@1.service"}},"State":{"ConmonPid":103}}`,
			want:    []string{"stop worker@1.service"},
			handled: true,
		},
		{
			name:    "unmanaged unit label",
			ref:     "spoof",
			inspect: `{"Config":{"Labels":{"PODMAN_SYSTEMD_UNIT":"nginx.service"}},"State":{"ConmonPid":102}}`,
		},
		{
			name:    "no match",
			ref:     "zzz",
			inspect: `{"message":"no such container"}`,
			status:  http.StatusNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			systemd := &fakeSystemd{
				availability: types.PodmanSystemdAvailability{Available: true},
				loaded:       []string{"web.service", "worker@1.service", "solo@1.service", "nginx.service"},
				owners: map[uint32]string{
					101: "web.service",
					102: "libpod-conmon-fed654cba321.scope",
					103: "worker@1.service",
					104: "solo@1.service",
				},
			}
			svc := newTestService(t, &testHost{
				engine:  "podman",
				version: "6.1.0",
				systemd: systemd,
				routes: map[string]http.HandlerFunc{
					"/containers/" + strings.TrimPrefix(tt.ref, "/") + "/json": func(w http.ResponseWriter, _ *http.Request) {
						w.WriteHeader(cmp.Or(tt.status, http.StatusOK))
						_, _ = w.Write([]byte(tt.inspect))
					},
					"/quadlets/json": func(w http.ResponseWriter, _ *http.Request) {
						_, _ = w.Write([]byte(`[
							{"Name":"web.container","UnitName":"web.service"},
							{"Name":"worker@.container","UnitName":"worker@.service"},
							{"Name":"solo@1.container","UnitName":"solo@1.service"}
						]`))
					},
				},
			})

			handled, err := svc.ContainerUnitAction(t.Context(), tt.ref, podman.Systemd.Stop)
			require.NoError(t, err)
			assert.Equal(t, tt.handled, handled)
			assert.Equal(t, tt.want, systemd.calls)
		})
	}
}

func TestServiceContainerStoppedByUser(t *testing.T) {
	tests := []struct {
		name    string
		engine  string
		inspect string
		status  int
		want    bool
		wantErr bool
	}{
		{name: "stopped", engine: "podman", inspect: `{"State":{"StoppedByUser":true}}`, want: true},
		{name: "restarted", engine: "podman", inspect: `{"State":{"Running":true},"RestartCount":0}`, want: true},
		{name: "crashed", engine: "podman", inspect: `{"State":{"Running":false},"RestartCount":0}`},
		{name: "crashed and restarted by its policy", engine: "podman", inspect: `{"State":{"Running":true},"RestartCount":1}`},
		{name: "already removed", engine: "podman", inspect: `{"message":"no such container"}`, status: http.StatusNotFound, wantErr: true},
		{name: "docker", engine: "docker", inspect: `{"State":{"StoppedByUser":true}}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newTestService(t, &testHost{
				engine:  tt.engine,
				version: "6.2.1",
				routes: map[string]http.HandlerFunc{
					"/containers/abc123/json": func(w http.ResponseWriter, _ *http.Request) {
						w.WriteHeader(cmp.Or(tt.status, http.StatusOK))
						_, _ = w.Write([]byte(tt.inspect))
					},
				},
			})

			stopped, err := svc.ContainerStoppedByUser(t.Context(), "abc123")
			assert.Equal(t, tt.wantErr, err != nil)
			assert.Equal(t, tt.want, stopped)
		})
	}
}

func TestServiceContainerUnitActionSystemdManaged(t *testing.T) {
	tests := []struct {
		wantErr   error
		name      string
		version   string
		want      []string
		available bool
	}{
		{name: "podman before 5.8 with systemd", version: "5.4.0", available: true, want: []string{"stop web.service"}},
		{name: "podman before 5.8 without systemd", version: "5.4.0", wantErr: common.ErrUnavailable},
		{name: "systemd unreachable", version: "6.1.0", wantErr: common.ErrUnavailable},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			systemd := &fakeSystemd{
				availability: types.PodmanSystemdAvailability{
					Available: tt.available,
					Reason:    "bus not mounted",
				},
				loaded: []string{"web.service"},
				owners: map[uint32]string{101: "web.service"},
			}
			svc := newTestService(t, &testHost{
				engine:  "podman",
				version: tt.version,
				systemd: systemd,
				routes: map[string]http.HandlerFunc{
					"/containers/web/json": func(w http.ResponseWriter, _ *http.Request) {
						_, _ = w.Write([]byte(`{"Config":{"Labels":{"PODMAN_SYSTEMD_UNIT":"web.service"}},"State":{"ConmonPid":101}}`))
					},
					"/quadlets/json": func(w http.ResponseWriter, _ *http.Request) {
						_, _ = w.Write([]byte(`[{"Name":"web.container","UnitName":"web.service"}]`))
					},
				},
			})

			handled, err := svc.ContainerUnitAction(t.Context(), "web", podman.Systemd.Stop)
			assert.True(t, handled)
			assert.Equal(t, tt.want, systemd.calls)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.ErrorContains(t, err, "bus not mounted")
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestServiceGuardQuadletManaged(t *testing.T) {
	tests := []struct {
		name    string
		engine  string
		version string
		unit    string
		wantErr bool
	}{
		{name: "unlabelled", engine: "podman", version: "6.1.0"},
		{name: "installed quadlet", engine: "podman", version: "6.1.0", unit: "web.service", wantErr: true},
		{name: "template instance", engine: "podman", version: "6.1.0", unit: "worker@1.service", wantErr: true},
		{name: "instance quadlet", engine: "podman", version: "6.1.0", unit: "solo@1.service", wantErr: true},
		{name: "unknown template instance", engine: "podman", version: "6.1.0", unit: "other@1.service"},
		{name: "stale label", engine: "podman", version: "6.1.0", unit: "gone.service"},
		{name: "unverifiable before 5.8", engine: "podman", version: "5.4.0", unit: "gone.service", wantErr: true},
		{name: "docker host", engine: "docker", unit: "web.service"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newTestService(t, &testHost{
				engine:  tt.engine,
				version: tt.version,
				systemd: &fakeSystemd{},
				routes: map[string]http.HandlerFunc{
					"/quadlets/json": func(w http.ResponseWriter, _ *http.Request) {
						_, _ = w.Write([]byte(`[{"Name":"web.container","UnitName":"web.service"},{"Name":"worker@.container","UnitName":"worker@.service"},{"Name":"solo@1.container","UnitName":"solo@1.service"}]`))
					},
				},
			})

			err := svc.GuardQuadletManaged(t.Context(), map[string]string{types.PodmanSystemdUnitLabel: tt.unit})
			if tt.wantErr {
				require.ErrorIs(t, err, common.ErrContainerQuadletManaged)
				return
			}
			require.NoError(t, err)
		})
	}
}
