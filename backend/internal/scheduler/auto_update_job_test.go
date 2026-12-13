package scheduler

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"

	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	updaterInternal "getarcane.dev/arcane/v3/internal/updater"
)

func TestAutoUpdateJob_ShouldSchedule_RequiresAutoUpdateAndPolling(t *testing.T) {
	ctx := t.Context()
	_, settingsSvc, _ := setupAnalyticsStateServices(t)
	job := NewAutoUpdateJob(nil, &updaterInternal.UpdaterService{}, settingsSvc, &dockerInternal.DockerClientService{})

	require.False(t, job.ShouldSchedule(ctx))

	require.NoError(t, settingsSvc.SetBoolSetting(ctx, "autoUpdate", true))
	require.True(t, job.ShouldSchedule(ctx))

	require.NoError(t, settingsSvc.SetBoolSetting(ctx, "pollingEnabled", false))
	require.False(t, job.ShouldSchedule(ctx))

	require.NoError(t, settingsSvc.SetBoolSetting(ctx, "autoUpdate", false))
	require.False(t, job.ShouldSchedule(ctx))
}
