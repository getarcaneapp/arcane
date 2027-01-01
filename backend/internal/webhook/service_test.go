package webhook

import (
	"context"
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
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

	return databaseTesting.New(t)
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

	stored, err := getWebhook(ctx, svc.db.Queries, wh.ID, "env-1")
	require.NoError(t, err)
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

	require.NoError(t, db.CreateWebhook(ctx, database.CreateWebhookParams{
		Name:          "legacy-hook",
		TokenHash:     "hash",
		TokenPrefix:   "arc_wh_deadbeef",
		TargetType:    WebhookTargetTypeProject,
		ActionType:    "",
		TargetID:      "project-1",
		EnvironmentID: types.LocalDockerEnvironmentID,
		Enabled:       true,
		Targets:       "{}",
	}))

	summaries, _, err := svc.ListWebhookSummaries(ctx, types.LocalDockerEnvironmentID, pagination.QueryParams{})
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.Equal(t, WebhookActionTypeUpdate, summaries[0].ActionType)
}

func TestGetWebhook_NotFoundForWrongEnvironment(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	created, _, err := svc.CreateWebhook(ctx, types.Webhook{Name: "env-scoped", TargetType: WebhookTargetTypeProject, TargetID: "p1"}, "env-1", types.Actor{}, authz.SudoPermissionSet())
	require.NoError(t, err)

	_, err = getWebhook(ctx, svc.db.Queries, created.ID, "env-2")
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
	databaseTesting.Exec(t, db, `INSERT INTO users (id, username, password_hash, disabled) VALUES ('owner', 'owner', '', FALSE)`)

	wh, token, err := svc.CreateWebhook(ctx, types.Webhook{Name: "updates", TargetType: WebhookTargetTypeUpdater},
		types.LocalDockerEnvironmentID, types.Actor{ID: "owner"}, authz.SudoPermissionSet())
	require.NoError(t, err)
	require.NoError(t, svc.TriggerByToken(ctx, token))
	svc.actions.Wait()

	var event struct {
		Severity    eventInternal.EventSeverity
		Description string
	}
	require.NoError(t, db.Reader.QueryRowContext(ctx, "SELECT severity, description FROM events WHERE resource_id = ? AND type = ?", wh.ID, eventInternal.EventTypeWebhookTrigger).
		Scan(&event.Severity, &event.Description))
	assert.Equal(t, eventInternal.EventSeverityError, event.Severity)
	assert.Equal(t, ErrWebhookForbidden.Error(), event.Description)

	env, err := db.CreateEnvironment(ctx, database.CreateEnvironmentParams{ID: "remote", Enabled: true, AccessToken: new("original")})
	require.NoError(t, err)
	envCtx := context.WithValue(ctx, middleware.ContextKeyEnvironmentTokenHash, kit.SHA256Hex("original"))
	envHook, _, err := svc.CreateWebhook(envCtx, types.Webhook{Name: "updates", TargetType: WebhookTargetTypeUpdater},
		env.ID, types.Actor{ID: "environment:remote"}, authz.EnvironmentPermissionSet(env.ID))
	require.NoError(t, err)
	stored, err := getWebhook(ctx, svc.db.Queries, envHook.ID, env.ID)
	require.NoError(t, err)
	require.NoError(t, svc.authorizeExecution(ctx, stored, remoteWebhookTarget{}))
	databaseTesting.Exec(t, db, "UPDATE environments SET enabled = FALSE WHERE id = ?", env.ID)
	require.ErrorIs(t, svc.authorizeExecution(ctx, stored, remoteWebhookTarget{}), ErrWebhookForbidden)
	databaseTesting.Exec(t, db, "UPDATE environments SET enabled = TRUE, access_token = 'rotated' WHERE id = ?", env.ID)
	require.ErrorIs(t, svc.authorizeExecution(ctx, stored, remoteWebhookTarget{}), ErrWebhookForbidden)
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
