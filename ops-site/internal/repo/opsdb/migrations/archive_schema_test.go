package migrations

import (
	"database/sql"
	"embed"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

//go:embed *.sql
var allMigrationsFS embed.FS

// TestArchiveSchemaSQL_MatchesMigrations 锁定单一真理源：
// 把 ArchiveTablesSchemaSQL 应用到一个空 SQLite，把 baseline + alter migrations
// 应用到另一个 SQLite，比对 5 张归档表的最终 schema 必须一致（列名 + 列类型）。
// 防止 archive_schema.go 与 migrations 漂移。
func TestArchiveSchemaSQL_MatchesMigrations(t *testing.T) {
	archiveTables := []string{
		"probe_history",
		"error_aggregation",
		"balance_history",
		"alert_history",
		"cron_run_history",
	}

	// 1. 从 archive schema 建一个 db
	archiveDB := openMemDB(t)
	defer archiveDB.Close()
	if _, err := archiveDB.Exec(ArchiveTablesSchemaSQL); err != nil {
		t.Fatalf("apply ArchiveTablesSchemaSQL: %v", err)
	}

	// 2. 跑全部 migrations 建另一个 db
	migDB := openMemDB(t)
	defer migDB.Close()
	entries, err := allMigrationsFS.ReadDir(".")
	if err != nil {
		t.Fatalf("read migrations dir: %v", err)
	}
	files := []string{}
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".sql" {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	for _, fname := range files {
		data, err := allMigrationsFS.ReadFile(fname)
		if err != nil {
			t.Fatalf("read %s: %v", fname, err)
		}
		if _, err := migDB.Exec(string(data)); err != nil {
			t.Fatalf("apply %s: %v", fname, err)
		}
	}

	// 3. 对每张归档表比对列定义
	for _, tbl := range archiveTables {
		archiveCols := tableColumns(t, archiveDB, tbl)
		migCols := tableColumns(t, migDB, tbl)
		if len(archiveCols) == 0 {
			t.Errorf("archive db: table %s missing", tbl)
			continue
		}
		if len(migCols) == 0 {
			t.Errorf("migrations db: table %s missing", tbl)
			continue
		}
		if archiveCols != migCols {
			t.Errorf("table %s schema drift:\n  archive: %s\n  migrations: %s",
				tbl, archiveCols, migCols)
		}
	}
}

func openMemDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	return db
}

// tableColumns 返回 "name1:type1|name2:type2|..." 形式的归一化列签名。
func tableColumns(t *testing.T, db *sql.DB, tbl string) string {
	t.Helper()
	rows, err := db.Query("PRAGMA table_info(" + tbl + ")")
	if err != nil {
		t.Fatalf("PRAGMA table_info(%s): %v", tbl, err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dfltValue sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dfltValue, &pk); err != nil {
			t.Fatalf("scan PRAGMA: %v", err)
		}
		cols = append(cols, name+":"+strings.ToUpper(ctype))
	}
	return strings.Join(cols, "|")
}
