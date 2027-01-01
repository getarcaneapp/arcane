package testing

import (
	"database/sql"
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
	var path string
	require.NoError(t, db.Reader.QueryRowContext(t.Context(), "SELECT file FROM pragma_database_list").Scan(&path))
	dsn, err := database.ParseSQLiteConnectionString("file:" + path)
	require.NoError(t, err)
	writer, err := sql.Open("sqlite", dsn)
	require.NoError(t, err)
	defer func() { require.NoError(t, writer.Close()) }()
	_, err = writer.ExecContext(t.Context(), query, args...)
	require.NoError(t, err)
}
