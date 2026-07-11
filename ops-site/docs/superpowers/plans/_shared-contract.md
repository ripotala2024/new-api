# ops-site 实现计划 · 共享契约（所有 plan 必须遵守）

> 本文件锁定跨 P0–P4 计划共享的接口/路径/命名/约定。各阶段 plan 引用此文件，**不得各自重定义**。
> 权威 spec：`docs/superpowers/specs/2026-06-15-ops-site-shell-design.md`（下称 spec）。冲突以 spec 正文为准。

## 1. 模块根与命名

- Go module 根：`ops-site/`（独立 module，benchmark 形态）。
- 包路径前缀：`ops-site/internal/shell/...`、`ops-site/internal/feature/...`。
- 路由前缀：每功能 `/f/<id>/`（如 `/f/channel/`）。静态/登录在根：`/login`、`/static/`。

## 2. 核心接口（P0 定义，P1–P4 只实现不改签名）

```go
// ops-site/internal/shell/feature.go
type Feature interface {
    ID() string                   // "channel"，路由前缀 /f/channel/
    Title() string                // 侧栏导航名
    Mount(r Router, deps Deps)    // 挂 API + 内嵌 UI
    Jobs() []jobs.Job             // 可选：interval-only 后台任务（薄客户端返回 nil）
    Migrations() []string         // 可选：本地表 DDL（薄客户端返回 nil）
}

type Deps struct {
    Stations *station.Registry               // 按 id 取 {base_url, sk, uid}
    Upstream func(stationID string) Upstream // 按 station 取上游客户端（REST 优先 + sqlexec 兜底）
    LocalDB  func(ns string) *sql.DB         // 按功能命名空间取本地 SQLite（有状态才用）
    Notify   notify.DingTalk                 // 钉钉 webhook 共享组件
    Logger   *slog.Logger
}

// Router 抽象（包一层 *http.ServeMux，便于前缀挂载与测试）
type Router interface {
    Handle(method, pattern string, h http.HandlerFunc)
}
```

## 3. 上游客户端契约（P0 定义）

> **API 优先原则**：主站读操作优先走官方 REST API（封装为具名方法）；`SQLExec`/`SQLQuery`
> 仅用于官方 REST 无对应端点的场景（聚合统计、多维排行、趋势序列、部门消费、quota 清理等）。
> 新增主站读操作时，先确认官方是否有对应端点，有则必须走 REST。

```go
// ops-site/internal/shell/upstream/upstream.go
type Upstream interface {
    // --- REST API 方法（官方端点，优先使用） ---
    ChannelList(ctx context.Context) ([]ChannelRow, error)   // GET /api/channel/（分页抹平，单页上限 100）
    DisableChannel(ctx context.Context, channelID int) error // PUT /api/channel/ status=2
    EnableChannel(ctx context.Context, channelID int) error  // PUT /api/channel/ status=1
    DeleteLogs(ctx context.Context, targetSec int64) (int64, error) // DELETE /api/log/?target_timestamp=
    // GET /api/log/?type=5 最近错误日志（channelID=0 不过滤；分页抹平到 limit；created_at DESC）
    ErrorLogList(ctx context.Context, channelID int, startSec int64, limit int) ([]LogRow, error)

    // --- SQLExec / SQLQuery（仅用于官方 REST 无法覆盖的场景） ---
    SQLExec(ctx context.Context, name string, params map[string]any) (SQLResult, error)
    SQLQuery(ctx context.Context, sql string, maxRows int) (SQLResult, error)
}
type SQLResult struct {
    Columns []string
    Rows    [][]any
}
type ChannelRow struct{ ID, Type, Status int; Name, BaseURL, Models string; Priority int64 }
type LogRow struct{ ID, CreatedAt, ChannelID int64; ChannelName, Username, ModelName, Content, Other string }
// 错误归一：上游 5xx/超时/401 → *UpstreamError{Station, Code, Msg}
type UpstreamError struct{ Station, Code, Msg string }
func (e *UpstreamError) Error() string
```

## 4. 横切组件契约（P0 定义）

```go
// jobs：极简 interval 调度
// ops-site/internal/shell/jobs/jobs.go
type Job struct {
    Name     string
    Interval time.Duration
    Run      func(ctx context.Context) error  // 出错只记 log + 跳过本轮，不中断调度
}

// notify：钉钉共享组件
// ops-site/internal/shell/notify/notify.go
type DingTalk interface {
    Send(ctx context.Context, markdown string) error
}

// station 注册表
// ops-site/internal/shell/station/registry.go
type Station struct{ ID, Name, BaseURL, SK string; UID int }
type Registry struct{ /* ... */ }
func (r *Registry) Get(id string) (Station, bool)
func (r *Registry) Default() Station
func (r *Registry) All() []Station
```

## 5. 本地存储命名空间（分库，每功能独立 SQLite）

| 命名空间 | 文件 | 表 | 所属阶段 |
|---|---|---|---|
| `balance` | `data/balance.db` | `balance_target` / `balance_history` | P3 |
| `logdegrade` | `data/logdegrade.db` | `degradation_rule` / `degradation_event` | P3 |
| `analytics` | `data/analytics.db` | `analytics_daily` | P3 |

取库：`deps.LocalDB("balance")`。薄客户端不调用 LocalDB。

## 6. SQL 模板（主站侧，部署前 `templates-ensure` 注入）

> 已迁官方 REST、不再依赖的模板：`channels_list_all`（→ GET /api/channel/）、
> `report.error_logs_recent`（→ GET /api/log/?type=5）、`maintenance.purge_old_logs`（→ DELETE /api/log/）。
> 下表仅列仍在使用的模板（官方 REST 无对应端点）。

| 模板名 | 用途 | 阶段 |
|---|---|---|
| `report.error_count_by_channel` | 渠道近 N 时间窗错误数（参数 from_sec） | P1 |
| `dashboard.kpi_summary` / `dashboard.trend_daily` | KPI 聚合 / 按天趋势 | P3 |
| `dashboard.rank_by_channel/user/token/model` | 多维排行 | P3 |
| `dashboard.user_list` | 窗口内消费用户下拉 | P3 |
| `report.consume_by_user_top_n/model_daily/dept_daily` | 消费报表 | P3 |
| `report.token_usage_distribution` | Token 分布 | P3 |
| `maintenance.purge_old_quota_data` | quota_data 清理 | P3 |
| `analytics.logs_daily_agg` | 按天增量拉 logs 聚合（analytics_daily 用） | P3 |

## 7. 提交与测试约定（所有 plan 统一）

- TDD：每个功能单元先写失败测试 → 跑红 → 最小实现 → 跑绿 → commit。
- 提交粒度：一个 Task 一个 commit，message 用 `feat(ops-site/<feature>): ...` / `test(...)` / `chore(...)`。
- 测试命令：`cd ops-site && go test ./internal/<pkg>/... -run <Name> -v`。
- 构建验证：`cd ops-site && go build ./...`。
- 薄客户端测试用 `httptest` mock 主站 `/api/sql/exec` + adminREST，验证 station→base_url+SK 映射、响应透传、错误归一。
- 有状态测试用内存 SQLite（`file::memory:?cache=shared`）测 CRUD + job Run。
- **强制对照 _legacy**：logdegrade 窗口判定、balance 阈值去重，必须有边界用例对照 `internal/_legacy` 行为。

## 8. 阶段依赖（决定计划执行顺序，不是写计划顺序）

```
P0 外壳骨架  ──▶ P1 渠道试点(范式样板) ──▶ P2 薄客户端复制
                                      └─▶ P3 有状态迁移 ──▶ P4 收尾
```
P1 是 P2 的范式来源；P0 的接口/Deps 是 P1–P4 的地基。P2 与 P3 可并行执行。

## 9. 时间戳口径（铁律，已核实主站源码，禁止误解）

- `logs.created_at` 是**秒级** Unix 时间戳：`model/log.go` 用 `common.GetTimestamp()`，而 `common/utils.go:261` 定义 `GetTimestamp() = time.Now().Unix()`（秒）。`quota_data.created_at` 同为秒级。
- **既有 seed 模板的参数名 `cutoff_ms` 是历史误命名**——其值实际按秒传（与列的秒级对齐）。参数名不能改（主站既有），但**传值必须是秒级 Unix 时间戳**，不得乘 1000。
- 涉及的既有模板：`report.consume_*`、`report.error_logs_recent`、`maintenance.purge_old_logs`(参数 `cutoff_ms`，**DELETE 语句，传错单位会误删全部日志**) 等。
- 新建模板一律用语义明确的秒级入参名：`from_sec` / `cutoff_sec`（P1 `report.error_count_by_channel`、P3 新模板遵此）。
- **实现红线**：任何 handler 计算时间窗下界用 `time.Now().Unix() - 窗口秒数`，绝不用 `UnixMilli()`。maintenance purge 类 handler 必须有"传值为秒级"的断言测试。

## 10. UI 约定

- vanilla 内嵌 UI，零前端构建链。每页 HTML/CSS/JS 内嵌或 `/static/` 提供。
- 视觉层复用 `docs/superpowers/specs/mockups/` 下确认稿（见该目录 README）。
- 全站设计语言基线：`mockups/_skeleton.html`。
- 各页对应 mockup：channel→`channel.html`、balance→`balance.html`、modeltest→`modeltest.html`、logdegrade→`logdegrade.html`、dashboard→`dashboard.html`。
- mockup 是静态示意，真实字段口径以 spec 正文为准。

