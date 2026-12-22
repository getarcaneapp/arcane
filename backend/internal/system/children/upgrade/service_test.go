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
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/sys/crypto"
	"kit.getarcane.app/updater"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	groupInternal "getarcane.dev/arcane/v3/internal/group"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	"getarcane.dev/arcane/v3/internal/scheduler/flow/flowtest"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	versionInternal "getarcane.dev/arcane/v3/internal/version"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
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
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method != http.MethodGet:
			t.Errorf("unexpected Docker request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusMethodNotAllowed)
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			_, _ = io.WriteString(w, "[]")
		default:
			_, _ = io.WriteString(w, `{"Id":"arcane","Config":{"Labels":{"com.getarcaneapp.arcane":"true","com.docker.swarm.service.id":"svc"}}}`)
		}
	}))
	defer server.Close()
	client, err := mobyClient.New(mobyClient.WithHost("tcp://"+strings.TrimPrefix(server.URL, "http://")), mobyClient.WithAPIVersion("1.47"))
	require.NoError(t, err)
	s := &Service{dockerService: newSettingsDockerService(t, client)}

	available, err := s.CanUpgrade(t.Context())
	require.False(t, available)
	require.ErrorContains(t, err, "docker service update")

	_, err = s.TriggerUpgradeViaCLI(t.Context(), types.Actor{}, updater.SelfUpdateTarget{ContainerID: "arcane"})
	require.ErrorIs(t, err, common.ErrConflict)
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
			name:         "minor channel keeps its reference",
			currentImage: "ghcr.io/getarcaneapp/arcane:v2.9",
			info:         &types.VersionInfo{NewestVersion: "v2.9.1"},
			want:         "ghcr.io/getarcaneapp/arcane:v2.9",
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
			gormDB, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
			require.NoError(t, err)
			db := &database.DB{DB: gormDB}
			require.NoError(t, db.AutoMigrate(&projectInternal.Project{}, &projectInternal.ProjectRevision{}, &settingsInternal.SettingVariable{}))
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

func TestUpsertPendingResult(t *testing.T) {
	job := &UpgradeJob{
		Results: UpgradeJobResults{
			{EnvironmentID: "0", EnvironmentName: "Local", Status: UpgradeResultStatusUpdated},
			{EnvironmentID: "abc", EnvironmentName: "palladium", Status: UpgradeResultStatusPending},
		},
	}
	{

		idx := upsertPendingResult(job, "abc", "palladium")
		require.Equal(t, 1, idx,
			"existing env index = %d, want 1", idx)
	}

	require.Len(t, job.Results, 2,
		"results grew to %d, want 2", len(job.Results))

	// A missing environment (seeding raced or a new env was registered) appends a
	// fresh pending row and returns the new index.
	idx := upsertPendingResult(job, "xyz", "oracle-cloud")

	require.Equal(t, 2, idx,
		"new env index = %d, want 2", idx)

	require.Len(t, job.Results, 3,
		"results = %d, want 3", len(job.Results))

	got := job.Results[2]

	require.False(t, got.EnvironmentID != "xyz" || got.EnvironmentName != "oracle-cloud",
		"appended row = %+v, want id=xyz name=oracle-cloud", got)

	require.Equal(t, UpgradeResultStatusPending, got.Status,
		"appended row status = %q, want pending", got.Status)
}

func TestUpgradeJobFailedJobMarksUnfinishedResultsFailed(t *testing.T) {
	ctx := t.Context()
	gormDB, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)

	db := &database.DB{DB: gormDB}
	require.NoError(t, db.AutoMigrate(&UpgradeJob{}, &eventInternal.Event{}))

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

func TestUpgradeJobFinalizesUpToDateManagerWithoutRestart(t *testing.T) {
	ctx := t.Context()
	gormDB, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)

	db := &database.DB{DB: gormDB}
	require.NoError(t, db.AutoMigrate(&UpgradeJob{}, &eventInternal.Event{}))

	svc := NewService(ServiceParams{
		DB:           db,
		EventService: eventInternal.NewEventService(db, &config.Config{}, nil),
	})
	job := &UpgradeJob{
		Status:                UpgradeJobStatusPendingRestart,
		UserID:                "user-1",
		Username:              "arcane",
		ManagerVersionAtStart: "v1.0.0",
		Results: UpgradeJobResults{
			{
				EnvironmentID: "0", EnvironmentName: "Local", Status: UpgradeResultStatusUpdating, FromVersion: "v1.0.0",
				Stage: UpgradeStageReconnecting, StageStartedAt: new(time.Now()),
			},
			{EnvironmentID: "remote-1", EnvironmentName: "palladium", Status: UpgradeResultStatusUpToDate},
		},
	}
	require.NoError(t, db.WithContext(ctx).Create(job).Error)

	svc.finalizeUpgradeJob(ctx, job, UpgradeResultStatusUpToDate, "v1.0.0")

	var got UpgradeJob
	require.NoError(t, db.WithContext(ctx).First(&got, "id = ?", job.ID).Error)

	require.Equal(t, UpgradeJobStatusCompleted, got.Status)
	require.NotNil(t, got.CompletedAt)
	require.Nil(t, got.Error)

	require.Equal(t, "0", got.Results[0].EnvironmentID)
	require.Equal(t, UpgradeResultStatusUpToDate, got.Results[0].Status)
	require.Equal(t, "v1.0.0", got.Results[0].ToVersion)
	require.Empty(t, got.Results[0].Error)
	require.Equal(t, UpgradeResultStatusUpToDate, got.Results[1].Status)
	require.Empty(t, got.Results[0].Stage)
	require.Nil(t, got.Results[0].StageStartedAt)
}

// Each stage change is persisted immediately so the status endpoint shows live
// progress; re-entering the current stage must not restart its clock.
func TestUpgradeJobStageChangesPersist(t *testing.T) {
	ctx := t.Context()
	gormDB, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)

	db := &database.DB{DB: gormDB}
	require.NoError(t, db.AutoMigrate(&UpgradeJob{}))

	svc := NewService(ServiceParams{
		DB: db,
	})
	job := &UpgradeJob{
		Status: UpgradeJobStatusRunning,
		Results: UpgradeJobResults{
			{EnvironmentID: "remote-1", EnvironmentName: "palladium", Status: UpgradeResultStatusUpdating},
		},
	}
	require.NoError(t, db.WithContext(ctx).Create(job).Error)

	svc.setUpdateStage(ctx, job, 0, UpgradeStageChecking)
	started := job.Results[0].StageStartedAt
	require.NotNil(t, started)
	require.WithinDuration(t, time.Now(), *started, time.Second)

	svc.setUpdateStage(ctx, job, 0, UpgradeStageChecking)
	require.Same(t, started, job.Results[0].StageStartedAt)

	svc.setUpdateStage(ctx, job, 0, UpgradeStageStarting)
	var got UpgradeJob
	require.NoError(t, db.WithContext(ctx).First(&got, "id = ?", job.ID).Error)
	require.Equal(t, UpgradeStageStarting, got.Results[0].Stage)
	require.NotNil(t, got.Results[0].StageStartedAt)
	require.NotSame(t, started, job.Results[0].StageStartedAt)
}

func TestAgentAlreadyOnTarget(t *testing.T) {
	tests := []struct {
		name string
		info types.VersionInfo
		want bool
	}{
		{
			name: "on newest version",
			info: types.VersionInfo{CurrentVersion: "1.2.3", NewestVersion: "v1.2.3"},
			want: true,
		},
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
			name: "inconclusive check resolves nothing",
			info: types.VersionInfo{CurrentVersion: "1.2.3"},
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
	gormDB, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)

	db := &database.DB{DB: gormDB}
	require.NoError(t, db.AutoMigrate(&UpgradeJob{}, &eventInternal.Event{}, &settingsInternal.SettingVariable{}))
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
	harness.Start(t)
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

func TestStreamProgressServesRetainedRunBeforeLogReplay(t *testing.T) {
	svc := NewService(ServiceParams{})
	svc.progress.start("v1.0.0", "v1.1.0")
	svc.progress.emit(types.UpgradeProgressEventLog, 10, "Pulling fs layer")
	svc.progress.finish("pull upgrader image: denied")

	var got []types.UpgradeProgressEvent
	svc.StreamProgress(t.Context(), func(event types.UpgradeProgressEvent) bool {
		got = append(got, event)
		return true
	})
	require.Len(t, got, 2)
	require.Equal(t, "Pulling fs layer", got[0].Message)
	require.Equal(t, types.UpgradeProgressEventDone, got[1].Type)
	require.Equal(t, "pull upgrader image: denied", got[1].Message)
}

func TestFollowUpgraderKeepsFeedActiveWhenLogsFail(t *testing.T) {
	svc := NewService(ServiceParams{
		DockerService: newUnreachableDockerService(t),
	})
	svc.progress.start("v1.0.0", "v1.1.0")
	_, live, _, unsubscribe := svc.progress.subscribe()
	defer unsubscribe()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go svc.followUpgrader(ctx, "missing-upgrader")

	select {
	case update := <-live:
		require.Equal(t, types.UpgradeProgressEventLog, update.Type)
		require.Contains(t, update.Message, "logs are unavailable")
	case <-time.After(5 * time.Second):
		t.Fatal("expected a logs-unavailable event")
	}
	select {
	case update := <-live:
		t.Fatalf("feed must stay active until the upgrader exit is settled, got %+v", update)
	case <-time.After(300 * time.Millisecond):
	}

	cancel()
	select {
	case update := <-live:
		require.Equal(t, types.UpgradeProgressEventDone, update.Type)
		require.NotEmpty(t, update.Message)
	case <-time.After(5 * time.Second):
		t.Fatal("expected the feed to finish once the follow ended")
	}
}

func TestProgressSinkReplaysWithoutDuplicatingLogs(t *testing.T) {
	ctx := t.Context()
	gormDB, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	db := &database.DB{DB: gormDB}
	require.NoError(t, db.AutoMigrate(&UpgradeJob{}))

	svc := NewService(ServiceParams{
		DB: db,
	})
	job := &UpgradeJob{
		Status: UpgradeJobStatusRunning,
		Results: UpgradeJobResults{
			{EnvironmentID: "remote-1", EnvironmentName: "palladium", Status: UpgradeResultStatusUpdating, Logs: []string{"checked"}},
		},
	}
	require.NoError(t, db.WithContext(ctx).Create(job).Error)

	logEvent := func(message string, replay bool) types.UpgradeProgressEvent {
		return types.UpgradeProgressEvent{
			Type:    types.UpgradeProgressEventLog,
			Message: message,
			Replay:  replay,
		}
	}
	sink := &progressSink{service: svc, job: job, index: 0}
	sink.apply(ctx, logEvent("pulling", true))
	sink.apply(ctx, logEvent("live", false))
	sink.replaying = false
	for _, message := range []string{"pulling", "live", "restarted"} {
		sink.apply(ctx, logEvent(message, true))
	}
	require.Equal(t, []string{"checked", "pulling", "live", "restarted"}, job.Results[0].Logs)

	replace := &progressSink{service: svc, job: job, index: 0, baseSet: true}
	replace.apply(ctx, logEvent("from file", true))
	require.Equal(t, []string{"from file"}, job.Results[0].Logs)
}

func TestManagerOnlyUpgradeJobReachesManagerStep(t *testing.T) {
	ctx := t.Context()
	gormDB, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	db := &database.DB{DB: gormDB}
	require.NoError(t, db.AutoMigrate(&UpgradeJob{}))

	svc := NewService(ServiceParams{
		DB: db,
	})
	harness := flowtest.New(t, nil)
	require.NoError(t, svc.RegisterWorkflows(harness.Engine, nil, nil))
	harness.Start(t)
	flowtest.AssertDefinitions(t, harness)

	job := &UpgradeJob{
		Status: UpgradeJobStatusCompleted,
		Results: UpgradeJobResults{
			{EnvironmentID: "0", EnvironmentName: "Local", Status: UpgradeResultStatusUpdated},
		},
	}
	require.NoError(t, db.WithContext(ctx).Create(job).Error)

	instanceID, err := svc.flow.Submit(ctx, svc.upgradeJobWorkflow, upgradeJobInput{JobID: job.ID}, activity.StartRequest{})
	require.NoError(t, err)
	waitCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	outcome, err := svc.flow.Wait(waitCtx, svc.upgradeJobWorkflow, instanceID)
	require.NoError(t, err)
	require.Equal(t, types.RunStatusSucceeded, outcome.Status)
	require.Equal(t, "Upgrade job finished; completed", outcome.Message)
}

func TestAcquireAgentSlotHonorsParallelSetting(t *testing.T) {
	ctx := t.Context()
	gormDB, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)

	db := &database.DB{DB: gormDB}
	require.NoError(t, db.AutoMigrate(&settingsInternal.SettingVariable{}))
	settingsSvc, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsSvc.Stop(context.WithoutCancel(t.Context()))) })
	require.NoError(t, settingsSvc.SetIntSetting(ctx, "upgradeMaxParallelAgents", 1))

	svc := NewService(ServiceParams{
		DB:              db,
		SettingsService: settingsSvc,
	})
	release := svc.acquireAgentSlot(ctx)

	waitCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	svc.acquireAgentSlot(waitCtx)()
	svc.agentSlotsMu.Lock()
	require.Equal(t, 1, svc.activeAgents)
	svc.agentSlotsMu.Unlock()

	acquired := make(chan func(), 1)
	go func() {
		acquired <- svc.acquireAgentSlot(ctx)
	}()
	release()
	select {
	case next := <-acquired:
		next()
	case <-time.After(time.Second):
		t.Fatal("waiting upgrade did not get the released slot")
	}

	require.NoError(t, settingsSvc.SetIntSetting(ctx, "upgradeMaxParallelAgents", 2))
	first := svc.acquireAgentSlot(ctx)
	second := svc.acquireAgentSlot(ctx)
	svc.agentSlotsMu.Lock()
	require.Equal(t, 2, svc.activeAgents)
	svc.agentSlotsMu.Unlock()
	first()
	second()
}

func newSettingsDockerService(t *testing.T, dockerClient *mobyClient.Client) *dockerInternal.DockerClientService {
	t.Helper()

	gormDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, gormDB.AutoMigrate(&settingsInternal.SettingVariable{}))
	db := &database.DB{DB: gormDB}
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

func TestAggregateUpgradeChecksKeepsEnvironmentBreakdown(t *testing.T) {
	bodies := map[string]types.UpgradeCheckResult{
		"a": {CanUpgrade: true, Message: "System can be upgraded"},
		"b": {Error: true, Message: "Failed to check for updates: docker socket is not accessible"},
	}
	ctx := httpx.WithEnvironmentScope(t.Context(), &httpx.EnvironmentScope{
		IDs:     []string{"a", "b", "c"},
		Request: httptest.NewRequest(http.MethodGet, "/api/agents/a,b,c/system/upgrade/check", http.NoBody),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, ok := bodies[strings.Split(strings.TrimPrefix(r.URL.Path, "/api/agents/"), "/")[0]]
			if !ok {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"detail":"environment offline"}`))
				return
			}
			_ = json.MarshalWrite(w, body)
		}),
		Resolve: func(_ context.Context, id string) (types.EnvironmentRef, error) {
			return types.EnvironmentRef{ID: id, Name: "Env " + id}, nil
		},
	})

	body, err := (&Service{}).AggregateUpgradeChecks(ctx)
	require.NoError(t, err)

	require.False(t, body.CanUpgrade)
	require.False(t, body.Error)
	require.Equal(t, []types.EnvironmentData[types.UpgradeCheckResult]{
		{Environment: types.EnvironmentRef{ID: "a", Name: "Env a"}, Data: bodies["a"]},
		{Environment: types.EnvironmentRef{ID: "b", Name: "Env b"}, Data: bodies["b"]},
	}, body.Environments)
	require.Equal(t, []types.EnvironmentFailure{{Environment: types.EnvironmentRef{ID: "c", Name: "c"}, Message: "environment offline"}}, body.FailedEnvironments)
}

func TestUpgradeDataMountsWindowsContainer(t *testing.T) {
	t.Run("named volume", func(t *testing.T) {
		current := mobyContainer.InspectResponse{
			Platform: "windows",
			Mounts: []mobyContainer.MountPoint{
				{Type: mobyMount.TypeNamedPipe, Source: `\\.\pipe\docker_engine`, Destination: `\\.\pipe\docker_engine`},
				{Type: mobyMount.TypeVolume, Name: "arcane-agent-data", Destination: `c:\app\data`, RW: true},
			},
		}
		binds, mounts := upgradeDataMounts(current)
		require.Equal(t, []string{`arcane-agent-data:C:\app\data`}, binds)
		require.Empty(t, mounts)
	})

	t.Run("read-only forward-slash destination", func(t *testing.T) {
		current := mobyContainer.InspectResponse{
			Platform: "windows",
			Mounts: []mobyContainer.MountPoint{
				{Type: mobyMount.TypeVolume, Name: "arcane-agent-data", Destination: "C:/app/data/", RW: false},
			},
		}
		binds, mounts := upgradeDataMounts(current)
		require.Equal(t, []string{`arcane-agent-data:C:\app\data:ro`}, binds)
		require.Empty(t, mounts)
	})
}

func TestUpgradeDataMountsLinuxContainer(t *testing.T) {
	current := mobyContainer.InspectResponse{
		Platform: "linux",
		Mounts:   []mobyContainer.MountPoint{{Type: mobyMount.TypeVolume, Name: "arcane-data", Destination: "/app/data", RW: true}},
	}
	binds, mounts := upgradeDataMounts(current)
	require.Empty(t, binds)
	require.Equal(t, []mobyMount.Mount{{
		Type:   mobyMount.TypeVolume,
		Source: "arcane-data",
		Target: "/app/data",
	}}, mounts)
}

func TestUpgradeJobSkipsUpToDateManager(t *testing.T) {
	ctx := t.Context()
	gormDB, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	db := &database.DB{DB: gormDB}
	require.NoError(t, db.AutoMigrate(
		&UpgradeJob{},
		&eventInternal.Event{},
		&settingsInternal.SettingVariable{},
		&userInternal.User{},
		&roleInternal.Role{},
		&roleInternal.UserRoleAssignment{},
		&groupInternal.GroupMember{},
		&groupInternal.GroupRoleAssignment{},
	))

	roleSvc := roleInternal.NewRoleService(db)
	require.NoError(t, roleSvc.EnsureBuiltInRoles(ctx))
	require.NoError(t, db.WithContext(ctx).Create(&userInternal.User{BaseModel: database.BaseModel{ID: "user-1"}, Username: "arcane"}).Error)
	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, "user-1", roleInternal.RoleAssignmentSourceManual, []roleInternal.UserRoleAssignment{
		{RoleID: authz.BuiltInRoleAdmin},
	}))

	settingsSvc, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsSvc.Stop(context.WithoutCancel(t.Context()))) })
	require.NoError(t, settingsSvc.SetBoolSetting(ctx, "updateCheckEnabled", true))

	versionSvc := versionInternal.NewVersionService(versionInternal.VersionServiceParams{
		HTTPClient: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"tag_name":"v1.2.3"}`)),
				Request:    req,
			}, nil
		})},
		AppVersion:      "1.2.3",
		DockerService:   newUnreachableDockerService(t),
		SettingsService: settingsSvc,
	})
	svc := NewService(ServiceParams{
		DB:             db,
		VersionService: versionSvc,
		EventService:   eventInternal.NewEventService(db, &config.Config{}, nil),
	})
	harness := flowtest.New(t, nil)
	require.NoError(t, svc.RegisterWorkflows(harness.Engine, nil, roleSvc))
	harness.Start(t)

	job := &UpgradeJob{
		Status:                UpgradeJobStatusRunning,
		UserID:                "user-1",
		Username:              "arcane",
		ManagerVersionAtStart: "1.2.3",
		Results: UpgradeJobResults{
			{EnvironmentID: "0", EnvironmentName: "Local", Status: UpgradeResultStatusPending, FromVersion: "1.2.3"},
		},
	}
	require.NoError(t, db.WithContext(ctx).Create(job).Error)

	instanceID, err := svc.flow.Submit(ctx, svc.upgradeJobWorkflow, upgradeJobInput{JobID: job.ID}, activity.StartRequest{})
	require.NoError(t, err)
	waitCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	outcome, err := svc.flow.Wait(waitCtx, svc.upgradeJobWorkflow, instanceID)
	require.NoError(t, err)
	require.Equal(t, types.RunStatusSucceeded, outcome.Status)

	var got UpgradeJob
	require.NoError(t, db.WithContext(ctx).First(&got, "id = ?", job.ID).Error)
	require.Equal(t, UpgradeJobStatusCompleted, got.Status)
	require.Len(t, got.Results, 1)
	require.Equal(t, UpgradeResultStatusUpToDate, got.Results[0].Status)
	require.Equal(t, "v1.2.3", got.Results[0].ToVersion)
}
