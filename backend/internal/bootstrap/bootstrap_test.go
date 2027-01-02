package bootstrap

import (
	"context"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"go.uber.org/fx"

	libcrypto "kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/standby"
)

func newTestSettingsModule(t *testing.T, cfg *config.Config) *settingsInternal.Module {
	t.Helper()
	return settingsInternal.New(settingsInternal.ModuleParams{
		Service: newTestSettingsService(t, cfg, settingsInternal.Env{}),
		Config:  cfg,
		MTLS:    agent.NewMTLS(agent.MTLSConfig{}),
	})
}

func newTestSettingsService(t *testing.T, cfg *config.Config, env settingsInternal.Env) *settingsInternal.SettingsService {
	t.Helper()
	db := databaseTesting.New(t)
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: cfg,
		Env:    env,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context())))
	})
	return settingsService
}

func TestApplicationOptionsValidate(t *testing.T) {
	appCtx, cancelApp := context.WithCancelCause(t.Context())
	defer cancelApp(nil)

	err := fx.ValidateApp(applicationOptions(
		appCtx,
		&config.Config{},
		settingsInternal.Env{},
		(*database.DB)(nil),
		"test-encryption-key",
		cancelApp,
		&telemetryProviders{},
		&standby.Managers{},
	))
	require.NoError(t, err)
}

func TestPrepareServerTLS_AllowsExternalMTLSTermination(t *testing.T) {
	libcrypto.InitEncryption(libcrypto.Config{
		EncryptionKey: "test-encryption-key-for-agent-mtls-32bytes-min",
		Environment:   "test",
	})

	assetsDir := t.TempDir()
	cfg := &config.Config{
		TLSEnabled:         false,
		AgentMTLSMode:      "required",
		AgentMTLSAssetsDir: assetsDir,
		EncryptionKey:      "test-encryption-key-for-agent-mtls-32bytes-min",
	}

	mtls := buildAgentRuntimeConfig(cfg, "", agent.AgentHostInfo{}).MTLS
	useTLS, tlsCertFile, tlsKeyFile, agentTLSConfig, err := prepareServerTLS(t.Context(), cfg, mtls, kvInternal.NewKVService(databaseTesting.New(t)))
	require.NoError(t, err)
	assert.False(t, useTLS)
	assert.Empty(t, tlsCertFile)
	assert.Empty(t, tlsKeyFile)
	require.NotNil(t, agentTLSConfig)
	assert.Equal(t, agent.MTLSModeRequired, mtls.Mode)
	require.FileExists(t, mtls.CAFile)
	require.FileExists(t, assetsDir+"/ca.crt")
	require.FileExists(t, assetsDir+"/ca.key")
}
