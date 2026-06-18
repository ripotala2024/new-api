package localstore

import "testing"

func TestStore_DBPerNamespaceAndMigrate(t *testing.T) {
	s := New(t.TempDir())
	defer s.Close()
	ddl := []string{`CREATE TABLE IF NOT EXISTS t (id INTEGER PRIMARY KEY, v TEXT)`}
	db, err := s.DB("balance", ddl)
	if err != nil {
		t.Fatalf("DB: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO t (v) VALUES (?)`, "x"); err != nil {
		t.Fatalf("insert: %v", err)
	}
	// 同 ns 再取应复用同一 handle（不重复建库），数据可见。
	db2, err := s.DB("balance", nil)
	if err != nil {
		t.Fatalf("DB reuse: %v", err)
	}
	var n int
	if err := db2.QueryRow(`SELECT COUNT(*) FROM t`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("count = %d err = %v", n, err)
	}
}

func TestStore_DistinctNamespacesIsolated(t *testing.T) {
	s := New(t.TempDir())
	defer s.Close()
	if _, err := s.DB("a", []string{`CREATE TABLE ta (id INTEGER PRIMARY KEY)`}); err != nil {
		t.Fatal(err)
	}
	dbB, err := s.DB("b", []string{`CREATE TABLE tb (id INTEGER PRIMARY KEY)`})
	if err != nil {
		t.Fatal(err)
	}
	// b 库不应看到 a 的表。
	if _, err := dbB.Exec(`INSERT INTO ta DEFAULT VALUES`); err == nil {
		t.Fatal("namespace b must not see table from a")
	}
}

// TestStore_AddColumnIdempotent 验证 ADD COLUMN 增量迁移在旧库上重复执行被容忍（不报错）。
// 模拟服务重启：第二个 Store 指向同一 dir，对已有列再次 ADD COLUMN 不应导致开库失败。
func TestStore_AddColumnIdempotent(t *testing.T) {
	dir := t.TempDir()
	withCol := []string{
		`CREATE TABLE IF NOT EXISTS r (id INTEGER PRIMARY KEY, v TEXT)`,
		`ALTER TABLE r ADD COLUMN extra TEXT NOT NULL DEFAULT ''`,
	}

	s1 := New(dir)
	if _, err := s1.DB("ns", withCol); err != nil {
		t.Fatalf("首次建表+增列失败: %v", err)
	}
	s1.Close()

	// 重启：同 dir 新 Store，再跑含 ADD COLUMN 的迁移 → 列已存在，必须被容忍。
	s2 := New(dir)
	defer s2.Close()
	db, err := s2.DB("ns", withCol)
	if err != nil {
		t.Fatalf("重复 ADD COLUMN 应被容忍, 得: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO r (v, extra) VALUES (?, ?)`, "a", "b"); err != nil {
		t.Fatalf("写入新列失败: %v", err)
	}
}
