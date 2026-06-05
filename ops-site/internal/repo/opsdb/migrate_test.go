package opsdb

import (
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// openTestDB 在 t.TempDir() 下开一个全新 SQLite 实例。
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "test.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	return db
}

// TestMigrate_FirstRun_AppliesAllBaseline 首次启动应执行 baseline 并返回 applied >= 1。
func TestMigrate_FirstRun_AppliesAllBaseline(t *testing.T) {
	db := openTestDB(t)
	applied, err := Migrate(db, MigrationsFS)
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if applied < 1 {
		t.Fatalf("expect applied >= 1, got %d", applied)
	}
	// 实际表组成（共 19 张，排除 2 张 _pre_epic3 备份后 17 张）：
	//   alert_history, alert_rule, audit_log, balance_history, balance_threshold,
	//   cron_run_history, cron_watermark, degradation_rule, error_aggregation,
	//   model_test_session, model_test_step, portal_link, probe_history,
	//   schema_migrations, secret_store, system_config, upstream_station
	var n int64
	if err := db.Raw(
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE '%_pre_epic3'`,
	).Scan(&n).Error; err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if n != 17 {
		var allNames []string
		db.Raw(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`).Scan(&allNames)
		t.Fatalf("expect 17 tables (excluding 2 _pre_epic3 backups), got %d. all tables: %v", n, allNames)
	}

	var backupCount int64
	if err := db.Raw(
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('balance_threshold_pre_epic3', 'balance_history_pre_epic3')`,
	).Scan(&backupCount).Error; err != nil {
		t.Fatalf("count backup tables: %v", err)
	}
	if backupCount != 2 {
		t.Fatalf("expect 2 Epic 3 backup tables, got %d", backupCount)
	}
}

// TestMigrate_SecondRun_NoDuplicate 二次启动应跳过已 applied，返回 applied==0。
func TestMigrate_SecondRun_NoDuplicate(t *testing.T) {
	db := openTestDB(t)
	if _, err := Migrate(db, MigrationsFS); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	applied, err := Migrate(db, MigrationsFS)
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if applied != 0 {
		t.Fatalf("expect applied==0 on second run, got %d", applied)
	}
}

// TestMigrate_BadSQL_RollsBackTransaction 单文件失败时整个事务回滚，schema_migrations 不留记录。
func TestMigrate_BadSQL_RollsBackTransaction(t *testing.T) {
	db := openTestDB(t)
	bad := fstest.MapFS{
		"migrations/0001_ok.sql":  {Data: []byte(`CREATE TABLE ok_tbl (id INTEGER);`)},
		"migrations/0002_bad.sql": {Data: []byte(`THIS IS NOT VALID SQL;`)},
	}
	_, err := Migrate(db, bad)
	if err == nil {
		t.Fatalf("expect error on bad migration, got nil")
	}
	// 回滚后不应有 ok_tbl 与 schema_migrations 记录
	var n int64
	if err := db.Raw(
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='ok_tbl'`,
	).Scan(&n).Error; err != nil {
		t.Fatalf("count ok_tbl: %v", err)
	}
	if n != 0 {
		t.Fatalf("expect ok_tbl rolled back, got count=%d", n)
	}
	var rows []schemaMigration
	_ = db.Find(&rows)
	if len(rows) != 0 {
		t.Fatalf("expect schema_migrations empty after rollback, got %d rows", len(rows))
	}
}

// TestMigrate_AscendingOrder 多文件按文件名升序应用，schema_migrations 顺序记录。
func TestMigrate_AscendingOrder(t *testing.T) {
	db := openTestDB(t)
	multi := fstest.MapFS{
		"migrations/0001_a.sql": {Data: []byte(`CREATE TABLE a_tbl (id INTEGER);`)},
		"migrations/0002_b.sql": {Data: []byte(`CREATE TABLE b_tbl (id INTEGER);`)},
		"migrations/0003_c.sql": {Data: []byte(`CREATE TABLE c_tbl (id INTEGER);`)},
	}
	if _, err := Migrate(db, multi); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	var rows []schemaMigration
	if err := db.Order("id ASC").Find(&rows).Error; err != nil {
		t.Fatalf("load schema_migrations: %v", err)
	}
	want := []string{"0001_a.sql", "0002_b.sql", "0003_c.sql"}
	if len(rows) != len(want) {
		t.Fatalf("expect %d rows, got %d", len(want), len(rows))
	}
	for i, w := range want {
		if rows[i].Filename != w {
			t.Fatalf("row %d: expect %q, got %q", i, w, rows[i].Filename)
		}
	}
}
