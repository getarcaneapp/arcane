package updater

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyImage "github.com/moby/moby/api/types/image"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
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
	"getarcane.dev/arcane/v3/internal/scheduler/flow/flowtest"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	vulnerabilityInternal "getarcane.dev/arcane/v3/internal/vulnerability"
	"getarcane.dev/arcane/v3/pkg/imageref"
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

func setupProjectTestDB(t *testing.T) *database.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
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
		{name: "oversized label is capped instead of ignored", id: "old", labels: map[string]string{imageref.UpdateDelayLabel: "3000000"}, want: true},
		{name: "opted-out container is never planned", id: "old", labels: map[string]string{labels.LabelUpdater: "false"}, want: true},
		{name: "container listed in exclude mode is never planned", id: "old", names: []string{"/listed"}, want: true},
		{name: "unlisted container in include mode is never planned", id: "old", names: []string{"/other"}, include: true, want: true},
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
