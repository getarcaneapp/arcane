package testing

import (
	"os"
	"path/filepath"
	"sync"
	stdtesting "testing"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/arcane/v3/internal/database"
)

var (
	migrateOnce sync.Once
	template    []byte
)

func New(t stdtesting.TB) *database.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "arcane.db")
	databaseURL := "file:" + filepath.ToSlash(path)
	migrateOnce.Do(func() {
		db, err := database.Initialize(t.Context(), databaseURL, database.MigrationOptions{})
		require.NoError(t, err)
		require.NoError(t, db.Close())
		template, err = os.ReadFile(path)
		require.NoError(t, err)
	})
	require.NoError(t, os.WriteFile(path, template, 0o600))
	db, err := database.Initialize(t.Context(), databaseURL, database.MigrationOptions{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return db
}

func Exec(t stdtesting.TB, db *database.DB, query string, args ...any) {
	t.Helper()
	_, err := db.Writer.ExecContext(t.Context(), query, args...)
	require.NoError(t, err)
}
