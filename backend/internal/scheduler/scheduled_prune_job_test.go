package scheduler

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	"getarcane.dev/arcane/v3/internal/database"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/types/v3"
)

func setupScheduledPruneSettingsService(t *testing.T) *settingsInternal.SettingsService {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&settingsInternal.SettingVariable{}))

	svc, err := newSettingsServiceForTest(t, t.Context(), &database.DB{DB: db})
	require.NoError(t, err)

	return svc
}

func TestBuildScheduledPruneRequest(t *testing.T) {
	ctx := t.Context()
	settingsService := setupScheduledPruneSettingsService(t)

	require.NoError(t, settingsService.UpdateSetting(ctx, "pruneContainerMode", "olderThan"))
	require.NoError(t, settingsService.UpdateSetting(ctx, "pruneContainerUntil", "24h"))
	require.NoError(t, settingsService.UpdateSetting(ctx, "pruneImageMode", "all"))
	require.NoError(t, settingsService.UpdateSetting(ctx, "pruneVolumeMode", "anonymous"))
	require.NoError(t, settingsService.UpdateSetting(ctx, "pruneNetworkMode", "none"))
	require.NoError(t, settingsService.UpdateSetting(ctx, "pruneBuildCacheMode", "olderThan"))
	require.NoError(t, settingsService.UpdateSetting(ctx, "pruneBuildCacheUntil", "30m"))

	req := buildScheduledPruneRequest(ctx, settingsService)

	require.Equal(t, &types.PruneContainersOptions{
		Mode:  types.PruneContainerModeOlderThan,
		Until: "24h",
	}, req.Containers)
	require.Equal(t, &types.PruneImagesOptions{
		Mode: types.PruneImageModeAll,
	}, req.Images)
	require.Equal(t, &types.PruneVolumesOptions{
		Mode: types.PruneVolumeModeAnonymous,
	}, req.Volumes)
	require.Nil(t, req.Networks)
	require.Equal(t, &types.PruneBuildCacheOptions{
		Mode:  types.PruneBuildCacheModeOlderThan,
		Until: "30m",
	}, req.BuildCache)
	require.True(t, (req.Containers != nil || req.Images != nil || req.Volumes != nil || req.Networks != nil || req.BuildCache != nil))
}

func TestBuildScheduledPruneRequestInternal_SkipsWhenAllModesAreNone(t *testing.T) {
	ctx := t.Context()
	settingsService := setupScheduledPruneSettingsService(t)

	require.NoError(t, settingsService.UpdateSetting(ctx, "pruneContainerMode", "none"))
	require.NoError(t, settingsService.UpdateSetting(ctx, "pruneImageMode", "none"))
	require.NoError(t, settingsService.UpdateSetting(ctx, "pruneVolumeMode", "none"))
	require.NoError(t, settingsService.UpdateSetting(ctx, "pruneNetworkMode", "none"))
	require.NoError(t, settingsService.UpdateSetting(ctx, "pruneBuildCacheMode", "none"))

	req := buildScheduledPruneRequest(ctx, settingsService)

	require.Nil(t, req.Containers)
	require.Nil(t, req.Images)
	require.Nil(t, req.Volumes)
	require.Nil(t, req.Networks)
	require.Nil(t, req.BuildCache)
	require.False(t, (req.Containers != nil || req.Images != nil || req.Volumes != nil || req.Networks != nil || req.BuildCache != nil))
}
