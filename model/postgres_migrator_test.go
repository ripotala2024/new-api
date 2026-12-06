package model

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

type stubPGColDef struct {
	name      string
	nullable  bool
	udtName   string
	charLen   interface{} // int64 or nil
	bitLen    int64       // 8 * typlen (-8 for varlena)
	defVal    interface{} // string or nil
	scanType  reflect.Type
}

type stubPGConnector struct {
	mu       sync.Mutex
	cols     []stubPGColDef
	indexes  []string
	executed []string
}

func (c *stubPGConnector) Connect(context.Context) (driver.Conn, error) { return c, nil }
func (c *stubPGConnector) Driver() driver.Driver                        { return nil }
func (c *stubPGConnector) Prepare(string) (driver.Stmt, error)          { return nil, nil }
func (c *stubPGConnector) Close() error                                 { return nil }
func (c *stubPGConnector) Begin() (driver.Tx, error)                    { return nil, nil }

func (c *stubPGConnector) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.executed = append(c.executed, query)
	return driver.RowsAffected(0), nil
}

func (c *stubPGConnector) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	upper := strings.ToUpper(query)
	switch {
	case strings.Contains(upper, "CURRENT_DATABASE()"):
		return &stubPGRows{
			cols: []string{"current_database"},
			rows: [][]driver.Value{{"newapi"}},
		}, nil
	case strings.Contains(upper, "INFORMATION_SCHEMA.TABLES"):
		return &stubPGRows{
			cols: []string{"count"},
			rows: [][]driver.Value{{int64(1)}},
		}, nil
	case strings.Contains(upper, "PG_INDEXES"):
		if len(args) >= 2 {
			idxName, _ := args[1].Value.(string)
			for _, existing := range c.indexes {
				if existing == idxName {
					return &stubPGRows{cols: []string{"count"}, rows: [][]driver.Value{{int64(1)}}}, nil
				}
			}
		}
		return &stubPGRows{cols: []string{"count"}, rows: [][]driver.Value{{int64(0)}}}, nil
	case strings.Contains(upper, "INFORMATION_SCHEMA.COLUMNS") && strings.Contains(upper, "UDT_NAME"):
		rows := make([][]driver.Value, 0, len(c.cols))
		for _, col := range c.cols {
			rows = append(rows, []driver.Value{
				col.name, col.nullable, col.udtName, col.charLen, nil, nil, nil, nil, col.bitLen, col.defVal, nil, nil,
			})
		}
		return &stubPGRows{
			cols: []string{
				"column_name", "is_nullable", "udt_name", "character_maximum_length",
				"numeric_precision", "numeric_precision_radix", "numeric_scale",
				"datetime_precision", "bit_length", "column_default", "description", "identity_increment",
			},
			rows: rows,
		}, nil
	// GORM binds the limit as a PostgreSQL parameter (LIMIT $1/$2),
	// rather than always emitting a literal LIMIT 1. Supply column metadata
	// for both forms so migrator.ColumnType.SQLColumnType is populated.
	case strings.Contains(upper, "SELECT * FROM") && strings.Contains(upper, "LIMIT "):
		colNames := make([]string, 0, len(c.cols))
		scanTypes := make([]reflect.Type, 0, len(c.cols))
		dbTypes := make([]string, 0, len(c.cols))
		for _, col := range c.cols {
			colNames = append(colNames, col.name)
			scanTypes = append(scanTypes, col.scanType)
			dbTypes = append(dbTypes, strings.ToUpper(col.udtName))
		}
		return &stubPGRows{
			cols:      colNames,
			scanTypes: scanTypes,
			dbTypes:   dbTypes,
		}, nil
	case strings.Contains(upper, "CONSTRAINT_TYPE IN ('PRIMARY KEY', 'UNIQUE')"):
		return &stubPGRows{cols: []string{"constraint_name"}}, nil
	default:
		return &stubPGRows{cols: []string{"val"}}, nil
	}
}

func (c *stubPGConnector) alterQueries() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, q := range c.executed {
		if strings.Contains(strings.ToUpper(q), "ALTER TABLE") {
			out = append(out, q)
		}
	}
	return out
}

type stubPGRows struct {
	cols      []string
	scanTypes []reflect.Type
	dbTypes   []string
	rows      [][]driver.Value
	idx       int
}

func (r *stubPGRows) Columns() []string { return r.cols }
func (r *stubPGRows) Close() error      { return nil }
func (r *stubPGRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}
func (r *stubPGRows) ColumnTypeScanType(index int) reflect.Type {
	if index < len(r.scanTypes) && r.scanTypes[index] != nil {
		return r.scanTypes[index]
	}
	return reflect.TypeFor[string]()
}
func (r *stubPGRows) ColumnTypeDatabaseTypeName(index int) string {
	if index < len(r.dbTypes) {
		return r.dbTypes[index]
	}
	return ""
}

func pgLogsSchemaCols() []stubPGColDef {
	intT := reflect.TypeFor[int64]()
	strT := reflect.TypeFor[string]()
	boolT := reflect.TypeFor[bool]()
	fltT := reflect.TypeFor[float64]()
	return []stubPGColDef{
		{name: "id", nullable: false, udtName: "int8", bitLen: 64, defVal: "nextval('logs_id_seq'::regclass)", scanType: intT},
		{name: "user_id", nullable: true, udtName: "int8", bitLen: 64, scanType: intT},
		{name: "created_at", nullable: true, udtName: "int8", bitLen: 64, scanType: intT},
		{name: "type", nullable: true, udtName: "int8", bitLen: 64, scanType: intT},
		{name: "content", nullable: true, udtName: "text", bitLen: -8, scanType: strT},
		{name: "username", nullable: true, udtName: "text", bitLen: -8, defVal: "''::text", scanType: strT},
		{name: "token_name", nullable: true, udtName: "text", bitLen: -8, defVal: "''::text", scanType: strT},
		{name: "model_name", nullable: true, udtName: "text", bitLen: -8, defVal: "''::text", scanType: strT},
		{name: "quota", nullable: true, udtName: "int8", bitLen: 64, defVal: "0", scanType: intT},
		{name: "prompt_tokens", nullable: true, udtName: "int8", bitLen: 64, defVal: "0", scanType: intT},
		{name: "completion_tokens", nullable: true, udtName: "int8", bitLen: 64, defVal: "0", scanType: intT},
		{name: "use_time", nullable: true, udtName: "int8", bitLen: 64, defVal: "0", scanType: intT},
		{name: "is_stream", nullable: true, udtName: "bool", bitLen: 8, scanType: boolT},
		{name: "channel_id", nullable: true, udtName: "int8", bitLen: 64, scanType: intT},
		{name: "channel_name", nullable: true, udtName: "text", bitLen: -8, scanType: strT},
		{name: "token_id", nullable: true, udtName: "int8", bitLen: 64, defVal: "0", scanType: intT},
		{name: "group", nullable: true, udtName: "text", bitLen: -8, scanType: strT},
		{name: "ip", nullable: true, udtName: "text", bitLen: -8, defVal: "''::text", scanType: strT},
		{name: "request_id", nullable: true, udtName: "varchar", charLen: int64(64), bitLen: -8, defVal: "''::character varying", scanType: strT},
		{name: "upstream_request_id", nullable: true, udtName: "varchar", charLen: int64(128), bitLen: -8, defVal: "''::character varying", scanType: strT},
		{name: "other", nullable: true, udtName: "text", bitLen: -8, scanType: strT},
		{name: "usage_backfill_status", nullable: true, udtName: "varchar", charLen: int64(16), bitLen: -8, defVal: "''::character varying", scanType: strT},
		{name: "site", nullable: true, udtName: "varchar", charLen: int64(64), bitLen: -8, defVal: "''::character varying", scanType: strT},
		{name: "source_id", nullable: true, udtName: "int8", bitLen: 64, defVal: "0", scanType: intT},
		{name: "frt_ms", nullable: true, udtName: "float8", bitLen: 64, scanType: fltT},
		{name: "stream_error", nullable: true, udtName: "bool", bitLen: 8, scanType: boolT},
	}
}

func pgLogsIndexes() []string {
	return []string{
		"idx_created_at_id", "idx_user_id_id", "idx_logs_user_id", "idx_created_at_type",
		"idx_logs_backfill_created", "idx_logs_username", "index_username_model_name",
		"idx_logs_token_name", "idx_logs_model_name", "idx_logs_channel_id",
		"idx_logs_token_id", "idx_logs_group", "idx_logs_ip", "idx_logs_request_id",
		"idx_logs_upstream_request_id", "idx_logs_site", "idx_logs_site_source",
	}
}

func TestPostgresDialector_FloatTypeAliases(t *testing.T) {
	conn := &stubPGConnector{}
	sqlDB := sql.OpenDB(conn)
	t.Cleanup(func() { _ = sqlDB.Close() })

	db, err := gorm.Open(postgresMigrationDialector{postgres.Dialector{Config: &postgres.Config{
		Conn:                 sqlDB,
		PreferSimpleProtocol: true,
	}}}, &gorm.Config{
		DisableAutomaticPing: true,
	})
	require.NoError(t, err)

	m := db.Migrator()
	require.Contains(t, m.GetTypeAliases("float8"), "double precision")
	require.Contains(t, m.GetTypeAliases("FLOAT8"), "double precision")
	require.Contains(t, m.GetTypeAliases("float4"), "real")
	require.Contains(t, m.GetTypeAliases("int8"), "bigint")
}

func TestPostgresDialector_NormalizePGDefaultValue(t *testing.T) {
	require.Equal(t, "", normalizePGDefaultValue("''::character varying"))
	require.Equal(t, "", normalizePGDefaultValue("''::text"))
	require.Equal(t, "", normalizePGDefaultValue("(''::character varying)"))
	require.Equal(t, "a-", normalizePGDefaultValue("'a-'::character varying"))
	require.Equal(t, "it's", normalizePGDefaultValue("'it''s'::text"))
	require.Equal(t, "default", normalizePGDefaultValue("default"))
	require.Equal(t, "0", normalizePGDefaultValue("0"))
}

func TestPostgresDialector_LogAutoMigrateNoSpuriousAlter(t *testing.T) {
	// Confirm raw postgres dialector reproduces the spurious ALTER TABLE statements on Log.
	rawConn := &stubPGConnector{cols: pgLogsSchemaCols(), indexes: pgLogsIndexes()}
	rawSQLDB := sql.OpenDB(rawConn)
	t.Cleanup(func() { _ = rawSQLDB.Close() })
	rawDB, err := gorm.Open(postgres.New(postgres.Config{
		Conn:                 rawSQLDB,
		PreferSimpleProtocol: true,
	}), &gorm.Config{
		DisableAutomaticPing: true,
	})
	require.NoError(t, err)
	require.NoError(t, rawDB.AutoMigrate(&Log{}))
	rawAlters := strings.Join(rawConn.alterQueries(), "\n")
	require.Contains(t, rawAlters, `ALTER COLUMN "frt_ms" TYPE double precision`)
	require.Contains(t, rawAlters, `ALTER COLUMN "request_id" TYPE varchar(64)`)
	require.Contains(t, rawAlters, `ALTER COLUMN "upstream_request_id" TYPE varchar(128)`)

	// Wrapped dialector must run consecutive AutoMigrate(&Log{}) passes with zero ALTER TABLE.
	wrappedConn := &stubPGConnector{cols: pgLogsSchemaCols(), indexes: pgLogsIndexes()}
	wrappedSQLDB := sql.OpenDB(wrappedConn)
	t.Cleanup(func() { _ = wrappedSQLDB.Close() })
	wrappedDB, err := gorm.Open(postgresMigrationDialector{postgres.Dialector{Config: &postgres.Config{
		Conn:                 wrappedSQLDB,
		PreferSimpleProtocol: true,
	}}}, &gorm.Config{
		DisableAutomaticPing: true,
	})
	require.NoError(t, err)
	require.NoError(t, wrappedDB.AutoMigrate(&Log{}))
	require.NoError(t, wrappedDB.AutoMigrate(&Log{}))
	require.Empty(t, wrappedConn.alterQueries(), "wrapped dialector must not emit any ALTER TABLE on matching Log schema")
}

func TestPostgresDialector_RealMismatchStillMigrates(t *testing.T) {
	cols := pgLogsSchemaCols()
	for i := range cols {
		switch cols[i].name {
		case "request_id":
			cols[i].charLen = int64(32) // stale varchar(32) vs model varchar(64)
		case "frt_ms":
			cols[i].udtName = "int4" // stale int4 vs model double precision
			cols[i].bitLen = 32
			cols[i].scanType = reflect.TypeFor[int32]()
		}
	}
	conn := &stubPGConnector{cols: cols, indexes: pgLogsIndexes()}
	sqlDB := sql.OpenDB(conn)
	t.Cleanup(func() { _ = sqlDB.Close() })

	db, err := gorm.Open(postgresMigrationDialector{postgres.Dialector{Config: &postgres.Config{
		Conn:                 sqlDB,
		PreferSimpleProtocol: true,
	}}}, &gorm.Config{
		DisableAutomaticPing: true,
	})
	require.NoError(t, err)

	s, err := schema.Parse(&Log{}, &sync.Map{}, schema.NamingStrategy{})
	require.NoError(t, err)
	colTypes, err := db.Migrator().ColumnTypes(&Log{})
	require.NoError(t, err)
	byName := map[string]gorm.ColumnType{}
	for _, ct := range colTypes {
		byName[ct.Name()] = ct
	}
	require.NoError(t, db.Migrator().MigrateColumn(&Log{}, s.LookUpField("request_id"), byName["request_id"]))
	require.NoError(t, db.Migrator().MigrateColumn(&Log{}, s.LookUpField("frt_ms"), byName["frt_ms"]))

	alters := strings.Join(conn.alterQueries(), "\n")
	require.Contains(t, alters, `ALTER COLUMN "request_id" TYPE varchar(64)`)
	require.Contains(t, alters, `ALTER COLUMN "frt_ms" TYPE double precision`)
}
