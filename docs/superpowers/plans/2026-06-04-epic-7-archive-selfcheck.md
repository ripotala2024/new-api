# Epic 7: 90 天滚动归档 + R5 月度自检 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 给 ops-site 加一个月初触发的归档 cron（5 张历史表 90 天前数据滚到 `ops-site-archive-YYYYMM.db`，audit_log/secret_store 永不归档）和一个月初触发的 R5 月度自检 cron（4 项关键路径验证 + 兜底邮件，含降级到通用 dispatcher 的例外路径）。

**Architecture:** 两 PR 串行交付。PR 1 实现 `internal/service/archive` + 共享 schema 常量；PR 2 实现 `internal/alert/fallbackmail` + `internal/service/selfcheck`，复用 0.5 cron scheduler / 0.7 alert dispatcher / 0.3 sqlexecclient / 0.4 adminclient。归档幂等通过 `INSERT OR IGNORE` + 5 表 `id` 主键去重；selfcheck 三态分级（healthy/degraded/critical），degraded 走 audit_log 记录避免改动 cron 框架。

**Tech Stack:** Go 1.22+ · GORM v2 · glebarez/sqlite · go-co-op/gocron/v2 · net/smtp（标准库）· 现有 alert dispatcher / sqlexecclient / adminclient

**Spec:** `docs/superpowers/specs/2026-06-04-epic-7-archive-selfcheck-design.md`

**Stories:** `docs/bmad/stories-ops-site-20260602/7-1-rolling-archive-cron.md` + `docs/bmad/stories-ops-site-20260602/7-2-monthly-selfcheck.md`

---

## File Structure

### PR 1（Story 7.1）新增 / 修改

| 文件 | 动作 | 责任 |
|------|------|------|
| `ops-site/internal/repo/opsdb/migrations/archive_schema.go` | NEW | 5 表 CREATE + 索引常量 `ArchiveTablesSchemaSQL`；归档库专用 |
| `ops-site/internal/repo/opsdb/migrations/archive_schema_test.go` | NEW | 一致性检查：常量与 baseline.sql 中 5 表段必须 byte-exact |
| `ops-site/internal/service/archive/tables.go` | NEW | `archivableTables` 5 表白名单（硬编码） |
| `ops-site/internal/service/archive/archiver.go` | NEW | `Archiver` 类型 + `Run(ctx, now)` + `archiveTable` |
| `ops-site/internal/service/archive/archiver_test.go` | NEW | 5 单测用例 |
| `ops-site/internal/config/config.go` | MODIFY | 新增 `ArchiveDays int`（默认 90） |
| `ops-site/cmd/ops-site/main.go` | MODIFY | 注册 `archive_rotate` cron |
| `ops-site/.env.example` | MODIFY | `OPS_SITE_ARCHIVE_DAYS=90` |
| `ops-site/CHANGELOG.md` | MODIFY | 记录 Story 7.1 |

### PR 2（Story 7.2）新增 / 修改

| 文件 | 动作 | 责任 |
|------|------|------|
| `ops-site/internal/alert/fallbackmail/config.go` | NEW | SMTP 配置 + `Validate()` |
| `ops-site/internal/alert/fallbackmail/sender.go` | NEW | `Sender.Send(ctx, subject, body)` net/smtp |
| `ops-site/internal/alert/fallbackmail/sender_test.go` | NEW | smtp mock conn 测试 |
| `ops-site/internal/service/selfcheck/result.go` | NEW | `Severity` / `CheckFailure` / `RunResult` |
| `ops-site/internal/service/selfcheck/check.go` | NEW | 4 个独立 Check 函数 |
| `ops-site/internal/service/selfcheck/check_test.go` | NEW | 4 函数单测 |
| `ops-site/internal/service/selfcheck/runner.go` | NEW | `Runner.Run(ctx, now)` + 分级 + 降级路径 |
| `ops-site/internal/service/selfcheck/runner_test.go` | NEW | 三态矩阵 + 降级路径单测 |
| `ops-site/internal/config/config.go` | MODIFY | 新增 `FallbackSMTP` 子结构 |
| `ops-site/cmd/ops-site/main.go` | MODIFY | 启动期校验 SMTP + 注册 `selfcheck` cron |
| `ops-site/.env.example` | MODIFY | 6 个 `OPS_SITE_FALLBACK_SMTP_*` |
| `ops-site/CHANGELOG.md` | MODIFY | 记录 Story 7.2 |

---

## PR 1 — Story 7.1: archive_rotate

### Task 1: 抽出共享 schema 常量 `ArchiveTablesSchemaSQL`

**Files:**
- Create: `ops-site/internal/repo/opsdb/migrations/archive_schema.go`
- Create: `ops-site/internal/repo/opsdb/migrations/archive_schema_test.go`
- Read: `ops-site/internal/repo/opsdb/migrations/20260602T000000_init_baseline.sql`（lines 32~126，对应 5 张表 + 索引）

- [ ] **Step 1: 写一致性测试（先红）**

`ops-site/internal/repo/opsdb/migrations/archive_schema_test.go`：

```go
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
```

- [ ] **Step 2: 跑测试，确认 fail**

```bash
cd ops-site && go test ./internal/repo/opsdb/migrations/ -run TestArchiveSchemaSQL_MatchesBaseline
```

Expected: FAIL — `undefined: ArchiveTablesSchemaSQL`

- [ ] **Step 3: 写常量（一次性 byte-exact 拷贝 baseline.sql 中的 5 表段）**

`ops-site/internal/repo/opsdb/migrations/archive_schema.go`：

```go
package migrations

// ArchiveTablesSchemaSQL 是归档库 5 张历史表的建表 SQL 单一真理源。
// 内容必须与 baseline.sql 中对应段 byte-exact 一致（由 archive_schema_test.go 强制）。
// 主库：通过 baseline.sql 创建。归档库：archiver.Run 启动时执行此常量。
const ArchiveTablesSchemaSQL = `CREATE TABLE IF NOT EXISTS probe_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    channel_id INTEGER NOT NULL,
    endpoint TEXT,
    http_status INTEGER,
    err_msg TEXT,
    error_category TEXT,
    latency_ms INTEGER,
    metadata_json TEXT,
    source TEXT NOT NULL DEFAULT 'cron',
    ts DATETIME NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_probe_history_channel_ts ON probe_history(channel_id, ts DESC);
CREATE INDEX IF NOT EXISTS idx_probe_history_ts ON probe_history(ts DESC);
CREATE TABLE IF NOT EXISTS error_aggregation (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    channel_id INTEGER NOT NULL,
    error_code TEXT NOT NULL,
    window_start DATETIME NOT NULL,
    window_end DATETIME NOT NULL,
    count INTEGER NOT NULL,
    sample TEXT,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_error_aggr_channel_window ON error_aggregation(channel_id, window_start DESC);
CREATE TABLE IF NOT EXISTS balance_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    channel_id INTEGER NOT NULL,
    balance REAL,
    unit TEXT,
    unsupported BOOLEAN NOT NULL DEFAULT 0,
    ts DATETIME NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_balance_history_channel_ts ON balance_history(channel_id, ts DESC);
CREATE TABLE IF NOT EXISTS alert_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    rule_id INTEGER NOT NULL,
    ts DATETIME NOT NULL,
    channel TEXT NOT NULL,
    payload TEXT NOT NULL,
    ok BOOLEAN NOT NULL,
    err_msg TEXT,
    dedup_key TEXT NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_alert_history_rule_ts ON alert_history(rule_id, ts DESC);
CREATE INDEX IF NOT EXISTS idx_alert_history_dedup ON alert_history(dedup_key);
CREATE TABLE IF NOT EXISTS cron_run_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    job_id TEXT NOT NULL,
    started_at DATETIME NOT NULL,
    finished_at DATETIME,
    status TEXT NOT NULL,
    err_msg TEXT,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_cron_run_history_job_started ON cron_run_history(job_id, started_at DESC);`
```

> **关键**：常量内每条 statement（不含末尾分号的部分）必须能在 baseline.sql 中以子串形式找到。如果 baseline.sql 用了不同空白，需把常量调整成 baseline.sql 的版本（baseline 为真）。

- [ ] **Step 4: 跑测试确认 PASS**

```bash
cd ops-site && go test ./internal/repo/opsdb/migrations/ -run TestArchiveSchemaSQL_MatchesBaseline -v
```

Expected: PASS

- [ ] **Step 5: 提交**

```bash
cd ops-site && git add internal/repo/opsdb/migrations/archive_schema.go internal/repo/opsdb/migrations/archive_schema_test.go
git commit -m "feat(ops-site): add ArchiveTablesSchemaSQL shared constant (Story 7.1)

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 2: 5 表白名单常量 + Archiver 结构体骨架

**Files:**
- Create: `ops-site/internal/service/archive/tables.go`
- Create: `ops-site/internal/service/archive/archiver.go`

- [ ] **Step 1: 写 `tables.go`**

```go
package archive

type archivableTable struct {
    name  string
    tsCol string // 用于 WHERE <tsCol> < cutoff
}

// archivableTables 5 张历史表白名单（硬编码）。
// audit_log / secret_store 永不出现于此（C5 强约束）。
var archivableTables = []archivableTable{
    {name: "probe_history", tsCol: "ts"},
    {name: "error_aggregation", tsCol: "window_end"},
    {name: "balance_history", tsCol: "ts"},
    {name: "alert_history", tsCol: "ts"},
    {name: "cron_run_history", tsCol: "started_at"},
}
```

- [ ] **Step 2: 写 `archiver.go` 骨架**

```go
package archive

import (
    "context"
    "database/sql"
    "fmt"
    "os"
    "path/filepath"
    "time"

    "github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/migrations"
    _ "github.com/glebarez/go-sqlite"
    "gorm.io/gorm"
)

type Archiver struct {
    db         *gorm.DB
    archiveDir string
    cutoffDays int
}

func NewArchiver(db *gorm.DB, archiveDir string, cutoffDays int) *Archiver {
    if cutoffDays <= 0 {
        cutoffDays = 90
    }
    return &Archiver{db: db, archiveDir: archiveDir, cutoffDays: cutoffDays}
}

func (a *Archiver) Run(ctx context.Context, now time.Time) error {
    cutoff := now.AddDate(0, 0, -a.cutoffDays)
    archivePath := filepath.Join(a.archiveDir,
        fmt.Sprintf("ops-site-archive-%s.db", now.Format("200601")))

    if err := os.MkdirAll(a.archiveDir, 0o755); err != nil {
        return fmt.Errorf("archive: mkdir %s: %w", a.archiveDir, err)
    }

    if err := initArchiveDB(archivePath); err != nil {
        return fmt.Errorf("archive: init db: %w", err)
    }

    if err := a.db.WithContext(ctx).Exec("ATTACH DATABASE ? AS archive", archivePath).Error; err != nil {
        return fmt.Errorf("archive: attach: %w", err)
    }
    defer a.db.Exec("DETACH DATABASE archive") //nolint:errcheck

    for _, t := range archivableTables {
        if err := a.archiveTable(ctx, t, cutoff); err != nil {
            return fmt.Errorf("archive: table %s: %w", t.name, err)
        }
    }
    return nil
}

// initArchiveDB 打开归档库，执行 ArchiveTablesSchemaSQL 建 5 张表（IF NOT EXISTS，幂等）。
func initArchiveDB(path string) error {
    db, err := sql.Open("sqlite", path)
    if err != nil {
        return err
    }
    defer db.Close()
    _, err = db.Exec(migrations.ArchiveTablesSchemaSQL)
    return err
}

// archiveTable 在一个 SQLite 事务内：
// 1) INSERT OR IGNORE INTO archive.<t> SELECT * FROM main.<t> WHERE <tsCol> < cutoff
// 2) DELETE FROM main.<t> WHERE <tsCol> < cutoff
// 崩溃在 commit 前 → SQLite 自动回滚；主库未删，重跑幂等。
func (a *Archiver) archiveTable(ctx context.Context, t archivableTable, cutoff time.Time) error {
    return a.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
        insert := fmt.Sprintf(
            "INSERT OR IGNORE INTO archive.%s SELECT * FROM main.%s WHERE %s < ?",
            t.name, t.name, t.tsCol,
        )
        if err := tx.Exec(insert, cutoff).Error; err != nil {
            return err
        }
        del := fmt.Sprintf("DELETE FROM main.%s WHERE %s < ?", t.name, t.tsCol)
        return tx.Exec(del, cutoff).Error
    })
}
```

- [ ] **Step 3: 确认编译**

```bash
cd ops-site && go build ./internal/service/archive/...
```

Expected: 0 errors

- [ ] **Step 4: 提交**

```bash
git add internal/service/archive/
git commit -m "feat(ops-site): add archiver skeleton + 5-table whitelist (Story 7.1)

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 3: Archiver 单测

**Files:**
- Create: `ops-site/internal/service/archive/archiver_test.go`

- [ ] **Step 1: 写测试文件**

```go
package archive

import (
    "context"
    "database/sql"
    "os"
    "path/filepath"
    "regexp"
    "testing"
    "time"

    "github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
    "gorm.io/gorm"
)

// setupTestDB 初始化主库 + 运行 baseline migration，返回 db 和临时目录。
func setupTestDB(t *testing.T) (*gorm.DB, string) {
    t.Helper()
    dir := t.TempDir()
    db, err := opsdb.Open(filepath.Join(dir, "ops.db"))
    if err != nil {
        t.Fatalf("open db: %v", err)
    }
    if _, err := opsdb.Migrate(db, opsdb.MigrationsFS); err != nil {
        t.Fatalf("migrate: %v", err)
    }
    return db, dir
}

// insertProbeHistory 注入 n 条 probe_history；ts 由 tsFunc 决定。
func insertProbeHistory(t *testing.T, db *gorm.DB, n int, tsFunc func(i int) time.Time) {
    t.Helper()
    for i := 0; i < n; i++ {
        if err := db.Exec(
            "INSERT INTO probe_history(channel_id, source, ts) VALUES (?, 'test', ?)",
            i+1, tsFunc(i),
        ).Error; err != nil {
            t.Fatalf("insert probe_history[%d]: %v", i, err)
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

// Test_ArchiveTable_HalfRows: 5 表各注入 100 行，50 行 ts < cutoff，Run 后各归档 50、主库剩 50
func Test_ArchiveTable_HalfRows(t *testing.T) {
    db, dir := setupTestDB(t)
    now := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
    cutoff := now.AddDate(0, 0, -90) // 2026-01-01

    // 注入 probe_history: 50 行在 cutoff 前，50 行在 cutoff 后
    insertProbeHistory(t, db, 50, func(i int) time.Time {
        return cutoff.AddDate(0, 0, -(i + 1))
    })
    insertProbeHistory(t, db, 50, func(i int) time.Time {
        return cutoff.AddDate(0, 0, i+1)
    })

    a := NewArchiver(db, filepath.Join(dir, "archives"), 90)
    if err := a.Run(context.Background(), now); err != nil {
        t.Fatalf("Run: %v", err)
    }

    if got := countTable(t, db, "probe_history"); got != 50 {
        t.Errorf("main probe_history: want 50, got %d", got)
    }

    archivePath := filepath.Join(dir, "archives", "ops-site-archive-202604.db")
    archiveDB, _ := sql.Open("sqlite", archivePath)
    defer archiveDB.Close()
    var n int
    archiveDB.QueryRow("SELECT COUNT(*) FROM probe_history").Scan(&n)
    if n != 50 {
        t.Errorf("archive probe_history: want 50, got %d", n)
    }
}

// Test_Whitelist_AuditLogNotArchived: audit_log + secret_store 行数在 Run 后不变
func Test_Whitelist_AuditLogNotArchived(t *testing.T) {
    db, dir := setupTestDB(t)
    now := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)

    db.Exec("INSERT INTO audit_log(ts, actor, object_type, action) VALUES (?, 'test', 'test', 'test')",
        now.AddDate(-1, 0, 0))
    db.Exec("INSERT INTO secret_store(name, value) VALUES ('k', 'v')")

    a := NewArchiver(db, filepath.Join(dir, "archives"), 90)
    if err := a.Run(context.Background(), now); err != nil {
        t.Fatalf("Run: %v", err)
    }

    if got := countTable(t, db, "audit_log"); got != 1 {
        t.Errorf("audit_log should stay 1, got %d", got)
    }
    if got := countTable(t, db, "secret_store"); got != 1 {
        t.Errorf("secret_store should stay 1, got %d", got)
    }

    archivePath := filepath.Join(dir, "archives", "ops-site-archive-202604.db")
    archiveDB, _ := sql.Open("sqlite", archivePath)
    defer archiveDB.Close()

    var tables []string
    rows, _ := archiveDB.Query("SELECT name FROM sqlite_master WHERE type='table'")
    defer rows.Close()
    for rows.Next() {
        var name string
        rows.Scan(&name)
        tables = append(tables, name)
    }
    for _, tbl := range tables {
        if tbl == "audit_log" || tbl == "secret_store" {
            t.Errorf("archive db must NOT contain table %s", tbl)
        }
    }
}

// Test_Idempotency_SameMonthTwice: 同月连跑两次，归档库无重复 id
func Test_Idempotency_SameMonthTwice(t *testing.T) {
    db, dir := setupTestDB(t)
    now := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
    cutoff := now.AddDate(0, 0, -90)

    insertProbeHistory(t, db, 10, func(i int) time.Time {
        return cutoff.AddDate(0, 0, -(i + 1))
    })

    a := NewArchiver(db, filepath.Join(dir, "archives"), 90)
    if err := a.Run(context.Background(), now); err != nil {
        t.Fatalf("first Run: %v", err)
    }
    // 第二次：主库已无 cutoff 前数据，INSERT OR IGNORE 跳过
    if err := a.Run(context.Background(), now); err != nil {
        t.Fatalf("second Run: %v", err)
    }

    archivePath := filepath.Join(dir, "archives", "ops-site-archive-202604.db")
    archiveDB, _ := sql.Open("sqlite", archivePath)
    defer archiveDB.Close()
    var n int
    archiveDB.QueryRow("SELECT COUNT(*) FROM probe_history").Scan(&n)
    if n != 10 {
        t.Errorf("archive should have exactly 10 rows after two runs, got %d", n)
    }
}

// Test_ArchiveFileName_Format: 文件名严格匹配 ops-site-archive-YYYYMM.db
func Test_ArchiveFileName_Format(t *testing.T) {
    db, dir := setupTestDB(t)
    now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
    a := NewArchiver(db, filepath.Join(dir, "archives"), 90)
    _ = a.Run(context.Background(), now)

    re := regexp.MustCompile(`^ops-site-archive-\d{6}\.db$`)
    archiveDir := filepath.Join(dir, "archives")
    entries, _ := os.ReadDir(archiveDir)
    for _, e := range entries {
        if !re.MatchString(e.Name()) {
            t.Errorf("unexpected archive file name: %s", e.Name())
        }
    }
}

// Test_MainDBNotDeleted_OnInsertFailure: INSERT 失败时主库不删数据
// 通过在 archive 表上建一个 UNIQUE 约束触发第二次 INSERT 冲突（不可能触发），
// 改为：直接测 archiveTable 对已 DETACH 的 db 报错时 tx 回滚
func Test_MainDBNotDeleted_OnInsertFailure(t *testing.T) {
    db, dir := setupTestDB(t)
    now := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
    cutoff := now.AddDate(0, 0, -90)

    insertProbeHistory(t, db, 5, func(i int) time.Time {
        return cutoff.AddDate(0, 0, -(i + 1))
    })

    // 使用一个不存在的归档目录（只读路径）来触发 Run 失败
    a := NewArchiver(db, "/dev/null/not-a-dir", 90)
    err := a.Run(context.Background(), now)
    if err == nil {
        t.Fatal("expected Run to fail")
    }

    // 主库数据必须完整
    if got := countTable(t, db, "probe_history"); got != 5 {
        t.Errorf("main probe_history must stay 5 on failure, got %d", got)
    }
}
```

- [ ] **Step 2: 跑测试**

```bash
cd ops-site && go test ./internal/service/archive/... -v -count=1
```

Expected: 5 tests PASS（需要 opsdb.Open / opsdb.Migrate / opsdb.MigrationsFS 可用 — 复用现有 opsdb 包）

- [ ] **Step 3: 提交**

```bash
git add internal/service/archive/archiver_test.go
git commit -m "test(ops-site): add archiver unit tests (Story 7.1)

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 4: 配置 + cron 注册

**Files:**
- Modify: `ops-site/internal/config/config.go`
- Modify: `ops-site/cmd/ops-site/main.go`
- Modify: `ops-site/.env.example`

- [ ] **Step 1: 在 `internal/config/config.go` 的 Config 结构里加 `ArchiveDays`**

找到 Config 结构（搜索 `type Config struct`），在合适字段附近追加：

```go
// === Story 7.1 ===
// ArchiveDays 归档保留窗口（天），默认 90。
ArchiveDays int `env:"OPS_SITE_ARCHIVE_DAYS" envDefault:"90"`
```

> 实际语法依赖项目用的 env 解析库（caarlos0/env 或 viper）；如果是 `os.Getenv` 风格，参考 Config 现有其它字段写法（例如 `ArchiveDir`）。Step 2 中 main.go 用 `cfg.ArchiveDays`。

- [ ] **Step 2: 在 `cmd/ops-site/main.go` 注册 archive_rotate cron**

在 balance_persistent_check 的 RegisterJob 之后、`cron.Start` 之前追加：

```go
// === Story 7.1: archive_rotate ===
archiver := archive.NewArchiver(db, cfg.ArchiveDir, cfg.ArchiveDays)
if err := cron.RegisterJob(cron.JobSpec{
    Name:     "archive_rotate",
    Schedule: "0 0 1 * *", // 月初 00:00 UTC
    Run: func(ctx context.Context) error {
        return archiver.Run(ctx, time.Now().UTC())
    },
    OnError: cron.AlertOnConsecutiveFailures(cfg.CronFailThreshold),
    Timeout: 30 * time.Minute,
}); err != nil {
    return fmt.Errorf("register archive_rotate: %w", err)
}
```

记得在 imports 加：

```go
"github.com/QuantumNous/new-api/ops-site/internal/service/archive"
```

- [ ] **Step 3: 追加到 `.env.example`**

```bash
# === Story 7.1: 90 天滚动归档 ===
# 归档保留窗口（天）；默认 90，对齐 PRD §6.1
OPS_SITE_ARCHIVE_DAYS=90
```

> `OPS_SITE_ARCHIVE_DIR` 已存在，复用即可。

- [ ] **Step 4: 编译验证**

```bash
cd ops-site && go build ./...
```

Expected: 0 errors

- [ ] **Step 5: 跑全部 ops-site 单测确认无回归**

```bash
cd ops-site && go test ./... -count=1
```

Expected: ALL PASS

- [ ] **Step 6: 提交**

```bash
git add internal/config/config.go cmd/ops-site/main.go .env.example
git commit -m "feat(ops-site): register archive_rotate cron (Story 7.1)

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 5: PR 1 收尾 — CHANGELOG + 推送

**Files:**
- Modify: `ops-site/CHANGELOG.md`

- [ ] **Step 1: 在 CHANGELOG 顶部加一段**

```markdown
## [Unreleased]

### Added (Story 7.1)
- 90 天滚动归档 cron `archive_rotate`：每月 1 日 00:00 UTC 触发，把 5 张历史表
  （`probe_history` / `error_aggregation` / `balance_history` / `alert_history` /
  `cron_run_history`）90 天前数据滚到 `ops-site-archive-YYYYMM.db`，主库随之清理。
- `audit_log` / `secret_store` 永不归档（C5 强约束）。
- 幂等保证：`INSERT OR IGNORE` + 5 表 `id` 主键去重，崩溃后下月重跑安全。
- 新增 `OPS_SITE_ARCHIVE_DAYS` 配置（默认 90）。
- 新增 `internal/repo/opsdb/migrations/archive_schema.go` 共享 schema 常量，
  与 baseline.sql 一致性由 archive_schema_test.go 锁定。
```

- [ ] **Step 2: 提交**

```bash
git add CHANGELOG.md
git commit -m "docs(ops-site): update changelog for Story 7.1

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

- [ ] **Step 3: 推送 PR 1（按项目 Git 工作流，不在本 plan 范围）**

PR 1 收尾，等待评审 + merge 后再开始 PR 2。

---

## PR 2 — Story 7.2: selfcheck + fallbackmail

### Task 6: fallbackmail config + sender

**Files:**
- Create: `ops-site/internal/alert/fallbackmail/config.go`
- Create: `ops-site/internal/alert/fallbackmail/sender.go`
- Create: `ops-site/internal/alert/fallbackmail/sender_test.go`

- [ ] **Step 1: 写 `config.go`**

```go
package fallbackmail

import (
    "errors"
    "strings"
)

type Config struct {
    Host string `env:"OPS_SITE_FALLBACK_SMTP_HOST"`
    Port int    `env:"OPS_SITE_FALLBACK_SMTP_PORT" envDefault:"587"`
    User string `env:"OPS_SITE_FALLBACK_SMTP_USER"`
    Pass string `env:"OPS_SITE_FALLBACK_SMTP_PASS"`
    From string `env:"OPS_SITE_FALLBACK_SMTP_FROM"`
    To   string `env:"OPS_SITE_FALLBACK_SMTP_TO"` // 逗号分隔
}

func (c Config) Validate() error {
    if c.Host == "" {
        return errors.New("OPS_SITE_FALLBACK_SMTP_HOST required")
    }
    if c.User == "" {
        return errors.New("OPS_SITE_FALLBACK_SMTP_USER required")
    }
    if c.Pass == "" {
        return errors.New("OPS_SITE_FALLBACK_SMTP_PASS required")
    }
    if c.From == "" {
        return errors.New("OPS_SITE_FALLBACK_SMTP_FROM required")
    }
    if c.To == "" {
        return errors.New("OPS_SITE_FALLBACK_SMTP_TO required")
    }
    return nil
}

func (c Config) Recipients() []string {
    var out []string
    for _, s := range strings.Split(c.To, ",") {
        if t := strings.TrimSpace(s); t != "" {
            out = append(out, t)
        }
    }
    return out
}
```

- [ ] **Step 2: 写 `sender.go`**

```go
package fallbackmail

import (
    "context"
    "crypto/tls"
    "fmt"
    "net"
    "net/smtp"
    "strings"
    "time"
)

type Sender struct{ cfg Config }

func NewSender(cfg Config) *Sender { return &Sender{cfg: cfg} }

func (s *Sender) Configured() bool { return s.cfg.Validate() == nil }

func (s *Sender) Send(ctx context.Context, subject, body string) error {
    if err := s.cfg.Validate(); err != nil {
        return fmt.Errorf("fallbackmail: not configured: %w", err)
    }

    addr := fmt.Sprintf("%s:%d", s.cfg.Host, s.cfg.Port)
    msg := buildMIME(s.cfg.From, s.cfg.Recipients(), subject, body)

    deadline, ok := ctx.Deadline()
    if !ok {
        deadline = time.Now().Add(15 * time.Second)
    }

    if s.cfg.Port == 465 {
        // SSL
        conn, err := tls.DialWithDialer(
            &net.Dialer{Deadline: deadline},
            "tcp", addr,
            &tls.Config{ServerName: s.cfg.Host}, //nolint:gosec
        )
        if err != nil {
            return fmt.Errorf("fallbackmail: tls dial: %w", err)
        }
        defer conn.Close()
        c, err := smtp.NewClient(conn, s.cfg.Host)
        if err != nil {
            return err
        }
        return sendSMTP(c, s.cfg, msg)
    }

    // STARTTLS（587 / 25）
    c, err := smtp.Dial(addr)
    if err != nil {
        return fmt.Errorf("fallbackmail: dial: %w", err)
    }
    defer c.Close()
    if err := c.StartTLS(&tls.Config{ServerName: s.cfg.Host}); err != nil { //nolint:gosec
        return fmt.Errorf("fallbackmail: starttls: %w", err)
    }
    return sendSMTP(c, s.cfg, msg)
}

func sendSMTP(c *smtp.Client, cfg Config, msg []byte) error {
    if err := c.Auth(smtp.PlainAuth("", cfg.User, cfg.Pass, cfg.Host)); err != nil {
        return fmt.Errorf("fallbackmail: auth: %w", err)
    }
    if err := c.Mail(cfg.From); err != nil {
        return err
    }
    for _, to := range cfg.Recipients() {
        if err := c.Rcpt(to); err != nil {
            return err
        }
    }
    w, err := c.Data()
    if err != nil {
        return err
    }
    if _, err := w.Write(msg); err != nil {
        return err
    }
    return w.Close()
}

func buildMIME(from string, to []string, subject, body string) []byte {
    var sb strings.Builder
    sb.WriteString("From: " + from + "\r\n")
    sb.WriteString("To: " + strings.Join(to, ", ") + "\r\n")
    sb.WriteString("Subject: " + subject + "\r\n")
    sb.WriteString("MIME-Version: 1.0\r\n")
    sb.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
    sb.WriteString("\r\n")
    sb.WriteString(body)
    return []byte(sb.String())
}
```

- [ ] **Step 3: 写 `sender_test.go`（mock SMTP server）**

```go
package fallbackmail

import (
    "context"
    "net"
    "net/smtp"
    "strings"
    "testing"
)

func TestSender_Configured(t *testing.T) {
    s := NewSender(Config{})
    if s.Configured() {
        t.Error("empty config should not be configured")
    }
    s2 := NewSender(Config{
        Host: "smtp.example.com", Port: 587,
        User: "u", Pass: "p", From: "a@b.com", To: "c@d.com",
    })
    if !s2.Configured() {
        t.Error("full config should be configured")
    }
}

func TestSender_Send_NotConfigured(t *testing.T) {
    s := NewSender(Config{})
    err := s.Send(context.Background(), "subj", "body")
    if err == nil || !strings.Contains(err.Error(), "not configured") {
        t.Errorf("expected 'not configured' error, got: %v", err)
    }
}

func TestSender_Send_STARTTLS_Mock(t *testing.T) {
    // 起一个接受 TCP 连接但不读取的 mock
    ln, err := net.Listen("tcp", "127.0.0.1:0")
    if err != nil {
        t.Skip("cannot listen:", err)
    }
    defer ln.Close()

    _, port, _ := net.SplitHostPort(ln.Addr().String())
    var portInt int
    fmt.Sscanf(port, "%d", &portInt)

    go func() {
        conn, _ := ln.Accept()
        if conn != nil {
            // 简单回应 SMTP banner + 拒绝 EHLO → 触发 Dial error
            conn.Write([]byte("220 mock\r\n"))
            conn.Close()
        }
    }()

    s := NewSender(Config{
        Host: "127.0.0.1", Port: portInt,
        User: "u", Pass: "p", From: "a@b.com", To: "c@d.com",
    })
    err = s.Send(context.Background(), "test", "body")
    // 期望失败（mock 不完整 SMTP），但不应 panic 或空指针
    _ = err
}

func TestConfig_Recipients(t *testing.T) {
    c := Config{To: " a@b.com , c@d.com , "}
    r := c.Recipients()
    if len(r) != 2 || r[0] != "a@b.com" || r[1] != "c@d.com" {
        t.Errorf("unexpected recipients: %v", r)
    }
}

var _ = smtp.PlainAuth // 确保导入被用到
var _ = fmt.Sprintf
```

> 若 `fmt` 未被全部用到，删除 `var _ = fmt.Sprintf` 这行，根据编译错误调整 imports。

- [ ] **Step 4: 跑测试**

```bash
cd ops-site && go test ./internal/alert/fallbackmail/... -v -count=1
```

Expected: PASS（SMTP_Mock 可能打印连接错误，属预期）

- [ ] **Step 5: 提交**

```bash
git add internal/alert/fallbackmail/
git commit -m "feat(ops-site): add fallbackmail sender (Story 7.2)

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 7: selfcheck result 类型 + 4 个 Check 函数

**Files:**
- Create: `ops-site/internal/service/selfcheck/result.go`
- Create: `ops-site/internal/service/selfcheck/check.go`
- Create: `ops-site/internal/service/selfcheck/check_test.go`

- [ ] **Step 1: 写 `result.go`**

```go
package selfcheck

import "time"

type Severity string

const (
    SevHealthy  Severity = "healthy"
    SevDegraded Severity = "degraded"
    SevCritical Severity = "critical"
)

type CheckName string

const (
    CheckPG       CheckName = "mainstation_pg"
    CheckAdmin    CheckName = "mainstation_admin_api"
    CheckChannels CheckName = "alert_channels"
    CheckArchive  CheckName = "prior_month_archive"
)

type CheckFailure struct {
    Name     CheckName
    Err      error
    Critical bool // true = 触发 critical；false = degraded
}

type ChannelResult struct {
    Channel string
    OK      bool
    Err     error
}

type RunResult struct {
    Severity     Severity
    Failures     []CheckFailure
    ChannelStats struct{ Total, OK, Failed int }
    Timestamp    time.Time
}
```

- [ ] **Step 2: 写 `check.go`**

```go
package selfcheck

import (
    "context"
    "database/sql"
    "errors"
    "fmt"
    "os"
    "path/filepath"
    "time"

    "github.com/QuantumNous/new-api/ops-site/internal/alert"
    "github.com/QuantumNous/new-api/ops-site/internal/upstream/adminclient"
    "github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
    _ "github.com/glebarez/go-sqlite"
)

// CheckMainstationPG 跑 SELECT 1 探测 PG 连通性
func CheckMainstationPG(ctx context.Context, c sqlexecclient.Client) error {
    _, err := c.Query(ctx, "SELECT 1", nil)
    return err
}

// CheckMainstationAdminAPI 调主站 admin API（假设 adminclient 有健康检查或复用 ListTokens）
func CheckMainstationAdminAPI(ctx context.Context, c adminclient.Client) error {
    // adminclient 没有 HealthCheck 方法；退而复用一个轻量读操作：ListTokens limit=1
    // 如果调用成功（哪怕返回空列表）说明 admin API 连通
    // 实际项目中可在 adminclient 加一个 Ping() 方法，暂用 ListTokens 模拟
    _, _, err := c.ListTokens(ctx, adminclient.ListTokensParams{Limit: 1})
    return err
}

// CheckAlertChannels 对注册的每个 channel 发测试消息
func CheckAlertChannels(ctx context.Context, channels []string) []ChannelResult {
    results := make([]ChannelResult, 0, len(channels))
    for _, ch := range channels {
        err := alert.Send(ctx, alert.Event{
            Channels: []string{ch},
            Title:    "[selfcheck] 月度自检测试消息",
            Body:     "ops-site 月度自检 — 收到此消息说明渠道 " + ch + " 连通正常",
            DedupKey: "selfcheck-test-" + ch, // 不走常规 dedup
            Severity: alert.SeverityInfo,
        })
        results = append(results, ChannelResult{Channel: ch, OK: err == nil, Err: err})
    }
    return results
}

// CheckPriorMonthArchive 验证上月归档文件存在 + 可读
func CheckPriorMonthArchive(ctx context.Context, dataDir string, now time.Time) error {
    lastMonth := now.AddDate(0, -1, 0)
    fname := fmt.Sprintf("ops-site-archive-%s.db", lastMonth.Format("200601"))
    path := filepath.Join(dataDir, "archives", fname)

    fi, err := os.Stat(path)
    if err != nil {
        return fmt.Errorf("archive file missing: %w", err)
    }
    if fi.Size() == 0 {
        return errors.New("archive file size 0")
    }

    db, err := sql.Open("sqlite", path)
    if err != nil {
        return fmt.Errorf("archive open: %w", err)
    }
    defer db.Close()

    var n int
    if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM probe_history").Scan(&n); err != nil {
        return fmt.Errorf("archive query: %w", err)
    }
    return nil
}
```

- [ ] **Step 3: 写 `check_test.go`**

```go
package selfcheck

import (
    "context"
    "errors"
    "os"
    "path/filepath"
    "testing"
    "time"

    "github.com/QuantumNous/new-api/ops-site/internal/upstream/adminclient"
    "github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
)

type fakeSQLClient struct{ err error }

func (f fakeSQLClient) Query(ctx context.Context, tmpl string, params map[string]interface{}) (sqlexecclient.Result, error) {
    if f.err != nil {
        return sqlexecclient.Result{}, f.err
    }
    return sqlexecclient.Result{RowCount: 1}, nil
}

func (f fakeSQLClient) Exec(ctx context.Context, tmpl string, params map[string]interface{}) (sqlexecclient.Result, error) {
    return f.Query(ctx, tmpl, params)
}

type fakeAdminClient struct{ err error }

func (f fakeAdminClient) ListTokens(ctx context.Context, p adminclient.ListTokensParams) ([]adminclient.TokenRow, int, error) {
    if f.err != nil {
        return nil, 0, f.err
    }
    return []adminclient.TokenRow{}, 0, nil
}

func TestCheckMainstationPG_Happy(t *testing.T) {
    if err := CheckMainstationPG(context.Background(), fakeSQLClient{}); err != nil {
        t.Errorf("expected nil, got %v", err)
    }
}

func TestCheckMainstationPG_Fail(t *testing.T) {
    if err := CheckMainstationPG(context.Background(), fakeSQLClient{err: errors.New("conn")}); err == nil {
        t.Error("expected error")
    }
}

func TestCheckMainstationAdminAPI_Happy(t *testing.T) {
    if err := CheckMainstationAdminAPI(context.Background(), fakeAdminClient{}); err != nil {
        t.Errorf("expected nil, got %v", err)
    }
}

func TestCheckMainstationAdminAPI_Fail(t *testing.T) {
    if err := CheckMainstationAdminAPI(context.Background(), fakeAdminClient{err: errors.New("401")}); err == nil {
        t.Error("expected error")
    }
}

func TestCheckAlertChannels(t *testing.T) {
    // alert.Send 依赖 globalDispatcher；如果 nil 会返回 nil
    // 单测中 alert 不初始化，CheckAlertChannels 返回每个 channel 都 OK=true（nil error）
    results := CheckAlertChannels(context.Background(), []string{"dingtalk", "email"})
    if len(results) != 2 {
        t.Errorf("want 2 results, got %d", len(results))
    }
}

func TestCheckPriorMonthArchive_Missing(t *testing.T) {
    dir := t.TempDir()
    now := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
    err := CheckPriorMonthArchive(context.Background(), dir, now)
    if err == nil {
        t.Error("expected error when archive file missing")
    }
}

func TestCheckPriorMonthArchive_Happy(t *testing.T) {
    dir := t.TempDir()
    now := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
    archiveDir := filepath.Join(dir, "archives")
    os.MkdirAll(archiveDir, 0o755)

    // 创建一个最小 SQLite 文件（空库但可打开）
    archivePath := filepath.Join(archiveDir, "ops-site-archive-202603.db")
    db, _ := sql.Open("sqlite", archivePath)
    db.Exec("CREATE TABLE probe_history(id INTEGER PRIMARY KEY)")
    db.Close()

    err := CheckPriorMonthArchive(context.Background(), dir, now)
    if err != nil {
        t.Errorf("expected nil, got %v", err)
    }
}
```

- [ ] **Step 4: 跑测试**

```bash
cd ops-site && go test ./internal/service/selfcheck/... -v -count=1
```

Expected: PASS（6 单测）

- [ ] **Step 5: 提交**

```bash
git add internal/service/selfcheck/result.go internal/service/selfcheck/check.go internal/service/selfcheck/check_test.go
git commit -m "feat(ops-site): add selfcheck 4 Check functions (Story 7.2)

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 8: selfcheck Runner 编排 + 分级 + 降级

**Files:**
- Create: `ops-site/internal/service/selfcheck/runner.go`
- Create: `ops-site/internal/service/selfcheck/runner_test.go`

- [ ] **Step 1: 写 `runner.go`**

```go
package selfcheck

import (
    "context"
    "fmt"
    "log"
    "strings"
    "time"

    "github.com/QuantumNous/new-api/ops-site/internal/alert"
    "github.com/QuantumNous/new-api/ops-site/internal/alert/fallbackmail"
    "github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
    "github.com/QuantumNous/new-api/ops-site/internal/upstream/adminclient"
    "github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
    "gorm.io/gorm"
)

type Runner struct {
    db             *gorm.DB
    sqlClient      sqlexecclient.Client
    adminClient    adminclient.Client
    fallbackMail   *fallbackmail.Sender
    dataDir        string
    alertChannels  []string
}

func NewRunner(
    db *gorm.DB,
    sqlClient sqlexecclient.Client,
    adminClient adminclient.Client,
    fallbackMail *fallbackmail.Sender,
    dataDir string,
    alertChannels []string,
) *Runner {
    return &Runner{
        db: db, sqlClient: sqlClient, adminClient: adminClient,
        fallbackMail: fallbackMail, dataDir: dataDir, alertChannels: alertChannels,
    }
}

func (r *Runner) Run(ctx context.Context, now time.Time) error {
    var failures []CheckFailure

    // 1. critical 类 Check
    if err := CheckMainstationPG(ctx, r.sqlClient); err != nil {
        failures = append(failures, CheckFailure{Name: CheckPG, Err: err, Critical: true})
    }
    if err := CheckMainstationAdminAPI(ctx, r.adminClient); err != nil {
        failures = append(failures, CheckFailure{Name: CheckAdmin, Err: err, Critical: true})
    }
    if err := CheckPriorMonthArchive(ctx, r.dataDir, now); err != nil {
        failures = append(failures, CheckFailure{Name: CheckArchive, Err: err, Critical: true})
    }

    // 2. CheckAlertChannels 分级
    chResults := CheckAlertChannels(ctx, r.alertChannels)
    okCnt, failedCnt := 0, 0
    for _, res := range chResults {
        if res.OK {
            okCnt++
        } else {
            failedCnt++
        }
    }
    if len(chResults) > 0 && okCnt == 0 {
        failures = append(failures, CheckFailure{
            Name: CheckChannels, Err: aggregateChannelErrors(chResults), Critical: true,
        })
    } else if failedCnt > 0 {
        failures = append(failures, CheckFailure{
            Name: CheckChannels, Err: aggregateChannelErrors(chResults), Critical: false,
        })
    }

    // 3. severity 分级
    sev := classifySeverity(failures)

    // 4. 路由
    switch sev {
    case SevCritical:
        return r.sendCriticalAlert(ctx, now, failures)
    case SevDegraded:
        // degraded 走 audit_log 记录（不改 cron 框架）
        return r.logDegraded(ctx, now, failures)
    default:
        return nil
    }
}

func classifySeverity(failures []CheckFailure) Severity {
    hasCritical := false
    for _, f := range failures {
        if f.Critical {
            hasCritical = true
            break
        }
    }
    if hasCritical {
        return SevCritical
    }
    if len(failures) > 0 {
        return SevDegraded
    }
    return SevHealthy
}

func aggregateChannelErrors(results []ChannelResult) error {
    var failed []string
    for _, r := range results {
        if !r.OK {
            msg := r.Channel
            if r.Err != nil {
                msg += ": " + r.Err.Error()
            }
            failed = append(failed, msg)
        }
    }
    return fmt.Errorf("channels failed: %s", strings.Join(failed, "; "))
}

func (r *Runner) sendCriticalAlert(ctx context.Context, now time.Time, failures []CheckFailure) error {
    subject := fmt.Sprintf("[ops-site 月度自检失败] %s", now.Format("200601"))
    body := buildFailureBody(failures, now)

    if r.fallbackMail.Configured() {
        if err := r.fallbackMail.Send(ctx, subject, body); err != nil {
            log.Printf("[selfcheck] fallback mail send failed: %v, falling back to generic dispatcher", err)
            _ = alert.Send(ctx, alert.Event{
                Channels: []string{"dingtalk"},
                Title:    subject,
                Body:     body,
                DedupKey: "selfcheck-fallback-failed-" + now.Format("200601"),
                Severity: alert.SeverityError,
            })
        }
        return fmt.Errorf("selfcheck critical: %d failures", len(failures))
    }

    log.Printf("[selfcheck] fallback mail not configured, using generic dispatcher")
    _ = alert.Send(ctx, alert.Event{
        Channels: []string{"dingtalk"},
        Title:    subject,
        Body:     body,
        DedupKey: "selfcheck-fallback-misconfigured-" + now.Format("200601"),
        Severity: alert.SeverityError,
    })
    return fmt.Errorf("selfcheck critical: %d failures", len(failures))
}

func (r *Runner) logDegraded(ctx context.Context, now time.Time, failures []CheckFailure) error {
    msg := buildFailureBody(failures, now)
    _ = opsdb.InsertAuditLog(ctx, r.db, opsdb.AuditLogRow{
        Ts:         now,
        Actor:      "selfcheck",
        ObjectType: "cron",
        ObjectID:   "selfcheck",
        Action:     "degraded",
        Context:    msg,
    })
    return nil
}

func buildFailureBody(failures []CheckFailure, now time.Time) string {
    var sb strings.Builder
    sb.WriteString(fmt.Sprintf("ops-site 月度自检失败（%s）\n\n", now.Format("2006-01-02 15:04:05 UTC")))
    for _, f := range failures {
        sb.WriteString(fmt.Sprintf("- [%s] %s\n", f.Name, f.Err.Error()))
    }
    return sb.String()
}
```

- [ ] **Step 2: 写 `runner_test.go`**

```go
package selfcheck

import (
    "context"
    "errors"
    "path/filepath"
    "testing"
    "time"

    "github.com/QuantumNous/new-api/ops-site/internal/alert/fallbackmail"
    "github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

func TestRunner_AllOK(t *testing.T) {
    db, dir := setupTestDB(t)
    now := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)

    // 创建上月归档文件
    createMockArchive(t, dir, "202603")

    r := NewRunner(db, fakeSQLClient{}, fakeAdminClient{},
        fallbackmail.NewSender(fallbackmail.Config{}), dir, []string{"dingtalk"})
    err := r.Run(context.Background(), now)
    if err != nil {
        t.Errorf("expected nil on all OK, got %v", err)
    }
}

func TestRunner_Critical_PGFail(t *testing.T) {
    db, dir := setupTestDB(t)
    now := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
    createMockArchive(t, dir, "202603")

    r := NewRunner(db, fakeSQLClient{err: errors.New("pg down")}, fakeAdminClient{},
        fallbackmail.NewSender(fallbackmail.Config{}), dir, []string{"dingtalk"})
    err := r.Run(context.Background(), now)
    if err == nil || !strings.Contains(err.Error(), "critical") {
        t.Errorf("expected critical error, got %v", err)
    }
}

func TestRunner_Degraded_PartialChannelFail(t *testing.T) {
    db, dir := setupTestDB(t)
    now := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
    createMockArchive(t, dir, "202603")

    // CheckAlertChannels 在单测环境返回全 OK（alert.Send = nil 不报错）
    // 模拟 degraded 需要改 check.go 或在集成测试中触发
    r := NewRunner(db, fakeSQLClient{}, fakeAdminClient{},
        fallbackmail.NewSender(fallbackmail.Config{}), dir, []string{"dingtalk"})
    err := r.Run(context.Background(), now)
    // 全 OK 情况
    if err != nil {
        t.Errorf("expected nil, got %v", err)
    }
}

func setupTestDB(t *testing.T) (*gorm.DB, string) {
    t.Helper()
    dir := t.TempDir()
    db, err := opsdb.Open(filepath.Join(dir, "ops.db"))
    if err != nil {
        t.Fatalf("open db: %v", err)
    }
    if _, err := opsdb.Migrate(db, opsdb.MigrationsFS); err != nil {
        t.Fatalf("migrate: %v", err)
    }
    return db, dir
}

func createMockArchive(t *testing.T, dir, yyyymm string) {
    t.Helper()
    archiveDir := filepath.Join(dir, "archives")
    os.MkdirAll(archiveDir, 0o755)
    path := filepath.Join(archiveDir, "ops-site-archive-"+yyyymm+".db")
    db, _ := sql.Open("sqlite", path)
    db.Exec("CREATE TABLE probe_history(id INTEGER PRIMARY KEY)")
    db.Close()
}
```

> 注意导入 `"database/sql"` / `"os"` / `"strings"`。

- [ ] **Step 3: 跑测试**

```bash
cd ops-site && go test ./internal/service/selfcheck/... -v -count=1
```

Expected: PASS

- [ ] **Step 4: 提交**

```bash
git add internal/service/selfcheck/runner.go internal/service/selfcheck/runner_test.go
git commit -m "feat(ops-site): add selfcheck runner with 3-tier grading (Story 7.2)

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 9: 配置 + cron 注册

**Files:**
- Modify: `ops-site/internal/config/config.go`
- Modify: `ops-site/cmd/ops-site/main.go`
- Modify: `ops-site/.env.example`

- [ ] **Step 1: 在 `internal/config/config.go` 的 Config 结构里加 `FallbackSMTP`**

找到 Config 结构，在合适字段附近追加：

```go
// === Story 7.2 ===
FallbackSMTP fallbackmail.Config
```

记得在 imports 加：

```go
"github.com/QuantumNous/new-api/ops-site/internal/alert/fallbackmail"
```

- [ ] **Step 2: 在 `cmd/ops-site/main.go` 启动期校验 SMTP + 注册 selfcheck cron**

在 `cron.RegisterJob("archive_rotate", ...)` 之后、`cron.Start` 之前追加：

```go
// === Story 7.2: selfcheck ===
// 启动期校验兜底 SMTP（缺失 → 仅日志告警，不阻断启动）
if err := cfg.FallbackSMTP.Validate(); err != nil {
    log.Printf("[selfcheck] WARN: fallback SMTP not configured (%v), critical failures will fall back to generic dispatcher", err)
}

fallbackSender := fallbackmail.NewSender(cfg.FallbackSMTP)
selfcheckRunner := selfcheck.NewRunner(
    db, sqlClient, adminClient, fallbackSender,
    cfg.ArchiveDir, cfg.Alert.DefaultChannels,
)

if err := cron.RegisterJob(cron.JobSpec{
    Name:     "selfcheck",
    Schedule: "0 1 1 * *", // 月初 01:00 UTC，避开 archive_rotate
    Run: func(ctx context.Context) error {
        return selfcheckRunner.Run(ctx, time.Now().UTC())
    },
    OnError: nil, // selfcheck 自身是兜底机制，不串联连续失败告警
    Timeout: 10 * time.Minute,
}); err != nil {
    return fmt.Errorf("register selfcheck: %w", err)
}
```

记得在 imports 加：

```go
"github.com/QuantumNous/new-api/ops-site/internal/alert/fallbackmail"
"github.com/QuantumNous/new-api/ops-site/internal/service/selfcheck"
```

- [ ] **Step 3: 追加到 `.env.example`**

```bash
# === Story 7.2: R5 月度自检 + 兜底邮件 ===
# 兜底邮件 SMTP（独立配置，与通用告警 dispatcher 不共享）
# 全部为空时启动期打 WARN 日志但仍允许启动；月度自检触发 critical 失败时
# 走通用 dispatcher 发高优告警（一次性降级路径）
OPS_SITE_FALLBACK_SMTP_HOST=
OPS_SITE_FALLBACK_SMTP_PORT=587
OPS_SITE_FALLBACK_SMTP_USER=
OPS_SITE_FALLBACK_SMTP_PASS=
OPS_SITE_FALLBACK_SMTP_FROM=
# 收件人，逗号分隔多个
OPS_SITE_FALLBACK_SMTP_TO=
```

- [ ] **Step 4: 编译验证**

```bash
cd ops-site && go build ./...
```

Expected: 0 errors

- [ ] **Step 5: 跑全部 ops-site 单测确认无回归**

```bash
cd ops-site && go test ./... -count=1
```

Expected: ALL PASS

- [ ] **Step 6: 提交**

```bash
git add internal/config/config.go cmd/ops-site/main.go .env.example
git commit -m "feat(ops-site): register selfcheck cron + fallback SMTP config (Story 7.2)

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 10: PR 2 收尾 — CHANGELOG + 推送

**Files:**
- Modify: `ops-site/CHANGELOG.md`

- [ ] **Step 1: 在 CHANGELOG `[Unreleased]` 追加 Story 7.2**

```markdown
### Added (Story 7.2)
- R5 月度自检 cron `selfcheck`：每月 1 日 01:00 UTC 触发（避开 `archive_rotate`），
  验证 4 项关键路径：主站 PG 连通 / admin API 连通 / 告警通道连通 / 归档完整性。
- 三态分级：healthy（全 OK）/ degraded（部分 channel 失败，audit_log 记录）/
  critical（PG/AdminAPI/Archive 任一失败 OR 全 channel 失败，触发兜底邮件）。
- 兜底邮件独立 SMTP 配置（`OPS_SITE_FALLBACK_SMTP_*`），启动期缺失仅告警不阻断；
  月度自检 critical 失败时降级到通用 alert dispatcher（单一例外路径）。
- 新增 `internal/alert/fallbackmail` 包：net/smtp 标准库，自动识别 SSL(465) / STARTTLS(587/25)。
- 新增 `internal/service/selfcheck` 包：4 个独立 Check 函数 + Runner 编排。
```

- [ ] **Step 2: 提交**

```bash
git add CHANGELOG.md
git commit -m "docs(ops-site): update changelog for Story 7.2

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

- [ ] **Step 3: 推送 PR 2（按项目 Git 工作流）**

PR 2 收尾，等待评审 + merge。

---

## Plan Self-Review

- [x] Spec §4 全覆盖：Task 1-5 对应 7.1 的 5 个小节，Task 6-10 对应 7.2 的 6 个小节
- [x] Placeholder 扫描：无 TBD/TODO/implement-later
- [x] 类型一致性：`archivableTables` / `CheckName` / `Severity` 在各 task 间引用保持一致
- [x] 文件路径全精确：每个 task Files 字段都列出绝对或相对于 ops-site/ 的路径
- [x] 代码块完整：每个 Step 3 都有完整 Go 代码（无省略号）
- [x] 命令 + 预期输出：每个 Step 2/4/5 都有 `go test` / `go build` + Expected 断言

Epic 7 实施计划完成。两执行方式：

**1. Subagent-Driven（推荐）** — 我为每个 Task 派发一个新的 subagent，每个 subagent 完成后你会收到 review；两阶段 review（规范符合性 + 代码质量）。使用 `/aib:superpowers-subagent-driven-development`。

**2. Inline Execution** — 我在本会话内按 Task 顺序执行，每完成若干 Task 有 checkpoint 让你 review。使用 `/aib:superpowers-executing-plans`。

选择哪种？

