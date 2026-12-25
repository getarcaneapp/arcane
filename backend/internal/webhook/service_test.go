package webhook

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	groupInternal "getarcane.dev/arcane/v3/internal/group"
	"getarcane.dev/arcane/v3/internal/middleware"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	"getarcane.dev/arcane/v3/internal/scheduler/flow/flowtest"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

func setupWebhookServiceTestDB(t *testing.T) *database.DB {
	t.Helper()
	initWebhookTokenCryptoForTests()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Webhook{}, &eventInternal.Event{}, &activityInternal.Activity{}, &activityInternal.ActivityMessage{}))

	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })

	return &database.DB{DB: db}
}

func initWebhookTokenCryptoForTests() {
	crypto.InitEncryption(crypto.Config{
		EncryptionKey: "test-encryption-key-for-testing-32bytes-min",
		Environment:   "test",
	})
}

func newTestWebhookService(db *database.DB) *WebhookService {
	return NewWebhookService(WebhookServiceParams{
		DB:              db,
		Roles:           roleInternal.NewRoleService(db),
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService: activityInternal.NewActivityService(db, nil),
	})
}

func fetchWebhook(t *testing.T, db *database.DB, id string) Webhook {
	t.Helper()
	var wh Webhook
	require.NoError(t, db.WithContext(t.Context()).Where("id = ?", id).First(&wh).Error)
	return wh
}

func TestIsKnownToken_StoredIdentity(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)
	wh, raw, err := svc.CreateWebhook(ctx, types.Webhook{Name: "known", TargetType: WebhookTargetTypeProject, TargetID: "p1"}, "env-1", types.Actor{}, authz.SudoPermissionSet())
	require.NoError(t, err)
	require.True(t, svc.IsKnownToken(raw))

	unstored, _, _, err := generateWebhookToken()
	require.NoError(t, err)
	for _, token := range []string{unstored, "", "arc_wh_bad", " " + raw, raw + " ", strings.ToUpper(raw), raw[:len(raw)-1], webhookTokenPrefix + strings.Repeat("ab", 512*1024)} {
		require.False(t, svc.IsKnownToken(token))
	}

	restarted := newTestWebhookService(db)
	require.NoError(t, restarted.LoadTokenHashes(ctx))
	require.True(t, restarted.IsKnownToken(raw), "existing tokens must be recognized before their first request after restart")
	_, err = restarted.UpdateWebhook(ctx, wh.ID, "env-1", types.Webhook{}, map[string]bool{"enabled": true}, types.Actor{}, authz.SudoPermissionSet())
	require.NoError(t, err)
	require.True(t, restarted.IsKnownToken(raw), "disabled tokens retain their independent abuse budget")
	require.ErrorIs(t, restarted.TriggerByToken(ctx, raw), ErrWebhookDisabled)
	require.ErrorIs(t, restarted.DeleteWebhook(ctx, wh.ID, "wrong-environment", types.Actor{}), ErrWebhookNotFound)
	require.True(t, restarted.IsKnownToken(raw))
	require.NoError(t, restarted.DeleteWebhook(ctx, wh.ID, "env-1", types.Actor{}))
	require.False(t, restarted.IsKnownToken(raw))
	require.ErrorIs(t, restarted.TriggerByToken(ctx, raw), ErrWebhookNotFound)
}

func TestCreateWebhook_TokenNotStoredInPlaintext(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	wh, rawToken, err := svc.CreateWebhook(ctx, types.Webhook{Name: "my-hook", TargetType: WebhookTargetTypeProject, TargetID: "project-id"}, "env-1", types.Actor{}, authz.SudoPermissionSet())
	require.NoError(t, err)
	require.NotEmpty(t, rawToken)

	stored := fetchWebhook(t, db, wh.ID)
	assert.NotEqual(t, rawToken, stored.TokenHash, "raw token must not be stored as-is")
	assert.Equal(t, kit.SHA256Hex(rawToken), stored.TokenHash, "stored hash must match SHA-256 of raw token")
}

func TestWebhookWorkflowDefinitions(t *testing.T) {
	harness := flowtest.New(t, nil)
	require.NoError(t, NewWebhookService(WebhookServiceParams{}).RegisterWorkflows(harness.Engine))
	flowtest.AssertDefinitions(t, harness)
}

func TestListWebhooks_ScopedToEnvironment(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	_, _, err := svc.CreateWebhook(ctx, types.Webhook{Name: "env1-hook", TargetType: WebhookTargetTypeProject, TargetID: "p1"}, "env-1", types.Actor{}, authz.SudoPermissionSet())
	require.NoError(t, err)
	_, _, err = svc.CreateWebhook(ctx, types.Webhook{Name: "env2-hook", TargetType: WebhookTargetTypeProject, TargetID: "p2"}, "env-2", types.Actor{}, authz.SudoPermissionSet())
	require.NoError(t, err)

	list, err := svc.ListWebhooks(ctx, "env-1")
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "env1-hook", list[0].Name)
}

func TestListWebhookSummaries_DefaultsLegacyActionType(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	legacyWebhook := &Webhook{
		Name:          "legacy-hook",
		TokenHash:     "hash",
		TokenPrefix:   "arc_wh_deadbeef",
		TargetType:    WebhookTargetTypeProject,
		ActionType:    "",
		TargetID:      "project-1",
		EnvironmentID: types.LocalDockerEnvironmentID,
		Enabled:       true,
	}
	require.NoError(t, db.WithContext(ctx).Create(legacyWebhook).Error)

	summaries, _, err := svc.ListWebhookSummaries(ctx, types.LocalDockerEnvironmentID, pagination.QueryParams{})
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.Equal(t, WebhookActionTypeUpdate, summaries[0].ActionType)
}

func TestGetWebhookByID_NotFoundForWrongEnvironment(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	created, _, err := svc.CreateWebhook(ctx, types.Webhook{Name: "env-scoped", TargetType: WebhookTargetTypeProject, TargetID: "p1"}, "env-1", types.Actor{}, authz.SudoPermissionSet())
	require.NoError(t, err)

	_, err = svc.GetWebhookByID(ctx, created.ID, "env-2")
	assert.ErrorIs(t, err, ErrWebhookNotFound)
}

func TestUpdateWebhook_NotFoundForWrongEnvironment(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	wh, _, err := svc.CreateWebhook(
		ctx,
		types.Webhook{Name: "hook", TargetType: WebhookTargetTypeProject, ActionType: WebhookActionTypeUpdate, TargetID: "proj-1"},
		"env-1",
		types.Actor{},
		authz.SudoPermissionSet(),
	)
	require.NoError(t, err)

	_, err = svc.UpdateWebhook(ctx, wh.ID, "env-other", types.Webhook{}, map[string]bool{"enabled": true}, types.Actor{}, authz.SudoPermissionSet())
	assert.ErrorIs(t, err, ErrWebhookNotFound)
}

func TestCreateWebhook_RequiresTargetActionPermission(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	webhookOnly := authz.NewPermissionSet()
	webhookOnly.AddEnv("env-1", authz.PermWebhooksCreate, authz.PermWebhooksUpdate)
	_, _, err := svc.CreateWebhook(
		ctx,
		types.Webhook{Name: "down", TargetType: WebhookTargetTypeProject, ActionType: WebhookActionTypeDown, TargetID: "p1"},
		"env-1",
		types.Actor{},
		webhookOnly,
	)
	require.ErrorIs(t, err, ErrWebhookForbidden)

	local := authz.NewPermissionSet()
	local.AddEnv("0", authz.PermWebhooksCreate, authz.PermVariablesProvidersRefresh)
	_, _, err = svc.CreateWebhook(ctx, types.Webhook{Name: "refresh", TargetType: WebhookTargetTypeProvider, ActionType: WebhookActionTypeRefresh, TargetID: "p1"}, "0", types.Actor{}, local)
	require.ErrorIs(t, err, ErrWebhookForbidden)
	local.AddGlobal(authz.PermVariablesProvidersRefresh)
	require.NoError(t, authorizeWebhookAction(local, WebhookTargetTypeProvider, WebhookActionTypeRefresh, "0"))

	otherEnv := authz.NewPermissionSet()
	otherEnv.AddEnv("env-2", authz.PermProjectsDown)
	_, _, err = svc.CreateWebhook(ctx, types.Webhook{Name: "down", TargetType: WebhookTargetTypeProject, ActionType: WebhookActionTypeDown, TargetID: "p1"}, "env-1", types.Actor{}, otherEnv)
	require.ErrorIs(t, err, ErrWebhookForbidden)

	allowed := authz.NewPermissionSet()
	allowed.AddEnv("env-1", authz.PermProjectsDown)
	wh, _, err := svc.CreateWebhook(
		ctx,
		types.Webhook{Name: "down", TargetType: WebhookTargetTypeProject, ActionType: WebhookActionTypeDown, TargetID: "p1"},
		"env-1",
		types.Actor{},
		allowed,
	)
	require.NoError(t, err)

	_, err = svc.UpdateWebhook(ctx, wh.ID, "env-1", types.Webhook{}, map[string]bool{"enabled": true}, types.Actor{}, webhookOnly)
	require.ErrorIs(t, err, ErrWebhookForbidden)
	_, err = svc.UpdateWebhook(ctx, wh.ID, "env-1", types.Webhook{}, map[string]bool{"enabled": true}, types.Actor{}, allowed)
	require.NoError(t, err)

	projectsUpdateOnly := authz.NewPermissionSet()
	projectsUpdateOnly.AddEnv("env-1", authz.PermProjectsUpdate, authz.PermWebhooksCreate, authz.PermWebhooksUpdate)
	_, _, err = svc.CreateWebhook(
		ctx,
		types.Webhook{Name: "proj-upd", TargetType: WebhookTargetTypeProject, ActionType: WebhookActionTypeUpdate, TargetID: "p1"},
		"env-1",
		types.Actor{},
		projectsUpdateOnly,
	)
	require.ErrorIs(t, err, ErrWebhookForbidden)

	applyOnly := authz.NewPermissionSet()
	applyOnly.AddEnv("env-1", authz.PermImageUpdatesApply)
	_, _, err = svc.CreateWebhook(
		ctx,
		types.Webhook{Name: "proj-upd", TargetType: WebhookTargetTypeProject, ActionType: WebhookActionTypeUpdate, TargetID: "p1"},
		"env-1",
		types.Actor{},
		applyOnly,
	)
	require.ErrorIs(t, err, ErrWebhookForbidden)

	updateAllowed := authz.NewPermissionSet()
	updateAllowed.AddEnv("env-1", authz.PermImageUpdatesCheck, authz.PermImageUpdatesApply)
	updHook, _, err := svc.CreateWebhook(
		ctx,
		types.Webhook{Name: "proj-upd", TargetType: WebhookTargetTypeProject, ActionType: WebhookActionTypeUpdate, TargetID: "p1"},
		"env-1",
		types.Actor{},
		updateAllowed,
	)
	require.NoError(t, err)

	_, err = svc.UpdateWebhook(ctx, updHook.ID, "env-1", types.Webhook{}, map[string]bool{"enabled": true}, types.Actor{}, projectsUpdateOnly)
	require.ErrorIs(t, err, ErrWebhookForbidden)
	_, err = svc.UpdateWebhook(ctx, updHook.ID, "env-1", types.Webhook{}, map[string]bool{"enabled": true}, types.Actor{}, updateAllowed)
	require.NoError(t, err)
}

func TestTriggerByToken_WrongHash_NotFound(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	_, rawToken, err := svc.CreateWebhook(ctx, types.Webhook{Name: "hash-check", TargetType: WebhookTargetTypeProject, TargetID: "p1"}, "env-1", types.Actor{}, authz.SudoPermissionSet())
	require.NoError(t, err)

	tampered := rawToken[:len(rawToken)-1]
	if rawToken[len(rawToken)-1] == 'a' {
		tampered += "b"
	} else {
		tampered += "a"
	}

	err = svc.TriggerByToken(ctx, tampered)
	assert.ErrorIs(t, err, ErrWebhookNotFound)
}

func TestTriggerByToken_RechecksDirectActionPermission(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := NewWebhookService(WebhookServiceParams{
		DB:                 db,
		Roles:              roleInternal.NewRoleService(db),
		EnvironmentService: environmentInternal.NewEnvironmentService(environmentInternal.EnvironmentServiceParams{DB: db, Ctx: ctx}),
		EventService:       eventInternal.NewEventService(db, &config.Config{}, nil),
	})
	require.NoError(t, db.AutoMigrate(&roleInternal.Role{}, &roleInternal.UserRoleAssignment{}, &groupInternal.GroupMember{}, &groupInternal.GroupRoleAssignment{}))
	require.NoError(t, db.Exec(`CREATE TABLE users (id TEXT PRIMARY KEY, disabled BOOLEAN NOT NULL); INSERT INTO users VALUES ('owner', FALSE)`).Error)

	wh, token, err := svc.CreateWebhook(ctx, types.Webhook{Name: "updates", TargetType: WebhookTargetTypeUpdater},
		types.LocalDockerEnvironmentID, types.Actor{ID: "owner"}, authz.SudoPermissionSet())
	require.NoError(t, err)
	require.NoError(t, svc.TriggerByToken(ctx, token))
	svc.actions.Wait()

	var event eventInternal.Event
	require.NoError(t, db.Where("resource_id = ? AND type = ?", wh.ID, eventInternal.EventTypeWebhookTrigger).First(&event).Error)
	assert.Equal(t, eventInternal.EventSeverityError, event.Severity)
	assert.Equal(t, ErrWebhookForbidden.Error(), event.Description)

	require.NoError(t, db.AutoMigrate(&environmentInternal.Environment{}))
	env := &environmentInternal.Environment{ID: "remote", Enabled: true, AccessToken: new("original")}
	require.NoError(t, db.Create(env).Error)
	envCtx := context.WithValue(ctx, middleware.ContextKeyEnvironmentTokenHash, kit.SHA256Hex("original"))
	envHook, _, err := svc.CreateWebhook(envCtx, types.Webhook{Name: "updates", TargetType: WebhookTargetTypeUpdater},
		env.ID, types.Actor{ID: "environment:remote"}, authz.EnvironmentPermissionSet(env.ID))
	require.NoError(t, err)
	stored := fetchWebhook(t, db, envHook.ID)
	require.NoError(t, svc.authorizeExecution(ctx, &stored, remoteWebhookTarget{}))
	require.NoError(t, db.Model(env).Update("enabled", false).Error)
	require.ErrorIs(t, svc.authorizeExecution(ctx, &stored, remoteWebhookTarget{}), ErrWebhookForbidden)
	require.NoError(t, db.Model(env).Updates(map[string]any{"enabled": true, "access_token": "rotated"}).Error)
	require.ErrorIs(t, svc.authorizeExecution(ctx, &stored, remoteWebhookTarget{}), ErrWebhookForbidden)
}

func TestRemoteWebhookRequest(t *testing.T) {
	tests := []struct {
		wantErr    error
		name       string
		actionType string
		wantMethod string
		wantPath   string
		wantBody   string
		wantBefore []string
		wh         Webhook
		wantResult bool
	}{
		{
			name:       "container update prefers target ref",
			wh:         Webhook{TargetType: WebhookTargetTypeContainer, TargetID: "abc123", TargetRef: "my-app"},
			actionType: WebhookActionTypeUpdate,
			wantMethod: "POST",
			wantPath:   "/api/agents/0/containers/my-app/update",
			wantResult: true,
		},
		{
			name:       "container start falls back to target id",
			wh:         Webhook{TargetType: WebhookTargetTypeContainer, TargetID: "abc123"},
			actionType: WebhookActionTypeStart,
			wantMethod: "POST",
			wantPath:   "/api/agents/0/containers/abc123?action=start",
		},
		{
			name:       "project update checks then runs the scoped updater",
			wh:         Webhook{TargetType: WebhookTargetTypeProject, TargetID: "p1"},
			actionType: WebhookActionTypeUpdate,
			wantBefore: []string{"POST /api/agents/0/updater/projects/p1/check"},
			wantMethod: "POST",
			wantPath:   "/api/agents/0/updater/run",
			wantBody:   `{"type":"project","resourceIds":["p1"],"forceUpdate":false,"dryRun":false}`,
			wantResult: true,
		},
		{
			name:       "gitops sync",
			wh:         Webhook{TargetType: WebhookTargetTypeGitOps, TargetID: "sync-1"},
			actionType: WebhookActionTypeSync,
			wantMethod: "POST",
			wantPath:   "/api/agents/0/gitops/syncs/sync-1?action=sync",
		},
		{
			name:       "updater run carries result",
			wh:         Webhook{TargetType: WebhookTargetTypeUpdater},
			actionType: WebhookActionTypeRun,
			wantMethod: "POST",
			wantPath:   "/api/agents/0/updater/run?automatic=true",
			wantResult: true,
		},
		{
			name:       "invalid action rejected",
			wh:         Webhook{TargetType: WebhookTargetTypeContainer, TargetID: "abc"},
			actionType: WebhookActionTypeSync,
			wantErr:    ErrWebhookInvalidAction,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls, err := remoteWebhookRequest(&tt.wh, tt.actionType)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Len(t, calls, len(tt.wantBefore)+1)
			for i, before := range tt.wantBefore {
				assert.Equal(t, before, calls[i].Method+" "+calls[i].Path)
			}
			call := calls[len(calls)-1]
			assert.Equal(t, tt.wantMethod, call.Method)
			assert.Equal(t, tt.wantPath, call.Path)
			assert.Equal(t, tt.wantBody, string(call.Body))
			assert.Equal(t, tt.wantResult, call.WantResult)
		})
	}
}
