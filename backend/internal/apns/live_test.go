package apns

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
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
	require.NoError(t, db.Create(&roleInternal.UserRoleAssignment{UserID: "viewer", RoleID: "observer"}).Error)
	require.NoError(t, db.Create(&[]Device{
		{UserID: "viewer", RecipientID: "allowed", EnvironmentIDs: database.StringSlice{"remote"}},
		{UserID: "viewer", RecipientID: "filtered", EnvironmentIDs: database.StringSlice{"other"}},
		{UserID: "other", RecipientID: "denied"},
	}).Error)

	var localDevices []Device
	for i := range 503 {
		localDevices = append(localDevices, Device{UserID: "viewer", RecipientID: fmt.Sprintf("local-%d", i), EnvironmentIDs: database.StringSlice{"0"}})
	}
	require.NoError(t, db.CreateInBatches(localDevices, 100).Error)

	requests := make(chan types.ApnsEnvelope, 8)
	var localRequest atomic.Int32
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/channels" {
			if _, writeErr := io.WriteString(w, `{"channelId":"paired"}`); writeErr != nil {
				t.Errorf("write channel reply: %v", writeErr)
			}
			return
		}
		var envelope types.ApnsEnvelope
		if r.URL.Path != "/v1/events" || r.Header.Get(signatureHeader) == "" || json.UnmarshalRead(r.Body, &envelope) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests <- envelope
		status, reply := http.StatusAccepted, `{"queued":1}`
		if envelope.EnvironmentID == "0" {
			ids := envelope.RecipientIDs
			switch localRequest.Add(1) {
			case 1:
				reply = fmt.Sprintf(`{"queued":498,"unknownRecipientIds":[%q,%q]}`, ids[0], ids[1])
			case 2:
				// One device loses access before the second batch is retried.
				if updateErr := db.Model(&Device{}).Where("recipient_id = ?", ids[0]).Update("user_id", "other").Error; updateErr != nil {
					t.Errorf("revoke device access: %v", updateErr)
				}
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			case 3:
				status, reply = http.StatusOK, `{"duplicate":true,"queued":0}`
			case 4:
				reply = `{"queued":499}`
			default:
				reply = `{"queued":500}`
			}
		}
		w.WriteHeader(status)
		if _, writeErr := io.WriteString(w, reply); writeErr != nil {
			t.Errorf("write event reply: %v", writeErr)
		}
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
		runs:        map[liveKey]liveRun{},
		scans:       map[liveScanKey]*liveSession{},
	}
	activities := activityInternal.NewActivityService(db, store)
	user := &types.Actor{ID: "viewer", Username: "viewer"}
	local, err := activities.StartActivity(ctx, activityInternal.StartActivityRequest{Type: types.ActivityTypeImagePull, StartedBy: user})
	require.NoError(t, err)
	unsubscribe := tracker.subscribe(ctx, activities)
	next := func(event string) types.ApnsEnvelope {
		t.Helper()
		select {
		case envelope := <-requests:
			if envelope.EnvironmentID == "remote" {
				require.Equal(t, []string{"allowed"}, envelope.RecipientIDs)
			}
			require.Equal(t, "paired", envelope.ChannelID)
			require.Equal(t, "live_activity", envelope.Type)
			require.NotNil(t, envelope.LiveActivity)
			require.Equal(t, event, envelope.LiveActivity.Event)
			return envelope
		case <-time.After(10 * time.Second):
			t.Fatalf("missing %s", event)
			return types.ApnsEnvelope{}
		}
	}
	// Scheduled work, system operations and a short user action must never reach the relay.
	for _, req := range []activityInternal.StartActivityRequest{
		{Type: types.ActivityTypeJobRun, StartedBy: user, Metadata: map[string]any{"trigger": "scheduled"}},
		{Type: types.ActivityTypeVulnerabilityScan, StartedBy: &types.SystemUser},
		{Type: types.ActivityTypeAutoUpdate},
	} {
		_, err = activities.StartActivity(ctx, req)
		require.NoError(t, err)
	}
	short, err := activities.StartActivity(ctx, activityInternal.StartActivityRequest{Type: types.ActivityTypeContainerStart, StartedBy: user})
	require.NoError(t, err)
	_, err = activities.CompleteActivity(ctx, short.ID, types.ActivityStatusSuccess, "", nil)
	require.NoError(t, err)
	_, err = activities.UpdateActivity(ctx, local.ID, activityInternal.UpdateActivityRequest{Progress: new(22)})
	require.NoError(t, err)
	first := next("start")
	require.Equal(t, "Image pull", first.Title)
	require.Equal(t, 0.22, *first.LiveActivity.ContentState.Progress)
	require.Equal(t, "0", first.EnvironmentID)
	require.Len(t, first.RecipientIDs, 500)
	failed := next("start")
	require.Len(t, failed.RecipientIDs, 3)
	require.NotEqual(t, first.EventID, failed.EventID)
	retry := next("start")
	require.Equal(t, failed.EventID, retry.EventID)
	require.Equal(t, failed.RecipientIDs[1:], retry.RecipientIDs)
	require.Equal(t, failed.LiveActivity.Attributes, retry.LiveActivity.Attributes)
	_, err = activities.CompleteActivity(ctx, local.ID, types.ActivityStatusSuccess, "", nil)
	require.NoError(t, err)
	partial := next("end")
	require.Len(t, partial.RecipientIDs, 500)
	final := next("end")
	require.NotEqual(t, partial.EventID, final.EventID)
	require.Equal(t, retry.LiveActivity.Attributes.ActivityID, final.LiveActivity.ActivityID)

	item, err := activities.StartActivity(ctx, activityInternal.StartActivityRequest{
		EnvironmentID: "remote",
		Type:          types.ActivityTypeResourceAction,
		StartedBy:     user,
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
	running, err := activities.UpdateActivity(ctx, item.ID, activityInternal.UpdateActivityRequest{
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
	// Only the detail lookup can observe completion after this row leaves the remote page.
	unsubscribe()
	completed, err := activities.CompleteActivity(ctx, item.ID, types.ActivityStatusCancelled, "", nil)
	require.NoError(t, err)
	handler := activityInternal.NewHandler(activities, activityInternal.EnvironmentDependencies{})
	tracker.remoteSnapshot(ctx, handler, types.ActivityStreamEvent{Type: "snapshot", EnvironmentID: "remote"})
	end := next("end")
	require.NotEqual(t, update.EventID, end.EventID)
	require.Equal(t, id, end.LiveActivity.ActivityID)
	require.Equal(t, "Cancelled", end.LiveActivity.ContentState.Phase)
	require.Equal(t, "failure", end.LiveActivity.ContentState.State)

	// Remote snapshots can repeat rows and displace a scan before the batch finishes.
	scan := activityInternal.StartActivityRequest{
		EnvironmentID: "remote",
		Type:          types.ActivityTypeVulnerabilityScan,
		StartedBy:     user,
		BatchID:       new("scan-all"),
		Progress:      new(20),
	}
	// The first wave's grace period straddles the delayed start.
	early, err := activities.StartActivity(ctx, scan)
	require.NoError(t, err)
	missed, err := activities.StartActivity(ctx, scan)
	require.NoError(t, err)
	missedDone, err := activities.CompleteActivity(ctx, missed.ID, types.ActivityStatusSuccess, "", nil)
	require.NoError(t, err)
	tracker.remoteSnapshot(ctx, handler, types.ActivityStreamEvent{
		Type:          "snapshot",
		EnvironmentID: "remote",
		Activities:    []types.Activity{*missedDone, *early},
	})
	time.Sleep(liveStartDelay - scanBatchGrace/2)
	earlyDone, err := activities.CompleteActivity(ctx, early.ID, types.ActivityStatusSuccess, "", nil)
	require.NoError(t, err)
	tracker.publish(ctx, *earlyDone)
	nextWave := time.After(3 * scanBatchGrace / 4)
	one, err := activities.StartActivity(ctx, scan)
	require.NoError(t, err)
	two, err := activities.StartActivity(ctx, scan)
	require.NoError(t, err)
	snapshot := types.ActivityStreamEvent{
		Type:          "snapshot",
		EnvironmentID: "remote",
		Activities:    []types.Activity{*one, *two, *missedDone, *earlyDone},
	}
	select {
	case envelope := <-requests:
		t.Fatalf("unexpected %s while all scans were finished", envelope.LiveActivity.Event)
	case <-nextWave:
	}
	resumed := time.Now()
	tracker.remoteSnapshot(ctx, handler, snapshot)
	tracker.remoteSnapshot(ctx, handler, snapshot)
	scans := next("start")
	require.Less(t, time.Since(resumed), liveStartDelay)
	require.Equal(t, "Vulnerability scans", scans.Title)
	require.Equal(t, "2 of 4 scans finished", scans.LiveActivity.ContentState.Phase)
	require.Equal(t, 0.6, *scans.LiveActivity.ContentState.Progress)
	_, err = activities.CompleteActivity(ctx, one.ID, types.ActivityStatusFailed, "", new("scan failed"))
	require.NoError(t, err)
	tracker.remoteSnapshot(ctx, handler, types.ActivityStreamEvent{
		Type:          "snapshot",
		EnvironmentID: "remote",
		Activities:    []types.Activity{*two},
	})
	progress := next("update")
	require.Equal(t, scans.LiveActivity.Attributes.ActivityID, progress.LiveActivity.ActivityID)
	require.Equal(t, 0.8, *progress.LiveActivity.ContentState.Progress)
	require.Equal(t, "3 of 4 scans finished", progress.LiveActivity.ContentState.Phase)
	last, err := activities.CompleteActivity(ctx, two.ID, types.ActivityStatusSuccess, "", nil)
	require.NoError(t, err)
	tracker.publish(ctx, *last)
	done := next("end")
	require.Equal(t, scans.LiveActivity.Attributes.ActivityID, done.LiveActivity.ActivityID)
	require.Equal(t, "failure", done.LiveActivity.ContentState.State)

	tracker.publish(ctx, *running)
	tracker.publish(ctx, types.Activity{
		ID:            item.ID,
		EnvironmentID: "remote",
		StartedBy:     item.StartedBy,
		Type:          item.Type,
		Status:        types.ActivityStatusRunning,
		UpdatedAt:     completed.UpdatedAt,
	})
	tracker.mu.Lock()
	_, reopened := tracker.runs[liveKey{environmentID: "remote", id: item.ID}]
	tracker.mu.Unlock()
	require.False(t, reopened)
	tracker.publish(ctx, types.Activity{
		ID:            item.ID,
		EnvironmentID: "remote",
		StartedBy:     item.StartedBy,
		Type:          item.Type,
		Status:        types.ActivityStatusRunning,
		UpdatedAt:     new(completed.UpdatedAt.Add(time.Second)),
	})
	require.NotEqual(t, id, next("start").LiveActivity.Attributes.ActivityID)
}
