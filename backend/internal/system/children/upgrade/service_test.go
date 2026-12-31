package upgrade

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/sys/crypto"
	"kit.getarcane.app/updater"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/middleware"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	"getarcane.dev/arcane/v3/internal/scheduler/flow/flowtest"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	versionInternal "getarcane.dev/arcane/v3/internal/version"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
)

type agentVersionTransport struct {
	environmentInternal.RemoteTransport
	digest string
}

func (a agentVersionTransport) ProxyJSONRequest(_ context.Context, _, _, _ string, _ []byte, out any) error {
	*out.(*types.VersionInfo) = types.VersionInfo{CurrentDigest: a.digest}
	return nil
}

func newUnreachableDockerService(t *testing.T) *dockerInternal.DockerClientService {
	t.Helper()

	return newSettingsDockerService(t, func() *mobyClient.Client {
		cli, _ := mobyClient.New(mobyClient.WithHost("tcp://127.0.0.1:1"), mobyClient.WithAPIVersion("1.41"))
		return cli
	}())
}

func TestUpgradeJobAgentFailureStatus(t *testing.T) {
	// Mirrors the real wrapping: executeRemoteRequest -> TransportError ->
	// "tunnel request failed" -> context.DeadlineExceeded.
	tunnelTimeout := fmt.Errorf("failed to send request to environment oracle-cloud: %w",
		&agent.TransportError{Err: fmt.Errorf("tunnel request failed: %w", context.DeadlineExceeded)})

	tests := []struct {
		name string
		err  error
		want UpgradeResultStatus
	}{
		{"tunnel request timed out", tunnelTimeout, UpgradeResultStatusFailed},
		{"request canceled mid-flight", fmt.Errorf("tunnel request failed: %w", context.Canceled), UpgradeResultStatusFailed},
		{"non-success status from agent", &agent.StatusError{StatusCode: 502}, UpgradeResultStatusFailed},
		{"agent never connected", &agent.TransportError{Err: errors.New("agent is not connected")}, UpgradeResultStatusSkippedOffline},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, upgradeJobAgentFailureStatus(tt.err))
		})
	}
}

func TestSwarmSelfUpgrade(t *testing.T) {
	t.Setenv("ARCANE_IN_CONTAINER", "true")
	const image = "ghcr.io/getarcaneapp/arcane:latest"
	oldImage := image + "@sha256:" + strings.Repeat("a", 64)
	newDigest := "sha256:" + strings.Repeat("b", 64)
	earlierStatus := `{"State":"paused","StartedAt":"2026-01-01T00:00:00Z","Message":"earlier update"}`
	tests := []struct {
		name           string
		info           string
		registryDigest string
		updateStatus   string
		wantErr        string
		wantUpdate     string
		agentEnabled   bool
	}{
		{name: "worker node refuses", info: `{"Swarm":{"LocalNodeState":"active"}}`, wantErr: "docker service update"},
		{
			name:           "unchanged digest is up to date",
			info:           `{"Swarm":{"LocalNodeState":"active","ControlAvailable":true}}`,
			registryDigest: strings.TrimPrefix(oldImage, image+"@"),
			updateStatus:   earlierStatus,
			wantUpdate:     oldImage,
		},
		{
			name:    "unresolvable image leaves the service alone",
			info:    `{"Swarm":{"LocalNodeState":"active","ControlAvailable":true}}`,
			wantErr: "could not resolve " + image,
		},
		{
			name:         "agent without the Swarm permission is refused",
			info:         `{"Swarm":{"LocalNodeState":"active","ControlAvailable":true}}`,
			wantErr:      authz.PermSwarmServicesUpdate,
			agentEnabled: true,
		},
		{
			name:           "new digest that Swarm rolls back fails",
			info:           `{"Swarm":{"LocalNodeState":"active","ControlAvailable":true}}`,
			registryDigest: newDigest,
			updateStatus:   `{"State":"rollback_completed","StartedAt":"2026-01-02T00:00:00Z","Message":"rollback completed"}`,
			wantErr:        "rollback_completed",
			wantUpdate:     image + "@" + newDigest,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			updated, updateStatus := "", earlierStatus
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/services/svc/update"):
					var spec struct {
						TaskTemplate struct {
							ContainerSpec struct{ Image string }
						}
					}
					if err := json.UnmarshalRead(r.Body, &spec); err != nil {
						t.Errorf("decode service update: %v", err)
					}
					updated, updateStatus = spec.TaskTemplate.ContainerSpec.Image, tt.updateStatus
					_, _ = io.WriteString(w, "{}")
				case r.Method != http.MethodGet:
					t.Errorf("unexpected Docker request: %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusMethodNotAllowed)
				case strings.HasSuffix(r.URL.Path, "/containers/json"):
					_, _ = io.WriteString(w, "[]")
				case strings.HasSuffix(r.URL.Path, "/info"):
					_, _ = io.WriteString(w, tt.info)
				case strings.HasSuffix(r.URL.Path, "/distribution/"+image+"/json"):
					if tt.registryDigest == "" {
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					_, _ = fmt.Fprintf(w, `{"Descriptor":{"digest":%q}}`, tt.registryDigest)
				case strings.Contains(r.URL.Path, "/distribution/"):
					// The Docker client's own lookup of the pinned image fails: the digest must still be sent.
					w.WriteHeader(http.StatusInternalServerError)
				case strings.HasSuffix(r.URL.Path, "/services/svc"):
					_, _ = fmt.Fprintf(w, `{"ID":"svc","Version":{"Index":7},"Spec":{"Name":"arcane","TaskTemplate":{"ContainerSpec":{"Image":%q}}},"UpdateStatus":%s}`, oldImage, updateStatus)
				default:
					_, _ = fmt.Fprintf(w, `{"Id":"arcane","Config":{"Image":%q,"Labels":{"com.getarcaneapp.arcane":"true","com.docker.swarm.service.id":"svc"}}}`, oldImage)
				}
			}))
			defer server.Close()
			client, err := mobyClient.New(mobyClient.WithHost("tcp://"+strings.TrimPrefix(server.URL, "http://")), mobyClient.WithAPIVersion("1.47"))
			require.NoError(t, err)

			db := databaseTesting.New(t)
			settings, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
				Ctx:    t.Context(),
				DB:     db,
				Config: &config.Config{},
				Env:    settingsInternal.Env{},
			})
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, settings.Stop(context.WithoutCancel(t.Context()))) })
			require.NoError(t, settings.SetBoolSetting(t.Context(), "updateCheckEnabled", false))
			dockerService := newSettingsDockerService(t, client)
			s := NewService(ServiceParams{
				AgentEnabled:    tt.agentEnabled,
				DockerService:   dockerService,
				VersionService:  versionInternal.NewVersionService(versionInternal.VersionServiceParams{AppVersion: "v1.0.0", DockerService: dockerService, SettingsService: settings}),
				EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
				RegistryService: registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{DB: db}),
			})

			available, err := s.CanUpgrade(t.Context())
			permissions := authz.NewPermissionSet()
			permissions.AddGlobal(authz.PermSystemUpgrade)
			triggerCtx := context.WithValue(t.Context(), middleware.ContextKeyUserPermissions, permissions)
			id, triggerErr := s.TriggerUpgradeViaCLI(triggerCtx, types.Actor{}, updater.SelfUpdateTarget{ContainerID: "arcane"})
			require.Empty(t, id)
			require.Equal(t, tt.wantUpdate, updated)
			if tt.wantErr == "" {
				require.NoError(t, triggerErr)
			} else {
				require.ErrorContains(t, triggerErr, tt.wantErr)
			}
			if !strings.Contains(tt.info, "ControlAvailable") {
				require.False(t, available)
				require.ErrorIs(t, err, common.ErrConflict)
				require.ErrorIs(t, triggerErr, common.ErrConflict)
				return
			}
			require.NoError(t, err)
			require.True(t, available)
		})
	}
}

func TestSwarmAgentsShareOneServiceUpdate(t *testing.T) {
	const image = "ghcr.io/getarcaneapp/agent:latest"
	oldDigest, newDigest := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	pausedStatus := `{"State":"paused","StartedAt":"2026-01-01T00:00:00Z"}`
	tests := []struct {
		name         string
		specDigest   string
		statusBefore string
		statusAfter  string
		agentDigest  string
		want         UpgradeResultStatus
	}{
		{name: "completed", specDigest: oldDigest, statusBefore: "null", statusAfter: `{"State":"completed"}`, agentDigest: newDigest, want: UpgradeResultStatusUpdated},
		{name: "paused after this agent", specDigest: oldDigest, statusBefore: "null", statusAfter: pausedStatus, agentDigest: newDigest, want: UpgradeResultStatusUpdated},
		{name: "rolled back", specDigest: oldDigest, statusBefore: "null", statusAfter: `{"State":"rollback_completed"}`, agentDigest: newDigest, want: UpgradeResultStatusFailed},
		{name: "earlier rollout paused before this agent", specDigest: newDigest, statusBefore: pausedStatus, statusAfter: pausedStatus, agentDigest: oldDigest, want: UpgradeResultStatusTriggered},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var updates atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/services/agents/update"):
					updates.Add(1)
					_, _ = io.WriteString(w, "{}")
				case strings.HasSuffix(r.URL.Path, "/distribution/"+image+"/json"):
					_, _ = fmt.Fprintf(w, `{"Descriptor":{"digest":%q}}`, newDigest)
				case strings.HasSuffix(r.URL.Path, "/services/other"):
					_, _ = io.WriteString(w, `{"ID":"other","Spec":{"TaskTemplate":{"ContainerSpec":{"Image":"nginx"}}}}`)
				default:
					digest, status := tt.specDigest, tt.statusBefore
					if updates.Load() > 0 {
						digest, status = newDigest, tt.statusAfter
					}
					_, _ = fmt.Fprintf(w, `{"ID":"agents","Spec":{"TaskTemplate":{"ContainerSpec":{"Image":%q,"Env":["ARCANE_AGENT_TOKEN=x"]}}},"UpdateStatus":%s}`, image+"@"+digest, status)
				}
			}))
			defer server.Close()
			client, err := mobyClient.New(mobyClient.WithHost("tcp://"+strings.TrimPrefix(server.URL, "http://")), mobyClient.WithAPIVersion("1.47"))
			require.NoError(t, err)
			db := databaseTesting.New(t)
			settings, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
				Ctx:    t.Context(),
				DB:     db,
				Config: &config.Config{},
				Env:    settingsInternal.Env{},
			})
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, settings.Stop(context.WithoutCancel(t.Context()))) })
			require.NoError(t, settings.SetBoolSetting(t.Context(), "updateCheckEnabled", false))
			s := NewService(ServiceParams{
				DB:              db,
				DockerService:   newSettingsDockerService(t, client),
				VersionService:  versionInternal.NewVersionService(versionInternal.VersionServiceParams{SettingsService: settings}),
				RegistryService: registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{DB: db}),
			})
			s.environments = &environmentInternal.EnvironmentService{RemoteTransport: agentVersionTransport{digest: tt.agentDigest}}

			_, ok := s.agentSwarmService(t.Context(), "other")
			require.False(t, ok, "a service without an agent token is not an agent service")
			service, ok := s.agentSwarmService(t.Context(), "agents")
			require.True(t, ok)

			job := &UpgradeJob{Status: UpgradeJobStatusRunning, Results: UpgradeJobResults{{EnvironmentID: "a"}, {EnvironmentID: "b"}}}
			require.NoError(t, db.WithContext(t.Context()).Create(job).Error)
			var wg sync.WaitGroup
			for range job.Results {
				wg.Go(func() {
					if _, updateErr := s.updateAgentSwarmService(t.Context(), job.ID, service, ""); updateErr != nil {
						t.Errorf("update agent service: %v", updateErr)
					}
				})
			}
			wg.Wait()
			require.Equal(t, int32(1), updates.Load())

			for index := range job.Results {
				update, updateErr := s.updateAgentSwarmService(t.Context(), job.ID, service, "")
				require.NoError(t, updateErr)
				confirmCtx, cancel := context.WithTimeout(t.Context(), time.Second)
				status, message := s.confirmSwarmAgent(confirmCtx, &progressSink{service: s, job: job, index: index}, update, types.VersionInfo{CurrentDigest: oldDigest})
				cancel()
				require.Equal(t, tt.want, status, message)
			}
			require.Equal(t, int32(1), updates.Load())
		})
	}
}

// A blank-target self-upgrade resolves its image from the version check (#3687).
// Explicit targets from the updater engine never reach this function.
func TestResolveSelfUpgradeTargetImage(t *testing.T) {
	crypto.InitEncryption(crypto.Config{Environment: "development"})
	tests := []struct {
		name         string
		currentImage string
		info         *types.VersionInfo
		want         string
		wantErr      string
	}{
		{
			name:         "agent pinned to an older release moves to the newest",
			currentImage: "ghcr.io/getarcaneapp/arcane-agent:v2.8.0",
			info:         &types.VersionInfo{NewestVersion: "v2.9.0"},
			want:         "ghcr.io/getarcaneapp/arcane-agent:v2.9.0",
		},
		{
			name:         "already-current exact version keeps its reference",
			currentImage: "ghcr.io/getarcaneapp/arcane:v2.9.0",
			info:         &types.VersionInfo{NewestVersion: "v2.9.0"},
			want:         "ghcr.io/getarcaneapp/arcane:v2.9.0",
		},
		{
			name:         "older newest release refuses a downgrade",
			currentImage: "ghcr.io/getarcaneapp/arcane:v2.9.0",
			info:         &types.VersionInfo{NewestVersion: "v2.8.0"},
			wantErr:      "downgrade",
		},
		{
			name:         "unresolved newest release aborts an exact-version upgrade",
			currentImage: "ghcr.io/getarcaneapp/arcane:v2.8.0",
			info:         &types.VersionInfo{},
			wantErr:      "could not be resolved",
		},
		{
			name:         "latest channel keeps its reference",
			currentImage: "ghcr.io/getarcaneapp/arcane:latest",
			info:         &types.VersionInfo{NewestVersion: "v2.9.0"},
			want:         "ghcr.io/getarcaneapp/arcane:latest",
		},
		{
			name:         "digest pin moves to the resolved newest digest",
			currentImage: "ghcr.io/getarcaneapp/arcane@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			info:         &types.VersionInfo{NewestDigest: "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
			want:         "ghcr.io/getarcaneapp/arcane@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		},
		{
			name:         "digest pin without a resolved newest digest fails",
			currentImage: "ghcr.io/getarcaneapp/arcane@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			info:         &types.VersionInfo{},
			wantErr:      "digest-pinned",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveSelfUpgradeTargetImage(tt.currentImage, tt.info)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}

	// Both the updater engine and the manual upgrade respell the resolved
	// target from the container's Compose service before the upgrader starts.
	composeTests := []struct {
		files       map[string]string
		name        string
		runtime     string
		target      string
		want        string
		wantCompose string
		wantErr     string
	}{
		{
			name: "unmanaged Compose keeps the runtime spelling", runtime: "getarcaneapp/manager:next",
			target: "docker.io/getarcaneapp/manager:next", want: "getarcaneapp/manager:next",
		},
		{
			name: "Compose spelling repairs a qualified runtime image", runtime: "docker.io/getarcaneapp/manager:next",
			target: "docker.io/getarcaneapp/manager:next", want: "getarcaneapp/manager:next",
			files: map[string]string{
				"compose.yaml":          "services:\n  server:\n    image: example/old:1\n",
				"compose.override.yaml": "services:\n  server:\n    image: getarcaneapp/manager:${TAG}\n",
				".env":                  "TAG=next\n",
			},
			wantCompose: "services:\n  server:\n    image: example/old:1\n",
		},
		{
			name: "release tag change saves Compose", runtime: "getarcaneapp/manager:v1.0.0",
			target: "getarcaneapp/manager:v1.1.0", want: "getarcaneapp/manager:v1.1.0",
			files:       map[string]string{"compose.yaml": "services:\n  server:\n    image: getarcaneapp/manager:v1.0.0\n    profiles: [admin]\n"},
			wantCompose: "services:\n  server:\n    image: getarcaneapp/manager:v1.1.0\n    profiles: [admin]\n",
		},
		{
			name: "override source keeps upgrading without an edit", runtime: "getarcaneapp/manager:v1.0.0",
			target: "docker.io/getarcaneapp/manager:v1.1.0", want: "getarcaneapp/manager:v1.1.0",
			files: map[string]string{
				"compose.yaml":          "services:\n  server:\n    image: example/old:1\n",
				"compose.override.yaml": "services:\n  server:\n    image: getarcaneapp/manager:v1.0.0\n",
			},
			wantCompose: "services:\n  server:\n    image: example/old:1\n",
		},
		{
			name: "conflicting Compose source fails", runtime: "getarcaneapp/manager:v1.0.0",
			target:      "docker.io/getarcaneapp/manager:v1.1.0",
			files:       map[string]string{"compose.yaml": "services:\n  server:\n    image: getarcaneapp/manager:v1.2.0\n"},
			wantCompose: "services:\n  server:\n    image: getarcaneapp/manager:v1.2.0\n", wantErr: "does not match running image",
		},
		{
			name: "digest target is left alone", runtime: "getarcaneapp/manager@sha256:" + strings.Repeat("a", 64),
			target: "getarcaneapp/manager@sha256:" + strings.Repeat("b", 64), want: "getarcaneapp/manager@sha256:" + strings.Repeat("b", 64),
			files: map[string]string{"compose.yaml": "services:\n  server:\n    image: getarcaneapp/manager@sha256:" + strings.Repeat("a", 64) + "\n"},
		},
	}
	for _, tt := range composeTests {
		t.Run(tt.name, func(t *testing.T) {
			db := databaseTesting.New(t)
			directory := t.TempDir()
			t.Setenv("ARCANE_PROJECTS_DIRECTORY", directory)
			settingsEnv, err := settingsInternal.LoadEnv()
			require.NoError(t, err)
			settingsSvc, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
				Ctx:    t.Context(),
				DB:     db,
				Config: &config.Config{},
				Env:    settingsEnv,
			})
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, settingsSvc.Stop(context.WithoutCancel(t.Context()))) })
			require.NoError(t, settingsSvc.UpdateSetting(t.Context(), "projectsDirectory", directory))
			projectPath := filepath.Join(directory, "arcane")
			if len(tt.files) > 0 {
				require.NoError(t, os.MkdirAll(projectPath, 0o755))
				for name, content := range tt.files {
					require.NoError(t, os.WriteFile(filepath.Join(projectPath, name), []byte(content), 0o600))
				}
				require.NoError(t, db.Create(&projectInternal.Project{ID: "project-arcane", Name: "arcane", Path: projectPath}).Error)
			}
			svc := NewService(ServiceParams{
				DB: db,
				ProjectService: projectInternal.NewProjectService(projectInternal.ProjectServiceParams{
					DB:              db,
					SettingsService: settingsSvc,
					DockerService:   newUnreachableDockerService(t),
				}),
			})
			current := mobyContainer.InspectResponse{Config: &mobyContainer.Config{
				Image:  tt.runtime,
				Labels: map[string]string{"com.docker.compose.project": "arcane", "com.docker.compose.service": "server"},
			}}

			got, saveCompose, err := svc.configuredTargetImage(t.Context(), current, tt.target)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.Nil(t, saveCompose)
			} else {
				require.NoError(t, err)
				require.Equal(t, tt.want, got)
			}
			if saveCompose != nil {
				saveCompose(t.Context())
			}
			if tt.wantCompose != "" {
				content, readErr := os.ReadFile(filepath.Join(projectPath, "compose.yaml"))
				require.NoError(t, readErr)
				require.Equal(t, tt.wantCompose, string(content))
			}
		})
	}
}

func TestUpgradeJobResolveResumeAction(t *testing.T) {
	now := time.Now()

	newJob := func(createdAt time.Time, versionAtStart, digestAtStart string) *UpgradeJob {
		job := &UpgradeJob{
			ManagerVersionAtStart: versionAtStart,
			ManagerDigestAtStart:  digestAtStart,
		}
		job.CreatedAt = createdAt
		return job
	}

	tests := []struct {
		name           string
		job            *UpgradeJob
		currentVersion string
		currentDigest  string
		wantStale      bool
		wantManagerOK  bool
	}{
		{
			name:           "stale job is failed regardless of version",
			job:            newJob(now.Add(-2*time.Hour), "1.0.0", "sha256:a"),
			currentVersion: "1.1.0",
			currentDigest:  "sha256:b",
			wantStale:      true,
		},
		{
			name:           "version changed means manager upgraded",
			job:            newJob(now.Add(-5*time.Minute), "1.0.0", "sha256:a"),
			currentVersion: "1.1.0",
			currentDigest:  "sha256:a",
			wantManagerOK:  true,
		},
		{
			name:           "digest changed means manager upgraded (digest-pinned install)",
			job:            newJob(now.Add(-5*time.Minute), "latest", "sha256:a"),
			currentVersion: "latest",
			currentDigest:  "sha256:b",
			wantManagerOK:  true,
		},
		{
			name:           "nothing changed means manager upgrade did not take",
			job:            newJob(now.Add(-5*time.Minute), "1.0.0", "sha256:a"),
			currentVersion: "1.0.0",
			currentDigest:  "sha256:a",
			wantManagerOK:  false,
		},
		{
			name: "unchanged but already on target means force-update succeeded",
			job: func() *UpgradeJob {
				job := newJob(now.Add(-5*time.Minute), "1.0.0", "sha256:a")
				job.ManagerTargetVersion = "v1.0.0"
				return job
			}(),
			currentVersion: "1.0.0",
			currentDigest:  "sha256:a",
			wantManagerOK:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveResumeAction(tt.job, tt.currentVersion, tt.currentDigest, now)

			require.Equal(t, tt.wantStale, got.markStale,
				"markStale = %v, want %v", got.markStale, tt.wantStale)

			require.False(t, !tt.wantStale && got.managerSucceeded != tt.wantManagerOK,
				"managerSucceeded = %v, want %v", got.managerSucceeded, tt.wantManagerOK)
		})
	}
}

func TestUpgradeJobFailedJobMarksUnfinishedResultsFailed(t *testing.T) {
	ctx := t.Context()
	db := databaseTesting.New(t)

	svc := NewService(ServiceParams{
		DB:           db,
		EventService: eventInternal.NewEventService(db, &config.Config{}, nil),
	})
	job := &UpgradeJob{
		Status:   UpgradeJobStatusRunning,
		UserID:   "user-1",
		Username: "arcane",
		Results: UpgradeJobResults{
			{EnvironmentID: "0", EnvironmentName: "Local", Status: UpgradeResultStatusUpdated},
			{EnvironmentID: "remote-1", EnvironmentName: "palladium", Status: UpgradeResultStatusUpdating},
			{EnvironmentID: "remote-2", EnvironmentName: "oracle-cloud", Status: UpgradeResultStatusPending},
			{EnvironmentID: "remote-3", EnvironmentName: "parquetide", Status: UpgradeResultStatusFailed, Error: "already failed"},
		},
	}
	require.NoError(t, db.WithContext(ctx).Create(job).Error)

	reason := "interrupted by manager restart"
	svc.markUpgradeJobFailed(ctx, job, reason)

	var got UpgradeJob
	require.NoError(t, db.WithContext(ctx).First(&got, "id = ?", job.ID).Error)
	require.Equal(t, UpgradeJobStatusFailed, got.Status)
	require.NotNil(t, got.Error)
	require.Equal(t, reason, *got.Error)
	require.NotNil(t, got.CompletedAt)
	require.Len(t, got.Results, 4)

	require.Equal(t, UpgradeResultStatusUpdated, got.Results[0].Status)
	require.Empty(t, got.Results[0].Error)

	require.Equal(t, UpgradeResultStatusFailed, got.Results[1].Status)
	require.Equal(t, reason, got.Results[1].Error)

	require.Equal(t, UpgradeResultStatusFailed, got.Results[2].Status)
	require.Equal(t, reason, got.Results[2].Error)

	require.Equal(t, UpgradeResultStatusFailed, got.Results[3].Status)
	require.Equal(t, "already failed", got.Results[3].Error)
}

func TestAgentAlreadyOnTarget(t *testing.T) {
	tests := []struct {
		name string
		info types.VersionInfo
		want bool
	}{
		{
			name: "update available",
			info: types.VersionInfo{CurrentVersion: "1.2.3", NewestVersion: "v1.3.0", UpdateAvailable: true},
			want: false,
		},
		{
			name: "on newest digest",
			info: types.VersionInfo{CurrentDigest: "sha256:abc", NewestDigest: "sha256:abc"},
			want: true,
		},
		{
			// A mutable tag rebuilt at the same version: the semver track reports no
			// update, but the differing digest means the pull really will replace the
			// image, so this must not be treated as already current.
			name: "same version, rebuilt digest",
			info: types.VersionInfo{
				CurrentVersion: "1.2.3",
				NewestVersion:  "v1.2.3",
				CurrentDigest:  "sha256:old",
				NewestDigest:   "sha256:new",
			},
			want: false,
		},
		{
			// Only one digest resolved, so a rebuild cannot be ruled out: the matching
			// version tag must not be enough on its own.
			name: "same version, remote digest unresolved",
			info: types.VersionInfo{
				CurrentVersion: "1.2.3",
				NewestVersion:  "v1.2.3",
				CurrentDigest:  "sha256:running",
			},
			want: false,
		},
		{
			name: "older version with matching digests on old tag",
			info: types.VersionInfo{
				CurrentVersion: "1.2.3",
				CurrentTag:     "v1.2.3",
				NewestVersion:  "v1.3.0",
				CurrentDigest:  "sha256:old",
				NewestDigest:   "sha256:old",
			},
			want: false,
		},
		{
			name: "channel tag with matching digests ignores manager release target",
			info: types.VersionInfo{
				CurrentVersion: "1.4.0-next.1",
				CurrentTag:     "next",
				NewestVersion:  "v1.3.0",
				CurrentDigest:  "sha256:next",
				NewestDigest:   "sha256:next",
			},
			want: true,
		},
		{
			name: "digest-pinned release tag with matching digests ignores manager release target",
			info: types.VersionInfo{
				CurrentVersion: "1.2.3",
				CurrentTag:     "v1.2.3",
				DigestPinned:   true,
				NewestVersion:  "v1.3.0",
				CurrentDigest:  "sha256:pinned",
				NewestDigest:   "sha256:pinned",
			},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, tt.info.AlreadyOnNewest())
		})
	}
}

func TestResumeUpgradeJobFinalizesManagerWithoutRerunningAgents(t *testing.T) {
	ctx := t.Context()
	db := databaseTesting.New(t)
	versionSettings, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, versionSettings.Stop(context.WithoutCancel(t.Context()))) })
	require.NoError(t, versionSettings.SetBoolSetting(ctx, "updateCheckEnabled", false))

	versionSvc := versionInternal.NewVersionService(versionInternal.VersionServiceParams{
		AppVersion:      "v9.9.9-new",
		DockerService:   newUnreachableDockerService(t),
		SettingsService: versionSettings,
	})
	svc := NewService(ServiceParams{
		DB:             db,
		VersionService: versionSvc,
		EventService:   eventInternal.NewEventService(db, &config.Config{}, nil),
	})
	harness := flowtest.New(t, nil)
	require.NoError(t, svc.RegisterWorkflows(harness.Engine, nil, nil))
	flowtest.AssertDefinitions(t, harness)

	job := &UpgradeJob{
		Status:                UpgradeJobStatusPendingRestart,
		UserID:                "user-1",
		Username:              "arcane",
		ManagerVersionAtStart: "v1.0.0-old",
		Results: UpgradeJobResults{
			{EnvironmentID: "0", EnvironmentName: "Local", Status: UpgradeResultStatusUpdating},
			{EnvironmentID: "remote-1", EnvironmentName: "palladium", Status: UpgradeResultStatusUpdated},
			{EnvironmentID: "remote-2", EnvironmentName: "oracle-cloud", Status: UpgradeResultStatusSkippedOffline},
		},
	}
	require.NoError(t, db.WithContext(ctx).Create(job).Error)

	svc.ResumeUpgradeJobOnStartup(ctx)

	var got UpgradeJob
	require.NoError(t, db.WithContext(ctx).First(&got, "id = ?", job.ID).Error)

	require.Equal(t, UpgradeJobStatusCompleted, got.Status)
	require.NotNil(t, got.CompletedAt)
	require.Len(t, got.Results, 3)

	require.Equal(t, "0", got.Results[0].EnvironmentID)
	require.Equal(t, UpgradeResultStatusUpdated, got.Results[0].Status)
	require.NotEmpty(t, got.Results[0].ToVersion)

	// Remote rows are untouched — proving the agents phase was NOT re-run on resume.
	require.Equal(t, UpgradeResultStatusUpdated, got.Results[1].Status)
	require.Equal(t, UpgradeResultStatusSkippedOffline, got.Results[2].Status)
}

func TestSeedUpgradeResults(t *testing.T) {
	manager := UpgradeJobResult{EnvironmentID: "0", EnvironmentName: "Local", Status: UpgradeResultStatusPending}
	remotes := []remoteAgent{{ID: "a", Name: "palladium"}, {ID: "b", Name: "oracle-cloud"}}
	ids := func(results UpgradeJobResults) []string {
		out := make([]string, len(results))
		for i, r := range results {
			out[i] = r.EnvironmentID
		}
		return out
	}

	tests := []struct {
		name      string
		requested []string
		want      []string
		wantErr   bool
	}{
		{name: "empty selects every environment", requested: nil, want: []string{"0", "a", "b"}},
		{name: "single remote", requested: []string{"b"}, want: []string{"b"}},
		{name: "manager only", requested: []string{"0"}, want: []string{"0"}},
		{name: "unknown environment", requested: []string{"a", "missing"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := seedUpgradeResults(tt.requested, manager, remotes)
			if tt.wantErr {
				require.ErrorIs(t, err, common.ErrValidation)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, ids(got))
			require.Equal(t, UpgradeResultStatusPending, got[len(got)-1].Status)
		})
	}
}

func newSettingsDockerService(t *testing.T, dockerClient *mobyClient.Client) *dockerInternal.DockerClientService {
	t.Helper()

	db := databaseTesting.New(t)
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })
	return dockerInternal.NewDockerClientService(t.Context(), db, settingsService, dockerInternal.ClientServiceOptions{}).WithClient(dockerClient)
}
