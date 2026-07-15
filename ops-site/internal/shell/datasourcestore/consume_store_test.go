package datasourcestore

import (
	"database/sql"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/require"
)

func newConsumeTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	s, err := New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	return s
}

func TestMigrations_ConsumeTablesAndColumns(t *testing.T) {
	s := newConsumeTestStore(t)
	// 新列可查询（存在即不报 no such column）
	_, err := s.db.Exec(`SELECT star_marked, site_type FROM ds_upstream_targets WHERE 1=0`)
	require.NoError(t, err)
	// 新表可写读
	_, err = s.db.Exec(`INSERT INTO ds_upstream_daily_consume(target_id,date,quota_usd,updated_at) VALUES(1,'2026-07-15',1.5,100)`)
	require.NoError(t, err)
	_, err = s.db.Exec(`INSERT INTO ds_upstream_consume_total(target_id,total_usd,checked_at) VALUES(1,9.9,100)`)
	require.NoError(t, err)
}

func TestMigrations_Idempotent(t *testing.T) {
	s := newConsumeTestStore(t)
	// 二次执行全部 DDL 不应致命报错（ADD COLUMN 靠 ApplyMigrations 容错）
	require.NoError(t, ApplyMigrations(s.db))
}
