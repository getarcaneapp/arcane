package database

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	copyEscaper   = strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`, "\r", `\r`, "\x00", "")
	jsonNULRemove = strings.NewReplacer(`\\`, `\\`, `\u0000`, "")
)

func ImportSQLite(ctx context.Context, source *DB, targetURL string) (rows int64, err error) {
	conn, err := pgx.Connect(ctx, targetURL)
	if err != nil {
		return 0, fmt.Errorf("connect to PostgreSQL for the import: %w", err)
	}
	defer func() { err = errors.Join(err, conn.Close(context.WithoutCancel(ctx))) }()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin the import transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var schema string
	var schemaOID uint32
	if err = tx.QueryRow(ctx, "SELECT nspname, oid FROM pg_namespace WHERE nspname = current_schema()").Scan(&schema, &schemaOID); err != nil {
		return 0, fmt.Errorf("resolve the PostgreSQL schema: %w", err)
	}
	if _, err = tx.Exec(ctx, "SET LOCAL TimeZone = 'UTC'"); err != nil {
		return 0, fmt.Errorf("configure the import session: %w", err)
	}
	tables, err := queryPostgresTables(ctx, tx, schema, schemaOID)
	if err != nil {
		return 0, err
	}
	tables = slices.DeleteFunc(tables, func(table postgresTable) bool {
		return table.name == gooseVersionTable || strings.HasPrefix(table.name, "arcane_francis")
	})
	names := make([]string, len(tables))
	for index, table := range tables {
		names[index] = pgx.Identifier{schema, table.name}.Sanitize()
	}
	constraints, err := deferForeignKeys(ctx, tx, schemaOID)
	if err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, "TRUNCATE "+strings.Join(names, ", ")); err != nil {
		return 0, fmt.Errorf("empty the PostgreSQL tables: %w", err)
	}
	for index, table := range tables {
		copied, copyErr := importTable(ctx, source, tx, names[index], table)
		if copyErr != nil {
			return 0, fmt.Errorf("copy table %s: %w", table.name, copyErr)
		}
		rows += copied
	}
	if _, err = tx.Exec(ctx, "SET CONSTRAINTS ALL IMMEDIATE"); err != nil {
		return 0, fmt.Errorf("check the copied references: %w", err)
	}
	for _, constraint := range constraints {
		if _, err = tx.Exec(ctx, constraint+" NOT DEFERRABLE"); err != nil {
			return 0, fmt.Errorf("restore a foreign key: %w", err)
		}
	}
	sequences, err := queryPostgresSequences(ctx, tx, schema, schemaOID)
	if err != nil {
		return 0, err
	}
	for _, sequence := range sequences {
		if !slices.ContainsFunc(tables, func(table postgresTable) bool { return table.name == sequence.ownerTable }) {
			continue
		}
		column := pgx.Identifier{sequence.ownerColumn}.Sanitize()
		if _, err = tx.Exec(ctx, fmt.Sprintf("SELECT setval($1::regclass, COALESCE(MAX(%[1]s), 1), MAX(%[1]s) IS NOT NULL) FROM %[2]s",
			column, pgx.Identifier{schema, sequence.ownerTable}.Sanitize()), pgx.Identifier{schema, sequence.name}.Sanitize()); err != nil {
			return 0, fmt.Errorf("advance sequence %s: %w", sequence.name, err)
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit the import: %w", err)
	}
	return rows, nil
}

func deferForeignKeys(ctx context.Context, tx pgx.Tx, schemaOID uint32) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT format('ALTER TABLE %s ALTER CONSTRAINT %I', conrelid::regclass, conname)
		FROM pg_constraint
		WHERE contype = 'f' AND NOT condeferrable AND connamespace = $1`, schemaOID)
	if err != nil {
		return nil, fmt.Errorf("query PostgreSQL foreign keys: %w", err)
	}
	constraints, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("read PostgreSQL foreign keys: %w", err)
	}
	for _, constraint := range constraints {
		if _, err = tx.Exec(ctx, constraint+" DEFERRABLE INITIALLY DEFERRED"); err != nil {
			return nil, fmt.Errorf("postpone a foreign key check: %w", err)
		}
	}
	return constraints, nil
}

func importTable(ctx context.Context, source *DB, tx pgx.Tx, name string, table postgresTable) (int64, error) {
	var present, missing int
	columns, kinds := make([]string, len(table.columns)), make([]string, len(table.columns))
	for index, column := range table.columns {
		columns[index] = pgx.Identifier{column}.Sanitize()
		for _, kind := range []string{"bytea", "jsonb"} {
			if strings.Contains(table.create, columns[index]+" "+kind) {
				kinds[index] = kind
			}
		}
		if err := source.Writer.QueryRowContext(ctx, "SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ? COLLATE NOCASE", table.name, column).Scan(&present); err != nil {
			return 0, err
		}
		missing += 1 - present
	}
	if missing > 0 {
		return 0, fmt.Errorf("SQLite lacks %d of its columns", missing)
	}
	selected := strings.Join(columns, ", ")
	rows, err := source.Writer.QueryContext(ctx, "SELECT "+selected+" FROM "+pgx.Identifier{table.name}.Sanitize())
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	reader, writer := io.Pipe()
	defer func() { _ = reader.Close() }()
	go func() {
		output := bufio.NewWriter(writer)
		values, targets := make([]any, len(columns)), make([]any, len(columns))
		for index := range values {
			targets[index] = &values[index]
		}
		var copyErr error
		for copyErr == nil && rows.Next() {
			if copyErr = rows.Scan(targets...); copyErr != nil {
				break
			}
			for index, value := range values {
				if index > 0 {
					_ = output.WriteByte('\t')
				}
				_, _ = output.WriteString(copyText(value, kinds[index]))
			}
			copyErr = output.WriteByte('\n')
		}
		writer.CloseWithError(errors.Join(copyErr, rows.Err(), output.Flush()))
	}()
	tag, err := tx.Conn().PgConn().CopyFrom(ctx, reader, fmt.Sprintf("COPY %s (%s) FROM STDIN", name, selected))
	return tag.RowsAffected(), err
}

func copyText(value any, kind string) string {
	var text string
	switch typed := value.(type) {
	case nil:
		return `\N`
	case []byte:
		text = string(typed)
	case time.Time:
		text = typed.UTC().Format(time.RFC3339Nano)
	case float64:
		text = strconv.FormatFloat(typed, 'g', -1, 64)
	default:
		text = fmt.Sprint(typed)
	}
	switch kind {
	case "bytea":
		return `\\x` + hex.EncodeToString([]byte(text))
	case "jsonb":
		text = jsonNULRemove.Replace(text)
	}
	return copyEscaper.Replace(strings.ToValidUTF8(text, "\uFFFD"))
}
