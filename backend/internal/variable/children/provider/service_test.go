package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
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

func TestProvider_PresetFetchesKeysForScopedEnvironment(t *testing.T) {
	ctx := t.Context()
	db, err := gorm.Open(sqlite.Open("file:provider-test?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Provider{}, &environmentInternal.Environment{}))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	sqlDB.SetMaxOpenConns(1)
	crypto.InitEncryption(crypto.Config{
		EncryptionKey: "test-encryption-key-for-testing-32bytes-min",
		Environment:   "test",
	})
	dbWrap := &database.DB{DB: db}
	require.NoError(t, dbWrap.Create(&environmentInternal.Environment{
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
		Reschedule:   func(context.Context, string, string) {},
	})

	providerPerms := authz.NewPermissionSet()
	providerPerms.AddGlobal(authz.PermVariablesProvidersCreate)
	providerPerms.AddGlobal(authz.PermVariablesProvidersUpdate)
	providerPerms.AddGlobal(authz.PermVariablesProvidersRefresh)

	created, err := service.Create(ctx, WriteRequest{
		Permissions: providerPerms,
		Input: types.ProviderInput{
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
	require.Equal(t, []string{"APP_DB_PASSWORD"}, created.LastKeys)
	require.Equal(t, 1, created.LastKeyCount)
	require.Equal(t, 2, created.LastSkippedKeyCount)

	containerInput := types.ProviderInput{
		Name:     "cli",
		PresetID: "generic-container",
		Inputs:   map[string]string{"image": "alpine:3", "command": "echo '{}'"},
	}
	containerSubmitted := map[string]bool{"name": true, "presetId": true, "inputs": true}
	_, err = service.Create(ctx, WriteRequest{
		Permissions: providerPerms,
		Input:       containerInput,
		Submitted:   containerSubmitted,
	})
	require.ErrorIs(t, err, ErrContainerKindDenied)

	_, err = service.Update(ctx, created.ID, WriteRequest{
		Permissions: providerPerms,
		Input:       containerInput,
		Submitted:   containerSubmitted,
	})
	require.ErrorIs(t, err, ErrContainerKindDenied)

	_, err = service.Test(ctx, TestRequest{
		Permissions: providerPerms,
		Input:       types.ProviderTestInput{ID: created.ID, ProviderInput: containerInput},
		Submitted:   containerSubmitted,
	})
	require.ErrorIs(t, err, ErrContainerKindDenied)

	defaultService := NewService(ServiceParams{DB: dbWrap, DockerClient: unavailableDocker})
	loopbackResult, err := defaultService.Test(ctx, TestRequest{
		Permissions: providerPerms,
		Input: types.ProviderTestInput{
			ProviderInput: types.ProviderInput{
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
	perms.AddGlobal(authz.PermVariablesProvidersRefresh)
	preview, err := service.Test(ctx, TestRequest{
		Permissions: perms,
		Input:       types.ProviderTestInput{ID: created.ID},
	})
	require.NoError(t, err)
	require.True(t, preview.Success)
	require.Equal(t, []string{"APP_DB_PASSWORD"}, preview.Keys)
	require.Equal(t, 2, preview.SkippedKeyCount)

	var stored Provider
	require.NoError(t, db.First(&stored, "id = ?", created.ID).Error)
	require.NotContains(t, stored.Credentials, "secret-token")

	layers, unavailable, err := service.EffectiveLayers(ctx, "1")
	require.NoError(t, err)
	require.Equal(t, [][]types.EnvVariable{{{
		Key:      "APP_DB_PASSWORD",
		Value:    "pw",
		NoInject: true,
		InMemory: true,
	}}}, layers)
	require.Empty(t, unavailable)

	layers, unavailable, err = service.EffectiveLayers(ctx, "2")
	require.NoError(t, err)
	require.Empty(t, layers)
	require.Empty(t, unavailable)
}
