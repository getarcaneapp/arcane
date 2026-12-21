package updater

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/italypaleale/francis/builtin/workflow"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyAuthConfig "github.com/moby/moby/api/pkg/authconfig"
	mobyContainer "github.com/moby/moby/api/types/container"
	mobyImage "github.com/moby/moby/api/types/image"
	mobyRegistry "github.com/moby/moby/api/types/registry"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"
	"kit.getarcane.app/updater"
	"kit.getarcane.app/updater/labels"
	"kit.getarcane.app/updater/refs"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	apnsInternal "getarcane.dev/arcane/v3/internal/apns"
	buildInternal "getarcane.dev/arcane/v3/internal/build"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	gitrepoInternal "getarcane.dev/arcane/v3/internal/gitrepo"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	notificationInternal "getarcane.dev/arcane/v3/internal/notification"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	"getarcane.dev/arcane/v3/internal/scheduler/flow/flowtest"
	"getarcane.dev/arcane/v3/internal/scheduler/jobcontext"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	vulnerabilityInternal "getarcane.dev/arcane/v3/internal/vulnerability"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/arcane/v3/pkg/notifications"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type (
	fakeDockerClientProvider struct {
		client any
	}

	fakeImagePuller struct {
		fail   map[string]error
		pulled []string
	}

	fakeRunRecorder struct {
		results []updater.ResourceResult
	}

	fakeSettingsProvider struct{}

	fakeUsedImageCollector struct {
		images map[string]struct{}
	}

	fakeProjectUpdater struct {
		projects     map[string]updater.ComposeProject
		updateErrs   map[string]error
		imageChanges map[string]map[string]updater.ServiceImageChange
		calls        []string
	}

	mockSystemUpgradeService struct {
		triggerError   error
		capturedUser   *types.Actor
		capturedTarget *updater.SelfUpdateTarget
		triggerCalled  bool
	}

	projectCheckRegistry struct{}

	fakeVulnerabilityScanner struct {
		result  *types.VulnerabilityScanResult
		err     error
		scanned []string
	}

	gateDockerCalls struct {
		present map[string]bool
		pulls   []string
		tags    []string
		removed []string
		mu      sync.Mutex
	}

	fakeSkippedWorkflowTask struct {
		workflow.Task
	}
)

func newUnreachableDockerService(t *testing.T) *dockerInternal.DockerClientService {
	t.Helper()

	return newSettingsDockerService(t, func() *mobyClient.Client {
		cli, _ := mobyClient.New(mobyClient.WithHost("tcp://127.0.0.1:1"), mobyClient.WithAPIVersion("1.41"))
		return cli
	}())
}

func (f fakeDockerClientProvider) DockerClient(context.Context) (*mobyClient.Client, error) {
	cli, _ := f.client.(*mobyClient.Client)
	if cli == nil {
		return nil, errors.New("docker client unavailable")
	}
	return cli, nil
}

func (f *fakeImagePuller) PullImage(_ context.Context, imageRef string, _ io.Writer) error {
	f.pulled = append(f.pulled, imageRef)
	if f.fail == nil {
		return nil
	}
	return f.fail[imageRef]
}

func (f *fakeRunRecorder) RecordUpdateRun(_ context.Context, result updater.ResourceResult) error {
	f.results = append(f.results, result)
	return nil
}

func (fakeSettingsProvider) ExcludedContainers(context.Context) ([]string, error) {
	return nil, nil
}

func (f fakeUsedImageCollector) UsedImages(context.Context) (map[string]struct{}, error) {
	return f.images, nil
}

func (f *fakeProjectUpdater) ProjectByComposeName(_ context.Context, composeName string) (updater.ComposeProject, error) {
	if localProject, ok := f.projects[composeName]; ok {
		return localProject, nil
	}
	return updater.ComposeProject{}, errors.New("project not found")
}

func (f *fakeProjectUpdater) UpdateServices(_ context.Context, projectID string, services []string) error {
	f.calls = append(f.calls, projectID+":"+strings.Join(services, ","))
	if f.updateErrs == nil {
		return nil
	}
	return f.updateErrs[projectID]
}

func (f *fakeProjectUpdater) UpdateServiceImages(_ context.Context, projectID string, changes map[string]updater.ServiceImageChange) error {
	if f.imageChanges == nil {
		f.imageChanges = map[string]map[string]updater.ServiceImageChange{}
	}
	f.imageChanges[projectID] = changes
	services := slices.Sorted(maps.Keys(changes))
	f.calls = append(f.calls, projectID+":"+strings.Join(services, ","))
	return f.updateErrs[projectID]
}

func newUpdaterApplyPendingDockerServer(
	t *testing.T,
	containers []mobyContainer.Summary,
	verificationByService map[string][]mobyContainer.Summary,
	inspectByID map[string]mobyContainer.InspectResponse,
	imageInspectByRef map[string]mobyImage.InspectResponse,
) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			_, _ = io.WriteString(w, "OK")
		case strings.HasSuffix(r.URL.Path, "/version"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, map[string]string{
				"ApiVersion":    "1.41",
				"MinAPIVersion": "1.24",
				"Version":       "24.0.0",
			})
		case strings.HasSuffix(r.URL.Path, "/images/json"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, []mobyImage.Summary{})
		case strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			encodedRef := strings.TrimSuffix(r.URL.Path[strings.LastIndex(r.URL.Path, "/images/")+len("/images/"):], "/json")
			imageRef, err := url.PathUnescape(encodedRef)
			if !assert.NoError(t, err) {
				return
			}
			inspect, ok := imageInspectByRef[imageRef]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, inspect)
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			response := containers
			if filters := strings.TrimSpace(r.URL.Query().Get("filters")); filters != "" {
				var raw map[string]map[string]bool
				if !assert.NoError(t, json.Unmarshal([]byte(filters), &raw)) {
					return
				}
				projectName := ""
				serviceName := ""
				for value := range raw["label"] {
					switch {
					case strings.HasPrefix(value, "com.docker.compose.project="):
						projectName = strings.TrimPrefix(value, "com.docker.compose.project=")
					case strings.HasPrefix(value, "com.docker.compose.service="):
						serviceName = strings.TrimPrefix(value, "com.docker.compose.service=")
					}
				}
				if projectName != "" && serviceName != "" {
					if matched, ok := verificationByService[projectName+"/"+serviceName]; ok {
						response = matched
					} else {
						response = nil
					}
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, response)
		case strings.Contains(r.URL.Path, "/containers/") && strings.HasSuffix(r.URL.Path, "/json"):
			containerID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path[strings.LastIndex(r.URL.Path, "/containers/"):], "/containers/"), "/json")
			inspect, ok := inspectByID[containerID]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, inspect)
		default:
			http.NotFound(w, r)
		}
	}))

	t.Cleanup(server.Close)
	return server
}

func (m *mockSystemUpgradeService) TriggerUpgradeViaCLI(_ context.Context, user types.Actor, target updater.SelfUpdateTarget) (string, error) {
	m.triggerCalled = true
	m.capturedUser = &user
	m.capturedTarget = &target
	return "upgrader-container-id", m.triggerError
}

func TestUpdaterService_ApplyPendingNoRecords(t *testing.T) {
	ctx := t.Context()
	db := setupProjectTestDB(t)
	require.NoError(t, db.AutoMigrate(&notificationInternal.NotificationSettings{}, &settingsInternal.SettingVariable{}))
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(ctx))) })
	notif := newTestNotificationService(t, db)
	harness := flowtest.New(t, activityInternal.NewActivityService(db, nil))
	admission := runs.NewAdmission(harness.Runtime.Service(), t.Name())
	require.NoError(t, admission.Register(harness.Runtime))
	svc, svcErr := NewUpdaterService(UpdaterServiceParams{
		DB:              db,
		ActivityService: activityInternal.NewActivityService(db, settingsService),
		SettingsService: settingsService,
		DockerService:   newUnreachableDockerService(t),
		ProjectService: projectInternal.NewProjectService(projectInternal.ProjectServiceParams{
			DB:            db,
			DockerService: newUnreachableDockerService(t),
		}),
		ImageUpdateService: imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
			DB:                  db,
			ActivityService:     activityInternal.NewActivityService(db, settingsService),
			DockerService:       newEmptyContainerListDockerService(t),
			NotificationService: notif,
		}),
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		NotificationService: notif,
		Admission:           admission,
	})
	require.NoError(t, svcErr)
	harness.Start(t)

	var checkpoints []types.TargetOutcome
	ctx = jobcontext.WithExecution(ctx, types.SchedulerRun{AttemptCount: 1}, func(target types.TargetOutcome) error { checkpoints = append(checkpoints, target); return nil })
	result, err := svc.ApplyPending(ctx, types.UpdaterOptions{DryRun: true})
	require.Len(t, checkpoints, 1)
	assert.Equal(t, types.RunStatusSucceeded, checkpoints[0].Status)

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Zero(t, result.Checked)
	assert.Zero(t, result.Updated)
	assert.Zero(t, result.Skipped)
	assert.Zero(t, result.Failed)
	assert.Empty(t, result.Items)
	ctx = jobcontext.WithExecution(t.Context(), types.SchedulerRun{AttemptCount: 1}, func(types.TargetOutcome) error { return errors.New("checkpoint unavailable") })
	_, err = svc.ApplyPending(ctx, types.UpdaterOptions{DryRun: true})
	require.ErrorContains(t, err, "checkpoint unavailable")
	var outcomeErr *types.SchedulerOutcomeError
	require.ErrorAs(t, err, &outcomeErr)
	assert.Equal(t, types.RunStatusNeedsAttention, outcomeErr.Outcome.Status)
	checkpoints = nil
	ctx = jobcontext.WithExecution(t.Context(), types.SchedulerRun{AttemptCount: 1}, func(target types.TargetOutcome) error {
		checkpoints = append(checkpoints, target)
		return nil
	})
	svc.engine = nil
	require.Panics(t, func() { _, _ = svc.ApplyPending(ctx, types.UpdaterOptions{}) })
	require.NotEmpty(t, checkpoints)
	assert.Equal(t, types.RunStatusNeedsAttention, checkpoints[len(checkpoints)-1].Status)
}

func TestUpdaterService_TriggerSelfUpdateViaCLI(t *testing.T) {
	ctx := t.Context()
	newAdmission := func(t *testing.T) *runs.Admission {
		t.Helper()
		harness := flowtest.New(t, activityInternal.NewActivityService(setupProjectTestDB(t), nil))
		admission := runs.NewAdmission(harness.Runtime.Service(), t.Name())
		require.NoError(t, admission.Register(harness.Runtime))
		harness.Start(t)
		return admission
	}

	t.Run("server label triggers upgrade with system user", func(t *testing.T) {
		mockUpgrade := &mockSystemUpgradeService{}
		svc, svcErr := NewUpdaterService(UpdaterServiceParams{
			EventService:  eventInternal.NewEventService(setupProjectTestDB(t), &config.Config{}, nil),
			DockerService: newEmptyContainerListDockerService(t),
			SelfUpgrader:  mockUpgrade,
			Admission:     newAdmission(t),
		})
		require.NoError(t, svcErr)

		err := svc.TriggerSelfUpdateViaCLI(ctx, "test", "container-1", "arcane", map[string]string{
			labels.LabelArcane: "true",
		})

		require.NoError(t, err)
		assert.True(t, mockUpgrade.triggerCalled)
		require.NotNil(t, mockUpgrade.capturedUser)
		assert.Equal(t, types.SystemUser.ID, mockUpgrade.capturedUser.ID)
		assert.Equal(t, types.SystemUser.Username, mockUpgrade.capturedUser.Username)
		require.NotNil(t, mockUpgrade.capturedTarget)
		assert.Equal(t, "container-1", mockUpgrade.capturedTarget.ContainerID)
		assert.Equal(t, "arcane", mockUpgrade.capturedTarget.ContainerName)
		assert.Empty(t, mockUpgrade.capturedTarget.NewImageRef)
		assert.Empty(t, mockUpgrade.capturedTarget.PullImageRef)
	})

	t.Run("engine target keeps the selected tag and pulls the frozen digest", func(t *testing.T) {
		mockUpgrade := &mockSystemUpgradeService{}
		svc, svcErr := NewUpdaterService(UpdaterServiceParams{
			EventService:  eventInternal.NewEventService(setupProjectTestDB(t), &config.Config{}, nil),
			DockerService: newEmptyContainerListDockerService(t),
			SelfUpgrader:  mockUpgrade,
			Admission:     newAdmission(t),
		})
		require.NoError(t, svcErr)

		admitted, release, err := svc.acquireUpdate(ctx, []string{"container-1"}, false)
		require.NoError(t, err)
		defer release()
		frozen := svc.recovery.WithSingleTarget(admitted, &types.FrozenUpdateTarget{
			ContainerID:     "container-1",
			DesiredImageRef: "ghcr.io/getarcaneapp/arcane:next",
			DesiredDigest:   "sha256:frozen",
		}, func() error { return nil })
		require.False(t, selfUpdateTriggered(admitted))
		err = svc.TriggerSelfUpdate(frozen, updater.SelfUpdateTarget{
			ContainerID:   "container-1",
			ContainerName: "arcane",
			InstanceType:  "agent",
			NewImageRef:   "ghcr.io/getarcaneapp/arcane:next",
		})

		require.NoError(t, err)
		require.NotNil(t, mockUpgrade.capturedTarget)
		assert.Equal(t, "ghcr.io/getarcaneapp/arcane:next", mockUpgrade.capturedTarget.NewImageRef)
		assert.Equal(t, "ghcr.io/getarcaneapp/arcane@sha256:frozen", mockUpgrade.capturedTarget.PullImageRef)
		// The accepted run must see the trigger, or it fails confirming an image the upgrader has not deployed yet (#5601).
		assert.True(t, selfUpdateTriggered(admitted))
	})

	t.Run("agent label triggers upgrade", func(t *testing.T) {
		mockUpgrade := &mockSystemUpgradeService{}
		svc, svcErr := NewUpdaterService(UpdaterServiceParams{
			EventService:  eventInternal.NewEventService(setupProjectTestDB(t), &config.Config{}, nil),
			DockerService: newEmptyContainerListDockerService(t),
			SelfUpgrader:  mockUpgrade,
			Admission:     newAdmission(t),
		})
		require.NoError(t, svcErr)

		err := svc.TriggerSelfUpdateViaCLI(ctx, "test", "container-1", "arcane-agent", map[string]string{
			labels.LabelArcaneAgent: "true",
		})

		require.NoError(t, err)
		assert.True(t, mockUpgrade.triggerCalled)
	})

	t.Run("non Arcane labels fail without triggering upgrade", func(t *testing.T) {
		mockUpgrade := &mockSystemUpgradeService{}
		svc, svcErr := NewUpdaterService(UpdaterServiceParams{
			EventService:  eventInternal.NewEventService(setupProjectTestDB(t), &config.Config{}, nil),
			DockerService: newEmptyContainerListDockerService(t),
			SelfUpgrader:  mockUpgrade,
			Admission:     newAdmission(t),
		})
		require.NoError(t, svcErr)

		err := svc.TriggerSelfUpdateViaCLI(ctx, "test", "container-1", "demo", map[string]string{
			"com.example.app": "demo",
		})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "not an Arcane self-update target")
		assert.False(t, mockUpgrade.triggerCalled)
	})

	t.Run("upgrade errors are wrapped", func(t *testing.T) {
		mockUpgrade := &mockSystemUpgradeService{triggerError: errors.New("upgrade failed")}
		svc, svcErr := NewUpdaterService(UpdaterServiceParams{
			EventService:  eventInternal.NewEventService(setupProjectTestDB(t), &config.Config{}, nil),
			DockerService: newEmptyContainerListDockerService(t),
			SelfUpgrader:  mockUpgrade,
			Admission:     newAdmission(t),
		})
		require.NoError(t, svcErr)

		err := svc.TriggerSelfUpdateViaCLI(ctx, "test", "container-1", "arcane", map[string]string{
			labels.LabelArcane: "true",
		})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "CLI upgrade failed")
	})
}

func TestUpdaterService_StatusTracking(t *testing.T) {
	svc, svcErr := NewUpdaterService(UpdaterServiceParams{
		EventService: eventInternal.NewEventService(setupProjectTestDB(t), &config.Config{}, nil),
	})
	require.NoError(t, svcErr)

	stopContainer, err := svc.engine.BeginContainerUpdate("container-1")
	require.NoError(t, err)
	stopProject := svc.engine.BeginProjectUpdate("project-a")

	status := svc.GetStatus()
	assert.Equal(t, 1, status.UpdatingContainers)
	assert.Equal(t, 1, status.UpdatingProjects)
	assert.Equal(t, []string{"container-1"}, status.ContainerIds)
	assert.Equal(t, []string{"project-a"}, status.ProjectIds)

	stopContainer()
	stopProject()

	status = svc.GetStatus()
	assert.Zero(t, status.UpdatingContainers)
	assert.Zero(t, status.UpdatingProjects)
	assert.Empty(t, status.ContainerIds)
	assert.Empty(t, status.ProjectIds)
}

func TestUpdaterService_DockerClientAdapter(t *testing.T) {
	t.Run("active engine updates correlate before the stop event is recorded", func(t *testing.T) {
		events := eventInternal.NewEventService(nil, &config.Config{}, nil)
		svc, err := NewUpdaterService(UpdaterServiceParams{
			EventService: events,
		})
		require.NoError(t, err)
		end, err := svc.engine.BeginContainerUpdate("updating-container")
		require.NoError(t, err)
		require.True(t, events.ShouldSuppressDaemonEvent("container", "updating-container", "", ""))
		require.False(t, events.ShouldSuppressDaemonEvent("container", "unrelated-container", "", ""))
		require.False(t, events.ShouldSuppressDaemonEvent("image", "updating-container", "", ""))
		end()
		require.False(t, events.ShouldSuppressDaemonEvent("container", "updating-container", "", ""))
	})
}

func TestUpdaterService_PullImageAdapter(t *testing.T) {
	ctx := t.Context()

	t.Run("delegates to Arcane image puller", func(t *testing.T) {
		db := setupProjectTestDB(t)
		require.NoError(t, db.AutoMigrate(&registryInternal.ContainerRegistry{}, &kvInternal.KVEntry{}))
		settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
			Ctx:    ctx,
			DB:     db,
			Config: &config.Config{},
			Env:    settingsInternal.Env{},
		})
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(ctx))) })
		server := newImagePullServerWithObserver(t, nil, nil)
		dockerSvc := newSettingsDockerService(t, newTestDockerClient(t, server))
		imageSvc := imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB:            db,
			DockerService: dockerSvc,
			RegistryService: registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
				DB: db,
				DockerClient: func(ctx context.Context) (registryInternal.RegistryDaemonClient, error) {
					return dockerSvc.GetClient(ctx)
				},
				KVService:       kvInternal.NewKVService(db),
				SettingsService: settingsService,
			}),
			ImageUpdateService: imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
				DB:              db,
				ActivityService: activityInternal.NewActivityService(db, settingsService),
				SettingsService: settingsService,
				DockerService:   dockerSvc,
			}),
			EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
			SettingsService: settingsService,
		})
		projectSvc := projectInternal.NewProjectService(projectInternal.ProjectServiceParams{
			DB:            db,
			DockerService: newUnreachableDockerService(t),
		})
		svc, svcErr := NewUpdaterService(UpdaterServiceParams{
			DB:              db,
			EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
			ActivityService: activityInternal.NewActivityService(db, settingsService),
			SettingsService: settingsService,
			DockerService:   dockerSvc,
			ProjectService:  projectSvc,
			ImageService:    imageSvc,
			BuildService:    newTestBuildService(t, db, dockerSvc, settingsService),
		})
		require.NoError(t, svcErr)
		var progress bytes.Buffer

		err = svc.PullImage(ctx, "nginx:latest", &progress)

		require.NoError(t, err)
		assert.Contains(t, progress.String(), "Pulled")
	})

	t.Run("passes database registry credentials to Arcane image puller", func(t *testing.T) {
		db := setupProjectTestDB(t)
		require.NoError(t, db.AutoMigrate(&registryInternal.ContainerRegistry{}, &kvInternal.KVEntry{}))
		crypto.InitEncryption(crypto.Config{
			Environment:   string(config.AppEnvironmentTest),
			EncryptionKey: "test-encryption-key-for-testing-32bytes-min",
		})
		createTestPullRegistry(t, db, "https://registry.example.com", "db-user", "db-token")

		imageRef := "registry.example.com/team/app:latest"
		var gotAuth string
		server := newImagePullServerWithObserver(t, nil, func(fullRef, authHeader string) {
			if fullRef == imageRef {
				gotAuth = authHeader
			}
		})
		settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
			Ctx:    ctx,
			DB:     db,
			Config: &config.Config{},
			Env:    settingsInternal.Env{},
		})
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(ctx))) })
		dockerSvc := newSettingsDockerService(t, newTestDockerClient(t, server))
		registrySvc := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
			DB:        db,
			KVService: kvInternal.NewKVService(db),
		})
		imageSvc := imageInternal.NewImageService(imageInternal.ImageServiceParams{
			DB:              db,
			DockerService:   dockerSvc,
			RegistryService: registrySvc,
			ImageUpdateService: imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
				DB:              db,
				ActivityService: activityInternal.NewActivityService(db, settingsService),
				RegistryService: registrySvc,
				DockerService:   dockerSvc,
			}),
			EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
			SettingsService: settingsService,
		})
		projectSvc := projectInternal.NewProjectService(projectInternal.ProjectServiceParams{
			DB:            db,
			DockerService: newUnreachableDockerService(t),
		})
		svc, svcErr := NewUpdaterService(UpdaterServiceParams{
			DB:              db,
			EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
			ActivityService: activityInternal.NewActivityService(db, settingsService),
			SettingsService: settingsService,
			DockerService:   dockerSvc,
			ProjectService:  projectSvc,
			ImageService:    imageSvc,
			BuildService:    newTestBuildService(t, db, dockerSvc, settingsService),
		})
		require.NoError(t, svcErr)
		var progress bytes.Buffer

		err = svc.PullImage(ctx, imageRef, &progress)

		require.NoError(t, err)
		require.NotEmpty(t, gotAuth)
		authConfig := decodeRegistryAuth(t, gotAuth)
		assert.Equal(t, "db-user", authConfig.Username)
		assert.Equal(t, "db-token", authConfig.Password)
		assert.Contains(t, progress.String(), "Pulled")
	})
}

func TestUpdaterService_PendingImageUpdatesAdapter(t *testing.T) {
	ctx := t.Context()
	db := setupProjectTestDB(t)
	latest := "1.2.4"
	currentDigest := "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	latestDigest := "sha256:2222222222222222222222222222222222222222222222222222222222222222"
	lastError := "previous check failed"
	checkTime := time.Now().Add(-time.Hour).UTC()
	require.NoError(t, db.Create(&imageupdateInternal.ImageUpdateRecord{
		ID:             "pending",
		Repository:     "registry.example.com/team/app",
		Tag:            "1.2.3",
		HasUpdate:      true,
		UpdateType:     imageupdateInternal.UpdateTypeTag,
		CurrentVersion: "1.2.3",
		LatestVersion:  &latest,
		CurrentDigest:  &currentDigest,
		LatestDigest:   &latestDigest,
		CheckTime:      checkTime,
		LastError:      &lastError,
	}).Error)
	require.NoError(t, db.Create(&imageupdateInternal.ImageUpdateRecord{
		ID:         "not-pending",
		Repository: "registry.example.com/team/old",
		Tag:        "1.0.0",
		HasUpdate:  false,
		UpdateType: imageupdateInternal.UpdateTypeDigest,
		CheckTime:  checkTime,
	}).Error)
	require.NoError(t, db.AutoMigrate(&notificationInternal.NotificationSettings{}))
	notif := newTestNotificationService(t, db)
	imageUpdates := imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
		DB:                  db,
		ActivityService:     newTestActivityService(t, db),
		DockerService:       newEmptyContainerListDockerService(t),
		NotificationService: notif,
	})
	svc, svcErr := NewUpdaterService(UpdaterServiceParams{
		DB:                  db,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService:     newTestActivityService(t, db),
		ImageUpdateService:  imageUpdates,
		NotificationService: notif,
	})
	require.NoError(t, svcErr)

	records, err := svc.PendingImageUpdates(ctx)

	require.NoError(t, err)
	require.Len(t, records, 1)
	assert.Equal(t, "pending", records[0].ID)
	assert.Equal(t, "registry.example.com/team/app", records[0].Repository)
	assert.Equal(t, "1.2.3", records[0].Tag)
	assert.True(t, records[0].HasUpdate)
	assert.Equal(t, updater.UpdateTypeTag, records[0].UpdateType)
	assert.Equal(t, "1.2.3", records[0].CurrentVersion)
	assert.Equal(t, &latest, records[0].LatestVersion)
	assert.Equal(t, &currentDigest, records[0].CurrentDigest)
	assert.Equal(t, &latestDigest, records[0].LatestDigest)
	assert.Equal(t, &lastError, records[0].LastError)
}

func newEmptyContainerListDockerService(t *testing.T) *dockerInternal.DockerClientService {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/containers/json") {
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{})) {
				return
			}
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	return newSettingsDockerService(t, newTestDockerClient(t, server))
}

func TestUpdaterService_PendingImageUpdatesAbortsWhenNotificationEligibilityUnresolved(t *testing.T) {
	db := setupProjectTestDB(t)
	require.NoError(t, db.AutoMigrate(&imageupdateInternal.ImageUpdateRecord{}, &notificationInternal.NotificationSettings{}))
	notif := newTestNotificationService(t, db)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	imageUpdates := imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
		DB:                  db,
		ActivityService:     newTestActivityService(t, db),
		DockerService:       newSettingsDockerService(t, newTestDockerClient(t, server)),
		NotificationService: notif,
	})
	svc, err := NewUpdaterService(UpdaterServiceParams{
		DB:                  db,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService:     newTestActivityService(t, db),
		ImageUpdateService:  imageUpdates,
		NotificationService: notif,
	})
	require.NoError(t, err)
	require.NoError(t, db.Create(&imageupdateInternal.ImageUpdateRecord{
		ID:         "sha256:pending",
		Repository: "test/repo",
		Tag:        "latest",
		HasUpdate:  true,
	}).Error)

	records, err := svc.PendingImageUpdates(t.Context())
	require.ErrorContains(t, err, "flush pending update notifications")
	require.Nil(t, records)
	var reloaded imageupdateInternal.ImageUpdateRecord
	require.NoError(t, db.First(&reloaded, "id = ?", "sha256:pending").Error)
	require.True(t, reloaded.HasUpdate)
	require.False(t, reloaded.NotificationSent)
}

func TestUpdaterService_PendingImageUpdatesFlushesPendingNotifications(t *testing.T) {
	ctx := t.Context()
	db := setupProjectTestDB(t)
	require.NoError(t, db.AutoMigrate(&imageupdateInternal.ImageUpdateRecord{}, &notificationInternal.NotificationSettings{}))

	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	require.NoError(t, db.Create(&notificationInternal.NotificationSettings{
		Provider: notifications.NotificationProviderGeneric,
		Enabled:  true,
		Config: database.JSON{
			"webhookUrl":  server.URL,
			"method":      "POST",
			"contentType": "application/json",
		},
	}).Error)

	notif := newTestNotificationService(t, db)
	imageUpdates := imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
		DB:                  db,
		ActivityService:     newTestActivityService(t, db),
		DockerService:       newEmptyContainerListDockerService(t),
		NotificationService: notif,
	})
	svc, svcErr := NewUpdaterService(UpdaterServiceParams{
		DB:                  db,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService:     newTestActivityService(t, db),
		ImageUpdateService:  imageUpdates,
		NotificationService: notif,
	})
	require.NoError(t, svcErr)

	require.NoError(t, db.Create(&imageupdateInternal.ImageUpdateRecord{
		ID:               "pending-unnotified",
		Repository:       "test/repo",
		Tag:              "latest",
		HasUpdate:        true,
		NotificationSent: false,
	}).Error)

	records, err := svc.PendingImageUpdates(ctx)

	require.NoError(t, err)
	require.Len(t, records, 1)
	require.EqualValues(t, 1, calls.Load())
	var reloaded imageupdateInternal.ImageUpdateRecord
	require.NoError(t, db.First(&reloaded, "id = ?", "pending-unnotified").Error)
	assert.True(t, reloaded.NotificationSent)
}

func TestUpdaterService_PendingImageUpdatesNoProvidersLeavesUnnotified(t *testing.T) {
	ctx := t.Context()
	db := setupProjectTestDB(t)
	require.NoError(t, db.AutoMigrate(&imageupdateInternal.ImageUpdateRecord{}, &notificationInternal.NotificationSettings{}))

	notif := newTestNotificationService(t, db)
	imageUpdates := imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
		DB:                  db,
		ActivityService:     newTestActivityService(t, db),
		DockerService:       newEmptyContainerListDockerService(t),
		NotificationService: notif,
	})
	svc, svcErr := NewUpdaterService(UpdaterServiceParams{
		DB:                  db,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService:     newTestActivityService(t, db),
		ImageUpdateService:  imageUpdates,
		NotificationService: notif,
	})
	require.NoError(t, svcErr)

	require.NoError(t, db.Create(&imageupdateInternal.ImageUpdateRecord{
		ID:               "pending-no-provider",
		Repository:       "test/repo",
		Tag:              "latest",
		HasUpdate:        true,
		NotificationSent: false,
	}).Error)

	records, err := svc.PendingImageUpdates(ctx)

	require.NoError(t, err)
	require.Len(t, records, 1)
	var reloaded imageupdateInternal.ImageUpdateRecord
	require.NoError(t, db.First(&reloaded, "id = ?", "pending-no-provider").Error)
	assert.False(t, reloaded.NotificationSent)
}

func TestUpdaterService_RecordUpdateRunAdapter(t *testing.T) {
	ctx := t.Context()
	db := setupProjectTestDB(t)
	require.NoError(t, db.AutoMigrate(&AutoUpdateRecord{}))
	svc, svcErr := NewUpdaterService(UpdaterServiceParams{
		DB:              db,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService: newTestActivityService(t, db),
	})
	require.NoError(t, svcErr)

	err := svc.RecordUpdateRun(ctx, updater.ResourceResult{
		ResourceID:      "container-1",
		ResourceName:    "web",
		ResourceType:    updater.ResourceTypeContainer,
		Status:          updater.StatusUpdated,
		UpdateAvailable: true,
		UpdateApplied:   true,
		OldImage:        "nginx:1.2.3",
		NewImage:        "nginx:1.2.4",
		Details:         map[string]any{"source": "test"},
	})

	require.NoError(t, err)
	var record AutoUpdateRecord
	require.NoError(t, db.First(&record, "resource_id = ?", "container-1").Error)
	assert.Equal(t, "web", record.ResourceName)
	assert.Equal(t, "container", record.ResourceType)
	assert.Equal(t, AutoUpdateStatus(updater.StatusUpdated), record.Status)
	assert.True(t, record.UpdateAvailable)
	assert.True(t, record.UpdateApplied)
	assert.Equal(t, "nginx:1.2.3", record.OldImageVersions["main"])
	assert.Equal(t, "nginx:1.2.4", record.NewImageVersions["main"])
	assert.Equal(t, "test", record.Details["source"])
	progress := &updateProgress{}
	ctx = context.WithValue(ctx, updateProgressKey{}, progress)
	ctx = jobcontext.WithExecution(ctx, types.SchedulerRun{AttemptCount: 1}, func(target types.TargetOutcome) error {
		assert.Equal(t, types.RunStatusFailed, target.Status)
		return errors.New("progress unavailable")
	})
	err = svc.RecordUpdateRun(ctx, updater.ResourceResult{
		ResourceID:   "failed-container",
		ResourceType: updater.ResourceTypeContainer,
		Status:       updater.StatusFailed,
	})
	require.ErrorContains(t, err, "progress unavailable")
	require.ErrorContains(t, progress.err, "progress unavailable")
}

func TestUpdaterService_RecordUpdateRunAppendsActivityMessage(t *testing.T) {
	ctx := t.Context()
	db := setupProjectTestDB(t)
	require.NoError(t, db.AutoMigrate(&AutoUpdateRecord{}, &activityInternal.Activity{}, &activityInternal.ActivityMessage{}))
	activityService := activityInternal.NewActivityService(db, nil)
	settingsService, settingsErr := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, settingsErr)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(ctx))) })
	svc, svcErr := NewUpdaterService(UpdaterServiceParams{
		DB:              db,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService: activityService,
	})
	require.NoError(t, svcErr)

	for _, tt := range []struct {
		name        string
		wantLevel   types.ActivityMessageLevel
		wantMessage string
		result      updater.ResourceResult
	}{
		{
			name: "failed with reason",
			result: updater.ResourceResult{
				ResourceID:   "c1",
				ResourceName: "sonarr",
				ResourceType: updater.ResourceTypeContainer,
				Status:       updater.StatusFailed,
				Error:        "pull failed: unexpected EOF",
			},
			wantLevel:   types.ActivityMessageLevelError,
			wantMessage: "sonarr: pull failed: unexpected EOF",
		},
		{
			name: "failed without reason falls back to status",
			result: updater.ResourceResult{
				ResourceID:   "c2",
				ResourceName: "dozzle",
				ResourceType: updater.ResourceTypeContainer,
				Status:       updater.StatusFailed,
			},
			wantLevel:   types.ActivityMessageLevelError,
			wantMessage: "dozzle: failed",
		},
		{
			name: "updated includes image change",
			result: updater.ResourceResult{
				ResourceID:   "c3",
				ResourceName: "maintainerr",
				ResourceType: updater.ResourceTypeContainer,
				Status:       updater.StatusUpdated,
				OldImage:     "sha256:old",
				NewImage:     "ghcr.io/maintainerr/maintainerr:latest",
			},
			wantLevel:   types.ActivityMessageLevelInfo,
			wantMessage: "maintainerr: updated (sha256:old -> ghcr.io/maintainerr/maintainerr:latest)",
		},
		{
			name: "skipped unnamed uses resource id and reason",
			result: updater.ResourceResult{
				ResourceID:   "arcane-id",
				ResourceType: updater.ResourceTypeContainer,
				Status:       updater.StatusSkipped,
				Error:        "container excluded by settings",
			},
			wantLevel:   types.ActivityMessageLevelInfo,
			wantMessage: "arcane-id: skipped (container excluded by settings)",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			started, err := activityService.StartActivity(ctx, activity.StartRequest{EnvironmentID: "0", Type: types.ActivityTypeAutoUpdate})
			require.NoError(t, err)

			require.NoError(t, svc.RecordUpdateRun(contextWithActivityID(ctx, started.ID), tt.result))

			detail, err := activityService.GetActivityDetail(ctx, "0", started.ID, 10)
			require.NoError(t, err)
			require.Len(t, detail.Messages, 1)
			assert.Equal(t, tt.wantLevel, detail.Messages[0].Level)
			assert.Equal(t, tt.wantMessage, detail.Messages[0].Message)
		})
	}
}

func TestUpdaterService_AcceptSingleContainerUpdateUsesQueuedActivity(t *testing.T) {
	for _, cancelActivity := range []bool{false, true} {
		name := kit.Ternary(cancelActivity, "activity cancellation while queued", "request disconnect")
		t.Run(name, func(t *testing.T) {
			db := setupProjectTestDB(t)
			require.NoError(t, db.AutoMigrate(&activityInternal.Activity{}, &activityInternal.ActivityMessage{}))
			sqlDB, err := db.DB.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			activityService := activityInternal.NewActivityService(db, nil)
			harness := flowtest.New(t, activityService)
			admission := runs.NewAdmission(harness.Runtime.Service(), t.Name())
			require.NoError(t, admission.Register(harness.Runtime))
			svc, err := NewUpdaterService(UpdaterServiceParams{
				DB:              db,
				EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
				DockerService:   newEmptyContainerListDockerService(t),
				ActivityService: activityService,
				Admission:       admission,
			})
			require.NoError(t, err)
			require.NoError(t, svc.execution.RegisterWorkflows(harness.Engine))
			harness.Start(t)

			// Holding the update admission makes the workflow hand its task back until the lease is released.
			held, admitted, err := admission.TryAcquire(t.Context(), types.SchedulerAdmissionKey{Scope: "updater", ID: "id:missing-container"})
			require.NoError(t, err)
			require.True(t, admitted)
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { held.Release(t.Context()) }) }
			defer release()

			requestCtx, cancelRequest := context.WithCancel(t.Context())
			workCtx := activity.ActivityRuntimeContext(requestCtx, t.Context())
			type acceptResult struct {
				activity *types.Activity
				err      error
			}
			accepted := make(chan acceptResult, 1)
			go func() {
				item, acceptErr := svc.AcceptSingleContainerUpdate(workCtx, "missing-container")
				accepted <- acceptResult{activity: item, err: acceptErr}
			}()
			var item *types.Activity
			select {
			case result := <-accepted:
				require.NoError(t, result.err)
				item = result.activity
			case <-time.After(time.Second):
				require.FailNow(t, "acceptance waited for executor work")
			}
			require.Equal(t, types.ActivityStatusQueued, item.Status)
			cancelRequest()
			if cancelActivity {
				_, err = activityService.CancelActivity(t.Context(), "0", item.ID, "test")
				require.NoError(t, err)
			}
			release()

			wantStatus := kit.Ternary(cancelActivity, types.ActivityStatusCancelled, types.ActivityStatusFailed)
			require.Eventually(t, func() bool {
				var saved activityInternal.Activity
				return db.First(&saved, "id = ?", item.ID).Error == nil && saved.Status == wantStatus
			}, 5*time.Second, 10*time.Millisecond)
		})
	}
}

func TestUpdaterService_AcceptSingleContainerUpdateFailureFinalizes(t *testing.T) {
	db := setupProjectTestDB(t)
	require.NoError(t, db.AutoMigrate(&activityInternal.Activity{}, &activityInternal.ActivityMessage{}))
	activityService := activityInternal.NewActivityService(db, nil)
	svc, err := NewUpdaterService(UpdaterServiceParams{
		DB:              db,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		DockerService:   newUnreachableDockerService(t),
		ActivityService: activityService,
	})
	require.NoError(t, err)
	// A host that has not started cannot start the workflow.
	require.NoError(t, svc.execution.RegisterWorkflows(flowtest.New(t, activityService).Engine))

	accepted, err := svc.AcceptSingleContainerUpdate(t.Context(), "container-1")
	require.Nil(t, accepted)
	require.ErrorContains(t, err, "start container-update")
	var saved activityInternal.Activity
	require.NoError(t, db.First(&saved, "resource_id = ?", "container-1").Error)
	require.Equal(t, types.ActivityStatusFailed, saved.Status)

	unmigrated := setupProjectTestDB(t)
	require.NoError(t, svc.execution.RegisterWorkflows(flowtest.New(t, activityInternal.NewActivityService(unmigrated, nil)).Engine))
	accepted, err = svc.AcceptSingleContainerUpdate(t.Context(), "container-2")
	require.Nil(t, accepted)
	require.ErrorContains(t, err, "start container-update activity")
}

func TestUpdaterService_SingleContainerActivityResultMessages(t *testing.T) {
	for _, tt := range []struct {
		name        string
		result      *types.UpdaterResult
		wantStatus  types.ActivityStatus
		wantMessage string
	}{
		{
			name: "updated",
			result: &types.UpdaterResult{
				Updated: 1,
				Items: []types.UpdaterResourceResult{{
					Status:       string(updater.StatusUpdated),
					ResourceName: "web",
				}},
			},
			wantStatus:  types.ActivityStatusSuccess,
			wantMessage: "Container updated",
		},
		{
			name: "restarted",
			result: &types.UpdaterResult{
				Restarted: 1,
				Items: []types.UpdaterResourceResult{{
					Status:       string(updater.StatusRestarted),
					ResourceName: "web",
				}},
			},
			wantStatus:  types.ActivityStatusSuccess,
			wantMessage: "Container updated",
		},
		{
			name: "skipped",
			result: &types.UpdaterResult{
				Skipped: 1,
				Items: []types.UpdaterResourceResult{{
					Status: string(updater.StatusSkipped),
					Error:  "immutable image reference",
				}},
			},
			wantStatus:  types.ActivityStatusSuccess,
			wantMessage: "Container update skipped: immutable image reference",
		},
		{
			name: "already current",
			result: &types.UpdaterResult{
				Checked: 1,
				Items:   []types.UpdaterResourceResult{{Status: string(updater.StatusUpToDate)}},
			},
			wantStatus:  types.ActivityStatusSuccess,
			wantMessage: "Container already current",
		},
		{
			name: "failed",
			result: &types.UpdaterResult{
				Failed: 1,
				Items: []types.UpdaterResourceResult{{
					Status: string(updater.StatusFailed),
					Error:  "pull failed",
				}},
			},
			wantStatus:  types.ActivityStatusFailed,
			wantMessage: "pull failed",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := setupProjectTestDB(t)
			require.NoError(t, db.AutoMigrate(&activityInternal.Activity{}, &activityInternal.ActivityMessage{}))
			activityService := activityInternal.NewActivityService(db, nil)
			svc, err := NewUpdaterService(UpdaterServiceParams{
				DB:              db,
				EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
				ActivityService: activityService,
			})
			require.NoError(t, err)
			started, err := activityService.StartActivity(
				t.Context(),
				activity.StartRequest{
					EnvironmentID: "0",
					Type:          types.ActivityTypeAutoUpdate,
					Metadata:      database.JSON{"containerID": "old-id"},
				},
			)
			require.NoError(t, err)
			svc.finishSingleContainerUpdate(t.Context(), started.ID, tt.result, nil)
			var saved activityInternal.Activity
			require.NoError(t, db.First(&saved, "id = ?", started.ID).Error)
			require.Equal(t, tt.wantStatus, saved.Status)
			require.Equal(t, tt.wantMessage, saved.LatestMessage)
			require.Equal(t, "old-id", saved.Metadata["containerID"])
		})
	}
}

func TestUpdaterService_ApplyPending_ProjectFailureDoesNotBlockOtherProjects(t *testing.T) {
	ctx := t.Context()

	oldRefFailed := "registry.example.com/team/fail:1.0.0"
	newRefFailed := "registry.example.com/team/fail:1.0.1"
	oldRefUpdated := "registry.example.com/team/success:2.0.0"
	newRefUpdated := "registry.example.com/team/success:2.0.1"
	oldImageIDFailed := "sha256:old-fail"
	newImageIDFailed := "sha256:new-fail"
	oldImageIDUpdated := "sha256:old-success"
	newImageIDUpdated := "sha256:new-success"

	failedLabels := map[string]string{
		"com.docker.compose.project": "proj-fail",
		"com.docker.compose.service": "app",
		labels.LabelUpdateStrategy:   "auto",
	}
	updatedLabels := map[string]string{
		"com.docker.compose.project": "proj-success",
		"com.docker.compose.service": "app",
		labels.LabelUpdateStrategy:   "auto",
	}

	containers := []mobyContainer.Summary{
		{
			ID:      "container-fail",
			Names:   []string{"/proj-fail-app-1"},
			Image:   oldRefFailed,
			ImageID: oldImageIDFailed,
			Labels:  failedLabels,
			State:   "running",
		},
		{
			ID:      "container-success",
			Names:   []string{"/proj-success-app-1"},
			Image:   oldRefUpdated,
			ImageID: oldImageIDUpdated,
			Labels:  updatedLabels,
			State:   "running",
		},
	}

	verificationByService := map[string][]mobyContainer.Summary{
		"proj-success/app": {
			{
				ID:      "container-success-new",
				Names:   []string{"/proj-success-app-1"},
				Image:   newRefUpdated,
				ImageID: newImageIDUpdated,
				Labels:  updatedLabels,
				State:   "running",
			},
		},
	}

	inspectByID := map[string]mobyContainer.InspectResponse{
		"container-success-new": {
			ID:    "container-success-new",
			Image: newImageIDUpdated,
			Config: &mobyContainer.Config{
				Image:  newRefUpdated,
				Labels: updatedLabels,
			},
			State: &mobyContainer.State{Running: true},
		},
		"container-fail": {
			ID:    "container-fail",
			Image: oldImageIDFailed,
			Config: &mobyContainer.Config{
				Image:  oldRefFailed,
				Labels: failedLabels,
			},
		},
		"container-success": {
			ID:    "container-success",
			Image: oldImageIDUpdated,
			Config: &mobyContainer.Config{
				Image:  oldRefUpdated,
				Labels: updatedLabels,
			},
		},
	}

	imageInspectByRef := map[string]mobyImage.InspectResponse{
		newRefFailed: {
			ID:       newImageIDFailed,
			RepoTags: []string{newRefFailed},
		},
		newRefUpdated: {
			ID:       newImageIDUpdated,
			RepoTags: []string{newRefUpdated},
		},
	}

	server := newUpdaterApplyPendingDockerServer(t, containers, verificationByService, inspectByID, imageInspectByRef)
	dockerProvider := fakeDockerClientProvider{client: newTestDockerClient(t, server)}
	puller := &fakeImagePuller{}
	recorder := &fakeRunRecorder{}
	projectUpdater := &fakeProjectUpdater{
		projects: map[string]updater.ComposeProject{
			"proj-fail":    {ID: "project-fail", Name: "proj-fail"},
			"proj-success": {ID: "project-success", Name: "proj-success"},
		},
		updateErrs: map[string]error{
			"project-fail": errors.New("pull updated service images: unauthorized"),
		},
	}

	db := setupProjectTestDB(t)
	harness := flowtest.New(t, activityInternal.NewActivityService(db, nil))
	admission := runs.NewAdmission(harness.Runtime.Service(), t.Name())
	require.NoError(t, admission.Register(harness.Runtime))
	svc, svcErr := NewUpdaterService(UpdaterServiceParams{
		DB:              db,
		ActivityService: newTestActivityService(t, db),
		SettingsService: newTestSettingsService(t, db),
		ImageUpdateService: imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
			DB:              db,
			ActivityService: newTestActivityService(t, db),
			DockerService:   newEmptyContainerListDockerService(t),
		}),
		EventService: eventInternal.NewEventService(db, &config.Config{}, nil),
		Admission:    admission,
	})
	require.NoError(t, svcErr)
	harness.Start(t)
	engine, engineErr := updater.New(updater.Config{
		DockerClientProvider: dockerProvider,
		ImagePuller:          puller,
		PendingStore: updater.NewMemoryPendingStore(
			updater.ImageUpdateRecord{
				ID:             oldImageIDFailed,
				Repository:     "registry.example.com/team/fail",
				Tag:            "1.0.0",
				HasUpdate:      true,
				UpdateType:     updater.UpdateTypeTag,
				CurrentVersion: "1.0.0",
				LatestVersion:  new("1.0.1"),
			},
			updater.ImageUpdateRecord{
				ID:             oldImageIDUpdated,
				Repository:     "registry.example.com/team/success",
				Tag:            "2.0.0",
				HasUpdate:      true,
				UpdateType:     updater.UpdateTypeTag,
				CurrentVersion: "2.0.0",
				LatestVersion:  new("2.0.1"),
			},
		),
		RunRecorder:    recorder,
		Settings:       fakeSettingsProvider{},
		ProjectUpdater: projectUpdater,
		UsedImageCollector: fakeUsedImageCollector{images: map[string]struct{}{
			oldRefFailed:  {},
			oldRefUpdated: {},
		}},
		LabelPolicy: updater.DefaultLabelPolicy(),
	})
	require.NoError(t, engineErr)
	t.Cleanup(func() {
		require.NoError(t, engine.Close())
	})
	svc.engine = engine

	result, err := svc.ApplyPending(ctx, types.UpdaterOptions{})
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, 1, result.Updated, "tag updates report successfully recreated containers")
	assert.Equal(t, 1, result.Failed, "the failed project should be recorded as failed")
	assert.Len(t, result.Items, 2)
	assert.ElementsMatch(t, []string{newRefFailed, newRefUpdated}, puller.pulled)
	assert.ElementsMatch(t, []string{"project-fail:app", "project-success:app"}, projectUpdater.calls)

	assert.Equal(t, updater.ServiceImageChange{ExpectedRef: oldRefUpdated, TargetRef: newRefUpdated}, projectUpdater.imageChanges["project-success"]["app"])
	statusByResource := map[string]string{}
	errorByResource := map[string]string{}
	for _, item := range result.Items {
		statusByResource[item.ResourceID] = item.Status
		errorByResource[item.ResourceID] = item.Error
	}

	assert.Equal(t, string(updater.StatusFailed), statusByResource["container-fail"])
	assert.Contains(t, errorByResource["container-fail"], "pull updated service images: unauthorized")
	assert.Equal(t, string(updater.StatusUpdated), statusByResource["container-success"])

	var recordedStatuses []updater.ResourceStatus
	for _, recorded := range recorder.results {
		recordedStatuses = append(recordedStatuses, recorded.Status)
	}
	assert.Contains(t, recordedStatuses, updater.StatusFailed)
	assert.Contains(t, recordedStatuses, updater.StatusUpdated)
}

func TestUpdaterService_ApplyPending_RoutesLegacyArcaneServerThroughSelfUpgrade(t *testing.T) {
	ctx := t.Context()

	oldRef := "ghcr.io/getarcaneapp/arcane:1.0.0"
	newRef := "ghcr.io/getarcaneapp/arcane:1.0.1"
	oldImageID := "sha256:old-arcane"
	newImageID := "sha256:new-arcane"
	arcaneLabels := map[string]string{
		"com.docker.compose.project":   "arcane",
		"com.docker.compose.service":   "server",
		labels.LabelArcaneLegacyServer: "true",
		labels.LabelUpdateStrategy:     "auto",
	}

	containers := []mobyContainer.Summary{
		{
			ID:      "arcane-container",
			Names:   []string{"/arcane"},
			Image:   oldRef,
			ImageID: oldImageID,
			Labels:  arcaneLabels,
			State:   "running",
		},
	}
	verificationByService := map[string][]mobyContainer.Summary{
		"arcane/server": {
			{
				ID:      "arcane-container-new",
				Names:   []string{"/arcane"},
				Image:   newRef,
				ImageID: newImageID,
				Labels:  arcaneLabels,
				State:   "running",
			},
		},
	}
	inspectByID := map[string]mobyContainer.InspectResponse{
		"arcane-container": {
			ID:    "arcane-container",
			Name:  "/arcane",
			Image: oldImageID,
			Config: &mobyContainer.Config{
				Image:  oldRef,
				Labels: arcaneLabels,
			},
		},
	}
	imageInspectByRef := map[string]mobyImage.InspectResponse{
		newRef: {
			ID:       newImageID,
			RepoTags: []string{newRef},
		},
	}

	server := newUpdaterApplyPendingDockerServer(t, containers, verificationByService, inspectByID, imageInspectByRef)
	dockerProvider := fakeDockerClientProvider{client: newTestDockerClient(t, server)}
	puller := &fakeImagePuller{}
	projectUpdater := &fakeProjectUpdater{
		projects: map[string]updater.ComposeProject{
			"arcane": {ID: "project-arcane", Name: "arcane"},
		},
	}
	mockUpgrade := &mockSystemUpgradeService{}

	db := setupProjectTestDB(t)
	harness := flowtest.New(t, activityInternal.NewActivityService(db, nil))
	admission := runs.NewAdmission(harness.Runtime.Service(), t.Name())
	require.NoError(t, admission.Register(harness.Runtime))
	svc, svcErr := NewUpdaterService(UpdaterServiceParams{
		DB:              db,
		ActivityService: newTestActivityService(t, db),
		SettingsService: newTestSettingsService(t, db),
		DockerService:   newSettingsDockerService(t, newTestDockerClient(t, server)),
		ImageUpdateService: imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
			DB:              db,
			ActivityService: newTestActivityService(t, db),
			DockerService:   newEmptyContainerListDockerService(t),
		}),
		EventService: eventInternal.NewEventService(db, &config.Config{}, nil),
		SelfUpgrader: mockUpgrade,
		Admission:    admission,
	})
	require.NoError(t, svcErr)
	harness.Start(t)
	engine, engineErr := updater.New(updater.Config{
		DockerClientProvider: dockerProvider,
		ImagePuller:          puller,
		PendingStore: updater.NewMemoryPendingStore(updater.ImageUpdateRecord{
			ID:             oldImageID,
			Repository:     "ghcr.io/getarcaneapp/arcane",
			Tag:            "1.0.0",
			HasUpdate:      true,
			UpdateType:     updater.UpdateTypeTag,
			CurrentVersion: "1.0.0",
			LatestVersion:  new("1.0.1"),
		}),
		Settings:       fakeSettingsProvider{},
		ProjectUpdater: projectUpdater,
		SelfUpdater:    svc,
		UsedImageCollector: fakeUsedImageCollector{images: map[string]struct{}{
			oldRef: {},
		}},
		LabelPolicy: updater.DefaultLabelPolicy(),
	})
	require.NoError(t, engineErr)
	t.Cleanup(func() {
		require.NoError(t, engine.Close())
	})
	svc.engine = engine

	frozenPlan, planErr := json.Marshal(struct {
		Targets []types.FrozenUpdateTarget
	}{Targets: []types.FrozenUpdateTarget{{
		ContainerID:     "arcane-container",
		DesiredImageRef: newRef,
		DesiredDigest:   "sha256:desired",
	}}})
	require.NoError(t, planErr)
	ctx = jobcontext.WithExecution(ctx, types.SchedulerRun{
		AttemptCount: 1,
		Outcome:      types.SchedulerOutcome{Targets: []types.TargetOutcome{{ID: "auto-update", RecoveryData: frozenPlan}}},
	}, nil)
	result, err := svc.ApplyPending(ctx, types.UpdaterOptions{})
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.True(t, mockUpgrade.triggerCalled, "scheduled auto-update should use CLI self-upgrade for legacy Arcane server labels")
	assert.Empty(t, projectUpdater.calls, "legacy Arcane server should not be updated through project services")
}

func TestUpdateLabelPolicyMarksQuadletContainersUnmanaged(t *testing.T) {
	tests := []struct {
		labels    map[string]string
		guardErr  error
		name      string
		unmanaged bool
	}{
		{name: "unlabelled", labels: map[string]string{}},
		{name: "quadlet unit", labels: map[string]string{types.PodmanSystemdUnitLabel: "web.service"}, guardErr: common.ErrContainerQuadletManaged, unmanaged: true},
		{name: "stale unit", labels: map[string]string{types.PodmanSystemdUnitLabel: "gone.service"}},
		{name: "verification failed", labels: map[string]string{types.PodmanSystemdUnitLabel: "web.service"}, guardErr: context.DeadlineExceeded, unmanaged: true},
		{name: "empty quadlet unit", labels: map[string]string{types.PodmanSystemdUnitLabel: ""}},
		{name: "updater opt out", labels: map[string]string{labels.LabelUpdater: "false"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			policy := updateLabelPolicy(t.Context(), func(context.Context, map[string]string) error { return tt.guardErr })
			assert.Equal(t, tt.unmanaged, policy.UnmanagedReason(tt.labels) != "")
		})
	}
}

func createTestPullRegistry(t *testing.T, db *database.DB, localUrl, username, token string) {
	t.Helper()

	encryptedToken, err := crypto.Encrypt(token)
	require.NoError(t, err)

	reg := &registryInternal.ContainerRegistry{
		URL:          localUrl,
		Username:     username,
		Token:        encryptedToken,
		Enabled:      true,
		RegistryType: registryInternal.RegistryTypeGeneric,
	}
	require.NoError(t, db.WithContext(t.Context()).Create(reg).Error)
}

func decodeRegistryAuth(t *testing.T, encoded string) mobyRegistry.AuthConfig {
	t.Helper()

	cfg, err := mobyAuthConfig.Decode(encoded)
	require.NoError(t, err)
	return *cfg
}

func newTestDockerClient(t *testing.T, server *httptest.Server) *mobyClient.Client {
	t.Helper()

	httpClient := server.Client()
	cli, err := mobyClient.New(
		mobyClient.WithHost(server.URL),
		mobyClient.WithAPIVersion("1.41"),
		mobyClient.WithHTTPClient(httpClient),
	)
	require.NoError(t, err)

	t.Cleanup(func() {
		_ = cli.Close()
	})

	return cli
}

func newImagePullServerWithObserver(t *testing.T, inspectByRef map[string]mobyImage.InspectResponse, onPull func(fullRef, authHeader string)) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/images/create"):
			fullRef := strings.TrimSpace(r.URL.Query().Get("fromImage"))
			tag := strings.TrimSpace(r.URL.Query().Get("tag"))
			if fullRef != "" && tag != "" {
				lastSlash := strings.LastIndex(fullRef, "/")
				lastColon := strings.LastIndex(fullRef, ":")
				if lastColon <= lastSlash {
					fullRef += ":" + tag
				}
			}
			if onPull != nil {
				onPull(fullRef, strings.TrimSpace(r.Header.Get("X-Registry-Auth")))
			}

			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, map[string]string{"status": "Pulled", "id": fullRef})
			return
		case strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			path := r.URL.Path
			imagePathIndex := strings.Index(path, "/images/")
			if !assert.NotEqual(t, -1, imagePathIndex) {
				return
			}
			encodedRef := strings.TrimSuffix(path[imagePathIndex+len("/images/"):], "/json")
			imageRef, err := url.PathUnescape(encodedRef)
			if !assert.NoError(t, err) {
				return
			}

			inspect, ok := inspectByRef[imageRef]
			if !ok {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}

			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, inspect)) {
				return
			}
			return
		default:
			http.NotFound(w, r)
		}
	}))

	t.Cleanup(server.Close)

	return server
}

func setupProjectTestDB(t *testing.T) *database.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&projectInternal.Project{}, &settingsInternal.SettingVariable{}, &imageupdateInternal.ImageUpdateRecord{}, &eventInternal.Event{}))
	return &database.DB{DB: db}
}

func TestUpdaterService_ScopedPendingRecordsIsolation(t *testing.T) {
	db := setupProjectTestDB(t)
	imageRef := "registry.example.com/team/app:1.2.3"
	stored := []imageupdateInternal.ImageUpdateRecord{
		{
			ID:         "shared-image",
			Repository: "registry.example.com/team/app",
			Tag:        "1.2.3",
			HasUpdate:  true,
			UpdateType: imageupdateInternal.UpdateTypeDigest,
		},
		{
			ID:            "container::tag-a",
			ContainerID:   "tag-a",
			ImageID:       "shared-image",
			Repository:    "registry.example.com/team/app",
			Tag:           "1.2.3",
			HasUpdate:     true,
			UpdateType:    imageupdateInternal.UpdateTypeTag,
			LatestVersion: new("1.3.0"),
		},
		{
			ID:            "container::tag-b",
			ContainerID:   "tag-b",
			ImageID:       "shared-image",
			Repository:    "registry.example.com/team/app",
			Tag:           "1.2.3",
			HasUpdate:     true,
			UpdateType:    imageupdateInternal.UpdateTypeTag,
			LatestVersion: new("1.2.4"),
		},
	}
	require.NoError(t, db.Create(&stored).Error)
	containers := []mobyContainer.Summary{
		{
			ID:      "tag-a",
			Image:   imageRef,
			ImageID: "shared-image",
			Labels:  map[string]string{labels.LabelUpdateStrategy: "tag"},
			State:   mobyContainer.StateRunning,
		},
		{
			ID:      "tag-b",
			Image:   imageRef,
			ImageID: "shared-image",
			Labels:  map[string]string{labels.LabelUpdateStrategy: "tag"},
			State:   mobyContainer.StateRunning,
		},
		{
			ID:      "digest-a",
			Image:   imageRef,
			ImageID: "shared-image",
			Labels:  map[string]string{labels.LabelUpdateStrategy: "digest"},
			State:   mobyContainer.StateRunning,
		},
		{
			ID:      "digest-b",
			Image:   imageRef,
			ImageID: "shared-image",
			Labels:  map[string]string{labels.LabelUpdateStrategy: "digest"},
			State:   mobyContainer.StateRunning,
		},
	}
	server := newUpdaterApplyPendingDockerServer(t, containers, nil, nil, nil)
	dockerSvc := newSettingsDockerService(t, newTestDockerClient(t, server))
	require.NoError(t, db.AutoMigrate(&notificationInternal.NotificationSettings{}))
	notif := newTestNotificationService(t, db)
	imageUpdates := imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
		DB:                  db,
		ActivityService:     newTestActivityService(t, db),
		DockerService:       dockerSvc,
		NotificationService: notif,
	})
	svc, err := NewUpdaterService(UpdaterServiceParams{
		DB:                  db,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService:     newTestActivityService(t, db),
		DockerService:       dockerSvc,
		ImageUpdateService:  imageUpdates,
		NotificationService: notif,
	})
	require.NoError(t, err)
	records, err := svc.PendingImageUpdates(t.Context())
	require.NoError(t, err)
	require.Len(t, records, 4)
	byContainer := map[string]updater.ImageUpdateRecord{}
	for _, record := range records {
		byContainer[record.ContainerID] = record
	}
	assert.Equal(t, "1.3.0", *byContainer["tag-a"].LatestVersion)
	assert.Equal(t, "1.2.4", *byContainer["tag-b"].LatestVersion)
	assert.Equal(t, updater.UpdateTypeDigest, byContainer["digest-a"].UpdateType)
	assert.Equal(t, updater.UpdateTypeDigest, byContainer["digest-b"].UpdateType)
	assert.Equal(t, "shared-image", byContainer["digest-b"].ID)

	require.NoError(t, svc.ClearImageUpdateRecord(t.Context(), byContainer["tag-a"]))
	var pending []imageupdateInternal.ImageUpdateRecord
	require.NoError(t, db.Where("has_update = ?", true).Find(&pending).Error)
	var pendingIDs []string
	for _, record := range pending {
		pendingIDs = append(pendingIDs, record.ID)
	}
	assert.ElementsMatch(t, []string{"shared-image", "container::tag-b"}, pendingIDs)
}

func TestUpdaterService_SharedDigestRecordClearing(t *testing.T) {
	for _, tt := range []struct {
		name           string
		remainingImage string
		wantPending    bool
	}{
		{
			name:           "another container still needs image",
			remainingImage: "old-image",
			wantPending:    true,
		},
		{
			name:           "all digest containers updated",
			remainingImage: "new-image",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := setupProjectTestDB(t)
			imageRef := "registry.example.com/team/app:1.2.3"
			record := imageupdateInternal.ImageUpdateRecord{
				ID:         "shared-image",
				Repository: "registry.example.com/team/app",
				Tag:        "1.2.3",
				HasUpdate:  true,
				UpdateType: imageupdateInternal.UpdateTypeDigest,
			}
			require.NoError(t, db.Create(&record).Error)
			containers := []mobyContainer.Summary{
				{
					ID:      "updated",
					Image:   imageRef,
					ImageID: "new-image",
					Labels:  map[string]string{labels.LabelUpdateStrategy: "digest"},
					State:   mobyContainer.StateRunning,
				},
				{
					ID:      "remaining",
					Image:   imageRef,
					ImageID: tt.remainingImage,
					Labels:  map[string]string{labels.LabelUpdateStrategy: "digest"},
					State:   mobyContainer.StateRunning,
				},
				{
					ID:      "separate-tag-policy",
					Image:   imageRef,
					ImageID: "old-image",
					Labels:  map[string]string{labels.LabelUpdateStrategy: "tag"},
					State:   mobyContainer.StateRunning,
				},
			}
			server := newUpdaterApplyPendingDockerServer(t, containers, nil, nil, map[string]mobyImage.InspectResponse{imageRef: {ID: "new-image"}})
			dockerSvc := newSettingsDockerService(t, newTestDockerClient(t, server))
			svc, err := NewUpdaterService(UpdaterServiceParams{
				DB:              db,
				EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
				ActivityService: newTestActivityService(t, db),
				DockerService:   dockerSvc,
			})
			require.NoError(t, err)
			require.NoError(t, svc.ClearImageUpdateRecord(t.Context(), updater.ImageUpdateRecord{
				ContainerID: "updated",
				ID:          record.ID,
				Repository:  record.Repository,
				Tag:         record.Tag,
				HasUpdate:   record.HasUpdate,
				UpdateType:  updater.UpdateType(record.UpdateType),
			}))
			var actual imageupdateInternal.ImageUpdateRecord
			require.NoError(t, db.First(&actual, "id = ?", record.ID).Error)
			assert.Equal(t, tt.wantPending, actual.HasUpdate)
		})
	}
}

func (projectCheckRegistry) ListTags(context.Context, string) ([]string, error) {
	return []string{"3.20.0", "3.20.1", "3.20.2"}, nil
}

func (projectCheckRegistry) ImageDigest(context.Context, string) (string, error) {
	return "sha256:" + strings.Repeat("a", 64), nil
}

func TestUpdaterProjectChecksWithoutContainers(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !assert.Contains(t, r.URL.Path, "/images/", "project checks must not need containers") {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		digest := "sha256:" + strings.Repeat("a", 64)
		if !assert.NoError(t, json.MarshalWrite(w, mobyImage.InspectResponse{ID: digest, RepoDigests: []string{"alpine@" + digest}})) {
			return
		}
	}))
	defer server.Close()
	puller := &fakeImagePuller{}
	engine, err := updater.New(updater.Config{
		DockerClientProvider:   fakeDockerClientProvider{client: newTestDockerClient(t, server)},
		RegistryTagLister:      projectCheckRegistry{},
		RegistryDigestResolver: projectCheckRegistry{},
		ImagePuller:            puller,
	})
	require.NoError(t, err)
	service := &UpdaterService{engine: engine, deps: updaterDependencies{Docker: newSettingsDockerService(t, newTestDockerClient(t, server))}}
	for _, metadata := range []bool{false, true} {
		for _, tt := range []struct {
			name, constraint, target string
			available                bool
		}{
			{
				name:       "first",
				constraint: "=3.20.1",
				target:     "3.20.1",
				available:  true,
			},
			{
				name:       "second",
				constraint: "=3.20.2",
				target:     "3.20.2",
				available:  true,
			},
			{
				name:       "control",
				constraint: "=3.20.0",
				target:     "3.20.0",
			},
		} {
			localConfig := composeTypes.ServiceConfig{
				Name:   tt.name,
				Image:  "alpine:3.20.0",
				Labels: map[string]string{labels.LabelUpdateConstraint: tt.constraint},
			}
			if metadata {
				compose := "x-arcane:\n  updater:\n    strategy: auto\nservices:\n  %s:\n    image: alpine:3.20.0\n    x-arcane:\n      updater:\n        constraint: %q\n"
				model, loadErr := projects.LoadComposeProjectFromContent(t.Context(), types.ComposeContentOptions{
					ProjectName:    "metadata",
					WorkingDir:     t.TempDir(),
					ComposeContent: fmt.Sprintf(compose, tt.name, tt.constraint),
				})
				require.NoError(t, loadErr)
				localConfig = model.Services[tt.name]
			}
			record := service.checkProjectService(t.Context(), "project", localConfig, nil, nil)
			require.Nil(t, record.LastError)
			require.Equal(t, tt.available, record.HasUpdate)
			require.Equal(t, tt.target, *record.LatestVersion)
			require.Equal(t, "project", record.ProjectID)
			require.Empty(t, record.ContainerID)
		}
	}
	require.Empty(t, puller.pulled)
}

func TestSingleUpdatePersistsSuccessfulActivity(t *testing.T) {
	db := setupProjectTestDB(t)
	require.NoError(t, db.AutoMigrate(&activityInternal.Activity{}, &activityInternal.ActivityMessage{}, &AutoUpdateRecord{}))
	pool, err := db.DB.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	immutableRef := "registry.example.com/app@sha256:" + strings.Repeat("a", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{{
				ID:    "app",
				Names: []string{"/app"},
				Image: immutableRef,
				State: "running",
			}})) {
				return
			}
		case strings.HasSuffix(r.URL.Path, "/containers/app/json"):
			inspect := mobyContainer.InspectResponse{
				ID:     "app",
				Name:   "/app",
				Image:  "sha256:baseline",
				Config: &mobyContainer.Config{Image: immutableRef},
				State:  &mobyContainer.State{StartedAt: "baseline", Running: true},
			}
			if !assert.NoError(t, json.MarshalWrite(w, inspect)) {
				return
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	dockerSvc := newSettingsDockerService(t, newTestDockerClient(t, server))
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })
	activityService := activityInternal.NewActivityService(db, settingsService)
	harness := flowtest.New(t, activityService)
	admission := runs.NewAdmission(harness.Runtime.Service(), t.Name())
	require.NoError(t, admission.Register(harness.Runtime))
	svc, err := NewUpdaterService(UpdaterServiceParams{
		DB:              db,
		SettingsService: settingsService,
		DockerService:   dockerSvc,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService: activityService,
		Admission:       admission,
	})
	require.NoError(t, err)
	require.NoError(t, svc.execution.RegisterWorkflows(harness.Engine))
	harness.Start(t)
	accepted, err := svc.AcceptSingleContainerUpdate(t.Context(), "app")
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		detail, getActivityDetailErr := activityService.GetActivityDetail(t.Context(), "0", accepted.ID, 1)
		return getActivityDetailErr == nil && detail.Activity.Status == types.ActivityStatusSuccess
	}, 5*time.Second, 10*time.Millisecond)
	detail, err := activityService.GetActivityDetail(t.Context(), "0", accepted.ID, 1)
	require.NoError(t, err)
	require.Equal(t, types.ActivityStatusSuccess, detail.Activity.Status)
}

func TestUpdaterService_WorkflowDefinitionsAreVersioned(t *testing.T) {
	db := setupProjectTestDB(t)
	harness := flowtest.New(t, activityInternal.NewActivityService(db, nil))
	imageUpdates := imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
		DB:              db,
		ActivityService: newTestActivityService(t, db),
	})
	require.NoError(t, imageUpdates.RegisterWorkflows(harness.Engine))
	svc, err := NewUpdaterService(UpdaterServiceParams{
		DB:                 db,
		EventService:       eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService:    newTestActivityService(t, db),
		ImageUpdateService: imageUpdates,
	})
	require.NoError(t, err)
	require.NoError(t, svc.RegisterWorkflows(harness.Engine))
	harness.Start(t)

	// auto-update embeds image-check, so bumping image-check also requires bumping auto-update.
	flowtest.AssertDefinitions(t, harness)
}

func TestUpdaterService_AutoUpdateDeferral(t *testing.T) {
	ctx := t.Context()
	db := setupProjectTestDB(t)
	now := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	require.NoError(t, db.Create(&[]imageupdateInternal.ImageUpdateRecord{
		{
			ID:           "young",
			Repository:   "registry.example.com/young",
			Tag:          "latest",
			HasUpdate:    true,
			LatestSeenAt: new(now.Add(-time.Hour)),
		},
		{
			ID:           "old",
			Repository:   "registry.example.com/old",
			Tag:          "latest",
			HasUpdate:    true,
			LatestSeenAt: new(now.Add(-48 * time.Hour)),
		},
		{
			ID:         "unseen",
			Repository: "registry.example.com/unseen",
			Tag:        "latest",
			HasUpdate:  true,
		},
	}).Error)
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(ctx))) })
	require.NoError(t, settingsService.SetIntSetting(ctx, "autoUpdateDelay", 24))
	svc, err := NewUpdaterService(UpdaterServiceParams{
		DB:              db,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService: activityInternal.NewActivityService(db, settingsService),
		SettingsService: settingsService,
	})
	require.NoError(t, err)

	require.NoError(t, settingsService.UpdateSetting(ctx, "autoUpdateExcludedContainers", "listed"))

	deferred, err := svc.autoUpdateDeferral(ctx, now)
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(ctx, "autoUpdateMode", settingsInternal.ContainerModeInclude))
	deferredInclude, err := svc.autoUpdateDeferral(ctx, now)
	require.NoError(t, err)

	tests := []struct {
		labels  map[string]string
		name    string
		id      string
		names   []string
		include bool
		want    bool
	}{
		{name: "younger than the environment delay", id: "young", want: true},
		{name: "older than the environment delay", id: "old"},
		{name: "missing first-seen time defers", id: "unseen", want: true},
		{name: "label override of 0 applies immediately", id: "young", labels: map[string]string{imageref.UpdateDelayLabel: "0"}},
		{name: "label override longer than the age defers", id: "old", labels: map[string]string{imageref.UpdateDelayLabel: "72"}, want: true},
		{name: "invalid label falls back to the environment delay", id: "young", labels: map[string]string{imageref.UpdateDelayLabel: "-1"}, want: true},
		{name: "oversized label is capped instead of ignored", id: "old", labels: map[string]string{imageref.UpdateDelayLabel: "3000000"}, want: true},
		{name: "opted-out container is never planned", id: "old", labels: map[string]string{labels.LabelUpdater: "false"}, want: true},
		{name: "container listed in exclude mode is never planned", id: "old", names: []string{"/listed"}, want: true},
		{name: "unlisted container in exclude mode is planned", id: "old", names: []string{"/other"}},
		{name: "unlisted container in include mode is never planned", id: "old", names: []string{"/other"}, include: true, want: true},
		{name: "container listed in include mode is planned", id: "old", names: []string{"/listed"}, include: true},
		{name: "container labelled in include mode is planned", id: "old", labels: map[string]string{labels.LabelUpdater: "true"}, include: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			skip := deferred
			if tt.include {
				skip = deferredInclude
			}
			require.Equal(t, tt.want, skip(updater.ImageUpdateRecord{ID: tt.id}, mobyContainer.Summary{Labels: tt.labels, Names: tt.names}))
		})
	}
}

func TestUpdaterService_AutoUpdateDeferral_VulnerabilityGateBlock(t *testing.T) {
	ctx := t.Context()
	db := setupProjectTestDB(t)
	require.NoError(t, db.Create(&[]imageupdateInternal.ImageUpdateRecord{
		{
			ID:            "blocked",
			Repository:    "registry.example.com/blocked",
			Tag:           "latest",
			HasUpdate:     true,
			BlockedReason: new("1 critical (limit 0)"),
			BlockedPolicy: new("critical=0;high=-1;medium=-1;low=-1"),
		},
		{
			ID:            "blocked-old-policy",
			Repository:    "registry.example.com/old-policy",
			Tag:           "latest",
			HasUpdate:     true,
			BlockedReason: new("6 critical (limit 5)"),
			BlockedPolicy: new("critical=5;high=-1;medium=-1;low=-1"),
		},
		{
			ID:         "pending",
			Repository: "registry.example.com/pending",
			Tag:        "latest",
			HasUpdate:  true,
		},
	}).Error)
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(ctx))) })
	require.NoError(t, settingsService.SetIntSetting(ctx, "autoUpdateDelay", 0))
	require.NoError(t, settingsService.SetBoolSetting(ctx, types.FeatureVulnerabilityManagementSettingKey, true))
	require.NoError(t, settingsService.SetBoolSetting(ctx, "vulnerabilityUpdateGateEnabled", true))
	require.NoError(t, settingsService.SetIntSetting(ctx, "vulnerabilityUpdateGateMaxCritical", 0))
	require.NoError(t, settingsService.SetIntSetting(ctx, "vulnerabilityUpdateGateMaxHigh", -1))
	require.NoError(t, settingsService.SetIntSetting(ctx, "vulnerabilityUpdateGateMaxMedium", -1))
	require.NoError(t, settingsService.SetIntSetting(ctx, "vulnerabilityUpdateGateMaxLow", -1))
	svc, err := NewUpdaterService(UpdaterServiceParams{
		DB:              db,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService: activityInternal.NewActivityService(db, settingsService),
		SettingsService: settingsService,
	})
	require.NoError(t, err)

	deferred, err := svc.autoUpdateDeferral(ctx, time.Now())
	require.NoError(t, err)
	assert.True(t, deferred(updater.ImageUpdateRecord{ID: "blocked"}, mobyContainer.Summary{}))
	assert.False(t, deferred(updater.ImageUpdateRecord{ID: "blocked-old-policy"}, mobyContainer.Summary{}))
	assert.False(t, deferred(updater.ImageUpdateRecord{ID: "pending"}, mobyContainer.Summary{}))

	require.NoError(t, settingsService.SetBoolSetting(ctx, "vulnerabilityUpdateGateEnabled", false))
	deferred, err = svc.autoUpdateDeferral(ctx, time.Now())
	require.NoError(t, err)
	assert.False(t, deferred(updater.ImageUpdateRecord{ID: "blocked"}, mobyContainer.Summary{}))
}

func updaterScopeContext(t *testing.T, target string, bodies map[string]any) context.Context {
	t.Helper()
	return httpx.WithEnvironmentScope(t.Context(), &httpx.EnvironmentScope{
		IDs:     []string{"a", "b", "c"},
		Request: httptest.NewRequest(http.MethodGet, target, http.NoBody),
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
}

func TestAggregateHistoryMergesNewestFirst(t *testing.T) {
	now := time.Now()
	ctx := updaterScopeContext(t, "/api/agents/a,b,c/updater/history", map[string]any{
		"a": types.ApiResponse[[]types.AutoUpdateRecord]{
			Success: true,
			Data: []types.AutoUpdateRecord{
				{ID: "a1", StartTime: now},
				{ID: "a2", StartTime: now.Add(-2 * time.Hour)},
			},
		},
		"b": types.ApiResponse[[]types.AutoUpdateRecord]{
			Success: true,
			Data:    []types.AutoUpdateRecord{{ID: "b1", StartTime: now.Add(-time.Hour)}},
		},
	})

	body, err := (&UpdaterService{}).AggregateHistory(ctx, 2)
	require.NoError(t, err)

	require.Len(t, body.Data, 2)
	require.Equal(t, "a1", body.Data[0].ID)
	require.Equal(t, "b1", body.Data[1].ID)
	require.Equal(t, "Env b", body.Data[1].EnvironmentName)
	require.Len(t, body.FailedEnvironments, 1)
}

func newTestActivityService(t *testing.T, db *database.DB) *activityInternal.ActivityService {
	t.Helper()
	require.NoError(t, db.AutoMigrate(&settingsInternal.SettingVariable{}, &activityInternal.Activity{}, &activityInternal.ActivityMessage{}))
	return activityInternal.NewActivityService(db, newTestSettingsService(t, db))
}

func newTestSettingsService(t *testing.T, db *database.DB) *settingsInternal.SettingsService {
	t.Helper()
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context())))
	})
	return settingsService
}

func newTestNotificationService(t *testing.T, db *database.DB) *notificationInternal.NotificationService {
	t.Helper()
	settingsService := newTestSettingsService(t, db)
	require.NoError(t, db.AutoMigrate(&eventInternal.Event{}, &environmentInternal.Environment{}, &notificationInternal.NotificationSettings{}))
	cfg := &config.Config{}
	eventService := eventInternal.NewEventService(db, cfg, nil)
	return notificationInternal.NewNotificationService(notificationInternal.NotificationServiceParams{
		DB:     db,
		Config: cfg,
		EnvironmentSvc: environmentInternal.NewEnvironmentService(environmentInternal.EnvironmentServiceParams{
			DB:              db,
			EventService:    eventService,
			SettingsService: settingsService,
		}),
		EventSvc: eventService,
		APNSSvc: apnsInternal.NewApnsService(apnsInternal.ApnsServiceParams{
			LifecycleCtx:    t.Context(),
			DB:              db,
			Config:          cfg,
			SettingsService: settingsService,
			EventService:    eventService,
		}),
		SettingsService: settingsService,
	})
}

func (f *fakeVulnerabilityScanner) ScanImageAndWait(_ context.Context, _, imageID string, _ types.Actor) (*types.VulnerabilityScanResult, error) {
	f.scanned = append(f.scanned, imageID)
	return f.result, f.err
}

func newGateDockerServer(t *testing.T, digest string) (*httptest.Server, *gateDockerCalls) {
	t.Helper()
	calls := &gateDockerCalls{present: map[string]bool{}}
	refFrom := func(path, prefix, suffix string) string {
		index := strings.Index(path, prefix)
		if index < 0 {
			return ""
		}
		ref, err := url.PathUnescape(strings.TrimSuffix(path[index+len(prefix):], suffix))
		if err != nil {
			return ""
		}
		return ref
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.mu.Lock()
		defer calls.mu.Unlock()
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/images/create"):
			fromImage, tag := r.URL.Query().Get("fromImage"), r.URL.Query().Get("tag")
			ref := fromImage
			switch {
			case strings.HasPrefix(tag, "sha256:"):
				ref = fromImage + "@" + tag
			case tag != "" && !strings.Contains(fromImage, "@"):
				ref = fromImage + ":" + tag
			}
			calls.pulls = append(calls.pulls, ref)
			calls.present[ref] = true
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, map[string]string{"status": "Pulled", "id": ref})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/tag"):
			target := r.URL.Query().Get("repo") + ":" + r.URL.Query().Get("tag")
			calls.tags = append(calls.tags, target)
			calls.present[target] = true
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/images/"):
			ref := refFrom(r.URL.Path, "/images/", "")
			calls.removed = append(calls.removed, ref)
			delete(calls.present, ref)
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, []mobyImage.DeleteResponse{{Deleted: "sha256:scanned-image"}})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/distribution/"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, map[string]any{
				"Descriptor": map[string]any{
					"mediaType": "application/vnd.oci.image.index.v1+json",
					"digest":    digest,
					"size":      1,
				},
			})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			ref := refFrom(r.URL.Path, "/images/", "/json")
			if !calls.present[ref] {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				_ = json.MarshalWrite(w, map[string]string{"message": "No such image: " + ref})
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, mobyImage.InspectResponse{ID: "sha256:scanned-image"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server, calls
}

func newGateTestUpdater(t *testing.T, db *database.DB, server *httptest.Server, scanner vulnerabilityInternal.ImageScanner) *UpdaterService {
	t.Helper()
	ctx := t.Context()
	require.NoError(t, db.AutoMigrate(&registryInternal.ContainerRegistry{}, &kvInternal.KVEntry{}))
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(ctx))) })
	require.NoError(t, settingsService.SetBoolSetting(ctx, types.FeatureVulnerabilityManagementSettingKey, true))
	require.NoError(t, settingsService.SetBoolSetting(ctx, "vulnerabilityUpdateGateEnabled", true))
	require.NoError(t, settingsService.SetIntSetting(ctx, "vulnerabilityUpdateGateMaxCritical", 0))
	require.NoError(t, settingsService.SetIntSetting(ctx, "vulnerabilityUpdateGateMaxHigh", -1))
	require.NoError(t, settingsService.SetIntSetting(ctx, "vulnerabilityUpdateGateMaxMedium", -1))
	require.NoError(t, settingsService.SetIntSetting(ctx, "vulnerabilityUpdateGateMaxLow", -1))
	dockerSvc := newSettingsDockerService(t, newTestDockerClient(t, server))
	cfg := &config.Config{}
	eventSvc := eventInternal.NewEventService(db, cfg, nil)
	activitySvc := activityInternal.NewActivityService(db, settingsService)
	registrySvc := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
		DB: db,
		DockerClient: func(ctx context.Context) (registryInternal.RegistryDaemonClient, error) {
			return dockerSvc.GetClient(ctx)
		},
		KVService:       kvInternal.NewKVService(db),
		SettingsService: settingsService,
	})
	imageUpdateSvc := imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
		DB:              db,
		ActivityService: activitySvc,
		SettingsService: settingsService,
		DockerService:   dockerSvc,
		EventService:    eventSvc,
		RegistryService: registrySvc,
	})
	imageSvc := imageInternal.NewImageService(imageInternal.ImageServiceParams{
		DB:                 db,
		DockerService:      dockerSvc,
		RegistryService:    registrySvc,
		ImageUpdateService: imageUpdateSvc,
		EventService:       eventSvc,
		SettingsService:    settingsService,
		VulnerabilityService: vulnerabilityInternal.NewVulnerabilityService(vulnerabilityInternal.VulnerabilityServiceParams{
			DB:              db,
			Config:          cfg,
			DockerService:   dockerSvc,
			EventService:    eventSvc,
			SettingsService: settingsService,
			NotificationService: notificationInternal.NewNotificationService(notificationInternal.NotificationServiceParams{
				DB:     db,
				Config: cfg,
			}),
			ActivityService: activitySvc,
			KVService:       kvInternal.NewKVService(db),
		}),
	})
	projectSvc := projectInternal.NewProjectService(projectInternal.ProjectServiceParams{
		DB:            db,
		DockerService: newUnreachableDockerService(t),
	})
	svc, err := NewUpdaterService(UpdaterServiceParams{
		DB:                   db,
		EventService:         eventSvc,
		ActivityService:      activitySvc,
		SettingsService:      settingsService,
		DockerService:        dockerSvc,
		ProjectService:       projectSvc,
		ImageService:         imageSvc,
		ImageUpdateService:   imageUpdateSvc,
		VulnerabilityService: scanner,
		BuildService:         newTestBuildService(t, db, dockerSvc, settingsService),
	})
	require.NoError(t, err)
	return svc
}

func newTestBuildService(t *testing.T, db *database.DB, dockerSvc *dockerInternal.DockerClientService, settingsService *settingsInternal.SettingsService) *buildInternal.BuildService {
	t.Helper()
	eventSvc := eventInternal.NewEventService(db, &config.Config{}, nil)
	buildSvc, err := buildInternal.NewBuildService(buildInternal.BuildServiceParams{
		DB:            db,
		LocalSettings: settingsService,
		DockerService: dockerSvc,
		GitRepository: gitrepoInternal.NewGitRepositoryService(gitrepoInternal.GitRepositoryServiceParams{
			DB:                    db,
			WorkDir:               t.TempDir(),
			EventService:          eventSvc,
			SettingsService:       settingsService,
			CheckRemoteReferences: func(context.Context, string) error { return nil },
		}),
		EventService: eventSvc,
	})
	require.NoError(t, err)
	return buildSvc
}

func TestUpdaterService_PullImageVulnerabilityGate(t *testing.T) {
	const imageRef = "registry.example.com/team/app:latest"
	digest := "sha256:" + strings.Repeat("a", 64)
	digestRef := "registry.example.com/team/app@" + digest
	tests := []struct {
		scanner     *fakeVulnerabilityScanner
		name        string
		wantErr     string
		wantBlocked string
		wantPulls   []string
		wantTags    []string
		wantRemoved []string
		wantForbid  bool
	}{
		{
			name:      "allowed image is tagged without a second pull",
			scanner:   &fakeVulnerabilityScanner{result: &types.VulnerabilityScanResult{Summary: &types.VulnerabilitySeveritySummary{High: 4}}},
			wantPulls: []string{digestRef},
			wantTags:  []string{imageRef},
		},
		{
			name:        "rejected image is removed and its update blocked",
			scanner:     &fakeVulnerabilityScanner{result: &types.VulnerabilityScanResult{Summary: &types.VulnerabilitySeveritySummary{Critical: 1}}},
			wantErr:     vulnerabilityInternal.UpdateGateBlockedPrefix + "1 critical (limit 0)",
			wantPulls:   []string{digestRef},
			wantRemoved: []string{digestRef},
			wantBlocked: "1 critical (limit 0)",
			wantForbid:  true,
		},
		{
			name:        "scan error fails without a block",
			scanner:     &fakeVulnerabilityScanner{err: errors.New("trivy unavailable")},
			wantErr:     vulnerabilityInternal.UpdateGateScanFailedPrefix + "trivy unavailable",
			wantPulls:   []string{digestRef},
			wantRemoved: []string{digestRef},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupProjectTestDB(t)
			require.NoError(t, db.Create(&imageupdateInternal.ImageUpdateRecord{
				ID:           "sha256:current-image",
				Repository:   "registry.example.com/team/app",
				Tag:          "latest",
				UpdateType:   imageupdateInternal.UpdateTypeDigest,
				LatestDigest: new(digest),
				HasUpdate:    true,
			}).Error)
			server, calls := newGateDockerServer(t, digest)
			svc := newGateTestUpdater(t, db, server, tt.scanner)
			ctx := context.WithValue(t.Context(), approvedImagesKey{}, &approvedImages{refs: map[string]string{}})

			err := svc.PullImage(ctx, imageRef, io.Discard)

			if tt.wantErr == "" {
				require.NoError(t, err)
				assert.Equal(t, map[string]string{refs.NormalizeImageUpdateRef(imageRef): digestRef}, approvedImageRefs(ctx))
			} else {
				require.EqualError(t, err, tt.wantErr)
				assert.Equal(t, tt.wantForbid, errors.Is(err, common.ErrForbidden))
				assert.Empty(t, approvedImageRefs(ctx))
			}
			assert.Equal(t, []string{"sha256:scanned-image"}, tt.scanner.scanned)
			assert.Equal(t, tt.wantPulls, calls.pulls)
			assert.Equal(t, tt.wantTags, calls.tags)
			assert.Equal(t, tt.wantRemoved, calls.removed)
			var record imageupdateInternal.ImageUpdateRecord
			require.NoError(t, db.Where("id = ?", "sha256:current-image").First(&record).Error)
			assert.Equal(t, tt.wantBlocked, kit.FromPtr(record.BlockedReason))
		})
	}
}

func (fakeSkippedWorkflowTask) DecodeOutput(string, any) error { return workflow.ErrStepSkipped }

func TestUpdaterService_ApplyAutoUpdateBusyWithPendingSource(t *testing.T) {
	ctx := t.Context()
	db := setupProjectTestDB(t)
	require.NoError(t, db.Create(&imageupdateInternal.ImageUpdateRecord{
		ID:               "source-1",
		ContainerID:      "iii999",
		Repository:       "local/solo",
		Tag:              "latest",
		UpdateType:       imageupdateInternal.UpdateTypeSource,
		HasUpdate:        true,
		NotificationSent: true,
	}).Error)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/containers/json") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(admissionTestContainers))
	}))
	t.Cleanup(server.Close)

	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(ctx))) })
	require.NoError(t, settingsService.SetIntSetting(ctx, "autoUpdateDelay", 0))

	dockerSvc := newSettingsDockerService(t, newTestDockerClient(t, server))
	eventSvc := eventInternal.NewEventService(db, &config.Config{}, nil)
	activitySvc := activityInternal.NewActivityService(db, settingsService)
	harness := flowtest.New(t, activitySvc)
	admission := runs.NewAdmission(harness.Runtime.Service(), t.Name())
	require.NoError(t, admission.Register(harness.Runtime))
	harness.Start(t)

	svc, err := NewUpdaterService(UpdaterServiceParams{
		DB:              db,
		SettingsService: settingsService,
		DockerService:   dockerSvc,
		EventService:    eventSvc,
		ActivityService: activitySvc,
		Admission:       admission,
		ImageUpdateService: imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
			DB:              db,
			DockerService:   dockerSvc,
			SettingsService: settingsService,
		}),
		BuildService: newTestBuildService(t, db, dockerSvc, settingsService),
	})
	require.NoError(t, err)

	held, admitted, err := admission.TryAcquire(ctx, types.SchedulerAdmissionKey{Scope: "updater", ID: "container:solo"})
	require.NoError(t, err)
	require.True(t, admitted)
	defer held.Release(ctx)

	runCtx := jobcontext.WithExecution(ctx, types.SchedulerRun{
		ID:      "run",
		Outcome: types.SchedulerOutcome{Targets: []types.TargetOutcome{{ID: "auto-update", RecoveryData: []byte(`{}`)}}},
	}, nil)
	out, err := svc.applyAutoUpdate(runCtx, flow.Task{Task: fakeSkippedWorkflowTask{}})
	require.NoError(t, err)
	applied, ok := out.(autoUpdateApplied)
	require.True(t, ok)
	assert.False(t, applied.Completed)
	assert.True(t, applied.Busy)
	assert.False(t, applied.Started)
}
