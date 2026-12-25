package settings

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/pkg/agent"
)

func TestSettingsHandlerRuntimeSettings(t *testing.T) {
	settingsService, err := newSettingsServiceForTest(t, t.Context(), setupSettingsTestDB(t))
	require.NoError(t, err)
	handler := &SettingsHandler{
		settingsService: settingsService,
		cfg: &config.Config{
			UIConfigurationDisabled: true,
			BackupVolumeName:        "custom-backups",
		},
		mtls: agent.NewMTLS(agent.MTLSConfig{}),
	}

	publicRuntime := handler.runtimeSettings(t.Context(), false)
	require.Empty(t, publicRuntime.BackupVolumeName)
	require.False(t, publicRuntime.DepotConfigured)

	authenticatedRuntime := handler.runtimeSettings(t.Context(), true)
	require.Equal(t, "custom-backups", authenticatedRuntime.BackupVolumeName)
	require.False(t, authenticatedRuntime.AgentMTLSManagerCAAvailable)
}
