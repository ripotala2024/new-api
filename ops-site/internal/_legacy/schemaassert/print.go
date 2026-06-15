package schemaassert

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DefaultDiffPageSize 是 stdout 直显的最大 diff 行数；超过则只打前 N + 写 tmp 报告。
// 可通过 OPS_SITE_SCHEMA_ASSERT_DIFF_PAGE_SIZE env 覆盖。
const DefaultDiffPageSize = 50

// PrintDiffs 按 AC-3 分页打印 diffs：
//   - len(diffs) == 0      → 不打印 [schema-drift] 行，返回 ("", nil)
//   - len(diffs) <= page   → 全量打 stdout，返回 ("", nil)
//   - len(diffs) > page    → stdout 仅打前 page 条 + "... and N more, full report at <path>"，
//                            全量写 os.TempDir()/ops-site-schema-drift-<UTC>.txt，返回报告路径
//
// 第 2 个参数 pageSize <= 0 时按 DefaultDiffPageSize / env 解析。
func PrintDiffs(diffs []Diff, pageSize int) (reportPath string, err error) {
	return printDiffsTo(os.Stdout, diffs, pageSize, os.TempDir(), time.Now)
}

// printDiffsTo 是可注入的实现，便于单测注入 in-memory writer + 固定时间。
func printDiffsTo(
	w io.Writer,
	diffs []Diff,
	pageSize int,
	tmpDir string,
	now func() time.Time,
) (string, error) {
	if pageSize <= 0 {
		pageSize = resolvePageSize()
	}
	if len(diffs) == 0 {
		return "", nil
	}
	if len(diffs) <= pageSize {
		for _, d := range diffs {
			fmt.Fprintln(w, formatDiff(d))
		}
		return "", nil
	}
	// 超阈值：stdout 前 N + 报告文件全量
	for i := 0; i < pageSize; i++ {
		fmt.Fprintln(w, formatDiff(diffs[i]))
	}
	reportPath := filepath.Join(
		tmpDir,
		fmt.Sprintf("ops-site-schema-drift-%s.txt", now().UTC().Format("20060102T150405Z")),
	)
	f, err := os.Create(reportPath)
	if err != nil {
		return "", fmt.Errorf("schemaassert: create report file: %w", err)
	}
	defer f.Close()
	for _, d := range diffs {
		fmt.Fprintln(f, formatDiff(d))
	}
	fmt.Fprintf(w, "... and %d more, full report at %s\n", len(diffs)-pageSize, reportPath)
	return reportPath, nil
}

func formatDiff(d Diff) string {
	return fmt.Sprintf(
		"[schema-drift] table=%s kind=%s field=%s expected=%s actual=%s",
		d.Table, d.Kind, d.Field, d.Expected, d.Actual,
	)
}

func resolvePageSize() int {
	if v := strings.TrimSpace(os.Getenv("OPS_SITE_SCHEMA_ASSERT_DIFF_PAGE_SIZE")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return DefaultDiffPageSize
}
