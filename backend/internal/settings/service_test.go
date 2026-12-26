package settings

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/pkg/validation"
	"getarcane.dev/types/v3"
)

func setupSettingsTestDB(t *testing.T) *database.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&SettingVariable{}))
	return &database.DB{DB: db}
}

func newSettingsServiceForTest(t testing.TB, ctx context.Context, db *database.DB) (*SettingsService, error) {
	t.Helper()
	crypto.InitEncryption(crypto.Config{Environment: "development"})
	env, err := LoadEnv()
	require.NoError(t, err)
	cfg, err := config.Load()
	require.NoError(t, err)
	svc, err := NewSettingsService(SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: cfg,
		Env:    env,
	})
	if err == nil {
		t.Cleanup(func() { require.NoError(t, svc.Stop(context.WithoutCancel(t.Context()))) })
	}
	return svc, err
}

func waitForSettingsNotifications(t *testing.T, svc *SettingsService) {
	t.Helper()
	done := make(chan struct{})
	svc.writes.Lock()
	err := svc.enqueueEffect(func() { close(done) })
	svc.writes.Unlock()
	require.NoError(t, err)
	<-done
}

func TestSettingsServiceUpdateSettingsRejectsOIDCIssuerChangeWithStoredSecret(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)
	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, svc.UpdateSetting(ctx, "oidcIssuerUrl", "https://issuer.example.com"))
	require.NoError(t, svc.UpdateSetting(ctx, "oidcClientSecret", "old-client-secret"))

	err = svc.UpdateSettings(ctx, types.SettingsUpdate{
		"oidcIssuerUrl": "https://attacker.example.com",
	})
	require.ErrorIs(t, err, common.ErrValidation)

	current := svc.GetSettingsConfig()
	require.Equal(t, "https://issuer.example.com", current.OidcIssuerUrl.Value)
	require.Equal(t, "old-client-secret", current.OidcClientSecret.Value)
}

func TestSettingsServiceUpdateSettingsRejectsDisablingEveryLoginMethod(t *testing.T) {
	ctx := t.Context()
	svc, err := newSettingsServiceForTest(t, ctx, setupSettingsTestDB(t))
	require.NoError(t, err)

	err = svc.UpdateSettings(ctx, types.SettingsUpdate{"authLocalEnabled": "false"})
	require.ErrorIs(t, err, common.ErrValidation)
	fieldErr, ok := errors.AsType[*types.FieldError](err)
	require.True(t, ok)
	require.Equal(t, "authLocalEnabled", fieldErr.Field)
	require.Equal(t, "true", svc.GetSettingsConfig().AuthLocalEnabled.Value)

	require.NoError(t, svc.UpdateSettings(ctx, types.SettingsUpdate{
		"oidcEnabled":      "true",
		"oidcClientId":     "arcane",
		"oidcClientSecret": "secret",
		"oidcIssuerUrl":    "https://issuer.example.com",
		"authLocalEnabled": "false",
	}))
	require.Equal(t, "false", svc.GetSettingsConfig().AuthLocalEnabled.Value)

	err = svc.UpdateSettings(ctx, types.SettingsUpdate{"oidcEnabled": "false"})
	require.ErrorIs(t, err, common.ErrValidation)
	fieldErr, ok = errors.AsType[*types.FieldError](err)
	require.True(t, ok)
	require.Equal(t, "oidcEnabled", fieldErr.Field)
	require.Equal(t, "true", svc.GetSettingsConfig().OidcEnabled.Value)

	require.NoError(t, svc.UpdateSettings(ctx, types.SettingsUpdate{
		"oidcEnabled":      "false",
		"authLocalEnabled": "true",
	}))
	require.Equal(t, "true", svc.GetSettingsConfig().AuthLocalEnabled.Value)
	require.Equal(t, "false", svc.GetSettingsConfig().OidcEnabled.Value)
}

func TestSettingsServiceUpdateSettingsLdapValidation(t *testing.T) {
	ctx := t.Context()
	svc, err := newSettingsServiceForTest(t, ctx, setupSettingsTestDB(t))
	require.NoError(t, err)

	err = svc.UpdateSettings(ctx, types.SettingsUpdate{
		"ldapEnabled": "true",
		"ldapUrl":     "ldaps://ldap.example.com",
	})
	require.ErrorIs(t, err, common.ErrValidation)
	fieldErr, ok := errors.AsType[*types.FieldError](err)
	require.True(t, ok)
	require.Equal(t, "ldapBindDn", fieldErr.Field)
	require.Equal(t, "false", svc.GetSettingsConfig().LdapEnabled.Value)

	require.NoError(t, svc.UpdateSettings(ctx, types.SettingsUpdate{
		"ldapEnabled":                       "true",
		"ldapUrl":                           "ldaps://ldap.example.com",
		"ldapBindDn":                        "cn=arcane,dc=example,dc=com",
		"ldapBindPassword":                  "bind-secret",
		"ldapBase":                          "dc=example,dc=com",
		"ldapAttributeUserUniqueIdentifier": "entryUUID",
		"ldapAttributeUserUsername":         "uid",
		"authLocalEnabled":                  "false",
	}))
	require.Equal(t, "false", svc.GetSettingsConfig().AuthLocalEnabled.Value)

	err = svc.UpdateSettings(ctx, types.SettingsUpdate{"ldapEnabled": "false"})
	require.ErrorIs(t, err, common.ErrValidation)
	fieldErr, ok = errors.AsType[*types.FieldError](err)
	require.True(t, ok)
	require.Equal(t, "ldapEnabled", fieldErr.Field)

	err = svc.UpdateSettings(ctx, types.SettingsUpdate{"ldapUrl": "ldaps://attacker.example.com"})
	require.ErrorIs(t, err, common.ErrValidation)
	require.Equal(t, "ldaps://ldap.example.com", svc.GetSettingsConfig().LdapUrl.Value)

	require.NoError(t, svc.UpdateSettings(ctx, types.SettingsUpdate{
		"ldapUrl":          "ldaps://replacement.example.com",
		"ldapBindPassword": "new-bind-secret",
	}))
	require.Equal(t, "ldaps://replacement.example.com", svc.GetSettingsConfig().LdapUrl.Value)
}

func TestSettingsServiceUpdateSettingsRejectsDisablingLocalAuthWhenEnvLocksOIDCOff(t *testing.T) {
	t.Setenv("ARCANE_OIDC_ENABLED", "false")

	ctx := t.Context()
	svc, err := newSettingsServiceForTest(t, ctx, setupSettingsTestDB(t))
	require.NoError(t, err)

	err = svc.UpdateSettings(ctx, types.SettingsUpdate{
		"oidcEnabled":      "true",
		"authLocalEnabled": "false",
	})
	require.ErrorIs(t, err, common.ErrValidation)
	fieldErr, ok := errors.AsType[*types.FieldError](err)
	require.True(t, ok)
	require.Equal(t, "authLocalEnabled", fieldErr.Field)
	require.Equal(t, "true", svc.GetSettingsConfig().AuthLocalEnabled.Value)
}

func TestSettingsServiceValidateScope(t *testing.T) {
	ctx := t.Context()
	svc, err := newSettingsServiceForTest(t, ctx, setupSettingsTestDB(t))
	require.NoError(t, err)

	tests := []struct {
		name    string
		scope   SettingScope
		key     string
		wantErr bool
	}{
		{name: "environment key in environment scope", scope: SettingScopeEnvironment, key: "dockerApiTimeout"},
		{name: "manager key in environment scope", scope: SettingScopeEnvironment, key: "analyticsEnabled", wantErr: true},
		{name: "auth key in manager scope", scope: SettingScopeManager, key: "oidcEnabled", wantErr: true},
		{name: "environment key in manager scope", scope: SettingScopeManager, key: "dockerApiTimeout", wantErr: true},
		{name: "auth key in authentication scope", scope: SettingScopeAuthentication, key: "oidcMergeAccounts"},
		{name: "manager key in authentication scope", scope: SettingScopeAuthentication, key: "analyticsEnabled", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scopeErr := svc.ValidateScope(tt.scope, types.SettingsUpdate{tt.key: "x"})
			if !tt.wantErr {
				require.NoError(t, scopeErr)
				return
			}
			require.ErrorIs(t, scopeErr, common.ErrValidation)
			fieldErr, ok := errors.AsType[*types.FieldError](scopeErr)
			require.True(t, ok)
			require.Equal(t, tt.key, fieldErr.Field)
		})
	}
}

func TestSettingsServiceSettingsSnapshotFiltersByScope(t *testing.T) {
	ctx := t.Context()
	svc, err := newSettingsServiceForTest(t, ctx, setupSettingsTestDB(t))
	require.NoError(t, err)

	keys := func(scope SettingScope) []string {
		out := []string{}
		for _, state := range svc.SettingsSnapshot(SettingVisibilityAll, scope).Settings {
			require.Equal(t, string(scope), state.Scope, state.Key)
			out = append(out, state.Key)
		}
		return out
	}

	authentication := keys(SettingScopeAuthentication)
	require.Subset(t, authentication, []string{"authLocalEnabled", "authSessionTimeout", "oidcEnabled", "oidcClientSecret", "oidcMergeAccounts"})
	require.NotContains(t, authentication, "analyticsEnabled")

	manager := keys(SettingScopeManager)
	require.Subset(t, manager, []string{"analyticsEnabled", "updateCheckEnabled", "apnsEnabled", "experimentalFeaturesEnabled"})
	require.NotContains(t, manager, "oidcEnabled")
	require.NotContains(t, manager, "dockerHost")

	environment := keys(SettingScopeEnvironment)
	require.Subset(t, environment, []string{"dockerHost", "dockerApiTimeout", "depotToken", "projectsDirectory"})
	require.NotContains(t, environment, "analyticsEnabled")
	require.NotContains(t, environment, "authLocalEnabled")
}

func TestSettingsServiceUpdateSettingsRejectsTrivyServerChangeWithStoredToken(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)
	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, svc.UpdateSetting(ctx, "trivyServerUrl", "https://trivy.example.com"))
	require.NoError(t, svc.UpdateSetting(ctx, "trivyServerToken", "old-trivy-token"))

	err = svc.UpdateSettings(ctx, types.SettingsUpdate{
		"trivyServerUrl": "https://attacker.example.com",
	})
	require.ErrorIs(t, err, common.ErrValidation)

	current := svc.GetSettingsConfig()
	require.Equal(t, "https://trivy.example.com", current.TrivyServerUrl.Value)
	require.Equal(t, "old-trivy-token", current.TrivyServerToken.Value)
}

func TestSettingsServiceUpdateSettingsDropsStoredTrivyTokenOnBlankReentry(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)
	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, svc.UpdateSetting(ctx, "trivyServerUrl", "https://trivy.example.com"))
	require.NoError(t, svc.UpdateSetting(ctx, "trivyServerToken", "old-trivy-token"))

	err = svc.UpdateSettings(ctx, types.SettingsUpdate{
		"trivyServerUrl":   "https://attacker.example.com",
		"trivyServerToken": " ",
	})
	require.NoError(t, err)

	current := svc.GetSettingsConfig()
	require.Equal(t, "https://attacker.example.com", current.TrivyServerUrl.Value)
	require.Empty(t, strings.TrimSpace(current.TrivyServerToken.Value))
}

func TestSettingsService_PruneUnknownSettings_RemovesStaleKeys(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)
	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	require.NoError(t, svc.UpdateSetting(ctx, "projectsDirectory", "/tmp/projects"))
	require.NoError(t, svc.UpdateSetting(ctx, "encryptionKey", "test-encryption-key"))
	require.NoError(t, svc.UpdateSetting(ctx, "unknownKey", "value"))

	require.NoError(t, svc.PruneUnknownSettings(ctx))

	var sv SettingVariable
	err = svc.db.WithContext(ctx).Where("key = ?", "unknownKey").First(&sv).Error
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)

	var sv2 SettingVariable
	err = svc.db.WithContext(ctx).Where("key = ?", "projectsDirectory").First(&sv2).Error
	require.NoError(t, err)

	var sv3 SettingVariable
	err = svc.db.WithContext(ctx).Where("key = ?", "encryptionKey").First(&sv3).Error
	require.NoError(t, err)
}

func TestSettingsService_GetSettings_EnvDockerAPITimeoutSeedsOperationTimeouts(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)
	t.Setenv("ARCANE_DOCKER_API_TIMEOUT", "120")
	require.NoError(t, db.Create(&SettingVariable{Key: "imageOperationTimeout", Value: "45"}).Error)

	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	settingsCfg := svc.GetSettingsConfig()
	require.Equal(t, 120, settingsCfg.ContainerOperationTimeout.AsInt())
	require.Equal(t, 45, settingsCfg.ImageOperationTimeout.AsInt())
	require.Equal(t, 300, settingsCfg.GitSyncTimeout.AsInt())
}

func TestSettingsService_SnapshotSources(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)
	t.Setenv("ARCANE_TRIVY_NETWORK", "arcane-external")
	require.NoError(t, db.Create(&SettingVariable{Key: "baseServerUrl", Value: "https://db.example"}).Error)
	require.NoError(t, db.Create(&SettingVariable{Key: "trivyNetwork", Value: "db-network"}).Error)

	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	_, byKey := settingsFields()
	sources := svc.snapshot.Load().sources
	require.Equal(t, SourceDefault, sources[byKey["defaultShell"].position])
	require.Equal(t, SourceDB, sources[byKey["baseServerUrl"].position])
	require.Equal(t, SourceEnv, sources[byKey["trivyNetwork"].position])
	require.Equal(t, "/bin/sh", svc.GetStringSetting(ctx, "defaultShell"))
	require.Equal(t, "https://db.example", svc.GetStringSetting(ctx, "baseServerUrl"))
	require.Equal(t, "arcane-external", svc.GetStringSetting(ctx, "trivyNetwork"))
}

func TestSettingsService_InvalidStoredValueFallsBackToDefault(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)
	require.NoError(t, db.Create(&SettingVariable{Key: "autoHealInterval", Value: "not a cron"}).Error)
	require.NoError(t, db.Create(&SettingVariable{Key: "enableGravatar", Value: "yes"}).Error)

	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	_, byKey := settingsFields()
	require.Equal(t, SourceDefault, svc.snapshot.Load().sources[byKey["autoHealInterval"].position])
	require.Equal(t, "*/5 * * * *", svc.GetStringSetting(ctx, "autoHealInterval"))
	require.False(t, svc.GetBoolSetting(ctx, "enableGravatar"))
}

func TestSettingsService_EnvLockRejectsChangesAndAllowsSameValue(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)
	t.Setenv("ARCANE_OIDC_MERGE_ACCOUNTS", "false")

	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	locked, reason := svc.IsLocked("oidcMergeAccounts")
	require.True(t, locked)
	require.Equal(t, LockReasonEnv, reason)
	locked, _ = svc.IsLocked("authSessionTimeout")
	require.False(t, locked)
	locked, _ = svc.IsLocked("instanceId")
	require.False(t, locked)

	err = svc.UpdateSettings(ctx, types.SettingsUpdate{"oidcMergeAccounts": "true"})
	require.ErrorIs(t, err, common.ErrValidation)
	require.ErrorContains(t, err, "ARCANE_OIDC_MERGE_ACCOUNTS")

	err = svc.UpdateSettings(ctx, types.SettingsUpdate{
		"oidcMergeAccounts":  "false",
		"authSessionTimeout": "120",
	})
	require.NoError(t, err)
	require.Equal(t, 120, svc.GetIntSetting(ctx, "authSessionTimeout"))

	var count int64
	require.NoError(t, db.Model(&SettingVariable{}).Where("key = ?", "oidcMergeAccounts").Count(&count).Error)
	require.Zero(t, count)
}

func TestSettingsService_ReadOnlyGate(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)
	t.Setenv("ARCANE_UI_CONFIGURATION_DISABLED", "true")
	t.Setenv("ARCANE_TRIVY_NETWORK", "arcane-external")

	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	locked, reason := svc.IsLocked("baseServerUrl")
	require.True(t, locked)
	require.Equal(t, LockReasonReadOnly, reason)
	_, reason = svc.IsLocked("trivyNetwork")
	require.Equal(t, LockReasonEnv, reason)

	err = svc.UpdateSettings(ctx, types.SettingsUpdate{"baseServerUrl": "https://changed.example"})
	require.ErrorIs(t, err, common.ErrValidation)
	require.ErrorContains(t, err, "UI configuration is disabled")
	err = svc.UpdateSettingValues(ctx, []types.SettingUpdate{{Key: "pollingInterval", Value: "*/10 * * * *"}})
	require.ErrorIs(t, err, common.ErrValidation)

	err = svc.UpdateSettings(ctx, types.SettingsUpdate{"baseServerUrl": "http://localhost"})
	require.NoError(t, err)
}

func TestSettingsService_PasswordPolicy(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)
	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	require.Equal(t, validation.PasswordPolicy{
		MinLength:        12,
		RequireUppercase: true,
		RequireLowercase: true,
		RequireNumber:    true,
		RequireSymbol:    true,
	}, svc.GetSettingsConfig().PasswordPolicy())

	require.ErrorIs(t, svc.UpdateSetting(ctx, "authPasswordMinLength", "7"), common.ErrValidation)
	require.ErrorIs(t, svc.UpdateSetting(ctx, "authPasswordMinLength", "129"), common.ErrValidation)
	require.ErrorIs(t, svc.UpdateSetting(ctx, "authPasswordRequireSymbol", "maybe"), common.ErrValidation)

	require.NoError(t, svc.UpdateSettings(ctx, types.SettingsUpdate{
		"authPasswordMinLength":        "16",
		"authPasswordRequireUppercase": "false",
		"authPasswordRequireSymbol":    "false",
	}))
	require.Equal(t, validation.PasswordPolicy{
		MinLength:        16,
		RequireLowercase: true,
		RequireNumber:    true,
	}, svc.GetSettingsConfig().PasswordPolicy())
}

func TestSettingsService_UpdateSettingRejectsInvalidCronBeforePersistence(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)
	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	require.NoError(t, svc.UpdateSetting(ctx, "pollingInterval", "*/5 * * * *"))
	require.Error(t, svc.UpdateSetting(ctx, "pollingInterval", "not a cron schedule"))
	require.Error(t, svc.UpdateSetting(ctx, "pollingInterval", "0 */5 * * * *"))
	// The scheduler prepends CRON_TZ=, so a TZ= prefix becomes six fields and fails to install.
	require.Error(t, svc.UpdateSetting(ctx, "pollingInterval", "TZ=Europe/Berlin 0 3 * * *"))
	require.Error(t, svc.UpdateSetting(ctx, "pollingInterval", "@daily "))

	var setting SettingVariable
	require.NoError(t, svc.db.WithContext(ctx).Where("key = ?", "pollingInterval").First(&setting).Error)
	require.Equal(t, "*/5 * * * *", setting.Value)
}

func TestSettingsServiceActorPublishesSnapshotBeforeAsynchronousNotification(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)
	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	callbackStarted := make(chan string, 1)
	releaseCallback := make(chan struct{})
	svc.SubscribeSettingsChanges([]string{"baseServerUrl"}, func(_ []types.SettingUpdate) {
		callbackStarted <- svc.GetSettingsConfig().BaseServerURL.Value
		<-releaseCallback
	})

	updateResult := make(chan error, 1)
	go func() {
		updateErr := svc.UpdateSettings(ctx, types.SettingsUpdate{"baseServerUrl": "https://actor.example"})
		updateResult <- updateErr
	}()

	require.Equal(t, "https://actor.example", <-callbackStarted)
	require.NoError(t, <-updateResult)

	secondUpdate := make(chan error, 1)
	go func() {
		updateErr := svc.UpdateSettings(ctx, types.SettingsUpdate{"projectsDirectory": t.TempDir()})
		secondUpdate <- updateErr
	}()
	require.NoError(t, <-secondUpdate)
	close(releaseCallback)
}

func TestSettingsServiceActorDoesNotPublishSensitiveValues(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)
	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	var calls atomic.Int32
	svc.SubscribeSettingsChanges([]string{"oidcClientSecret"}, func([]types.SettingUpdate) {
		calls.Add(1)
	})
	err = svc.UpdateSettings(ctx, types.SettingsUpdate{"oidcClientSecret": "should-not-leave-settings-service"})
	require.NoError(t, err)
	waitForSettingsNotifications(t, svc)
	require.Zero(t, calls.Load())
}

func TestResolveEncryptionKey(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)
	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	envKey, err := ResolveEncryptionKey(ctx, db, &config.Config{EncryptionKey: "env-key", Environment: config.AppEnvironmentDevelopment})
	require.NoError(t, err)
	require.Equal(t, "env-key", envKey)

	prodKey, err := ResolveEncryptionKey(ctx, db, &config.Config{Environment: config.AppEnvironmentProduction})
	require.NoError(t, err)
	require.Empty(t, prodKey)
	require.Zero(t, db.WithContext(ctx).Where("key = ?", "encryptionKey").Find(&[]SettingVariable{}).RowsAffected)

	k1, err := ResolveEncryptionKey(ctx, db, &config.Config{Environment: config.AppEnvironmentDevelopment})
	require.NoError(t, err)
	require.NotEmpty(t, k1)

	k2, err := ResolveEncryptionKey(ctx, db, &config.Config{AgentEnabled: true, Environment: config.AppEnvironmentProduction})
	require.NoError(t, err)
	require.Equal(t, k1, k2, "encryption key should be stable between calls")

	var sv SettingVariable
	require.NoError(t, svc.db.WithContext(ctx).Where("key = ?", "encryptionKey").First(&sv).Error)
	require.Equal(t, k1, sv.Value)
	crypto.InitEncryption(crypto.Config{EncryptionKey: k1, Environment: "development"})

	browserKey1, err := svc.EnsureBrowserSessionSigningKey(ctx)
	require.NoError(t, err)
	require.Len(t, browserKey1, browserSessionSigningKeySize)
	browserKey2, err := svc.EnsureBrowserSessionSigningKey(ctx)
	require.NoError(t, err)
	require.Equal(t, browserKey1, browserKey2, "browser signing key should be stable between calls")

	var browserSetting SettingVariable
	require.NoError(t, svc.db.WithContext(ctx).Where("key = ?", "browserSessionSigningKey").First(&browserSetting).Error)
	require.NotEmpty(t, browserSetting.Value)
	require.NotEqual(t, base64.StdEncoding.EncodeToString(browserKey1), browserSetting.Value)
}

func TestSettingsService_SettingsSnapshot(t *testing.T) {
	t.Setenv("DOCKER_HOST", "tcp://env-docker:2375")

	ctx := t.Context()
	svc, err := newSettingsServiceForTest(t, ctx, setupSettingsTestDB(t))
	require.NoError(t, err)
	require.NoError(t, svc.UpdateSettings(ctx, types.SettingsUpdate{
		"baseServerUrl":    "https://arcane.example",
		"oidcClientSecret": "client-secret",
	}))

	snapshot := svc.SettingsSnapshot(SettingVisibilityAll)
	states := make(map[string]types.SettingState, len(snapshot.Settings))
	for _, state := range snapshot.Settings {
		states[state.Key] = state
	}

	require.False(t, snapshot.ReadOnly)
	require.Equal(t, types.SettingState{
		Key:        "dockerHost",
		Value:      "tcp://env-docker:2375",
		Type:       "text",
		Default:    "unix:///var/run/docker.sock",
		Source:     string(SourceEnv),
		Locked:     true,
		LockReason: string(LockReasonEnv),
		Scope:      "environment",
		EnvName:    "DOCKER_HOST",
	}, states["dockerHost"])
	require.Equal(t, types.SettingState{
		Key:     "baseServerUrl",
		Value:   "https://arcane.example",
		Type:    "text",
		Default: "http://localhost",
		Source:  string(SourceDB),
		Scope:   "environment",
		EnvName: "ARCANE_BASE_SERVER_URL",
	}, states["baseServerUrl"])
	require.Equal(t, types.SettingState{
		Key:       "oidcClientSecret",
		Value:     redactionMask,
		Type:      "password",
		Source:    string(SourceDB),
		Sensitive: true,
		Scope:     "authentication",
		EnvName:   "ARCANE_OIDC_CLIENT_SECRET",
	}, states["oidcClientSecret"])
	require.Equal(t, string(SourceDefault), states["defaultShell"].Source)
	require.NotContains(t, states, "agentToken")
	require.NotContains(t, states, "notificationsCategory")

	nonAdminKeys := []string{}
	for _, state := range svc.SettingsSnapshot(SettingVisibilityNonAdmin).Settings {
		nonAdminKeys = append(nonAdminKeys, state.Key)
	}
	require.Contains(t, nonAdminKeys, "dockerHost")
	require.Subset(t, nonAdminKeys, []string{"authPasswordMinLength", "authPasswordRequireSymbol", "baseServerUrl", "buildProvider", "defaultShell", "lifecycleEnabled"})
	require.NotContains(t, nonAdminKeys, "depotToken")
	require.NotContains(t, nonAdminKeys, "oidcClientSecret")
}

func TestSettingsService_UpdateSettings_MaskedAndInternalKeys(t *testing.T) {
	ctx := t.Context()
	svc, err := newSettingsServiceForTest(t, ctx, setupSettingsTestDB(t))
	require.NoError(t, err)
	require.NoError(t, svc.UpdateSettings(ctx, types.SettingsUpdate{"depotToken": "depot-secret"}))

	require.NoError(t, svc.UpdateSettings(ctx, types.SettingsUpdate{
		"depotToken":     redactionMask,
		"depotProjectId": "project",
	}))
	require.Equal(t, "depot-secret", svc.GetSettingsConfig().DepotToken.Value)
	require.Equal(t, "project", svc.GetSettingsConfig().DepotProjectId.Value)

	for _, key := range []string{"agentToken", "notARealSetting"} {
		err = svc.UpdateSettings(ctx, types.SettingsUpdate{key: "value"})
		require.ErrorIs(t, err, common.ErrValidation)
		fieldErr, ok := errors.AsType[*types.FieldError](err)
		require.True(t, ok)
		require.Equal(t, key, fieldErr.Field)
	}
}

func TestSettingsService_LoadDatabaseSettings_InternalKeys_EnvMode(t *testing.T) {
	t.Setenv("ARCANE_UI_CONFIGURATION_DISABLED", "true")

	ctx := t.Context()
	db := setupSettingsTestDB(t)

	internalKey := "instanceId"
	internalVal := "test-instance-id"
	require.NoError(t, db.DB.Create(&SettingVariable{Key: internalKey, Value: internalVal}).Error)

	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	require.NoError(t, svc.LoadDatabaseSettings(ctx))

	cfg := svc.GetSettingsConfig()
	// Should have loaded the internal setting from DB even in env mode
	require.Equal(t, internalVal, cfg.InstanceID.Value)
}

func TestSettingsService_NormalizeProjectsDirectory_ConvertsRelativeToAbsolute(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)
	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	require.NoError(t, svc.UpdateSetting(ctx, "projectsDirectory", "data/projects"))

	err = svc.NormalizeProjectsDirectory(ctx)
	require.NoError(t, err)

	var setting SettingVariable
	require.NoError(t, svc.db.WithContext(ctx).Where("key = ?", "projectsDirectory").First(&setting).Error)

	expectedPath, _ := filepath.Abs("data/projects")
	require.Equal(t, expectedPath, setting.Value)
	require.True(t, filepath.IsAbs(setting.Value), "path should be absolute")
}

func TestSettingsService_FeaturePersistenceAndEnvironmentIsolation(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)
	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	other, err := newSettingsServiceForTest(t, ctx, setupSettingsTestDB(t))
	require.NoError(t, err)

	var notifications int
	unsubscribe := svc.SubscribeSettingsChanges([]string{types.FeatureVulnerabilityManagementSettingKey}, func([]types.SettingUpdate) { notifications++ })
	defer unsubscribe()
	scheduled := "true"
	ignore := "CVE-2026-12345"
	require.NoError(t, svc.UpdateSetting(ctx, "trivyIgnore", ignore))
	err = svc.UpdateSettings(ctx, types.SettingsUpdate{"vulnerabilityScanEnabled": scheduled})
	require.NoError(t, err)
	disabled := "false"
	err = svc.UpdateSettings(ctx, types.SettingsUpdate{"featureVulnerabilityManagementEnabled": disabled})
	require.NoError(t, err)
	waitForSettingsNotifications(t, svc)
	require.Equal(t, 1, notifications)
	require.False(t, svc.IsFeatureEnabled(ctx, types.FeatureVulnerabilityManagement))
	require.True(t, other.IsFeatureEnabled(ctx, types.FeatureVulnerabilityManagement))
	err = svc.RequireFeature(ctx, types.FeatureVulnerabilityManagement)
	require.ErrorIs(t, err, common.ErrFeatureDisabled)
	require.ErrorIs(t, err, common.ErrForbidden)
	require.Contains(t, err.Error(), string(types.FeatureVulnerabilityManagement))
	apiErr := common.ToAPIError(err)
	require.Equal(t, http.StatusForbidden, apiErr.HTTPStatus())
	require.Equal(t, common.APIErrorCodeFeatureDisabled, apiErr.Code)

	reloaded, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.False(t, reloaded.IsFeatureEnabled(ctx, types.FeatureVulnerabilityManagement))
	enabled := "true"
	err = svc.UpdateSettings(ctx, types.SettingsUpdate{"featureVulnerabilityManagementEnabled": enabled})
	require.NoError(t, err)
	require.True(t, svc.IsFeatureEnabled(ctx, types.FeatureVulnerabilityManagement))
	cfg := svc.GetSettingsConfig()
	require.Equal(t, scheduled, cfg.VulnerabilityScanEnabled.Value)
	require.Equal(t, ignore, cfg.TrivyIgnore.Value)
}

func TestSettingsServiceEncryptsSensitiveSettingsAtRest(t *testing.T) {
	t.Setenv("ARCANE_DEPOT_TOKEN", "")
	ctx := t.Context()
	db := setupSettingsTestDB(t)
	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	require.NoError(t, svc.UpdateSetting(ctx, "oidcClientSecret", "client-secret"))
	var stored SettingVariable
	require.NoError(t, db.WithContext(ctx).Where("key = ?", "oidcClientSecret").First(&stored).Error)
	require.NotEqual(t, "client-secret", stored.Value)
	require.Equal(t, "client-secret", svc.GetSettingsConfig().OidcClientSecret.Value)

	hexToken := strings.Repeat("0123456789abcdef", 4)
	require.NoError(t, db.WithContext(ctx).Save(&SettingVariable{Key: "trivyServerToken", Value: "legacy-token"}).Error)
	require.NoError(t, db.WithContext(ctx).Save(&SettingVariable{Key: "depotToken", Value: hexToken}).Error)
	require.NoError(t, svc.EncryptStoredSensitiveSettings(ctx))
	var storedToken, storedHexToken SettingVariable
	require.NoError(t, db.WithContext(ctx).Where("key = ?", "trivyServerToken").First(&storedToken).Error)
	require.NoError(t, db.WithContext(ctx).Where("key = ?", "depotToken").First(&storedHexToken).Error)
	require.NotEqual(t, "legacy-token", storedToken.Value)
	require.NotEqual(t, hexToken, storedHexToken.Value)
	require.Equal(t, "legacy-token", svc.GetSettingsConfig().TrivyServerToken.Value)
	require.Equal(t, hexToken, svc.GetSettingsConfig().DepotToken.Value)

	var rerunClientSecret SettingVariable
	require.NoError(t, db.WithContext(ctx).Where("key = ?", "oidcClientSecret").First(&rerunClientSecret).Error)
	require.Equal(t, stored.Value, rerunClientSecret.Value)
}

func TestSettingsServiceEncryptsStoredSensitiveSettingsOnlyOnce(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)
	svc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	require.NoError(t, svc.EncryptStoredSensitiveSettings(ctx))
	var marker SettingVariable
	require.NoError(t, db.WithContext(ctx).Where("key = ?", "sensitiveSettingsEncrypted").First(&marker).Error)
	require.Equal(t, "true", marker.Value)

	otherKey, err := crypto.GenerateKey()
	require.NoError(t, err)
	otherEncryptor, err := crypto.New(crypto.Keys{Primary: otherKey})
	require.NoError(t, err)
	foreignCiphertext, err := otherEncryptor.Encrypt("secret-from-another-key")
	require.NoError(t, err)

	require.NoError(t, db.WithContext(ctx).Save(&SettingVariable{Key: "depotToken", Value: foreignCiphertext}).Error)
	require.NoError(t, svc.EncryptStoredSensitiveSettings(ctx))

	var stored SettingVariable
	require.NoError(t, db.WithContext(ctx).Where("key = ?", "depotToken").First(&stored).Error)
	require.Equal(t, foreignCiphertext, stored.Value)
}

func TestSettingsServiceUpdateSettingsValidatesProjectsDirectories(t *testing.T) {
	ctx := t.Context()
	svc, err := newSettingsServiceForTest(t, ctx, setupSettingsTestDB(t))
	require.NoError(t, err)
	primary, templates, extra := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "not-created")
	require.NoError(t, svc.UpdateSetting(ctx, "projectsDirectory", primary))
	require.NoError(t, svc.UpdateSetting(ctx, "templatesDirectory", templates))

	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{name: "inside primary", value: `[{"path":"` + filepath.Join(primary, "nested") + `","enabled":true}]`, wantErr: true},
		{name: "contains primary", value: `[{"path":"` + filepath.Dir(primary) + `","enabled":false}]`, wantErr: true},
		{name: "inside templates", value: `[{"path":"` + filepath.Join(templates, "nested") + `","enabled":true}]`, wantErr: true},
		{name: "not json", value: `nope`, wantErr: true},
		{name: "disjoint missing directory", value: `[{"path":"` + extra + `","enabled":true}]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			updateErr := svc.UpdateSettings(ctx, types.SettingsUpdate{"projectsDirectories": tt.value})
			if !tt.wantErr {
				require.NoError(t, updateErr)
				return
			}
			require.ErrorIs(t, updateErr, common.ErrValidation)
			var fieldErr *types.FieldError
			require.ErrorAs(t, updateErr, &fieldErr)
			require.Equal(t, "projectsDirectories", fieldErr.Field)
		})
	}

	entries, err := svc.ProjectsDirectories()
	require.NoError(t, err)
	require.Equal(t, []types.ProjectsDirectoryEntry{{Path: extra, Enabled: true}}, entries)
	require.DirNotExists(t, extra)

	err = svc.UpdateSettings(ctx, types.SettingsUpdate{"projectsDirectory": filepath.Join(extra, "primary")})
	require.ErrorIs(t, err, common.ErrValidation)
	require.DirNotExists(t, extra)
}
