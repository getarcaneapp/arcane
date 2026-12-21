package scheduler

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/docker"
	"kit.getarcane.app/docker/compat"

	apnsInternal "getarcane.dev/arcane/v3/internal/apns"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	notificationInternal "getarcane.dev/arcane/v3/internal/notification"
	podmanInternal "getarcane.dev/arcane/v3/internal/podman"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	francistest "getarcane.dev/arcane/v3/pkg/francis/testing"
	"getarcane.dev/types/v3"
)

func newTestAutoHealJob() *AutoHealJob {
	return &AutoHealJob{
		restarts: make(map[string]*restartRecord),
	}
}

func TestAutoHeal_FilterCandidates_SkipsSelfContainer(t *testing.T) {
	job := newTestAutoHealJob()

	selfFullID := "407163929c492b5c4b01a3981f5de4774c37aa8300bd214b4d62412a3dc56468"
	containers := []mobyContainer.Summary{
		{ID: selfFullID, Names: []string{"/arcane"}},
		{ID: "aaaabbbbccccddddeeeeffff0000111122223333444455556666777788889999", Names: []string{"/other"}},
	}

	// Hostname-based detection yields the short 12-char ID.
	candidates := job.filterCandidates(containers, settingsInternal.ContainerSelection{}, selfFullID[:12])
	require.Len(t, candidates, 1)
	require.Equal(t, "/other", candidates[0].Names[0])

	// cgroup/mountinfo-based detection yields the full ID.
	candidates = job.filterCandidates(containers, settingsInternal.ContainerSelection{}, selfFullID)
	require.Len(t, candidates, 1)
	require.Equal(t, "/other", candidates[0].Names[0])

	// Outside Docker no self ID is detected and the guard is a no-op.
	candidates = job.filterCandidates(containers, settingsInternal.ContainerSelection{}, "")
	require.Len(t, candidates, 2)
}

func TestAutoHeal_ProcessCandidate_SkipsQuadletContainers(t *testing.T) {
	job := &AutoHealJob{
		guardQuadletManaged: func(context.Context, map[string]string) error { return common.ErrContainerQuadletManaged },
		restarts:            make(map[string]*restartRecord),
		inspectContainerFn: func(context.Context, *mobyClient.Client, string) (mobyContainer.InspectResponse, error) {
			t.Fatal("quadlet-managed containers must not be inspected")
			return mobyContainer.InspectResponse{}, nil
		},
		restartContainerFn: func(context.Context, *mobyClient.Client, string) error {
			t.Fatal("quadlet-managed containers must not be restarted")
			return nil
		},
	}

	target, err := job.processCandidate(t.Context(), nil, mobyContainer.Summary{
		ID:     "quadlet-id",
		Names:  []string{"/web"},
		Labels: map[string]string{types.PodmanSystemdUnitLabel: "web.service"},
	}, 5, 30*time.Minute, 30)
	require.NoError(t, err)
	require.Equal(t, types.TargetOutcome{
		ResourceType: "container",
		ID:           "quadlet-id",
		Status:       types.RunStatusSkipped,
		Message:      "managed by systemd unit web.service; its Restart= policy owns recovery",
	}, target)
}

func TestAutoHeal_ReserveRestartSlot_UnderLimit(t *testing.T) {
	job := newTestAutoHealJob()

	for range 5 {
		_, reserved := job.reserveRestartSlot("container-1", 5, 30*time.Minute)
		require.True(t, reserved)
	}
}

func TestAutoHeal_ReserveRestartSlot_AtLimit(t *testing.T) {
	job := newTestAutoHealJob()

	for range 5 {
		job.reserveRestartSlot("container-1", 5, 30*time.Minute)
	}

	_, reserved := job.reserveRestartSlot("container-1", 5, 30*time.Minute)
	require.False(t, reserved)
}

func TestAutoHeal_ReserveRestartSlot_WindowExpiry(t *testing.T) {
	job := &AutoHealJob{
		restarts: map[string]*restartRecord{
			"container-1": {timestamps: slices.Repeat([]time.Time{time.Now().Add(-31 * time.Minute)}, 5)},
		},
	}

	_, reserved := job.reserveRestartSlot("container-1", 5, 30*time.Minute)
	require.True(t, reserved)
}

func TestAutoHeal_ReserveRestartSlot_MixedTimestamps(t *testing.T) {
	job := &AutoHealJob{
		restarts: map[string]*restartRecord{
			"container-1": {timestamps: slices.Repeat([]time.Time{time.Now().Add(-31 * time.Minute)}, 3)},
		},
	}

	for range 5 {
		_, reserved := job.reserveRestartSlot("container-1", 5, 30*time.Minute)
		require.True(t, reserved)
	}

	_, reserved := job.reserveRestartSlot("container-1", 5, 30*time.Minute)
	require.False(t, reserved)
}

func TestAutoHeal_ReserveRestartSlot_DifferentContainers(t *testing.T) {
	job := newTestAutoHealJob()

	for range 5 {
		job.reserveRestartSlot("container-1", 5, 30*time.Minute)
	}

	_, reserved := job.reserveRestartSlot("container-1", 5, 30*time.Minute)
	require.False(t, reserved)

	_, reserved = job.reserveRestartSlot("container-2", 5, 30*time.Minute)
	require.True(t, reserved)
}

func TestAutoHeal_ShouldSchedule(t *testing.T) {
	ctx := t.Context()
	_, settingsSvc, _ := setupAnalyticsStateServices(t)
	job, err := NewAutoHealJob(AutoHealJobParams{
		DockerClientService: &dockerInternal.DockerClientService{},
		SettingsService:     settingsSvc,
	})
	require.NoError(t, err)

	require.False(t, job.ShouldSchedule(ctx))

	require.NoError(t, settingsSvc.SetBoolSetting(ctx, "autoHealEnabled", true))
	require.True(t, job.ShouldSchedule(ctx))
}

func TestAutoHeal_Run_UsesBoundedConcurrency(t *testing.T) {
	ctx := t.Context()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&settingsInternal.SettingVariable{}, &eventInternal.Event{}, &notificationInternal.NotificationSettings{}, &environmentInternal.Environment{}))
	wrappedDB := &database.DB{DB: db}

	settingsSvc, err := newSettingsServiceForTest(t, ctx, wrappedDB)
	require.NoError(t, err)
	require.NoError(t, settingsSvc.SetBoolSetting(ctx, "autoHealEnabled", true))
	require.NoError(t, settingsSvc.UpdateSetting(ctx, "autoHealExcludedContainers", "skip-me"))

	runtime := francistest.New(t)
	gate := runs.NewAdmission(runtime.Service(), t.Name())
	require.NoError(t, gate.Register(runtime))
	francistest.Start(t, runtime)

	cfg := &config.Config{}
	eventSvc := eventInternal.NewEventService(wrappedDB, cfg, nil)
	job, err := NewAutoHealJob(AutoHealJobParams{
		PodmanService: podmanInternal.NewService(podmanInternal.Config{
			Engine: func(context.Context) (compat.EngineCompatibilityInfo, error) {
				return compat.EngineCompatibilityInfo{Name: "docker"}, nil
			},
			Host:         func() (string, error) { return "unix:///var/run/docker.sock", nil },
			ProbeTimeout: func() time.Duration { return time.Second },
		}),
		SettingsService: settingsSvc,
		EventService:    eventSvc,
		NotificationService: notificationInternal.NewNotificationService(notificationInternal.NotificationServiceParams{
			DB:     wrappedDB,
			Config: cfg,
			EnvironmentSvc: environmentInternal.NewEnvironmentService(environmentInternal.EnvironmentServiceParams{
				DB:              wrappedDB,
				EventService:    eventSvc,
				SettingsService: settingsSvc,
			}),
			EventSvc: eventSvc,
			APNSSvc: apnsInternal.NewApnsService(apnsInternal.ApnsServiceParams{
				LifecycleCtx:    ctx,
				DB:              wrappedDB,
				Config:          cfg,
				SettingsService: settingsSvc,
				EventService:    eventSvc,
			}),
			SettingsService: settingsSvc,
		}),
		AdmissionGate: gate,
	})
	require.NoError(t, err)
	job.getDockerClientFn = func(context.Context) (*mobyClient.Client, error) { return nil, nil }
	job.updaterStatus = func() types.UpdaterStatus {
		return types.UpdaterStatus{ContainerIds: []string{"c4"}, ProjectIds: []string{"stack"}}
	}
	job.listContainers = func(ctx context.Context, dockerClient *mobyClient.Client) ([]mobyContainer.Summary, error) {
		return []mobyContainer.Summary{
			{ID: "c1", Names: []string{"/one"}, Labels: map[string]string{types.PodmanSystemdUnitLabel: "gone.service"}},
			{ID: "c2", Names: []string{"/two"}},
			{ID: "c3", Names: []string{"/three"}, Labels: map[string]string{docker.ComposeProjectLabelKey: "stack"}},
			{ID: "c4", Names: []string{"/four"}},
			{ID: "c5", Names: []string{"/five"}},
			{ID: "c6", Names: []string{"/six"}},
			{ID: "skip", Names: []string{"/skip-me"}},
		}, nil
	}

	var current atomic.Int32
	var maxConcurrent atomic.Int32
	var restartMu sync.Mutex
	var restarted []string

	job.inspectContainerFn = func(ctx context.Context, dockerClient *mobyClient.Client, containerID string) (mobyContainer.InspectResponse, error) {
		active := current.Add(1)
		for {
			maxSeen := maxConcurrent.Load()
			if active <= maxSeen || maxConcurrent.CompareAndSwap(maxSeen, active) {
				break
			}
		}
		defer current.Add(-1)

		time.Sleep(40 * time.Millisecond)

		switch containerID {
		case "c5":
			return mobyContainer.InspectResponse{State: &mobyContainer.State{}}, nil
		case "c6":
			return mobyContainer.InspectResponse{State: &mobyContainer.State{Health: &mobyContainer.Health{Status: mobyContainer.Healthy}}}, nil
		default:
			return mobyContainer.InspectResponse{State: &mobyContainer.State{Health: &mobyContainer.Health{Status: mobyContainer.Unhealthy}}}, nil
		}
	}
	job.restartContainerFn = func(ctx context.Context, dockerClient *mobyClient.Client, containerID string) error {
		restartMu.Lock()
		defer restartMu.Unlock()
		restarted = append(restarted, containerID)
		return nil
	}

	_, runErr1 := job.Run(ctx)
	require.NoError(t, runErr1)

	require.Greater(t, maxConcurrent.Load(), int32(1))
	require.LessOrEqual(t, maxConcurrent.Load(), int32(autoHealInspectConcurrency))
	// c4 is mid-update and c3 belongs to a project being updated, so both are left to the updater.
	require.ElementsMatch(t, []string{"c1", "c2"}, restarted)
}
