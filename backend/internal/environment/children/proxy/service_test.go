package proxy

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"

	"kit.getarcane.app/concurrency"

	"getarcane.dev/arcane/v3/internal/common"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	"getarcane.dev/arcane/v3/pkg/agent"
)

type testEnvironmentRow struct {
	AccessToken *string
	ID          string `gorm:"primaryKey"`
	Name        string
	ApiUrl      string
	Enabled     bool
}

func (testEnvironmentRow) TableName() string { return "environments" }

func setupProxyTestService(t *testing.T, rows []testEnvironmentRow) *Service {
	t.Helper()

	db := databaseTesting.New(t)
	require.NoError(t, db.Create(&rows).Error)

	return New(Config{
		DB:       db,
		Tunnels:  agent.NewTunnelRegistry(),
		SyncGate: &concurrency.SyncGate{},
	})
}

func TestListEnabledRemoteEnvironmentIDs(t *testing.T) {
	service := setupProxyTestService(t, []testEnvironmentRow{
		{ID: "0", Name: "Local", Enabled: true, AccessToken: new("local-token")},
		{ID: "remote", ApiUrl: "agent://remote", Name: "Remote", Enabled: true, AccessToken: new("remote-token")},
		{ID: "disabled", ApiUrl: "agent://disabled", Name: "Disabled", Enabled: false, AccessToken: new("disabled-token")},
		{ID: "tokenless", ApiUrl: "agent://tokenless", Name: "Tokenless", Enabled: true},
		{ID: "blank-token", ApiUrl: "agent://blank-token", Name: "Blank", Enabled: true, AccessToken: new("  ")},
	})

	ids, err := service.ListEnabledRemoteEnvironmentIDs(t.Context())

	require.NoError(t, err)
	require.Equal(t, []string{"remote"}, ids)
}

func TestTargetByID(t *testing.T) {
	service := setupProxyTestService(t, []testEnvironmentRow{
		{ID: "0", Name: "Local", Enabled: true},
		{ID: "remote", ApiUrl: "agent://remote", Name: "Remote", Enabled: true, AccessToken: new("remote-token")},
	})

	target, err := service.TargetByID(t.Context(), "remote")
	require.NoError(t, err)
	require.Equal(t, &Target{id: "remote", name: "Remote", accessToken: new("remote-token")}, target)

	_, err = service.TargetByID(t.Context(), "missing")
	require.ErrorIs(t, err, common.ErrNotFound)

	_, err = service.TargetByID(t.Context(), "0")
	require.EqualError(t, err, "cannot proxy request to local environment")
}
