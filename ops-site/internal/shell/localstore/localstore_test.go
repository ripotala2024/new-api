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
