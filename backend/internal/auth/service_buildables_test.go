//go:build buildables

package auth

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/arcane/v3/buildables"
	"getarcane.dev/arcane/v3/internal/config"
)

func enableAutoLoginFeature(t *testing.T) {
	t.Helper()
	original := buildables.EnabledFeatures
	buildables.EnabledFeatures = "autologin"
	t.Cleanup(func() {
		buildables.EnabledFeatures = original
	})
}

func TestGetAutoLoginConfig_DisabledWhenLocalAuthDisabled(t *testing.T) {
	enableAutoLoginFeature(t)
	ctx := t.Context()
	db := setupAuthServiceTestDB(t)

	settingsSvc, err := newSettingsServiceForAuthTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsSvc.UpdateSetting(ctx, "authLocalEnabled", "false"))

	s := newTestAuthService(t)
	s.config = &config.Config{
		BuildablesConfig: config.BuildablesConfig{
			AutoLoginUsername: "autologinuser",
			AutoLoginPassword: "autologinpass",
		},
	}
	s.settingsService = settingsSvc

	result, err := s.GetAutoLoginConfig(ctx)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.False(t, result.Enabled, "Expected auto-login to be disabled when local auth is disabled")
	require.Empty(t, result.Username, "Expected empty username when disabled")
}
