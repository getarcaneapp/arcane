package database

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/libtnb/sqlite"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"gorm.io/gorm"
	"gorm.io/plugin/opentelemetry/metrics"
)

type (
	sqliteReadRouter struct {
		*stmtCachePool
		reader *stmtCachePool
	}
)

const (
	sqliteWriteConns      = 2
	sqliteConnMaxIdleTime = 5 * time.Minute
	// sqliteReadConnMaxLifetime bounds how long a reader connection may live.
	// With a zero lifetime and continuous load (idle below
	// sqliteConnMaxIdleTime) connections are never recycled, so a stale
	// per-connection WAL snapshot could be served indefinitely. Observed
	// 2026-12-24: freshly committed api_keys rows were invisible to auth
	// validation for ~2h before self-resolving. 30min caps worst-case
	// staleness; reconnects are cheap.
	sqliteReadConnMaxLifetime = 30 * time.Minute
)

func (r *sqliteReadRouter) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return r.route(query).QueryContext(ctx, query, args...)
}

func (r *sqliteReadRouter) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return r.route(query).QueryRowContext(ctx, query, args...)
}

func (r *sqliteReadRouter) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	if opts != nil && opts.ReadOnly {
		return r.reader.BeginTx(ctx, opts)
	}
	return r.stmtCachePool.BeginTx(ctx, opts)
}

func (r *sqliteReadRouter) Close() error {
	return errors.Join(r.reader.Close(), r.stmtCachePool.Close())
}

func (r *sqliteReadRouter) route(query string) *stmtCachePool {
	if strings.HasPrefix(query, generatedQueryPrefix) {
		_, query, _ = strings.Cut(query, "\n")
	}
	trimmed := strings.TrimLeft(query, " \t\r\n(")
	if len(trimmed) >= len("select") && strings.EqualFold(trimmed[:len("select")], "select") {
		return r.reader
	}
	return r.stmtCachePool
}

func sqliteReadDSN(connString string) string {
	connStringURL, err := url.Parse(connString)
	if err != nil {
		return ""
	}
	qs := connStringURL.Query()
	walEnabled := slices.ContainsFunc(qs["_pragma"], func(pragma string) bool {
		return strings.EqualFold(strings.TrimSpace(pragma), "journal_mode(WAL)")
	})
	if !walEnabled ||
		slices.Contains([]string{"ro", "memory"}, qs.Get("mode")) ||
		qs.Get("cache") == "shared" ||
		strings.HasPrefix(cmp.Or(connStringURL.Opaque, connStringURL.Path), ":memory:") {
		return ""
	}
	qs.Set("_txlock", "deferred")
	qs.Add("_pragma", "query_only(1)")
	return (&url.URL{
		Scheme:   connStringURL.Scheme,
		Opaque:   connStringURL.Opaque,
		User:     connStringURL.User,
		Host:     connStringURL.Host,
		Path:     connStringURL.Path,
		RawPath:  connStringURL.RawPath,
		RawQuery: qs.Encode(),
		Fragment: connStringURL.Fragment,
	}).String()
}

func attachSQLiteReadPool(ctx context.Context, gormDB *gorm.DB, writer *sql.DB, readDSN string) (*sql.DB, error) {
	readerGorm, err := gorm.Open(sqlite.Open(readDSN), &gorm.Config{
		Logger: customGormLogger,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to open SQLite read pool: %w", err)
	}
	reader, err := readerGorm.DB()
	if err != nil {
		return nil, fmt.Errorf("failed to get SQLite read pool: %w", err)
	}
	readConns := min(max(runtime.NumCPU(), 2), 4)
	reader.SetMaxIdleConns(readConns)
	reader.SetMaxOpenConns(readConns)
	reader.SetConnMaxLifetime(sqliteReadConnMaxLifetime)
	reader.SetConnMaxIdleTime(sqliteConnMaxIdleTime)
	metrics.ReportDBStatsMetrics(reader, metric.WithAttributes(attribute.String("db.pool", "read")))
	writerPool, err := newStmtCachePool(ctx, gormDB, writer)
	if err != nil {
		return nil, err
	}
	readerPool, err := newStmtCachePool(ctx, gormDB, reader)
	if err != nil {
		return nil, err
	}
	router := &sqliteReadRouter{
		stmtCachePool: writerPool,
		reader:        readerPool,
	}
	gormDB.ConnPool = router
	gormDB.Statement.ConnPool = router
	return reader, nil
}
