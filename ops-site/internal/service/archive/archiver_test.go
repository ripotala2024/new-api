package archive

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	_ "github.com/glebarez/go-sqlite"
	"gorm.io/gorm"
)

var fixedNow = time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)

func setupTestDB(t *testing.T) (*gorm.DB, string) {
	t.Helper()

	dir := t.TempDir()
	db, err := opsdb.Open(&config.Config{DBPath: filepath.Join(dir, "ops.db")})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if _, err := opsdb.Migrate(db, opsdb.MigrationsFS); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	return db, dir
}

func insertProbeHistory(t *testing.T, db *gorm.DB, n int, tsFunc func(i int) time.Time) {
	t.Helper()

	for i := 0; i < n; i++ {
		if err := db.Exec(
			"INSERT INTO probe_history(channel_id, source, ts) VALUES (?, 'test', ?)",
			i+1,
			tsFunc(i),
		).Error; err != nil {
			t.Fatalf("insert probe_history[%d]: %v", i, err)
		}
	}
}

func insertErrorAggregation(t *testing.T, db *gorm.DB, n int, tsFunc func(i int) time.Time) {
	t.Helper()

	for i := 0; i < n; i++ {
		windowEnd := tsFunc(i)
		if err := db.Exec(
			"INSERT INTO error_aggregation(channel_id, error_code, window_start, window_end, count) VALUES (?, ?, ?, ?, ?)",
			i+1,
			fmt.Sprintf("ERR_%d", i),
			windowEnd.Add(-time.Hour),
			windowEnd,
			i+1,
		).Error; err != nil {
			t.Fatalf("insert error_aggregation[%d]: %v", i, err)
		}
	}
}

func insertBalanceHistory(t *testing.T, db *gorm.DB, n int, tsFunc func(i int) time.Time) {
	t.Helper()

	for i := 0; i < n; i++ {
		if err := db.Exec(
			"INSERT INTO balance_history(station_id, ts, balance, currency, source) VALUES (?, ?, ?, 'USD', 'probe')",
			i+1,
			tsFunc(i),
			float64(i),
		).Error; err != nil {
			t.Fatalf("insert balance_history[%d]: %v", i, err)
		}
	}
}

func insertAlertHistory(t *testing.T, db *gorm.DB, n int, tsFunc func(i int) time.Time) {
	t.Helper()

	for i := 0; i < n; i++ {
		if err := db.Exec(
			"INSERT INTO alert_history(rule_id, ts, channel, payload, ok, dedup_key) VALUES (?, ?, 'test', '{}', ?, ?)",
			i+1,
			tsFunc(i),
			true,
			fmt.Sprintf("dedup-%d", i),
		).Error; err != nil {
			t.Fatalf("insert alert_history[%d]: %v", i, err)
		}
	}
}

func insertCronRunHistory(t *testing.T, db *gorm.DB, n int, tsFunc func(i int) time.Time) {
	t.Helper()

	for i := 0; i < n; i++ {
		startedAt := tsFunc(i)
		if err := db.Exec(
			"INSERT INTO cron_run_history(job_id, started_at, finished_at, status) VALUES (?, ?, ?, 'success')",
			fmt.Sprintf("job-%d", i),
			startedAt,
			startedAt.Add(time.Minute),
		).Error; err != nil {
			t.Fatalf("insert cron_run_history[%d]: %v", i, err)
		}
	}
}

func insertArchiveTestRows(t *testing.T, db *gorm.DB, n int, tsFunc func(i int) time.Time) {
	t.Helper()

	insertProbeHistory(t, db, n, tsFunc)
	insertErrorAggregation(t, db, n, tsFunc)
	insertBalanceHistory(t, db, n, tsFunc)
	insertAlertHistory(t, db, n, tsFunc)
	insertCronRunHistory(t, db, n, tsFunc)
}

func insertAuditLog(t *testing.T, db *gorm.DB, n int, ts time.Time) {
	t.Helper()

	for i := 0; i < n; i++ {
		if err := db.Exec(
			"INSERT INTO audit_log(ts, actor, object_type, object_id, action) VALUES (?, 'test', 'probe', ?, 'archive-test')",
			ts,
			fmt.Sprintf("audit-%d", i),
		).Error; err != nil {
			t.Fatalf("insert audit_log[%d]: %v", i, err)
		}
	}
}

func insertSecretStore(t *testing.T, db *gorm.DB, n int) {
	t.Helper()

	for i := 0; i < n; i++ {
		if err := db.Exec(
			"INSERT INTO secret_store(name, value) VALUES (?, ?)",
			fmt.Sprintf("secret-%d", i),
			fmt.Sprintf("value-%d", i),
		).Error; err != nil {
			t.Fatalf("insert secret_store[%d]: %v", i, err)
		}
	}
}

func countTable(t *testing.T, db *gorm.DB, table string) int {
	t.Helper()

	var n int
	if err := db.Raw("SELECT COUNT(*) FROM " + table).Scan(&n).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func openArchiveDB(t *testing.T, path string) *sql.DB {
	t.Helper()

	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open archive db: %v", err)
	}
	return db
}

func countArchiveTable(t *testing.T, archiveDB *sql.DB, table string) int {
	t.Helper()

	var n int
	if err := archiveDB.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
		t.Fatalf("count archive %s: %v", table, err)
	}
	return n
}

func archivePath(dir string, now time.Time) string {
	return filepath.Join(dir, "archives", "ops-site-archive-"+now.Format("200601")+".db")
}

func Test_ArchiveTable_HalfRows(t *testing.T) {
	db, dir := setupTestDB(t)
	cutoff := fixedNow.AddDate(0, 0, -90)

	insertArchiveTestRows(t, db, 50, func(i int) time.Time {
		return cutoff.AddDate(0, 0, -(i + 1))
	})
	insertArchiveTestRows(t, db, 50, func(i int) time.Time {
		return cutoff.AddDate(0, 0, i+1)
	})

	a := NewArchiver(db, filepath.Join(dir, "archives"), 90)
	if err := a.Run(context.Background(), fixedNow); err != nil {
		t.Fatalf("Run: %v", err)
	}

	archiveDB := openArchiveDB(t, archivePath(dir, fixedNow))
	defer archiveDB.Close()
	for _, table := range []string{
		"probe_history",
		"error_aggregation",
		"balance_history",
		"alert_history",
		"cron_run_history",
	} {
		if got := countTable(t, db, table); got != 50 {
			t.Errorf("main %s: want 50, got %d", table, got)
		}
		if got := countArchiveTable(t, archiveDB, table); got != 50 {
			t.Errorf("archive %s: want 50, got %d", table, got)
		}
	}
}

func Test_ArchiveTable_AuditLogPreserved(t *testing.T) {
	db, dir := setupTestDB(t)
	oldTS := fixedNow.AddDate(-1, 0, 0)

	insertAuditLog(t, db, 10, oldTS)
	insertSecretStore(t, db, 10)

	a := NewArchiver(db, filepath.Join(dir, "archives"), 90)
	if err := a.Run(context.Background(), fixedNow); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got := countTable(t, db, "audit_log"); got != 10 {
		t.Errorf("audit_log should stay 10, got %d", got)
	}
	if got := countTable(t, db, "secret_store"); got != 10 {
		t.Errorf("secret_store should stay 10, got %d", got)
	}

	archiveDB := openArchiveDB(t, archivePath(dir, fixedNow))
	defer archiveDB.Close()

	for _, table := range []string{"audit_log", "secret_store"} {
		var n int
		err := archiveDB.QueryRow(
			"SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?",
			table,
		).Scan(&n)
		if err != nil {
			t.Fatalf("query archive table %s existence: %v", table, err)
		}
		if n != 0 {
			t.Errorf("archive db must NOT contain table %s", table)
		}
	}
}

func Test_ArchiveTable_FilenameFormat(t *testing.T) {
	db, dir := setupTestDB(t)
	now := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)

	a := NewArchiver(db, filepath.Join(dir, "archives"), 90)
	if err := a.Run(context.Background(), now); err != nil {
		t.Fatalf("Run: %v", err)
	}

	entries, err := os.ReadDir(filepath.Join(dir, "archives"))
	if err != nil {
		t.Fatalf("read archive dir: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("archive file count: want 1, got %d", len(entries))
	}

	wantName := "ops-site-archive-202604.db"
	if entries[0].Name() != wantName {
		t.Fatalf("archive file name: want %s, got %s", wantName, entries[0].Name())
	}

	re := regexp.MustCompile(`^ops-site-archive-202604\.db$`)
	if !re.MatchString(entries[0].Name()) {
		t.Errorf("archive file name does not match strict format: %s", entries[0].Name())
	}
}

func Test_ArchiveTable_Idempotent(t *testing.T) {
	db, dir := setupTestDB(t)
	cutoff := fixedNow.AddDate(0, 0, -90)

	insertProbeHistory(t, db, 10, func(i int) time.Time {
		return cutoff.AddDate(0, 0, -(i + 1))
	})

	a := NewArchiver(db, filepath.Join(dir, "archives"), 90)
	if err := a.Run(context.Background(), fixedNow); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	if err := a.Run(context.Background(), fixedNow); err != nil {
		t.Fatalf("second Run: %v", err)
	}

	archiveDB := openArchiveDB(t, archivePath(dir, fixedNow))
	defer archiveDB.Close()
	if got := countArchiveTable(t, archiveDB, "probe_history"); got != 10 {
		t.Errorf("archive should have exactly 10 rows after two runs, got %d", got)
	}
	if got := countTable(t, db, "probe_history"); got != 0 {
		t.Errorf("main probe_history should remain empty after second run, got %d", got)
	}
}

func Test_ArchiveTable_FailureRollback(t *testing.T) {
	db, dir := setupTestDB(t)
	cutoff := fixedNow.AddDate(0, 0, -90)

	insertProbeHistory(t, db, 5, func(i int) time.Time {
		return cutoff.AddDate(0, 0, -(i + 1))
	})

	archiveDir := filepath.Join(dir, "archives")
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		t.Fatalf("mkdir archive dir: %v", err)
	}
	archiveFile := archivePath(dir, fixedNow)
	if err := os.Mkdir(archiveFile, 0o755); err != nil {
		t.Fatalf("create archive path directory: %v", err)
	}

	a := NewArchiver(db, archiveDir, 90)
	if err := a.Run(context.Background(), fixedNow); err == nil {
		t.Fatal("expected Run to fail")
	}

	if got := countTable(t, db, "probe_history"); got != 5 {
		t.Errorf("main probe_history must stay 5 on failure, got %d", got)
	}
}
