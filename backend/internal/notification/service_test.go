package notification

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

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
	"getarcane.dev/arcane/v3/pkg/notifications"
	"getarcane.dev/types/v3"
)

func setupNotificationTestDB(t *testing.T) *database.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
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

func TestNotificationCredential_KeepsPlaintextLegacyValues(t *testing.T) {
	setupNotificationTestDB(t)

	value := "discord-webhook-token/plaintext"

	require.NoError(t, notifications.DecryptStringCredential(&value))
	require.Equal(t, "discord-webhook-token/plaintext", value)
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
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookCalls.Add(1)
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
	require.NoError(t, db.WithContext(ctx).Where("type = ?", eventInternal.EventTypeNotificationSend).Order("title DESC").Find(&events).Error)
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
}
