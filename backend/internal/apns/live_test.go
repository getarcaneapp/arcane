package apns

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	"kit.getarcane.app/sys/crypto"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	groupInternal "getarcane.dev/arcane/v3/internal/group"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
)

func TestLiveActivityLifecycle(t *testing.T) {
	ctx := t.Context()
	crypto.InitEncryption(crypto.Config{Environment: "development"})
	conn, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := conn.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	db := &database.DB{DB: conn}
	require.NoError(t, db.AutoMigrate(&settingsInternal.SettingVariable{}, &userInternal.User{}, &Device{}, &activityInternal.Activity{}, &activityInternal.ActivityMessage{},
		&roleInternal.Role{}, &roleInternal.UserRoleAssignment{}, &groupInternal.GroupMember{}, &groupInternal.GroupRoleAssignment{}))
	require.NoError(t, db.Create(&[]userInternal.User{{ID: "viewer", Username: "viewer"}, {ID: "other", Username: "other"}}).Error)
	require.NoError(t, db.Create(&roleInternal.Role{ID: "observer", Name: "Observer", Permissions: database.StringSlice{authz.PermActivitiesList}}).Error)
	require.NoError(t, db.Create(&roleInternal.UserRoleAssignment{UserID: "viewer", RoleID: "observer", EnvironmentID: new("remote")}).Error)
	require.NoError(t, db.Create(&[]Device{
		{UserID: "viewer", RecipientID: "allowed", Events: map[string]bool{}},
		{UserID: "viewer", RecipientID: "filtered", EnvironmentIDs: database.StringSlice{"0"}},
		{UserID: "other", RecipientID: "denied"},
	}).Error)

	requests := make(chan types.ApnsEnvelope, 8)
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/channels" {
			_, _ = io.WriteString(w, `{"channelId":"paired"}`)
			return
		}
		var envelope types.ApnsEnvelope
		if r.URL.Path != "/v1/events" || r.Header.Get(signatureHeader) == "" || json.UnmarshalRead(r.Body, &envelope) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests <- envelope
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"queued":1}`)
	}))
	t.Cleanup(relay.Close)
	cfg := &config.Config{ApnsRelayUrl: relay.URL}
	store, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{Ctx: ctx, DB: db, Config: cfg})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Stop(context.WithoutCancel(ctx))) })
	require.NoError(t, store.UpdateSetting(ctx, "apnsEnabled", "true"))
	tracker := &liveTracker{
		service: NewApnsService(ApnsServiceParams{
			LifecycleCtx:    ctx,
			DB:              db,
			Config:          cfg,
			SettingsService: store,
			RoleService:     roleInternal.NewRoleService(db),
			HTTPClient:      relay.Client(),
		}),
		resolveName: func(context.Context, string) string { return "Production" },
		runs:        make(map[liveKey]*liveRun),
	}
	activities := activityInternal.NewActivityService(db, store)
	unsubscribe := activities.Changes.Subscribe(func(item types.Activity) { tracker.publish(ctx, item) })
	defer unsubscribe()
	next := func(event string) types.ApnsEnvelope {
		t.Helper()
		select {
		case envelope := <-requests:
			require.Equal(t, []string{"allowed"}, envelope.RecipientIDs)
			require.Equal(t, "paired", envelope.ChannelID)
			require.Equal(t, "live_activity", envelope.Type)
			require.NotNil(t, envelope.LiveActivity)
			require.Equal(t, event, envelope.LiveActivity.Event)
			return envelope
		case <-time.After(5 * time.Second):
			t.Fatalf("missing %s", event)
			return types.ApnsEnvelope{}
		}
	}
	item, err := activities.StartActivity(ctx, activityInternal.StartActivityRequest{
		EnvironmentID: "remote",
		Type:          types.ActivityTypeResourceAction,
		Metadata:      map[string]any{"action": "create_volume_backup"},
		Queue:         true,
		DeferSlot:     true,
	})
	require.NoError(t, err)
	start := next("start")
	require.Equal(t, "DeployActivityAttributes", start.LiveActivity.AttributesType)
	require.Equal(t, "Create volume backup", start.Title)
	require.Equal(t, "Production", start.LiveActivity.Attributes.EnvironmentName)
	require.Equal(t, "Queued", start.LiveActivity.ContentState.Phase)
	id := start.LiveActivity.Attributes.ActivityID
	require.NotEmpty(t, id)
	_, err = activities.UpdateActivity(ctx, item.ID, activityInternal.UpdateActivityRequest{
		Status:   types.ActivityStatusRunning,
		Step:     new("Archiving"),
		Progress: new(42),
	})
	require.NoError(t, err)
	update := next("update")
	require.Empty(t, update.Title)
	require.Nil(t, update.LiveActivity.Attributes)
	require.Equal(t, id, update.LiveActivity.ActivityID)
	require.Equal(t, 0.42, *update.LiveActivity.ContentState.Progress)
	_, err = activities.CompleteActivity(ctx, item.ID, types.ActivityStatusCancelled, "", nil)
	require.NoError(t, err)
	end := next("end")
	require.NotEqual(t, update.EventID, end.EventID)
	require.Equal(t, id, end.LiveActivity.ActivityID)
	require.Equal(t, "Cancelled", end.LiveActivity.ContentState.Phase)
	require.Equal(t, "failure", end.LiveActivity.ContentState.State)
}
