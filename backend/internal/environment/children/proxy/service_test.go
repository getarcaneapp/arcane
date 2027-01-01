package proxy

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"

	"kit.getarcane.app/concurrency"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	"getarcane.dev/arcane/v3/pkg/agent"
)

func setupProxyTestService(t *testing.T, rows []database.CreateEnvironmentParams) *Service {
	t.Helper()

	db := databaseTesting.New(t)
	for _, row := range rows {
		_, err := db.CreateEnvironment(t.Context(), row)
		require.NoError(t, err)
	}

	return New(Config{
		DB:       db,
		Tunnels:  agent.NewTunnelRegistry(),
		SyncGate: &concurrency.SyncGate{},
	})
}

func TestListEnabledRemoteEnvironmentIDs(t *testing.T) {
	service := setupProxyTestService(t, []database.CreateEnvironmentParams{
		{ID: "0", Name: "Local", Enabled: true, AccessToken: new("local-token")},
		{ID: "remote", ApiURL: "agent://remote", Name: "Remote", Enabled: true, AccessToken: new("remote-token")},
		{ID: "disabled", ApiURL: "agent://disabled", Name: "Disabled", Enabled: false, AccessToken: new("disabled-token")},
		{ID: "tokenless", ApiURL: "agent://tokenless", Name: "Tokenless", Enabled: true},
		{ID: "blank-token", ApiURL: "agent://blank-token", Name: "Blank", Enabled: true, AccessToken: new("  ")},
	})

	ids, err := service.ListEnabledRemoteEnvironmentIDs(t.Context())

	require.NoError(t, err)
	require.Equal(t, []string{"remote"}, ids)
}

func TestTargetByID(t *testing.T) {
	service := setupProxyTestService(t, []database.CreateEnvironmentParams{
		{ID: "0", Name: "Local", Enabled: true},
		{ID: "remote", ApiURL: "agent://remote", Name: "Remote", Enabled: true, AccessToken: new("remote-token")},
	})

	target, err := service.TargetByID(t.Context(), "remote")
	require.NoError(t, err)
	require.Equal(t, &Target{id: "remote", name: "Remote", accessToken: new("remote-token")}, target)

	_, err = service.TargetByID(t.Context(), "missing")
	require.ErrorIs(t, err, common.ErrNotFound)

	_, err = service.TargetByID(t.Context(), "0")
	require.EqualError(t, err, "cannot proxy request to local environment")
}
