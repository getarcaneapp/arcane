package webhook

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/labstack/echo/v5"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker"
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
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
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

func defaultTestWebhookActionType(targetType string) string {
	switch targetType {
	case WebhookTargetTypeContainer, WebhookTargetTypeProject:
		return WebhookActionTypeUpdate
	case WebhookTargetTypeUpdater:
		return WebhookActionTypeRun
	case WebhookTargetTypeGitOps:
		return WebhookActionTypeSync
	default:
		return WebhookActionTypeUpdate
	}
}

func TestWebhookTokenFormat(t *testing.T) {
	initWebhookTokenCryptoForTests()

	raw, hash, prefix, err := generateWebhookToken()
	require.NoError(t, err)

	assert.True(t, strings.HasPrefix(raw, webhookTokenPrefix), "token must start with %q", webhookTokenPrefix)
	tokenHex := strings.TrimPrefix(raw, webhookTokenPrefix)
	encryptedBytes, err := hex.DecodeString(tokenHex)
	require.NoError(t, err)
	assert.Equal(t, webhookTokenPrefix+tokenHex[:webhookTokenPrefixLen], prefix, "prefix must be arc_wh_ + first %d chars of token hex", webhookTokenPrefixLen)

	encrypted := base64.StdEncoding.EncodeToString(encryptedBytes)
	decrypted, err := crypto.Decrypt(encrypted)
	require.NoError(t, err)
	assert.Len(t, decrypted, webhookTokenLength*2, "decrypted token payload must be 64 hex chars (32 bytes)")

	expected := sha256.Sum256([]byte(raw))
	assert.Equal(t, hex.EncodeToString(expected[:]), hash, "stored hash must be SHA-256 of the raw token")
}

func TestParseWebhookPrefix_ValidToken(t *testing.T) {
	raw := "arc_wh_0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f20"
	prefix, err := parseWebhookPrefix(raw)
	require.NoError(t, err)
	assert.Equal(t, "arc_wh_01020304", prefix)
}

func TestParseWebhookPrefix_MissingPrefix(t *testing.T) {
	_, err := parseWebhookPrefix("notawebhooktoken")
	assert.ErrorIs(t, err, ErrWebhookInvalid)
}

func TestParseWebhookPrefix_TooShort(t *testing.T) {
	_, err := parseWebhookPrefix("arc_wh_0102030") // 7 chars after prefix — too short
	assert.ErrorIs(t, err, ErrWebhookInvalid)
}

func TestParseWebhookPrefix_LeadingWhitespaceStripped(t *testing.T) {
	raw := "  arc_wh_0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f20  "
	prefix, err := parseWebhookPrefix(raw)
	require.NoError(t, err)
	assert.Equal(t, "arc_wh_01020304", prefix)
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

func TestKnownTokenRateLimit_ExhaustedIPDoesNotBlockFirstUse(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)
	_, first, err := svc.CreateWebhook(ctx, types.Webhook{Name: "first", TargetType: WebhookTargetTypeProject, TargetID: "p1"}, "env-1", types.Actor{}, authz.SudoPermissionSet())
	require.NoError(t, err)
	_, second, err := svc.CreateWebhook(ctx, types.Webhook{Name: "second", TargetType: WebhookTargetTypeProject, TargetID: "p2"}, "env-1", types.Actor{}, authz.SudoPermissionSet())
	require.NoError(t, err)
	svc = newTestWebhookService(db)
	require.NoError(t, svc.LoadTokenHashes(ctx))

	// Closing the database proves admission never queries it, even for unknown tokens.
	sqlDB, err := db.DB.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
	router := echo.New()
	router.IPExtractor = echo.ExtractIPDirect()
	router.Use(middleware.PerTokenRateLimitForPaths([]string{"/trigger/:token"}, 1, 1, func(c *echo.Context) string { return c.Param("token") }, svc.IsKnownToken))
	router.POST("/trigger/:token", func(c *echo.Context) error { return c.NoContent(http.StatusAccepted) })
	request := func(token string) int {
		req := httptest.NewRequest(http.MethodPost, "/trigger/"+token, http.NoBody)
		req.RemoteAddr = "192.0.2.10:4000"
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			require.Equal(t, "60", rec.Header().Get("Retry-After"))
		}
		return rec.Code
	}
	require.Equal(t, http.StatusAccepted, request(webhookTokenPrefix+strings.Repeat("0", webhookTokenHexLen)))
	for i := range 200 {
		require.Equal(t, http.StatusTooManyRequests, request(fmt.Sprintf("%s%0184x", webhookTokenPrefix, i+1)))
	}
	require.Equal(t, http.StatusAccepted, request(first))
	require.Equal(t, http.StatusTooManyRequests, request(first))
	require.Equal(t, http.StatusAccepted, request(second))
}

func TestLoadTokenHashes_FailurePreservesIndex(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)
	_, raw, err := svc.CreateWebhook(ctx, types.Webhook{Name: "known", TargetType: WebhookTargetTypeProject, TargetID: "p1"}, "env-1", types.Actor{}, authz.SudoPermissionSet())
	require.NoError(t, err)
	require.NoError(t, db.Migrator().DropTable(&Webhook{}))
	require.Error(t, svc.LoadTokenHashes(ctx))
	require.True(t, svc.IsKnownToken(raw))
	_, failed, err := svc.CreateWebhook(ctx, types.Webhook{Name: "failed", TargetType: WebhookTargetTypeProject, TargetID: "p1"}, "env-1", types.Actor{}, authz.SudoPermissionSet())
	require.Error(t, err)
	require.Empty(t, failed)
	require.Len(t, svc.tokenHashes, 1)
}

func TestKnownTokenIndex_ConcurrentReloadAndCRUD(t *testing.T) {
	ctx := t.Context()
	svc := newTestWebhookService(setupWebhookServiceTestDB(t))
	var workers sync.WaitGroup
	workers.Go(func() {
		for range 30 {
			if err := svc.LoadTokenHashes(ctx); err != nil {
				t.Errorf("reload token hashes: %v", err)
				return
			}
			svc.IsKnownToken("arc_wh_unknown")
		}
	})
	for range 30 {
		wh, raw, err := svc.CreateWebhook(ctx, types.Webhook{Name: "known", TargetType: WebhookTargetTypeProject, TargetID: "p1"}, "env-1", types.Actor{}, authz.SudoPermissionSet())
		require.NoError(t, err)
		require.True(t, svc.IsKnownToken(raw))
		require.NoError(t, svc.DeleteWebhook(ctx, wh.ID, "env-1", types.Actor{}))
		require.False(t, svc.IsKnownToken(raw))
	}
	workers.Wait()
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

func TestCreateWebhook_PrefixMatchesToken(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	wh, rawToken, err := svc.CreateWebhook(ctx, types.Webhook{Name: "  cafe\u0301 hook  ", TargetType: WebhookTargetTypeProject, TargetID: "p1"}, "env-1", types.Actor{}, authz.SudoPermissionSet())
	require.NoError(t, err)

	hexPart := strings.TrimPrefix(rawToken, webhookTokenPrefix)
	expectedPrefix := webhookTokenPrefix + hexPart[:webhookTokenPrefixLen]
	assert.Equal(t, expectedPrefix, wh.TokenPrefix)
	assert.Equal(t, "café hook", wh.Name)

	stored := fetchWebhook(t, db, wh.ID)
	assert.Equal(t, expectedPrefix, stored.TokenPrefix)
}

func TestCreateWebhook_InvalidTargetTypeRejected(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	_, _, err := svc.CreateWebhook(
		ctx,
		types.Webhook{Name: "bad", TargetType: "invalid-type", ActionType: WebhookActionTypeUpdate, TargetID: "c1"},
		"env-1",
		types.Actor{},
		authz.SudoPermissionSet(),
	)
	assert.ErrorIs(t, err, ErrWebhookInvalidType)
}

func TestCreateWebhook_EmptyTargetIDRejectedForNonUpdaterTypes(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	for _, targetType := range []string{
		WebhookTargetTypeContainer,
		WebhookTargetTypeProject,
		WebhookTargetTypeGitOps,
	} {
		_, _, err := svc.CreateWebhook(
			ctx,
			types.Webhook{Name: "hook", TargetType: targetType, ActionType: defaultTestWebhookActionType(targetType), TargetID: ""},
			"env-1",
			types.Actor{},
			authz.SudoPermissionSet(),
		)
		assert.ErrorIs(t, err, ErrWebhookMissingTarget, "expected ErrWebhookMissingTarget for type %s with empty targetID", targetType)
	}
}

func TestCreateWebhook_InvalidActionTypeRejected(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	_, _, err := svc.CreateWebhook(
		ctx,
		types.Webhook{Name: "bad-action", TargetType: WebhookTargetTypeContainer, ActionType: WebhookActionTypeDown, TargetID: "container-id"},
		"env-1",
		types.Actor{},
		authz.SudoPermissionSet(),
	)
	assert.ErrorIs(t, err, ErrWebhookInvalidAction)
}

func TestCreateWebhook_EmptyActionTypeDefaultsPerTarget(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	projectWebhook, _, err := svc.CreateWebhook(
		ctx,
		types.Webhook{Name: "project-hook", TargetType: WebhookTargetTypeProject, ActionType: "", TargetID: "project-id"},
		"env-1",
		types.Actor{},
		authz.SudoPermissionSet(),
	)
	require.NoError(t, err)
	assert.Equal(t, WebhookActionTypeUpdate, projectWebhook.ActionType)

	updaterWebhook, _, err := svc.CreateWebhook(
		ctx,
		types.Webhook{Name: "updater-hook", TargetType: WebhookTargetTypeUpdater, ActionType: "", TargetID: ""},
		"env-1",
		types.Actor{},
		authz.SudoPermissionSet(),
	)
	require.NoError(t, err)
	assert.Equal(t, WebhookActionTypeRun, updaterWebhook.ActionType)
}

func TestCreateWebhook_EmptyTargetIDAcceptedForUpdaterType(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	wh, _, err := svc.CreateWebhook(
		ctx,
		types.Webhook{Name: "updater-hook", TargetType: WebhookTargetTypeUpdater, ActionType: WebhookActionTypeRun, TargetID: ""},
		"env-1",
		types.Actor{},
		authz.SudoPermissionSet(),
	)
	require.NoError(t, err)
	assert.Empty(t, wh.TargetID)
}

func TestCreateWebhook_ContainerTypeAccepted(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	wh, _, err := svc.CreateWebhook(
		ctx,
		types.Webhook{Name: "container-hook", TargetType: WebhookTargetTypeContainer, ActionType: WebhookActionTypeUpdate, TargetID: "container-id"},
		"env-1",
		types.Actor{},
		authz.SudoPermissionSet(),
	)
	require.NoError(t, err)
	assert.Equal(t, WebhookTargetTypeContainer, wh.TargetType)
	assert.Equal(t, WebhookActionTypeUpdate, wh.ActionType)
}

func TestCreateWebhook_GitOpsTypeAccepted(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)
	harness := flowtest.New(t, svc.activityService)
	require.NoError(t, svc.RegisterWorkflows(harness.Engine))
	harness.Start(t)
	flowtest.AssertDefinitions(t, harness)
	require.NoError(t, db.WithContext(ctx).Exec(`CREATE TABLE gitops_syncs (id TEXT PRIMARY KEY, environment_id TEXT NOT NULL, name TEXT NOT NULL, mode TEXT NOT NULL)`).Error)
	require.NoError(t, db.WithContext(ctx).Exec(
		`INSERT INTO gitops_syncs (id, environment_id, name, mode) VALUES (?, ?, ?, ?)`,
		"sync-id", types.LocalDockerEnvironmentID, "Deploy Sync", types.GitOpsSyncModeDeploy,
	).Error)

	wh, _, err := svc.CreateWebhook(
		ctx,
		types.Webhook{Name: "gitops-hook", TargetType: WebhookTargetTypeGitOps, ActionType: WebhookActionTypeSync, TargetID: "sync-id"},
		types.LocalDockerEnvironmentID,
		types.Actor{},
		authz.SudoPermissionSet(),
	)
	require.NoError(t, err)
	assert.Equal(t, WebhookTargetTypeGitOps, wh.TargetType)
	assert.Equal(t, WebhookActionTypeSync, wh.ActionType)

	require.NoError(t, db.AutoMigrate(&roleInternal.Role{}, &roleInternal.UserRoleAssignment{}, &groupInternal.GroupMember{}, &groupInternal.GroupRoleAssignment{}))
	require.NoError(t, db.Exec(`CREATE TABLE users (id TEXT PRIMARY KEY, disabled BOOLEAN NOT NULL); INSERT INTO users VALUES ('owner', FALSE);
		INSERT INTO gitops_syncs VALUES ('second', '0', 'Second', 'deploy')`).Error)
	require.NoError(t, db.Create(&roleInternal.Role{ID: "syncer", Name: "syncer", Permissions: database.StringSlice{authz.PermGitOpsSync}}).Error)
	require.NoError(t, db.Create(&roleInternal.UserRoleAssignment{
		UserID: "owner", RoleID: "syncer", EnvironmentID: new("0"), ResourceType: new(authz.ResourceTypeGitOps), ResourceID: new("sync-id"),
	}).Error)
	selection := types.Webhook{WebhookTargets: types.WebhookTargets{ResourceIDs: []string{"second", "sync-id"}, Branch: "other"}}
	_, err = svc.UpdateWebhook(ctx, wh.ID, "0", selection, map[string]bool{"resourceIds": true, "branch": true}, types.Actor{ID: "owner"}, authz.SudoPermissionSet())
	require.NoError(t, err)
	outcome, err := harness.Engine.Run(ctx, svc.fanout, webhookRun{ID: wh.ID, EnvironmentID: "0"}, activity.StartRequest{}, nil)
	require.NoError(t, err)
	require.Len(t, outcome.Targets, 2)
	assert.Equal(t, types.RunStatusFailed, outcome.Targets[0].Status)
	assert.Contains(t, outcome.Targets[0].Message, ErrWebhookForbidden.Error())
	assert.Equal(t, types.RunStatusSkipped, outcome.Targets[1].Status)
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

func TestListWebhooks_EmptyForUnknownEnvironment(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	list, err := svc.ListWebhooks(ctx, "no-such-env")
	require.NoError(t, err)
	assert.Empty(t, list)
}

func TestListWebhookSummaries_ResolvesTargetNames(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	require.NoError(t, db.WithContext(ctx).Exec(`CREATE TABLE projects (id TEXT PRIMARY KEY, name TEXT NOT NULL)`).Error)
	require.NoError(t, db.WithContext(ctx).Exec(`CREATE TABLE gitops_syncs (id TEXT PRIMARY KEY, environment_id TEXT NOT NULL, name TEXT NOT NULL, mode TEXT NOT NULL)`).Error)
	require.NoError(t, db.WithContext(ctx).Exec(`INSERT INTO projects (id, name) VALUES (?, ?)`, "project-1", "Main Project").Error)
	require.NoError(t, db.WithContext(ctx).Exec(
		`INSERT INTO gitops_syncs (id, environment_id, name, mode) VALUES (?, ?, ?, ?)`,
		"sync-1", types.LocalDockerEnvironmentID, "Deploy Sync", types.GitOpsSyncModeDeploy,
	).Error)

	_, _, err := svc.CreateWebhook(
		ctx,
		types.Webhook{Name: "project-hook", TargetType: WebhookTargetTypeProject, ActionType: WebhookActionTypeUpdate, TargetID: "project-1"},
		types.LocalDockerEnvironmentID,
		types.Actor{},
		authz.SudoPermissionSet(),
	)
	require.NoError(t, err)
	_, _, err = svc.CreateWebhook(
		ctx,
		types.Webhook{Name: "updater-hook", TargetType: WebhookTargetTypeUpdater, ActionType: WebhookActionTypeRun, TargetID: ""},
		types.LocalDockerEnvironmentID,
		types.Actor{},
		authz.SudoPermissionSet(),
	)
	require.NoError(t, err)
	_, _, err = svc.CreateWebhook(
		ctx,
		types.Webhook{Name: "gitops-hook", TargetType: WebhookTargetTypeGitOps, ActionType: WebhookActionTypeSync, TargetID: "sync-1"},
		types.LocalDockerEnvironmentID,
		types.Actor{},
		authz.SudoPermissionSet(),
	)
	require.NoError(t, err)

	summaries, _, err := svc.ListWebhookSummaries(ctx, types.LocalDockerEnvironmentID, pagination.QueryParams{})
	require.NoError(t, err)
	require.Len(t, summaries, 3)

	targetNamesByType := make(map[string]string, len(summaries))
	for _, summary := range summaries {
		targetNamesByType[summary.TargetType] = summary.TargetName
		assert.Equal(t, defaultTestWebhookActionType(summary.TargetType), summary.ActionType)
	}

	assert.Equal(t, "Main Project", targetNamesByType[WebhookTargetTypeProject])
	assert.Equal(t, "Environment updater", targetNamesByType[WebhookTargetTypeUpdater])
	assert.Equal(t, "Deploy Sync", targetNamesByType[WebhookTargetTypeGitOps])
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

func TestGetWebhookByID_ReturnsCorrectWebhook(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	created, _, err := svc.CreateWebhook(ctx, types.Webhook{Name: "get-me", TargetType: WebhookTargetTypeProject, TargetID: "p1"}, "env-1", types.Actor{}, authz.SudoPermissionSet())
	require.NoError(t, err)

	got, err := svc.GetWebhookByID(ctx, created.ID, "env-1")
	require.NoError(t, err)
	assert.Equal(t, created.ID, got.ID)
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

func TestGetWebhookByID_NotFoundForUnknownID(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	_, err := svc.GetWebhookByID(ctx, "does-not-exist", "env-1")
	assert.ErrorIs(t, err, ErrWebhookNotFound)
}

func TestDeleteWebhook_RemovesRecord(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	created, _, err := svc.CreateWebhook(ctx, types.Webhook{Name: "delete-me", TargetType: WebhookTargetTypeProject, TargetID: "p1"}, "env-1", types.Actor{}, authz.SudoPermissionSet())
	require.NoError(t, err)

	require.NoError(t, svc.DeleteWebhook(ctx, created.ID, "env-1", types.Actor{}))

	_, err = svc.GetWebhookByID(ctx, created.ID, "env-1")
	assert.ErrorIs(t, err, ErrWebhookNotFound)
}

func TestDeleteWebhook_NotFoundForWrongEnvironment(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	created, _, err := svc.CreateWebhook(ctx, types.Webhook{Name: "env-scoped-delete", TargetType: WebhookTargetTypeProject, TargetID: "p1"}, "env-1", types.Actor{}, authz.SudoPermissionSet())
	require.NoError(t, err)

	err = svc.DeleteWebhook(ctx, created.ID, "env-2", types.Actor{})
	require.ErrorIs(t, err, ErrWebhookNotFound)

	_, err = svc.GetWebhookByID(ctx, created.ID, "env-1")
	assert.NoError(t, err)
}

func TestDeleteWebhook_NotFoundForUnknownID(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	err := svc.DeleteWebhook(ctx, "does-not-exist", "env-1", types.Actor{})
	assert.ErrorIs(t, err, ErrWebhookNotFound)
}

func TestUpdateWebhook_DisableAndEnable(t *testing.T) {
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
	assert.True(t, wh.Enabled)

	updated, err := svc.UpdateWebhook(ctx, wh.ID, "env-1", types.Webhook{}, map[string]bool{"enabled": true}, types.Actor{}, authz.SudoPermissionSet())
	require.NoError(t, err)
	assert.False(t, updated.Enabled)

	updated, err = svc.UpdateWebhook(ctx, wh.ID, "env-1", types.Webhook{Enabled: true}, map[string]bool{"enabled": true}, types.Actor{}, authz.SudoPermissionSet())
	require.NoError(t, err)
	assert.True(t, updated.Enabled)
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

func TestRunWebhookActivity_RecordsAndCompletesActivity(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	require.NoError(t, db.AutoMigrate(&settingsInternal.SettingVariable{}))

	localSettings, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, localSettings.Stop(context.WithoutCancel(t.Context()))) })
	require.NoError(t, localSettings.SetIntSetting(ctx, "maxConcurrentActivities", 1))

	actSvc := activityInternal.NewActivityService(db, localSettings)
	svc := NewWebhookService(WebhookServiceParams{
		DB:              db,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService: actSvc,
	})

	wh := &Webhook{TargetID: "proj-1", EnvironmentID: types.LocalDockerEnvironmentID}
	redeployCfg := containerWebhookActivities[WebhookActionTypeRedeploy]
	opts := webhookHandlerOptions(wh, "project", "proj-1", "my-stack", database.JSON{"projectID": "proj-1"}, redeployCfg)

	var sawWriter bool
	err = svc.runWebhookActivity(ctx, opts, redeployCfg, func(opCtx context.Context) error {
		sawWriter = opCtx.Value(docker.ProgressWriterKey{}) != nil
		assert.NotEmpty(t, activity.IDFromContext(opCtx))
		return nil
	})
	require.NoError(t, err)
	assert.True(t, sawWriter)

	var recorded activityInternal.Activity
	require.NoError(t, db.WithContext(ctx).First(&recorded).Error)
	assert.Equal(t, types.ActivityTypeContainerRedeploy, recorded.Type)
	assert.Equal(t, types.ActivityStatusSuccess, recorded.Status)
	assert.Equal(t, "Container redeployed", recorded.LatestMessage)
	require.NotNil(t, recorded.ResourceID)
	assert.Equal(t, "proj-1", *recorded.ResourceID)
	require.NotNil(t, recorded.ResourceName)
	assert.Equal(t, "my-stack", *recorded.ResourceName)
	require.NotNil(t, recorded.StartedByUsername)
	assert.Equal(t, types.SystemUser.Username, *recorded.StartedByUsername)

	wantErr := errors.New("boom")
	restartCfg := containerWebhookActivities[WebhookActionTypeRestart]
	err = svc.runWebhookActivity(ctx, webhookHandlerOptions(wh, "container", "c-1", "web", database.JSON{"containerID": "c-1"}, restartCfg), restartCfg, func(_ context.Context) error {
		return wantErr
	})
	require.ErrorIs(t, err, wantErr)

	var failed activityInternal.Activity
	require.NoError(t, db.WithContext(ctx).Where("resource_id = ?", "c-1").First(&failed).Error)
	assert.Equal(t, types.ActivityTypeContainerRestart, failed.Type)
	assert.Equal(t, types.ActivityStatusFailed, failed.Status)
	require.NotNil(t, failed.Error)
	assert.Equal(t, "boom", *failed.Error)

	assert.Panics(t, func() {
		_ = svc.runWebhookActivity(
			ctx,
			webhookHandlerOptions(wh, "project", "proj-panic", "panic-stack", database.JSON{"projectID": "proj-panic"}, redeployCfg),
			redeployCfg,
			func(_ context.Context) error {
				panic("unexpected crash")
			},
		)
	})

	var panicked activityInternal.Activity
	require.NoError(t, db.WithContext(ctx).Where("resource_id = ?", "proj-panic").First(&panicked).Error)
	assert.Equal(t, types.ActivityStatusFailed, panicked.Status)
	require.NotNil(t, panicked.Error)
	assert.Contains(t, *panicked.Error, "unexpected crash")
}

func TestUpdateWebhook_NotFoundForUnknownID(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	_, err := svc.UpdateWebhook(ctx, "does-not-exist", "env-1", types.Webhook{}, map[string]bool{"enabled": true}, types.Actor{}, authz.SudoPermissionSet())
	assert.ErrorIs(t, err, ErrWebhookNotFound)
}

func TestTriggerByToken_InvalidFormat(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	err := svc.TriggerByToken(ctx, "not-a-webhook-token")
	assert.ErrorIs(t, err, ErrWebhookInvalid)
}

func TestTriggerByToken_NotFound(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	raw := "arc_wh_0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f20"
	err := svc.TriggerByToken(ctx, raw)
	assert.ErrorIs(t, err, ErrWebhookNotFound)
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

func TestTriggerByToken_DisabledWebhook(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	created, rawToken, err := svc.CreateWebhook(ctx, types.Webhook{Name: "disabled-hook", TargetType: WebhookTargetTypeProject, TargetID: "p1"}, "env-1", types.Actor{}, authz.SudoPermissionSet())
	require.NoError(t, err)

	require.NoError(t, db.WithContext(ctx).Model(&Webhook{}).Where("id = ?", created.ID).Update("enabled", false).Error)

	err = svc.TriggerByToken(ctx, rawToken)
	assert.ErrorIs(t, err, ErrWebhookDisabled)
}

func TestTriggerByToken_UnknownTargetType_ReturnsInvalidType(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	rawToken := "arc_wh_aabbccdd0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c"
	hash := kit.SHA256Hex(rawToken)
	hexPart := strings.TrimPrefix(rawToken, webhookTokenPrefix)
	prefix := webhookTokenPrefix + hexPart[:webhookTokenPrefixLen]

	wh := &Webhook{
		Name:          "bad-type",
		TokenHash:     hash,
		TokenPrefix:   prefix,
		TargetType:    "unknown-type",
		TargetID:      "some-id",
		EnvironmentID: "env-1",
		Enabled:       true,
	}
	require.NoError(t, db.WithContext(ctx).Create(wh).Error)

	err := svc.TriggerByToken(ctx, rawToken)
	assert.ErrorIs(t, err, ErrWebhookInvalidType)
}

func insertWebhookDirect(t *testing.T, ctx context.Context, db *database.DB, rawToken, targetType, actionType, targetID, envID string) *Webhook {
	t.Helper()
	hash := kit.SHA256Hex(rawToken)
	hexPart := strings.TrimPrefix(rawToken, webhookTokenPrefix)
	wh := &Webhook{
		Name:          "test-hook",
		TokenHash:     hash,
		TokenPrefix:   webhookTokenPrefix + hexPart[:webhookTokenPrefixLen],
		TargetType:    targetType,
		ActionType:    actionType,
		TargetID:      targetID,
		EnvironmentID: envID,
		Enabled:       true,
	}
	require.NoError(t, db.WithContext(ctx).Create(wh).Error)
	return wh
}

func TestTriggerByToken_AcceptsImmediatelyAndRecordsTriggerTime(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db) // action services are nil; the async action fails, acceptance must not

	rawToken := "arc_wh_ccddeeff01020304aabbccdd0102030405060708090a0b0c0d0e0f1011121314"
	wh := insertWebhookDirect(t, ctx, db, rawToken, WebhookTargetTypeContainer, WebhookActionTypeUpdate, "container-id", types.LocalDockerEnvironmentID)

	// Valid token is accepted synchronously; the action itself runs (and here
	// fails against nil services) in the background without surfacing.
	require.NoError(t, svc.TriggerByToken(ctx, rawToken))

	stored := fetchWebhook(t, db, wh.ID)
	assert.NotNil(t, stored.LastTriggeredAt, "last_triggered_at must be set once the trigger is accepted")
}

func TestTriggerByToken_RechecksDirectActionPermission(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)
	require.NoError(t, db.AutoMigrate(&roleInternal.Role{}, &roleInternal.UserRoleAssignment{}, &groupInternal.GroupMember{}, &groupInternal.GroupRoleAssignment{}))
	require.NoError(t, db.Exec(`CREATE TABLE users (id TEXT PRIMARY KEY, disabled BOOLEAN NOT NULL); INSERT INTO users VALUES ('owner', FALSE)`).Error)

	wh, token, err := svc.CreateWebhook(ctx, types.Webhook{Name: "updates", TargetType: WebhookTargetTypeUpdater},
		types.LocalDockerEnvironmentID, types.Actor{ID: "owner"}, authz.SudoPermissionSet())
	require.NoError(t, err)
	require.NoError(t, svc.TriggerByToken(ctx, token))
	require.NoError(t, svc.DrainActions(ctx))

	var event eventInternal.Event
	require.NoError(t, db.Where("resource_id = ? AND type = ?", wh.ID, eventInternal.EventTypeWebhookTrigger).First(&event).Error)
	assert.Equal(t, eventInternal.EventSeverityError, event.Severity)
	assert.Equal(t, ErrWebhookForbidden.Error(), event.Description)
}

func TestWebhookEnvironmentCredential(t *testing.T) {
	db := setupWebhookServiceTestDB(t)
	require.NoError(t, db.AutoMigrate(&environmentInternal.Environment{}))
	env := &environmentInternal.Environment{ID: "remote", Enabled: true, AccessToken: new("original")}
	require.NoError(t, db.Create(env).Error)
	svc := NewWebhookService(WebhookServiceParams{
		DB:                 db,
		EnvironmentService: environmentInternal.NewEnvironmentService(environmentInternal.EnvironmentServiceParams{DB: db, Ctx: t.Context()}),
		EventService:       eventInternal.NewEventService(db, &config.Config{}, nil),
	})
	ctx := context.WithValue(t.Context(), middleware.ContextKeyEnvironmentTokenHash, kit.SHA256Hex("original"))
	wh, _, err := svc.CreateWebhook(ctx, types.Webhook{Name: "updates", TargetType: WebhookTargetTypeUpdater},
		env.ID, types.Actor{ID: "environment:remote"}, authz.EnvironmentPermissionSet(env.ID))
	require.NoError(t, err)
	stored := fetchWebhook(t, db, wh.ID)
	require.NoError(t, svc.authorizeExecution(t.Context(), &stored, remoteWebhookTarget{}))
	require.NoError(t, db.Model(env).Update("enabled", false).Error)
	require.ErrorIs(t, svc.authorizeExecution(t.Context(), &stored, remoteWebhookTarget{}), ErrWebhookForbidden)
	require.NoError(t, db.Model(env).Updates(map[string]any{"enabled": true, "access_token": "rotated"}).Error)
	require.ErrorIs(t, svc.authorizeExecution(t.Context(), &stored, remoteWebhookTarget{}), ErrWebhookForbidden)
}

func TestTriggerByToken_DoesNotUpdateLastTriggeredAtOnError(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	rawToken := "arc_wh_1122334401020304aabbccdd0102030405060708090a0b0c0d0e0f1011121315"
	wh := insertWebhookDirect(t, ctx, db, rawToken, "unknown-type", WebhookActionTypeUpdate, "some-id", "env-1")

	err := svc.TriggerByToken(ctx, rawToken)
	require.Error(t, err)

	stored := fetchWebhook(t, db, wh.ID)
	assert.Nil(t, stored.LastTriggeredAt, "last_triggered_at must not be set when trigger fails")
}

func TestTriggerByToken_UnknownActionType_ReturnsInvalidAction(t *testing.T) {
	ctx := t.Context()
	db := setupWebhookServiceTestDB(t)
	svc := newTestWebhookService(db)

	rawToken := "arc_wh_0011223344556677aabbccdd0102030405060708090a0b0c0d0e0f1011121314"
	insertWebhookDirect(t, ctx, db, rawToken, WebhookTargetTypeProject, "bogus", "project-id", "env-1")

	err := svc.TriggerByToken(ctx, rawToken)
	assert.ErrorIs(t, err, ErrWebhookInvalidAction)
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

func webhookScopeContext(t *testing.T, target string, bodies map[string]any) context.Context {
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

func TestAggregateWebhookSummariesMergesEnvironments(t *testing.T) {
	now := time.Now()
	ctx := webhookScopeContext(t, "/api/agents/a,b,c/webhooks", map[string]any{
		"a": types.Paginated[types.Webhook]{
			Success: true,
			Data:    []types.Webhook{{ID: "old", CreatedAt: now.Add(-time.Hour)}},
		},
		"b": types.Paginated[types.Webhook]{
			Success: true,
			Data:    []types.Webhook{{ID: "new", CreatedAt: now}},
		},
	})

	body, err := handlerutil.AggregatePaginated(ctx, webhookPagination, pagination.QueryParams{SortParams: pagination.SortParams{Sort: "createdAt", Order: pagination.SortDesc}})
	require.NoError(t, err)

	require.Len(t, body.Data, 2)
	require.Equal(t, "new", body.Data[0].ID)
	require.Equal(t, types.EnvironmentRef{ID: "b", Name: "Env b"}, body.Data[0].Environment())
	require.Equal(t, types.EnvironmentRef{ID: "a", Name: "Env a"}, body.Data[1].Environment())
	require.Len(t, body.FailedEnvironments, 1)
}
