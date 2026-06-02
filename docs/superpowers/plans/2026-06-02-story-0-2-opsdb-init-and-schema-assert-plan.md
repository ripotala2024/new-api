# Story 0.2 — ops-site 自有库初始化与主站 schema 断言 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 落地 ops-site 自有 SQLite 12 表 baseline + 主站 4 表 PG 漂移断言（CC-1 兑现 + W0 PoC K1 通过路径），按 dev/prod 模式分别 skip / fail-fast。

**Architecture:** `cmd/ops-site/main.go` 串起 `config.Load → opsdb.Open + Migrate → schemaassert.Assert(executor) → server.NewRouter → Run`。`internal/repo/opsdb/` 持有自有 SQLite + GORM model + go:embed 迁移文件；`internal/schemaassert/` 提供 `SqlExecutor` 接口、PG-only 类型映射、diff 算法、`MockExecutor` 与 `mainstation_spec.go` 反射快照。Story 0.3 实现真实 sqlexecclient 后替换 main.go 中的 `executor` 变量即激活 fail-fast。

**Tech Stack:** Go 1.22+, GORM v2 + `gorm.io/gorm/schema.NamingStrategy`, `github.com/glebarez/sqlite`, `//go:embed`, 主站 `pkg/sqltpl` 模板类型。

**Spec:** `docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md`

---

## File Structure

**新建文件**（按依赖顺序）

```
ops-site/
├── internal/repo/opsdb/
│   ├── conn.go                                       # Open(cfg) -> *gorm.DB
│   ├── migrate.go                                    # Migrate(db, fsys) (applied int, err)
│   ├── migrations_embed.go                           # //go:embed migrations/*.sql var MigrationsFS
│   ├── migrate_test.go                               # 4 用例：首次/幂等/事务回滚/排序
│   ├── migrations/
│   │   └── 20260602T000000_init_baseline.sql        # 12 张表 baseline DDL
│   ├── portal_link.go         degradation_rule.go    probe_history.go
│   ├── error_aggregation.go   balance_threshold.go   balance_history.go
│   ├── alert_rule.go          alert_history.go       cron_run_history.go
│   └── audit_log.go           secret_store.go        system_config.go
├── internal/schemaassert/
│   ├── types.go                                      # TableSpec / ColumnSpec / Diff / SqlExecutor / ColumnInfo
│   ├── reflect.go                                    # SpecFromGormModel(model) TableSpec
│   ├── assert.go                                     # Assert(ctx, exec, specs) ([]Diff, error)
│   ├── print.go                                      # PrintDiffs(diffs, pageSize) (reportPath, err)
│   ├── templates.go                                  # PG information_schema SQL 模板
│   ├── mock.go                                       # MockExecutor（生产可用，不仅限 _test.go）
│   ├── mainstation_spec.go                           # ChannelSpec / TokenSpec / UserSpec / LogSpec 反射变量
│   ├── reflect_test.go                               # golden file 防 model 字段静默漂移
│   ├── assert_test.go                                # 5 mock 用例（全匹配 / 类型 / PK / Unique / err 透传）
│   ├── print_test.go                                 # 分页三分支
│   └── testdata/
│       ├── spec_channels.json                        # reflect golden
│       ├── spec_tokens.json
│       ├── spec_users.json
│       └── spec_logs.json
├── migrations/
│   └── README.md                                     # 索引：真实文件位于 internal/repo/opsdb/migrations/
└── scripts/
    └── check_no_automigrate.sh                       # 铁律 7 静态扫描
```

**修改文件**

```
ops-site/cmd/ops-site/main.go                         # wire opsdb + schemaassert + 4 行启动日志
ops-site/scripts/build.sh                             # 顶端追加 check_no_automigrate.sh 调用
ops-site/CLAUDE.md                                    # 项目骨架速查移除 mainstation/
ops-site/README.md                                    # 追加「自有库与 schema 断言」章节
docs/bmad/architecture/architecture-ops-site-20260602/architecture.md  # Complete-Project-Tree 节同步修订
ops-site/go.mod / go.sum                              # 补 gorm.io/gorm + glebarez/sqlite（如尚未引入）
```

**删除文件**（如存在）

```
ops-site/internal/repo/mainstation/                   # 整个目录砍掉（如 Story 0.1 已建出）
```

---

## Phase 1 — opsdb 包骨架与 12 表 GORM model

### Task 1: 建包目录 + 补 go.mod 依赖

**Files:**
- Create: `ops-site/internal/repo/opsdb/.gitkeep` (临时占位，下个 task 删)
- Modify: `ops-site/go.mod`

**Covers AC:** AC-1, AC-5

- [ ] **Step 1.1: 建目录并删空壳 mainstation（如存在）**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
mkdir -p internal/repo/opsdb/migrations
mkdir -p internal/schemaassert/testdata
[ -d internal/repo/mainstation ] && git rm -rf internal/repo/mainstation || echo "mainstation/ not present, skip"
```

Expected: `internal/repo/opsdb/migrations/` 与 `internal/schemaassert/testdata/` 存在；如有 mainstation 则被 git rm。

- [ ] **Step 1.2: 检查 go.mod 是否已含 gorm + glebarez/sqlite**

Run: `cd ops-site && grep -E 'gorm.io/gorm|glebarez/sqlite' go.mod`

Expected: 若无输出则下一步补依赖；若已含则跳到 Step 1.4。

- [ ] **Step 1.3: 补 GORM + sqlite driver 依赖**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go get gorm.io/gorm@v1.25.2
go get github.com/glebarez/sqlite@v1.9.0
go mod tidy
```

Expected: `go.mod` 含 `gorm.io/gorm v1.25.2` 与 `github.com/glebarez/sqlite v1.9.0`；`go.sum` 同步更新。

- [ ] **Step 1.4: 校验编译**

Run: `cd ops-site && go build ./...`
Expected: PASS（无新代码，仅依赖更新；现有 main.go 仍可编译）。

- [ ] **Step 1.5: Commit**

```bash
git add ops-site/go.mod ops-site/go.sum
git add -u ops-site/internal/repo/mainstation 2>/dev/null || true
git commit -m "chore(ops-site/0.2): scaffold opsdb dirs + add gorm/sqlite deps"
```

---

### Task 2: 12 张表 GORM model（不含 CRUD）

**Files:**
- Create: `ops-site/internal/repo/opsdb/portal_link.go`
- Create: `ops-site/internal/repo/opsdb/degradation_rule.go`
- Create: `ops-site/internal/repo/opsdb/probe_history.go`
- Create: `ops-site/internal/repo/opsdb/error_aggregation.go`
- Create: `ops-site/internal/repo/opsdb/balance_threshold.go`
- Create: `ops-site/internal/repo/opsdb/balance_history.go`
- Create: `ops-site/internal/repo/opsdb/alert_rule.go`
- Create: `ops-site/internal/repo/opsdb/alert_history.go`
- Create: `ops-site/internal/repo/opsdb/cron_run_history.go`
- Create: `ops-site/internal/repo/opsdb/audit_log.go`
- Create: `ops-site/internal/repo/opsdb/secret_store.go`
- Create: `ops-site/internal/repo/opsdb/system_config.go`

**Covers AC:** AC-1, AC-5

- [ ] **Step 2.1: 写 portal_link.go**

```go
package opsdb

import "time"

// Why: D1.1 表名严格单数；GORM 默认复数化在此处会与 baseline DDL 冲突
type PortalLink struct {
	Id           int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	Name         string    `json:"name" gorm:"not null"`
	URL          string    `json:"url" gorm:"column:url;not null"`
	Region       string    `json:"region"`
	Icon         string    `json:"icon"`
	Category     string    `json:"category"`
	DisplayOrder int       `json:"display_order" gorm:"not null;default:0"`
	Enabled      bool      `json:"enabled" gorm:"not null;default:true"`
	OpenMode     string    `json:"open_mode" gorm:"not null;default:'new_tab'"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (PortalLink) TableName() string { return "portal_link" }
```

- [ ] **Step 2.2: 写 degradation_rule.go**

```go
package opsdb

import "time"

type DegradationRule struct {
	Id        int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	Name      string    `json:"name" gorm:"not null"`
	Enabled   bool      `json:"enabled" gorm:"not null;default:true"`
	Kind      string    `json:"kind" gorm:"not null"` // consecutive_fail | window_fail_count
	Params    string    `json:"params" gorm:"not null"`
	Action    string    `json:"action" gorm:"not null"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (DegradationRule) TableName() string { return "degradation_rule" }
```

- [ ] **Step 2.3: 写 probe_history.go（历史类，含 ts）**

```go
package opsdb

import "time"

type ProbeHistory struct {
	Id         int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	ChannelId  int64     `json:"channel_id" gorm:"not null"`
	Endpoint   string    `json:"endpoint"`
	HTTPStatus int       `json:"http_status"`
	ErrMsg     string    `json:"err_msg"`
	LatencyMs  int       `json:"latency_ms"`
	Source     string    `json:"source" gorm:"not null;default:'cron'"` // cron | manual
	Ts         time.Time `json:"ts" gorm:"not null;index"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (ProbeHistory) TableName() string { return "probe_history" }
```

- [ ] **Step 2.4: 写 error_aggregation.go**

```go
package opsdb

import "time"

type ErrorAggregation struct {
	Id          int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	ChannelId   int64     `json:"channel_id" gorm:"not null"`
	ErrorCode   string    `json:"error_code" gorm:"not null"`
	WindowStart time.Time `json:"window_start" gorm:"not null"`
	WindowEnd   time.Time `json:"window_end" gorm:"not null"`
	Count       int       `json:"count" gorm:"not null"`
	Sample      string    `json:"sample"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (ErrorAggregation) TableName() string { return "error_aggregation" }
```

- [ ] **Step 2.5: 写 balance_threshold.go**

```go
package opsdb

import "time"

type BalanceThreshold struct {
	Id           int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	ChannelId    int64     `json:"channel_id" gorm:"not null;uniqueIndex:uniq_balance_threshold_channel"`
	EnoughAbove  float64   `json:"enough_above"`
	WarnBelow    float64   `json:"warn_below"`
	LowBelow     float64   `json:"low_below"`
	Unit         string    `json:"unit" gorm:"not null;default:'USD'"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (BalanceThreshold) TableName() string { return "balance_threshold" }
```

- [ ] **Step 2.6: 写 balance_history.go**

```go
package opsdb

import "time"

type BalanceHistory struct {
	Id          int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	ChannelId   int64     `json:"channel_id" gorm:"not null"`
	Balance     float64   `json:"balance"`
	Unit        string    `json:"unit"`
	Unsupported bool      `json:"unsupported" gorm:"not null;default:false"`
	Ts          time.Time `json:"ts" gorm:"not null;index"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (BalanceHistory) TableName() string { return "balance_history" }
```

- [ ] **Step 2.7: 写 alert_rule.go**

```go
package opsdb

import "time"

type AlertRule struct {
	Id              int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	Name            string    `json:"name" gorm:"not null"`
	Enabled         bool      `json:"enabled" gorm:"not null;default:true"`
	Kind            string    `json:"kind" gorm:"not null"`
	Params          string    `json:"params" gorm:"not null"`
	Channels        string    `json:"channels" gorm:"not null"` // JSON 数组：["dingtalk","email","webhook"]
	DedupWindowSec  int       `json:"dedup_window_sec" gorm:"not null;default:900"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func (AlertRule) TableName() string { return "alert_rule" }
```

- [ ] **Step 2.8: 写 alert_history.go（dedup_key 故意非 UNIQUE）**

```go
package opsdb

import "time"

// Why: dedup_key 故意非 UNIQUE — FR-22 抖动期 900s 去重靠应用层
// SELECT WHERE dedup_key=? AND ts>now()-window 实现，UNIQUE 会让同 key 永久挡死。
type AlertHistory struct {
	Id        int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	RuleId    int64     `json:"rule_id" gorm:"not null"`
	Ts        time.Time `json:"ts" gorm:"not null"`
	Channel   string    `json:"channel" gorm:"not null"`
	Payload   string    `json:"payload" gorm:"not null"`
	OK        bool      `json:"ok" gorm:"not null"`
	ErrMsg    string    `json:"err_msg"`
	DedupKey  string    `json:"dedup_key" gorm:"not null;index:idx_alert_history_dedup"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (AlertHistory) TableName() string { return "alert_history" }
```

- [ ] **Step 2.9: 写 cron_run_history.go**

```go
package opsdb

import "time"

type CronRunHistory struct {
	Id         int64      `json:"id" gorm:"primaryKey;autoIncrement"`
	JobId      string     `json:"job_id" gorm:"not null"`
	StartedAt  time.Time  `json:"started_at" gorm:"not null"`
	FinishedAt *time.Time `json:"finished_at"`
	Status     string     `json:"status" gorm:"not null"` // success | fail | running
	ErrMsg     string     `json:"err_msg"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

func (CronRunHistory) TableName() string { return "cron_run_history" }
```

- [ ] **Step 2.10: 写 audit_log.go**

```go
package opsdb

import "time"

type AuditLog struct {
	Id         int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	Ts         time.Time `json:"ts" gorm:"not null"`
	Actor      string    `json:"actor" gorm:"not null"` // user 或 ops-site:auto
	ObjectType string    `json:"object_type" gorm:"not null"`
	ObjectId   string    `json:"object_id"`
	Action     string    `json:"action" gorm:"not null"`
	BeforeJson string    `json:"before_json"`
	AfterJson  string    `json:"after_json"`
	Context    string    `json:"context"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (AuditLog) TableName() string { return "audit_log" }
```

- [ ] **Step 2.11: 写 secret_store.go**

```go
package opsdb

import "time"

type SecretStore struct {
	Id        int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	Name      string    `json:"name" gorm:"not null;uniqueIndex:uniq_secret_store_name"`
	Value     string    `json:"value" gorm:"not null"` // base64(AES-256-GCM 密文)
	NonceHint string    `json:"nonce_hint"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (SecretStore) TableName() string { return "secret_store" }
```

- [ ] **Step 2.12: 写 system_config.go**

```go
package opsdb

import "time"

type SystemConfig struct {
	Id        int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	Key       string    `json:"key" gorm:"column:key;not null;uniqueIndex:uniq_system_config_key"`
	Value     string    `json:"value"`
	UpdatedBy string    `json:"updated_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (SystemConfig) TableName() string { return "system_config" }
```

- [ ] **Step 2.13: 校验编译 + vet**

Run:
```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go build ./internal/repo/opsdb/...
go vet ./internal/repo/opsdb/...
```
Expected: 两条都 PASS、无输出。

- [ ] **Step 2.14: Commit**

```bash
git add ops-site/internal/repo/opsdb/*.go
git commit -m "feat(ops-site/0.2): add 12 GORM models for opsdb tables"
```

### Task 3: baseline DDL 文件 + go:embed

**Files:**
- Create: `ops-site/internal/repo/opsdb/migrations/20260602T000000_init_baseline.sql`
- Create: `ops-site/internal/repo/opsdb/migrations_embed.go`
- Create: `ops-site/migrations/README.md`

**Covers AC:** AC-1

- [ ] **Step 3.1: 写 baseline DDL**

`ops-site/internal/repo/opsdb/migrations/20260602T000000_init_baseline.sql`：

```sql
-- ops-site 自有 SQLite baseline (Story 0.2)
-- 12 张主表 + 必需索引；schema_migrations 元表由 Go 代码 bootstrap 创建，不在本文件
-- JSON 字段一律 TEXT (CLAUDE.md Rule 2 跨 DB 兼容)；不使用 JSONB/MySQL JSON

CREATE TABLE IF NOT EXISTS portal_link (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    url TEXT NOT NULL,
    region TEXT,
    icon TEXT,
    category TEXT,
    display_order INTEGER NOT NULL DEFAULT 0,
    enabled BOOLEAN NOT NULL DEFAULT 1,
    open_mode TEXT NOT NULL DEFAULT 'new_tab',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_portal_link_category_order ON portal_link(category, display_order);

CREATE TABLE IF NOT EXISTS degradation_rule (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT 1,
    kind TEXT NOT NULL,
    params TEXT NOT NULL,
    action TEXT NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_degradation_rule_enabled ON degradation_rule(enabled);

CREATE TABLE IF NOT EXISTS probe_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    channel_id INTEGER NOT NULL,
    endpoint TEXT,
    http_status INTEGER,
    err_msg TEXT,
    latency_ms INTEGER,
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

CREATE TABLE IF NOT EXISTS balance_threshold (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    channel_id INTEGER NOT NULL,
    enough_above REAL,
    warn_below REAL,
    low_below REAL,
    unit TEXT NOT NULL DEFAULT 'USD',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uniq_balance_threshold_channel ON balance_threshold(channel_id);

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

```sql
CREATE TABLE IF NOT EXISTS alert_rule (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT 1,
    kind TEXT NOT NULL,
    params TEXT NOT NULL,
    channels TEXT NOT NULL,
    dedup_window_sec INTEGER NOT NULL DEFAULT 900,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_alert_rule_enabled ON alert_rule(enabled);

-- alert_history.dedup_key 故意非 UNIQUE：FR-22 抖动期 900s 去重靠应用层
-- SELECT WHERE dedup_key=? AND ts>now()-window，UNIQUE 会让同 key 永久挡死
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
CREATE INDEX IF NOT EXISTS idx_cron_run_history_job_started ON cron_run_history(job_id, started_at DESC);

CREATE TABLE IF NOT EXISTS audit_log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    ts DATETIME NOT NULL,
    actor TEXT NOT NULL,
    object_type TEXT NOT NULL,
    object_id TEXT,
    action TEXT NOT NULL,
    before_json TEXT,
    after_json TEXT,
    context TEXT,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_audit_log_actor_object_time ON audit_log(actor, object_type, ts DESC);

CREATE TABLE IF NOT EXISTS secret_store (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    value TEXT NOT NULL,
    nonce_hint TEXT,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uniq_secret_store_name ON secret_store(name);

CREATE TABLE IF NOT EXISTS system_config (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    key TEXT NOT NULL,
    value TEXT,
    updated_by TEXT,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uniq_system_config_key ON system_config(key);
```

- [ ] **Step 3.2: 写 migrations_embed.go**

```go
package opsdb

import "embed"

//go:embed migrations/*.sql
var MigrationsFS embed.FS
```

- [ ] **Step 3.3: 顶层索引 README**

`ops-site/migrations/README.md`：

```markdown
# ops-site/migrations/

> 真实迁移文件位于 `ops-site/internal/repo/opsdb/migrations/`，本目录仅作为架构 §Naming Patterns "ops-site/migrations/<UTC-timestamp>_<purpose>.sql" 的可寻迹索引。
>
> 真实位置受 `//go:embed` 边界约束（embed 文件必须在声明所在 Go 包目录或子目录内）。
>
> 添加新迁移：在 `internal/repo/opsdb/migrations/` 下新增 `<UTC-timestamp>_<purpose>.sql`，按文件名升序自动执行；不回滚不修改既有 baseline。
```

- [ ] **Step 3.4: 校验 baseline 单独可读**

Run:
```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
rm -f /tmp/ops-test.db
sqlite3 /tmp/ops-test.db < ops-site/internal/repo/opsdb/migrations/20260602T000000_init_baseline.sql
sqlite3 /tmp/ops-test.db ".tables"
```
Expected: 输出 12 张表名（按字母序）：`alert_history alert_rule audit_log balance_history balance_threshold cron_run_history degradation_rule error_aggregation portal_link probe_history secret_store system_config`。

- [ ] **Step 3.5: 校验 embed 编译**

Run: `cd ops-site && go build ./internal/repo/opsdb/...`
Expected: PASS（embed 不需要 conn / migrate 也能独立编译）。

- [ ] **Step 3.6: Commit**

```bash
git add ops-site/internal/repo/opsdb/migrations/
git add ops-site/internal/repo/opsdb/migrations_embed.go
git add ops-site/migrations/README.md
git commit -m "feat(ops-site/0.2): add 12-table baseline DDL + go:embed"
```

## Phase 2 — opsdb 连接 + Migrate 执行器（含单测）

### Task 4: conn.go — Open(cfg) 打开 SQLite

**Files:**
- Create: `ops-site/internal/repo/opsdb/conn.go`

**Covers AC:** AC-1, AC-4

- [ ] **Step 4.1: 写 conn.go**

```go
package opsdb

import (
	"fmt"
	"path/filepath"

	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Open 打开（或创建）ops-site 自有 SQLite 数据库。
// 不执行任何迁移；调用方需要紧接着调 Migrate(db, MigrationsFS)。
func Open(cfg *config.Config) (*gorm.DB, error) {
	if cfg.DBPath == "" {
		return nil, fmt.Errorf("opsdb: cfg.DBPath is empty")
	}
	dsn := filepath.Clean(cfg.DBPath)
	logLevel := logger.Warn
	if cfg.Mode == "dev" {
		logLevel = logger.Info
	}
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logLevel),
	})
	if err != nil {
		return nil, fmt.Errorf("opsdb: open sqlite at %s: %w", dsn, err)
	}
	return db, nil
}
```

> 假设 `internal/config/Config` 已经有 `DBPath string` 与 `Mode string` 字段（来自 Story 0.1）。如果实际字段名不同（例如 `DatabasePath` / `Env`），按现有结构调整；不要新增字段。

- [ ] **Step 4.2: 校验编译**

Run: `cd ops-site && go build ./internal/repo/opsdb/...`
Expected: PASS。如失败提示 `cfg.DBPath undefined`：先读 `internal/config/config.go` 确认字段名，使用现有名称替换。

- [ ] **Step 4.3: Commit**

```bash
git add ops-site/internal/repo/opsdb/conn.go
git commit -m "feat(ops-site/0.2): opsdb.Open() opens sqlite via glebarez driver"
```

---

### Task 5: migrate.go — schema_migrations 元表 bootstrap + 顺序执行

**Files:**
- Create: `ops-site/internal/repo/opsdb/migrate.go`

**Covers AC:** AC-1, AC-4

- [ ] **Step 5.1: 写 migrate.go**

```go
package opsdb

import (
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
)

// schemaMigration 元表行；列名固定为 schema_migrations。
type schemaMigration struct {
	Id        int64     `gorm:"primaryKey;autoIncrement"`
	Filename  string    `gorm:"uniqueIndex;not null"`
	AppliedAt time.Time `gorm:"not null"`
}

func (schemaMigration) TableName() string { return "schema_migrations" }

// Migrate 顺序执行 fsys 中所有 migrations/*.sql 文件，已 applied 的跳过，
// 整个 batch 在事务内完成。schema_migrations 元表本身由本函数 bootstrap 创建，
// 不放在 baseline.sql 内（避免 baseline 自管理 baseline 的循环依赖）。
//
// 单文件失败 → 事务回滚 + 返回 fmt.Errorf("migration %s failed: %w", file, err)。
func Migrate(db *gorm.DB, fsys fs.FS) (applied int, err error) {
	// 1. bootstrap schema_migrations 元表
	if err := db.Exec(
		`CREATE TABLE IF NOT EXISTS schema_migrations (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			filename TEXT NOT NULL UNIQUE,
			applied_at DATETIME NOT NULL
		)`,
	).Error; err != nil {
		return 0, fmt.Errorf("opsdb: bootstrap schema_migrations: %w", err)
	}

	// 2. 收集 migrations/*.sql 文件名并升序排序
	entries, err := fs.ReadDir(fsys, "migrations")
	if err != nil {
		return 0, fmt.Errorf("opsdb: read migrations dir: %w", err)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)

	// 3. 已 applied 集合
	var rows []schemaMigration
	if err := db.Find(&rows).Error; err != nil {
		return 0, fmt.Errorf("opsdb: load applied migrations: %w", err)
	}
	appliedSet := make(map[string]struct{}, len(rows))
	for _, r := range rows {
		appliedSet[r.Filename] = struct{}{}
	}

	// 4. 在单一事务内执行剩余文件
	err = db.Transaction(func(tx *gorm.DB) error {
		for _, f := range files {
			if _, done := appliedSet[f]; done {
				continue
			}
			content, err := fs.ReadFile(fsys, "migrations/"+f)
			if err != nil {
				return fmt.Errorf("migration %s failed: %w", f, err)
			}
			if err := tx.Exec(string(content)).Error; err != nil {
				return fmt.Errorf("migration %s failed: %w", f, err)
			}
			if err := tx.Create(&schemaMigration{
				Filename:  f,
				AppliedAt: time.Now().UTC(),
			}).Error; err != nil {
				return fmt.Errorf("migration %s failed: %w", f, err)
			}
			applied++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return applied, nil
}
```

- [ ] **Step 5.2: 校验编译**

Run: `cd ops-site && go build ./internal/repo/opsdb/...`
Expected: PASS。

- [ ] **Step 5.3: Commit**

```bash
git add ops-site/internal/repo/opsdb/migrate.go
git commit -m "feat(ops-site/0.2): Migrate executor with schema_migrations bootstrap"
```

---

### Task 6: migrate_test.go — 4 用例 TDD

**Files:**
- Create: `ops-site/internal/repo/opsdb/migrate_test.go`

**Covers AC:** AC-1

- [ ] **Step 6.1: 先写失败的测试 — 4 用例**

```go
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
	// 12 张业务表 + schema_migrations
	var n int64
	if err := db.Raw(
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`,
	).Scan(&n).Error; err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if n != 13 {
		t.Fatalf("expect 13 tables (12 business + schema_migrations), got %d", n)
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
```

- [ ] **Step 6.2: 运行测试，确认通过**

Run: `cd ops-site && go test -race ./internal/repo/opsdb/... -v`
Expected: 4 个 Test 全部 PASS。

> 如失败：先看错误信息。`schemaMigration` 在 migrate.go 是 lower-case 类型，需要保证 test 和 migrate 在同一包（`package opsdb`）才能访问。如果你看到 "undefined: schemaMigration" 说明测试包名错了。

- [ ] **Step 6.3: Commit**

```bash
git add ops-site/internal/repo/opsdb/migrate_test.go
git commit -m "test(ops-site/0.2): 4 cases for Migrate (first/idempotent/rollback/order)"
```

## Phase 3 — schemaassert 包（PG-only dialect）

### Task 7: types.go — 接口与基础类型

**Files:**
- Create: `ops-site/internal/schemaassert/types.go`

**Covers AC:** AC-2

- [ ] **Step 7.1: 写 types.go**

```go
// Package schemaassert 在 ops-site 启动期对主站 PostgreSQL 被复用表做 schema 漂移断言。
//
// Dialect 范围：PostgreSQL only（reflect 类型映射、information_schema SQL、diff 算法均按 PG 行为编写）。
// MySQL / SQLite 主站不在本包范围。
package schemaassert

import "context"

// Diff 表示一处 schema 漂移。
type Diff struct {
	Table    string // channels / tokens / users / logs
	Kind     string // column_type | primary_key | unique_index
	Field    string
	Expected string
	Actual   string
}

// ColumnInfo 是 information_schema.columns 一行的归一化表示，由 SqlExecutor 提供。
type ColumnInfo struct {
	Name       string
	DataType   string
	IsPK       bool
	IsUnique   bool
	IsNullable bool
}

// SqlExecutor 是 schemaassert 对外部 SQL 通道的抽象。
// 本 story 由 MockExecutor 满足；Story 0.3 的 sqlexecclient 实现该接口完成端到端联调。
type SqlExecutor interface {
	QueryInformationSchema(ctx context.Context, table string) ([]ColumnInfo, error)
}

// ColumnSpec 描述期望的一列。
type ColumnSpec struct {
	Name    string // SQL 列名（snake_case，由 NamingStrategy 归一化）
	SQLType string // 归一化后的 PG data_type（bigint / text / character varying / boolean / ...）
}

// TableSpec 描述期望的一张表。
type TableSpec struct {
	TableName string
	Columns   []ColumnSpec
	PKFields  []string   // SQL 列名（snake_case）
	Uniques   [][]string // 一张表可能多个 unique 索引；每个由若干列名组成
}
```

- [ ] **Step 7.2: 校验编译**

Run: `cd ops-site && go build ./internal/schemaassert/...`
Expected: PASS。

- [ ] **Step 7.3: Commit**

```bash
git add ops-site/internal/schemaassert/types.go
git commit -m "feat(ops-site/0.2): schemaassert types (TableSpec/Diff/SqlExecutor)"
```

---

### Task 8: reflect.go — Go model → PG TableSpec

**Files:**
- Create: `ops-site/internal/schemaassert/reflect.go`

**Covers AC:** AC-2

- [ ] **Step 8.1: 写 reflect.go**

```go
package schemaassert

import (
	"reflect"
	"sort"
	"strings"
	"time"

	gormschema "gorm.io/gorm/schema"
)

// ns 全局 NamingStrategy 实例；CamelCase → snake_case 列名归一化复用 GORM 自身实现，
// 避免自己写 HTTPCode → http_code 边界 case 与主站行为不一致。
var ns = gormschema.NamingStrategy{}

// SpecFromGormModel 把主站 GORM model 类型反射成 PG dialect 的 TableSpec。
// 参数 model 必须是 struct 实例（如 model.Channel{}），不接受指针。
//
// PG 类型映射规则（基于 new-api-dev-pg 实测，统一 GORM PG 默认建表行为）：
//   - int / int8 / int16 / int32 / int64 / uint8 / uint16 / uint32 / uint64 → bigint
//   - string  (无 type tag)                                                  → text
//   - string  (gorm:"type:varchar(N)")                                       → character varying
//   - bool                                                                   → boolean
//   - float32                                                                → real
//   - float64                                                                → double precision
//   - time.Time / *time.Time                                                 → timestamp without time zone
//   - []byte  / []uint8                                                      → bytea
//
// 不映射 integer（PG 4 字节）— 主站 4 表内不出现该类型。
func SpecFromGormModel(model interface{}) TableSpec {
	rt := reflect.TypeOf(model)
	if rt.Kind() == reflect.Ptr {
		rt = rt.Elem()
	}

	tableName := callTableName(model)
	if tableName == "" {
		tableName = ns.TableName(rt.Name())
	}

	spec := TableSpec{TableName: tableName}
	uniqueGroups := map[string][]string{} // index name → cols

	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := parseGormTag(f.Tag.Get("gorm"))

		// 跳过明确忽略的字段（gorm:"-" 或 gorm:"->"）
		if tag.ignore || tag.readOnly {
			continue
		}

		colName := tag.column
		if colName == "" {
			colName = ns.ColumnName(tableName, f.Name)
		}

		sqlType := mapGoTypeToPG(f.Type, tag)
		spec.Columns = append(spec.Columns, ColumnSpec{Name: colName, SQLType: sqlType})

		if tag.primaryKey {
			spec.PKFields = append(spec.PKFields, colName)
		}
		for _, idx := range tag.uniqueIndexes {
			uniqueGroups[idx] = append(uniqueGroups[idx], colName)
		}
	}

	// 按 index 名字典序输出 unique 组，保证 reflect 结果稳定可比对
	names := make([]string, 0, len(uniqueGroups))
	for n := range uniqueGroups {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		spec.Uniques = append(spec.Uniques, uniqueGroups[n])
	}
	return spec
}

- [ ] **Step 8.2: 续写 reflect.go — gorm tag 解析与 PG 类型映射**

接续上一段，在同一文件内追加：

```go
type gormTag struct {
	column        string
	primaryKey    bool
	uniqueIndexes []string // unique index 组名
	customType    string   // gorm:"type:varchar(255)" 中的 varchar(255)
	ignore        bool     // gorm:"-"
	readOnly      bool     // gorm:"->"
}

// parseGormTag 解析 gorm:"k1;k2:v2;..." 标签。本函数仅识别本 story 关心的子集。
func parseGormTag(raw string) gormTag {
	var t gormTag
	if raw == "" {
		return t
	}
	for _, part := range strings.Split(raw, ";") {
		p := strings.TrimSpace(part)
		switch {
		case p == "-":
			t.ignore = true
		case p == "->":
			t.readOnly = true
		case p == "primaryKey", p == "primary_key":
			t.primaryKey = true
		case strings.HasPrefix(p, "column:"):
			t.column = strings.TrimPrefix(p, "column:")
		case strings.HasPrefix(p, "type:"):
			t.customType = strings.TrimPrefix(p, "type:")
		case p == "uniqueIndex":
			t.uniqueIndexes = append(t.uniqueIndexes, "")
		case strings.HasPrefix(p, "uniqueIndex:"):
			name := strings.TrimPrefix(p, "uniqueIndex:")
			// uniqueIndex:foo,priority:1 — 取第一段作组名
			if comma := strings.Index(name, ","); comma >= 0 {
				name = name[:comma]
			}
			t.uniqueIndexes = append(t.uniqueIndexes, name)
		}
	}
	return t
}

// mapGoTypeToPG 把 reflect.Type 按 GORM PG dialect 默认行为映射为归一化 PG data_type。
func mapGoTypeToPG(rt reflect.Type, tag gormTag) string {
	// 优先尊重 gorm:"type:..." 显式覆盖
	if tag.customType != "" {
		return normalizePGType(tag.customType)
	}

	// 解引用指针
	if rt.Kind() == reflect.Ptr {
		rt = rt.Elem()
	}

	// time.Time / *time.Time 单独处理
	if rt == reflect.TypeOf(time.Time{}) {
		return "timestamp without time zone"
	}

	switch rt.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "bigint"
	case reflect.Bool:
		return "boolean"
	case reflect.Float32:
		return "real"
	case reflect.Float64:
		return "double precision"
	case reflect.String:
		return "text"
	case reflect.Slice:
		if rt.Elem().Kind() == reflect.Uint8 {
			return "bytea"
		}
		return "text" // JSON 字段一律 TEXT (CLAUDE.md Rule 2)
	case reflect.Struct:
		// 兜底：未识别的 struct 当 text 处理
		return "text"
	}
	return "text"
}

// normalizePGType 把 gorm tag 里写的类型片段归一化成 information_schema.data_type 风格。
func normalizePGType(custom string) string {
	c := strings.ToLower(strings.TrimSpace(custom))
	switch {
	case strings.HasPrefix(c, "varchar"):
		return "character varying"
	case strings.HasPrefix(c, "char("):
		return "character"
	case c == "text":
		return "text"
	case c == "bigint", c == "int8":
		return "bigint"
	case c == "integer", c == "int4", c == "int":
		return "integer"
	case c == "boolean", c == "bool":
		return "boolean"
	case c == "double precision", c == "float8":
		return "double precision"
	case c == "real", c == "float4":
		return "real"
	case c == "bytea":
		return "bytea"
	case strings.HasPrefix(c, "timestamp"):
		return "timestamp without time zone"
	}
	return c
}

// callTableName 反射调 model.TableName() 拿表名；不存在则返回空。
func callTableName(model interface{}) string {
	rv := reflect.ValueOf(model)
	m := rv.MethodByName("TableName")
	if !m.IsValid() {
		return ""
	}
	out := m.Call(nil)
	if len(out) != 1 || out[0].Kind() != reflect.String {
		return ""
	}
	return out[0].String()
}
```

- [ ] **Step 8.3: 校验编译**

Run: `cd ops-site && go build ./internal/schemaassert/...`
Expected: PASS。

- [ ] **Step 8.4: Commit**

```bash
git add ops-site/internal/schemaassert/reflect.go
git commit -m "feat(ops-site/0.2): SpecFromGormModel reflect (PG dialect, NamingStrategy)"
```

### Task 9: assert.go — 三类比对的 diff 算法 + nil-executor skip

**Files:**
- Create: `ops-site/internal/schemaassert/assert.go`

**Covers AC:** AC-2, AC-3

- [ ] **Step 9.1: 写 assert.go**

```go
package schemaassert

import (
	"context"
	"fmt"
)

// Assert 对每个 spec 调 SqlExecutor.QueryInformationSchema 拉取实际列信息，
// 然后做三类比对：column_type / primary_key / unique_index。
//
// nil exec 时（dev 模式 + Story 0.3 未接入）返回 (nil, nil) 让 main.go 走 skipped 路径。
//
// 返回值：
//   - ([]Diff{...}, nil)：成功拿到 information_schema 但有漂移；调用方按 AC-3 fail-fast。
//   - (nil, error)：HTTP / 解码失败；调用方走 [schema-assert-error] 日志前缀。
//   - (nil, nil)：exec==nil（skipped）或全匹配。
func Assert(ctx context.Context, exec SqlExecutor, specs []TableSpec) ([]Diff, error) {
	if exec == nil {
		return nil, nil
	}
	var diffs []Diff
	for _, spec := range specs {
		cols, err := exec.QueryInformationSchema(ctx, spec.TableName)
		if err != nil {
			return nil, fmt.Errorf("schemaassert: query %s: %w", spec.TableName, err)
		}
		actual := make(map[string]ColumnInfo, len(cols))
		for _, c := range cols {
			actual[c.Name] = c
		}

		// 1. column_type 比对
		for _, want := range spec.Columns {
			got, ok := actual[want.Name]
			if !ok {
				diffs = append(diffs, Diff{
					Table: spec.TableName, Kind: "column_type",
					Field: want.Name, Expected: want.SQLType, Actual: "",
				})
				continue
			}
			if got.DataType != want.SQLType {
				diffs = append(diffs, Diff{
					Table: spec.TableName, Kind: "column_type",
					Field: want.Name, Expected: want.SQLType, Actual: got.DataType,
				})
			}
		}

		// 2. primary_key 比对
		for _, pk := range spec.PKFields {
			got, ok := actual[pk]
			if !ok || !got.IsPK {
				diffs = append(diffs, Diff{
					Table: spec.TableName, Kind: "primary_key",
					Field: pk, Expected: "primary_key=true", Actual: "primary_key=false",
				})
			}
		}

		// 3. unique_index 比对：要求每组列里至少有一列 IsUnique==true（PG 多列 unique 索引中
		//    所有成员列都会被 information_schema 标记为属于 unique 约束的一部分）。
		for _, group := range spec.Uniques {
			for _, col := range group {
				got, ok := actual[col]
				if !ok || !got.IsUnique {
					diffs = append(diffs, Diff{
						Table: spec.TableName, Kind: "unique_index",
						Field: col, Expected: "unique=true", Actual: "unique=false",
					})
				}
			}
		}
	}
	return diffs, nil
}
```

- [ ] **Step 9.2: 校验编译**

Run: `cd ops-site && go build ./internal/schemaassert/...`
Expected: PASS。

- [ ] **Step 9.3: Commit**

```bash
git add ops-site/internal/schemaassert/assert.go
git commit -m "feat(ops-site/0.2): Assert diff algorithm (3 kinds, nil-exec skip)"
```

---

### Task 10: print.go — diff 分页打印（实现 AC-3）

**Files:**
- Create: `ops-site/internal/schemaassert/print.go`

**Covers AC:** AC-3

- [ ] **Step 10.1: 写 print.go**

```go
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
```

- [ ] **Step 10.2: 校验编译**

Run: `cd ops-site && go build ./internal/schemaassert/...`
Expected: PASS。

- [ ] **Step 10.3: Commit**

```bash
git add ops-site/internal/schemaassert/print.go
git commit -m "feat(ops-site/0.2): PrintDiffs paginated output (AC-3)"
```

### Task 11: templates.go + mock.go + mainstation_spec.go

**Files:**
- Create: `ops-site/internal/schemaassert/templates.go`
- Create: `ops-site/internal/schemaassert/mock.go`
- Create: `ops-site/internal/schemaassert/mainstation_spec.go`

**Covers AC:** AC-2, AC-5

- [ ] **Step 11.1: 写 templates.go（PG-only information_schema SQL）**

```go
package schemaassert

import (
	"github.com/QuantumNous/new-api/pkg/sqltpl"
)

// TemplateInformationSchemaColumns 是拉取 PG information_schema.columns 的模板。
// 命名 = "schemaassert.information_schema.columns"，DbOp=query，单参数 = 表名。
//
// 注意：本 story 仅起草放在 ops-site 侧；不调主站 controller.CreateSqlTemplate 注册。
// Story 0.3 接入 sqlexecclient 时把本模板搬到主站 SqlTemplate 表。
var TemplateInformationSchemaColumns = sqltpl.Template{
	Name:  "schemaassert.information_schema.columns",
	DbOp:  "query",
	SQL:   `SELECT column_name, data_type, is_nullable, character_maximum_length FROM information_schema.columns WHERE table_name = ? ORDER BY ordinal_position`,
	Params: []sqltpl.ParamSpec{
		{Name: "table_name", Type: "string", Required: true},
	},
}

// TemplateTableConstraints 拉 PG primary_key / unique 约束。
var TemplateTableConstraints = sqltpl.Template{
	Name: "schemaassert.information_schema.constraints",
	DbOp: "query",
	SQL: `SELECT
		tc.constraint_type,
		kcu.column_name
	FROM information_schema.table_constraints tc
	JOIN information_schema.key_column_usage kcu
	  ON tc.constraint_name = kcu.constraint_name AND tc.table_name = kcu.table_name
	WHERE tc.table_name = ?
	  AND tc.constraint_type IN ('PRIMARY KEY', 'UNIQUE')
	ORDER BY tc.constraint_name, kcu.ordinal_position`,
	Params: []sqltpl.ParamSpec{
		{Name: "table_name", Type: "string", Required: true},
	},
}
```

> 假设 `pkg/sqltpl.Template` 拥有字段 `Name string`、`DbOp string`、`SQL string`、`Params []ParamSpec`。如果实际字段名不同（例如 `OperationType` 而非 `DbOp`），按现有定义调整字面量；不要新增字段。

- [ ] **Step 11.2: 校验 templates.go 编译**

Run: `cd ops-site && go build ./internal/schemaassert/...`

Expected: PASS。如失败提示 `unknown field 'DbOp' in struct literal of type sqltpl.Template`：先读 `pkg/sqltpl/types.go` 找到正确字段名，按实际字段调整 templates.go 后再 build。

- [ ] **Step 11.3: 写 mock.go（生产可用，不仅限 _test.go）**

```go
package schemaassert

import "context"

// MockExecutor 是测试或本 story 主流程 (executor==nil 之外的 fallback 备选) 用的桩实现。
// Rows 按表名映射到 ColumnInfo 列表；Err 非空时所有 QueryInformationSchema 调用都返回该错误。
type MockExecutor struct {
	Rows map[string][]ColumnInfo
	Err  error
}

func (m *MockExecutor) QueryInformationSchema(_ context.Context, table string) ([]ColumnInfo, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	return m.Rows[table], nil
}
```

- [ ] **Step 11.4: 写 mainstation_spec.go（4 张主站表反射快照）**

```go
package schemaassert

import (
	"github.com/QuantumNous/new-api/model"
)

// 4 张被 ops-site 复用的主站表的 spec 反射变量。
// Why 单文件聚拢而非 internal/repo/mainstation/：repo 包惯例语义是"持有 DB 连接 + CRUD"，
// 但 mainstation 永远不持 DB（铁律 10：主站读取一律 HTTP 不直连），留空壳目录是反模式。
//
// Story 0.3 的主站 row → DTO 反序列化结构定义另放 internal/upstream/sqlexecclient/dto/。
var (
	ChannelSpec = SpecFromGormModel(model.Channel{})
	TokenSpec   = SpecFromGormModel(model.Token{})
	UserSpec    = SpecFromGormModel(model.User{})
	LogSpec     = SpecFromGormModel(model.Log{})
)

// MainstationSpecs 顺序固定供 main.go 直接使用。
var MainstationSpecs = []TableSpec{ChannelSpec, TokenSpec, UserSpec, LogSpec}
```

- [ ] **Step 11.5: 校验全包编译**

Run: `cd ops-site && go build ./internal/schemaassert/...`
Expected: PASS。

- [ ] **Step 11.6: Commit**

```bash
git add ops-site/internal/schemaassert/templates.go
git add ops-site/internal/schemaassert/mock.go
git add ops-site/internal/schemaassert/mainstation_spec.go
git commit -m "feat(ops-site/0.2): PG SQL templates + MockExecutor + 4 mainstation specs"
```

### Task 12: assert_test.go — 5 mock 用例

**Files:**
- Create: `ops-site/internal/schemaassert/assert_test.go`

**Covers AC:** AC-2, AC-6

> 测试设计原则：先固定一个 channels 的 baseline spec + matching mock 行（用例 1 全匹配），
> 后续用例克隆并扰动一项，期望恰好一条对应 kind 的 diff。

- [ ] **Step 12.1: 写测试**

```go
package schemaassert

import (
	"context"
	"errors"
	"testing"
)

// baselineChannelsSpec 用作"全匹配"基线；和 baselineChannelsRows 一一对应。
func baselineChannelsSpec() TableSpec {
	return TableSpec{
		TableName: "channels",
		Columns: []ColumnSpec{
			{Name: "id", SQLType: "bigint"},
			{Name: "key", SQLType: "text"},
			{Name: "status", SQLType: "bigint"},
			{Name: "type", SQLType: "bigint"},
		},
		PKFields: []string{"id"},
		Uniques:  nil,
	}
}

func baselineChannelsRows() map[string][]ColumnInfo {
	return map[string][]ColumnInfo{
		"channels": {
			{Name: "id", DataType: "bigint", IsPK: true},
			{Name: "key", DataType: "text"},
			{Name: "status", DataType: "bigint"},
			{Name: "type", DataType: "bigint"},
		},
	}
}

// 用例 1：全匹配 → 0 diff。
func TestAssert_AllMatch_ZeroDiff(t *testing.T) {
	exec := &MockExecutor{Rows: baselineChannelsRows()}
	diffs, err := Assert(context.Background(), exec, []TableSpec{baselineChannelsSpec()})
	if err != nil {
		t.Fatalf("Assert: %v", err)
	}
	if len(diffs) != 0 {
		t.Fatalf("expect 0 diff, got %d: %+v", len(diffs), diffs)
	}
}

// 用例 2：字段类型不匹配 → 1 条 column_type diff。
func TestAssert_ColumnTypeMismatch(t *testing.T) {
	rows := baselineChannelsRows()
	rows["channels"][0].DataType = "text" // id: bigint → text
	exec := &MockExecutor{Rows: rows}
	diffs, err := Assert(context.Background(), exec, []TableSpec{baselineChannelsSpec()})
	if err != nil {
		t.Fatalf("Assert: %v", err)
	}
	if len(diffs) != 1 {
		t.Fatalf("expect 1 diff, got %d: %+v", len(diffs), diffs)
	}
	d := diffs[0]
	if d.Kind != "column_type" || d.Field != "id" || d.Expected != "bigint" || d.Actual != "text" {
		t.Fatalf("unexpected diff: %+v", d)
	}
}

// 用例 3：主键缺失 → 1 条 primary_key diff。
func TestAssert_PrimaryKeyMissing(t *testing.T) {
	rows := baselineChannelsRows()
	rows["channels"][0].IsPK = false
	exec := &MockExecutor{Rows: rows}
	diffs, err := Assert(context.Background(), exec, []TableSpec{baselineChannelsSpec()})
	if err != nil {
		t.Fatalf("Assert: %v", err)
	}
	if len(diffs) != 1 {
		t.Fatalf("expect 1 diff, got %d: %+v", len(diffs), diffs)
	}
	if diffs[0].Kind != "primary_key" || diffs[0].Field != "id" {
		t.Fatalf("unexpected diff: %+v", diffs[0])
	}
}

// 用例 4：唯一索引缺失 → 1 条 unique_index diff（用 tokens.key 模拟）。
func TestAssert_UniqueIndexMissing(t *testing.T) {
	spec := TableSpec{
		TableName: "tokens",
		Columns: []ColumnSpec{
			{Name: "id", SQLType: "bigint"},
			{Name: "key", SQLType: "character varying"},
		},
		PKFields: []string{"id"},
		Uniques:  [][]string{{"key"}},
	}
	rows := map[string][]ColumnInfo{
		"tokens": {
			{Name: "id", DataType: "bigint", IsPK: true},
			{Name: "key", DataType: "character varying", IsUnique: false}, // 故意缺失
		},
	}
	exec := &MockExecutor{Rows: rows}
	diffs, err := Assert(context.Background(), exec, []TableSpec{spec})
	if err != nil {
		t.Fatalf("Assert: %v", err)
	}
	if len(diffs) != 1 {
		t.Fatalf("expect 1 diff, got %d: %+v", len(diffs), diffs)
	}
	if diffs[0].Kind != "unique_index" || diffs[0].Field != "key" {
		t.Fatalf("unexpected diff: %+v", diffs[0])
	}
}

// 用例 5：exec 错误透传 → Assert 返回 error，diffs 为空。
func TestAssert_ExecutorError_PropagatesAsError(t *testing.T) {
	exec := &MockExecutor{Err: errors.New("upstream-down")}
	diffs, err := Assert(context.Background(), exec, []TableSpec{baselineChannelsSpec()})
	if err == nil {
		t.Fatalf("expect error, got nil; diffs=%+v", diffs)
	}
	if len(diffs) != 0 {
		t.Fatalf("expect empty diffs on error, got %+v", diffs)
	}
}

// 用例 6：nil executor → (nil, nil)（Story 0.3 未接入时的 dev 模式 skip 路径）。
func TestAssert_NilExecutor_ReturnsNilNil(t *testing.T) {
	diffs, err := Assert(context.Background(), nil, []TableSpec{baselineChannelsSpec()})
	if err != nil {
		t.Fatalf("expect nil err, got %v", err)
	}
	if diffs != nil {
		t.Fatalf("expect nil diffs, got %+v", diffs)
	}
}
```

- [ ] **Step 12.2: 运行测试**

Run: `cd ops-site && go test -race ./internal/schemaassert/... -run TestAssert -v`
Expected: 6 个 Test 全部 PASS。

- [ ] **Step 12.3: Commit**

```bash
git add ops-site/internal/schemaassert/assert_test.go
git commit -m "test(ops-site/0.2): assert.go 6 mock cases (match/types/PK/Unique/err/nil)"
```

### Task 13: print_test.go — PrintDiffs 三分支

**Files:**
- Create: `ops-site/internal/schemaassert/print_test.go`

**Covers AC:** AC-3, AC-6

- [ ] **Step 13.1: 写测试**

```go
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
```

- [ ] **Step 13.2: 运行测试**

Run: `cd ops-site && go test -race ./internal/schemaassert/... -run TestPrintDiffs -v`
Expected: 4 个 Test 全部 PASS。

- [ ] **Step 13.3: Commit**

```bash
git add ops-site/internal/schemaassert/print_test.go
git commit -m "test(ops-site/0.2): PrintDiffs 4 cases (empty/boundary/overflow/env)"
```

### Task 14: reflect_test.go — golden file 防 model 字段静默漂移

**Files:**
- Create: `ops-site/internal/schemaassert/reflect_test.go`
- Create: `ops-site/internal/schemaassert/testdata/spec_channels.json`
- Create: `ops-site/internal/schemaassert/testdata/spec_tokens.json`
- Create: `ops-site/internal/schemaassert/testdata/spec_users.json`
- Create: `ops-site/internal/schemaassert/testdata/spec_logs.json`

**Covers AC:** AC-2, AC-6

> 实施顺序：先写测试**不带 golden 文件**让它失败 → 用 `-update` flag 生成 golden → 再次跑应该全过。
> golden 校验目的：主站 `model.Channel` 字段一旦增减 / 改类型，本测试就 fail，逼 dev 把 spec 偏移摆到台面上。

- [ ] **Step 14.1: 写 reflect_test.go**

```go
package schemaassert

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/model"
)

var updateGolden = flag.Bool("update", false, "regenerate testdata/spec_*.json golden files")

func TestSpecFromGormModel_Golden(t *testing.T) {
	cases := []struct {
		name   string
		model  interface{}
		golden string
	}{
		{"channels", model.Channel{}, "spec_channels.json"},
		{"tokens", model.Token{}, "spec_tokens.json"},
		{"users", model.User{}, "spec_users.json"},
		{"logs", model.Log{}, "spec_logs.json"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := SpecFromGormModel(c.model)
			gotJSON, err := json.MarshalIndent(got, "", "  ")
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			path := filepath.Join("testdata", c.golden)
			if *updateGolden {
				if err := os.WriteFile(path, gotJSON, 0o644); err != nil {
					t.Fatalf("write golden: %v", err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read golden %s: %v (run with -update to generate)", path, err)
			}
			if string(want) != string(gotJSON) {
				t.Fatalf(
					"spec drift for %s — main station model changed.\n"+
						"want (golden):\n%s\n\ngot (current reflect):\n%s\n\n"+
						"if intentional, regenerate with: go test ./internal/schemaassert/ -update",
					c.name, string(want), string(gotJSON),
				)
			}
		})
	}
}
```

- [ ] **Step 14.2: 首次运行生成 golden**

Run:
```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go test ./internal/schemaassert/ -run TestSpecFromGormModel_Golden -update -v
```
Expected: 4 个子测试全部 PASS（更新模式会写出 testdata/*.json，不做比较）。

- [ ] **Step 14.3: 检查生成的 golden 文件合理**

Run:
```bash
ls -la ops-site/internal/schemaassert/testdata/
cat ops-site/internal/schemaassert/testdata/spec_channels.json | head -20
```
Expected: 4 个 json 文件存在；`spec_channels.json` 顶层有 `TableName: "channels"`、`Columns` 内能看到 id 列 `SQLType: "bigint"`。

> **如果你看到 id 的 SQLType 不是 bigint**：说明反射映射有 bug。回看 Task 8.2 的 `mapGoTypeToPG`，确认 Go `int` / `int64` 都进入"整型 → bigint"分支。修复后用 `-update` 重新生成 golden。

- [ ] **Step 14.4: 不带 -update 再跑一次确认无漂移**

Run:
```bash
cd ops-site && go test -race ./internal/schemaassert/ -run TestSpecFromGormModel_Golden -v
```
Expected: 4 个子测试全部 PASS。

- [ ] **Step 14.5: 跑全包测试，确认 7+ 用例全绿**

Run:
```bash
cd ops-site && go test -race ./internal/schemaassert/... -v
```
Expected: 至少 7 个 Test（5 mock + nil-exec + reflect golden + PrintDiffs 4 分支 = 11 个）全部 PASS。

- [ ] **Step 14.6: Commit**

```bash
git add ops-site/internal/schemaassert/reflect_test.go
git add ops-site/internal/schemaassert/testdata/
git commit -m "test(ops-site/0.2): reflect golden files for 4 mainstation tables"
```

## Phase 4 — main.go wire + 静态扫描脚本

### Task 15: 修改 main.go — 启动顺序 + 4 行日志 + prod 兜底

**Files:**
- Modify: `ops-site/cmd/ops-site/main.go`

**Covers AC:** AC-1, AC-3, AC-4

> 当前 main.go 内容：
> ```go
> func main() {
>     cfg, err := config.Load()
>     ...
>     router := server.NewRouter(cfg)
>     addr := fmt.Sprintf(":%d", cfg.Port)
>     fmt.Printf("ops-site listening on %s\n", addr)
>     if err := router.Run(addr); err != nil { ... }
> }
> ```

- [ ] **Step 15.1: 用下面的内容整体替换 main.go**

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/schemaassert"
	"github.com/QuantumNous/new-api/ops-site/internal/server"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("[ops-site] failed to load config: %v", err)
	}
	log.Printf("[ops-site] config loaded (mode=%s, port=%d)", cfg.Mode, cfg.Port)

	// 1. 自有 SQLite 打开 + 顺序执行 baseline 迁移
	db, err := opsdb.Open(cfg)
	if err != nil {
		log.Fatalf("[ops-site] opsdb open failed: %v", err)
	}
	applied, err := opsdb.Migrate(db, opsdb.MigrationsFS)
	if err != nil {
		log.Fatalf("[ops-site] opsdb migrate failed: %v", err)
	}
	log.Printf("[ops-site] opsdb opened (path=%s, applied=%d)", cfg.DBPath, applied)

	// 2. schemaassert：dev 模式允许 skip，prod 模式硬约束 executor 必须就绪
	// TODO(Story 0.3): wire sqlexecclient as schemaassert.SqlExecutor
	var executor schemaassert.SqlExecutor // = nil for now
	if cfg.Mode == "prod" && executor == nil {
		log.Fatalf("[schema-assert-error] sql_executor must be wired in prod mode (story 0.3 not yet integrated)")
	}
	diffs, err := schemaassert.Assert(context.Background(), executor, schemaassert.MainstationSpecs)
	switch {
	case err != nil:
		log.Printf("[schema-assert-error] %v", err)
		os.Exit(1)
	case executor == nil:
		log.Printf("[schema-assert] skipped: sql_executor not yet available (story 0.3)")
	case len(diffs) == 0:
		log.Printf("[schema-assert] 0 drifts")
	default:
		// 分页打印 + 退出（AC-3）
		if _, perr := schemaassert.PrintDiffs(diffs, 0); perr != nil {
			log.Printf("[schema-assert-error] print diffs: %v", perr)
		}
		log.Printf("[schema-assert] %d drifts (fail-fast)", len(diffs))
		os.Exit(1)
	}

	// 3. router 装配
	router := server.NewRouter(cfg)
	log.Printf("[ops-site] router ready")

	// 4. 监听
	addr := fmt.Sprintf(":%d", cfg.Port)
	log.Printf("[ops-site] listening on %s", addr)
	if err := router.Run(addr); err != nil {
		log.Fatalf("[ops-site] failed to start server: %v", err)
	}
}
```

> **如果 cfg 字段名不一致**：本 plan 假设 `cfg.Mode`、`cfg.Port`、`cfg.DBPath` 都是 `internal/config/Config` 的字段（来自 Story 0.1）。如果实际名称是 `cfg.Env` / `cfg.DatabasePath` 等，请按现有 config.go 改本文件，不要新增字段。

- [ ] **Step 15.2: 校验编译 + 全 ops-site 测试**

Run:
```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go build ./...
go test -race ./internal/...
```
Expected: build PASS；所有现有测试 PASS。

- [ ] **Step 15.3: 手动校验 dev 启动路径**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
[ -f .env ] || cp .env.example .env
rm -f ./data/ops-site.db
go run ./cmd/ops-site &
SERVER_PID=$!
sleep 2
curl -s http://localhost:3001/health
sqlite3 ./data/ops-site.db ".tables"
kill $SERVER_PID 2>/dev/null
```

Expected:
- 启动日志按顺序出现：`config loaded` → `opsdb opened (..., applied=1)` → `[schema-assert] skipped: ...` → `router ready` → `listening on :3001`
- `/health` 返回 200 + JSON
- `.tables` 输出 12 张表 + `schema_migrations`（共 13 张）

- [ ] **Step 15.4: 手动校验 prod 兜底**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
OPS_SITE_MODE=prod go run ./cmd/ops-site
echo "exit code: $?"
```

Expected:
- 进程立即非 0 退出
- stderr/stdout 含 `[schema-assert-error] sql_executor must be wired in prod mode (story 0.3 not yet integrated)`

> 如果你的 `config.Load()` 在 prod 模式下还会做其他强制检查（例如 `OPS_SITE_MAIN_STATION_URL` 必填）导致进程在 schemaassert 之前就已经 fail-fast，那是 Story 0.1 的行为；此处只验证 schemaassert 的兜底分支会被触发就够了，必要时临时通过 env 喂入合法值绕开 config.Load 的前置门。

- [ ] **Step 15.5: Commit**

```bash
git add ops-site/cmd/ops-site/main.go
git commit -m "feat(ops-site/0.2): wire opsdb + schemaassert in main with prod fail-fast"
```

### Task 16: 静态扫描脚本（铁律 7 — 禁 AutoMigrate）

**Files:**
- Create: `ops-site/scripts/check_no_automigrate.sh`
- Modify: `ops-site/scripts/build.sh`

**Covers AC:** AC-1

- [ ] **Step 16.1: 写 check_no_automigrate.sh**

```bash
#!/usr/bin/env bash
# 铁律 7：ops-site 生产路径禁止 GORM AutoMigrate。
# 命中即非 0 退出（被 build.sh / CI 用作前置检查）。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# 仅扫 ops-site/cmd 与 ops-site/internal；scripts/ docs/ web/ 不入扫描范围。
HITS="$(grep -rEn 'AutoMigrate\(' \
  --include='*.go' \
  "$ROOT/cmd" "$ROOT/internal" || true)"

if [ -n "$HITS" ]; then
  echo "[check_no_automigrate] FORBIDDEN AutoMigrate call(s):" >&2
  echo "$HITS" >&2
  exit 1
fi

echo "[check_no_automigrate] OK: no AutoMigrate in ops-site/{cmd,internal}"
```

- [ ] **Step 16.2: 加可执行权限并自检（应通过）**

Run:
```bash
chmod +x /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site/scripts/check_no_automigrate.sh
bash /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site/scripts/check_no_automigrate.sh
echo "exit=$?"
```
Expected: 输出 `OK: no AutoMigrate in ops-site/{cmd,internal}` 且 `exit=0`。

- [ ] **Step 16.3: 反向验证（临时插入 AutoMigrate 应被命中）**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
echo 'package opsdb
func _violatingExample() { var db *struct{ AutoMigrate func() }; db.AutoMigrate() }' > /tmp/_violating.go
cp /tmp/_violating.go internal/repo/opsdb/_violating.go
bash scripts/check_no_automigrate.sh; echo "exit=$?"
rm internal/repo/opsdb/_violating.go
```
Expected: 第一次运行非 0 退出 + stderr 列出命中行；删除后再跑应回到 exit=0。

- [ ] **Step 16.4: 在 build.sh 顶端追加调用**

读现有 `ops-site/scripts/build.sh`，在 `set -e` 之后、第一条业务逻辑之前追加：

```bash
# 铁律 7 静态扫描：禁 AutoMigrate
bash "$(dirname "$0")/check_no_automigrate.sh"
```

> 如果 build.sh 不存在 / 不写 set -e，先把追加的行放在脚本第一条 cd 命令之后即可。

- [ ] **Step 16.5: 校验 build.sh 全流程仍可跑**

Run: `cd ops-site && bash scripts/build.sh`
Expected: 成功 build；前置 check 输出 `OK: no AutoMigrate ...`。

> 如果 build.sh 试图编译前端（bun run build），但你当前没装好 bun，可以临时仅跑 `bash scripts/check_no_automigrate.sh && go build ./...` 验证 Go 部分。

- [ ] **Step 16.6: Commit**

```bash
git add ops-site/scripts/check_no_automigrate.sh
git add ops-site/scripts/build.sh
git commit -m "feat(ops-site/0.2): static scan script blocks AutoMigrate (rule 7)"
```

## Phase 5 — 文档同步与 README 增量

### Task 17: 修订 ops-site/CLAUDE.md 项目骨架速查

**Files:**
- Modify: `ops-site/CLAUDE.md`

**Covers AC:** （非 AC，spec Task 6.2 要求文档同步修订）

- [ ] **Step 17.1: 用 Edit 把 mainstation 描述改成"由 sqlexecclient 处理"**

打开 `ops-site/CLAUDE.md`，找到「项目骨架速查」节中的这一行：

```
│   ├── repo/{opsdb,mainstation}/   # opsdb=自有，mainstation=只读
```

替换为：

```
│   ├── repo/opsdb/                 # 自有 SQLite (12 张表 + migrations + GORM model)
│   │                               # 注：原 repo/mainstation/ 已废弃 — 主站读取走 sqlexecclient HTTP，
│   │                               # spec 反射快照归入 internal/schemaassert/mainstation_spec.go
```

同时找到铁律第 10 条（"不写主站库"）末尾这句：

```
；`repo/mainstation/` 编译期不暴露 `Save/Update/Delete`，只读
```

替换为：

```
；主站只读访问统一走 `internal/upstream/sqlexecclient/`（HTTP），spec 反射快照置于 `internal/schemaassert/mainstation_spec.go`
```

- [ ] **Step 17.2: 校验 grep 不再有 mainstation/ 误导引用**

Run:
```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
grep -nE 'repo/mainstation|mainstation/' CLAUDE.md
```
Expected: 输出仅包含上面 Step 17.1 的注释行（解释为何被废弃），不再有"目录存在"的暗示。

- [ ] **Step 17.3: Commit**

```bash
git add ops-site/CLAUDE.md
git commit -m "docs(ops-site/0.2): drop repo/mainstation skeleton (moved to schemaassert)"
```

---

### Task 18: 修订 architecture.md Complete-Project-Tree 节

**Files:**
- Modify: `docs/bmad/architecture/architecture-ops-site-20260602/architecture.md`

**Covers AC:** （非 AC，spec Task 6.2 要求文档同步修订）

- [ ] **Step 18.1: 定位 Complete-Project-Tree 节**

Run:
```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
grep -nE '^#+ Complete[- ]Project[- ]Tree|repo/mainstation' \
  docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
```
Expected: 找到节标题与所有 mainstation 引用的行号。

- [ ] **Step 18.2: 在节内把 mainstation 树节点改为废弃注释**

把目录树里的：
```
│   ├── repo/
│   │   ├── opsdb/
│   │   └── mainstation/
```
替换为：
```
│   ├── repo/
│   │   └── opsdb/                  # 自有 SQLite (Story 0.2)
```

并在节末尾追加一段说明：

```markdown
> **修订（Story 0.2，2026-06-02）**：原方案在 `internal/repo/mainstation/` 下放主站只读 spec 文件，
> 但 repo 包惯例语义是"持有 DB 连接 + CRUD"，与铁律 10「主站读取一律 HTTP 不直连」语义冲突；
> 留空壳目录（永远不持 DB）是反模式。
>
> 现行做法：spec 反射快照归入 `internal/schemaassert/mainstation_spec.go` 单文件聚拢；
> Story 0.3 接入 sqlexecclient 后，主站 row → DTO 反序列化结构定义另放 `internal/upstream/sqlexecclient/dto/`。
```

- [ ] **Step 18.3: 校验 grep 后所有引用都是修订声明**

Run:
```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
grep -nE 'repo/mainstation|mainstation/' \
  docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
```
Expected: 输出仅含修订声明段或"已废弃"语境的行；目录树本身不再列 `mainstation/`。

- [ ] **Step 18.4: Commit**

```bash
git add docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
git commit -m "docs(arch/0.2): drop repo/mainstation, spec moved to schemaassert"
```

---

### Task 19: ops-site/README.md 追加「自有库与 schema 断言」章节

**Files:**
- Modify: `ops-site/README.md`

**Covers AC:** AC-1, AC-4

- [ ] **Step 19.1: 用 Edit 在现有 dev runbook 之后插入新章节**

在 README 末尾追加：

```markdown
## 自有库与 schema 断言（Story 0.2）

### 启动期 4 行日志

ops-site 启动期会按顺序打 4 行（dev 模式样例）：

```
[ops-site] config loaded (mode=dev, port=3001)
[ops-site] opsdb opened (path=./data/ops-site.db, applied=1)
[ops-site] [schema-assert] skipped: sql_executor not yet available (story 0.3)
[ops-site] router ready
[ops-site] listening on :3001
```

prod 模式下 `executor==nil` 直接 fail-fast（避免 Story 0.3 没接入就上生产）。

### 自有 SQLite 12 张表

`OPS_SITE_DB_PATH`（默认 `./data/ops-site.db`）下 12 张表 + `schema_migrations` 元表。
12 张表清单见 `docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#Data-Architecture`。

### 添加新迁移

在 `internal/repo/opsdb/migrations/` 下新增 `<UTC-timestamp>_<purpose>.sql`，文件名升序自动执行；不回滚不修改既有 baseline。
顶层 `ops-site/migrations/` 仅是索引（go:embed 边界要求真实文件位于声明所在 Go 包目录或子目录内）。

### 主站 schema 漂移触发后的处置

当看到 `[schema-drift] table=... kind=... field=...` 行：

1. 判断是 ops-site 落后还是主站打穿：检查近期主站 PR 是否有 `model/<table>.go` 字段变更或迁移
2. 如主站升级合理 → 走 D7 主站升级灰度流程，ops-site 同步更新 reflect golden（`go test ./internal/schemaassert/ -update`）后重新部署
3. 如疑似主站误改 → 通报主站团队回滚

> 漂移行数过多时 stdout 仅打前 50 条，全量在 `/tmp/ops-site-schema-drift-<UTC>.txt`。
> 阈值可通过 `OPS_SITE_SCHEMA_ASSERT_DIFF_PAGE_SIZE` env 调整。
```

- [ ] **Step 19.2: 校验 README**

Run:
```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
grep -cE '自有库|schema 断言|migrations|schema-drift' ops-site/README.md
```
Expected: 输出 ≥ 4。

- [ ] **Step 19.3: Commit**

```bash
git add ops-site/README.md
git commit -m "docs(ops-site/0.2): runbook for opsdb + schema-assert"
```

## Phase 6 — 端到端验收

### Task 20: 端到端验收 + sprint-status 标注

**Files:**
- Modify: `docs/bmad/sprint-status.yaml`（如存在 Story 0.2 状态字段）

**Covers AC:** AC-1, AC-2, AC-3, AC-4, AC-5, AC-6

- [ ] **Step 20.1: 干净环境跑全套测试**

Run:
```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go vet ./...
go test -race -count=1 ./internal/...
```
Expected:
- vet 全绿无输出
- 所有 test 用例 PASS；至少包含：
  - `TestMigrate_FirstRun_AppliesAllBaseline` / `_SecondRun_NoDuplicate` / `_BadSQL_RollsBackTransaction` / `_AscendingOrder`
  - `TestAssert_AllMatch_ZeroDiff` / `_ColumnTypeMismatch` / `_PrimaryKeyMissing` / `_UniqueIndexMissing` / `_ExecutorError_PropagatesAsError` / `_NilExecutor_ReturnsNilNil`
  - `TestPrintDiffs_Empty` / `_AtPageBoundary` / `_Overflow_WritesReportFile` / `_EnvOverridesPageSize`
  - `TestSpecFromGormModel_Golden`（4 子用例）

- [ ] **Step 20.2: 干净环境跑一次完整启动**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
rm -f ./data/ops-site.db
go run ./cmd/ops-site &
PID=$!
sleep 3
echo "--- /health ---"
curl -s http://localhost:3001/health
echo
echo "--- tables ---"
sqlite3 ./data/ops-site.db ".tables"
echo "--- schema_migrations ---"
sqlite3 ./data/ops-site.db "SELECT id, filename FROM schema_migrations;"
kill $PID 2>/dev/null; wait $PID 2>/dev/null
```
Expected:
- `/health` 200 + JSON
- `.tables` 含 13 张（12 业务表 + schema_migrations）
- `schema_migrations` 含一行 `20260602T000000_init_baseline.sql`

- [ ] **Step 20.3: 静态扫描兜底**

Run: `bash /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site/scripts/check_no_automigrate.sh`
Expected: `OK: no AutoMigrate ...`

- [ ] **Step 20.4: 标注 Story 0.2 完成状态（如 sprint-status.yaml 跟踪到位）**

Run: `cat /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/docs/bmad/sprint-status.yaml`

如果其中存在类似：
```yaml
- key: 0-2-opsdb-init-and-schema-assert
  status: ready-for-dev
```
则 Edit 改为 `status: done`（或本团队约定的成品态字段值）。

如果文件不跟踪 0-2 字段，跳过此步。

- [ ] **Step 20.5: 总结 commit（仅当 Step 20.4 改动了 sprint-status.yaml）**

```bash
git add docs/bmad/sprint-status.yaml
git commit -m "chore(bmad): mark story 0-2 done"
```

---

## AC 覆盖矩阵

| AC | 描述 | 主要 Task |
|----|------|----------|
| AC-1 | baseline 12 表创建 + 禁 AutoMigrate + 幂等 + fail-fast | Task 2 (model) / Task 3 (DDL+embed) / Task 5-6 (Migrate+test) / Task 16 (静扫) |
| AC-2 | schemaassert 接口 + 反射 + 三类比对 + PG-only + NamingStrategy | Task 7 (types) / Task 8 (reflect) / Task 9 (assert) / Task 11 (templates+mock+spec) / Task 12 (mock 用例) / Task 14 (golden) |
| AC-3 | fail-fast 退出 + diff 行格式 + 分页 + error 前缀区分 | Task 10 (PrintDiffs) / Task 13 (分页测试) / Task 15 (main.go fail-fast 串接) |
| AC-4 | 启动顺序 + 4 行日志 + dev skip / prod fail-fast | Task 15 (main.go) |
| AC-5 | 12 GORM model + TableName + int64 主键 + 时间戳列 | Task 2 |
| AC-6 | schemaassert 单测 mock 全覆盖 | Task 12 / Task 13 / Task 14 (合计 ≥ 11 用例) |

---

## Self-Review

> 写完后跑一次自审清单。

**1. 主站文档接力链**：spec 已存在；plan 引用 `docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md` 作为唯一权威源 ✓

**2. Brainstorming 决议覆盖**：
- (1) PG-only dialect → Task 7 包注释 + Task 8 mapGoTypeToPG 注释 + Task 11 templates 命名空间 ✓
- (2) NamingStrategy 复用 → Task 8 `var ns = gormschema.NamingStrategy{}` ✓
- (3) PG 类型映射表（整型 → bigint）→ Task 8.2 mapGoTypeToPG switch ✓
- (4) prod fail-fast → Task 15 main.go `if cfg.Mode == "prod" && executor == nil { log.Fatalf(...) }` + Step 15.4 验证 ✓
- (5) diff 分页 → Task 10 PrintDiffs + Task 13 测试 + Task 15 串接 ✓
- (6) 砍 mainstation 空壳 → Task 1.1 git rm + Task 11.4 mainstation_spec.go + Task 17 (CLAUDE.md) + Task 18 (architecture.md) ✓
- (7) schema_migrations Go bootstrap → Task 5 migrate.go bootstrap 子句 + 注释 ✓
- (8) dedup_key 故意非 UNIQUE → Task 2.8 注释 + Task 3 baseline DDL 注释 ✓
- (9) 启动日志只 stdout → Task 15 main.go 仅用 `log.Printf`，不写 sqlite ✓
- (10) 测试要求 ≥ 7+4 → Task 6 (4 用例) + Task 12 (6 用例) + Task 13 (4 用例) + Task 14 (4 子用例 golden) = 18 用例 ✓

**3. 占位符扫描**：plan 内无 "TBD" / "TODO（除 main.go 中明确的 Story 0.3 接入 TODO 注释）" / "implement later" / "如适当处理错误"；所有 step 都给出实际代码或确切命令 ✓

**4. 类型一致性**：
- `Migrate(db, MigrationsFS) (int, error)` 在 Task 5、Task 6、Task 15 三处签名一致 ✓
- `Assert(ctx, exec, specs) ([]Diff, error)` 在 Task 9、Task 12、Task 15 一致 ✓
- `PrintDiffs(diffs, pageSize) (string, error)` 在 Task 10、Task 13、Task 15 一致 ✓
- `MainstationSpecs []TableSpec` 在 Task 11、Task 15 一致 ✓
- `gormschema.NamingStrategy` 在 Task 8 用 `gorm.io/gorm/schema` import 别名 `gormschema`，在 Task 8.2 也用 `gormschema.` ✓

**5. 实操风险点**：
- `pkg/sqltpl.Template` 字段名假设：Task 11.1 已注明"如果实际字段名不同按现有定义调整"，并在 Task 11.2 用编译失败作为校验 ✓
- `internal/config/Config` 字段名假设：Task 4.1 与 Task 15.1 都注明"按现有结构调整，不要新增字段" ✓
- gin Mode 当前代码用 `cfg.Mode == "release"`：Task 15 main.go 仍兼容此判断（仅引入 dev / prod 逻辑用于 schemaassert） ✓

Plan 已完整，无未消解占位符。

---

## Execution Handoff

**Plan complete and saved to `docs/superpowers/plans/2026-06-02-story-0-2-opsdb-init-and-schema-assert-plan.md`. Two execution options:**

**1. Subagent-Driven (recommended)** - 每个 task 由独立 subagent 接手，主 agent 在 task 间做规范符合性 + 代码质量两阶段 review，迭代快、context 隔离

**2. Inline Execution** - 在当前会话内逐 task 执行，按 phase checkpoint 让人工 review

**Which approach?**


















