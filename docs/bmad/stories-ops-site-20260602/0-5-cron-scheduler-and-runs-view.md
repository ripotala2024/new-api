---
storyKey: 0-5-cron-scheduler-and-runs-view
epic: 0
story: 5
title: cron 调度框架与运行状态视图
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-0.5
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/prd/prd-ops-site-20260602/addendum.md
  - ops-site/CLAUDE.md
  - docs/bmad/stories-ops-site-20260602/0-1-project-skeleton.md
  - docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md
  - docs/bmad/stories-ops-site-20260602/0-3-sqlexec-readonly-client.md
  - docs/bmad/stories-ops-site-20260602/0-4-adminclient-and-secret-store.md
  - ops-site/web/src/routes/__root.tsx
  - ops-site/internal/server/server.go
---

# Story 0.5: cron 调度框架与运行状态视图

Status: ready-for-dev

<!-- Validation 可选；建议进 dev-story 前用 validate-create-story 跑一遍质量检查。 -->

## Story

As a **运维成员**，
I want 一个统一的 cron 调度框架（基于 gocron v2 + Story 0.2 的 `cron_run_history` 表）— `internal/cron/` 提供 `RegisterJob(JobSpec)` 唯一入口；自动落 history、自动接 Story 0.7 告警分发器、提供失败阈值钩子 `AlertOnConsecutiveFailures(n)`；同时落地后端只读 API `GET /api/cron-runs?job_id=&limit=` + 前端 `/cron-status` 页（sidebar 之外的运维子页，URL 直达）展示所有已注册 job 的最近 N 次运行 + 最后一次错误，
so that 探活 / 错误聚合 / 余额 / 模型测试 / 月度自检 / 归档 6 类周期作业（W1-W7）共享同一调度器、可观测、可触发告警；任何 dev 私自起 `time.Ticker` / `go func() { for {} }` 都被铁律 3 + grep 静态扫描挡住；W0 PoC K4（dummy_tick 跑 5 次 + history 5 条 + OnError 不误触发）由本 story 兑现。

## Acceptance Criteria

> 复刻自 `epics.md#Story-0.5`（3 组 Given/When/Then），并按 W0 PoC K4 + 铁律 3 + Story 0.2 schema + Story 0.7 告警接入解耦拆得更细。每条都已映射到下方 Tasks。

1. **AC-1（统一注册入口 + JobSpec 契约 + 自动落 history）**
   - **Given** `ops-site/internal/cron/` 包提供 `RegisterJob(spec JobSpec) error`、`Start(ctx) error`、`Shutdown(ctx) error` 三个对外入口
   - **When** 上层调用 `cron.RegisterJob(JobSpec{Name, Schedule, Run, OnError})` 注册一个 job
   - **Then** `JobSpec` 字段严格按 architecture §Cron-注册 [Source: architecture.md L884-895]：`Name string`（全局唯一，与 `cron_run_history.job_id` 对齐）/ `Schedule string`（标准 5 字段 cron 表达式或 gocron `@every Xs` 形式）/ `Run func(ctx context.Context) error` / `OnError JobErrorHandler`（可选，默认 `nil`）/ `Timeout time.Duration`（可选，默认 `cfg.CronJobDefaultTimeoutSec * second`）
   - **And** Name 重复注册 → 返回 `ErrJobNameDuplicated`；Schedule 解析失败 → 返回 `ErrJobScheduleInvalid`；Run 为 nil → 返回 `ErrJobRunNil`（这三个全部 sentinel error 便于上层 `errors.Is`）
   - **And** 每次 job 触发：(a) 写 `cron_run_history` 一条 `status="running"` 记录，拿到 row id (b) 用 `context.WithTimeout` 包裹 `Run` (c) 完成后 update 同一 row：`finished_at=now() / status="success"|"fail" / err_msg=err.Error()|"")` (d) **不**新增第二条记录（同一次运行只写一条；start/finish 通过 update 完成；这是 Story 0.2 schema 设计的兑现路径）
   - **And** Run panic 由 `defer recover` 兜住 → status 写 `"fail"` + err_msg=`fmt.Sprintf("panic: %v", r)` + stack trace 前 1024 字节；不让一次 panic 拖垮调度器

2. **AC-2（OnError 失败阈值钩子 + 接 Story 0.7 告警分发器，但解耦）**
   - **Given** `cron.AlertOnConsecutiveFailures(n int) JobErrorHandler` 工厂函数
   - **When** 某 job 连续失败 ≥ n 次（默认 n=3，按 architecture §Cron-注册示例）
   - **Then** 钩子查 `cron_run_history` 最近 n 条 (按 `started_at DESC limit n`)，若全部 status=`fail` → 调用 `alert.Send(ctx, channels=alerter.DefaultChannels(), payload={job_name, last_err, fail_count}, dedup_key=fmt.Sprintf("cron-fail:%s", jobName))`；若任一为 success → 重置计数（不发告警）
   - **And** Story 0.7 alert 包未就绪时本 story 用 stub `internal/alert/stub.go` 实现 `alert.Send` 同名签名，输出到 stderr 一行 `[alert-stub] cron-fail job=<name> err=<msg>` 即返回 nil；Story 0.7 接入时仅替换实现、签名不变（与 Story 0.4 audit stub 同一模式）
   - **And** 阈值 `n` 通过 env `OPS_SITE_CRON_FAIL_THRESHOLD`（默认 3）可配；任一 job 也可在 `JobSpec.OnError` 处显式覆盖（如 `selfcheck` job 改为 `n=1` 立即告警）
   - **And** 钩子内部一切错误（查表失败 / alert.Send 失败）只 log 不 panic，避免一次告警失败拖垮调度器；alert.Send 失败的事实本身由 alert.Send 内部落 `alert_history` 处理，不需要本 story 再写一遍

3. **AC-3（gocron v2 调度器封装：Start / Shutdown / 时区 / 持久化策略）**
   - **Given** `internal/cron/scheduler.go` 内封装一个 package-level singleton `var s *gocron.Scheduler`
   - **When** `cron.Start(ctx)` 被 main.go 调用
   - **Then** singleton 通过 `gocron.NewScheduler(gocron.WithLocation(time.UTC), gocron.WithLogger(...), gocron.WithGlobalJobOptions(...))` 创建；时区**固定 UTC**（避免运维机器时区差异打乱定时；history 写入用 UTC，前端展示按浏览器本地时区转）
   - **And** `Start` 把累积的 `pendingSpecs []JobSpec`（`RegisterJob` 阶段先入队、`Start` 阶段一并加进 scheduler）逐个 `s.NewJob()`；启动失败 → 返回 error 让 main fail-fast；启动成功 → log 一行 `[cron] scheduler started, jobs=<n>`
   - **And** `Shutdown(ctx)` 调用 `s.Shutdown()` + 等待所有 in-flight job 在 `cfg.CronShutdownGracePeriodSec`（默认 30s）内完成；超时仍走 ctx.Done → 强制返回，将仍 running 的 history 行 status 留为 `"running"`（启动期由 reconcile 逻辑兜底，见 AC-7）
   - **And** **不**启用 gocron 的分布式锁 / DB 持久化（ops-site 是单实例进程，铁律 W0 PoC 期间不部署多副本）；future 多实例化是 V2 范围

4. **AC-4（cron job 列表初始 W0 PoC：仅 dummy_tick + 启动期注册流程）**
   - **Given** ops-site main.go 启动顺序（已被 Story 0.2 / 0.3 / 0.4 共同延展）
   - **When** 接入本 story
   - **Then** 在 `server.NewRouter` 之前、`schemaassert.Assert` 之后插入：
     1. `alert.Init(...)` — alert 包初始化（Story 0.7 未就绪 → 用 stub 的 Init）
     2. `cron.Init(db, alerter, cfg)` — 装配 scheduler；db 是 Story 0.2 落下的 opsdb；alerter 是 alert 包对外接口
     3. `cron.RegisterJob(JobSpec{Name: "dummy_tick", Schedule: "*/1 * * * *", Run: dummyTick.Run, OnError: cron.AlertOnConsecutiveFailures(cfg.CronFailThreshold)})` — W0 PoC 唯一 job；`dummyTick.Run` 在 `internal/cron/jobs/dummytick/` 下实现，仅 log 一行 `[dummy_tick] tick at <ts>` 然后返回 nil
     4. `cron.Start(ctx)` — 进入运行
   - **And** 启动日志 5 行（在 Story 0.2 的 4 行基础上 +1 行）：`config loaded` → `opsdb opened (applied=N)` → `schema-assert` → `cron started (jobs=1)` → `router ready` → `listening on :3001`
   - **And** **本 story 仅落 dummy_tick；其余 5 类业务 cron（probe / error_aggr / balance / selfcheck / archiver）由各自业务 epic 自己起 story 落地** — 避免越界（架构 §SOLID 单一职责 + Story 0.1 已确立的"渐进交付"原则 [Source: 0-1-project-skeleton.md Project-Structure-Notes]）

5. **AC-5（后端只读 API：GET /api/cron-runs）**
   - **Given** ops-site 后端
   - **When** 前端通过 `GET /api/cron-runs?job_id=<optional>&limit=<default 20>&offset=<default 0>` 请求
   - **Then** handler 在 `internal/handler/cron/runs.go`，service 在 `internal/service/cron/runs.go`，repo 复用 Story 0.2 的 `internal/repo/opsdb/cron_run_history.go`；查 `cron_run_history` 按 `started_at DESC LIMIT ? OFFSET ?` 返回 `{success, data: {items: [...], total: N, has_more: bool}}`（与主站 `gin.H` 包装 + ApiError 错误响应模式 [Source: controller/sql_exec.go writeSqlError] 严格一致，方便前端 axios interceptor 与主站统一）
   - **And** 列出所有已注册 job 的接口 `GET /api/cron-jobs`（无参）：返回 `{items: [{name, schedule, last_run_at, last_status, consecutive_failures}]}`；`consecutive_failures` 由 service 层在响应时实时算（按 history 倒序找第一个非 fail），避免独立维护计数器漂移
   - **And** 路由挂在 `/api` 下并复用 ops-site 自己的 `middleware.AuthRequired()`（Story 0.8 落地；本 story 用 stub `middleware/auth_stub.go` 占位，dev 模式 always-allow + log 一行 WARNING；Story 0.8 替换；与 Story 0.4 audit stub / Story 0.5 alert stub 同一解耦模式）

6. **AC-6（前端 /cron-status 页：sidebar 外子页 + 设计 token 复用）**
   - **Given** 前端 `ops-site/web/src/routes/_admin/cron-status.tsx`（按 architecture §Frontend-Routes [Source: architecture.md L612-628] 的 `_admin/*.tsx` sidebar 外子页约定，非主导航）
   - **When** 用户访问 `http://localhost:3001/cron-status`（URL 直达，sidebar 不出口）
   - **Then** 页面通过 TanStack Query 拉 `/api/cron-jobs` + `/api/cron-runs?limit=20`，渲染：
     - 顶部一行 summary：`<n> 个 job, <m> 个失败中`（失败中 = consecutive_failures >= 1）
     - 主表 TanStack Table：列 `Job 名 / Schedule / 上次运行 / 上次状态(badge) / 连续失败 / 操作（展开看 history 20 条）`
     - 展开行：嵌套表展示 `started_at / finished_at / duration_ms / status / err_msg`（err_msg 长文本默认 `<details>` 收起，避免破坏行高）
   - **And** 复用 Story 0.1 落下的 `web/src/styles/tokens.css` 设计 token（slate / blue 调色板 + 7 色 badge）；不引入新颜色 / 不直接 import @visactor 或 echarts（铁律 6）；表格走 TanStack Table，与其他页（channel / dashboard / token）一致
   - **And** 反馈走 `lib/notify.ts`（Toast）；不调 `window.alert`（铁律 8）；自动每 30s refetch（TanStack Query `refetchInterval`），但 tab 不在前台时停（`refetchIntervalInBackground: false`）

7. **AC-7（启动期 reconcile：把上次未完成的 history 行从 running 修为 fail）**
   - **Given** ops-site 上一次进程被 `kill -9` 或 OOM 强杀，`cron_run_history` 留下若干 `status="running"` 的孤儿行
   - **When** 本次进程 `cron.Start(ctx)` 启动
   - **Then** Start 第一步执行 reconcile：`UPDATE cron_run_history SET status='fail', err_msg='process exited before finish (reconciled)', finished_at=COALESCE(finished_at, started_at + interval) WHERE status='running'`；reconcile 影响行数 log 一行 `[cron] reconciled <n> orphan running rows`；这是单实例下唯一可靠的孤儿清理方式
   - **And** reconcile 失败 → main fail-fast；不允许 reconcile 失败仍启动（否则 cron-status 页出现永远是 running 的 ghost 行，严重混淆运维判断）

8. **AC-8（W0 PoC K4 单测 + 5 分钟集成冒烟）**
   - **Given** `internal/cron/scheduler_test.go`
   - **When** `cd ops-site && go test ./internal/cron/...`
   - **Then** 至少 7 个测试用例：
     1. `RegisterJob` 重名 → `ErrJobNameDuplicated`
     2. `RegisterJob` 非法 schedule → `ErrJobScheduleInvalid`
     3. `RegisterJob` Run nil → `ErrJobRunNil`
     4. happy path：注册 1 个 `Schedule="@every 100ms"` job，Start → sleep 350ms → Shutdown → 查 history 应有 ≥ 3 条 `success` + 0 条 `fail`（用 in-memory SQLite + ginkgo-style 表驱动）
     5. Run 返回 error → history 单条 `fail` + err_msg 与 error.Error() 一致
     6. Run panic → history 单条 `fail` + err_msg 含 `panic:` 前缀
     7. consecutive failures：连续 3 次 fail → `AlertOnConsecutiveFailures(3)` 钩子触发 alert.Send（用 mock alerter 验证调用）；第 4 次 success → 后续 fail 重新从 1 计
   - **And** 用例不依赖真实主站 / 真实 alert 通道；用 in-memory SQLite (`:memory:`) + mock alerter
   - **And** **集成冒烟**（W0 PoC K4 实测，dev-story 阶段执行人记录到 Completion Notes）：本机起 ops-site → 等 5 分钟 → `sqlite3 ./data/ops.db "SELECT count(*) FROM cron_run_history WHERE job_id='dummy_tick'"` 返回 5；`SELECT status, count(*) FROM cron_run_history WHERE job_id='dummy_tick' GROUP BY status` → `success | 5`；OnError 钩子日志（stderr）应**未**出现 `[alert-stub] cron-fail` —— K4 通过

## Tasks / Subtasks

> 每条任务标注覆盖的 AC 编号；完成顺序按列表执行；任一 task 编译失败必须先修再进下一项。

- [ ] **Task 1：cron 包骨架 + JobSpec / Errors 类型**（AC: 1, 2）
  - [ ] 1.1 在 `ops-site/internal/cron/` 下新增 5 个文件：`types.go`（JobSpec / JobErrorHandler / 内部 jobRecord） / `errors.go`（sentinel errors） / `scheduler.go`（Init / Start / Shutdown / RegisterJob / 全局 singleton） / `runner.go`（每次 Run 的包装：开 history 行 → withTimeout → recover → 写回 history） / `hooks.go`（`AlertOnConsecutiveFailures` 等内置钩子工厂）
  - [ ] 1.2 `types.go` 定义 `JobSpec{Name, Schedule, Run func(ctx) error, OnError JobErrorHandler, Timeout time.Duration}`；`JobErrorHandler` 签名 `func(ctx context.Context, jobName string, err error)`；额外定义内部 `type jobRecord struct{Spec JobSpec; lastID int64}` 用于 scheduler 状态
  - [ ] 1.3 `errors.go` 定义 sentinel：`ErrJobNameDuplicated` / `ErrJobScheduleInvalid` / `ErrJobRunNil` / `ErrSchedulerNotInited` / `ErrSchedulerAlreadyStarted`
  - [ ] 1.4 `scheduler.go` 落 package-level 变量 `var (mu sync.Mutex; pending []JobSpec; started atomic.Bool; sched gocron.Scheduler; deps Dependencies)`；`Init(db *gorm.DB, alerter alert.Alerter, cfg *config.Config)` 把依赖注进包级变量；`RegisterJob` 在 `started=false` 时入 pending、在 `started=true` 时直接加进 sched
  - [ ] 1.5 校验：`cd ops-site && go build ./internal/cron/...` 通过；`go vet ./internal/cron/...` 全绿；grep 静态扫描 `grep -rE 'time.Ticker|time.NewTicker' ops-site/internal/cron/` → 0 命中（cron 包内自己也不能用 ticker，要用 gocron）

- [ ] **Task 2：scheduler.Start / Shutdown + reconcile 启动逻辑**（AC: 3, 7）
  - [ ] 2.1 `scheduler.go` 实现 `Start(ctx context.Context) error`：(a) `started.CompareAndSwap(false, true)` 检测重入 (b) 跑 reconcile：`db.Exec("UPDATE cron_run_history SET status='fail', err_msg='process exited before finish (reconciled)', finished_at=COALESCE(finished_at, started_at) WHERE status='running'")` (c) `sched, err = gocron.NewScheduler(gocron.WithLocation(time.UTC))` (d) for spec in pending → `s.NewJob(gocron.CronJob(spec.Schedule, false), gocron.NewTask(wrappedRun(spec)))` (e) `sched.Start()` (f) log `[cron] scheduler started, jobs=<n>, reconciled=<m>`
  - [ ] 2.2 实现 `Shutdown(ctx context.Context) error`：(a) `sched.Shutdown()` (b) 等待 `cfg.CronShutdownGracePeriodSec` 或 ctx.Done (c) log 完成行
  - [ ] 2.3 实现 `wrappedRun(spec JobSpec) func()`：返回 gocron 真正调用的闭包；闭包内：(a) 开 history 行 `INSERT INTO cron_run_history(job_id, started_at, status) VALUES (?, NOW(), 'running') RETURNING id` 拿 lastID (b) `ctx, cancel := context.WithTimeout(context.Background(), spec.Timeout)` (c) `defer recover` 捕 panic (d) `err := spec.Run(ctx)` (e) update 同一 row：finished_at + status + err_msg (f) 若 err!=nil 且 spec.OnError!=nil → 异步 `go spec.OnError(ctx, spec.Name, err)`（不阻塞下次调度）
  - [ ] 2.4 校验：`cd ops-site && go test -race -run 'Test.*Start.*Shutdown' ./internal/cron/...` 通过

- [ ] **Task 3：AlertOnConsecutiveFailures 钩子 + alert stub**（AC: 2）
  - [ ] 3.1 `hooks.go` 实现 `func AlertOnConsecutiveFailures(threshold int) JobErrorHandler`：返回闭包；闭包内 (a) 查 `cron_run_history` 最近 threshold 条 `WHERE job_id=? ORDER BY started_at DESC LIMIT ?`(b) 全部 fail → 拼 payload `{job_name, last_err, fail_count: threshold}` + `dedup_key=fmt.Sprintf("cron-fail:%s", jobName)` → `deps.alerter.Send(ctx, alert.DefaultChannels(), payload, dedupKey)` (c) 其中任一 success → return（不发）
  - [ ] 3.2 在 `ops-site/internal/alert/` 下新增 `stub.go`：`type Alerter interface{ Send(ctx, channels, payload, dedupKey) error; Init(...) }` + 一个最小实现 `stubAlerter` 把 Send 输出到 stderr `[alert-stub] %s payload=%v` 然后返回 nil；同包内 `func DefaultChannels() []string { return []string{"stderr"} }`；这是 Story 0.7 占位，签名不变 — 与 Story 0.4 audit stub 同一模式
  - [ ] 3.3 校验：`cd ops-site && go test -race ./internal/cron/... -run 'TestAlertOnConsecutive'` 通过；同时 `grep -rE 'sonner|toast|alert' ops-site/internal/alert/stub.go` → 0（stub 自己不引前端反馈库）

- [ ] **Task 4：dummy_tick job + main.go 接入**（AC: 4）
  - [ ] 4.1 在 `ops-site/internal/cron/jobs/dummytick/` 下新增 `runner.go`：`func Run(ctx context.Context) error { common.SysLog(fmt.Sprintf("[dummy_tick] tick at %s", time.Now().Format(time.RFC3339))); return nil }`（用 ops-site 自己的 logger 或 stdlib log；本 story 不强制 logger 选型，参与 Story 0.5 后期再统一）
  - [ ] 4.2 修改 `cmd/ops-site/main.go`：在 `schemaassert.Assert` 之后、`server.NewRouter` 之前依次插入：`alert.Init(cfg)` → `cron.Init(db, alerter, cfg)` → `cron.RegisterJob(cron.JobSpec{Name: "dummy_tick", Schedule: "*/1 * * * *", Run: dummytick.Run, OnError: cron.AlertOnConsecutiveFailures(cfg.CronFailThreshold)})` → `cron.Start(ctx)`
  - [ ] 4.3 在 main.go 的 graceful shutdown 路径（`SIGTERM` / `SIGINT` 处理）追加 `cron.Shutdown(shutdownCtx)`（顺序：HTTP server 关 → cron 关 → opsdb 关；防止 cron 在 router 关后还在写 history 触发 use-of-closed-DB）
  - [ ] 4.4 校验：`cd ops-site && cp .env.example .env && go run ./cmd/ops-site` → 启动日志按 5 行格式出现；等 70 秒 → `sqlite3 ./data/ops.db "SELECT job_id, status FROM cron_run_history"` 返回 ≥ 1 条 `dummy_tick | success`

- [ ] **Task 5：repo + service + handler 三层落地（cron-runs / cron-jobs API）**（AC: 5）
  - [ ] 5.1 `ops-site/internal/repo/opsdb/cron_run_history.go` 在 Story 0.2 已落 model 基础上增加 3 个查询函数：`InsertRunning(ctx, jobID) (int64, error)` / `MarkFinished(ctx, id, status, errMsg, finishedAt) error` / `ListByJob(ctx, jobID, limit, offset) ([]CronRunHistory, int64 total, error)` / `ListAllRecent(ctx, limit, offset) ([]CronRunHistory, int64 total, error)` / `LatestPerJob(ctx) ([]struct{JobID, LastRunAt, LastStatus, ConsecutiveFailures}, error)` — 最后一个用窗口函数 `ROW_NUMBER() OVER (PARTITION BY job_id ORDER BY started_at DESC)` 实现（SQLite 3.25+ 支持）
  - [ ] 5.2 `ops-site/internal/service/cron/runs.go`：`ListRuns(ctx, jobID *string, limit, offset int) (...)` + `ListJobs(ctx) ([]JobSummary, error)`；JobSummary 含 `Name / Schedule / LastRunAt / LastStatus / ConsecutiveFailures`；schedule 字段从 `cron.Snapshot()`（新增导出函数，返回 `[]JobSpec` 不含 Run/OnError 函数指针）拼上
  - [ ] 5.3 `ops-site/internal/handler/cron/runs.go`：`func GET_Runs(c *gin.Context)` + `func GET_Jobs(c *gin.Context)`；响应封装走 `gin.H{"success": true, "data": ...}` 与 ops-site 自己的统一响应（参照 0-1 server.go 的 `/health` 风格）；错误用 `gin.H{"success": false, "code": "...", "message": "..."}` 与主站 sql_exec 错误响应同结构 [Source: controller/sql_exec.go writeSqlError]
  - [ ] 5.4 在 `internal/server/server.go` 注册路由：`apiGroup := r.Group("/api"); apiGroup.Use(middleware.AuthRequired()); apiGroup.GET("/cron-runs", cron_handler.GET_Runs); apiGroup.GET("/cron-jobs", cron_handler.GET_Jobs)`；`middleware.AuthRequired` 当前用 stub（dev 模式 always-allow + 打 WARNING）
  - [ ] 5.5 校验：`cd ops-site && go run ./cmd/ops-site` → `curl http://localhost:3001/api/cron-jobs | jq` 返回 `{success: true, data: {items: [{name: "dummy_tick", ...}]}}`；`curl 'http://localhost:3001/api/cron-runs?limit=5' | jq` 返回 5 条 history

- [ ] **Task 6：前端 /cron-status 页**（AC: 6）
  - [ ] 6.1 在 `ops-site/web/src/routes/` 下新增 `_admin/` 子目录（首次出现），落 `_admin/cron-status.tsx`；TanStack Router 自动识别 `_admin` layout group（不参与 sidebar 导航，URL `/cron-status` 直达）
  - [ ] 6.2 在 `web/src/features/` 下新增 `cron/` 子目录，落 `api.ts`（封装 `fetchCronJobs` / `fetchCronRuns`） / `components/JobsTable.tsx`（TanStack Table，列定义按 AC-6 6 列） / `components/RunsRow.tsx`（嵌套展开行，复用 `<details>` for err_msg）
  - [ ] 6.3 路由 `_admin/cron-status.tsx` 顶层用 useQueryClient 配 `refetchInterval: 30000` + `refetchIntervalInBackground: false`；首屏顶部一行 summary（用 lucide-react `<Activity/>` `<AlertCircle/>` 图标）+ 主表
  - [ ] 6.4 错误反馈走 `lib/notify.ts`（Story 0.1 已落骨架 — 若未落则补一个最小 `notify.error(msg)` 输出到一个固定挂载点的 div + setTimeout 自动消失，先解锁本 story）
  - [ ] 6.5 校验：`cd ops-site/web && bun run dev` → 访问 `http://localhost:3001/cron-status`（dev server proxy 到后端） → 看到 `dummy_tick` 行 + 上次运行时间 + Status badge `success`；故意停 ops-site 进程几分钟再重启 → 页面应仍能渲染（not crash）

- [ ] **Task 7：单测 + 集成冒烟**（AC: 8）
  - [ ] 7.1 写 `internal/cron/scheduler_test.go`：覆盖 AC-8 的 7 个用例；用例 4-7 用 in-memory SQLite (`gorm.Open(sqlite.Open(":memory:"), ...)`) + 手动跑 baseline migration 建 cron_run_history 表；用例 7 用 mock alerter（`type mockAlerter struct{ called atomic.Int32 }`）验证调用次数与 dedupKey 正确
  - [ ] 7.2 写 `internal/cron/runner_test.go`：覆盖 panic recover 路径 + 超时路径（Run 故意 sleep 比 Timeout 长）
  - [ ] 7.3 校验：`cd ops-site && go test -race -count=1 ./internal/cron/...` 全绿；总用例数 ≥ 7
  - [ ] 7.4 集成冒烟（手动，落到 dev-story Completion Notes）：本机启动 ops-site 5 分钟 → 上面 AC-8 SQL 验证 5 条 + status=success + 无 alert-stub 输出 → W0 PoC K4 通过

- [ ] **Task 8：grep 静态扫描脚本（铁律 3）**（AC: 1）
  - [ ] 8.1 写 `ops-site/scripts/check_no_ticker.sh`（`set -euo pipefail`）：`grep -rEn 'time\.NewTicker|time\.Tick\(' --include='*.go' ops-site/cmd ops-site/internal | grep -v '_test.go' | grep -v 'internal/cron/' | { ! grep . ; }` — 命中即非 0 退出（cron 包内自己也禁用 ticker；测试文件可以用）
  - [ ] 8.2 把 `bash scripts/check_no_ticker.sh` 接进 Story 0.2 已落的 `ops-site/scripts/build.sh` 顶部检查序列（与 `check_no_automigrate.sh` 排在一起，build 前一并校验）
  - [ ] 8.3 校验：执行脚本退出码 0；故意在 `internal/handler/cron/runs.go` 加一行 `time.NewTicker(time.Second)` 后再跑 → 退出码非 0

- [ ] **Task 9：env / config / .env.example 增量**（AC: 2, 3, 7）
  - [ ] 9.1 修改 `ops-site/internal/config/config.go`：`Config` struct 新增字段 `CronFailThreshold int`（默认 3）/ `CronJobDefaultTimeoutSec int`（默认 60） / `CronShutdownGracePeriodSec int`（默认 30）；通过 `getEnvInt` 读 `OPS_SITE_CRON_FAIL_THRESHOLD` / `OPS_SITE_CRON_JOB_DEFAULT_TIMEOUT_SEC` / `OPS_SITE_CRON_SHUTDOWN_GRACE_SEC`
  - [ ] 9.2 `ops-site/.env.example` 追加 3 行（含注释）；`ops-site/CLAUDE.md`「关键 env 变量」段也追加 3 行同步（与 0-3/0-4 一致的同步原则）
  - [ ] 9.3 校验：`grep -E "CRON_FAIL_THRESHOLD|CRON_JOB_DEFAULT_TIMEOUT|CRON_SHUTDOWN_GRACE" ops-site/.env.example ops-site/CLAUDE.md` 各命中 1 行

## Dev Notes

### 架构守则（必须遵守）

- **铁律 3：禁止 `time.NewTicker` / `go func() { for {} }` 私自跑周期**[Source: ops-site/CLAUDE.md L82-83 + architecture.md L866]：所有周期必须 `cron.RegisterJob`；本 story 同时通过 grep 静态扫描脚本兜底，确保后续 dev 不能误用
- **JobSpec 字段命名锁死**[Source: architecture.md §Cron-注册 L884-895]：`Name / Schedule / Run / OnError`，与 history 表 `job_id` 字段对齐（`Name == job_id`，避免运维查 history 时 join 困难）
- **Story 0.6（audit）/ 0.7（alert）解耦推进**：本 story **不阻塞** Story 0.7；`internal/alert/stub.go` 用 stub 占位，签名不变，Story 0.7 接入时仅替换实现 — 与 Story 0.4 audit stub 同一解耦设计模式
- **时区固定 UTC**：cron schedule 计算用 UTC，避免运维机器时区差异打乱定时；history 写 UTC，前端按浏览器时区转
- **历史不归档归 Story 7.1 管**：本 story **不**实现 90 天滚动归档（虽然 schema 表名叫 `cron_run_history` 已被 Story 7.1 识别为归档目标）；归档由独立 archiver job 负责，避免 cron 包自污染
- **arch §FR-20**[Source: architecture.md L360]：本 story 是 FR-20「cron 运行历史可视化」唯一交付路径；未来增加新 cron 时不需要再写新前端页，只需 RegisterJob 即可在 /cron-status 自动出现 — 这是 CC-2「统一 cron 框架」的运维杠杆

### gocron v2 API 速查（本 story 权威源）

```go
// 包路径
import "github.com/go-co-op/gocron/v2"

// Scheduler 创建
sched, err := gocron.NewScheduler(
    gocron.WithLocation(time.UTC),
    gocron.WithLogger(gocron.NewLogger(gocron.LogLevelInfo)),
)

// 注册 cron 表达式 job
job, err := sched.NewJob(
    gocron.CronJob(
        "*/1 * * * *", // 标准 5 字段 cron 表达式
        false,         // withSeconds = false（与主站 cron 表达式一致）
    ),
    gocron.NewTask(func() { /* 闭包 */ }),
)

// 注册 @every 形式
job, err := sched.NewJob(
    gocron.DurationJob(100*time.Millisecond),
    gocron.NewTask(func() { /* ... */ }),
)

// 启动 / 关闭
sched.Start()
sched.Shutdown() // 等待 in-flight job 完成（无内置超时，需调用方 ctx 兜底）
```

> **注意**：gocron v2 没有内置 `WithEventListeners` 全局失败钩子；事件监听是 per-job 的 `JobOption`：`gocron.WithEventListeners(gocron.AfterJobRunsWithError(handler))`。本 story 的 `JobSpec.OnError` 在 `wrappedRun` 闭包内自己调用，不依赖 gocron 的事件总线 — 这是为了支持 panic recover + history 写入与 OnError 回调的精确编排，gocron 内置事件总线不够灵活。

### history 行三种状态机

```
RegisterJob → Start
                 ↓
           [启动 reconcile: running → fail]
                 ↓
           gocron tick
                 ↓
           wrappedRun:
              INSERT (status=running) → got id
                 ↓
              spec.Run(ctx) ─┬─ ok → UPDATE (success, finished_at, err_msg='')
                            ├─ err → UPDATE (fail, finished_at, err_msg=err.Error())
                            └─ panic → UPDATE (fail, finished_at, err_msg='panic: ...')
                 ↓
           OnError 钩子 (异步, 不阻塞下次 tick)
                 ↓
           AlertOnConsecutiveFailures: 查最近 N 条 history → all fail → alert.Send
```

> **不变量**：每次 Run 触发**只**写 1 行 history（先 INSERT 再 UPDATE），不写两行 — 简化运维 SQL 查询，且 reconcile 时 `WHERE status='running'` 是唯一干净判据。

### Story 0.6 / 0.7 接入点

```
[本 story 落地]
    cron.AlertOnConsecutiveFailures(3) → alert.Send(stub)  ← stub 输出到 stderr
                                          ↑
[Story 0.7 接入]
    alert.Send(real) → 钉钉 + 邮件 + webhook + dedup 滑动窗口

[Story 0.6 接入]（不影响本 story）
    cron 内部不直接写 audit_log；audit 是 adminclient 内部的事（Story 0.4）；
    cron 仅写 cron_run_history。

[main.go 启动顺序最终态]
    config.Load
    → opsdb.Open + Migrate
    → secret.Init (Story 0.4)
    → audit.Init (Story 0.6, 现 stub)
    → schemaassert.Assert (Story 0.2 / 0.3)
    → adminclient.Init (Story 0.4)
    → alert.Init (Story 0.7, 现 stub)        ← 本 story 引入
    → cron.Init + RegisterJob + Start          ← 本 story 引入
    → server.NewRouter + Run
```

### 后端 API 响应契约速查

```json
// GET /api/cron-jobs
{
  "success": true,
  "data": {
    "items": [
      {
        "name": "dummy_tick",
        "schedule": "*/1 * * * *",
        "last_run_at": "2026-06-02T08:00:00Z",
        "last_status": "success",
        "consecutive_failures": 0
      }
    ]
  }
}

// GET /api/cron-runs?job_id=dummy_tick&limit=20&offset=0
{
  "success": true,
  "data": {
    "items": [
      {
        "id": 1,
        "job_id": "dummy_tick",
        "started_at": "2026-06-02T08:00:00Z",
        "finished_at": "2026-06-02T08:00:00.123Z",
        "status": "success",
        "err_msg": ""
      }
    ],
    "total": 5,
    "has_more": false
  }
}
```

### W0 PoC K4 通过判据

| 判据 | 验证命令 | 期望值 |
|---|---|---|
| dummy_tick 每分钟跑 1 次 | `sqlite3 ./data/ops.db "SELECT count(*) FROM cron_run_history WHERE job_id='dummy_tick'"` | 5 分钟内 ≥ 5 |
| 全部成功 | `sqlite3 ./data/ops.db "SELECT status, count(*) FROM cron_run_history WHERE job_id='dummy_tick' GROUP BY status"` | `success | 5` |
| OnError 未误触发 | `grep '\[alert-stub\] cron-fail' ops-site.log` | 0 行 |
| Reconcile 兜底 | kill -9 ops-site → 重启 → `SELECT count(*) FROM cron_run_history WHERE status='running' AND job_id='dummy_tick'` | 0 |

### 测试标准

- 后端：单测覆盖 ≥ 7 个用例（AC-8）；in-memory SQLite + mock alerter，零外部依赖
- 前端：本 story 不强制单测（沿用 0-1 标准 — 前端 unit test 由各业务 epic 自己起；E2E 走 W0 集成冒烟）
- 集成：W0 PoC K4 实测落到 dev-story Completion Notes，含 SQL 验证截图或 stdout

### Project Structure Notes

- 顶层 `internal/cron/` 是**调度器**（CC-2 单点），与 `internal/cron/jobs/<name>/runner.go` 是**业务 job**（每 epic 自有）解耦；本 story 仅落 `dummytick` 一个 job 当冒烟样本，其他 job 由 W1+ 各自负责
- `internal/alert/stub.go` 是 Story 0.7 的占位实现；同包同签名替换路径与 Story 0.4 `internal/audit/stub.go` 完全一致 — 两个 stub 在 dev-story 的 File List 里要明确标注 `// stub: replaced by Story 0.X`
- 前端 `_admin/` 路由目录是首次出现；该目录不参与 sidebar 主导航（架构 §Frontend-Routes 明文）；后续 Story 0.6（audit）+ Story 0.7（alert-config）也落 `_admin/audit.tsx` + `_admin/alert.tsx`

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-0.5]（3 组 Given/When/Then 来源）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#Cron-Registration-CC-2]（JobSpec 字段命名 + RegisterJob 标准代码模板，行 884-895）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#Tech-Stack]（gocron v2 选型理由，行 176-184）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#Frontend-Routes]（`_admin/*.tsx` sidebar 外子页约定，行 612-628）
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#FR-20]（cron 运行历史可视化）
- [Source: ops-site/CLAUDE.md L82-83]（铁律 3 + 项目骨架速查 `internal/cron/`）
- [Source: docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md#12-表字段最小骨架]（cron_run_history schema：`job_id / started_at / finished_at / status / err_msg`，本 story 直接复用此 schema，不改字段）
- [Source: docs/bmad/stories-ops-site-20260602/0-4-adminclient-and-secret-store.md#架构守则]（Story 0.6 audit stub 解耦模式 — 本 story alert stub 完全照搬此模式）
- [Source: ops-site/web/src/routes/__root.tsx]（Story 0.1 三段布局；本 story 的 `_admin/cron-status.tsx` 仍然走 root layout，sidebar 不出口的实现是 TanStack Router pathless layout）
- [Source: gocron v2 docs https://github.com/go-co-op/gocron]（API 速查 — dev-story 阶段对照官方 README 与本 story Dev Notes 中速查节核对）

## Dev Agent Record

### Agent Model Used

Claude Opus 4.7 (claude-opus-4-8[1m]) + Claude Sonnet 4.6（子代理）

### Debug Log References

- `/tmp/ops-smoke.log` — W0 PoC K4 冒烟运行日志

### Completion Notes List

**实现差异与决策：**

1. **gocron `@every` 语法支持**：计划中 scheduler 只处理标准 5 字段 cron，但单测需要 `@every 100ms` 才能在毫秒级验证。在 `scheduler.go` 中增加了前缀检测，`@every Xs` 路由到 `gocron.DurationJob`，标准表达式走 `gocron.CronJob`。这使得 `JobSpec.Schedule` 同时支持两种格式。

2. **nil interface panic 修复**：原 `main.go` 将 nil `*sqlexecclient.Client` 直接赋给 `schemaassert.SqlExecutor` 接口，产生非 nil interface 包裹 nil 指针，导致 dev 模式启动 panic。修复为显式 nil 检查后再赋值（`fix(0.5): fix nil interface panic in schemaassert when no admin token`）。这是 Go 经典 nil interface 陷阱，后续 story 如有类似模式需注意。

3. **common.Marshal 替换 encoding/json**：hooks.go 中按主站 CLAUDE.md Rule 1，JSON marshal 调用换为 `common.Marshal`（`github.com/QuantumNous/new-api/common`）。

4. **SQLite in-memory 测试配置**：单测改用 `file::memory:?cache=shared` 替代 `:memory:`，保证多 goroutine（wrappedRun 异步写入）共享同一 DB 连接，避免竞态。

5. **前端路由 routeTree.gen.ts**：TanStack Router 文件系统路由在 `_admin/cron-status.tsx` 创建后需要更新 `routeTree.gen.ts` 才能让 `createFileRoute('/_admin/cron-status')` 通过 TS 类型检查。已手动补入路由映射。

**后续 story 注意事项：**
- Story 0.7 接入告警：仅替换 `internal/alert/stub.go` 中 `New()` 函数的实现，`Alerter` 接口签名不变
- 新业务 job（probe/balance 等）：只需 `cron.RegisterJob` 一行，不需要修改调度器本身
- `/cron-status` 页的 sidebar 入口：由后续 dashboard story 统一规划，本 story 已预留 URL 直达

**W0 PoC K4 集成冒烟（2026-06-03 07:32~07:38 UTC+8）：**

| 判据 | 验证命令 | 实测结果 |
|---|---|---|
| dummy_tick 每分钟跑 1 次 | `SELECT count(*) FROM cron_run_history WHERE job_id='dummy_tick'` | **6**（5 分钟内 ✅）|
| 全部成功 | `SELECT status, count(*) ... GROUP BY status` | **success \| 6 ✅** |
| OnError 未误触发 | `grep '[alert-stub]' /tmp/ops-smoke.log` | **0 行 ✅** |
| Reconcile 兜底 | 重启后 `WHERE status='running'` | **0 行 ✅**（reconciled=0 启动日志）|

**K4: PASS** — 2026-06-03

### File List

**新建文件：**
- `ops-site/internal/alert/types.go`
- `ops-site/internal/alert/stub.go`
- `ops-site/internal/cron/types.go`
- `ops-site/internal/cron/errors.go`
- `ops-site/internal/cron/runner.go`
- `ops-site/internal/cron/scheduler.go`
- `ops-site/internal/cron/hooks.go`
- `ops-site/internal/cron/jobs/dummytick/runner.go`
- `ops-site/internal/cron/scheduler_test.go`
- `ops-site/internal/cron/runner_test.go`
- `ops-site/internal/repo/opsdb/cron_repo.go`
- `ops-site/internal/service/cron/runs.go`
- `ops-site/internal/handler/cron/runs.go`
- `ops-site/scripts/check_no_ticker.sh`
- `ops-site/web/src/features/cron/types.ts`
- `ops-site/web/src/features/cron/api.ts`
- `ops-site/web/src/features/cron/components/JobsTable.tsx`
- `ops-site/web/src/features/cron/components/RunsRow.tsx`
- `ops-site/web/src/lib/notify.ts`
- `ops-site/web/src/routes/_admin/cron-status.tsx`

**修改文件：**
- `ops-site/go.mod` / `go.sum`（引入 gocron v2）
- `ops-site/internal/config/config.go`（4 个 cron 字段）
- `ops-site/internal/server/server.go`（NewRouter 接收 db，注册 /api/cron-* 路由）
- `ops-site/cmd/ops-site/main.go`（接入 alert+cron，graceful shutdown，nil interface 修复）
- `ops-site/.env.example`（4 行 cron 注释）
- `ops-site/CLAUDE.md`（关键 env 变量同步）
- `ops-site/scripts/build.sh`（接入 check_no_ticker.sh）
- `ops-site/web/src/routeTree.gen.ts`（补入 _admin/cron-status 路由映射）
