package notification

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	"kit.getarcane.app/sys/crypto"

	apnsInternal "getarcane.dev/arcane/v3/internal/apns"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/notifications"
	"getarcane.dev/types/v3"
)

func setupNotificationTestDB(t *testing.T) *database.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&NotificationSettings{}, &settingsInternal.SettingVariable{}, &environmentInternal.Environment{}, &eventInternal.Event{}))

	// Initialize crypto for tests (requires 32+ byte key)
	testCfg := &config.Config{
		EncryptionKey: "test-encryption-key-for-testing-32bytes-min",
		Environment:   "test",
	}
	crypto.InitEncryption(crypto.Config{
		EncryptionKey: testCfg.EncryptionKey,
		Environment:   string(testCfg.Environment),
	})

	return &database.DB{DB: db}
}

func setupNotificationTestService(t *testing.T) (*database.DB, *NotificationService) {
	t.Helper()

	db := setupNotificationTestDB(t)
	return db, newNotificationTestService(t, db, &config.Config{
		AppUrl: "http://localhost:3552",
	})
}

func newNotificationTestService(t *testing.T, db *database.DB, cfg *config.Config) *NotificationService {
	t.Helper()

	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: cfg,
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	eventService := eventInternal.NewEventService(db, cfg, nil)
	return NewNotificationService(NotificationServiceParams{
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

func newNotificationTestUpdateInfo() *types.ImageUpdateResponse {
	return &types.ImageUpdateResponse{
		HasUpdate:     true,
		UpdateType:    "digest",
		CurrentDigest: "sha256:current",
		LatestDigest:  "sha256:latest",
		CheckTime:     time.Date(2026, time.January, 9, 15, 4, 5, 0, time.UTC),
	}
}

func TestNotificationService_ResolveNotificationTarget_UsesEnvironmentRecordAndFallback(t *testing.T) {
	ctx := t.Context()
	db, svc := setupNotificationTestService(t)

	target, err := svc.ResolveNotificationTarget(ctx, "")
	require.NoError(t, err)
	require.Equal(t, "0", target.EnvironmentID)
	require.Equal(t, "Local Docker", target.EnvironmentName)

	now := time.Now()
	require.NoError(t, db.WithContext(ctx).Create(&environmentInternal.Environment{
		ID: "env-remote", CreatedAt: now, UpdatedAt: &now,
		Name:    "Remote Alpha",
		ApiUrl:  "http://remote.example",
		Enabled: true,
		Status:  string(environmentInternal.EnvironmentStatusOnline),
	}).Error)

	target, err = svc.ResolveNotificationTarget(ctx, "env-remote")
	require.NoError(t, err)
	require.Equal(t, "env-remote", target.EnvironmentID)
	require.Equal(t, "Remote Alpha", target.EnvironmentName)
}

func TestNotificationService_DispatchNotification_InvalidAccessTokenReturnsUnauthorizedSentinel(t *testing.T) {
	ctx := t.Context()
	_, svc := setupNotificationTestService(t)

	_, err := svc.DispatchNotification(ctx, "missing-token", types.NotificationDispatchRequest{
		Kind: types.NotificationDispatchKindImageUpdate,
		ImageUpdate: &types.NotificationDispatchImageUpdate{
			ImageRef:   "nginx:latest",
			UpdateInfo: *newNotificationTestUpdateInfo(),
		},
	})

	require.Error(t, err)
	require.ErrorIs(t, err, ErrUnauthorizedNotificationDispatch)
}

func TestNotificationService_DispatchNotification_UnsupportedKindReturnsSentinel(t *testing.T) {
	ctx := t.Context()
	db, svc := setupNotificationTestService(t)

	token := "remote-token"
	now := time.Now()
	require.NoError(t, db.WithContext(ctx).Create(&environmentInternal.Environment{
		ID: "env-remote", CreatedAt: now, UpdatedAt: &now,
		Name:        "Remote Agent",
		ApiUrl:      "http://remote.example",
		Enabled:     true,
		Status:      string(environmentInternal.EnvironmentStatusOnline),
		AccessToken: &token,
	}).Error)

	_, err := svc.DispatchNotification(ctx, token, types.NotificationDispatchRequest{
		Kind: "bogus_kind",
	})

	require.Error(t, err)
	require.ErrorIs(t, err, ErrUnsupportedDispatchKind)
	unsupportedErr := ErrUnsupportedDispatchKind
	require.ErrorIs(t, err, unsupportedErr)
	require.Contains(t, err.Error(), "bogus_kind")
}

func TestNotificationService_SendImageUpdateNotification_AgentModeRequiresUpdateInfo(t *testing.T) {
	ctx := t.Context()
	db := setupNotificationTestDB(t)

	svc := newNotificationTestService(t, db, &config.Config{
		AppUrl:       "http://localhost:3552",
		AgentEnabled: true,
	})

	_, err := svc.SendImageUpdateNotification(ctx, "nginx:latest", nil, notifications.NotificationEventImageUpdate)
	require.Error(t, err)
	require.Contains(t, err.Error(), "updateInfo is required")
}

func TestNotificationService_SendBatchImageUpdateNotification_AgentModeSkipsNoOpDispatch(t *testing.T) {
	ctx := t.Context()
	db := setupNotificationTestDB(t)

	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	svc := newNotificationTestService(t, db, &config.Config{
		AppUrl:        "http://localhost:3552",
		AgentEnabled:  true,
		AgentToken:    "agent-token",
		ManagerApiUrl: server.URL,
	})

	t.Run("empty updates", func(t *testing.T) {
		delivered, err := svc.SendBatchImageUpdateNotification(ctx, map[string]*types.ImageUpdateResponse{})
		require.NoError(t, err)
		require.Equal(t, 0, delivered)
		require.EqualValues(t, 0, calls.Load())
	})

	t.Run("no changed updates", func(t *testing.T) {
		delivered, err := svc.SendBatchImageUpdateNotification(ctx, map[string]*types.ImageUpdateResponse{
			"nginx:latest": {
				HasUpdate:     false,
				CurrentDigest: "sha256:current",
				LatestDigest:  "sha256:latest",
			},
			"redis:latest": nil,
		})
		require.NoError(t, err)
		require.Equal(t, 0, delivered)
		require.EqualValues(t, 0, calls.Load())
	})
}

func TestBuildImageUpdateNotificationMessage_IncludesEnvironment(t *testing.T) {
	updateInfo := newNotificationTestUpdateInfo()

	message := notifications.BuildImageUpdateNotificationMessage(notifications.MessageFormatMarkdown, "Remote Alpha", "nginx:latest", updateInfo)
	require.Contains(t, message, "**Environment:** Remote Alpha")
	require.Equal(t, 1, strings.Count(message, "Environment"))

	plainMessage := notifications.BuildImageUpdateNotificationMessage(notifications.MessageFormatPlain, "Remote Alpha", "nginx:latest", updateInfo)
	require.Contains(t, plainMessage, "Environment: Remote Alpha")
}

func TestBuildContainerUpdateNotificationMessage_IncludesEnvironment(t *testing.T) {
	message := notifications.BuildContainerUpdateNotificationMessage(notifications.MessageFormatMarkdown, "Local Lab", "nginx", "nginx:latest", "sha256:old", "sha256:new")

	require.Contains(t, message, "**Environment:** Local Lab")
	require.Equal(t, 1, strings.Count(message, "Environment"))
}

func TestBuildBatchImageUpdateNotificationMessage_EnvironmentAppearsOnce(t *testing.T) {
	updates := map[string]*types.ImageUpdateResponse{
		"nginx:latest": newNotificationTestUpdateInfo(),
		"redis:latest": {
			HasUpdate:     true,
			UpdateType:    "minor",
			CurrentDigest: "sha256:redis-current",
			LatestDigest:  "sha256:redis-latest",
			CheckTime:     time.Date(2026, time.January, 9, 15, 4, 5, 0, time.UTC),
		},
	}

	message := notifications.BuildBatchImageUpdateNotificationMessage(notifications.MessageFormatMarkdown, "Cluster One", updates, false)
	require.Contains(t, message, "**Environment:** Cluster One")
	require.Equal(t, 1, strings.Count(message, "Environment"))
}

func TestBuildVulnerabilitySummaryNotificationMessage_IncludesEnvironment(t *testing.T) {
	message := notifications.BuildVulnerabilitySummaryNotificationMessage(
		notifications.MessageFormatMarkdown,
		"Remote Alpha",
		"Daily Summary - 2026-01-09",
		"5 image(s) scanned",
		"7 fixable vulnerability record(s)",
		"Critical:1 High:3",
		"CVE-2025-1234",
	)

	require.Contains(t, message, "**Environment:** Remote Alpha")
	require.Equal(t, 1, strings.Count(message, "Environment"))
}

func TestBuildPruneReportNotificationMessage_IncludesEnvironment(t *testing.T) {
	message := notifications.BuildPruneReportNotificationMessage(notifications.MessageFormatMarkdown, "Cluster One", &types.PruneAllResult{
		SpaceReclaimed:           3825205248,
		ContainerSpaceReclaimed:  503316480,
		ImageSpaceReclaimed:      2449473536,
		VolumeSpaceReclaimed:     641728512,
		BuildCacheSpaceReclaimed: 230162432,
	})

	require.Contains(t, message, "**Environment:** Cluster One")
	require.Equal(t, 1, strings.Count(message, "Environment"))
}

func TestBuildAutoHealNotificationMessage_IncludesEnvironment(t *testing.T) {
	message := notifications.BuildAutoHealNotificationMessage(notifications.MessageFormatMarkdown, "Cluster One", "nginx")

	require.Contains(t, message, "**Environment:** Cluster One")
	require.Equal(t, 1, strings.Count(message, "Environment"))
}

func TestNotificationCredential_KeepsPlaintextLegacyValues(t *testing.T) {
	setupNotificationTestDB(t)

	value := "discord-webhook-token/plaintext"

	require.NoError(t, notifications.DecryptStringCredential(&value))
	require.Equal(t, "discord-webhook-token/plaintext", value)
}

func TestNotificationCredential_DecryptsEncryptedValues(t *testing.T) {
	setupNotificationTestDB(t)

	encrypted, err := crypto.Encrypt("gotify-application-token")
	require.NoError(t, err)

	require.NoError(t, notifications.DecryptStringCredential(&encrypted))
	require.Equal(t, "gotify-application-token", encrypted)
}

func TestNotificationCredential_ReturnsErrorForCorruptedCiphertext(t *testing.T) {
	setupNotificationTestDB(t)

	encrypted, err := crypto.Encrypt("gotify-application-token")
	require.NoError(t, err)

	ciphertext, err := base64.StdEncoding.DecodeString(encrypted)
	require.NoError(t, err)
	ciphertext[len(ciphertext)-1] ^= 0xff
	require.Error(t, notifications.DecryptStringCredential(new(base64.StdEncoding.EncodeToString(ciphertext))))
}

func TestNotificationCredential_LeavesEmptyValuesEmpty(t *testing.T) {
	setupNotificationTestDB(t)

	value := ""

	require.NoError(t, notifications.DecryptStringCredential(&value))
	require.Empty(t, value)
}

func TestNotificationService_CreateOrUpdateSettingsEncryptsCredentialFields(t *testing.T) {
	ctx := t.Context()
	db := setupNotificationTestDB(t)
	svc := newNotificationTestService(t, db, &config.Config{})

	_, err := svc.CreateOrUpdateSettings(ctx, notifications.NotificationProviderDiscord, true, database.JSON{
		"webhookId": "123456789",
		"token":     "discord-secret-token",
		"username":  "Arcane",
	})
	require.NoError(t, err)

	var stored NotificationSettings
	require.NoError(t, db.WithContext(ctx).Where("provider = ?", notifications.NotificationProviderDiscord).First(&stored).Error)
	require.Equal(t, "123456789", stored.Config["webhookId"])
	require.Equal(t, "Arcane", stored.Config["username"])
	require.NotEqual(t, "discord-secret-token", stored.Config["token"])

	decrypted, err := crypto.Decrypt(stored.Config["token"].(string))
	require.NoError(t, err)
	require.Equal(t, "discord-secret-token", decrypted)
}

func TestNotificationService_CreateOrUpdateSettingsValidatesFields(t *testing.T) {
	ctx := t.Context()
	svc := newNotificationTestService(t, setupNotificationTestDB(t), &config.Config{})

	tests := []struct {
		name     string
		provider notifications.NotificationProvider
		config   database.JSON
		field    string
	}{
		{"email from", notifications.NotificationProviderEmail, database.JSON{"fromAddress": "not an email", "toAddresses": []any{"ops@example.com"}}, "fromAddress"},
		{"email to", notifications.NotificationProviderEmail, database.JSON{"fromAddress": "Arcane <arcane@example.com>", "toAddresses": []any{"ops@example.com", "bad"}}, "toAddresses"},
		{"telegram topic", notifications.NotificationProviderTelegram, database.JSON{"chatIds": []any{"-100123:0"}}, "destinations"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := svc.CreateOrUpdateSettings(ctx, tt.provider, true, tt.config)
			require.ErrorIs(t, err, common.ErrValidation)
			var fieldErr *types.FieldError
			require.ErrorAs(t, err, &fieldErr)
			assert.Equal(t, tt.field, fieldErr.Field)
		})
	}

	_, err := svc.CreateOrUpdateSettings(ctx, notifications.NotificationProviderEmail, true, database.JSON{"fromAddress": "Arcane <arcane@example.com>", "toAddresses": []any{"ops@example.com"}})
	require.NoError(t, err)
	_, err = svc.CreateOrUpdateSettings(ctx, notifications.NotificationProviderTelegram, true, database.JSON{"chatIds": []any{"-100123:42", "@channel"}})
	require.NoError(t, err)
	_, err = svc.CreateOrUpdateSettings(ctx, notifications.NotificationProviderEmail, false, database.JSON{"fromAddress": ""})
	require.NoError(t, err)
}

func TestNotificationService_CreateOrUpdateSettingsPreservesStoredCredentialWhenEmpty(t *testing.T) {
	ctx := t.Context()
	db := setupNotificationTestDB(t)
	svc := newNotificationTestService(t, db, &config.Config{})

	_, err := svc.CreateOrUpdateSettings(ctx, notifications.NotificationProviderGotify, true, database.JSON{
		"host":  "gotify.example",
		"token": "initial-gotify-token",
		"title": "Initial",
	})
	require.NoError(t, err)

	_, err = svc.CreateOrUpdateSettings(ctx, notifications.NotificationProviderGotify, true, database.JSON{
		"host":  "gotify.example",
		"token": "",
		"title": "Updated",
	})
	require.NoError(t, err)

	var stored NotificationSettings
	require.NoError(t, db.WithContext(ctx).Where("provider = ?", notifications.NotificationProviderGotify).First(&stored).Error)
	require.Equal(t, "Updated", stored.Config["title"])

	decrypted, err := crypto.Decrypt(stored.Config["token"].(string))
	require.NoError(t, err)
	require.Equal(t, "initial-gotify-token", decrypted)
}

func TestNotificationService_CreateOrUpdateSettingsRejectsTargetChangeWithStoredCredential(t *testing.T) {
	ctx := t.Context()
	db := setupNotificationTestDB(t)
	svc := newNotificationTestService(t, db, &config.Config{})

	created, err := svc.CreateOrUpdateSettings(ctx, notifications.NotificationProviderGotify, true, database.JSON{
		"host":  "gotify.example",
		"port":  443,
		"token": "initial-gotify-token",
	})
	require.NoError(t, err)
	originalToken := created.Config["token"]

	_, err = svc.CreateOrUpdateSettings(ctx, notifications.NotificationProviderGotify, true, database.JSON{
		"host":  "attacker.example",
		"port":  443,
		"token": "",
	})
	require.ErrorIs(t, err, common.ErrValidation)

	var stored NotificationSettings
	require.NoError(t, db.WithContext(ctx).Where("provider = ?", notifications.NotificationProviderGotify).First(&stored).Error)
	require.Equal(t, "gotify.example", stored.Config["host"])
	require.Equal(t, originalToken, stored.Config["token"])

	updated, err := svc.CreateOrUpdateSettings(ctx, notifications.NotificationProviderGotify, true, database.JSON{
		"host":  "gotify.example",
		"port":  8443,
		"token": "",
	})
	require.NoError(t, err)
	require.Equal(t, 8443, updated.Config["port"])
	require.Equal(t, originalToken, updated.Config["token"])
}

func TestNotificationService_CreateOrUpdateSettingsClearsEmailPasswordWhenAuthModeNone(t *testing.T) {
	ctx := t.Context()
	db := setupNotificationTestDB(t)
	svc := newNotificationTestService(t, db, &config.Config{})

	_, err := svc.CreateOrUpdateSettings(ctx, notifications.NotificationProviderEmail, true, database.JSON{
		"smtpHost":     "smtp.example",
		"smtpPassword": "stale-password",
		"authMode":     "auto",
		"fromAddress":  "arcane@example.com",
	})
	require.NoError(t, err)

	_, err = svc.CreateOrUpdateSettings(ctx, notifications.NotificationProviderEmail, true, database.JSON{
		"smtpHost":     "smtp.example",
		"smtpPassword": "",
		"authMode":     string(notifications.EmailAuthModeNone),
		"fromAddress":  "arcane@example.com",
	})
	require.NoError(t, err)

	var stored NotificationSettings
	require.NoError(t, db.WithContext(ctx).Where("provider = ?", notifications.NotificationProviderEmail).First(&stored).Error)
	require.Empty(t, stored.Config["smtpPassword"])
}

func TestNotificationService_CreateOrUpdateSettingsPreservesCredentialAcrossDisable(t *testing.T) {
	ctx := t.Context()
	db := setupNotificationTestDB(t)
	svc := newNotificationTestService(t, db, &config.Config{})

	_, err := svc.CreateOrUpdateSettings(ctx, notifications.NotificationProviderGotify, true, database.JSON{
		"host":  "gotify.example",
		"token": "initial-gotify-token",
		"title": "Initial",
	})
	require.NoError(t, err)

	_, err = svc.CreateOrUpdateSettings(ctx, notifications.NotificationProviderGotify, false, database.JSON{})
	require.NoError(t, err)

	_, err = svc.CreateOrUpdateSettings(ctx, notifications.NotificationProviderGotify, true, database.JSON{
		"host":  "gotify.example",
		"token": "",
		"title": "Re-enabled",
	})
	require.NoError(t, err)

	var stored NotificationSettings
	require.NoError(t, db.WithContext(ctx).Where("provider = ?", notifications.NotificationProviderGotify).First(&stored).Error)
	require.Equal(t, "Re-enabled", stored.Config["title"])

	decrypted, err := crypto.Decrypt(stored.Config["token"].(string))
	require.NoError(t, err)
	require.Equal(t, "initial-gotify-token", decrypted)
}

func TestNotificationService_CreateOrUpdateSettingsKeepsConfigWhenDisabled(t *testing.T) {
	ctx := t.Context()
	db := setupNotificationTestDB(t)
	svc := newNotificationTestService(t, db, &config.Config{})

	_, err := svc.CreateOrUpdateSettings(ctx, notifications.NotificationProviderNtfy, true, database.JSON{
		"host":  "ntfy.example",
		"topic": "arcane",
		"events": map[string]any{
			"image_update": true,
			"prune_report": false,
		},
	})
	require.NoError(t, err)

	// Disabling submits the same config back; it must survive the toggle.
	_, err = svc.CreateOrUpdateSettings(ctx, notifications.NotificationProviderNtfy, false, database.JSON{
		"host":  "ntfy.example",
		"topic": "arcane",
		"events": map[string]any{
			"image_update": true,
			"prune_report": false,
		},
	})
	require.NoError(t, err)

	var stored NotificationSettings
	require.NoError(t, db.WithContext(ctx).Where("provider = ?", notifications.NotificationProviderNtfy).First(&stored).Error)
	require.False(t, stored.Enabled)
	require.Equal(t, "ntfy.example", stored.Config["host"])
	require.Equal(t, "arcane", stored.Config["topic"])
	events, ok := stored.Config["events"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, false, events["prune_report"])
}

func TestNotificationService_NotifyEnabledProviders_SkipsFiltersAndAggregates(t *testing.T) {
	ctx := t.Context()
	db := setupNotificationTestDB(t)
	svc := newNotificationTestService(t, db, &config.Config{})

	var webhookCalls atomic.Int32
	var cancelOnWebhook atomic.Pointer[context.CancelFunc]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookCalls.Add(1)
		if cancelWebhook := cancelOnWebhook.Load(); cancelWebhook != nil {
			(*cancelWebhook)()
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	rows := []NotificationSettings{
		{Provider: notifications.NotificationProviderDiscord, Enabled: false, Config: database.JSON{}},
		{Provider: notifications.NotificationProviderSlack, Enabled: true, Config: database.JSON{
			"events": map[string]any{string(notifications.NotificationEventPruneReport): false},
		}},
		{Provider: notifications.NotificationProviderGeneric, Enabled: true, Config: database.JSON{"webhookUrl": server.URL}},
		// An unconfigured Telegram provider fails before any network call.
		{Provider: notifications.NotificationProviderTelegram, Enabled: true, Config: database.JSON{}},
	}
	for i := range rows {
		require.NoError(t, db.WithContext(ctx).Create(&rows[i]).Error)
	}

	content := notifications.Content{Text: notifications.TextByFormat(func(notifications.MessageFormat) string { return "loop-test" })}
	target := NotificationTarget{EnvironmentID: "0", EnvironmentName: "Local Docker"}
	var progress DeliveryProgress
	delivered, err := svc.notifyEnabledProviders(ctx, target, notifications.NotificationEventPruneReport, "loop-test", database.JSON{"eventType": "prune_report"}, content, &progress)

	// Disabled and event-disabled rows are never dispatched.
	require.EqualValues(t, 1, webhookCalls.Load())
	require.Equal(t, 1, delivered)
	require.Error(t, err)
	require.Contains(t, err.Error(), "notification errors: telegram: telegram bot token not configured")

	var events []eventInternal.Event
	require.NoError(t, db.WithContext(ctx).Where("type = ?", eventInternal.EventTypeNotificationSend).Order("created_at").Find(&events).Error)
	require.Len(t, events, 2)
	require.Equal(t, eventInternal.EventSeveritySuccess, events[0].Severity)
	require.Equal(t, "Notification sent via generic", events[0].Title)
	require.Equal(t, "loop-test", events[0].Description)
	require.Equal(t, eventInternal.EventSeverityError, events[1].Severity)
	require.Equal(t, "Notification failed via telegram", events[1].Title)
	require.Contains(t, events[1].Description, "telegram bot token not configured")

	// A retry must reach the failed Telegram provider without repeating the successful webhook.
	delivered, err = svc.notifyEnabledProviders(ctx, target, notifications.NotificationEventPruneReport, "loop-test", database.JSON{"eventType": "prune_report"}, content, &progress)
	require.ErrorContains(t, err, "telegram bot token not configured")
	require.Zero(t, delivered)
	require.EqualValues(t, 1, webhookCalls.Load())

	// Completed attempts persist even when cancellation ends the caller's wait.
	sqlDB, err := db.DB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	releaseLogging := make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(releaseLogging) })
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register("block_notification_events", func(tx *gorm.DB) {
		if tx.Statement.Table == "events" {
			<-releaseLogging
		}
	}))
	canceledCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cancelOnWebhook.Store(&cancel)
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		_, _ = svc.notifyEnabledProviders(canceledCtx, target, notifications.NotificationEventPruneReport, "canceled-loop-test", nil, content, nil)
	}()
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("notification call waited for event persistence after cancellation")
	}
	releaseOnce.Do(func() { close(releaseLogging) })
	require.Eventually(t, func() bool {
		var count int64
		return db.WithContext(ctx).Model(&eventInternal.Event{}).Where("description LIKE ?", "canceled-loop-test%").Count(&count).Error == nil && count == 2
	}, time.Second, 10*time.Millisecond)
}

func TestNotificationService_DispatchNotificationForEnvironment_ResolvesTunnelSessionEnvironment(t *testing.T) {
	ctx := t.Context()
	db, svc := setupNotificationTestService(t)

	now := time.Now()
	require.NoError(t, db.WithContext(ctx).Create(&environmentInternal.Environment{
		ID: "env-agent", CreatedAt: now, UpdatedAt: &now,
		Name:    "agent-env",
		ApiUrl:  "http://agent:3553",
		Enabled: true,
	}).Error)

	// No access token involved: the environment comes from the tunnel session (#3002).
	resp, err := svc.DispatchNotificationForEnvironment(ctx, "env-agent", types.NotificationDispatchRequest{
		Kind: types.NotificationDispatchKindImageUpdate,
		ImageUpdate: &types.NotificationDispatchImageUpdate{
			ImageRef:   "nginx:latest",
			UpdateInfo: *newNotificationTestUpdateInfo(),
		},
	})
	require.NoError(t, err)
	require.Equal(t, "Notification dispatched successfully", resp.Message)

	_, err = svc.DispatchNotificationForEnvironment(ctx, "env-agent", types.NotificationDispatchRequest{Kind: "bogus"})
	require.ErrorIs(t, err, ErrUnsupportedDispatchKind)
}

func TestNotificationService_AgentDispatchRequiresTunnel(t *testing.T) {
	ctx := t.Context()
	db := setupNotificationTestDB(t)
	svc := newNotificationTestService(t, db, &config.Config{AgentEnabled: true})

	_, err := svc.dispatchNotificationToManager(ctx, types.NotificationDispatchRequest{
		Kind: types.NotificationDispatchKindImageUpdate,
		ImageUpdate: &types.NotificationDispatchImageUpdate{
			ImageRef:   "nginx:latest",
			UpdateInfo: *newNotificationTestUpdateInfo(),
		},
	})
	require.ErrorIs(t, err, agent.ErrNoActiveAgentTunnel)
}
