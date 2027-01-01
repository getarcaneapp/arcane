package database

import (
	"cmp"
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
	"modernc.org/sqlite"
	sqlitelib "modernc.org/sqlite/lib"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/arcane/v3/internal/database/migrations"
	sqliteutil "getarcane.dev/arcane/v3/pkg/sqlite"
)

type (
	connPool interface {
		DBTX
		io.Closer
		BeginTx(ctx context.Context, options *sql.TxOptions) (*stmtCacheTx, error)
	}

	DB struct {
		connPool
		*Queries
		Reader   *sql.DB
		Writer   *sql.DB
		Provider string
	}

	MigrationOptions struct {
		AllowDowngrade bool
		AgentMode      bool
	}
)

const (
	dbProviderSQLite             = "sqlite"
	dbProviderPostgres           = "postgres"
	gooseVersionTable            = "goose_db_version"
	latestMigrationVersion int64 = -1
	// Bound prepared statements so variable SQL does not retain an unbounded cache.
	preparedStmtMaxSize = 256
)

var settingsTableCountQueries = map[goose.Dialect]string{
	goose.DialectSQLite3:  "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'settings'",
	goose.DialectPostgres: "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = 'settings'",
}

func Initialize(ctx context.Context, databaseURL string, options MigrationOptions) (database *DB, err error) {
	var provider, readDSN string
	var writer *sql.DB
	switch {
	case strings.HasPrefix(databaseURL, "file:"):
		provider = dbProviderSQLite
		if err = sqliteutil.RegisterFunctions(); err != nil {
			err = fmt.Errorf("failed to register SQLite functions: %w", err)
			break
		}
		var dsn string
		dsn, err = ParseSQLiteConnectionString(databaseURL)
		if err != nil {
			err = fmt.Errorf("failed to parse SQLite connection string: %w", err)
			break
		}
		var path string
		path, err = kit.SQLitePathFromDSN(dsn)
		if err != nil {
			err = fmt.Errorf("failed to prepare SQLite directory: failed to parse SQLite DSN: %w", err)
			break
		}
		dir := filepath.Dir(path)
		if path != "" && !strings.HasPrefix(path, ":memory:") && dir != "" && dir != "." {
			var absDir string
			absDir, err = filepath.Abs(dir)
			if err != nil {
				err = fmt.Errorf("failed to prepare SQLite directory: %w", err)
				break
			}
			if err = (acfs.Host{}).MkdirAll(ctx, absDir, 0o755); err != nil {
				err = fmt.Errorf("failed to prepare SQLite directory: %w", err)
				break
			}
		}
		readDSN = sqliteReadDSN(dsn)
		writer, err = sql.Open("sqlite", dsn)
	case strings.HasPrefix(databaseURL, "postgres"):
		provider = dbProviderPostgres
		// Deprecated: remove PostgreSQL support for agents in v4.
		if options.AgentMode {
			slog.WarnContext(ctx, "PostgreSQL on agents is deprecated and will be removed in v4; agents will only support SQLite")
		}
		var config *pgx.ConnConfig
		if config, err = pgx.ParseConfig(databaseURL); err == nil {
			writer = stdlib.OpenDB(*config)
		}
	default:
		err = fmt.Errorf("unsupported database type in URL: %s", databaseURL)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}

	pool, err := newStmtCachePool(ctx, provider, writer)
	if err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	db := &DB{
		connPool: pool,
		Writer:   writer,
		Provider: provider,
	}
	defer func() {
		if err == nil {
			return
		}
		if closeErr := db.Close(); closeErr != nil {
			slog.WarnContext(ctx, "Failed to close database after initialization failure", "error", closeErr)
		}
	}()

	connectStart := time.Now()
	for attempt := 1; ; attempt++ {
		if err = writer.PingContext(ctx); err == nil {
			break
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("failed to connect to database: %w", ctx.Err())
		}
		wait := min(time.Second<<min(attempt-1, 4), 15*time.Second)
		if time.Since(connectStart)+wait > time.Minute {
			return nil, fmt.Errorf("failed to connect to database: gave up after %d attempts: %w", attempt, err)
		}
		slog.WarnContext(ctx, "Failed to initialize database", "attempt", attempt, "retryIn", wait, "error", err)
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, fmt.Errorf("failed to connect to database: %w", ctx.Err())
		}
	}
	if cancellationErr := ctx.Err(); cancellationErr != nil {
		return nil, cancellationErr
	}
	if provider == dbProviderPostgres {
		writer.SetMaxIdleConns(16)
		writer.SetMaxOpenConns(50)
		writer.SetConnMaxLifetime(5 * time.Minute)
		writer.SetConnMaxIdleTime(3 * time.Minute)
	} else {
		var conns int
		switch {
		case options.AgentMode:
			conns = 1
		case readDSN == "":
			conns = 10
		default:
			conns = sqliteWriteConns
		}
		writer.SetMaxIdleConns(conns)
		writer.SetMaxOpenConns(conns)
		writer.SetConnMaxLifetime(0)
		writer.SetConnMaxIdleTime(sqliteConnMaxIdleTime)
	}
	if metricsErr := reportPoolMetrics(writer); metricsErr != nil {
		return nil, metricsErr
	}
	if migrationErr := migrateDatabase(ctx, writer, provider, options, latestMigrationVersion); migrationErr != nil {
		slog.ErrorContext(ctx, "Failed to run migrations", "error", migrationErr)
		return nil, fmt.Errorf("failed to run migrations: %w", migrationErr)
	}
	if readDSN != "" {
		if readPoolErr := db.attachSQLiteReadPool(ctx, pool, readDSN); readPoolErr != nil {
			return nil, readPoolErr
		}
	}
	db.Queries = New(db.connPool)
	return db, nil
}

func migrateDatabase(ctx context.Context, db *sql.DB, dbProvider string, options MigrationOptions, requiredVersion int64) error {
	dialect, ok := map[string]goose.Dialect{
		dbProviderSQLite:   goose.DialectSQLite3,
		dbProviderPostgres: goose.DialectPostgres,
	}[dbProvider]
	if !ok {
		return fmt.Errorf("failed to create goose provider for %s: unsupported database provider: %s", dbProvider, dbProvider)
	}
	files := map[goose.Dialect]embed.FS{
		goose.DialectSQLite3:  migrations.SQLite,
		goose.DialectPostgres: migrations.Postgres,
	}[dialect]

	var providerOptions []goose.ProviderOption
	// Serialize Postgres migrations across processes. SQLite already allows one writer.
	if dialect == goose.DialectPostgres {
		sessionLocker, err := lock.NewPostgresSessionLocker()
		if err != nil {
			return fmt.Errorf("failed to create goose provider for %s: failed to create Postgres migration session locker: %w", dbProvider, err)
		}
		providerOptions = append(providerOptions, goose.WithSessionLocker(sessionLocker))
	}
	provider, err := goose.NewProvider(dialect, db, files, providerOptions...)
	if err != nil {
		return fmt.Errorf("failed to create goose provider for %s: %w", dbProvider, err)
	}
	sources := provider.ListSources()
	if requiredVersion == latestMigrationVersion {
		requiredVersion = sources[len(sources)-1].Version
	}
	if requiredVersion < migrations.BaselineVersion {
		return fmt.Errorf("migration target %d for %s is older than the Arcane v2.17.1 schema baseline %d", requiredVersion, dbProvider, migrations.BaselineVersion)
	}
	currentVersion, err := provider.GetDBVersion(ctx)
	if err != nil {
		return fmt.Errorf("failed to determine current migration version for %s: %w", dbProvider, err)
	}
	slog.InfoContext(ctx, "Resolved database migration state", "provider", dbProvider, "currentVersion", currentVersion, "requiredVersion", requiredVersion)

	if currentVersion == 0 {
		var settingsTables int
		if err = db.QueryRowContext(ctx, settingsTableCountQueries[dialect]).Scan(&settingsTables); err != nil {
			return fmt.Errorf("failed to inspect the existing schema for %s: %w", dbProvider, err)
		}
		if settingsTables > 0 {
			return fmt.Errorf(
				"database for %s has Arcane tables but no Goose migration history, so it predates the Arcane v2.17.1 schema baseline %d; upgrade to Arcane v2.17.1 first, then upgrade to v3",
				dbProvider, migrations.BaselineVersion,
			)
		}
	}

	switch {
	case currentVersion > 0 && currentVersion < migrations.BaselineVersion:
		return fmt.Errorf(
			"database schema version %d for %s predates the Arcane v2.17.1 schema baseline %d; upgrade to Arcane v2.17.1 first, then upgrade to v3",
			currentVersion, dbProvider, migrations.BaselineVersion,
		)
	case currentVersion == requiredVersion:
		slog.InfoContext(ctx, "Database schema is up to date", "provider", dbProvider, "migrationVersion", currentVersion)
		return nil
	case currentVersion < requiredVersion:
		if _, err = provider.UpTo(ctx, requiredVersion); err != nil {
			return fmt.Errorf("failed to apply embedded Goose migrations for %s: %w", dbProvider, err)
		}
		slog.InfoContext(ctx, "Database migrations completed successfully", "provider", dbProvider, "targetVersion", requiredVersion)
		return nil
	case !options.AllowDowngrade:
		return fmt.Errorf(
			"database schema version %d is newer than this Arcane binary supports (target %d for %s); downgrade "+
				"requires ARCANE_ALLOW_DOWNGRADE=true and a database backup before startup",
			currentVersion, requiredVersion, dbProvider,
		)
	}

	rows, err := db.QueryContext(ctx, fmt.Sprintf("SELECT DISTINCT version_id FROM %s WHERE is_applied = TRUE AND version_id > %d ORDER BY version_id", gooseVersionTable, requiredVersion))
	if err != nil {
		return fmt.Errorf("failed to read applied migration versions for %s: %w", dbProvider, err)
	}
	defer func() { _ = rows.Close() }()
	missingVersions := []int64{}
	for rows.Next() {
		var version int64
		if err = rows.Scan(&version); err != nil {
			return fmt.Errorf("failed to scan applied migration version for %s: %w", dbProvider, err)
		}
		if !slices.ContainsFunc(sources, func(source *goose.Source) bool { return source.Version == version }) {
			missingVersions = append(missingVersions, version)
		}
	}
	if err = rows.Err(); err != nil {
		return fmt.Errorf("failed to iterate applied migration versions for %s: %w", dbProvider, err)
	}
	if len(missingVersions) > 0 {
		return fmt.Errorf("cannot downgrade database from version %d to %d for %s: embedded Goose migrations are missing for "+
			"applied version(s) %v, so the rollback migrations are unavailable in this Arcane binary; "+
			"ARCANE_ALLOW_DOWNGRADE=true is not sufficient, restore the database from a backup taken before the newer "+
			"schema was applied",
			currentVersion, requiredVersion, dbProvider, missingVersions,
		)
	}
	if _, err = provider.DownTo(ctx, requiredVersion); err != nil {
		return fmt.Errorf("failed to downgrade database from version %d to %d for %s using embedded Goose migrations: %w", currentVersion, requiredVersion, dbProvider, err)
	}
	slog.InfoContext(ctx, "Database downgrade completed successfully", "provider", dbProvider, "fromVersion", currentVersion, "toVersion", requiredVersion)
	return nil
}

func ParseSQLiteConnectionString(connString string) (string, error) {
	if !strings.HasPrefix(connString, "file:") {
		connString = "file:" + connString
	}

	connStringUrl, err := url.Parse(connString)
	if err != nil {
		return "", fmt.Errorf("failed to parse SQLite connection string: %w", err)
	}

	qs := sqliteutil.NormalizeQuery(connStringUrl.Query())
	// Foreign-key enforcement is required on every pooled connection.
	qs.Add("_pragma", "foreign_keys(1)")
	if !sqliteutil.HasPragma(qs, "busy_timeout") {
		qs.Add("_pragma", "busy_timeout(10000)")
	}
	for key, value := range map[string]string{
		"_texttotime":  "1",
		"_inttotime":   "1",
		"_time_format": "sqlite",
	} {
		if !qs.Has(key) {
			qs.Set(key, value)
		}
	}
	if !slices.Contains([]string{"ro", "memory"}, qs.Get("mode")) && !strings.HasPrefix(cmp.Or(connStringUrl.Opaque, connStringUrl.Path), ":memory:") {
		if !sqliteutil.HasPragma(qs, "journal_mode") {
			qs.Add("_pragma", "journal_mode(WAL)")
		}
		if !sqliteutil.HasPragma(qs, "synchronous") {
			qs.Add("_pragma", "synchronous(NORMAL)")
		}
		if !sqliteutil.HasPragma(qs, "cache_size") {
			qs.Add("_pragma", "cache_size(-2000)")
		}
		if !sqliteutil.HasPragma(qs, "temp_store") {
			qs.Add("_pragma", "temp_store(MEMORY)")
		}
		if qs.Get("_txlock") == "" {
			qs.Set("_txlock", "immediate")
		}
	}
	return (&url.URL{
		Scheme:   connStringUrl.Scheme,
		Opaque:   connStringUrl.Opaque,
		User:     connStringUrl.User,
		Host:     connStringUrl.Host,
		Path:     connStringUrl.Path,
		RawPath:  connStringUrl.RawPath,
		RawQuery: qs.Encode(),
		Fragment: connStringUrl.Fragment,
	}).String(), nil
}

func IsDuplicateKeyError(err error) bool {
	return isConstraintError(err, "23505", sqlitelib.SQLITE_CONSTRAINT_UNIQUE, sqlitelib.SQLITE_CONSTRAINT_PRIMARYKEY, sqlitelib.SQLITE_CONSTRAINT_ROWID)
}

func IsForeignKeyError(err error) bool {
	return isConstraintError(err, "23503", sqlitelib.SQLITE_CONSTRAINT_FOREIGNKEY)
}

func isConstraintError(err error, postgresCode string, sqliteCodes ...int) bool {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pgErr.Code == postgresCode
	}
	sqliteErr, ok := errors.AsType[*sqlite.Error](err)
	return ok && slices.Contains(sqliteCodes, sqliteErr.Code())
}

func (db *DB) InTx(ctx context.Context, fn func(tx *Queries) error, options ...*sql.TxOptions) error {
	var txOptions *sql.TxOptions
	if len(options) > 0 {
		txOptions = options[0]
	}
	tx, err := db.BeginTx(ctx, txOptions)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if fnErr := fn(New(tx)); fnErr != nil {
		return fnErr
	}
	return tx.Commit()
}
