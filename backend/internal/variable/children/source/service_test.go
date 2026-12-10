package source

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/libtnb/sqlite"
	mobyClient "github.com/moby/moby/client"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
)

func unavailableDocker(context.Context) (*mobyClient.Client, error) {
	return nil, errors.New("docker is not available in tests")
}

func serveSecrets(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/secrets" || r.Header.Get("Authorization") != "Bearer secret-token" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if _, err := w.Write([]byte(`{"DB_PASSWORD": "pw", " DB_PASSWORD ": "dup", "bad-key": "x"}`)); err != nil {
		panic(err)
	}
}

func TestSecretSource_PresetFetchesKeysForScopedEnvironment(t *testing.T) {
	ctx := t.Context()
	db, err := gorm.Open(sqlite.Open("file:secret-source-test?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&SecretSource{}, &environment.Environment{}))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	crypto.InitEncryption(crypto.Config{
		EncryptionKey: "test-encryption-key-for-testing-32bytes-min",
		Environment:   "test",
	})
	dbWrap := &database.DB{DB: db}
	require.NoError(t, dbWrap.Create(&environment.Environment{
		ID:      "1",
		Name:    "one",
		ApiUrl:  "http://one",
		Enabled: true,
	}).Error)
	server := httptest.NewServer(http.HandlerFunc(serveSecrets))
	t.Cleanup(server.Close)
	service := NewService(ServiceParams{
		DB:           dbWrap,
		HTTPClient:   server.Client(),
		DockerClient: unavailableDocker,
	})

	sourcePerms := authz.NewPermissionSet()
	sourcePerms.AddGlobal(authz.PermVariablesSourcesCreate)
	sourcePerms.AddGlobal(authz.PermVariablesSourcesUpdate)
	sourcePerms.AddGlobal(authz.PermVariablesSourcesRefresh)

	created, err := service.Create(ctx, WriteRequest{
		Permissions: sourcePerms,
		Input: types.SecretSourceInput{
			Name:           "vault",
			PresetID:       "generic-http-json",
			Inputs:         map[string]string{"baseUrl": server.URL, "endpoint": "/secrets"},
			Credentials:    map[string]string{"token": "secret-token"},
			KeyPrefix:      "APP_",
			EnvironmentIDs: []string{"1"},
		},
		Submitted: map[string]bool{
			"name":           true,
			"presetId":       true,
			"inputs":         true,
			"credentials":    true,
			"keyPrefix":      true,
			"environmentIds": true,
		},
	})
	require.NoError(t, err)
	require.Equal(t, []string{"token"}, created.CredentialKeys)
	require.Equal(t, 1, created.LastKeyCount)
	require.Equal(t, 2, created.LastSkippedKeyCount)

	containerInput := types.SecretSourceInput{
		Name:     "cli",
		PresetID: "generic-container",
		Inputs:   map[string]string{"image": "alpine:3", "command": "echo '{}'"},
	}
	containerSubmitted := map[string]bool{"name": true, "presetId": true, "inputs": true}
	_, err = service.Create(ctx, WriteRequest{
		Permissions: sourcePerms,
		Input:       containerInput,
		Submitted:   containerSubmitted,
	})
	require.ErrorIs(t, err, ErrContainerSourceDenied)

	_, err = service.Update(ctx, created.ID, WriteRequest{
		Permissions: sourcePerms,
		Input:       containerInput,
		Submitted:   containerSubmitted,
	})
	require.ErrorIs(t, err, ErrContainerSourceDenied)

	_, err = service.Test(ctx, TestRequest{
		Permissions: sourcePerms,
		Input:       types.SecretSourceTestInput{ID: created.ID, SecretSourceInput: containerInput},
		Submitted:   containerSubmitted,
	})
	require.ErrorIs(t, err, ErrContainerSourceDenied)

	defaultService := NewService(ServiceParams{DB: dbWrap, DockerClient: unavailableDocker})
	loopbackResult, err := defaultService.Test(ctx, TestRequest{
		Permissions: sourcePerms,
		Input: types.SecretSourceTestInput{
			SecretSourceInput: types.SecretSourceInput{
				PresetID: "generic-http-json",
				Inputs:   map[string]string{"baseUrl": server.URL, "endpoint": "/secrets"},
			},
		},
		Submitted: map[string]bool{"presetId": true, "inputs": true},
	})
	require.NoError(t, err)
	require.False(t, loopbackResult.Success)
	require.Contains(t, loopbackResult.Error, "Remote URL is not allowed")

	perms := authz.NewPermissionSet()
	perms.AddGlobal(authz.PermVariablesSourcesRefresh)
	preview, err := service.Test(ctx, TestRequest{
		Permissions: perms,
		Input:       types.SecretSourceTestInput{ID: created.ID},
	})
	require.NoError(t, err)
	require.True(t, preview.Success)
	require.Equal(t, []string{"APP_DB_PASSWORD"}, preview.Keys)
	require.Equal(t, 2, preview.SkippedKeyCount)

	var stored SecretSource
	require.NoError(t, db.First(&stored, "id = ?", created.ID).Error)
	require.NotContains(t, stored.Credentials, "secret-token")

	layers, err := service.EffectiveLayers(ctx, "1")
	require.NoError(t, err)
	require.Equal(t, [][]types.EnvVariable{{{
		Key:      "APP_DB_PASSWORD",
		Value:    "pw",
		NoInject: true,
	}}}, layers)

	layers, err = service.EffectiveLayers(ctx, "2")
	require.NoError(t, err)
	require.Empty(t, layers)
}
