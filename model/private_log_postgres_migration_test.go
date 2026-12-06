package model

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Exercise the production dialector against a real PostgreSQL database, not
// SQLite or DryRun. All DDL and fixture data live in a rollback-only schema.
func TestPrivateLogPostgresMigrationStability(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN is not configured")
	}
	if !strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://") {
		t.Fatal("TEST_POSTGRES_DSN must be a PostgreSQL URL")
	}
	t.Setenv("PRIVATE_LOG_MIGRATION_TEST_DSN", dsn)
	db, kind, err := chooseDB("PRIVATE_LOG_MIGRATION_TEST_DSN", true)
	require.NoError(t, err)
	require.Equal(t, common.DatabaseTypePostgreSQL, kind)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	recorder := &migrationSQLRecorder{}
	tx := db.Session(&gorm.Session{Logger: recorder}).Begin()
	require.NoError(t, tx.Error)
	t.Cleanup(func() { _ = tx.Rollback().Error })
	schema := fmt.Sprintf("private_log_migration_%d", time.Now().UnixNano())
	require.NoError(t, tx.Exec("CREATE SCHEMA ?", clause.Table{Name: schema}).Error)
	require.NoError(t, tx.Exec("SET LOCAL search_path TO ?", clause.Table{Name: schema}).Error)
	require.NoError(t, tx.AutoMigrate(&Log{}))

	frt, streamError := 123.75, true
	row := Log{
		Id: 1, Type: LogTypeConsume, UserId: 1, IsStream: true,
		RequestId: "fixture-request", UpstreamRequestId: "fixture-upstream",
		UsageBackfillStatus: "pending", FrtMs: &frt, StreamError: &streamError,
	}
	require.NoError(t, tx.Create(&row).Error)

	// Simulate a previous schema with a narrower request_id. Migration must
	// still correct real mismatches; skipping every ALTER is not a fix.
	require.NoError(t, tx.Exec("ALTER TABLE logs ALTER COLUMN request_id TYPE varchar(32)").Error)
	require.NoError(t, tx.AutoMigrate(&Log{}))
	var length int
	require.NoError(t, tx.Raw("SELECT character_maximum_length FROM information_schema.columns WHERE table_schema = ? AND table_name = 'logs' AND column_name = 'request_id'", schema).Scan(&length).Error)
	require.Equal(t, 64, length)

	// Populate enough distinct IDs for the planner to choose the real index.
	// Every row lives in the rollback-only fixture schema.
	require.NoError(t, tx.Exec(`
INSERT INTO logs (id, request_id, upstream_request_id, usage_backfill_status, frt_ms)
SELECT n + 1, 'fixture-id-' || n, 'fixture-upstream-' || n,
       CASE WHEN n % 2 = 0 THEN 'pending' ELSE 'done' END, n::double precision
FROM generate_series(1, 8192) AS n`).Error)
	require.NoError(t, tx.Exec("ANALYZE logs (request_id, upstream_request_id, usage_backfill_status, frt_ms)").Error)
	assertStatsAndIndex := func() {
		t.Helper()
		var columns []string
		require.NoError(t, tx.Raw(`
SELECT attname FROM pg_stats
WHERE schemaname = ? AND tablename = 'logs' AND inherited = false
  AND attname IN ('request_id', 'upstream_request_id', 'usage_backfill_status', 'frt_ms')
ORDER BY attname`, schema).Scan(&columns).Error)
		require.Equal(t, []string{"frt_ms", "request_id", "upstream_request_id", "usage_backfill_status"}, columns,
			"planner statistics must survive unchanged-schema migrations")

		var plan []string
		require.NoError(t, tx.Raw("EXPLAIN (COSTS OFF) SELECT id FROM logs WHERE request_id = ?", "fixture-id-not-present").Scan(&plan).Error)
		text := strings.Join(plan, "\n")
		require.Contains(t, text, "idx_logs_request_id")
		require.Contains(t, text, "Index Cond:")
		require.NotContains(t, text, "Seq Scan on logs")
	}
	assertStatsAndIndex()
	for range 3 {
		recorder.reset()
		require.NoError(t, tx.AutoMigrate(&Log{}))
		require.Empty(t, recorder.schemaMutations(), "an unchanged log schema must not be rewritten at every startup")
		// No ANALYZE between these passes: it would hide lost statistics.
		assertStatsAndIndex()
	}

	var saved Log
	require.NoError(t, tx.First(&saved, row.Id).Error)
	require.Equal(t, row.RequestId, saved.RequestId)
	require.Equal(t, row.UpstreamRequestId, saved.UpstreamRequestId)
	require.Equal(t, row.UsageBackfillStatus, saved.UsageBackfillStatus)
	require.NotNil(t, saved.FrtMs)
	require.InDelta(t, frt, *saved.FrtMs, 0.00001)
	require.NotNil(t, saved.StreamError)
	require.True(t, *saved.StreamError)
}
