package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"slices"
	"strconv"
	"strings"
)

type insertRows struct {
	DBTX
	query string
	rows  [][]any
}

const insertBatchSize = 200

func (r *insertRows) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	if r.query != "" && r.query != query {
		return nil, errors.New("rows inserted together must use the same query")
	}
	r.query = query
	r.rows = append(r.rows, args)
	return driver.ResultNoRows, nil
}

func (r *insertRows) Value() (driver.Value, error) {
	return nil, errors.New("only a plain insert of one row can be repeated")
}

func (q *Queries) InsertRows[T any](ctx context.Context, insert func(*Queries, context.Context, T) error, rows []T) error {
	for batch := range slices.Chunk(rows, insertBatchSize) {
		collected := &insertRows{DBTX: q.db, rows: make([][]any, 0, len(batch))}
		queries := New(collected)
		for _, row := range batch {
			if err := insert(queries, ctx, row); err != nil {
				return err
			}
		}
		if _, err := q.db.ExecContext(ctx, collected.query, collected); err != nil {
			return err
		}
	}
	return nil
}

func (r *insertRows) expand(provider, query string, args []any) (string, []any) {
	before, values, _ := strings.Cut(query, "VALUES (")
	row, after, _ := strings.Cut(values, ")\n")
	placeholders := make([]string, len(r.rows[0]))
	for i := range placeholders {
		placeholders[i] = "$" + strconv.Itoa(i+1)
	}
	if row != strings.Join(placeholders, ", ") || strings.Contains(before+after, "$") {
		return query, args
	}
	args = make([]any, 0, len(r.rows)*len(placeholders))
	var out strings.Builder
	out.WriteString(before + "VALUES ")
	for i, values := range r.rows {
		if i > 0 {
			out.WriteString(", ")
		}
		for j, value := range values {
			args = append(args, value)
			placeholders[j] = "?"
			if provider == dbProviderPostgres {
				placeholders[j] = "$" + strconv.Itoa(len(args))
			}
		}
		out.WriteString("(" + strings.Join(placeholders, ", ") + ")")
	}
	return out.String() + "\n" + after, args
}
