package database

import (
	"archive/tar"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type (
	postgresDumpMeta struct {
		Schema     string                      `json:"schema"`
		Extensions []string                    `json:"extensions,omitempty"`
		PreData    []string                    `json:"preData,omitempty"`
		Tables     []postgresDumpTable         `json:"tables,omitempty"`
		Sequences  []postgresDumpSequenceState `json:"sequences,omitempty"`
		PostData   []string                    `json:"postData,omitempty"`
		Version    int                         `json:"version"`
	}

	postgresDumpTable struct {
		Name    string   `json:"name"`
		File    string   `json:"file"`
		Columns []string `json:"columns"`
	}

	postgresDumpSequenceState struct {
		Name        string `json:"name"`
		OwnerTable  string `json:"ownerTable,omitempty"`
		OwnerColumn string `json:"ownerColumn,omitempty"`
		LastValue   int64  `json:"lastValue"`
		IsCalled    bool   `json:"isCalled"`
		IsIdentity  bool   `json:"isIdentity,omitempty"`
	}

	postgresSequence struct {
		name        string
		dataType    string
		depType     string
		ownerTable  string
		ownerColumn string
		startValue  int64
		minValue    int64
		maxValue    int64
		increment   int64
		cacheSize   int64
		lastValue   int64
		cycle       bool
		isCalled    bool
	}

	postgresTable struct {
		name    string
		create  string
		copyTo  string
		file    string
		columns []string
		oid     uint32
	}
)

const (
	postgresDumpFormatVersion = 1
	postgresDumpMetaName      = "meta.json"
)

// DumpPostgres writes a transactionally consistent logical dump of the current
// PostgreSQL schema (DDL, data, sequences, constraints, indexes, views,
// functions, and triggers) into an uncompressed tar archive at destinationPath.
func DumpPostgres(ctx context.Context, databaseURL, destinationPath string) (err error) {
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("connect to PostgreSQL for backup: %w", err)
	}
	defer func() {
		err = errors.Join(err, conn.Close(context.WithoutCancel(ctx)))
	}()

	tx, err := conn.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return fmt.Errorf("begin PostgreSQL backup transaction: %w", err)
	}
	defer func() {
		// Read-only snapshot transaction; rollback on exit is best-effort cleanup.
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	for _, setting := range []string{
		"SET LOCAL DateStyle = 'ISO, MDY'",
		"SET LOCAL IntervalStyle = 'postgres'",
		"SET LOCAL TimeZone = 'UTC'",
		"SET LOCAL standard_conforming_strings = on",
	} {
		if _, err = tx.Exec(ctx, setting); err != nil {
			return fmt.Errorf("configure PostgreSQL backup session: %w", err)
		}
	}

	var schema string
	if err = tx.QueryRow(ctx, "SELECT COALESCE(current_schema(), '')").Scan(&schema); err != nil {
		return fmt.Errorf("resolve PostgreSQL schema: %w", err)
	}
	if schema == "" {
		return errors.New("cannot resolve current PostgreSQL schema (empty search_path)")
	}
	var schemaOID uint32
	if err = tx.QueryRow(ctx, "SELECT oid FROM pg_namespace WHERE nspname = $1", schema).Scan(&schemaOID); err != nil {
		return fmt.Errorf("resolve PostgreSQL schema %q: %w", schema, err)
	}

	extensions, err := queryPostgresExtensions(ctx, tx)
	if err != nil {
		return err
	}
	enums, err := queryPostgresEnumDDL(ctx, tx, schema, schemaOID)
	if err != nil {
		return err
	}
	sequences, err := queryPostgresSequences(ctx, tx, schema, schemaOID)
	if err != nil {
		return err
	}
	tables, err := queryPostgresTables(ctx, tx, schema, schemaOID)
	if err != nil {
		return err
	}
	nonFKConstraints, fkConstraints, err := queryPostgresConstraints(ctx, tx, schema, schemaOID)
	if err != nil {
		return err
	}
	indexes, err := queryPostgresIndexes(ctx, tx, schemaOID)
	if err != nil {
		return err
	}
	views, err := queryPostgresViews(ctx, tx, schema, schemaOID)
	if err != nil {
		return err
	}
	functions, err := queryPostgresFunctions(ctx, tx, schemaOID)
	if err != nil {
		return err
	}
	triggers, err := queryPostgresTriggers(ctx, tx, schemaOID)
	if err != nil {
		return err
	}

	preData := make([]string, 0, len(enums)+len(sequences)*2+len(tables))
	preData = append(preData, enums...)
	for _, seq := range sequences {
		if seq.depType == "i" {
			continue
		}
		preData = append(preData, createSequenceSQL(schema, seq))
	}
	for _, tbl := range tables {
		preData = append(preData, tbl.create)
	}
	for _, seq := range sequences {
		if seq.depType != "a" || seq.ownerTable == "" || seq.ownerColumn == "" {
			continue
		}
		preData = append(preData, fmt.Sprintf(
			"ALTER SEQUENCE %s OWNED BY %s.%s",
			pgx.Identifier{schema, seq.name}.Sanitize(),
			pgx.Identifier{schema, seq.ownerTable}.Sanitize(),
			pgx.Identifier{seq.ownerColumn}.Sanitize(),
		))
	}

	dumpTables := make([]postgresDumpTable, 0, len(tables))
	for _, tbl := range tables {
		if len(tbl.columns) == 0 {
			continue
		}
		dumpTables = append(dumpTables, postgresDumpTable{ //exhaustruct:enforce
			Name:    tbl.name,
			Columns: tbl.columns,
			File:    tbl.file,
		})
	}

	sequenceStates := make([]postgresDumpSequenceState, 0, len(sequences))
	for _, seq := range sequences {
		sequenceStates = append(sequenceStates, postgresDumpSequenceState{ //exhaustruct:enforce
			Name:        seq.name,
			OwnerTable:  seq.ownerTable,
			OwnerColumn: seq.ownerColumn,
			LastValue:   seq.lastValue,
			IsCalled:    seq.isCalled,
			IsIdentity:  seq.depType == "i",
		})
	}

	postData := make([]string, 0, len(nonFKConstraints)+len(indexes)+len(fkConstraints)+len(views)+len(functions)+len(triggers))
	postData = append(postData, nonFKConstraints...)
	postData = append(postData, indexes...)
	postData = append(postData, fkConstraints...)
	postData = append(postData, views...)
	postData = append(postData, functions...)
	postData = append(postData, triggers...)

	meta := postgresDumpMeta{ //exhaustruct:enforce
		Version:    postgresDumpFormatVersion,
		Schema:     schema,
		Extensions: extensions,
		PreData:    preData,
		Tables:     dumpTables,
		Sequences:  sequenceStates,
		PostData:   postData,
	}
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("encode PostgreSQL dump metadata: %w", err)
	}

	outFile, err := os.OpenFile(destinationPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("create PostgreSQL dump file: %w", err)
	}
	defer func() {
		err = errors.Join(err, outFile.Close())
	}()

	tw := tar.NewWriter(outFile)
	if err = tw.WriteHeader(&tar.Header{
		Name:    postgresDumpMetaName,
		Mode:    0o600,
		Size:    int64(len(metaBytes)),
		ModTime: time.Unix(0, 0).UTC(),
	}); err != nil {
		return fmt.Errorf("write PostgreSQL dump metadata header: %w", err)
	}
	if _, err = tw.Write(metaBytes); err != nil {
		return fmt.Errorf("write PostgreSQL dump metadata: %w", err)
	}

	scratchDir := filepath.Dir(destinationPath)
	for _, tbl := range tables {
		if tbl.copyTo == "" {
			continue
		}
		if copyErr := writeTableCopyToTar(ctx, tx, tw, scratchDir, tbl); copyErr != nil {
			return copyErr
		}
	}
	if err = tw.Close(); err != nil {
		return fmt.Errorf("finalize PostgreSQL dump archive: %w", err)
	}
	if err = outFile.Sync(); err != nil {
		return fmt.Errorf("sync PostgreSQL dump archive: %w", err)
	}
	return nil
}

// RestorePostgres replaces all non-extension objects in the current PostgreSQL
// schema with the contents of dumpPath inside a single transaction.
func RestorePostgres(ctx context.Context, databaseURL, dumpPath string) (err error) {
	inFile, err := os.Open(dumpPath)
	if err != nil {
		return fmt.Errorf("open PostgreSQL dump file: %w", err)
	}
	defer func() {
		err = errors.Join(err, inFile.Close())
	}()

	tr := tar.NewReader(inFile)
	hdr, err := tr.Next()
	if err != nil {
		return fmt.Errorf("read PostgreSQL dump metadata header: %w", err)
	}
	if hdr.Name != postgresDumpMetaName {
		return fmt.Errorf("unexpected first entry %q in PostgreSQL dump archive", hdr.Name)
	}
	metaBytes, err := io.ReadAll(tr)
	if err != nil {
		return fmt.Errorf("read PostgreSQL dump metadata: %w", err)
	}
	var meta postgresDumpMeta
	if err = json.Unmarshal(metaBytes, &meta); err != nil {
		return fmt.Errorf("decode PostgreSQL dump metadata: %w", err)
	}
	if meta.Version != postgresDumpFormatVersion || strings.TrimSpace(meta.Schema) == "" {
		return fmt.Errorf("unsupported or incomplete PostgreSQL dump format version %d", meta.Version)
	}

	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("connect to PostgreSQL for restore: %w", err)
	}
	defer func() {
		err = errors.Join(err, conn.Close(context.WithoutCancel(ctx)))
	}()

	tx, err := conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin PostgreSQL restore transaction: %w", err)
	}
	defer func() {
		// No-op after Commit; rollback on failure is best-effort cleanup.
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	var currentSchema string
	if err = tx.QueryRow(ctx, "SELECT COALESCE(current_schema(), '')").Scan(&currentSchema); err != nil {
		return fmt.Errorf("resolve target PostgreSQL schema: %w", err)
	}
	if currentSchema != meta.Schema {
		return fmt.Errorf("PostgreSQL backup schema %q does not match target schema %q", meta.Schema, currentSchema)
	}
	var schemaOID uint32
	if err = tx.QueryRow(ctx, "SELECT oid FROM pg_namespace WHERE nspname = $1", currentSchema).Scan(&schemaOID); err != nil {
		return fmt.Errorf("resolve target PostgreSQL schema %q: %w", currentSchema, err)
	}

	for _, setting := range []string{
		"SET LOCAL check_function_bodies = false",
		"SET LOCAL DateStyle = 'ISO, MDY'",
		"SET LOCAL IntervalStyle = 'postgres'",
		"SET LOCAL TimeZone = 'UTC'",
		"SET LOCAL standard_conforming_strings = on",
	} {
		if _, err = tx.Exec(ctx, setting); err != nil {
			return fmt.Errorf("configure PostgreSQL restore session: %w", err)
		}
	}
	if extErr := ensurePostgresExtensions(ctx, tx, meta.Extensions); extErr != nil {
		return extErr
	}
	if dropErr := dropPostgresSchemaObjects(ctx, tx, currentSchema, schemaOID); dropErr != nil {
		return dropErr
	}

	if preErr := restorePostgresDDL(ctx, tx, meta.PreData, []string{
		"CREATE TYPE ",
		"CREATE SEQUENCE ",
		"CREATE TABLE ",
		"ALTER SEQUENCE ",
	}, "pre-data"); preErr != nil {
		return preErr
	}

	if copyErr := restorePostgresTableStreams(ctx, tx, tr, meta.Schema, meta.Tables); copyErr != nil {
		return copyErr
	}

	if seqErr := restorePostgresSequences(ctx, tx, meta.Schema, meta.Sequences); seqErr != nil {
		return seqErr
	}

	if postErr := restorePostgresDDL(ctx, tx, meta.PostData, []string{
		"ALTER TABLE ONLY ",
		"CREATE INDEX ",
		"CREATE UNIQUE INDEX ",
		"CREATE VIEW ",
		"CREATE FUNCTION ",
		"CREATE OR REPLACE FUNCTION ",
		"CREATE PROCEDURE ",
		"CREATE OR REPLACE PROCEDURE ",
		"CREATE TRIGGER ",
	}, "post-data"); postErr != nil {
		return postErr
	}

	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit PostgreSQL restore transaction: %w", err)
	}
	return nil
}

func restorePostgresDDL(ctx context.Context, tx pgx.Tx, statements, allowedPrefixes []string, stage string) error {
	for _, stmt := range statements {
		trimmed := strings.TrimSpace(stmt)
		allowed := false
		for _, prefix := range allowedPrefixes {
			if strings.HasPrefix(trimmed, prefix) {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Errorf("unexpected SQL statement in PostgreSQL %s DDL", stage)
		}
		if _, err := tx.Conn().PgConn().ExecParams(ctx, stmt, nil, nil, nil, nil).Close(); err != nil {
			return fmt.Errorf("execute PostgreSQL %s DDL: %w", stage, err)
		}
	}
	return nil
}

func restorePostgresTableStreams(ctx context.Context, tx pgx.Tx, tr *tar.Reader, schema string, tables []postgresDumpTable) error {
	expectedTables := make(map[string]postgresDumpTable, len(tables))
	for _, tbl := range tables {
		if tbl.Name == "" || len(tbl.Columns) == 0 {
			return fmt.Errorf("invalid table entry %q in PostgreSQL dump archive", tbl.Name)
		}
		expectedTables[tbl.File] = tbl
	}
	restoredTables := make(map[string]struct{}, len(tables))
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read PostgreSQL dump table stream: %w", err)
		}
		tbl, ok := expectedTables[hdr.Name]
		if !ok {
			return fmt.Errorf("unexpected table stream %q in PostgreSQL dump archive", hdr.Name)
		}
		quotedCols := make([]string, 0, len(tbl.Columns))
		for _, col := range tbl.Columns {
			quotedCols = append(quotedCols, pgx.Identifier{col}.Sanitize())
		}
		copyFrom := fmt.Sprintf("COPY %s (%s) FROM STDIN", pgx.Identifier{schema, tbl.Name}.Sanitize(), strings.Join(quotedCols, ", "))
		if _, err = tx.Conn().PgConn().CopyFrom(ctx, tr, copyFrom); err != nil {
			return fmt.Errorf("restore PostgreSQL table %q: %w", tbl.Name, err)
		}
		restoredTables[hdr.Name] = struct{}{}
	}
	if len(restoredTables) != len(expectedTables) {
		return fmt.Errorf("incomplete PostgreSQL dump archive: restored %d of %d tables", len(restoredTables), len(expectedTables))
	}
	return nil
}

func restorePostgresSequences(ctx context.Context, tx pgx.Tx, schema string, sequences []postgresDumpSequenceState) error {
	for _, seq := range sequences {
		if seq.IsIdentity && seq.OwnerTable != "" && seq.OwnerColumn != "" {
			qualifiedTable := pgx.Identifier{schema, seq.OwnerTable}.Sanitize()
			if _, err := tx.Exec(ctx, "SELECT pg_catalog.setval(pg_get_serial_sequence($1, $2)::regclass, $3, $4)", qualifiedTable, seq.OwnerColumn, seq.LastValue, seq.IsCalled); err != nil {
				return fmt.Errorf("restore PostgreSQL identity sequence for %q.%q: %w", seq.OwnerTable, seq.OwnerColumn, err)
			}
			continue
		}
		qualifiedSeq := pgx.Identifier{schema, seq.Name}.Sanitize()
		if _, err := tx.Exec(ctx, "SELECT pg_catalog.setval($1::regclass, $2, $3)", qualifiedSeq, seq.LastValue, seq.IsCalled); err != nil {
			return fmt.Errorf("restore PostgreSQL sequence %q: %w", seq.Name, err)
		}
	}
	return nil
}

func writeTableCopyToTar(ctx context.Context, tx pgx.Tx, tw *tar.Writer, scratchDir string, tbl postgresTable) error {
	tmp, err := os.CreateTemp(scratchDir, ".arcane-pgcopy-*")
	if err != nil {
		return fmt.Errorf("create scratch file for table %q: %w", tbl.name, err)
	}
	tmpPath := tmp.Name()
	defer func() {
		// Best-effort cleanup of the temporary per-table copy scratch file after its bytes are copied into the tar archive.
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}()

	if _, err = tx.Conn().PgConn().CopyTo(ctx, tmp, tbl.copyTo); err != nil {
		return fmt.Errorf("copy PostgreSQL table %q: %w", tbl.name, err)
	}
	info, err := tmp.Stat()
	if err != nil {
		return fmt.Errorf("stat scratch file for table %q: %w", tbl.name, err)
	}
	if _, err = tmp.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewind scratch file for table %q: %w", tbl.name, err)
	}
	if err = tw.WriteHeader(&tar.Header{
		Name:    tbl.file,
		Mode:    0o600,
		Size:    info.Size(),
		ModTime: time.Unix(0, 0).UTC(),
	}); err != nil {
		return fmt.Errorf("write tar header for table %q: %w", tbl.name, err)
	}
	if _, err = io.Copy(tw, tmp); err != nil {
		return fmt.Errorf("write tar data for table %q: %w", tbl.name, err)
	}
	return nil
}

func queryPostgresExtensions(ctx context.Context, tx pgx.Tx) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT extname
		FROM pg_extension
		WHERE extname <> 'plpgsql'
		ORDER BY extname
	`)
	if err != nil {
		return nil, fmt.Errorf("query PostgreSQL extensions: %w", err)
	}
	defer rows.Close()
	var extensions []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan PostgreSQL extension: %w", err)
		}
		extensions = append(extensions, name)
	}
	return extensions, rows.Err()
}

func queryPostgresEnumDDL(ctx context.Context, tx pgx.Tx, schema string, schemaOID uint32) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT t.typname, array_agg(e.enumlabel ORDER BY e.enumsortorder)
		FROM pg_type t
		JOIN pg_enum e ON e.enumtypid = t.oid
		WHERE t.typnamespace = $1
		  AND t.typtype = 'e'
		  AND NOT EXISTS (
		      SELECT 1 FROM pg_depend d
		      WHERE d.classid = 'pg_type'::regclass AND d.objid = t.oid AND d.deptype = 'e'
		  )
		GROUP BY t.typname
		ORDER BY t.typname
	`, schemaOID)
	if err != nil {
		return nil, fmt.Errorf("query PostgreSQL enum types: %w", err)
	}
	defer rows.Close()
	var statements []string
	for rows.Next() {
		var name string
		var labels []string
		if err = rows.Scan(&name, &labels); err != nil {
			return nil, fmt.Errorf("scan PostgreSQL enum type: %w", err)
		}
		quoted := make([]string, 0, len(labels))
		for _, label := range labels {
			quoted = append(quoted, "'"+strings.ReplaceAll(label, "'", "''")+"'")
		}
		statements = append(statements, fmt.Sprintf("CREATE TYPE %s AS ENUM (%s)", pgx.Identifier{schema, name}.Sanitize(), strings.Join(quoted, ", ")))
	}
	return statements, rows.Err()
}

func queryPostgresSequences(ctx context.Context, tx pgx.Tx, schema string, schemaOID uint32) ([]postgresSequence, error) {
	rows, err := tx.Query(ctx, `
		SELECT
			c.relname,
			format_type(s.seqtypid, NULL),
			s.seqstart,
			s.seqmin,
			s.seqmax,
			s.seqincrement,
			s.seqcycle,
			s.seqcache,
			COALESCE(d.deptype::text, ''),
			COALESCE(t.relname, ''),
			COALESCE(a.attname, '')
		FROM pg_class c
		JOIN pg_sequence s ON s.seqrelid = c.oid
		LEFT JOIN pg_depend d
			ON d.classid = 'pg_class'::regclass
		   AND d.objid = c.oid
		   AND d.refclassid = 'pg_class'::regclass
		   AND d.deptype IN ('a', 'i')
		LEFT JOIN pg_class t ON t.oid = d.refobjid
		LEFT JOIN pg_attribute a ON a.attrelid = d.refobjid AND a.attnum = d.refobjsubid
		WHERE c.relnamespace = $1
		  AND c.relkind = 'S'
		  AND NOT EXISTS (
		      SELECT 1 FROM pg_depend ed
		      WHERE ed.classid = 'pg_class'::regclass AND ed.objid = c.oid AND ed.deptype = 'e'
		  )
		ORDER BY c.relname
	`, schemaOID)
	if err != nil {
		return nil, fmt.Errorf("query PostgreSQL sequences: %w", err)
	}
	var sequences []postgresSequence
	for rows.Next() {
		var seq postgresSequence
		if err = rows.Scan(
			&seq.name, &seq.dataType, &seq.startValue, &seq.minValue, &seq.maxValue,
			&seq.increment, &seq.cycle, &seq.cacheSize, &seq.depType, &seq.ownerTable, &seq.ownerColumn,
		); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan PostgreSQL sequence: %w", err)
		}
		sequences = append(sequences, seq)
	}
	rows.Close()
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	for index, seq := range sequences {
		query := "SELECT last_value, is_called FROM " + pgx.Identifier{schema, seq.name}.Sanitize()
		if err = tx.QueryRow(ctx, query).Scan(&sequences[index].lastValue, &sequences[index].isCalled); err != nil {
			return nil, fmt.Errorf("read PostgreSQL sequence %q state: %w", seq.name, err)
		}
	}
	return sequences, nil
}

func queryPostgresTables(ctx context.Context, tx pgx.Tx, schema string, schemaOID uint32) ([]postgresTable, error) {
	rows, err := tx.Query(ctx, `
		SELECT c.oid, c.relname
		FROM pg_class c
		WHERE c.relnamespace = $1
		  AND c.relkind = 'r'
		  AND NOT EXISTS (
		      SELECT 1 FROM pg_depend d
		      WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e'
		  )
		ORDER BY c.relname
	`, schemaOID)
	if err != nil {
		return nil, fmt.Errorf("query PostgreSQL tables: %w", err)
	}
	var tables []postgresTable
	for rows.Next() {
		var oid uint32
		var name string
		if err = rows.Scan(&oid, &name); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan PostgreSQL table: %w", err)
		}
		tables = append(tables, postgresTable{oid: oid, name: name})
	}
	rows.Close()
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}

	for index, tbl := range tables {
		colRows, colErr := tx.Query(ctx, `
			SELECT
				a.attname,
				format_type(a.atttypid, a.atttypmod),
				a.attnotnull,
				a.attidentity::text,
				a.attgenerated::text,
				COALESCE(pg_get_expr(ad.adbin, ad.adrelid), ''),
				COALESCE(col.collname, ''),
				COALESCE(colns.nspname, '')
			FROM pg_attribute a
			LEFT JOIN pg_attrdef ad ON ad.adrelid = a.attrelid AND ad.adnum = a.attnum
			LEFT JOIN pg_collation col
				ON col.oid = a.attcollation
			   AND a.attcollation <> 0
			   AND a.attcollation <> (SELECT typcollation FROM pg_type WHERE oid = a.atttypid)
			LEFT JOIN pg_namespace colns ON colns.oid = col.collnamespace
			WHERE a.attrelid = $1
			  AND a.attnum > 0
			  AND NOT a.attisdropped
			ORDER BY a.attnum
		`, tbl.oid)
		if colErr != nil {
			return nil, fmt.Errorf("query PostgreSQL columns for %q: %w", tbl.name, colErr)
		}
		var colDefs, rawCols, copyCols []string
		for colRows.Next() {
			var colName, dataType, identity, generated, defaultExpr, collName, collSchema string
			var notNull bool
			if err = colRows.Scan(&colName, &dataType, &notNull, &identity, &generated, &defaultExpr, &collName, &collSchema); err != nil {
				colRows.Close()
				return nil, fmt.Errorf("scan PostgreSQL column for %q: %w", tbl.name, err)
			}
			var def strings.Builder
			def.WriteString(pgx.Identifier{colName}.Sanitize())
			def.WriteByte(' ')
			def.WriteString(dataType)
			if collName != "" {
				def.WriteString(" COLLATE ")
				def.WriteString(pgx.Identifier{collSchema, collName}.Sanitize())
			}
			if notNull {
				def.WriteString(" NOT NULL")
			}
			switch {
			case identity == "a":
				def.WriteString(" GENERATED ALWAYS AS IDENTITY")
			case identity == "d":
				def.WriteString(" GENERATED BY DEFAULT AS IDENTITY")
			case generated == "s":
				def.WriteString(" GENERATED ALWAYS AS (")
				def.WriteString(defaultExpr)
				def.WriteString(") STORED")
			case defaultExpr != "":
				def.WriteString(" DEFAULT ")
				def.WriteString(defaultExpr)
			}
			colDefs = append(colDefs, def.String())
			if generated == "" {
				rawCols = append(rawCols, colName)
				copyCols = append(copyCols, pgx.Identifier{colName}.Sanitize())
			}
		}
		colRows.Close()
		if colRowsErr := colRows.Err(); colRowsErr != nil {
			return nil, colRowsErr
		}
		qualified := pgx.Identifier{schema, tbl.name}.Sanitize()
		var copyTo, file string
		if len(copyCols) > 0 {
			copyTo = fmt.Sprintf("COPY %s (%s) TO STDOUT", qualified, strings.Join(copyCols, ", "))
			file = fmt.Sprintf("data/%04d_%s.copy", index, tbl.name)
		}
		tables[index] = postgresTable{ //exhaustruct:enforce
			oid:     tbl.oid,
			name:    tbl.name,
			create:  fmt.Sprintf("CREATE TABLE %s (%s)", qualified, strings.Join(colDefs, ", ")),
			copyTo:  copyTo,
			file:    file,
			columns: rawCols,
		}
	}
	return tables, nil
}

func queryPostgresConstraints(ctx context.Context, tx pgx.Tx, schema string, schemaOID uint32) (nonFK, fk []string, err error) {
	rows, err := tx.Query(ctx, `
		SELECT
			cl.relname,
			con.conname,
			con.contype::text,
			pg_get_constraintdef(con.oid, true)
		FROM pg_constraint con
		JOIN pg_class cl ON cl.oid = con.conrelid
		WHERE cl.relnamespace = $1
		  AND cl.relkind = 'r'
		  AND con.contype IN ('p', 'u', 'c', 'x', 'f')
		  AND NOT EXISTS (
		      SELECT 1 FROM pg_depend d
		      WHERE d.classid = 'pg_class'::regclass AND d.objid = cl.oid AND d.deptype = 'e'
		  )
		ORDER BY
			CASE con.contype WHEN 'p' THEN 1 WHEN 'u' THEN 2 WHEN 'c' THEN 3 WHEN 'x' THEN 4 WHEN 'f' THEN 5 END,
			cl.relname,
			con.conname
	`, schemaOID)
	if err != nil {
		return nil, nil, fmt.Errorf("query PostgreSQL constraints: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var tableName, conName, conType, def string
		if err = rows.Scan(&tableName, &conName, &conType, &def); err != nil {
			return nil, nil, fmt.Errorf("scan PostgreSQL constraint: %w", err)
		}
		stmt := fmt.Sprintf("ALTER TABLE ONLY %s ADD CONSTRAINT %s %s", pgx.Identifier{schema, tableName}.Sanitize(), pgx.Identifier{conName}.Sanitize(), def)
		if conType == "f" {
			fk = append(fk, stmt)
		} else {
			nonFK = append(nonFK, stmt)
		}
	}
	return nonFK, fk, rows.Err()
}

func queryPostgresIndexes(ctx context.Context, tx pgx.Tx, schemaOID uint32) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT pg_get_indexdef(i.indexrelid)
		FROM pg_index i
		JOIN pg_class ic ON ic.oid = i.indexrelid
		JOIN pg_class tc ON tc.oid = i.indrelid
		WHERE tc.relnamespace = $1
		  AND tc.relkind = 'r'
		  AND NOT EXISTS (
		      SELECT 1 FROM pg_constraint con
		      WHERE con.conindid = i.indexrelid AND con.contype IN ('p', 'u', 'x')
		  )
		  AND NOT EXISTS (
		      SELECT 1 FROM pg_depend d
		      WHERE d.classid = 'pg_class'::regclass AND d.objid = tc.oid AND d.deptype = 'e'
		  )
		ORDER BY tc.relname, ic.relname
	`, schemaOID)
	if err != nil {
		return nil, fmt.Errorf("query PostgreSQL indexes: %w", err)
	}
	defer rows.Close()
	var indexes []string
	for rows.Next() {
		var def string
		if err = rows.Scan(&def); err != nil {
			return nil, fmt.Errorf("scan PostgreSQL index: %w", err)
		}
		indexes = append(indexes, def)
	}
	return indexes, rows.Err()
}

func queryPostgresViews(ctx context.Context, tx pgx.Tx, schema string, schemaOID uint32) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT c.relname, pg_get_viewdef(c.oid, true)
		FROM pg_class c
		WHERE c.relnamespace = $1
		  AND c.relkind = 'v'
		  AND NOT EXISTS (
		      SELECT 1 FROM pg_depend d
		      WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e'
		  )
		ORDER BY c.oid
	`, schemaOID)
	if err != nil {
		return nil, fmt.Errorf("query PostgreSQL views: %w", err)
	}
	defer rows.Close()
	var views []string
	for rows.Next() {
		var name, def string
		if err = rows.Scan(&name, &def); err != nil {
			return nil, fmt.Errorf("scan PostgreSQL view: %w", err)
		}
		views = append(views, fmt.Sprintf("CREATE VIEW %s AS %s", pgx.Identifier{schema, name}.Sanitize(), def))
	}
	return views, rows.Err()
}

func queryPostgresFunctions(ctx context.Context, tx pgx.Tx, schemaOID uint32) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT pg_get_functiondef(p.oid)
		FROM pg_proc p
		JOIN pg_language l ON l.oid = p.prolang
		WHERE p.pronamespace = $1
		  AND p.prokind IN ('f', 'p')
		  AND NOT EXISTS (
		      SELECT 1 FROM pg_depend d
		      WHERE d.classid = 'pg_proc'::regclass AND d.objid = p.oid AND d.deptype = 'e'
		  )
		ORDER BY (l.lanname = 'sql') DESC, p.oid
	`, schemaOID)
	if err != nil {
		return nil, fmt.Errorf("query PostgreSQL functions: %w", err)
	}
	defer rows.Close()
	var functions []string
	for rows.Next() {
		var def string
		if err = rows.Scan(&def); err != nil {
			return nil, fmt.Errorf("scan PostgreSQL function: %w", err)
		}
		functions = append(functions, def)
	}
	return functions, rows.Err()
}

func queryPostgresTriggers(ctx context.Context, tx pgx.Tx, schemaOID uint32) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT pg_get_triggerdef(t.oid, true)
		FROM pg_trigger t
		JOIN pg_class c ON c.oid = t.tgrelid
		WHERE c.relnamespace = $1
		  AND NOT t.tgisinternal
		  AND NOT EXISTS (
		      SELECT 1 FROM pg_depend d
		      WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e'
		  )
		ORDER BY c.relname, t.tgname
	`, schemaOID)
	if err != nil {
		return nil, fmt.Errorf("query PostgreSQL triggers: %w", err)
	}
	defer rows.Close()
	var triggers []string
	for rows.Next() {
		var def string
		if err = rows.Scan(&def); err != nil {
			return nil, fmt.Errorf("scan PostgreSQL trigger: %w", err)
		}
		triggers = append(triggers, def)
	}
	return triggers, rows.Err()
}

func ensurePostgresExtensions(ctx context.Context, tx pgx.Tx, required []string) error {
	if len(required) == 0 {
		return nil
	}
	existing, err := queryPostgresExtensions(ctx, tx)
	if err != nil {
		return err
	}
	installed := make(map[string]struct{}, len(existing))
	for _, name := range existing {
		installed[name] = struct{}{}
	}
	for _, name := range required {
		if _, ok := installed[name]; ok {
			continue
		}
		if _, err = tx.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS "+pgx.Identifier{name}.Sanitize()); err != nil {
			return fmt.Errorf("create PostgreSQL extension %q: %w", name, err)
		}
	}
	return nil
}

func dropPostgresSchemaObjects(ctx context.Context, tx pgx.Tx, schema string, schemaOID uint32) error {
	var statements []string

	classRows, err := tx.Query(ctx, `
		SELECT c.relkind::text, c.relname
		FROM pg_class c
		WHERE c.relnamespace = $1
		  AND c.relkind IN ('v', 'm', 'r', 'p', 'S')
		  AND NOT EXISTS (
		      SELECT 1 FROM pg_depend d
		      WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e'
		  )
		ORDER BY CASE c.relkind WHEN 'v' THEN 1 WHEN 'm' THEN 2 WHEN 'r' THEN 3 WHEN 'p' THEN 4 WHEN 'S' THEN 5 END, c.relname
	`, schemaOID)
	if err != nil {
		return fmt.Errorf("list PostgreSQL objects to drop: %w", err)
	}
	for classRows.Next() {
		var kind, name string
		if err = classRows.Scan(&kind, &name); err != nil {
			classRows.Close()
			return fmt.Errorf("scan PostgreSQL object to drop: %w", err)
		}
		qualified := pgx.Identifier{schema, name}.Sanitize()
		switch kind {
		case "v":
			statements = append(statements, "DROP VIEW IF EXISTS "+qualified+" CASCADE")
		case "m":
			statements = append(statements, "DROP MATERIALIZED VIEW IF EXISTS "+qualified+" CASCADE")
		case "r", "p":
			statements = append(statements, "DROP TABLE IF EXISTS "+qualified+" CASCADE")
		case "S":
			statements = append(statements, "DROP SEQUENCE IF EXISTS "+qualified+" CASCADE")
		}
	}
	classRows.Close()
	if classRowsErr := classRows.Err(); classRowsErr != nil {
		return classRowsErr
	}

	funcRows, err := tx.Query(ctx, `
		SELECT p.prokind::text, p.proname, pg_get_function_identity_arguments(p.oid)
		FROM pg_proc p
		WHERE p.pronamespace = $1
		  AND p.prokind IN ('f', 'p')
		  AND NOT EXISTS (
		      SELECT 1 FROM pg_depend d
		      WHERE d.classid = 'pg_proc'::regclass AND d.objid = p.oid AND d.deptype = 'e'
		  )
		ORDER BY p.proname
	`, schemaOID)
	if err != nil {
		return fmt.Errorf("list PostgreSQL functions to drop: %w", err)
	}
	for funcRows.Next() {
		var kind, name, args string
		if err = funcRows.Scan(&kind, &name, &args); err != nil {
			funcRows.Close()
			return fmt.Errorf("scan PostgreSQL function to drop: %w", err)
		}
		if kind == "p" {
			statements = append(statements, fmt.Sprintf("DROP PROCEDURE IF EXISTS %s(%s) CASCADE", pgx.Identifier{schema, name}.Sanitize(), args))
		} else {
			statements = append(statements, fmt.Sprintf("DROP FUNCTION IF EXISTS %s(%s) CASCADE", pgx.Identifier{schema, name}.Sanitize(), args))
		}
	}
	funcRows.Close()
	if funcRowsErr := funcRows.Err(); funcRowsErr != nil {
		return funcRowsErr
	}

	typeRows, err := tx.Query(ctx, `
		SELECT t.typname
		FROM pg_type t
		WHERE t.typnamespace = $1
		  AND t.typtype IN ('e', 'd')
		  AND NOT EXISTS (
		      SELECT 1 FROM pg_depend d
		      WHERE d.classid = 'pg_type'::regclass AND d.objid = t.oid AND d.deptype = 'e'
		  )
		ORDER BY t.typname
	`, schemaOID)
	if err != nil {
		return fmt.Errorf("list PostgreSQL types to drop: %w", err)
	}
	for typeRows.Next() {
		var name string
		if err = typeRows.Scan(&name); err != nil {
			typeRows.Close()
			return fmt.Errorf("scan PostgreSQL type to drop: %w", err)
		}
		statements = append(statements, "DROP TYPE IF EXISTS "+pgx.Identifier{schema, name}.Sanitize()+" CASCADE")
	}
	typeRows.Close()
	if typeRowsErr := typeRows.Err(); typeRowsErr != nil {
		return typeRowsErr
	}

	for _, stmt := range statements {
		if _, err = tx.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("drop existing PostgreSQL schema object: %w", err)
		}
	}
	return nil
}

func createSequenceSQL(schema string, seq postgresSequence) string {
	cycleClause := "NO CYCLE"
	if seq.cycle {
		cycleClause = "CYCLE"
	}
	return fmt.Sprintf(
		"CREATE SEQUENCE %s AS %s START WITH %d INCREMENT BY %d MINVALUE %d MAXVALUE %d CACHE %d %s",
		pgx.Identifier{schema, seq.name}.Sanitize(),
		seq.dataType,
		seq.startValue,
		seq.increment,
		seq.minValue,
		seq.maxValue,
		seq.cacheSize,
		cycleClause,
	)
}
