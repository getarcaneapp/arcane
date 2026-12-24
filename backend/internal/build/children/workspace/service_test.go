package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/types/v3"
)

func TestServiceUpdateAppliesChanges(t *testing.T) {
	service, root := newTestService(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "old.txt"), []byte("old\n"), 0o600))

	current, err := service.Read(t.Context())
	require.NoError(t, err)

	result, err := service.Update(t.Context(), types.WorkspaceUpdateManifest{
		FileTreeRevision: current.FileTreeRevision,
		FileChanges: []types.WorkspaceFileChange{
			{Operation: types.FileOpCreateFolder, RelativePath: "app"},
			{Operation: types.FileOpCreateFile, RelativePath: "app/Dockerfile", UploadIndex: new(0)},
			{Operation: types.FileOpRename, RelativePath: "app/Dockerfile", NewName: "Containerfile"},
			{Operation: types.FileOpDelete, RelativePath: "old.txt"},
		},
	}, map[int][]byte{0: []byte("FROM scratch\n")})
	require.NoError(t, err)
	require.NotEqual(t, current.FileTreeRevision, result.FileTreeRevision)

	content, err := os.ReadFile(filepath.Join(root, "app", "Containerfile"))
	require.NoError(t, err)
	require.Equal(t, "FROM scratch\n", string(content))
	require.FileNotExists(t, filepath.Join(root, "app", "Dockerfile"))
	require.FileNotExists(t, filepath.Join(root, "old.txt"))

	_, err = service.Update(t.Context(), types.WorkspaceUpdateManifest{
		FileTreeRevision: current.FileTreeRevision,
		FileChanges:      []types.WorkspaceFileChange{{Operation: types.FileOpCreateFolder, RelativePath: "stale"}},
	}, nil)
	require.ErrorIs(t, err, common.ErrConflict)
	require.DirNotExists(t, filepath.Join(root, "stale"))
}

func TestServiceRejectsPathEscape(t *testing.T) {
	service, root := newTestService(t)
	current, err := service.Read(t.Context())
	require.NoError(t, err)

	_, err = service.Update(t.Context(), types.WorkspaceUpdateManifest{
		FileTreeRevision: current.FileTreeRevision,
		FileChanges:      []types.WorkspaceFileChange{{Operation: types.FileOpCreateFile, RelativePath: "../escape.txt", UploadIndex: new(0)}},
	}, map[int][]byte{0: []byte("escape\n")})
	require.Error(t, err)
	require.FileNotExists(t, filepath.Join(filepath.Dir(root), "escape.txt"))

	_, err = service.File(t.Context(), "../escape.txt")
	require.ErrorIs(t, err, common.ErrForbidden)

	_, _, _, err = service.Download(t.Context(), "../../etc/passwd")
	require.ErrorIs(t, err, common.ErrForbidden)
}

func TestServiceUploadRejectsPathEscape(t *testing.T) {
	service, root := newTestService(t)

	_, err := service.Upload(t.Context(), "../outside", "escape.txt", strings.NewReader("escape"), 6)
	require.ErrorIs(t, err, common.ErrForbidden)
	require.FileNotExists(t, filepath.Join(filepath.Dir(root), "outside", "escape.txt"))

	_, err = service.Upload(t.Context(), "", "../escape.txt", strings.NewReader("escape"), 6)
	require.ErrorIs(t, err, common.ErrBadRequest)
	require.FileNotExists(t, filepath.Join(filepath.Dir(root), "escape.txt"))
}

func newTestService(t *testing.T) (*Service, string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&settingsInternal.SettingVariable{}))
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     &database.DB{DB: db},
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })

	root := filepath.Join(t.TempDir(), "builds")
	require.NoError(t, os.MkdirAll(root, 0o755))
	require.NoError(t, settingsService.UpdateSetting(t.Context(), "buildsDirectory", root))
	return NewService(settingsService), root
}
