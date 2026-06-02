---
storyKey: 0-2-opsdb-init-and-schema-assert
epic: 0
story: 2
title: ops-site 自有库初始化与主站 schema 断言
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-0.2
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/prd/prd-ops-site-20260602/addendum.md
  - docs/gstack/office-time-design-20260527-092246.md#appendix-a-sqlite-schema-v1-baseline
  - ops-site/CLAUDE.md
  - ops-site/internal/config/config.go
  - ops-site/internal/server/server.go
  - ops-site/cmd/ops-site/main.go
  - model/channel.go
  - model/token.go
  - model/user.go
  - model/log.go
  - model/main.go
  - controller/sql_exec.go
  - pkg/sqltpl/types.go
---

# Story 0.2: ops-site 自有库初始化与主站 schema 断言

Status: ready-for-dev

<!-- Validation 可选；建议进 dev-story 前用 validate-create-story 跑一遍质量检查。 -->

## Story

As a **ops-site 开发者**，
I want 在启动期建好 ops-site **自有 SQLite 库的 12 张主表**（GORM model + `migrations/*.sql` baseline，生产禁开 AutoMigrate）+ 落地 `internal/schemaassert` 包对**主站 4 张被复用表**（channels / tokens / users / logs）做漂移断言（接口 + diff 算法 + mock 单测；端到端联通由 Story 0.3 接入 sqlexecclient 后串联），
so that 后续 cron / audit / alert / portal 都有落库能力，并且**任何主站 schema 变更**进入 ops-site 视野时**先打到启动期 fail-fast、不悄悄打穿运行时**（CC-1 兑现 + W0 PoC K1 通过路径）。

## Acceptance Criteria

> 复刻自 `epics.md#Story-0.2`（2 组 Given/When/Then），并按 W0 PoC K1 与 CLAUDE.md 铁律 7 拆得更细。每条都已映射到下方 Tasks。

1. **AC-1（baseline 迁移建好 12 张主表）**
   - **Given** ops-site 首次启动且自有 SQLite 库不存在（`OPS_SITE_DB_PATH` 指向不存在的文件路径）
   - **When** 启动流程顺序执行 `ops-site/migrations/` 目录下、按文件名升序排列的 `.sql` baseline 迁移
   - **Then** 12 张主表全部创建成功 — `portal_link` / `degradation_rule` / `probe_history` / `error_aggregation` / `balance_threshold` / `balance_history` / `alert_rule` / `alert_history` / `cron_run_history` / `audit_log` / `secret_store` / `system_config`（D1.1 清单与表名严格一致，单数形式）
   - **And** **生产模式禁止开启 GORM `AutoMigrate`**：`OPS_SITE_MODE=prod` 启动路径中不存在任何 `db.AutoMigrate(...)` 调用（dev 模式可放开作为开发期辅助，但默认仍走 `migrations/` baseline，避免 dev/prod 行为漂移）
   - **And** 迁移幂等：第二次启动（库已存在）不重复执行已应用迁移；通过 `schema_migrations` 表（id/filename/applied_at）记录已应用 baseline 文件
   - **And** 任一 baseline 文件执行失败 → 进程 fail-fast 退出（非 0 退出码 + 启动日志输出 `migration <filename> failed: <err>`）

2. **AC-2（schemaassert 接口与 diff 算法落地）**
   - **Given** `internal/schemaassert/` 包已实现（独立顶层目录，与 CLAUDE.md「项目骨架速查」对齐；不放 `internal/upstream/schemaassert`）
   - **When** 调用 `schemaassert.Assert(ctx, executor SqlExecutor, models []TableSpec) ([]Diff, error)`
   - **Then** 函数对 4 张主站被复用表（`channels` / `tokens` / `users` / `logs`）逐张比对 — **字段类型 + 主键 + 唯一索引**三项；4 项类别合计差异为 0 时返回 `len(Diff)==0` 与 `nil` error
   - **And** `SqlExecutor` 是接口（method: `QueryInformationSchema(ctx, table) ([]ColumnInfo, error)`），本 story 提供 `MockExecutor` 与基于 `pkg/sqltpl` 模板的 `Spec`（SQL 模板文本由本 story 起草并放在 `internal/schemaassert/templates.go`）；**真实 sqlexecclient 适配由 Story 0.3 接入**
   - **And** `models []TableSpec` 通过 `import "github.com/QuantumNous/new-api/model"` 反射主站 GORM model 类型（`model.Channel{}` / `model.Token{}` / `model.User{}` / 主站日志 `model.Log{}`）+ 解析 `gorm:"..."` tag 拿到字段类型 / `primaryKey` / `index` / `uniqueIndex`，**不**复用主站 `*gorm.DB` 实例（NFR-4 复用 model 类型 ≠ 复用 DB 连接）
   - **And** **dialect 范围限定为 PostgreSQL only**：本 story 不支持 MySQL / SQLite 主站；reflect 类型映射表与 `information_schema` SQL 模板均按 PG 行为编写。未来若主站扩展到其他 dialect，新增 dialect 适配走独立 story，不在本 story 范围
   - **And** **column 名归一化复用 `gorm.io/gorm/schema.NamingStrategy`**（不自己实现 CamelCase → snake_case 转换）：`reflect.go` 内构造 `schema.NamingStrategy{}` 后调 `.ColumnName(table, fieldName)` 取字段对应的 SQL 列名，避免 `HTTPCode → http_code` 等边界 case 与主站 GORM 行为不一致

3. **AC-3（fail-fast 行为与 diff 输出格式）**
   - **Given** ops-site 启动且 `Assert` 返回的 `[]Diff` 非空
   - **When** 主流程拿到 diff
   - **Then** 进程以非 0 退出码退出，启动日志按行输出 diff 明细，每行格式固定为 `[schema-drift] table=<name> kind=<column_type|primary_key|unique_index> field=<col> expected=<go-type-or-spec> actual=<sql-type-or-empty>`（便于 grep + 监控告警匹配）
   - **And** **diff 输出分页**（避免上千条 diff 把终端 buffer 打满）：超过 `OPS_SITE_SCHEMA_ASSERT_DIFF_PAGE_SIZE`（默认 50，env 可调）→ stdout 仅打前 N 条 + 末尾打 `... and <剩余条数> more, full report at /tmp/ops-site-schema-drift-<UTC-timestamp>.txt`；同时把**全量** diff 行写入该临时报告文件（避免数据丢失）；当 diff 条目数 ≤ 阈值时直接全量打 stdout 不写文件
   - **And** `Assert` 内部任一 SQL 调用错误（HTTP / 解码失败）走 fail-fast 同一通道，但日志前缀改为 `[schema-assert-error]` 以便区分"漂移"与"工具不可用"两类故障

4. **AC-4（启动顺序与 main.go wire）**
   - **Given** `cmd/ops-site/main.go` 已存在且当前只 `LoadConfig + NewRouter + Run`
   - **When** 接入本 story 新增的 opsdb 初始化与 schemaassert
   - **Then** 启动顺序严格为：`config.Load` → `opsdb.Open(cfg)`（建/打开 SQLite + 跑 `migrations/`）→ `schemaassert.Assert(ctx, executor=nil-or-skip, ...)` → `server.NewRouter` → `Run`
   - **And** **dev 模式 fallback**：`OPS_SITE_MODE=dev` 且 `executor == nil`（Story 0.3 sqlexecclient 尚未接入）→ 启动日志打印 `[schema-assert] skipped: sql_executor not yet available (story 0.3)`；**不**走 fail-fast，但 `cron_run_history` / `audit_log` 等业务表必须已经存在才算通过本 story
   - **And** **prod 模式硬约束**：`OPS_SITE_MODE=prod` 且 `executor == nil` → 进程**直接 fail-fast**（非 0 退出码 + 启动日志输出 `[schema-assert-error] sql_executor must be wired in prod mode (story 0.3 not yet integrated)`）。Why: 防止运维在 Story 0.3 落地前误把 ops-site 上 prod，导致 schemaassert 永远 skip 让 CC-1 形同虚设
   - **And** 启动日志按顺序打印 4 行：`opsdb opened (path=<resolved>, applied=<n>)` → `schema-assert: <diff-count> drifts | skipped` → `router ready` → `listening on :<port>`（W0 PoC 期间运维肉眼可见进度）

5. **AC-5（GORM model + repo 契约骨架）**
   - **Given** `ops-site/internal/repo/opsdb/` 目录
   - **When** 检查 12 张表的 model 文件
   - **Then** 12 张表对应 12 个 `<table>.go` 文件，每个文件**至少**包含一个 `type <PascalCaseName> struct{ ... }` 定义 + `func (<T>) TableName() string` 返回严格的 D1.1 单数表名（避免 GORM 默认复数化与 D1.1 冲突）
   - **And** 主键统一为 `Id int64 \`json:"id" gorm:"primaryKey;autoIncrement"\``（与 architecture §Naming Patterns 数据层"主键 BIGINT"对齐；与主站既有 model 的 `int` 主键解耦不冲突）
   - **And** 时间戳列统一为 `created_at DATETIME` / `updated_at DATETIME`（GORM 自动管理；历史类表追加 `hit_at` / `ts` 等业务时间戳）
   - **And** 本 story 仅落 model + `TableName()`；**不**实现任何业务 CRUD 函数（CRUD 函数由各业务 Epic 自己的 story 渐进交付，避免越界）

6. **AC-6（schemaassert 单测覆盖关键路径）**
   - **Given** `internal/schemaassert/schemaassert_test.go`
   - **When** `cd ops-site && go test ./internal/schemaassert/...`
   - **Then** 至少 4 个测试用例：(1) 全匹配 → 0 diff (2) 字段类型不匹配 → 1 diff，kind=`column_type` (3) 主键缺失 → 1 diff，kind=`primary_key` (4) 唯一索引缺失 → 1 diff，kind=`unique_index`
   - **And** 用例通过 `MockExecutor` 注入 `information_schema` 行集合；**不**起真实主站、**不**起真实 PG，CI 内可零依赖跑过

## Tasks / Subtasks

> 每条任务标注覆盖的 AC 编号；完成顺序按列表执行；任一 task 编译失败必须先修再进下一项。

- [ ] **Task 1：12 张表 GORM model + `TableName()`**（AC: 1, 5）
  - [ ] 1.1 在 `ops-site/internal/repo/opsdb/` 下新增 12 个 `<table>.go` 文件（命名严格对应 D1.1 单数表名）：`portal_link.go` / `degradation_rule.go` / `probe_history.go` / `error_aggregation.go` / `balance_threshold.go` / `balance_history.go` / `alert_rule.go` / `alert_history.go` / `cron_run_history.go` / `audit_log.go` / `secret_store.go` / `system_config.go`
  - [ ] 1.2 每个文件定义对应 `type <PascalCase> struct{ ... }`（`PortalLink` / `DegradationRule` / `ProbeHistory` / `ErrorAggregation` / `BalanceThreshold` / `BalanceHistory` / `AlertRule` / `AlertHistory` / `CronRunHistory` / `AuditLog` / `SecretStore` / `SystemConfig`），加一行 `// Why: D1.1 表名严格单数；GORM 默认复数化在此处会与 baseline DDL 冲突` 在 `TableName()` 上方
  - [ ] 1.3 每个 struct 包含通用字段：`Id int64 \`json:"id" gorm:"primaryKey;autoIncrement"\``、`CreatedAt time.Time \`json:"created_at"\``、`UpdatedAt time.Time \`json:"updated_at"\``；历史类 5 表（`probe_history` / `error_aggregation` / `balance_history` / `alert_history` / `cron_run_history`）按 design doc Appendix A 字段约定补 `Ts time.Time \`json:"ts" gorm:"index"\``、`OK bool` 等（具体字段定义见下方 Dev Notes 「12 表字段最小骨架」）
  - [ ] 1.4 每个 struct 实现 `func (<T>) TableName() string { return "<snake_case_singular>" }`，与 baseline DDL 表名一字不差
  - [ ] 1.5 校验：`cd ops-site && go build ./internal/repo/opsdb/...` 通过；`go vet ./internal/repo/opsdb/...` 全绿；本 task **不**实现任何 CRUD（仅 model + TableName）

- [ ] **Task 2：`internal/repo/opsdb/conn.go` — DB 连接 + 迁移执行器**（AC: 1, 4）
  - [ ] 2.1 写 `ops-site/internal/repo/opsdb/conn.go`：导出 `func Open(cfg *config.Config) (*gorm.DB, error)`；driver 用 `github.com/glebarez/sqlite`（Story 0.1 已加入 `go.mod`）；DSN = `cfg.DBPath`；GORM `Logger` 在 dev 模式 `Info`、prod 模式 `Warn`
  - [ ] 2.2 在同包内导出 `func Migrate(db *gorm.DB, fsys fs.FS) (applied int, err error)`：(a) **`schema_migrations` 元表由 Go 代码 bootstrap 创建**（参考主站 `model/main.go` `InitDB` 路径：业务表用 GORM 操作前先确保元数据基础设施就绪），不放进 baseline `*.sql`，避免"baseline 自身管理 baseline"的循环依赖；具体实现：`db.Exec("CREATE TABLE IF NOT EXISTS schema_migrations(id INTEGER PRIMARY KEY AUTOINCREMENT, filename TEXT NOT NULL UNIQUE, applied_at DATETIME NOT NULL)")` (b) 列出 `migrations/*.sql` 按文件名升序排序 (c) 跳过已在 `schema_migrations.filename` 中的文件 (d) 在事务内执行剩余文件并把记录写回 `schema_migrations`
  - [ ] 2.3 `Migrate` 内部**不调用** `db.AutoMigrate(...)`（生产路径完全靠 SQL 文件；dev 模式如需 quick-iter 由各开发者自己临时打开，但代码默认关闭）
  - [ ] 2.4 单文件失败 → 事务回滚 + 返回 `fmt.Errorf("migration %s failed: %w", file, err)`；上层 `main.go` 由此 fail-fast
  - [ ] 2.5 校验：`cd ops-site && go build ./...`；`schema_migrations` 元表创建逻辑的单测在 Task 7 覆盖（首次启动建表 + 二次启动幂等）

- [ ] **Task 3：12 张表 baseline DDL（`migrations/0001_init_baseline.sql`）**（AC: 1）
  - [ ] 3.1 用 UTC 时间戳前缀创建 baseline 文件：`ops-site/migrations/20260602T000000_init_baseline.sql`（命名遵守 architecture §Naming Patterns DDL 迁移规则）
  - [ ] 3.2 文件内容：12 个 `CREATE TABLE IF NOT EXISTS` 语句 + 必需的 `CREATE INDEX` / `CREATE UNIQUE INDEX`；表名与字段对照下方 Dev Notes 「12 表字段最小骨架」（`portal_link` 在 design doc Appendix A 已有原型，按本 story 字段加 `category` / `display_order` / `enabled` / `created_at` / `updated_at` 收齐；其余 11 张以本 story Dev Notes 为权威源）
  - [ ] 3.3 SQLite 与字段类型选择：`INTEGER` / `TEXT` / `REAL` / `BOOLEAN`（SQLite native）/ `DATETIME`（SQLite 把 DATETIME 视作 TEXT，但 GORM 兼容）；JSON 字段用 `TEXT`（与主站 CLAUDE.md Rule 2 跨 DB 兼容路径一致 — 即便后续要 mirror 到主站 PG/MySQL 也不会因 JSONB 翻车）
  - [ ] 3.4 索引：每张历史类表对 `ts` / `hit_at` 字段建 `idx_<table>_ts DESC`；`alert_history` 加 `idx_alert_history_dedup_key`（FR-22 抖动期去重）；`audit_log` 加 `idx_audit_log_actor_object_time`（FR-21 三维过滤）；`secret_store(name)` 加 `UNIQUE`
  - [ ] 3.5 校验：本 task 单独可读 — `sqlite3 /tmp/ops-test.db < ops-site/migrations/20260602T000000_init_baseline.sql && sqlite3 /tmp/ops-test.db ".tables"` 输出 12 张表 + `schema_migrations`；`go run ./cmd/ops-site` 启动后 `sqlite3 ./data/ops.db ".schema portal_link"` 看到完整 DDL
  - [ ] 3.6 通过 `//go:embed` 把迁移文件嵌入二进制，运行时不依赖磁盘上 `migrations/` 目录。**正确姿势**：在 `ops-site/internal/repo/opsdb/` 下新增 `migrations/` 子目录，把 `.sql` 文件放入；在同包 `migrations_embed.go` 声明 `//go:embed migrations/*.sql\nvar MigrationsFS embed.FS`，`Migrate` 直接从 `MigrationsFS` 读取（无需跨包 / 跨目录 embed）。同时在 `ops-site/migrations/` 顶层留 README 一行说明"真实文件位于 `internal/repo/opsdb/migrations/`，此处保留以满足架构 §Naming Patterns 的"目录可见性"要求；后续如有 Story 7 月初归档脚本需独立读取，可以从该 README 索引到真实位置"
  - [ ] 3.7 校验：`cd ops-site && go build ./...` 通过；`grep -rE 'AutoMigrate' ./` 仅出现在 `ops-site/CLAUDE.md` 与 story 文档中，不在任何 `.go` 文件里（铁律 7 静态扫描）

- [ ] **Task 4：schemaassert 接口与 diff 算法**（AC: 2, 3, 6）
  - [ ] 4.1 在 `ops-site/internal/schemaassert/` 下新建 5 个文件：`types.go`（`TableSpec` / `ColumnSpec` / `Diff` / `SqlExecutor` 接口）、`reflect.go`（从主站 GORM model 反射出 `TableSpec`）、`templates.go`（拉 `information_schema` 的 `pkg/sqltpl.Template` 定义）、`assert.go`（核心 `Assert` 函数 + diff 算法）、`mock.go`（仅在 `_test.go` 之外也可用的 `MockExecutor`，便于本 story 联通到 main）
  - [ ] 4.2 `types.go` 定义：
    ```go
    type Diff struct {
        Table    string // channels / tokens / users / logs
        Kind     string // column_type | primary_key | unique_index
        Field    string
        Expected string
        Actual   string
    }
    type ColumnInfo struct {
        Name       string
        DataType   string
        IsPK       bool
        IsUnique   bool
        IsNullable bool
    }
    type SqlExecutor interface {
        QueryInformationSchema(ctx context.Context, table string) ([]ColumnInfo, error)
    }
    type TableSpec struct {
        TableName string
        Columns   []ColumnSpec
        PKFields  []string
        Uniques   [][]string // 一个表可能多个 unique 索引，每个由若干列组成
    }
    ```
    > Why: SqlExecutor 是接口而非具体类型，本 story 用 `MockExecutor` 走通，Story 0.3 sqlexecclient 实现该接口完成端到端联调，避免相互阻塞
  - [ ] 4.3 `reflect.go` 写 `func SpecFromGormModel(model interface{}) TableSpec`：**列名归一化复用 `gorm.io/gorm/schema`** — 在包级初始化一个 `var ns = schema.NamingStrategy{}`，每个 struct field 调用 `ns.ColumnName(tableName, fieldName)` 得到 SQL 列名（自动处理 `HTTPCode → http_code` 等边界 case）；`gorm:"column:xxx"` tag 优先于 NamingStrategy。Go → **PG dialect** 类型映射表（**模拟 GORM PG dialect 默认建表行为**，不是简单的 Go 原生类型对应；本 story 不支持其他 dialect）：
    ```
    int / int8 / int16 / int32 / int64 / uint8 / uint16 / uint32 / uint64  → bigint
    string  (无 type tag)                                                   → text
    string  (gorm:"type:varchar(N)")                                        → character varying
    bool                                                                    → boolean
    float32                                                                 → real
    float64                                                                 → double precision
    time.Time / *time.Time                                                  → timestamp without time zone
    []byte / []uint8                                                        → bytea
    ```
    > Why-bigint：实测 `new-api-dev-pg` 容器内 `channels.id` / `tokens.id` / `users.id` / `logs.id` 全部是 `bigint`（GORM 在 PG 下把 Go `int` / `int64` / `uint` 都建成 `bigint`），所以 reflect 不区分整型宽度，统一映射 `bigint`。`integer`（PG 4 字节）在主站 4 表里**不出现**，本 story 暂不映射；未来若需要 `serial` / `integer` 映射，走新增 dialect rule story。
    > 实施验证：`reflect_test.go` 中加一组"主站 4 表反射 → spec golden file"用例，把当前实测的 PG 列类型快照固化下来，避免 `model.Channel` 字段后续被修改导致 spec 静默漂移
  - [ ] 4.4 `assert.go` 写 `func Assert(ctx context.Context, exec SqlExecutor, specs []TableSpec) ([]Diff, error)`：(1) 对每个 `spec` 调 `exec.QueryInformationSchema(ctx, spec.TableName)` (2) 构造 `actual map[colName]ColumnInfo` (3) 三类比对 — 字段类型（`spec.Columns[i].SQLType` vs `actual[col].DataType`）/ 主键（`spec.PKFields` 对应列的 `actual[col].IsPK == true`）/ 唯一索引（`spec.Uniques` 中每组列均有 `actual[col].IsUnique == true`）(4) 任一项不匹配 → `append(&diffs, Diff{...})` (5) 返回**全量** diff（不在 `Assert` 内部截断 — 截断/分页是上层 main.go 的展示策略，按 AC-3 实施）
  - [ ] 4.5 `assert.go` 内对 SqlExecutor 的调用错误（HTTP 异常 / 反序列化失败）单独返回 `error`，由调用方走 `[schema-assert-error]` 日志前缀；只有"成功拿到 information_schema 但发现差异"才返回 `[]Diff`（区分"漂移"与"工具不可用"）
  - [ ] 4.6 `templates.go` 起草 1 个 `pkg/sqltpl.Template`（name=`schemaassert.information_schema`、DbOp=`query`、SQL=**PG-only**：`SELECT column_name, data_type, is_nullable, character_maximum_length FROM information_schema.columns WHERE table_name = ? ORDER BY ordinal_position`，外加 `SELECT ... FROM information_schema.table_constraints` 拼出 PK / UNIQUE）— 模板**仅起草放在 ops-site 侧**，**不**调主站 `controller.CreateSqlTemplate` 注册（注册由 Story 0.3 接入 sqlexecclient 时一起做；本 story 仅持有 SQL 文本，方便 Story 0.3 直接搬运到主站 SqlTemplate 表）
  - [ ] 4.7 **diff 分页打印 helper**（实现 AC-3 分页要求）：在 `assert.go` 或新增 `print.go` 内导出 `func PrintDiffs(diffs []Diff, pageSize int) (reportPath string, err error)`：当 `len(diffs) <= pageSize` → 全量打 stdout 返回空 path；否则 stdout 仅打前 `pageSize` 条 + `... and N more, full report at <path>`，全量写到 `os.TempDir()/ops-site-schema-drift-<UTC-timestamp>.txt`；`pageSize` 从 env `OPS_SITE_SCHEMA_ASSERT_DIFF_PAGE_SIZE` 读取，默认 50；零依赖，单测覆盖三个分支（无 diff / ≤ 阈值 / > 阈值）

- [ ] **Task 5：schemaassert 单测（mock 全覆盖）**（AC: 2, 3, 6）
  - [ ] 5.1 写 `ops-site/internal/schemaassert/schemaassert_test.go`，引入 `MockExecutor`：
    ```go
    type MockExecutor struct {
        Rows map[string][]ColumnInfo // table -> columns
        Err  error
    }
    func (m *MockExecutor) QueryInformationSchema(_ context.Context, table string) ([]ColumnInfo, error) {
        if m.Err != nil { return nil, m.Err }
        return m.Rows[table], nil
    }
    ```
  - [ ] 5.2 用例 1（全匹配）：构造 `channels` 的 spec 与 mock 完全一致 → `assert.Equal(t, 0, len(diffs))`
  - [ ] 5.3 用例 2（字段类型不匹配）：mock 把 `channels.id` 的 `DataType` 改成 `text` → 期望 1 条 diff，`Kind=="column_type"`、`Field=="id"`、`Expected=="bigint"`、`Actual=="text"`
  - [ ] 5.4 用例 3（主键缺失）：mock 把 `channels.id` 的 `IsPK` 改成 `false` → 期望 1 条 diff，`Kind=="primary_key"`
  - [ ] 5.5 用例 4（唯一索引缺失）：以 `tokens.key` 为目标，mock 把 `IsUnique` 改成 `false` → 期望 1 条 diff，`Kind=="unique_index"`
  - [ ] 5.6 用例 5（exec 错误透传）：mock `Err = errors.New("upstream-down")` → `Assert` 返回 `error != nil`，且 `[]Diff` 为空
  - [ ] 5.7 用例 6（reflect golden — 防 model 字段静默漂移）：写 `reflect_test.go`，调 `SpecFromGormModel(model.Channel{})` / `model.Token{}` / `model.User{}` / `model.Log{}`，把得到的 `TableSpec` 与提交在仓库的 golden file `testdata/spec_<table>.json` 字面比对；任何主站 model 字段调整导致 spec 变化 → 单测 fail 提示 dev 同步更新 golden
  - [ ] 5.8 用例 7（PrintDiffs 分页 — 实现 AC-3）：单测覆盖三个分支：(a) `len(diffs)==0` → 不写文件、stdout 不打 `[schema-drift]` 行 (b) `len(diffs)==pageSize` → 全量打 stdout 不写文件 (c) `len(diffs)==pageSize+5` → stdout 仅前 N 条 + `... and 5 more` 末行 + 在 `t.TempDir()` 下生成报告文件并校验内容含全部 diff
  - [ ] 5.9 校验：`cd ops-site && go test -race ./internal/schemaassert/...` 全绿；总用例数 ≥ 7

- [ ] **Task 6：主站 4 表 spec 反射与 main.go 接入**（AC: 2, 4, 5）
  - [ ] 6.1 在 `ops-site/internal/schemaassert/` 下新增 `mainstation_spec.go`（**单文件**承载 4 个 spec 反射变量；不再用 `internal/repo/mainstation/` 子目录）：`import "github.com/QuantumNous/new-api/model"` + 导出 `var ChannelSpec = SpecFromGormModel(model.Channel{})` / `TokenSpec` / `UserSpec` / `LogSpec`。**不**实现任何写动作 / 不持有 `*gorm.DB` 实例（CLAUDE.md 铁律 10）
    > Why-单文件聚拢而非 `repo/mainstation/`：repo 包惯例语义是"持有 DB 操作能力"，但 mainstation 永远不持 DB 连接（铁律 10：所有读走 sqlexecclient HTTP）。架构 §Complete-Project-Tree 中提到的 `internal/repo/mainstation/` 在本 story 经讨论后判定为**反模式**（name=mainstation 但 type=repo 永远不持 DB），统一砍掉空壳目录，spec 反射归入 schemaassert 包内职责自洽。Story 0.3 接入 sqlexecclient 后，主站 row → DTO 反序列化结构定义另放 `internal/upstream/sqlexecclient/dto/` 或就地定义在 sqlexecclient 包内；本 story 不预先建任何"主站 DTO 容器目录"
  - [ ] 6.2 **删掉** `internal/repo/mainstation/` 目录及子文件（如 Story 0.1 已建出 conn.go 空壳）；同步在 `ops-site/CLAUDE.md` 「项目骨架速查」与 `docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#Complete-Project-Tree` 中将 `internal/repo/mainstation/` 条目移除并增加一行注释解释偏离原因（"主站读取走 sqlexecclient HTTP，无需独立 repo 目录；spec 反射快照归入 internal/schemaassert/mainstation_spec.go"）；本 story 视为对 architecture 文档的**修订事件**，需在 dev-story Completion Notes 列出
  - [ ] 6.3 修改 `cmd/ops-site/main.go`：
    - 导入 `internal/repo/opsdb` + `internal/schemaassert`（**不再** import `internal/repo/mainstation`）
    - 在 `config.Load()` 之后、`server.NewRouter()` 之前插入：`db, err := opsdb.Open(cfg)` → `applied, err := opsdb.Migrate(db, opsdb.MigrationsFS)`
    - 接着 `specs := []schemaassert.TableSpec{schemaassert.ChannelSpec, schemaassert.TokenSpec, schemaassert.UserSpec, schemaassert.LogSpec}`
    - 然后判断 mode：
      ```go
      var executor schemaassert.SqlExecutor // = nil for now (story 0.3 will wire)
      if cfg.Mode == "prod" && executor == nil {
          log.Fatalf("[schema-assert-error] sql_executor must be wired in prod mode (story 0.3 not yet integrated)")
      }
      diffs, err := schemaassert.Assert(ctx, executor, specs)
      ```
    - dev 模式 + `executor==nil` → `Assert` 内部直接返回 `(nil, nil)`，main.go 打印 `[schema-assert] skipped: sql_executor not yet available (story 0.3)` 后继续启动
    - 当 `len(diffs) > 0` → 调 `schemaassert.PrintDiffs(diffs, pageSize)`（按 AC-3 分页）后 `os.Exit(1)`
    - 注释里加 `// TODO(Story 0.3): wire sqlexecclient as schemaassert.SqlExecutor`
  - [ ] 6.4 校验：`cd ops-site && cp .env.example .env && go run ./cmd/ops-site` → 启动日志按顺序出现 4 行（opsdb / schema-assert skipped / router ready / listening on :3001）；`sqlite3 ./data/ops.db ".tables"` 输出 12 张表 + `schema_migrations`；`curl http://localhost:3001/health` 仍 200 + JSON
  - [ ] 6.5 校验 prod 兜底：`OPS_SITE_MODE=prod go run ./cmd/ops-site` → 进程 fail-fast 退出，stdout 含 `[schema-assert-error] sql_executor must be wired in prod mode` 字串

- [ ] **Task 7：opsdb conn + Migrate 单测**（AC: 1）
  - [ ] 7.1 写 `ops-site/internal/repo/opsdb/migrate_test.go`：用 `t.TempDir()` 取临时目录作 SQLite 路径；首次 `Migrate(db, MigrationsFS)` 应返回 `applied >= 1`、`err == nil`；二次调用同 `db` → `applied == 0`（幂等）
  - [ ] 7.2 第三个用例：往 `MigrationsFS` 注入一个故意失败的 SQL（用 `fstest.MapFS` 包装 + 拼一份新的 FS）→ 期望 `Migrate` 返回 `error` 且 `schema_migrations` 不留记录（事务回滚验证）
  - [ ] 7.3 第四个用例：`go test` 执行后查询 `schema_migrations`，确认 `filename` 严格按文件名升序逐条出现
  - [ ] 7.4 校验：`cd ops-site && go test -race ./internal/repo/opsdb/...` 全绿；总用例数 ≥ 4；`go vet ./...` 全绿

- [ ] **Task 8：CLAUDE.md 铁律 7 静态扫描脚本**（AC: 1）
  - [ ] 8.1 写 `ops-site/scripts/check_no_automigrate.sh`（`set -euo pipefail`）：`grep -rEn 'AutoMigrate\(' --include='*.go' ops-site/cmd ops-site/internal | { ! grep . ; }` — 命中即非 0 退出
  - [ ] 8.2 在 `ops-site/scripts/build.sh` 顶端追加一行 `bash scripts/check_no_automigrate.sh` 作为 build 前置检查，确保 release 二进制不含 AutoMigrate 路径
  - [ ] 8.3 校验：执行 `bash ops-site/scripts/check_no_automigrate.sh` 退出码 0；故意在 `ops-site/internal/repo/opsdb/conn.go` 临时加 `db.AutoMigrate(...)` 后再跑一次 → 退出码非 0；恢复后再跑 → 0；这一来回手动验证一次，写在 dev-story 阶段的 Completion Notes

- [ ] **Task 9：README dev runbook 增量**（AC: 1, 4）
  - [ ] 9.1 在 `ops-site/README.md` 现有 dev runbook 章节追加 1 段「自有库与 schema 断言」：(a) 启动顺序 4 行日志含义 (b) 迁移文件命名 + 添加新迁移流程（追加新 `<UTC-timestamp>_<purpose>.sql`，不回滚）(c) 主站 schema 漂移触发后的处置流程：先看 `[schema-drift]` 行 → 判断是 ops-site 落后还是主站打穿 → 走 D7 主站升级灰度流程 → 必要时手工对齐 ops-site 侧 spec
  - [ ] 9.2 README 顶部「必读链路」追加引用 design doc Appendix A + architecture §Data Architecture
  - [ ] 9.3 校验：`grep -E "自有库|schema 断言|migrations" ops-site/README.md` 命中至少 3 行

## Dev Notes

### 架构守则（必须遵守）

- **顶层 `internal/schemaassert/` 而非 `internal/upstream/schemaassert/`**：以 `ops-site/CLAUDE.md` 「项目骨架速查」与现有目录现状为准，epics.md 中"`internal/upstream/schemaassert`"是较早草稿的笔误（已与 architecture §Component Boundaries 对齐：schemaassert 是「跨切关注点」+「W0 PoC 兜底」，不属于 upstream 客户端三件套 adminclient/sqlexecclient/providerclient）[Source: ops-site/CLAUDE.md L106-117]
- **复用 model 类型 ≠ 复用 DB 连接**（NFR-4 的强澄清）：`schemaassert/mainstation_spec.go` 仅 import 主站 GORM model 的**类型定义**做 `reflect.TypeOf` 抽 spec；运行时所有读取走 sqlexecclient HTTP（D3.5）[Source: architecture.md#D3.5]
- **砍 `internal/repo/mainstation/` 空壳目录**（本 story 对架构文档的修订）：架构 §Complete-Project-Tree 原列了 `internal/repo/mainstation/` 用以承载主站 spec，但 repo 包惯例语义是"持有 DB 连接 + CRUD"，与铁律 10「主站读取一律 HTTP 不直连」语义冲突。**统一砍掉**该目录，spec 反射快照归入 `internal/schemaassert/mainstation_spec.go` 单文件聚拢；Story 0.3 的主站 row → DTO 反序列化结构定义另放 `internal/upstream/sqlexecclient/dto/`。架构 doc 在本 story Task 6.2 中同步修订
- **生产禁 GORM AutoMigrate**（CLAUDE.md 铁律 7）：所有 DDL 走 `migrations/*.sql` baseline；本 story 必须有 grep 静态检查脚本兜底，避免后续 dev 误开 [Source: ops-site/CLAUDE.md 铁律 7]
- **schemaassert dialect 范围 = PG only**（本 story 决议）：reflect 类型映射表 + `information_schema` SQL 模板 + diff 算法均按 PostgreSQL 行为编写；ops-site 主站只支持对接 PG，MySQL / SQLite 不在本 story 范围。未来扩展走独立 dialect rule story
- **启动日志只写 stdout，不写 sqlite**（本 story 决议）：opsdb 启动期 4 行日志走 `log.Printf` → stdout（运维 `journalctl` / `docker logs` 看），不写入任何 sqlite 表。Why：(a) 避免 "sqlite 还没打开就要打第一行日志" 的循环依赖 (b) `audit_log` 语义是用户/cron 动作审计，混入启动日志会污染语义 (c) sqlite 内的运行时业务日志由 cron / audit / alert 各自 story 写入
- **secret_store 与 audit_log 永久保留**（D1.2）：本 story 只建表，**不**实现归档逻辑（归档由 Story 7.1 落）；表名硬编码白名单识别"哪些归档/不归档"，所有表都**不预留** `archived_at` 列（YAGNI，Story 7.1 真要时再迁移加列） [Source: architecture.md#D1.2]
- **embed 边界**：`//go:embed` 文件必须位于声明所在 Go 包的目录或子目录之内；不要尝试 `//go:embed ../../migrations/*.sql`（跨目录 embed 会编译失败）；本 story 把真实迁移文件放进 `internal/repo/opsdb/migrations/`，顶层 `ops-site/migrations/` 仅留 README 索引，确保架构 §Naming Patterns "DDL 迁移：`ops-site/migrations/<UTC-timestamp>_<purpose>.sql`" 形式上仍可寻迹

### 12 表字段最小骨架（本 story 权威源 — baseline DDL 与 GORM model 都按这里写）

> design doc Appendix A 仅给出 V1 7 表（旧版），架构 D1.1 升至 12 表。本 story 是首次落 12 表完整 baseline，未来变更走新增 `<UTC-timestamp>_<purpose>.sql` 增量迁移，不回滚不修改本 baseline。

| 表 | 关键字段（除通用 id/created_at/updated_at 外） | 索引 |
|---|---|---|
| `portal_link` | `name TEXT NOT NULL` / `url TEXT NOT NULL` / `region TEXT` / `icon TEXT` / `category TEXT` / `display_order INTEGER NOT NULL DEFAULT 0` / `enabled BOOLEAN NOT NULL DEFAULT 1` / `open_mode TEXT NOT NULL DEFAULT 'new_tab'` | `idx_portal_link_category_order(category, display_order)` |
| `degradation_rule` | `name TEXT NOT NULL` / `enabled BOOLEAN NOT NULL DEFAULT 1` / `kind TEXT NOT NULL`（`consecutive_fail` \| `window_fail_count`）/ `params TEXT NOT NULL`（JSON 串） / `action TEXT NOT NULL`（`disable_channel` 等） | `idx_degradation_rule_enabled(enabled)` |
| `probe_history` | `channel_id INTEGER NOT NULL` / `endpoint TEXT` / `http_status INTEGER` / `err_msg TEXT` / `latency_ms INTEGER` / `source TEXT NOT NULL DEFAULT 'cron'`（`cron` \| `manual`）/ `ts DATETIME NOT NULL` | `idx_probe_history_channel_ts(channel_id, ts DESC)` / `idx_probe_history_ts(ts DESC)` |
| `error_aggregation` | `channel_id INTEGER NOT NULL` / `error_code TEXT NOT NULL` / `window_start DATETIME NOT NULL` / `window_end DATETIME NOT NULL` / `count INTEGER NOT NULL` / `sample TEXT` | `idx_error_aggr_channel_window(channel_id, window_start DESC)` |
| `balance_threshold` | `channel_id INTEGER NOT NULL` / `enough_above REAL` / `warn_below REAL` / `low_below REAL` / `unit TEXT NOT NULL DEFAULT 'USD'` | `uniq_balance_threshold_channel(channel_id) UNIQUE` |
| `balance_history` | `channel_id INTEGER NOT NULL` / `balance REAL` / `unit TEXT` / `unsupported BOOLEAN NOT NULL DEFAULT 0` / `ts DATETIME NOT NULL` | `idx_balance_history_channel_ts(channel_id, ts DESC)` |
| `alert_rule` | `name TEXT NOT NULL` / `enabled BOOLEAN NOT NULL DEFAULT 1` / `kind TEXT NOT NULL` / `params TEXT NOT NULL` / `channels TEXT NOT NULL`（JSON 数组：`["dingtalk","email","webhook"]`）/ `dedup_window_sec INTEGER NOT NULL DEFAULT 900` | `idx_alert_rule_enabled(enabled)` |
| `alert_history` | `rule_id INTEGER NOT NULL` / `ts DATETIME NOT NULL` / `channel TEXT NOT NULL` / `payload TEXT NOT NULL` / `ok BOOLEAN NOT NULL` / `err_msg TEXT` / `dedup_key TEXT NOT NULL` | `idx_alert_history_rule_ts(rule_id, ts DESC)` / `idx_alert_history_dedup(dedup_key)` **— 故意非 UNIQUE**：FR-22 抖动期 900s 去重靠应用层 `SELECT WHERE dedup_key=? AND ts>now()-window` 实现，UNIQUE 会让同 key 永久挡死，与"窗口期"语义冲突 |
| `cron_run_history` | `job_id TEXT NOT NULL` / `started_at DATETIME NOT NULL` / `finished_at DATETIME` / `status TEXT NOT NULL`（`success` \| `fail` \| `running`）/ `err_msg TEXT` | `idx_cron_run_history_job_started(job_id, started_at DESC)` |
| `audit_log` | `ts DATETIME NOT NULL` / `actor TEXT NOT NULL`（user 或 `ops-site:auto`）/ `object_type TEXT NOT NULL` / `object_id TEXT` / `action TEXT NOT NULL` / `before_json TEXT` / `after_json TEXT` / `context TEXT` | `idx_audit_log_actor_object_time(actor, object_type, ts DESC)` |
| `secret_store` | `name TEXT NOT NULL` / `value TEXT NOT NULL`（base64(AES-256-GCM 密文)）/ `nonce_hint TEXT`（可选） | `uniq_secret_store_name(name) UNIQUE` |
| `system_config` | `key TEXT NOT NULL` / `value TEXT` / `updated_by TEXT` | `uniq_system_config_key(key) UNIQUE` |

> 字段命名遵守 architecture §Naming Patterns 数据层规则：snake_case；时间戳统一 `<*>_at` / `ts`；外键 `<entity>_id`。
> JSON 字段一律 TEXT（CLAUDE.md Rule 2 跨 DB 兼容）。
> 所有表都有 `created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP` + `updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP`，由 GORM 自动维护；无需在 baseline DDL 里写 trigger。

### PG 主站 4 表实测列类型快照（Task 4.3 reflect 映射对照）

> 取自本机 `new-api-dev-pg` 容器（PG 15.18，库 `new-api`），实测于 2026-06-02。本 story Task 4.3 reflect 类型映射表必须能让 4 张表"全匹配 → 0 diff"；反向也校验主站 GORM model 字段定义健康。

| 表 | 列 | data_type |
|---|---|---|
| `channels` | id / type / status / created_time | bigint |
| `channels` | key | text |
| `tokens` | id / user_id / created_time | bigint |
| `tokens` | key | character varying（含 `gorm:"type:varchar(N)"` tag）|
| `users` | id / quota | bigint |
| `users` | username | text |
| `logs` | id / user_id / token_id / created_at | bigint（**created_at 是 Unix 秒 bigint，不是 timestamp**） |

**主键索引**（indisprimary=true）：4 表均为 `<table>_pkey(id)`。

**唯一索引**（indisunique=true && indisprimary=false）：
- tokens: `idx_tokens_key(key)`
- users: `idx_users_access_token` / `idx_users_aff_code` / `users_username_key(username)`

> Task 4.3 reflect 规则统一映射 Go 整型 → `bigint`（不区分 int / int64 / uint / int32 …）；Go `string` 默认 `text`，含 `gorm:"type:varchar(N)"` tag 才映射 `character varying`。本 story **不**支持 `integer`（PG 4 字节）映射，主站 4 表里不出现该类型。

### embed 迁移文件的正确姿势

```
ops-site/
├── migrations/
│   └── README.md                          # 仅索引，说明真实文件位置
└── internal/repo/opsdb/
    ├── conn.go
    ├── migrate.go                          # func Migrate(db, fs.FS) (int, error)
    ├── migrations_embed.go                 # //go:embed migrations/*.sql var MigrationsFS embed.FS
    └── migrations/
        └── 20260602T000000_init_baseline.sql
```

`cmd/ops-site/main.go`：
```go
import (
    "github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)
db, _ := opsdb.Open(cfg)
applied, _ := opsdb.Migrate(db, opsdb.MigrationsFS)
log.Printf("opsdb opened (path=%s, applied=%d)", cfg.DBPath, applied)
```

### schemaassert 调用链与本 story 边界

```
[本 story 落地 — 接口 + diff 算法 + mock 单测]
    schemaassert.Assert(ctx, exec SqlExecutor, specs []TableSpec)
        ├─ exec.QueryInformationSchema(ctx, "channels") → []ColumnInfo
        ├─ diff(spec.Channels, actual)
        └─ append diffs
    ↑
    └─ MockExecutor (本 story Task 5 用于单测)

[Story 0.3 接入]
    sqlexecclient implements SqlExecutor
        └─ HTTP POST /api/sql/exec, template=schemaassert.information_schema
              └─ 主站 controller.ExecuteSQL → pkg/sqltpl.Validate + Bind → DB.Raw

[main.go 接入顺序]
    config.Load
        → opsdb.Open + Migrate                     ← 本 story 必须就位
        → schemaassert.Assert(exec=nil → skipped)  ← 本 story 必须就位（skip 路径）
        → server.NewRouter
        → Run
                                                    ↑
        ┌───────────────────────────────────────────┘
        └ Story 0.3 把 exec=nil 替换为 sqlexecclient，自动激活 fail-fast 路径
```

> **本 story 不阻塞 Story 0.3**：sqlexecclient 没到位前，schemaassert 走 skipped 路径，启动可继续；这是 W0 PoC 期间 Epic 0 内 9 个 story 解耦推进的必要设计。

### main.go 启动日志样例

```
[ops-site] config loaded (mode=dev, port=3001)
[ops-site] opsdb opened (path=./data/ops.db, applied=1)
[ops-site] [schema-assert] skipped: sql_executor not yet available (story 0.3)
[ops-site] router ready
[ops-site] listening on :3001
```

> dev-story 阶段如果发现日志格式与 Story 0.5 cron 框架将来注入的 logger 不兼容，**先按本 story 的样例落 stdout `log.Printf`**，等 Story 0.5 落统一 logger 时再迁移；不要在本 story 提前实现 logger 抽象，避免与 Story 0.5 重复造轮子。

### 12 表 model struct 模板（参考用，非完整代码）

```go
// ops-site/internal/repo/opsdb/portal_link.go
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

> 其余 11 张表照此结构写；字段以 Dev Notes 「12 表字段最小骨架」表格为准。

### 测试标准

- **单元测试**：`internal/schemaassert/schemaassert_test.go` ≥ 5 用例（AC-6）；`internal/repo/opsdb/migrate_test.go` ≥ 4 用例（Task 7）；其他 model 文件**不**写单测（仅 struct + TableName，无业务逻辑）
- **构建验证**（手动）：Task 6.4 + Task 8.3
- **Lint / Vet**：`go vet ./...` 全绿；`go build ./...` 全绿
- **集成测试**：本 story **不**做（schemaassert 端到端集成测试在 Story 0.9 W0 PoC sign-off 时与其他 5 项 KPI 一并跑）
- **bench / load**：本 story 不涉及

### Project Structure Notes

- 与 architecture.md §Data Architecture (D1.1/D1.2) + §Component Boundaries 对齐；本 story 落 4 件具体物：(1) 12 张表 GORM model + TableName (2) baseline `*.sql` + Migrate 执行器 (3) schemaassert 接口 + diff 算法 + mock 单测 (4) main.go 启动顺序接入
- **绝对不能**在本 story 提前实现：sqlexecclient 真实 HTTP 调用（Story 0.3）/ adminclient + secret store（Story 0.4）/ cron 框架与首条 cron job（Story 0.5）/ audit 写动作（Story 0.6）/ alert 通道（Story 0.7）/ 任何业务表 CRUD（Epic 1+ 各自的 story）
- **架构文档修订事件**：本 story 决议砍掉 `internal/repo/mainstation/` 空壳目录（详见 Dev Notes 「架构守则」第 3 条），Task 6.2 同步修订 `ops-site/CLAUDE.md` 与 `architecture.md#Complete-Project-Tree`；dev-story Completion Notes 必须列出该修订事项
- 本 story 完成后，下一步进入 Story 0.3（SqlExecAPI 只读客户端 + 4 SQL 模板）；Story 0.3 落地后会把 main.go 中的 `exec=nil` 替换为 sqlexecclient 实例，自动激活 schemaassert fail-fast 路径

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-0.2]（行 242-258）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#Data-Architecture]（D1.1 12 表清单 + D1.2 保留策略 + D1.3 校验 + D1.4 缓存策略，行 346-405）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#API-Communication-Patterns]（D3.5 HTTP-only 强澄清，行 ~430）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#Naming-Patterns]（DDL 迁移命名 + 数据层 snake_case，行 611-651）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#Structure-Patterns]（五层目录铁律，行 652-695）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#Complete-Project-Tree]（`internal/repo/opsdb/` + `internal/repo/mainstation/` + `internal/schemaassert/` 期望布局，行 985-1075）
- [Source: docs/gstack/office-time-design-20260527-092246.md#appendix-a-sqlite-schema-v1-baseline]（V1 7 表原型 DDL；本 story 在此基础上补 5 表升级到 12 表）
- [Source: docs/bmad/prd/prd-ops-site-20260602/addendum.md#sqlite-schema-summary]（保留策略与归档约束）
- [Source: ops-site/CLAUDE.md]（10 条铁律，特别是 7 / 10；项目骨架速查；W0 PoC K1 通过门槛）
- [Source: model/channel.go]（主站 `Channel` 结构 — 用作 schemaassert spec 反射输入）
- [Source: model/token.go / model/user.go / model/log.go]（同上，主站被复用 4 表）
- [Source: model/main.go]（主站 `InitDB` / `commonGroupCol` 等 — 不直接复用，但参考其跨 DB dialect 处理路径，避免本 story 的迁移文件未来 mirror 到 PG/MySQL 时翻车）
- [Source: controller/sql_exec.go]（主站 `ExecuteSQL` 入参 / 错误码 — schemaassert 在 Story 0.3 接入时要走这条 HTTP 路径）
- [Source: pkg/sqltpl/types.go]（`Template` / `ParamSpec` / `DbOp` 类型 — schemaassert SQL 模板 Task 4.6 起草时复用此结构）
- [Source: docs/bmad/stories-ops-site-20260602/0-1-project-skeleton.md]（前置 story；本 story 复用其落下的目录骨架与 go.mod 依赖）

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入：模型 ID + 版本）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入：实现差异 / 决策 / 后续 story 应注意的事项）

### File List

（dev-story 阶段填入：本 story 创建/修改的文件清单）
