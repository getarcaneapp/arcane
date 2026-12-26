package schema

import (
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/types/v3"
)

func TestManifestEnvironmentTranslatesLegacyManifests(t *testing.T) {
	legacy := types.RecoveryManifest{
		FormatVersion: 2,
		Environment: map[string]string{
			"DATABASE_URL":              "file:/app/data/arcane.db",
			"ENCRYPTION_KEY":            "legacy-key",
			"PROJECTS_DIRECTORY":        "/legacy/projects",
			"ARCANE_PROJECTS_DIRECTORY": "/current/projects",
			"PUID":                      "1000",
		},
	}

	assert.Equal(t, map[string]string{
		"ARCANE_DATABASE_URL":       "file:/app/data/arcane.db",
		"ARCANE_ENCRYPTION_KEY":     "legacy-key",
		"PROJECTS_DIRECTORY":        "/legacy/projects",
		"ARCANE_PROJECTS_DIRECTORY": "/current/projects",
		"PUID":                      "1000",
	}, ManifestEnvironment(legacy))

	current := types.RecoveryManifest{
		FormatVersion: types.RecoveryManifestFormatVersion,
		Environment:   map[string]string{"PORT": "3552"},
	}
	assert.Equal(t, map[string]string{"PORT": "3552"}, ManifestEnvironment(current))
}

func TestCheckLegacyEnv(t *testing.T) {
	t.Setenv("PORT", "4000")
	t.Setenv("ENCRYPTION_KEY_FILE", "/run/secrets/key")
	t.Setenv("PROJECTS_DIRECTORY", "/projects")
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("ARCANE_LOG_LEVEL", "info")
	t.Setenv("ANALYTICS_DISABLED", "true")
	t.Setenv("UPDATE_CHECK_DISABLED", "true")
	t.Setenv("ARCANE_UPDATE_CHECK_ENABLED", "false")

	err := CheckLegacyEnv(t.Context())
	require.Error(t, err)
	require.ErrorContains(t, err, "rename PORT to ARCANE_PORT")
	require.ErrorContains(t, err, "rename ENCRYPTION_KEY_FILE to ARCANE_ENCRYPTION_KEY_FILE")
	require.ErrorContains(t, err, "rename PROJECTS_DIRECTORY to ARCANE_PROJECTS_DIRECTORY")
	require.ErrorContains(t, err, "replace ANALYTICS_DISABLED=true with ARCANE_ANALYTICS_ENABLED=false")
	assert.NotContains(t, err.Error(), "LOG_LEVEL")
	assert.NotContains(t, err.Error(), "UPDATE_CHECK_DISABLED")
}
