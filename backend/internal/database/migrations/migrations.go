package migrations

import "embed"

const (
	BaselineVersion int64 = 94
)

var (
	//go:embed *.common.sql *.sqlite.sql
	SQLite embed.FS
	//go:embed *.common.sql *.postgres.sql
	Postgres embed.FS
)
