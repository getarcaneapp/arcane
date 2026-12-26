package diagnostics

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"kit.getarcane.app/acfs"

	"getarcane.dev/types/v3"
)

const (
	sqliteInfoQuery = `
		SELECT sqlite_version(),
			(SELECT file FROM pragma_database_list WHERE name = 'main'),
			(SELECT journal_mode FROM pragma_journal_mode),
			(SELECT page_count FROM pragma_page_count) * (SELECT page_size FROM pragma_page_size),
			(SELECT freelist_count FROM pragma_freelist_count) * (SELECT page_size FROM pragma_page_size)`

	sqliteTablesQuery = `
		SELECT s.tbl_name AS name,
			SUM(CASE WHEN s.type = 'table' THEN d.pgsize ELSE 0 END) AS data_bytes,
			SUM(CASE WHEN s.type = 'index' THEN d.pgsize ELSE 0 END) AS index_bytes,
			SUM(s.type = 'index') AS indexes
		FROM sqlite_schema s
		JOIN dbstat d ON d.name = s.name AND d.aggregate = TRUE
		WHERE s.type IN ('table', 'index')
		GROUP BY s.tbl_name
		ORDER BY SUM(d.pgsize) DESC, s.tbl_name`

	postgresInfoQuery = `
		SELECT current_setting('server_version'), current_database(), pg_database_size(current_database()),
			COALESCE(blks_hit::float8 / NULLIF(blks_hit + blks_read, 0), 0),
			(SELECT SUM(numbackends) FROM pg_stat_database), current_setting('max_connections')::int
		FROM pg_stat_database
		WHERE datname = current_database()`

	postgresTablesQuery = `
		SELECT c.relname AS name,
			pg_table_size(c.oid) AS data_bytes,
			pg_indexes_size(c.oid) AS index_bytes,
			(SELECT COUNT(*) FROM pg_index i WHERE i.indrelid = c.oid) AS indexes,
			pg_stat_get_dead_tuples(c.oid) AS dead_rows
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema() AND c.relkind = 'r' AND has_table_privilege(c.oid, 'SELECT')
		ORDER BY pg_total_relation_size(c.oid) DESC, c.relname`
)

func (s *DiagnosticsService) CollectDatabase(ctx context.Context) (types.DatabaseDiagnostics, error) {
	db := s.db.WithContext(ctx)
	d := types.DatabaseDiagnostics{Provider: db.Name()}

	pool, err := db.DB()
	if err != nil {
		return d, fmt.Errorf("get database connection pool: %w", err)
	}
	if s.db.Reader == nil {
		d.Pools = []types.DatabasePool{databasePool("shared", pool)}
	} else {
		d.Pools = []types.DatabasePool{databasePool("write", pool), databasePool("read", s.db.Reader)}
	}

	if err = db.Raw("SELECT MAX(version_id) FROM goose_db_version WHERE is_applied = TRUE").Row().Scan(&d.SchemaVersion); err != nil {
		return d, fmt.Errorf("read schema version: %w", err)
	}

	if d.Provider == "postgres" {
		var info types.DatabaseInfo
		if err = db.Raw(postgresInfoQuery).Row().Scan(&d.Version, &info.Name, &info.SizeBytes, &d.CacheHitRatio, &d.ServerConnections, &d.MaxServerConnections); err != nil {
			return d, fmt.Errorf("read database size: %w", err)
		}
		info.Tables, err = databaseTables(db, postgresTablesQuery)
		d.Databases = append(d.Databases, info)
		return d, err
	}

	stores := []*gorm.DB{db}
	select {
	case <-s.actors.Ready():
		store, storeErr := s.actors.Store()
		if storeErr != nil {
			return d, storeErr
		}
		stores = append(stores, store.WithContext(ctx))
	default:
	}
	for _, store := range stores {
		var info types.DatabaseInfo
		if err = store.Raw(sqliteInfoQuery).Row().Scan(&d.Version, &info.Name, &info.JournalMode, &info.SizeBytes, &info.FreeBytes); err != nil {
			return d, fmt.Errorf("read database size: %w", err)
		}
		if info.Name != "" {
			wal, statErr := (acfs.Host{}).Stat(ctx, info.Name+"-wal", acfs.StatOptions{})
			if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
				return d, fmt.Errorf("read write-ahead log size: %w", statErr)
			}
			info.WALBytes = wal.Size
		}
		if info.Tables, err = databaseTables(store, sqliteTablesQuery); err != nil {
			return d, err
		}
		d.Databases = append(d.Databases, info)
	}
	return d, nil
}

func databasePool(name string, pool *sql.DB) types.DatabasePool {
	stats := pool.Stats()
	return types.DatabasePool{
		Name:           name,
		MaxOpen:        stats.MaxOpenConnections,
		Open:           stats.OpenConnections,
		InUse:          stats.InUse,
		Idle:           stats.Idle,
		WaitCount:      stats.WaitCount,
		WaitDurationNs: stats.WaitDuration.Nanoseconds(),
	}
}

func databaseTables(db *gorm.DB, query string) ([]types.DatabaseTable, error) {
	var tables []types.DatabaseTable
	if err := db.Raw(query).Scan(&tables).Error; err != nil {
		return nil, fmt.Errorf("list database tables: %w", err)
	}
	if len(tables) == 0 {
		return tables, nil
	}

	counts := make([]string, len(tables))
	for i, table := range tables {
		counts[i] = "SELECT " + strconv.Itoa(i) + " AS position, COUNT(*) AS total FROM \"" + strings.ReplaceAll(table.Name, `"`, `""`) + `"`
	}
	var rows []struct {
		Position int
		Total    int64
	}
	if err := db.Raw(strings.Join(counts, " UNION ALL ")).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("count table rows: %w", err)
	}
	for _, row := range rows {
		tables[row.Position].Rows = row.Total
	}
	return tables, nil
}
