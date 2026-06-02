---
storyKey: 0-3-sqlexec-readonly-client
epic: 0
story: 3
title: SqlExecAPI 只读客户端
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-0.3
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/prd/prd-ops-site-20260602/addendum.md
  - ops-site/CLAUDE.md
  - controller/sql_exec.go
  - controller/sql_template_admin.go
  - middleware/sql_ip_whitelist.go
  - middleware/auth.go
  - pkg/sqltpl/types.go
  - pkg/sqltpl/binder.go
  - pkg/sqltpl/validator.go
  - setting/system_setting/sql_exec.go
  - model/channel.go
  - model/token.go
  - model/user.go
  - model/log.go
  - router/api-router.go
  - docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md
---

# Story 0.3: SqlExecAPI 只读客户端

Status: ready-for-dev

<!-- Validation 可选；建议进 dev-story 前用 validate-create-story 跑一遍质量检查。 -->

## Story

As a **ops-site 后端开发者**，
I want 一个封装了主站 PR #29 SqlExecAPI 只读模式的 HTTP 客户端 `internal/upstream/sqlexecclient/` + 一组通过白名单的 SQL 模板（W0 PoC 起步 5 个：channels / tokens / users / logs 各 1 个 + schemaassert.information_schema 1 个） + 实现 `schemaassert.SqlExecutor` 接口把 Story 0.2 的 fail-fast 路径激活，
so that 后续所有读主站数据（探活元数据 / 错误日志 / 令牌列表 / 用户 / schema 漂移检测）都走唯一通道、走主站审计、可观测可限流；W0 PoC K3（4 个 SQL 模板各成功一次、错误率 0）由本 story 兑现，K1（schema 漂移断言）由本 story 接入后串联激活。

## Acceptance Criteria

> 复刻自 `epics.md#Story-0.3`（3 组 Given/When/Then），并按主站 SqlExecAPI 实际契约 + W0 PoC K1/K3 + Story 0.2 接口约定拆得更细。每条都已映射到下方 Tasks。

1. **AC-1（HTTP-only 不直连主站 DB + 请求/响应契约严格匹配主站）**
   - **Given** sqlexecclient 已实现于 `ops-site/internal/upstream/sqlexecclient/`
   - **When** 调用方传入 `templateName string + params map[string]interface{}`
   - **Then** 客户端通过 `POST {OPS_SITE_MAIN_STATION_URL}/api/sql/exec` 发出请求；body 严格为 `{"name": "<templateName>", "params": {...}}`（与主站 `sqlExecRequest` 字段一字不差，json tag 复刻 [Source: controller/sql_exec.go L21-23]）
   - **And** 鉴权方式：`Authorization: Bearer <admin_token>`，admin token 通过 Story 0.4 落地的 `secret.Get("mainstation_admin_token")` 获取（本 story 只读 secret store，不实现 secret store 自身）；token 缺失 → 客户端构造期 fail-fast 报错 `ErrNoAdminToken`
   - **And** **不**直连主站 DB（grep 静态检查：`internal/upstream/sqlexecclient/` 内**不**出现 `gorm.io/gorm` / `database/sql` / `glebarez/sqlite` 等任何 DB driver import）
   - **And** 客户端响应反序列化使用 `common.Unmarshal`（这里指 ops-site 自己的 `common/json.go` wrapper；如 ops-site 尚未落 wrapper 则参照主站 CLAUDE.md Rule 1 在 `ops-site/internal/jsonx/` 起一层薄 wrapper 再调；优先做后者，避免直接 `encoding/json` 渗到业务层）

2. **AC-2（主站响应解码 + 错误码完整覆盖 + DTO 反序列化）**
   - **Given** 主站返回 `{"success": true|false, "code": "...", "message": "...", "data": {...}}`
   - **When** sqlexecclient 解析响应
   - **Then** `success==false` 时按主站 `code` 字段映射成 ops-site 侧错误类型：`feature_disabled` / `ip_forbidden` / `role_forbidden` / `param_invalid` / `template_not_found` / `b64_decode_error` / `sql_static_invalid` / `sql_timeout` / `sql_exec_error` 全部覆盖（按 [Source: controller/sql_exec.go#sqlErrorCode + codeToAuditStatus] 完整列出，**不**遗漏，便于上游业务 story 的 errors.Is 分支）
   - **And** `success==true` 时按 `data` 节按 query 模式解析为强类型 DTO `QueryResult{Columns []string, Rows [][]interface{}, RowCount int, DurationMs int, Truncated bool}`（json tag 与主站 `sqlExecQueryData` 严格一致）
   - **And** 提供高阶辅助 `func ScanRows[T any](result *QueryResult, into *[]T) error` — 把 `[][]interface{}` 按列名映射到目标 GORM model 类型 slice（实现：用 reflect 按 `gorm:"column:xxx"` tag 或字段名 snake_case 反推）；本 story 只要求**接口可用 + 1 个 channel DTO 跑通**，全字段精确反序列化由各业务 story 自检
   - **And** `result.Truncated == true` 时调用方拿到的 DTO slice 后**保留** Truncated 信号（要么作为 ScanRows 第 3 个返回值 `bool`，要么单独导出 `Last() *QueryResult` 让调用方主动查），不静默丢弃 — 避免后续业务把"截断结果"当"完整结果"用

3. **AC-3（W0 PoC 4 模板 + schemaassert 模板，全部主站可注册可调用）**
   - **Given** ops-site 仓库内 `internal/upstream/sqlexecclient/templates/` 目录起草 5 份 `.json` 模板文件 + 1 份 `bootstrap.go` 注册脚本
   - **When** ops-site 启动期或 chb 手动跑 `go run ./cmd/ops-site bootstrap-sql-templates`（cobra subcommand）一次
   - **Then** 通过主站 `POST /api/sql/templates` 把 5 个模板注册进主站 `sql_template` 表（对应 Channel / Token / User / Log / schemaassert.information_schema）；模板 enabled=true、min_role=admin（与 W0 PoC operator 角色一致）、max_rows 默认 1000、timeout_ms=5000
   - **And** 5 个模板均 `db_op="query"` — **不**起草任何 `db_op="exec"` 模板（NFR-1 + 铁律 10：ops-site 不写主站任何表）
   - **And** **bootstrap 命令幂等**：模板名已存在 → PUT 更新；不存在 → POST 创建；命令执行成功后输出 `bootstrap-sql-templates: created=<n>, updated=<m>` 一行日志
   - **And** 每个 W0 PoC 模板的 SQLText 形如：
     - `tpl.channels.list_enabled` → `SELECT id, name, type, status, base_url, models, "group" FROM channels WHERE status = ? ORDER BY id LIMIT ?`（注意 `group` 是 PG 保留字 → 双引号包裹；这是因为 W0 PoC 期间 chb 主站确认走 PG，与 main CLAUDE.md Rule 2 一致[Source: ops-site/CLAUDE.md 主站交互通道]）
     - `tpl.tokens.list_by_user` → `SELECT id, user_id, name, status, remain_quota, used_quota, created_time FROM tokens WHERE user_id = ? ORDER BY id LIMIT ?`
     - `tpl.users.list_recent` → `SELECT id, username, display_name, role, status, created_time FROM users ORDER BY created_time DESC LIMIT ?`
     - `tpl.logs.list_recent_errors` → `SELECT id, user_id, channel_id, model_name, type, content, created_at FROM logs WHERE type = ? AND created_at > ? ORDER BY created_at DESC LIMIT ?`（type=2 = ErrorLog，与主站 `model.LogTypeError` 对齐 — 实际值 dev-story 阶段由 dev 直接读 `model/log.go` 校准）
     - `tpl.schemaassert.information_schema` → `SELECT column_name, data_type, is_nullable, character_maximum_length FROM information_schema.columns WHERE table_name = ? ORDER BY ordinal_position`（schemaassert 用，PG only — 主站 PG 时直接走，主站换 MySQL 时本 story 范围之外，留 TODO；目前 chb 主站确认 PG）
   - **And** 模板字段定义（params）按 `pkg/sqltpl.ParamSpec` 给完整：name / type / required / max_length 等，启动 bootstrap 时无 validation error

4. **AC-4（实现 schemaassert.SqlExecutor 接口 + main.go 接入激活 fail-fast）**
   - **Given** Story 0.2 已落 `internal/schemaassert/` + `SqlExecutor` 接口（`QueryInformationSchema(ctx, table) ([]ColumnInfo, error)`）
   - **When** 本 story 在 `internal/upstream/sqlexecclient/` 增加 `func (c *Client) QueryInformationSchema(ctx context.Context, table string) ([]schemaassert.ColumnInfo, error)`，内部走 `tpl.schemaassert.information_schema` 模板
   - **Then** 调用 `c.QueryInformationSchema(ctx, "channels")` 实测返回 `len(columns) > 0` + 字段类型 / is_nullable 等齐全；对返回结果做 transform：把主站的 `data_type` / 主键约束 / unique 约束信息整合成 `[]schemaassert.ColumnInfo`（PK 与 UNIQUE 信息需额外调一次 `information_schema.table_constraints + key_column_usage` 拼出，本 story 在同一函数内做两次 SqlExec 调用、上层调用方无感）
   - **And** 修改 `cmd/ops-site/main.go`：把 Story 0.2 留下的 `schemaassert.Assert(ctx, nil, specs)` 中的 `nil` 替换为 `sqlexecclient.New(cfg).Client`；**保持** Story 0.2 的启动顺序与日志格式不变（`[schema-assert] <n> drifts | skipped` 之 `<n>` 现在变成实数，`skipped` 路径仅在 admin token 缺失时走）
   - **And** 启动后 `[schema-assert] 0 drifts` → W0 PoC K1 通过 → 进 ListSqlTemplates / 各业务 story；任一 diff → 进程 fail-fast 退出，启动日志按 Story 0.2 AC-3 规定的 `[schema-drift]` 格式逐行打印

5. **AC-5（并发上限 + 超时 + 重试策略）**
   - **Given** sqlexecclient 配置中 `MaxConcurrency int`（默认 4）+ `TimeoutMs int`（默认 5000）+ `BackoffMs []int`（默认 `[]`，**读动作不重试**符合 [Source: architecture.md#D3.4]）
   - **When** 上层并发调用超过 `MaxConcurrency`
   - **Then** 客户端使用 buffered semaphore（`chan struct{}` len=MaxConcurrency）排队，**不**绕过限制；调用方 ctx 超时则放弃排队 + 返回 `ctx.Err()`
   - **And** 单次请求超时 5s（NFR-1 强约束）— `http.Client{Timeout: cfg.TimeoutMs * ms}` + 调用方 `ctx` 双层兜底
   - **And** **读动作不重试**（架构 D3.4：写动作才走指数退避 ×3）— 5xx / timeout 直接返回错误；不悄悄重试以免在主站 PG 已经超时压力下叠加
   - **And** 默认 `MaxConcurrency=4` 与"主站 admin 工具产生的总和"对齐（NFR-1）；通过 env `OPS_SITE_SQLEXEC_MAX_CONCURRENCY` 可覆盖；env 列入 `.env.example` + ops-site CLAUDE.md「关键 env 变量」段（追加一行）

6. **AC-6（W0 PoC K3 单测/集成 + 端到端冒烟）**
   - **Given** `internal/upstream/sqlexecclient/sqlexec_test.go`
   - **When** `cd ops-site && go test ./internal/upstream/sqlexecclient/...`
   - **Then** 至少 6 个测试用例：
     1. **happy path**：mock 主站返回 `success=true + sqlExecQueryData`，client 解出 `QueryResult.RowCount > 0`
     2. **error code map**：mock 主站返回 `success=false + code=template_not_found` → client 返回类型化错误 `errors.Is(err, ErrTemplateNotFound)`
     3. **truncated**：mock `truncated=true` → client `QueryResult.Truncated == true`，`ScanRows` 也返回 `truncated=true`
     4. **timeout**：mock 主站故意 sleep 7s + ctx 超时 5s → client 返回 `ctx.DeadlineExceeded` 或包装错误
     5. **concurrency cap**：起 8 个 goroutine，主站每次 sleep 200ms；测 max in-flight ≤ 4；总耗时 ≈ 2 ×（200ms + 调度开销）
     6. **schemaassert.SqlExecutor implements**：`var _ schemaassert.SqlExecutor = (*Client)(nil)` 编译期断言不报错（接口契约固定，不允许漂移）
   - **And** 用例不依赖真实主站；用 `httptest.NewServer` 起本地 mock 端
   - **And** **集成冒烟**（手动，由 dev-story 执行人记录到 Completion Notes）：在本机起主站 PG（沿用 ops-site/CLAUDE.md「local-docker-postgres-debug」）+ 主站 dev server，运行 `go run ./cmd/ops-site bootstrap-sql-templates` → 5 个模板都注册成功；启动 `ops-site` → `[schema-assert] 0 drifts`；`curl http://localhost:3001/health` 仍 200 — 这是 W0 PoC K1 + K3 的端到端通过路径

## Tasks / Subtasks

> 每条任务标注覆盖的 AC 编号；完成顺序按列表执行；任一 task 编译失败必须先修再进下一项。

- [ ] **Task 1：sqlexecclient 包骨架 + Client struct**（AC: 1, 2, 5）
  - [ ] 1.1 在 `ops-site/internal/upstream/sqlexecclient/` 下新增 5 个文件：`types.go` / `client.go` / `errors.go` / `scan.go` / `templates.go`
  - [ ] 1.2 `types.go` 定义 `Config` / `Request` / `Response` / `QueryResult` / `ExecResult` 结构（json tag 严格匹配主站 controller/sql_exec.go 的 `sqlExecRequest` / `sqlExecQueryData` / `sqlExecExecData`，复制其字段名与 json tag）；同时定义 `Option func(*Client)` functional option 模式
  - [ ] 1.3 `client.go` 实现 `func New(cfg *config.Config, opts ...Option) (*Client, error)`：(a) 解析 `cfg.MainStationURL` (b) 通过 `secret.Get("mainstation_admin_token")` 取 admin token —— 若 secret 包未就绪（Story 0.4 未完成）则**接受 env fallback** `OPS_SITE_ADMIN_TOKEN_BOOTSTRAP`，但日志打印 `[sqlexecclient] WARNING: admin_token from env fallback (story 0.4 not yet wired)`，便于本 story 与 Story 0.4 解耦推进 (c) 构造 `*http.Client{Timeout: cfg.SqlExecTimeoutMs * ms}` (d) 初始化 `semaphore chan struct{}` len=`cfg.SqlExecMaxConcurrency`
  - [ ] 1.4 `client.go` 实现 `func (c *Client) Exec(ctx context.Context, name string, params map[string]any) (*QueryResult, error)`：(a) `select { case c.semaphore <- struct{}{}: defer ... case <-ctx.Done(): return ctx.Err() }` 排队 (b) 构 body / set Authorization / send (c) 解析响应 (d) success=false → 错误码映射 (e) success=true → 反序列化为 `QueryResult` 返回
  - [ ] 1.5 `errors.go` 定义类型化错误：`ErrFeatureDisabled` / `ErrIPForbidden` / `ErrRoleForbidden` / `ErrParamInvalid` / `ErrTemplateNotFound` / `ErrB64DecodeError` / `ErrSQLStaticInvalid` / `ErrSQLTimeout` / `ErrSQLExec` + `ErrNoAdminToken`；附 `func mapCode(code string) error` 把主站 code 字符串映射到 sentinel error
  - [ ] 1.6 校验：`cd ops-site && go build ./internal/upstream/sqlexecclient/...` 通过；`go vet ./internal/upstream/sqlexecclient/...` 全绿；grep 静态扫描 `grep -rE 'gorm.io/gorm|database/sql|glebarez|mattn/go-sqlite3' ops-site/internal/upstream/sqlexecclient/` → 0 命中

- [ ] **Task 2：ScanRows 反序列化与 Truncated 透传**（AC: 2）
  - [ ] 2.1 `scan.go` 实现 `func ScanRows[T any](result *QueryResult, into *[]T) (truncated bool, err error)`：(a) 用 reflect 拿 `T` 的字段 → 解析 `gorm:"column:xxx"` 拿列名（无则 fallback `json:"xxx"`，再无 fallback snake_case 字段名） (b) 按 `result.Columns` 顺序逐行 scan 到 `*T` (c) 类型转换：`float64`（json 数字） → 目标 int/int64；`string` → time.Time（按 `2006-01-02 15:04:05` / RFC3339 双格式尝试）；`nil` → 指针字段置 nil
  - [ ] 2.2 提供专用 helper `func ScanChannelRows(result *QueryResult, dst *[]model.Channel) (bool, error)` 作为 W0 PoC K3 端到端冒烟的最小用例（直接 import `github.com/QuantumNous/new-api/model` 的 `Channel` 类型 — 仅类型复用，**不**调主站 GORM）
  - [ ] 2.3 `scan.go` 单测 ≥ 3：(1) 全字段对齐 happy path (2) 含 `*string` / `*int` 指针字段且某行该列为 nil (3) `result.Truncated=true` → 返回 `truncated=true, err=nil`
  - [ ] 2.4 校验：`go test -race ./internal/upstream/sqlexecclient/...` 全绿

- [ ] **Task 3：5 个 SQL 模板 JSON 起草 + 校验**（AC: 3）
  - [ ] 3.1 在 `internal/upstream/sqlexecclient/templates/` 下新增 5 个 `.json` 文件：`channels_list_enabled.json` / `tokens_list_by_user.json` / `users_list_recent.json` / `logs_list_recent_errors.json` / `schemaassert_information_schema.json`
  - [ ] 3.2 每个 JSON 文件结构与主站 `controller.CreateSqlTemplate` 接收的 body 一致（参考 [Source: controller/sql_template_admin.go#CreateSqlTemplate]）：`name` / `db_op` / `sql_text` / `params`（[]ParamSpec）/ `description` / `min_role` / `max_rows` / `timeout_ms` / `enabled`
  - [ ] 3.3 用 SQLText 必须 100% 复刻 AC-3 描述的 5 条 SQL 文本（保留 `"group"` 双引号 PG 保留字处理；`?` 占位符顺序对应 params 顺序与主站 sqltpl.BindParams 期望一致）；每个文件最后用 `cat <name>.json | python3 -m json.tool` 校验 json 合法
  - [ ] 3.4 通过 `//go:embed templates/*.json` 把 5 个 JSON 嵌进 `templates.go`：`var TemplatesFS embed.FS`；导出 `func LoadTemplates() ([][]byte, error)` 读所有文件返回 raw bytes（让 bootstrap 命令解码后 PUT/POST 主站）
  - [ ] 3.5 校验：`go build ./internal/upstream/sqlexecclient/templates/...` 通过；`go test` 单测验证 `LoadTemplates` 返回 5 项

- [ ] **Task 4：bootstrap-sql-templates cobra 子命令**（AC: 3）
  - [ ] 4.1 在 `ops-site/cmd/ops-site/main.go` 引入 cobra（Story 0.1 已加入 `go.mod`）；把现有"启动 ops-site server"逻辑包成 `serveCmd`；新增 `bootstrapSqlTemplatesCmd`
  - [ ] 4.2 `bootstrapSqlTemplatesCmd.RunE`：(a) `config.Load()` (b) 取 admin token (c) 调 `sqlexecclient.LoadTemplates()` 拿 5 份 JSON (d) 对每份：先 GET `/api/sql/templates/<name>` 判断是否存在 → 存在 PUT、不存在 POST (e) 末尾打印 `bootstrap-sql-templates: created=<n>, updated=<m>`
  - [ ] 4.3 模板 PUT/POST 路径走 `internal/upstream/sqlexecclient/template_admin.go`（新增），复用 Task 1 同款 http.Client + admin token + 错误映射
  - [ ] 4.4 校验：`go build ./cmd/ops-site/...` 通过；`go run ./cmd/ops-site --help` 显示 `serve` / `bootstrap-sql-templates` 两个子命令；本 task **不**真实调主站（主站联调留 AC-6 集成冒烟）

- [ ] **Task 5：实现 schemaassert.SqlExecutor + main.go 接入**（AC: 4）
  - [ ] 5.1 在 `internal/upstream/sqlexecclient/schemaassert_adapter.go` 写 `func (c *Client) QueryInformationSchema(ctx context.Context, table string) ([]schemaassert.ColumnInfo, error)`：(a) 调 `tpl.schemaassert.information_schema` 拿 columns 元数据 (b) 调 `tpl.schemaassert.constraints`（**新增第 6 个模板** — `SELECT tc.constraint_type, kcu.column_name FROM information_schema.table_constraints tc JOIN information_schema.key_column_usage kcu USING (table_name, constraint_name) WHERE tc.table_name = ?`）拿 PK / UNIQUE 信息 (c) 把两次结果 join 成 `[]schemaassert.ColumnInfo`
  - [ ] 5.2 把"第 6 个模板"`schemaassert_constraints.json` 加进 Task 3 的 templates 目录（更新 AC-3 的 5 → 6；W0 PoC K3 仍以 channels/tokens/users/logs 4 个为通过判据，schemaassert 两条只是 Story 0.2 联通用）；同步更新 `bootstrap-sql-templates` 命令日志为 `created=<n>/<6>`
  - [ ] 5.3 修改 `cmd/ops-site/main.go` 的 `serveCmd.RunE`：把 Story 0.2 留的 `schemaassert.Assert(ctx, nil, specs)` 中 `nil` 替换为 `sqlexecclient.New(cfg)`；保留 Story 0.2 的"executor==nil 走 skipped"代码分支（admin token 缺失时 `New` 返回 `ErrNoAdminToken` → main.go 仍走 skipped 路径，与 Story 0.2 行为一致）
  - [ ] 5.4 启动日志 `[schema-assert] <n> drifts | skipped` 中 `<n>` 来源于 `schemaassert.Assert` 真实返回；diff 时 main.go 走 fail-fast 同 Story 0.2 AC-3 行为
  - [ ] 5.5 校验：`var _ schemaassert.SqlExecutor = (*sqlexecclient.Client)(nil)` 编译期断言放在 `schemaassert_adapter.go` 顶端 — 不通过则编译失败，强制接口契约不漂移

- [ ] **Task 6：单测全覆盖 + httptest mock 主站**（AC: 6）
  - [ ] 6.1 写 `internal/upstream/sqlexecclient/client_test.go`：用 `httptest.NewServer` 起本地 mock；6 个用例对应 AC-6 列表
  - [ ] 6.2 用例 1（happy path）：mock 返回 `{"success":true,"data":{"columns":["id","name"],"rows":[[1,"foo"]],"row_count":1,"duration_ms":12,"truncated":false}}` → `Exec` 返回 `*QueryResult` 字段全对
  - [ ] 6.3 用例 2（error code map）：mock 返回 `{"success":false,"code":"template_not_found","message":"..."}` → `errors.Is(err, sqlexecclient.ErrTemplateNotFound)` 为 true；用 table-driven 把 9 个 code 全部跑一遍
  - [ ] 6.4 用例 3（truncated）：mock `truncated:true` → DTO `Truncated==true`；`ScanRows` 返回 `truncated=true`
  - [ ] 6.5 用例 4（timeout）：mock 起 handler 内 `time.Sleep(7*time.Second)`；client `TimeoutMs=5000` → `Exec` 返回 `errors.Is(err, context.DeadlineExceeded)` 或 `errors.As(err, &netErr)` 中 `netErr.Timeout()`
  - [ ] 6.6 用例 5（concurrency cap）：mock handler 内 `time.Sleep(200ms)`；起 8 goroutine 并发调用；用 `sync.atomic` 计数 in-flight 不超过 `MaxConcurrency=4`；总耗时 ≥ `2 * 200ms`
  - [ ] 6.7 用例 6（接口断言）：`var _ schemaassert.SqlExecutor = (*Client)(nil)` 不需要单测，编译期就过；但写一个 `TestQueryInformationSchema_Mock`（mock 两次调用返回 information_schema columns + constraints）→ 拼出 `[]ColumnInfo` 字段齐
  - [ ] 6.8 校验：`go test -race ./internal/upstream/sqlexecclient/...` 全绿；`go test -cover ./internal/upstream/sqlexecclient/...` 覆盖率 ≥ 80%

- [ ] **Task 7：env / config / .env.example 增量**（AC: 5）
  - [ ] 7.1 在 `ops-site/internal/config/config.go` `Config` struct 追加：`SqlExecMaxConcurrency int` / `SqlExecTimeoutMs int`；`Load()` 用 `getEnvInt("OPS_SITE_SQLEXEC_MAX_CONCURRENCY", 4)` / `getEnvInt("OPS_SITE_SQLEXEC_TIMEOUT_MS", 5000)`
  - [ ] 7.2 在 `ops-site/.env.example` 顶部添加 2 行带注释（`# SqlExec readonly client (Story 0.3) — concurrency cap and timeout (NFR-1)`）；同步把 .env 也更新（dev 个人文件，提交时排除）
  - [ ] 7.3 在 `ops-site/CLAUDE.md`「关键 env 变量」段追加 2 行：`OPS_SITE_SQLEXEC_MAX_CONCURRENCY=4` / `OPS_SITE_SQLEXEC_TIMEOUT_MS=5000`
  - [ ] 7.4 `internal/config/config_test.go` 加 1 个用例：env 不设时取默认值；env 设 `=2` 时取 2

- [ ] **Task 8：W0 PoC K1 + K3 端到端冒烟脚本**（AC: 6）
  - [ ] 8.1 写 `ops-site/scripts/smoke_w0_k3.sh`（`set -euo pipefail`）：(a) 假设主站 dev server 已起在 `localhost:3000` (b) `OPS_SITE_ADMIN_TOKEN_BOOTSTRAP=$1 ./bin/ops-site bootstrap-sql-templates` (c) 启动 ops-site 后台进程 5s (d) `curl http://localhost:3001/health` 200 (e) 用 `expect` 或简单 grep 主站日志确认 6 个模板都接到调用 (f) kill 进程 + 输出 `W0-K3 PASS`
  - [ ] 8.2 在 `ops-site/README.md` dev runbook 章节追加「W0 PoC 冒烟」段落，列出本脚本运行流程
  - [ ] 8.3 校验：脚本本身用 `bash -n` 语法检查通过；真实端到端运行留给 dev-story 阶段记 Completion Notes

## Dev Notes

### 架构守则（必须遵守）

- **HTTP-only**（铁律 2 + D3.5）：sqlexecclient 走 HTTP，不直连主站 DB；本 story Task 1.6 的 grep 静态扫描兜底；后续任何 dev 误加 `gorm.io/gorm` import 都会被 CI 卡住 [Source: ops-site/CLAUDE.md 铁律 2]
- **复用 model 类型 ≠ 复用 DB 连接**（NFR-4 澄清）：本 story Task 2 的 `ScanRows` 把主站 `model.Channel` 当类型用 — 只 `import "github.com/QuantumNous/new-api/model"` 拿类型定义，**不**触碰 `model.DB` [Source: architecture.md#D3.5]
- **读动作不重试**（D3.4）：5xx / timeout 直接返回错误，避免在主站 PG 已经压力下叠加调用；写动作（adminclient，Story 0.4）才走指数退避 ×3 [Source: architecture.md#D3.4]
- **审计走主站，不在 ops-site 重复落**：sqlexecclient 调主站 `/api/sql/exec` 时主站会自动落 `model.SqlExecLog`；本 story **不**在 ops-site 侧再写一份 audit_log（避免双倍审计 + 数据漂移）；ops-site `audit_log` 仅记录"被审计的 ops-site 自身动作"（CLAUDE.md 铁律 4）[Source: controller/sql_exec.go#writeSqlAudit]
- **embed JSON 模板的目录布局**：和 Story 0.2 `migrations_embed.go` 同款 — `//go:embed templates/*.json var TemplatesFS embed.FS` 必须放在 `templates/` 同级 Go 文件里，不要尝试跨包 / 跨目录 embed
- **secret 来源解耦 Story 0.4**：Task 1.3 显式接受 env fallback 走 `OPS_SITE_ADMIN_TOKEN_BOOTSTRAP`，避免与 Story 0.4 互相阻塞；Story 0.4 落地后 dev 把 fallback 改成"WARN log + 向 secret store 迁移"

### 主站 SqlExecAPI 契约速查（本 story 权威源 — 偏离主站立即 fail）

| 维度 | 值 / 来源 |
|---|---|
| 路径 | `POST /api/sql/exec` [Source: router/api-router.go#L442] |
| 鉴权 | `middleware.AdminAuth()` + `middleware.SqlIPWhitelist()` [Source: router/api-router.go#L431] |
| Auth header | `Authorization: Bearer <admin_access_token>`（用主站 user 的 access_token） |
| 请求体 | `{"name": string, "params": object}` [Source: controller/sql_exec.go L21-23] |
| 成功响应 | `{"success":true,"message":"","data": sqlExecQueryData \| sqlExecExecData}` |
| 失败响应 | `{"success":false,"code": string,"message": string}` |
| sqlExecQueryData | `columns []string / rows [][]interface{} / row_count int / duration_ms int / truncated bool` |
| sqlExecExecData | `row_count int / duration_ms int` |
| 错误码全集 | `feature_disabled / ip_forbidden / role_forbidden / param_invalid / template_not_found / b64_decode_error / sql_static_invalid / sql_timeout / sql_exec_error` [Source: controller/sql_exec.go#sqlErrorCode + codeToAuditStatus] |
| 行数硬上限 | `system_setting.SqlExecMaxRowsHardLimit=10000`（[Source: setting/system_setting/sql_exec.go]）；模板可调低，不可调高 |
| 模板 CRUD 路径 | `GET/POST/PUT/DELETE /api/sql/templates(/:name)` [Source: router/api-router.go#L434-439] |
| 模板字段 | `pkg/sqltpl.Template{Name, DbOp, SQLText, Params, Description, MinRole, AllowedIPs, Enabled, MaxRows, TimeoutMs}` [Source: pkg/sqltpl/types.go] |

### sqlexecclient 包文件布局

```
ops-site/internal/upstream/sqlexecclient/
├── types.go                       # Config / Request / QueryResult / ExecResult / Option
├── client.go                      # New / Exec / 内部排队 + http 调用
├── errors.go                      # 9 个 sentinel error + mapCode
├── scan.go                        # ScanRows[T any] / ScanChannelRows
├── template_admin.go              # GET/POST/PUT 主站 /api/sql/templates 的薄 wrapper（仅给 bootstrap 命令用）
├── schemaassert_adapter.go        # implements schemaassert.SqlExecutor (W0 K1 兑现)
├── templates.go                   # //go:embed templates/*.json + LoadTemplates()
└── templates/
    ├── channels_list_enabled.json
    ├── tokens_list_by_user.json
    ├── users_list_recent.json
    ├── logs_list_recent_errors.json
    ├── schemaassert_information_schema.json
    └── schemaassert_constraints.json
```

### 调用链（含 Story 0.2 接入点）

```
ops-site main.go (serve)
   ├─ config.Load
   ├─ opsdb.Open + Migrate                  ← Story 0.2 已落
   ├─ client := sqlexecclient.New(cfg)      ← 本 story 落
   │     ├─ secret.Get("mainstation_admin_token") | env fallback
   │     ├─ http.Client + semaphore
   │     └─ implements schemaassert.SqlExecutor
   ├─ schemaassert.Assert(ctx, client, specs) ← Story 0.2 接口 + 本 story 提供 executor
   │     └─ client.QueryInformationSchema(ctx, "channels")
   │           ├─ Exec("tpl.schemaassert.information_schema", {table: "channels"})
   │           └─ Exec("tpl.schemaassert.constraints",        {table: "channels"})
   ├─ server.NewRouter
   └─ Run

ops-site main.go (bootstrap-sql-templates cobra subcommand)
   ├─ config.Load
   ├─ client := sqlexecclient.New(cfg) (template-only mode)
   ├─ jsons := sqlexecclient.LoadTemplates() (6 文件)
   └─ for each:
       ├─ GET /api/sql/templates/<name>
       ├─ if 404 → POST /api/sql/templates
       └─ if 200 → PUT /api/sql/templates/<name>
   └─ println("created=X, updated=Y")
```

### 错误码映射表（main 与 ops-site 错误名）

| 主站 code (string) | ops-site sentinel error | HTTP 期望 |
|---|---|---|
| `feature_disabled` | `ErrFeatureDisabled` | 403 |
| `ip_forbidden` | `ErrIPForbidden` | 403 |
| `role_forbidden` | `ErrRoleForbidden` | 403 |
| `param_invalid` | `ErrParamInvalid` | 400 |
| `template_not_found` | `ErrTemplateNotFound` | 404 |
| `b64_decode_error` | `ErrB64DecodeError` | 400 |
| `sql_static_invalid` | `ErrSQLStaticInvalid` | 500 |
| `sql_timeout` | `ErrSQLTimeout` | 504 |
| `sql_exec_error` | `ErrSQLExec` | 500 |

> 上层 cron / handler 用 `errors.Is` 判定具体错误类型；不能用 `err.Error()` 字符串匹配（脆弱）。

### W0 PoC K3 5 模板的字段清单（dev-story 阶段 SQL 文本权威源）

> SQL 一字不差，由 dev 直接复制到 `templates/*.json` 的 `sql_text` 字段；params 顺序与 `?` 占位符顺序对应。

```sql
-- channels_list_enabled.json
SELECT id, name, type, status, base_url, models, "group"
FROM channels
WHERE status = ?
ORDER BY id
LIMIT ?;
-- params: status (int, required, default 1), limit (int, required, max 1000, default 100)

-- tokens_list_by_user.json
SELECT id, user_id, name, status, remain_quota, used_quota, created_time
FROM tokens
WHERE user_id = ?
ORDER BY id
LIMIT ?;
-- params: user_id (int, required), limit (int, required, max 1000, default 100)

-- users_list_recent.json
SELECT id, username, display_name, role, status, created_time
FROM users
ORDER BY created_time DESC
LIMIT ?;
-- params: limit (int, required, max 1000, default 50)

-- logs_list_recent_errors.json
SELECT id, user_id, channel_id, model_name, type, content, created_at
FROM logs
WHERE type = ? AND created_at > ?
ORDER BY created_at DESC
LIMIT ?;
-- params: type (int, required, default 2), since (timestamp, required), limit (int, required, max 1000, default 200)

-- schemaassert_information_schema.json
SELECT column_name, data_type, is_nullable, character_maximum_length
FROM information_schema.columns
WHERE table_name = ?
ORDER BY ordinal_position;
-- params: table_name (string, required, max_length 64)

-- schemaassert_constraints.json
SELECT tc.constraint_type, kcu.column_name
FROM information_schema.table_constraints tc
JOIN information_schema.key_column_usage kcu
  ON tc.constraint_name = kcu.constraint_name AND tc.table_name = kcu.table_name
WHERE tc.table_name = ?
  AND tc.constraint_type IN ('PRIMARY KEY','UNIQUE');
-- params: table_name (string, required, max_length 64)
```

> **PG-only 提醒**：schemaassert 两条 SQL 用 `information_schema.*` 是 PG 标准实现；MySQL 也可（语法兼容），SQLite 不可（无 information_schema）。本 story 范围仅覆盖主站 PG（与 chb 当前部署一致）；主站换 MySQL 时这两条 SQL 仍可工作；主站换 SQLite 时才需重写 — 留 TODO 给后续 NFR-4 故事。

### 测试标准

- **单元测试**（Go）：`internal/upstream/sqlexecclient/*_test.go` 覆盖率 ≥ 80%；用 `httptest.NewServer` mock 主站，**不**起真实 PG / 主站
- **集成冒烟**（手动）：Task 8.1 脚本，由 dev-story 执行人手动跑过一次并把结果（W0-K1 PASS / W0-K3 PASS）记到 Completion Notes
- **Lint**：`bun run lint`（前端无变更，跳过）+ `go vet ./...` + grep 静态扫描（Task 1.6）

### Project Structure Notes

- 与 architecture §Component Boundaries `internal/upstream/{adminclient,sqlexecclient,providerclient}/` 完全对齐
- 与 ops-site/CLAUDE.md 铁律 2「主站调用走 internal/upstream/」对齐
- 与 Story 0.2 schemaassert 接口对齐（实现 `SqlExecutor` interface）
- **不能**在本 story 提前实现：adminclient + secret store（Story 0.4，本 story 用 env fallback 暂代）/ cron 框架（Story 0.5）/ audit middleware（Story 0.6）/ alert 通道（Story 0.7）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-0.3]
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#D3.4]（HTTP-only + 重试策略）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#D3.5]（HTTP-only 强澄清）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#Component-Boundaries]（`internal/upstream/{sqlexecclient,...}` 期望布局）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#W0-PoC-Pass-Criteria]（K1 + K3 通过判据）
- [Source: ops-site/CLAUDE.md] 铁律 2 / 4 / 9 / 10 + W0 PoC 通过门槛
- [Source: controller/sql_exec.go]（主站 `ExecuteSQL` 入参 / 出参 / 错误码 — 本 story Client 必须严格匹配此契约）
- [Source: controller/sql_template_admin.go]（模板 CRUD 接口 — bootstrap 命令复用）
- [Source: middleware/auth.go#AdminAuth]（Authorization: Bearer 协议）
- [Source: middleware/sql_ip_whitelist.go]（IP 白名单 fail-closed）
- [Source: pkg/sqltpl/types.go]（`Template` / `ParamSpec` / `DbOp` — 模板 JSON 字段名权威源）
- [Source: pkg/sqltpl/binder.go + validator.go]（`BindParams` / `Validate` 行为 — 模板 SQL 文本写法约束）
- [Source: setting/system_setting/sql_exec.go]（`SqlExecMaxRowsHardLimit=10000` / `SqlExecGlobalAllowedIPs`）
- [Source: model/channel.go / token.go / user.go / log.go]（W0 PoC 5 模板对应的主站 GORM model 类型 — `ScanRows` 的反射输入）
- [Source: docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md]（前置 story；本 story 实现其 SqlExecutor 接口、激活 fail-fast 路径）
- [Source: docs/bmad/stories-ops-site-20260602/0-1-project-skeleton.md]（go.mod 依赖、cobra 已加入）

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入：模型 ID + 版本）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入：实现差异 / 决策 / 后续 story 应注意的事项；含 W0-K1 / K3 集成冒烟结果）

### File List

（dev-story 阶段填入：本 story 创建/修改的文件清单）
