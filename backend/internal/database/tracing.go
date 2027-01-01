package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/pkg/logging"
)

const (
	generatedQueryPrefix = "-- name: "
	slowQueryThreshold   = 200 * time.Millisecond
)

var (
	statementTracer = otel.Tracer(logging.InstrumentationName)
	statementTable  = regexp.MustCompile(`\b(?:FROM|INTO|UPDATE) \w+`)
)

func (p *stmtCachePool) observe(ctx context.Context, query string, args []any) (string, []any, func(error)) {
	if !strings.HasPrefix(query, generatedQueryPrefix) {
		return query, args, func(error) {}
	}
	start := time.Now()
	query, args = expandQuery(p.provider, query, args)
	return query, args, func(err error) {
		logStatement(ctx, query, time.Since(start), err)
		if !trace.SpanContextFromContext(ctx).IsValid() {
			return
		}
		_, span := statementTracer.Start(ctx, "db", trace.WithSpanKind(trace.SpanKindClient), trace.WithTimestamp(start))
		_, table, _ := strings.Cut(statementTable.FindString(query), " ")
		operation, _, _ := strings.Cut(strings.TrimSpace(query), " ")
		operation = strings.ToLower(operation)
		if name := strings.TrimSpace(operation + " " + table); name != "" {
			span.SetName(name)
		}
		span.SetAttributes(
			attribute.String("db.system.name", kit.Ternary(p.provider == dbProviderPostgres, "postgresql", "sqlite")),
			attribute.String("db.query.text", query),
			attribute.String("db.operation.name", operation),
			attribute.String("db.collection.name", table),
		)
		logging.EndSpan(span, err)
	}
}

func logStatement(ctx context.Context, query string, duration time.Duration, err error) {
	handler := slog.Default().Handler()
	var record slog.Record
	switch {
	case errors.Is(err, context.Canceled):
		return
	case err != nil:
		record = slog.NewRecord(time.Now(), slog.LevelError, err.Error(), 0)
		record.Add("error", err)
	case duration > slowQueryThreshold:
		record = slog.NewRecord(time.Now(), slog.LevelWarn, fmt.Sprintf("slow sql query [%s >= %v]", duration, slowQueryThreshold), 0)
		record.Add("slow_query", true)
	case handler.Enabled(ctx, slog.LevelDebug):
		record = slog.NewRecord(time.Now(), slog.LevelDebug, fmt.Sprintf("SQL query executed [%s]", duration), 0)
	default:
		return
	}
	if !handler.Enabled(ctx, record.Level) {
		return
	}
	record.Add("query", query, "duration", duration, "rows", -1)
	_ = handler.Handle(ctx, record)
}

func reportPoolMetrics(pool *sql.DB, options ...metric.ObserveOption) error {
	meter := otel.Meter("opentelemetry/otel")
	maxOpen, maxOpenErr := meter.Int64ObservableGauge("go.sql.connections_max_open",
		metric.WithDescription("Maximum number of open connections to the database"))
	open, openErr := meter.Int64ObservableGauge("go.sql.connections_open",
		metric.WithDescription("The number of established connections both in use and idle"))
	inUse, inUseErr := meter.Int64ObservableGauge("go.sql.connections_in_use",
		metric.WithDescription("The number of connections currently in use"))
	idle, idleErr := meter.Int64ObservableGauge("go.sql.connections_idle",
		metric.WithDescription("The number of idle connections"))
	waitCount, waitCountErr := meter.Int64ObservableCounter("go.sql.connections_wait_count",
		metric.WithDescription("The total number of connections waited for"))
	waitDuration, waitDurationErr := meter.Int64ObservableCounter("go.sql.connections_wait_duration",
		metric.WithDescription("The total time blocked waiting for a new connection"), metric.WithUnit("nanoseconds"))
	closedMaxIdle, closedMaxIdleErr := meter.Int64ObservableCounter("go.sql.connections_closed_max_idle",
		metric.WithDescription("The total number of connections closed due to SetMaxIdleConns"))
	closedMaxIdleTime, closedMaxIdleTimeErr := meter.Int64ObservableCounter("go.sql.connections_closed_max_idle_time",
		metric.WithDescription("The total number of connections closed due to SetConnMaxIdleTime"))
	closedMaxLifetime, closedMaxLifetimeErr := meter.Int64ObservableCounter("go.sql.connections_closed_max_lifetime",
		metric.WithDescription("The total number of connections closed due to SetConnMaxLifetime"))
	if err := errors.Join(maxOpenErr, openErr, inUseErr, idleErr, waitCountErr, waitDurationErr, closedMaxIdleErr, closedMaxIdleTimeErr, closedMaxLifetimeErr); err != nil {
		return fmt.Errorf("create database pool metrics: %w", err)
	}
	_, err := meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		stats := pool.Stats()
		o.ObserveInt64(maxOpen, int64(stats.MaxOpenConnections), options...)
		o.ObserveInt64(open, int64(stats.OpenConnections), options...)
		o.ObserveInt64(inUse, int64(stats.InUse), options...)
		o.ObserveInt64(idle, int64(stats.Idle), options...)
		o.ObserveInt64(waitCount, stats.WaitCount, options...)
		o.ObserveInt64(waitDuration, int64(stats.WaitDuration), options...)
		o.ObserveInt64(closedMaxIdle, stats.MaxIdleClosed, options...)
		o.ObserveInt64(closedMaxIdleTime, stats.MaxIdleTimeClosed, options...)
		o.ObserveInt64(closedMaxLifetime, stats.MaxLifetimeClosed, options...)
		return nil
	}, maxOpen, open, inUse, idle, waitCount, waitDuration, closedMaxIdle, closedMaxIdleTime, closedMaxLifetime)
	if err != nil {
		return fmt.Errorf("register database pool metrics: %w", err)
	}
	return nil
}
