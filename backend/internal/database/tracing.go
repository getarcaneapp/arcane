package database

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"gorm.io/gorm"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/pkg/logging"
)

const (
	statementSpanKey     = "arcane:otel_span"
	generatedQueryPrefix = "-- name: "
)

var (
	statementTracer = otel.Tracer(logging.InstrumentationName)
	statementTable  = regexp.MustCompile(`\b(?:FROM|INTO|UPDATE) \w+`)
)

func startStatementSpan(tx *gorm.DB) {
	ctx := tx.Statement.Context
	if !trace.SpanContextFromContext(ctx).IsValid() {
		return
	}
	_, span := statementTracer.Start(ctx, "db", trace.WithSpanKind(trace.SpanKindClient))
	tx.InstanceSet(statementSpanKey, span)
}

func endStatementSpan(tx *gorm.DB) {
	value, _ := tx.InstanceGet(statementSpanKey)
	span, ok := value.(trace.Span)
	if !ok {
		return
	}
	finishStatementSpan(span, tx.Name(), tx.Statement.SQL.String(), tx.Statement.Table, tx.Error)
}

func (p *stmtCachePool) observe(ctx context.Context, query string) (string, func(error)) {
	if !strings.HasPrefix(query, generatedQueryPrefix) {
		return query, func(error) {}
	}
	_, query, _ = strings.Cut(query, "\n")
	if p.gorm.Name() == dbProviderSQLite {
		query = strings.TrimSuffix(query, "FOR UPDATE\n")
	}
	start := time.Now()
	return query, func(err error) {
		p.gorm.Logger.Trace(ctx, start, func() (string, int64) {
			return query, -1
		}, err)
		if !trace.SpanContextFromContext(ctx).IsValid() {
			return
		}
		_, span := statementTracer.Start(ctx, "db", trace.WithSpanKind(trace.SpanKindClient), trace.WithTimestamp(start))
		_, table, _ := strings.Cut(statementTable.FindString(query), " ")
		finishStatementSpan(span, p.gorm.Name(), query, table, err)
	}
}

func finishStatementSpan(span trace.Span, provider, query, table string, err error) {
	operation, _, _ := strings.Cut(strings.TrimSpace(query), " ")
	operation = strings.ToLower(operation)
	if name := strings.TrimSpace(operation + " " + table); name != "" {
		span.SetName(name)
	}
	span.SetAttributes(
		attribute.String("db.system.name", kit.Ternary(provider == dbProviderPostgres, "postgresql", "sqlite")),
		attribute.String("db.query.text", query),
		attribute.String("db.operation.name", operation),
		attribute.String("db.collection.name", table),
	)
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	logging.EndSpan(span, err)
}
