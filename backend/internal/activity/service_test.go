package activity

import (
	"context"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

func setupActivityServiceTestDB(t *testing.T) *database.DB {
	t.Helper()

	return databaseTesting.New(t)
}

func TestActivityServicePruneHistoryZeroRetentionDisablesAgeCleanup(t *testing.T) {
	ctx := t.Context()
	db := setupActivityServiceTestDB(t)
	service := NewActivityService(db, nil)

	created, err := service.StartActivity(ctx, StartActivityRequest{
		EnvironmentID: "0",
		Type:          types.ActivityTypeSystemPrune,
		LatestMessage: "Prune started",
	})
	require.NoError(t, err)
	_, err = service.CompleteActivity(ctx, created.ID, types.ActivityStatusSuccess, "Prune complete", nil)
	require.NoError(t, err)

	oldEndedAt := time.Now().Add(-((time.Duration(defaultActivityRetentionDays) * 24 * time.Hour) + time.Hour))
	require.NoError(t, db.Model(&database.Activity{}).Where("id = ?", created.ID).Update("ended_at", oldEndedAt).Error)

	deleted, err := service.PruneHistory(ctx, 0, 0)
	require.NoError(t, err)
	require.Zero(t, deleted)

	var activityCount int64
	require.NoError(t, db.Model(&database.Activity{}).Where("id = ?", created.ID).Count(&activityCount).Error)
	require.EqualValues(t, 1, activityCount)
}

func TestActivityServiceDeleteHistoryPreservesActiveActivities(t *testing.T) {
	ctx := t.Context()
	db := setupActivityServiceTestDB(t)
	service := NewActivityService(db, nil)

	completed, err := service.StartActivity(ctx, StartActivityRequest{EnvironmentID: "0", Type: types.ActivityTypeResourceAction})
	require.NoError(t, err)
	_, err = service.AppendMessage(ctx, completed.ID, AppendActivityMessageRequest{Message: "done"})
	require.NoError(t, err)
	_, err = service.CompleteActivity(ctx, completed.ID, types.ActivityStatusSuccess, "complete", nil)
	require.NoError(t, err)

	running, err := service.StartActivity(ctx, StartActivityRequest{EnvironmentID: "0", Type: types.ActivityTypeResourceAction})
	require.NoError(t, err)

	remoteCompleted, err := service.StartActivity(ctx, StartActivityRequest{EnvironmentID: "remote-1", Type: types.ActivityTypeResourceAction})
	require.NoError(t, err)
	_, err = service.CompleteActivity(ctx, remoteCompleted.ID, types.ActivityStatusFailed, "failed", nil)
	require.NoError(t, err)

	deleted, err := service.DeleteHistory(ctx, "0")
	require.NoError(t, err)
	require.EqualValues(t, 1, deleted)

	var remaining []database.Activity
	require.NoError(t, db.Order("id").Find(&remaining).Error)
	require.Len(t, remaining, 2)
	require.ElementsMatch(t, []string{running.ID, remoteCompleted.ID}, []string{remaining[0].ID, remaining[1].ID})
}

func TestActivityServicePruneHistoryByAgeAndCount(t *testing.T) {
	ctx := t.Context()
	db := setupActivityServiceTestDB(t)
	service := NewActivityService(db, nil)

	oldActivity, err := service.StartActivity(ctx, StartActivityRequest{EnvironmentID: "0", Type: types.ActivityTypeResourceAction})
	require.NoError(t, err)
	_, err = service.CompleteActivity(ctx, oldActivity.ID, types.ActivityStatusSuccess, "old", nil)
	require.NoError(t, err)
	oldTime := time.Now().Add(-48 * time.Hour)
	require.NoError(t, db.Model(&database.Activity{}).Where("id = ?", oldActivity.ID).Updates(map[string]any{
		"ended_at":   oldTime,
		"updated_at": oldTime,
	}).Error)

	for i := range 3 {
		item, startErr := service.StartActivity(ctx, StartActivityRequest{EnvironmentID: "remote-1", Type: types.ActivityTypeResourceAction})
		require.NoError(t, startErr)
		_, completeErr := service.CompleteActivity(ctx, item.ID, types.ActivityStatusSuccess, "done", nil)
		require.NoError(t, completeErr)
		stamp := time.Now().Add(time.Duration(i) * time.Minute)
		require.NoError(t, db.Model(&database.Activity{}).Where("id = ?", item.ID).Updates(map[string]any{
			"ended_at":   stamp,
			"updated_at": stamp,
		}).Error)
	}

	running, err := service.StartActivity(ctx, StartActivityRequest{EnvironmentID: "remote-1", Type: types.ActivityTypeResourceAction})
	require.NoError(t, err)

	deleted, err := service.PruneHistory(ctx, 1, 2)
	require.NoError(t, err)
	require.EqualValues(t, 2, deleted)

	var terminalRemoteCount int64
	require.NoError(t, db.Model(&database.Activity{}).
		Where("environment_id = ? AND status IN ?", "remote-1", terminalActivityStatuses).
		Count(&terminalRemoteCount).Error)
	require.EqualValues(t, 2, terminalRemoteCount)

	var runningCount int64
	require.NoError(t, db.Model(&database.Activity{}).Where("id = ?", running.ID).Count(&runningCount).Error)
	require.EqualValues(t, 1, runningCount)

	var oldCount int64
	require.NoError(t, db.Model(&database.Activity{}).Where("id = ?", oldActivity.ID).Count(&oldCount).Error)
	require.Zero(t, oldCount)
}

func TestActivityServiceTrackAndRequestCancel(t *testing.T) {
	db := setupActivityServiceTestDB(t)
	service := NewActivityService(db, nil)

	appCtx := activity.WithAppLifecycleContext(t.Context())
	runtimeCtx := activity.ActivityRuntimeContext(t.Context(), appCtx)

	created, err := service.StartActivity(runtimeCtx, StartActivityRequest{
		EnvironmentID: "0",
		Type:          types.ActivityTypeImagePull,
		LatestMessage: "running",
	})
	require.NoError(t, err)

	workCtx := service.Track(runtimeCtx, created.ID)
	require.NoError(t, workCtx.Err())

	require.True(t, service.RequestCancel(created.ID))
	require.ErrorIs(t, workCtx.Err(), context.Canceled)
	require.ErrorIs(t, context.Cause(workCtx), activity.ErrCanceled)
	require.ErrorIs(t, context.Cause(workCtx), activity.ErrCanceled)

	// Completion must land even though the work context is cancelled (this is the
	// path CompleteHandlerActivity takes after re-wrapping the work context).
	completed, err := service.CompleteActivity(activity.ActivityRuntimeContext(workCtx, nil), created.ID, types.ActivityStatusCancelled, "Cancelled by user", nil)
	require.NoError(t, err)
	require.Equal(t, "cancelled", string(completed.Status))
	require.NotNil(t, completed.EndedAt)

	require.False(t, service.RequestCancel(created.ID))
}

func TestActivityServiceFailStaleImageUpdateChecks(t *testing.T) {
	ctx := t.Context()
	db := setupActivityServiceTestDB(t)
	service := NewActivityService(db, nil)

	staleCheck, err := service.StartActivity(ctx, StartActivityRequest{
		EnvironmentID: "0",
		Type:          types.ActivityTypeImageUpdateCheck,
		LatestMessage: "checking",
	})
	require.NoError(t, err)
	freshCheck, err := service.StartActivity(ctx, StartActivityRequest{
		EnvironmentID: "0",
		Type:          types.ActivityTypeImageUpdateCheck,
		LatestMessage: "checking",
	})
	require.NoError(t, err)
	staleOtherType, err := service.StartActivity(ctx, StartActivityRequest{
		EnvironmentID: "0",
		Type:          types.ActivityTypeImagePull,
		LatestMessage: "pulling",
	})
	require.NoError(t, err)
	completedCheck, err := service.StartActivity(ctx, StartActivityRequest{
		EnvironmentID: "0",
		Type:          types.ActivityTypeImageUpdateCheck,
		LatestMessage: "checking",
	})
	require.NoError(t, err)
	_, err = service.CompleteActivity(ctx, completedCheck.ID, types.ActivityStatusSuccess, "complete", nil)
	require.NoError(t, err)

	oldStartedAt := time.Now().Add(-7 * time.Hour)
	for _, id := range []string{staleCheck.ID, staleOtherType.ID, completedCheck.ID} {
		require.NoError(t, db.Model(&database.Activity{}).Where("id = ?", id).Updates(map[string]any{
			"started_at": oldStartedAt,
			"updated_at": oldStartedAt,
		}).Error)
	}

	failed, err := service.FailStaleImageUpdateChecks(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, failed)

	var stale database.Activity
	require.NoError(t, db.First(&stale, "id = ?", staleCheck.ID).Error)
	require.Equal(t, string(types.ActivityStatusFailed), stale.Status)
	require.NotNil(t, stale.EndedAt)
	require.NotNil(t, stale.DurationMs)
	require.Contains(t, *stale.LatestMessage, "stale")
	require.NotNil(t, stale.Error)
	require.Contains(t, *stale.Error, "stale")

	var fresh database.Activity
	require.NoError(t, db.First(&fresh, "id = ?", freshCheck.ID).Error)
	require.Equal(t, string(types.ActivityStatusRunning), fresh.Status)
	require.Nil(t, fresh.EndedAt)

	var other database.Activity
	require.NoError(t, db.First(&other, "id = ?", staleOtherType.ID).Error)
	require.Equal(t, string(types.ActivityStatusRunning), other.Status)
	require.Nil(t, other.EndedAt)

	var completed database.Activity
	require.NoError(t, db.First(&completed, "id = ?", completedCheck.ID).Error)
	require.Equal(t, string(types.ActivityStatusSuccess), completed.Status)
}

func TestActivityServiceFailAbandonedActivities(t *testing.T) {
	ctx := t.Context()
	db := setupActivityServiceTestDB(t)
	service := NewActivityService(db, nil)

	abandoned, err := service.StartActivity(ctx, StartActivityRequest{
		EnvironmentID: "0",
		Type:          types.ActivityTypeImageUpdateCheck,
		LatestMessage: "checking",
	})
	require.NoError(t, err)
	tracked, err := service.StartActivity(ctx, StartActivityRequest{
		EnvironmentID: "0",
		Type:          types.ActivityTypeAutoUpdate,
		LatestMessage: "updating",
	})
	require.NoError(t, err)
	fresh, err := service.StartActivity(ctx, StartActivityRequest{
		EnvironmentID: "0",
		Type:          types.ActivityTypeImageUpdateCheck,
		LatestMessage: "checking",
	})
	require.NoError(t, err)

	backdated := time.Now().Add(-10 * time.Minute)
	require.NoError(t, db.Model(&database.Activity{}).
		Where("id IN ?", []string{abandoned.ID, tracked.ID}).
		Update("started_at", backdated).Error)
	_ = service.Track(ctx, tracked.ID)

	swept, err := service.FailAbandonedActivities(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, swept)

	var abandonedRow database.Activity
	require.NoError(t, db.First(&abandonedRow, "id = ?", abandoned.ID).Error)
	require.Equal(t, string(types.ActivityStatusFailed), abandonedRow.Status)
	require.NotNil(t, abandonedRow.EndedAt)
	require.Contains(t, *abandonedRow.LatestMessage, "worker is no longer running")

	var trackedRow database.Activity
	require.NoError(t, db.First(&trackedRow, "id = ?", tracked.ID).Error)
	require.Equal(t, string(types.ActivityStatusRunning), trackedRow.Status)

	var freshRow database.Activity
	require.NoError(t, db.First(&freshRow, "id = ?", fresh.ID).Error)
	require.Equal(t, string(types.ActivityStatusRunning), freshRow.Status)
}

func TestActivityServiceResolveStaleAutoUpdateActivities(t *testing.T) {
	ctx := t.Context()
	db := setupActivityServiceTestDB(t)
	service := NewActivityService(db, nil)

	selfUpdateRun, err := service.StartActivity(ctx, StartActivityRequest{
		EnvironmentID: "0",
		Type:          types.ActivityTypeAutoUpdate,
		LatestMessage: "updating",
		Metadata:      database.JSON{"dryRun": false},
	})
	require.NoError(t, err)
	require.NoError(t, service.PatchActivityMetadata(ctx, selfUpdateRun.ID, database.JSON{"selfUpdateTriggered": true}))

	interruptedRun, err := service.StartActivity(ctx, StartActivityRequest{
		EnvironmentID: "0",
		Type:          types.ActivityTypeAutoUpdate,
		LatestMessage: "updating",
	})
	require.NoError(t, err)
	otherType, err := service.StartActivity(ctx, StartActivityRequest{
		EnvironmentID: "0",
		Type:          types.ActivityTypeImagePull,
		LatestMessage: "pulling",
	})
	require.NoError(t, err)

	resolved, err := service.ResolveStaleAutoUpdateActivities(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 2, resolved)

	var selfUpdated database.Activity
	require.NoError(t, db.First(&selfUpdated, "id = ?", selfUpdateRun.ID).Error)
	require.Equal(t, string(types.ActivityStatusSuccess), selfUpdated.Status)
	require.NotNil(t, selfUpdated.EndedAt)
	require.Contains(t, *selfUpdated.LatestMessage, "restarted with the updated image")
	require.Equal(t, false, selfUpdated.Metadata["dryRun"])

	var interrupted database.Activity
	require.NoError(t, db.First(&interrupted, "id = ?", interruptedRun.ID).Error)
	require.Equal(t, string(types.ActivityStatusFailed), interrupted.Status)
	require.Contains(t, *interrupted.LatestMessage, "interrupted")

	var other database.Activity
	require.NoError(t, db.First(&other, "id = ?", otherType.ID).Error)
	require.Equal(t, string(types.ActivityStatusRunning), other.Status)
}

func TestJobSummaryReopensAndRejectsStaleSnapshots(t *testing.T) {
	db := setupActivityServiceTestDB(t)
	service := NewActivityService(db, nil)
	now := time.Now().UTC()
	run := types.SchedulerRun{ID: "run", ActivityID: "summary", JobID: "auto-update", EnvironmentID: "0", Status: types.RunStatusNeedsAttention, CreatedAt: now.Add(-time.Hour), UpdatedAt: now}
	require.NoError(t, service.SyncJobRun(t.Context(), run, "Auto update"))
	stale := run
	run.Status = types.RunStatusQueued
	run.UpdatedAt = now.Add(time.Second)
	require.NoError(t, service.SyncJobRun(t.Context(), run, "Auto update"))
	require.NoError(t, service.SyncJobRun(t.Context(), stale, "Auto update"))
	detail, err := service.GetActivityDetail(t.Context(), "0", run.ActivityID, 10)
	require.NoError(t, err)
	require.Equal(t, types.ActivityStatusQueued, detail.Activity.Status)
	require.Nil(t, detail.Activity.EndedAt)
	require.Nil(t, detail.Activity.Error)
	require.Empty(t, service.running)
	count, err := service.ResolveOrphanedQueuedActivities(t.Context())
	require.NoError(t, err)
	require.Zero(t, count)
	run.EnvironmentID = "remote"
	var legacy database.Activity
	require.NoError(t, db.First(&legacy, "id = ?", run.ActivityID).Error)
	legacy.Metadata["environmentId"] = "remote"
	require.NoError(t, db.Model(&legacy).Update("metadata", legacy.Metadata).Error)
	require.NoError(t, db.Model(&legacy).Update("environment_id", "0").Error)
	events, _, unsubscribe := service.pubsub.Subscribe("remote")
	defer unsubscribe()
	require.NoError(t, service.SyncJobRun(t.Context(), run, "Auto update"))
	event := <-events
	require.NotNil(t, event.Activity)
	require.Equal(t, "remote", event.Activity.EnvironmentID)
	_, err = service.GetActivityDetail(t.Context(), "0", run.ActivityID, 10)
	require.Error(t, err)
	permissions := authz.NewPermissionSet()
	permissions.AddEnv("remote", authz.PermActivitiesList, authz.PermActivitiesDelete)
	ctx := context.WithValue(t.Context(), middleware.ContextKeyUserPermissions, permissions)
	rows, page, err := service.ListActivitiesPaginated(ctx, "remote", pagination.QueryParams{Limit: 10})
	require.NoError(t, err)
	require.EqualValues(t, 1, page.TotalItems)
	require.Equal(t, "remote", rows[0].EnvironmentID)
	remoteItems := []types.Activity{{ID: "agent-work", EnvironmentID: "0", Type: types.ActivityTypeImagePull, Status: types.ActivityStatusRunning, CreatedAt: now}}
	remotePage := pagination.Response{TotalItems: int64(len(remoteItems))}
	rows, page, err = service.ListRemoteActivities(ctx, "remote", remoteItems, remotePage, pagination.QueryParams{Start: 1, Limit: 1})
	require.NoError(t, err)
	require.EqualValues(t, 2, page.TotalItems)
	require.Len(t, rows, 1)
	require.Equal(t, run.ActivityID, rows[0].ID)
	rows, _, err = service.ListRemoteActivities(ctx, "remote", remoteItems, remotePage, pagination.QueryParams{Limit: 1})
	require.NoError(t, err)
	require.Equal(t, "agent-work", rows[0].ID)
	require.Equal(t, "remote", rows[0].EnvironmentID)
	run.Status = types.RunStatusSucceeded
	run.UpdatedAt = run.UpdatedAt.Add(time.Second)
	require.NoError(t, service.SyncJobRun(ctx, run, "Auto update"))
	deleted, err := service.DeleteHistory(ctx, "remote")
	require.NoError(t, err)
	require.EqualValues(t, 1, deleted)
	count, err = service.FailAbandonedActivities(t.Context())
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestJobActivityVisibilityFiltersBeforePagination(t *testing.T) {
	db := setupActivityServiceTestDB(t)
	service := NewActivityService(db, nil)
	for _, environmentID := range []string{"0", "private"} {
		require.NoError(
			t,
			db.Create(&database.Activity{
				ID:            environmentID + "-job",
				EnvironmentID: environmentID,
				Type:          string(types.ActivityTypeJobRun),
				Status:        string(types.ActivityStatusSuccess),
				StartedAt:     time.Now(),
				Metadata:      database.JSON{"environmentId": environmentID},
			}).Error,
		)
		require.NoError(
			t,
			db.Create(&database.Activity{
				ID:            environmentID + "-pull",
				EnvironmentID: environmentID,
				Type:          string(types.ActivityTypeImagePull),
				Status:        string(types.ActivityStatusSuccess),
				StartedAt:     time.Now(),
			}).Error,
		)
	}
	permissions := authz.NewPermissionSet()
	permissions.PerEnv["0"] = map[string]struct{}{authz.PermActivitiesList: {}}
	permissions.PerEnv["allowed"] = map[string]struct{}{authz.PermActivitiesList: {}}
	ctx := context.WithValue(t.Context(), middleware.ContextKeyUserPermissions, permissions)
	seen := make(map[string]bool)
	for page := range 2 {
		activities, response, err := service.ListActivitiesPaginated(ctx, "0", pagination.QueryParams{Start: page, Limit: 1})
		require.NoError(t, err)
		require.EqualValues(t, 2, response.TotalItems)
		require.Len(t, activities, 1)
		require.True(t, canReadJobActivity(ctx, activities[0], authz.PermActivitiesList))
		seen[activities[0].ID] = true
	}
	require.Len(t, seen, 2)
	activities, response, err := service.ListActivitiesPaginated(ctx, "private", pagination.QueryParams{Limit: 10})
	require.NoError(t, err)
	require.EqualValues(t, 1, response.TotalItems)
	require.Len(t, activities, 1)
	require.Equal(t, "private-pull", activities[0].ID)
	require.False(
		t,
		canReadJobActivity(
			ctx,
			types.Activity{
				Type:          types.ActivityTypeJobRun,
				EnvironmentID: "private",
				Metadata:      map[string]any{"environmentId": "allowed"},
			},
			authz.PermActivitiesList,
		),
	)
	require.True(t, canReadJobActivity(ctx, types.Activity{Type: types.ActivityTypeJobRun, Metadata: map[string]any{"environmentId": "allowed"}}, authz.PermActivitiesList))
	privileged := context.WithValue(t.Context(), middleware.ContextKeyUserPermissions, authz.SudoPermissionSet())
	activities, response, err = service.ListActivitiesPaginated(privileged, "private", pagination.QueryParams{Limit: 10})
	require.NoError(t, err)
	require.Len(t, activities, 2)
	require.EqualValues(t, 2, response.TotalItems)
	require.False(t, canReadJobActivity(privileged, types.Activity{Type: types.ActivityTypeJobRun}, authz.PermActivitiesRead))
	permissions.PerEnv["0"][authz.PermActivitiesDelete] = struct{}{}
	deleted, err := service.DeleteHistory(ctx, "private")
	require.NoError(t, err)
	require.EqualValues(t, 1, deleted)
	require.NoError(t, db.First(&database.Activity{}, "id = ?", "private-job").Error)
	deleted, err = service.DeleteHistory(ctx, "0")
	require.NoError(t, err)
	require.EqualValues(t, 2, deleted)
}

func TestActivityService_StartActivityWithIDIsIdempotent(t *testing.T) {
	db := setupActivityServiceTestDB(t)
	service := NewActivityService(db, nil)

	first, err := service.StartActivity(t.Context(), StartActivityRequest{ID: "workflow-activity", Type: types.ActivityTypeAutoUpdate, LatestMessage: "first"})
	require.NoError(t, err)
	require.Equal(t, "workflow-activity", first.ID)

	again, err := service.StartActivity(t.Context(), StartActivityRequest{ID: "workflow-activity", Type: types.ActivityTypeAutoUpdate, LatestMessage: "redelivered"})
	require.NoError(t, err)
	require.Equal(t, first.ID, again.ID)
	require.Equal(t, "first", again.LatestMessage)

	var count int64
	require.NoError(t, db.Model(&database.Activity{}).Where("id = ?", "workflow-activity").Count(&count).Error)
	require.Equal(t, int64(1), count)
}
