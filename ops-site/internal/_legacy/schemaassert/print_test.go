package schemaassert

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeDiffs(n int) []Diff {
	out := make([]Diff, n)
	for i := 0; i < n; i++ {
		out[i] = Diff{
			Table:    "channels",
			Kind:     "column_type",
			Field:    "id",
			Expected: "bigint",
			Actual:   "text",
		}
	}
	return out
}

// 分支 a：len==0 → 不打 [schema-drift]，不写文件。
func TestPrintDiffs_Empty(t *testing.T) {
	var buf bytes.Buffer
	tmp := t.TempDir()
	now := func() time.Time { return time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC) }
	path, err := printDiffsTo(&buf, nil, 50, tmp, now)
	if err != nil {
		t.Fatalf("PrintDiffs: %v", err)
	}
	if path != "" {
		t.Fatalf("expect empty path, got %q", path)
	}
	if strings.Contains(buf.String(), "[schema-drift]") {
		t.Fatalf("expect no [schema-drift], got %q", buf.String())
	}
}

// 分支 b：len==pageSize → 全量打 stdout，不写文件。
func TestPrintDiffs_AtPageBoundary(t *testing.T) {
	var buf bytes.Buffer
	tmp := t.TempDir()
	now := func() time.Time { return time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC) }
	diffs := makeDiffs(5)
	path, err := printDiffsTo(&buf, diffs, 5, tmp, now)
	if err != nil {
		t.Fatalf("PrintDiffs: %v", err)
	}
	if path != "" {
		t.Fatalf("expect empty path at boundary, got %q", path)
	}
	got := buf.String()
	if strings.Count(got, "[schema-drift]") != 5 {
		t.Fatalf("expect 5 lines, got %q", got)
	}
	if strings.Contains(got, "and ") || strings.Contains(got, "more") {
		t.Fatalf("should not print pagination footer, got %q", got)
	}
}

// 分支 c：len > pageSize → stdout 仅前 N + footer，文件写全量。
func TestPrintDiffs_Overflow_WritesReportFile(t *testing.T) {
	var buf bytes.Buffer
	tmp := t.TempDir()
	now := func() time.Time { return time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC) }
	diffs := makeDiffs(7) // pageSize=5 → 多 2 条
	path, err := printDiffsTo(&buf, diffs, 5, tmp, now)
	if err != nil {
		t.Fatalf("PrintDiffs: %v", err)
	}
	if path == "" {
		t.Fatalf("expect non-empty report path")
	}
	if filepath.Dir(path) != tmp {
		t.Fatalf("report path should be under tmpDir; got %q", path)
	}
	stdoutText := buf.String()
	if strings.Count(stdoutText, "[schema-drift]") != 5 {
		t.Fatalf("stdout should have exactly 5 diff lines, got %q", stdoutText)
	}
	if !strings.Contains(stdoutText, "and 2 more") {
		t.Fatalf("stdout should contain 'and 2 more' footer, got %q", stdoutText)
	}
	// 报告文件应含全部 7 条
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read report: %v", err)
	}
	if strings.Count(string(content), "[schema-drift]") != 7 {
		t.Fatalf("report file should have 7 diff lines, got %q", string(content))
	}
}

// 分支 d (额外)：env 覆盖 pageSize。
func TestPrintDiffs_EnvOverridesPageSize(t *testing.T) {
	t.Setenv("OPS_SITE_SCHEMA_ASSERT_DIFF_PAGE_SIZE", "2")
	var buf bytes.Buffer
	tmp := t.TempDir()
	now := func() time.Time { return time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC) }
	diffs := makeDiffs(3) // env 阈值 2 → 多 1 条
	path, err := printDiffsTo(&buf, diffs, 0, tmp, now) // pageSize<=0 触发 env 解析
	if err != nil {
		t.Fatalf("PrintDiffs: %v", err)
	}
	if path == "" {
		t.Fatalf("expect non-empty report path with env override")
	}
	if !strings.Contains(buf.String(), "and 1 more") {
		t.Fatalf("expect 'and 1 more', got %q", buf.String())
	}
}
