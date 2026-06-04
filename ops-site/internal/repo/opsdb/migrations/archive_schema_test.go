package migrations

import (
	_ "embed"
	"strings"
	"testing"
)

//go:embed 20260602T000000_init_baseline.sql
var baselineSQL string

// TestArchiveSchemaSQL_MatchesBaseline 锁定单一真理源：
// ArchiveTablesSchemaSQL 中每条 CREATE TABLE / CREATE INDEX 语句必须
// 在 baseline.sql 中以 byte-exact 子串形式存在。任一漂移 → 测试失败。
func TestArchiveSchemaSQL_MatchesBaseline(t *testing.T) {
	stmts := splitSQLStatements(ArchiveTablesSchemaSQL)
	if len(stmts) == 0 {
		t.Fatal("ArchiveTablesSchemaSQL is empty")
	}
	for _, s := range stmts {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if !strings.Contains(baselineSQL, s) {
			t.Errorf("statement not found in baseline.sql:\n%s", s)
		}
	}
}

func splitSQLStatements(sql string) []string {
	var out []string
	for _, raw := range strings.Split(sql, ";") {
		if strings.TrimSpace(raw) != "" {
			out = append(out, raw+";")
		}
	}
	return out
}
