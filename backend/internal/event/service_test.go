package event

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyEvents "github.com/moby/moby/api/types/events"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/internal/event/children/correlation"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

func setupEventServiceTestDB(t *testing.T) *database.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&Event{}))
	return &database.DB{DB: db}
}

func TestEventService_CreateEvent_NormalizesActor(t *testing.T) {
	ctx := t.Context()
	db := setupEventServiceTestDB(t)
	svc := NewEventService(db, &config.Config{}, nil)

	t.Run("falls back to system when actor is missing", func(t *testing.T) {
		evt, err := svc.CreateEvent(ctx, CreateEventRequest{
			Type:     EventTypeSystemAutoUpdate,
			Severity: EventSeverityInfo,
			Title:    "System task",
		})
		require.NoError(t, err)
		require.NotNil(t, evt.UserID)
		require.NotNil(t, evt.Username)
		require.Equal(t, "system", *evt.UserID)
		require.Equal(t, "System", *evt.Username)
	})

	t.Run("copies user id to username when username is missing", func(t *testing.T) {
		evt, err := svc.CreateEvent(ctx, CreateEventRequest{
			Type:     EventTypeProjectDeploy,
			Severity: EventSeverityInfo,
			Title:    "Deploy",
			UserID:   new("u-123"),
		})
		require.NoError(t, err)
		require.NotNil(t, evt.UserID)
		require.NotNil(t, evt.Username)
		require.Equal(t, "u-123", *evt.UserID)
		require.Equal(t, "u-123", *evt.Username)
	})

	t.Run("copies username to user id when user id is missing", func(t *testing.T) {
		evt, err := svc.CreateEvent(ctx, CreateEventRequest{
			Type:     EventTypeProjectDeploy,
			Severity: EventSeverityInfo,
			Title:    "Deploy",
			Username: new("kmendell"),
		})
		require.NoError(t, err)
		require.NotNil(t, evt.UserID)
		require.NotNil(t, evt.Username)
		require.Equal(t, "kmendell", *evt.UserID)
		require.Equal(t, "kmendell", *evt.Username)
	})

	t.Run("records the manager user behind a proxied request", func(t *testing.T) {
		proxiedCtx := activity.WithProxyInitiator(ctx, "agent", types.Actor{ID: "manager-user", Username: "kmendell"})
		evt, err := svc.CreateEvent(proxiedCtx, CreateEventRequest{Type: EventTypeProjectDeploy, Title: "Deploy", UserID: new("agent"), Username: new("agent")})
		require.NoError(t, err)
		require.Equal(t, "manager-user", *evt.UserID)
		require.Equal(t, "kmendell", *evt.Username)

		evt, err = svc.CreateEvent(proxiedCtx, CreateEventRequest{Type: EventTypeProjectDeploy, Title: "Deploy", UserID: new("u-123"), Username: new("other")})
		require.NoError(t, err)
		require.Equal(t, "u-123", *evt.UserID)
	})
}

func TestEventService_DeleteEvents_OnlyGivenEnvironments(t *testing.T) {
	ctx := t.Context()
	db := setupEventServiceTestDB(t)
	svc := NewEventService(db, &config.Config{}, nil)

	for _, environmentID := range []string{"0", "env-a", "env-b"} {
		_, err := svc.CreateEvent(ctx, CreateEventRequest{Type: EventTypeContainerStart, Title: "event", EnvironmentID: new(environmentID)})
		require.NoError(t, err)
	}

	before := svc.EnvironmentChanges("env-a").Kinds
	untouched := svc.EnvironmentChanges("env-b").Kinds
	require.NoError(t, svc.DeleteEvents(ctx, "0,env-a"))
	require.NotEqual(t, before, svc.EnvironmentChanges("env-a").Kinds)
	require.Equal(t, untouched, svc.EnvironmentChanges("env-b").Kinds)
	counts, err := svc.GetEventSeverityCounts(ctx, "")
	require.NoError(t, err)
	require.Equal(t, int64(1), counts.Total)

	require.NoError(t, svc.DeleteEvents(ctx, ""))
	counts, err = svc.GetEventSeverityCounts(ctx, "")
	require.NoError(t, err)
	require.Zero(t, counts.Total)
}

func TestEventService_ListEventsPaginated_TypeCategoryFilter(t *testing.T) {
	ctx := t.Context()
	db := setupEventServiceTestDB(t)
	svc := NewEventService(db, &config.Config{}, nil)

	for _, eventType := range []EventType{
		EventTypeContainerStart,
		EventTypeContainerStop,
		EventTypeImagePull,
	} {
		_, err := svc.CreateEvent(ctx, CreateEventRequest{Type: eventType, Title: "event"})
		require.NoError(t, err)
	}

	listWithTypeFilter := func(value string) []string {
		events, _, err := svc.ListEventsPaginated(ctx, pagination.QueryParams{
			Limit:   10,
			Filters: map[string]string{"type": value},
		})
		require.NoError(t, err)
		types := make([]string, 0, len(events))
		for _, e := range events {
			types = append(types, e.Type)
		}
		return types
	}

	require.ElementsMatch(t, []string{"container.start", "container.stop"}, listWithTypeFilter("container"))
	require.ElementsMatch(t, []string{"image.pull"}, listWithTypeFilter("image.pull"))
	require.ElementsMatch(t, []string{"container.start", "container.stop", "image.pull"}, listWithTypeFilter("container,image.pull"))

	tied := time.Unix(1700000000, 0).UTC()
	require.NoError(t, db.Create(&[]Event{
		{ID: "a", Timestamp: tied.Add(-time.Second), EnvironmentID: new("env-a"), Type: EventTypeContainerDie},
		{ID: "c", Timestamp: tied, EnvironmentID: new("env-a"), Type: EventTypeContainerOOM},
		{ID: "b", Timestamp: tied, EnvironmentID: new("env-a"), Type: EventTypeContainerDie},
		{ID: "d", Timestamp: tied.Add(time.Second), EnvironmentID: new("env-b"), Type: EventTypeContainerOOM},
		{ID: "e", Timestamp: tied.Add(time.Second), EnvironmentID: new("env-a"), Type: EventTypeContainerStart},
	}).Error)

	recent, err := svc.ListRecentEnvironmentEvents(ctx, "env-a", []string{"container.oom,container.die,container.die"}, 2)
	require.NoError(t, err)
	require.Len(t, recent, 2)
	require.Equal(t, "b", recent[0].ID)
	require.Equal(t, "c", recent[1].ID)
}

func TestIngestAgentEventAuthenticatedEnvironment(t *testing.T) {
	for _, supplied := range []string{"0", "unrelated-environment", ""} {
		t.Run("payload environment "+supplied, func(t *testing.T) {
			db := setupEventServiceTestDB(t)
			svc := NewEventService(db, &config.Config{}, nil)
			req, ok := mapDaemonEvent(mobyEvents.Message{
				Type:   mobyEvents.ContainerEventType,
				Action: mobyEvents.ActionStart,
				Actor: mobyEvents.Actor{
					ID: "container-id",
					Attributes: map[string]string{
						"name":                       "web",
						"com.docker.compose.project": "demo",
					},
				},
			})
			require.True(t, ok)
			req.EnvironmentID = &supplied
			recorded, err := svc.IngestAgentEvent(t.Context(), " remote-environment ", req)
			require.NoError(t, err)
			require.Equal(t, "remote-environment", *recorded.EnvironmentID)
			require.Equal(t, "System", *recorded.Username)
			require.Equal(t, req.Metadata, recorded.Metadata)
			require.False(t, svc.ShouldSuppressDaemonEvent("container", "container-id", "web", "demo"))
			var persisted Event
			require.NoError(t, db.First(&persisted).Error)
			require.Equal(t, "remote-environment", *persisted.EnvironmentID)
			require.Equal(t, database.JSON{"source": "docker", "action": "start", "scope": "", "name": "web", "composeProject": "demo"}, persisted.Metadata)

			// Attributed Arcane records must not seed expectations for the manager's daemon either.
			req.Metadata = nil
			req.UserID = new("operator-id")
			req.Username = new("operator")
			recorded, err = svc.IngestAgentEvent(t.Context(), "remote-environment", req)
			require.NoError(t, err)
			require.Equal(t, "operator", *recorded.Username)
			require.False(t, svc.ShouldSuppressDaemonEvent("container", "container-id", "web", "demo"))
		})
	}
}

func TestIngestAgentEventRejectsLocalEnvironment(t *testing.T) {
	for _, environmentID := range []string{"", " ", "0", " 0 "} {
		t.Run("environment "+environmentID, func(t *testing.T) {
			db := setupEventServiceTestDB(t)
			svc := NewEventService(db, &config.Config{}, nil)
			recorded, err := svc.IngestAgentEvent(t.Context(), environmentID, CreateEventRequest{Type: EventTypeContainerStart, Title: "start", EnvironmentID: new("remote-environment")})
			require.Error(t, err)
			require.Nil(t, recorded)
			requireDaemonCount(t, db, 0)
		})
	}
}

func TestMapDaemonEvent(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		kind   mobyEvents.Type
		action mobyEvents.Action
		want   EventType
	}{
		{"container create", mobyEvents.ContainerEventType, mobyEvents.ActionCreate, EventTypeContainerCreate},
		{"container start", mobyEvents.ContainerEventType, mobyEvents.ActionStart, EventTypeContainerStart},
		{"container stop", mobyEvents.ContainerEventType, mobyEvents.ActionStop, EventTypeContainerStop},
		{"container restart", mobyEvents.ContainerEventType, mobyEvents.ActionRestart, EventTypeContainerRestart},
		{"container die", mobyEvents.ContainerEventType, mobyEvents.ActionDie, EventTypeContainerDie},
		{"container oom", mobyEvents.ContainerEventType, mobyEvents.ActionOOM, EventTypeContainerOOM},
		{"container kill", mobyEvents.ContainerEventType, mobyEvents.ActionKill, EventTypeContainerKill},
		{"container destroy", mobyEvents.ContainerEventType, mobyEvents.ActionDestroy, EventTypeContainerDelete},
		{"container pause", mobyEvents.ContainerEventType, mobyEvents.ActionPause, EventTypeContainerPause},
		{"container unpause", mobyEvents.ContainerEventType, mobyEvents.ActionUnPause, EventTypeContainerUnpause},
		{"container rename", mobyEvents.ContainerEventType, mobyEvents.ActionRename, EventTypeContainerRename},
		{"container update", mobyEvents.ContainerEventType, mobyEvents.ActionUpdate, EventTypeContainerUpdate},
		{"container unhealthy", mobyEvents.ContainerEventType, mobyEvents.ActionHealthStatusUnhealthy, EventTypeContainerUnhealthy},
		{"image pull", mobyEvents.ImageEventType, mobyEvents.ActionPull, EventTypeImagePull},
		{"image delete", mobyEvents.ImageEventType, mobyEvents.ActionDelete, EventTypeImageDelete},
		{"image tag", mobyEvents.ImageEventType, mobyEvents.ActionTag, EventTypeImageTag},
		{"image untag", mobyEvents.ImageEventType, mobyEvents.ActionUnTag, EventTypeImageUntag},
		{"image load", mobyEvents.ImageEventType, mobyEvents.ActionLoad, EventTypeImageLoad},
		{"image import", mobyEvents.ImageEventType, mobyEvents.ActionImport, EventTypeImageImport},
		{"image prune", mobyEvents.ImageEventType, mobyEvents.ActionPrune, EventTypeImagePrune},
		{"volume create", mobyEvents.VolumeEventType, mobyEvents.ActionCreate, EventTypeVolumeCreate},
		{"volume destroy", mobyEvents.VolumeEventType, mobyEvents.ActionDestroy, EventTypeVolumeDelete},
		{"volume prune", mobyEvents.VolumeEventType, mobyEvents.ActionPrune, EventTypeVolumePrune},
		{"network create", mobyEvents.NetworkEventType, mobyEvents.ActionCreate, EventTypeNetworkCreate},
		{"network destroy", mobyEvents.NetworkEventType, mobyEvents.ActionDestroy, EventTypeNetworkDelete},
		{"network prune", mobyEvents.NetworkEventType, mobyEvents.ActionPrune, EventTypeNetworkPrune},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, ok := mapDaemonEvent(mobyEvents.Message{
				Type:   tc.kind,
				Action: tc.action,
				Scope:  "local",
				Actor: mobyEvents.Actor{
					ID: "resource-id",
					Attributes: map[string]string{
						"name":                       "web",
						"image":                      "alpine",
						"exitCode":                   "0",
						"signal":                     "15",
						"com.docker.compose.project": "demo",
						"com.docker.compose.service": "web",
						"secret":                     "never-copy",
					},
				},
			})
			require.True(t, ok)
			require.Equal(t, tc.want, req.Type)
			require.Equal(t, "web", *req.ResourceName)
			require.Equal(t, "0", *req.EnvironmentID)
			require.Nil(t, req.UserID)
			require.Nil(t, req.Username)
			require.Equal(
				t,
				database.JSON{
					"source":         "docker",
					"action":         string(tc.action),
					"scope":          "local",
					"name":           "web",
					"image":          "alpine",
					"exitCode":       "0",
					"signal":         "15",
					"composeProject": "demo",
					"composeService": "web",
				},
				req.Metadata,
			)
			severity := kit.Ternary(tc.action == mobyEvents.ActionOOM, EventSeverityError, EventSeverityInfo)
			if tc.action == mobyEvents.ActionHealthStatusUnhealthy {
				severity = EventSeverityWarning
			}
			require.Equal(t, severity, req.Severity)
		})
	}
	for _, exitCode := range []string{"1", "137", ""} {
		t.Run("die exit "+exitCode, func(t *testing.T) {
			req, ok := mapDaemonEvent(mobyEvents.Message{
				Type:   mobyEvents.ContainerEventType,
				Action: mobyEvents.ActionDie,
				Actor: mobyEvents.Actor{
					ID:         "id",
					Attributes: map[string]string{"exitCode": exitCode},
				},
			})
			require.True(t, ok)
			require.Equal(t, EventSeverityWarning, req.Severity)
			require.Equal(t, "id", *req.ResourceName)
		})
	}
	for _, kind := range []mobyEvents.Type{mobyEvents.ImageEventType, mobyEvents.VolumeEventType, mobyEvents.NetworkEventType} {
		t.Run(string(kind)+" empty prune", func(t *testing.T) {
			req, ok := mapDaemonEvent(mobyEvents.Message{Type: kind, Action: mobyEvents.ActionPrune})
			require.True(t, ok)
			require.Equal(t, "prune", *req.ResourceName)
		})
	}
	for _, tc := range []struct {
		name   string
		kind   mobyEvents.Type
		action mobyEvents.Action
		id     string
	}{
		{
			"exec",
			mobyEvents.ContainerEventType,
			"exec_create",
			"id",
		}, {
			"attach",
			mobyEvents.ContainerEventType,
			"attach",
			"id",
		}, {
			"resize",
			mobyEvents.ContainerEventType,
			"resize",
			"id",
		}, {
			"healthy",
			mobyEvents.ContainerEventType,
			"health_status: healthy",
			"id",
		}, {
			"mount",
			mobyEvents.VolumeEventType,
			"mount",
			"id",
		}, {
			"connect",
			mobyEvents.NetworkEventType,
			"connect",
			"id",
		}, {
			"disconnect",
			mobyEvents.NetworkEventType,
			"disconnect",
			"id",
		}, {
			"unknown action",
			mobyEvents.ImageEventType,
			"unknown-image-action",
			"image-id",
		}, {
			"empty create",
			mobyEvents.ContainerEventType,
			mobyEvents.ActionCreate,
			"",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := mapDaemonEvent(mobyEvents.Message{Type: tc.kind, Action: tc.action, Actor: mobyEvents.Actor{ID: tc.id}})
			require.False(t, ok)
		})
	}
}

func TestDaemonEventsPersistEveryOccurrence(t *testing.T) {
	db := setupEventServiceTestDB(t)
	svc := NewEventService(db, &config.Config{}, nil)
	die := mobyEvents.Message{Type: mobyEvents.ContainerEventType, Action: mobyEvents.ActionDie, Actor: mobyEvents.Actor{ID: "web", Attributes: map[string]string{"exitCode": "0"}}}
	stop := die
	stop.Action = mobyEvents.ActionStop
	for index, msg := range []mobyEvents.Message{die, stop, die, stop} {
		msg.TimeNano = int64(index + 1)
		svc.RecordDockerEvent(t.Context(), msg)
	}
	require.NoError(t, svc.Stop(t.Context()))
	requireDaemonCount(t, db, 4)
	var rows []Event
	require.NoError(t, db.Find(&rows).Error)
	for _, row := range rows {
		require.Equal(t, "System", *row.Username)
		require.Equal(t, "0", *row.EnvironmentID)
		require.Equal(t, "docker", row.Metadata["source"])
	}
}

func TestDaemonSuppressionAndFailureAllowLaterObservations(t *testing.T) {
	for _, failure := range []bool{false, true} {
		name := kit.Ternary(failure, "persistence failure", "suppression")
		t.Run(name, func(t *testing.T) {
			db := setupEventServiceTestDB(t)
			svc := NewEventService(db, &config.Config{}, nil)
			now := time.Now()
			svc.correlation = correlation.NewService(func() time.Time { return now })
			msg := mobyEvents.Message{Type: mobyEvents.ContainerEventType, Action: mobyEvents.ActionStart, TimeNano: 123, Actor: mobyEvents.Actor{ID: "web"}}
			if failure {
				require.NoError(t, db.Callback().Create().Before("gorm:create").Register("daemon_failure", func(tx *gorm.DB) {
					failureErr := errors.New("unavailable")
					require.ErrorIs(t, tx.AddError(failureErr), failureErr)
				}))
			}
			if !failure {
				svc.MarkDockerExpectation("container", "web", "")
			}
			svc.RecordDockerEvent(t.Context(), msg)
			require.NoError(t, svc.Stop(t.Context()))
			requireDaemonCount(t, db, 0)
			if failure {
				require.NoError(t, db.Callback().Create().Remove("daemon_failure"))
			}
			now = now.Add(time.Minute)
			svc.RecordDockerEvent(t.Context(), msg)
			requireDaemonCount(t, db, 1)
		})
	}
}

func requireDaemonCount(t *testing.T, db *database.DB, want int64) {
	t.Helper()
	var count int64
	require.NoError(t, db.Model(&Event{}).Count(&count).Error)
	require.Equal(t, want, count)
}

func TestCreateEventCorrelationEligibility(t *testing.T) {
	for _, tc := range []struct {
		name        string
		environment *string
		source      string
		eventType   EventType
		want        bool
	}{
		{"local", new("0"), "", EventTypeContainerStart, true},
		{"implicit local", nil, "", EventTypeContainerStart, true},
		{"remote", new("remote"), "", EventTypeContainerStart, false},
		{"daemon", new("0"), "docker", EventTypeContainerStart, false},
		{"failure", new("0"), "", EventTypeContainerError, false},
		{"container scan", new("0"), "", EventTypeContainerScan, false},
		{"image scan", new("0"), "", EventTypeImageScan, false},
		{"volume backup", new("0"), "", EventTypeVolumeBackupCreate, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupEventServiceTestDB(t)
			svc := NewEventService(db, &config.Config{}, nil)
			_, err := svc.CreateEvent(
				t.Context(),
				CreateEventRequest{
					Type:  tc.eventType,
					Title: "action",
					ResourceType: new(strings.SplitN(
						string(tc.eventType),
						".",
						2,
					)[0]),
					ResourceID:    new("id"),
					EnvironmentID: tc.environment,
					Metadata:      database.JSON{"source": tc.source},
				},
			)
			require.NoError(t, err)
			require.Equal(t, tc.want, svc.ShouldSuppressDaemonEvent(strings.SplitN(string(tc.eventType), ".", 2)[0], "id", "", ""))
		})
	}
}

func TestEventStreamProducerFlushesOnceForAccessibleEnvironments(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service := NewEventService(nil, &config.Config{}, nil)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ps := authz.NewPermissionSet()
		ps.AddEnv("1", authz.PermContainersRead)
		output := make(chan types.EventStreamEvent, 4)
		go service.RunStreamProducer(ctx, ps, output)
		synctest.Wait()
		require.Empty(t, (<-output).Changes)

		service.PublishChange("1", "container")
		service.PublishChange("1", "image")
		service.PublishChange("2", "container")
		synctest.Wait()
		require.Empty(t, output)
		time.Sleep(changeStreamFlushInterval)
		synctest.Wait()
		require.Len(t, output, 1)
		flushed := <-output
		require.Len(t, flushed.Changes, 1)
		require.Equal(t, "1", flushed.Changes[0].EnvironmentID)
		require.ElementsMatch(t, []string{"container", "image"}, slices.Collect(maps.Keys(flushed.Changes[0].Kinds)))

		service.PublishChange("2", "volume")
		time.Sleep(2 * changeStreamFlushInterval)
		synctest.Wait()
		require.Empty(t, output)
	})
}

func TestRelayChangesPublishesAllOnBaselineAndEpochChange(t *testing.T) {
	service := NewEventService(nil, &config.Config{}, nil)
	cursor := types.EnvironmentChanges{
		EnvironmentID: "0",
		Epoch:         "agent-start",
		Kinds:         map[string]uint64{"container": 3, "image": 5},
	}
	service.RelayChanges("7", types.EnvironmentChanges{}, cursor)
	require.ElementsMatch(t, []string{"all"}, slices.Collect(maps.Keys(service.EnvironmentChanges("7").Kinds)))

	service.RelayChanges("7", cursor, types.EnvironmentChanges{
		EnvironmentID: "0",
		Epoch:         "agent-start",
		Kinds:         map[string]uint64{"container": 3, "image": 6, "volume": 7},
	})
	require.ElementsMatch(t, []string{"all", "image", "volume"}, slices.Collect(maps.Keys(service.EnvironmentChanges("7").Kinds)))

	service.RelayChanges("7", cursor, types.EnvironmentChanges{
		EnvironmentID: "0",
		Epoch:         "agent-restart",
		Kinds:         map[string]uint64{"container": 1},
	})
	require.Contains(t, service.EnvironmentChanges("7").Kinds, "all")
}
