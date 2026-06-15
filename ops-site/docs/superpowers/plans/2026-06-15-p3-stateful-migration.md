# P3 有状态迁移 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把余额监控、日志驱动降级、钉钉告警、渠道健康总览（多维分析）四个有状态功能落地为自包含 Feature——各带命名空间分库 SQLite + interval job，行为与 `internal/_legacy` 窗口判定/阈值去重严格一致。

**Architecture:** 沿用 P1/P2 feature 范式（`feature.go` 实现 `shell.Feature`、`handler.go` 透传、`ui.go`+`go:embed` 内嵌 vanilla UI、`*_test.go`）。有状态部分额外实现 `Migrations()`（本地表 DDL）+ `Jobs()`（interval-only 后台任务）：job 内用 `Deps.Upstream(station)` 读主站日志/渠道、`Deps.LocalDB(ns)` 读写本地分库、`Deps.Notify` 推钉钉，前台页面只读本地库。logdegrade 规则引擎、balance 阈值去重的判定算法从 `_legacy` 逐行对照搬移（不可简化），并配对照边界用例锁定行为。

**Tech Stack:** Go (net/http.ServeMux), SQLite (分库, driver `sqlite`/glebarez 纯 Go), interval jobs, 钉钉 webhook

**依赖:** P0 外壳（`shell.Feature`/`Deps`/`Router`/`Upstream`/`jobs.Scheduler`/`notify.DingTalk`/`station.Registry`/`localstore.LocalDB` 就绪）；P1 channel 范式（薄客户端样板、`channels_list_all` 已挂）
**共享契约:** 见 `docs/superpowers/plans/_shared-contract.md`（命名空间 §5、SQL 模板 §6、对照 _legacy 强制要求 §7）

---

## 关键口径校准（实现前必读，来自主站代码核实）

> 以下口径已在主站 `/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api` 源码核实，与 spec 个别注释冲突处以此为准（已在 §风险 列出）。

| 项 | 核实结论 | 来源 |
|---|---|---|
| `logs.created_at` 单位 | **秒级 Unix**（`time.Now().Unix()`），**不是毫秒** | `common/utils.go:261` `GetTimestamp`；`model/log.go:22,84` |
| 金额换算 | `USD = quota / 500000`（`QuotaPerUnit = 500*1000.0`） | `common/constants.go:62` |
| 日志类型 | `LogTypeConsume = 2`、`LogTypeError = 5` | `model/log.go:47,50` |
| 缓存 token JSON key | `cache_tokens`、`cache_creation_tokens`、`cache_creation_tokens_5m`、`cache_creation_tokens_1h`（落在 `logs.Other` JSON 字符串） | `service/log_info_generate.go:42,244,247,251` |
| logs 维度列 | `channel_id`/`channel_name`/`user_id`/`username`/`token_id`/`token_name`/`model_name`/`group`/`quota`/`prompt_tokens`/`completion_tokens` | `model/log.go` |
| LocalDB 句柄类型 | `*sql.DB`（`database/sql`，**非 GORM**）；driver 名 `sqlite` | P0 契约 §2 + localstore.go |
| 内存测试 DSN | `file::memory:?cache=shared`（契约 §7） | _shared-contract.md:111 |

**`@param` 占位符语法**：主站 SQL 模板用 `@name` 占位（见 `model/sql_template_seed.go`），`SQLExec(ctx, name, params)` 的 `params map[string]any` 键名与 `@name` 对应。

---

## File Structure

P3 共四个 feature 目录 + 主站新增两条 SQL 模板 seed。所有新代码在 `internal/feature/`，不依赖 `internal/_legacy`（仅对照算法）。

```
ops-site/
├── internal/feature/
│   ├── balance/                         # 余额监控（有状态）
│   │   ├── feature.go                   # type feature; ID()="balance"; Title()="余额监控"; Mount/Jobs/Migrations
│   │   ├── migrations.go                # balance_target / balance_history / balance_daily DDL（[]string）
│   │   ├── store.go                     # database/sql CRUD：target 增删改查 / history 写入清理 / daily 聚合
│   │   ├── provider.go                  # 查余额客户端（移植 legacy providerclient，按 target.SK 直连被监控站）
│   │   ├── consume.go                   # 消耗计算（充值跳变分段累加，只计下降段）—— 对照 _legacy
│   │   ├── poll_job.go                  # 5min 采集 job：遍历 target → 查余额 → 写 history → 阈值去重告警
│   │   ├── daily_job.go                 # 日聚合 job：当日 history → balance_daily；history 过期(7d)清理
│   │   ├── handler.go                   # /f/balance/ API：list / target CRUD / 展开趋势 / 测试连接
│   │   ├── ui.go                        # //go:embed ui/index.html
│   │   ├── ui/index.html                # 列表+表头排序+点行展开(KPI/柱图/曲线)+增删改弹窗（参考 balance.html）
│   │   ├── store_test.go                # 内存 SQLite CRUD + history 清理 + daily 聚合
│   │   ├── consume_test.go              # 充值跳变分段累加对照用例（黄金用例）
│   │   ├── dedup_test.go                # 阈值去重/状态跳变对照 _legacy（黄金用例）
│   │   └── poll_job_test.go             # job Run：mock provider + 内存库，验证写库+告警触发
│   ├── logdegrade/                      # 日志驱动降级（有状态，原 probe+degradation 改造）
│   │   ├── feature.go                   # ID()="logdegrade"; Title()="日志降级"; Mount/Jobs/Migrations
│   │   ├── migrations.go                # degradation_rule / degradation_event DDL（[]string）
│   │   ├── model.go                     # Rule/Event 结构 + Action 常量 + ConfigJSON 过滤结构
│   │   ├── store.go                     # database/sql：rule CRUD / event 写入查询
│   │   ├── evaluator.go                 # 规则引擎：consecutive_fail + window_fail_count（逐行对照 _legacy）
│   │   ├── filter.go                    # ConfigJSON 错误码/内容关键词过滤（本期增强）
│   │   ├── degrade_job.go               # interval job：query 错误日志 → 过滤 → 判定 → 命中按 action 执行 → 钉钉
│   │   ├── handler.go                   # /f/logdegrade/ API：rule CRUD / 规则解读 / 最近命中事件
│   │   ├── ui.go                        # //go:embed ui/index.html
│   │   ├── ui/index.html                # banner+规则列表+卡片式二选一弹窗+实时规则解读+命中事件表（参考 logdegrade.html）
│   │   ├── store_test.go                # 内存 SQLite rule/event CRUD
│   │   ├── evaluator_consecutive_test.go# consecutive_fail 对照 _legacy（黄金用例）
│   │   ├── evaluator_window_test.go     # window_fail_count 对照 _legacy（黄金用例）
│   │   ├── filter_test.go               # ConfigJSON 过滤边界
│   │   └── degrade_job_test.go          # job Run：mock 上游错误日志 + 内存库，验证命中→禁用→告警
│   ├── alert/                           # 钉钉告警（薄横切，封装 Deps.Notify 为业务语义）
│   │   ├── alert.go                      # Markdown 模板构造：余额告警 / 降级命中（共享给 balance/logdegrade）
│   │   ├── feature.go                    # ID()="alert"; Title()="告警通知"; 仅一个测试发送页（可选）
│   │   ├── ui.go / ui/index.html         # 测试发送 + 当前 webhook 配置只读展示
│   │   └── alert_test.go                 # Markdown 渲染 + mock Notify.Send 调用断言
│   └── dashboard/                        # 渠道健康总览（多维分析，有状态预聚合）
│       ├── feature.go                    # ID()="dashboard"; Title()="健康总览"; Mount/Jobs/Migrations
│       ├── migrations.go                 # analytics_daily DDL（全维度组合，命名空间 analytics）
│       ├── store.go                      # database/sql：analytics_daily upsert + 多维聚合查询
│       ├── agg_job.go                    # 按天增量 query 主站 logs → 解析 Other JSON → upsert analytics_daily
│       ├── otherjson.go                  # 解析 logs.Other JSON（cache_tokens 等），派生指标
│       ├── handler.go                    # /f/dashboard/ API：KPI / 健康摘要 / 五维聚合 / 下钻 / 当天增量拼接
│       ├── ui.go                         # //go:embed ui/index.html
│       ├── ui/index.html                 # 统一过滤+KPI+健康摘要三卡+五维tab+多指标+下钻（参考 dashboard.html）
│       ├── store_test.go                 # 内存 SQLite：upsert 幂等 + 多维聚合 SQL 正确性
│       ├── otherjson_test.go             # Other JSON 解析 + 缓存派生指标
│       └── agg_job_test.go               # job Run：mock 上游 logs → 验证 analytics_daily 落库正确
└── (主站) model/sql_template_seed.go     # 新增 report.error_logs_recent 的 channel_id 入参 + analytics.logs_daily_agg
```

**Feature 注册**：四个 feature 各导出 `New() shell.Feature`，在外壳 feature 注册表登记，受 `OPS_FEATURES` 开关控制（与 P1/P2 一致，本计划 Task 末尾步骤登记）。

---

## 执行顺序

依契约 §8 与 spec §11 P3 顺序：**模板 seed → balance → logdegrade → alert → dashboard**。alert 的 Markdown 构造被 balance/logdegrade job 复用，故 alert.go 的 Markdown 函数随 balance Task 先落最小版，alert Task 收口为独立测试页 + 统一断言。dashboard 依赖 logdegrade 的 `degradation_event` + balance 的告警状态做健康摘要，故放最后。

---

## Task 0: 主站新增/扩展 SQL 模板（部署前置）

**Files:**
- Modify: `/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/model/sql_template_seed.go`

logdegrade job 读错误日志需带 `channel_id` 过滤（现 `report.error_logs_recent` 无此入参）；dashboard 预聚合需按天增量拉 logs。两条都只 query、MinRole 10。**注意 `created_at` 是秒级**，但既有模板入参统一命名 `cutoff_ms` 并按毫秒语义——为与既有模板一致、避免调用方混淆，新模板入参显式命名 `cutoff_sec` 并在 Description 标注单位（见风险 R1）。

- [ ] **Step 1: 扩展 `report.error_logs_recent` 增加可选 `channel_id` 过滤**
  在 `sqlTemplateSeedItems()` 中将该模板 `SqlText` 改为带可选 channel 过滤（`@channel_id = 0 OR channel_id = @channel_id`），`ParamsSchema` 增加 `channel_id`（int，可选，default 0）。保持向后兼容（默认 0 = 不过滤，行为同原模板）：
  ```go
  {
      Name: "report.error_logs_recent",
      DbOp: "query",
      SqlText: "SELECT id, created_at, user_id, username, channel_id, channel_name, model_name, content " +
          "FROM logs WHERE type = 5 AND created_at >= @cutoff_sec " +
          "AND (@channel_id = 0 OR channel_id = @channel_id) " +
          "ORDER BY created_at DESC LIMIT @n",
      ParamsSchema: `[
          {"name":"cutoff_sec","type":"int64","required":true},
          {"name":"channel_id","type":"int","required":false,"default":0},
          {"name":"n","type":"int","required":false,"default":100,"min":1,"max":1000}
      ]`,
      Description: "最近错误日志（type=5），channel_id=0 不过滤；cutoff_sec 为秒级 unix",
      MinRole:     10,
      Enabled:     true,
      MaxRows:     1000,
      TimeoutMs:   3000,
  }
  ```
  > 注：原模板入参名为 `cutoff_ms`。若主站已部署旧模板，`SeedSqlTemplates` 用 `OnConflict{DoNothing}` 不覆盖——须由 `templates-ensure` 升级或手动更新该模板。本步同时在计划交付说明里标注"换名 cutoff_sec 需 templates-ensure 重新注入"。

- [ ] **Step 2: 新增 `analytics.logs_daily_agg`（dashboard 预聚合按天增量拉取）**
  全维度组合聚合，一次拉一天区间 `[from_sec, to_sec)`，按 `channel_id/user_id/token_id/model_name` 分组，同时聚合消费(type=2)与错误(type=5)。缓存 token 在 `Other` JSON 中，SQL 层无法跨库解析 JSON（SQLite/MySQL/PG 语法不一），故**只在 SQL 层聚合标量列，缓存 token 由 ops-site 侧二次 query 明细或在 agg_job 中按需补**（见 Task dashboard 设计决策 D-DASH-1）。本模板产出标量聚合：
  ```go
  {
      Name: "analytics.logs_daily_agg",
      DbOp: "query",
      SqlText: "SELECT channel_id, channel_name, user_id, username, token_id, token_name, model_name, " +
          "SUM(CASE WHEN type = 2 THEN quota ELSE 0 END) AS quota, " +
          "SUM(CASE WHEN type = 2 THEN 1 ELSE 0 END) AS consume_count, " +
          "SUM(CASE WHEN type = 5 THEN 1 ELSE 0 END) AS error_count, " +
          "SUM(CASE WHEN type = 2 THEN prompt_tokens ELSE 0 END) AS prompt_tokens, " +
          "SUM(CASE WHEN type = 2 THEN completion_tokens ELSE 0 END) AS completion_tokens " +
          "FROM logs WHERE created_at >= @from_sec AND created_at < @to_sec " +
          "AND type IN (2, 5) " +
          "GROUP BY channel_id, channel_name, user_id, username, token_id, token_name, model_name",
      ParamsSchema: `[
          {"name":"from_sec","type":"int64","required":true},
          {"name":"to_sec","type":"int64","required":true}
      ]`,
      Description: "按天增量拉 logs 全维度组合聚合（type 2消费/5错误），from/to 为秒级 unix 左闭右开",
      MinRole:     10,
      Enabled:     true,
      MaxRows:     100000,
      TimeoutMs:   30000,
  }
  ```
  > 缓存 token 明细：需额外模板 `analytics.cache_tokens_by_dim` 或在 agg_job 解析 Other（见 Task dashboard）。本 Task 先落标量聚合模板，缓存补充模板在 dashboard Task 内 seed（同文件追加）。

- [ ] **Step 3: 验证 seed 不破坏既有**
  ```bash
  cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./... && go vet ./model/...
  ```
  确认 `sqlTemplateSeedItems()` 返回切片编译通过、JSON ParamsSchema 合法。commit：`feat(ops-site): seed logdegrade/analytics SQL templates`（注：本 commit 落在主站仓库，非 ops-site module）。

---

# 功能组 A：balance 余额监控（有状态）

> spec §7.3。监控对象是一批**被监控的 newapi 站点**（与"主站 station"不同概念，数量多动态增删，SK 本地明文存）。命名空间 `balance`，文件 `data/balance.db`。三张表：`balance_target`（登记表）/`balance_history`（5min 原始点，7d 滚动清理）/`balance_daily`（日聚合永久存）。
>
> **对照 _legacy**：阈值告警去重对照 `internal/_legacy/service/balancepoll/alerter_integration.go`（状态跳变检测）；消耗充值跳变对照 spec §7.3 要求（_legacy 无成熟实现，本期按 spec 新建并锁定黄金用例）。

## Task A1: balance migrations（建表 DDL）

**Files:**
- Create: `internal/feature/balance/migrations.go`

- [ ] **Step 1: 写 `migrations.go`，返回三表 DDL（`[]string`）**
  用 SQLite 语法（本地库就是 SQLite，无需跨库）。`balance_target` 替代 legacy 的 `upstream_station`+`balance_threshold` 双表，threshold 内联单列。
  ```go
  // Package balance 余额监控有状态功能：本地三表 + 5min 采集 job + 日聚合 job + 阈值告警。
  package balance

  func migrations() []string {
      return []string{
          `CREATE TABLE IF NOT EXISTS balance_target (
              id         INTEGER PRIMARY KEY AUTOINCREMENT,
              name       TEXT    NOT NULL,
              base_url   TEXT    NOT NULL,
              sk         TEXT    NOT NULL,                 -- 明文，只读余额权限
              threshold  REAL    NOT NULL DEFAULT 0,        -- 低于此值告警
              enabled    INTEGER NOT NULL DEFAULT 1,
              created_at INTEGER NOT NULL                   -- unix 秒
          )`,
          `CREATE TABLE IF NOT EXISTS balance_history (
              id         INTEGER PRIMARY KEY AUTOINCREMENT,
              target_id  INTEGER NOT NULL,
              balance    REAL    NOT NULL,
              ok         INTEGER NOT NULL DEFAULT 1,        -- 1=查询成功 0=失败
              err_msg    TEXT,
              checked_at INTEGER NOT NULL                   -- unix 秒
          )`,
          `CREATE INDEX IF NOT EXISTS idx_balance_history_target_ts
              ON balance_history(target_id, checked_at)`,
          `CREATE TABLE IF NOT EXISTS balance_daily (
              id            INTEGER PRIMARY KEY AUTOINCREMENT,
              target_id     INTEGER NOT NULL,
              date          TEXT    NOT NULL,               -- YYYY-MM-DD（本地时区）
              open_balance  REAL    NOT NULL,
              close_balance REAL    NOT NULL,
              consumed      REAL    NOT NULL DEFAULT 0,      -- 只计下降段
              recharged     REAL    NOT NULL DEFAULT 0,      -- 正向跳变累加
              min_balance   REAL    NOT NULL,
              UNIQUE(target_id, date)
          )`,
      }
  }
  ```
  > `Feature.Migrations()` 返回此切片，外壳 localstore 在 `LocalDB("balance")` 时执行。

- [ ] **Step 2: 验证编译**
  ```bash
  cd ops-site && go build ./internal/feature/balance/...
  ```
  commit：`feat(ops-site/balance): local table migrations`

## Task A2: balance store（database/sql CRUD）

**Files:**
- Create: `internal/feature/balance/store.go`
- Test: `internal/feature/balance/store_test.go`

LocalDB 给的是 `*sql.DB`（非 GORM），全部用 `database/sql`。store 持有 `*sql.DB`，方法覆盖 target 增删改查、history 写入+按时间清理、daily upsert。

- [ ] **Step 1（TDD 红）: 写 `store_test.go`**
  内存库 `file::memory:?cache=shared`，先建表再测 CRUD：
  ```go
  package balance

  import (
      "context"
      "database/sql"
      "testing"

      _ "github.com/glebarez/go-sqlite"
  )

  func newTestDB(t *testing.T) *sql.DB {
      t.Helper()
      db, err := sql.Open("sqlite", "file::memory:?cache=shared")
      if err != nil { t.Fatal(err) }
      for _, ddl := range migrations() {
          if _, err := db.Exec(ddl); err != nil { t.Fatalf("ddl: %v", err) }
      }
      t.Cleanup(func() { db.Close() })
      return db
  }

  func TestStore_TargetCRUD(t *testing.T) {
      s := NewStore(newTestDB(t))
      ctx := context.Background()
      id, err := s.CreateTarget(ctx, Target{Name: "站A", BaseURL: "https://a", SK: "sk-a", Threshold: 10, Enabled: true})
      if err != nil { t.Fatal(err) }
      if id == 0 { t.Fatal("want id") }

      got, err := s.GetTarget(ctx, id)
      if err != nil { t.Fatal(err) }
      if got.Name != "站A" || got.Threshold != 10 || !got.Enabled {
          t.Fatalf("roundtrip mismatch: %+v", got)
      }

      got.Threshold = 20
      if err := s.UpdateTarget(ctx, got); err != nil { t.Fatal(err) }
      got2, _ := s.GetTarget(ctx, id)
      if got2.Threshold != 20 { t.Fatalf("update failed: %v", got2.Threshold) }

      list, _ := s.ListEnabledTargets(ctx)
      if len(list) != 1 { t.Fatalf("want 1 enabled, got %d", len(list)) }

      if err := s.DeleteTarget(ctx, id); err != nil { t.Fatal(err) }
      if _, err := s.GetTarget(ctx, id); err != sql.ErrNoRows {
          t.Fatalf("want ErrNoRows after delete, got %v", err)
      }
  }
  ```
  跑红：`cd ops-site && go test ./internal/feature/balance/ -run TestStore_TargetCRUD -v`（预期 undefined: NewStore/Target）

- [ ] **Step 2（绿）: 实现 `store.go`**
  ```go
  package balance

  import (
      "context"
      "database/sql"
  )

  type Target struct {
      ID        int64
      Name      string
      BaseURL   string
      SK        string
      Threshold float64
      Enabled   bool
      CreatedAt int64
  }

  type HistoryPoint struct {
      ID        int64
      TargetID  int64
      Balance   float64
      OK        bool
      ErrMsg    string
      CheckedAt int64
  }

  type Store struct{ db *sql.DB }

  func NewStore(db *sql.DB) *Store { return &Store{db: db} }

  func (s *Store) CreateTarget(ctx context.Context, t Target) (int64, error) {
      res, err := s.db.ExecContext(ctx,
          `INSERT INTO balance_target(name, base_url, sk, threshold, enabled, created_at)
           VALUES(?, ?, ?, ?, ?, strftime('%s','now'))`,
          t.Name, t.BaseURL, t.SK, t.Threshold, boolToInt(t.Enabled))
      if err != nil { return 0, err }
      return res.LastInsertId()
  }

  func (s *Store) GetTarget(ctx context.Context, id int64) (Target, error) {
      var t Target
      var enabled int
      err := s.db.QueryRowContext(ctx,
          `SELECT id, name, base_url, sk, threshold, enabled, created_at
           FROM balance_target WHERE id = ?`, id).
          Scan(&t.ID, &t.Name, &t.BaseURL, &t.SK, &t.Threshold, &enabled, &t.CreatedAt)
      t.Enabled = enabled != 0
      return t, err
  }

  func (s *Store) UpdateTarget(ctx context.Context, t Target) error {
      _, err := s.db.ExecContext(ctx,
          `UPDATE balance_target SET name=?, base_url=?, sk=?, threshold=?, enabled=? WHERE id=?`,
          t.Name, t.BaseURL, t.SK, t.Threshold, boolToInt(t.Enabled), t.ID)
      return err
  }

  func (s *Store) DeleteTarget(ctx context.Context, id int64) error {
      _, err := s.db.ExecContext(ctx, `DELETE FROM balance_target WHERE id=?`, id)
      return err
  }

  func (s *Store) ListEnabledTargets(ctx context.Context) ([]Target, error) {
      return s.queryTargets(ctx, `SELECT id, name, base_url, sk, threshold, enabled, created_at
          FROM balance_target WHERE enabled = 1 ORDER BY id`)
  }

  func (s *Store) ListAllTargets(ctx context.Context) ([]Target, error) {
      return s.queryTargets(ctx, `SELECT id, name, base_url, sk, threshold, enabled, created_at
          FROM balance_target ORDER BY id`)
  }

  func (s *Store) queryTargets(ctx context.Context, q string, args ...any) ([]Target, error) {
      rows, err := s.db.QueryContext(ctx, q, args...)
      if err != nil { return nil, err }
      defer rows.Close()
      var out []Target
      for rows.Next() {
          var t Target
          var enabled int
          if err := rows.Scan(&t.ID, &t.Name, &t.BaseURL, &t.SK, &t.Threshold, &enabled, &t.CreatedAt); err != nil {
              return nil, err
          }
          t.Enabled = enabled != 0
          out = append(out, t)
      }
      return out, rows.Err()
  }

  func (s *Store) InsertHistory(ctx context.Context, p HistoryPoint) error {
      _, err := s.db.ExecContext(ctx,
          `INSERT INTO balance_history(target_id, balance, ok, err_msg, checked_at)
           VALUES(?, ?, ?, ?, ?)`,
          p.TargetID, p.Balance, boolToInt(p.OK), p.ErrMsg, p.CheckedAt)
      return err
  }

  // HistorySince 取某 target 自 sinceSec 起的成功采集点（按时间升序），供消耗计算与趋势。
  func (s *Store) HistorySince(ctx context.Context, targetID, sinceSec int64) ([]HistoryPoint, error) {
      rows, err := s.db.QueryContext(ctx,
          `SELECT id, target_id, balance, ok, err_msg, checked_at FROM balance_history
           WHERE target_id = ? AND checked_at >= ? AND ok = 1 ORDER BY checked_at ASC`,
          targetID, sinceSec)
      if err != nil { return nil, err }
      defer rows.Close()
      var out []HistoryPoint
      for rows.Next() {
          var p HistoryPoint
          var ok int
          var msg sql.NullString
          if err := rows.Scan(&p.ID, &p.TargetID, &p.Balance, &ok, &msg, &p.CheckedAt); err != nil {
              return nil, err
          }
          p.OK, p.ErrMsg = ok != 0, msg.String
          out = append(out, p)
      }
      return out, rows.Err()
  }

  // PurgeHistoryBefore 删除 beforeSec 之前的原始点（7d 滚动清理）。
  func (s *Store) PurgeHistoryBefore(ctx context.Context, beforeSec int64) (int64, error) {
      res, err := s.db.ExecContext(ctx, `DELETE FROM balance_history WHERE checked_at < ?`, beforeSec)
      if err != nil { return 0, err }
      return res.RowsAffected()
  }

  func boolToInt(b bool) int { if b { return 1 }; return 0 }
  ```
  跑绿：`cd ops-site && go test ./internal/feature/balance/ -run TestStore_TargetCRUD -v`
  commit：`feat(ops-site/balance): database/sql store CRUD + history`

## Task A3: 消耗计算（充值跳变分段累加）—— 黄金对照用例 ①

**Files:**
- Create: `internal/feature/balance/consume.go`
- Test: `internal/feature/balance/consume_test.go`

spec §7.3 强制：**消耗 = 余额下降量；检测正向跳变 = 充值事件，分段累加（只计下降段），充值不计入消耗。** 日聚合记录当日 consumed/recharged 分离。这是纯函数，最适合用黄金用例锁定算法（与 _legacy 行为对照——legacy 无成熟实现，本期按 spec 定义为权威基线，用例覆盖所有边界）。

算法定义（逐点扫升序余额序列 `b[0..n-1]`）：
- 相邻差 `d = b[i] - b[i-1]`。
- `d < 0`：下降段 → `consumed += -d`。
- `d > 0`：正向跳变 = 充值 → `recharged += d`，**不计消耗**。
- `d == 0`：无变化，跳过。
- `consumed` 与 `recharged` 分离累加；单点序列 consumed=recharged=0。

- [ ] **Step 1（TDD 红）: 写 `consume_test.go`（黄金用例全覆盖边界）**
  ```go
  package balance

  import "testing"

  func TestComputeConsume_GoldenCases(t *testing.T) {
      cases := []struct {
          name      string
          balances  []float64
          consumed  float64
          recharged float64
          minBal    float64
      }{
          {"空序列", nil, 0, 0, 0},
          {"单点", []float64{100}, 0, 0, 100},
          {"纯下降", []float64{100, 80, 50}, 50, 0, 50},          // 20+30 消耗
          {"纯充值", []float64{50, 100, 150}, 0, 100, 50},        // 50+50 充值，不计消耗
          {"先消耗后充值", []float64{100, 60, 90}, 40, 30, 60},    // 降40 升30
          {"充值跳变中段", []float64{100, 70, 200, 150}, 80, 130, 70}, // 降30 升130 降50 => 消耗80
          {"持平段", []float64{100, 100, 80, 80}, 20, 0, 80},      // 仅 100->80 计 20
          {"先充后耗回落", []float64{20, 120, 30}, 90, 100, 20},    // 升100 降90
      }
      for _, c := range cases {
          t.Run(c.name, func(t *testing.T) {
              r := ComputeConsume(c.balances)
              if r.Consumed != c.consumed {
                  t.Errorf("consumed: want %v got %v", c.consumed, r.Consumed)
              }
              if r.Recharged != c.recharged {
                  t.Errorf("recharged: want %v got %v", c.recharged, r.Recharged)
              }
              if len(c.balances) > 0 && r.MinBalance != c.minBal {
                  t.Errorf("minBalance: want %v got %v", c.minBal, r.MinBalance)
              }
          })
      }
  }
  ```
  跑红：`cd ops-site && go test ./internal/feature/balance/ -run TestComputeConsume -v`

- [ ] **Step 2（绿）: 实现 `consume.go`**
  ```go
  package balance

  type ConsumeResult struct {
      Consumed   float64
      Recharged  float64
      OpenBalance  float64
      CloseBalance float64
      MinBalance   float64
  }

  // ComputeConsume 对升序时间的余额序列分段累加：下降计消耗，正向跳变计充值。
  func ComputeConsume(balances []float64) ConsumeResult {
      var r ConsumeResult
      if len(balances) == 0 { return r }
      r.OpenBalance = balances[0]
      r.CloseBalance = balances[len(balances)-1]
      r.MinBalance = balances[0]
      for i, b := range balances {
          if b < r.MinBalance { r.MinBalance = b }
          if i == 0 { continue }
          d := b - balances[i-1]
          switch {
          case d < 0:
              r.Consumed += -d
          case d > 0:
              r.Recharged += d
          }
      }
      return r
  }
  ```
  跑绿。commit：`feat(ops-site/balance): consume computation with recharge segmentation`

## Task A4: 阈值告警去重（状态跳变检测）—— 黄金对照用例 ②（对照 _legacy）

**Files:**
- Create: `internal/feature/balance/dedup.go`
- Test: `internal/feature/balance/dedup_test.go`

**对照源（强制）**：`internal/_legacy/service/balancepoll/alerter_integration.go` 的 `checkAndAlert`。Legacy 行为精确提炼：
- 取该 station **上一次**有 status 的 history（`Offset(1)` 跳过本次，按 ts DESC）。
- 跳变条件：`lastStatus != "insufficient" && currentStatus == "insufficient"` → 才发告警（dedupKey = `balance:{id}:insufficient`）。
- 无上一次记录 → 不告警。
- 含义：**只在"跨过阈值进入不足"那一刻告警一次**，持续不足不重复告警（去重）；恢复到非不足后再次跌破才会再告警。

P3 简化：spec §7.3 余额监控只有单一 `threshold`（非 legacy 三态 sufficient/warning/insufficient）。映射为二态：`balance < threshold` ⟹ `below`，否则 `ok`。**保留 legacy 的边界语义**：legacy 用 `>=` 判定 sufficient（`balance >= SufficientMin` 为充足），故"低于"用严格 `<`，即 `balance < threshold` 为告警态，`balance == threshold` 不告警（与 legacy `>= WarningMin` 归 warning 一致——等于阈值不算不足）。

去重判定纯函数 `ShouldAlert(prevState, curState string) bool`，状态计算 `StateOf(balance, threshold) string`：

- [ ] **Step 1（TDD 红）: 写 `dedup_test.go`（黄金用例，对照 legacy 跳变语义）**
  ```go
  package balance

  import "testing"

  func TestStateOf_BoundaryMatchesLegacy(t *testing.T) {
      // 对照 legacy：balance >= 阈值 视为非告警（legacy sufficient 用 >=）
      cases := []struct {
          balance, threshold float64
          want               string
      }{
          {150, 100, "ok"},
          {100, 100, "ok"},    // 等于阈值不告警（对照 legacy >= 语义）
          {99.99, 100, "below"},
          {0, 100, "below"},
          {50, 0, "ok"},       // 阈值 0 = 不告警
      }
      for _, c := range cases {
          if got := StateOf(c.balance, c.threshold); got != c.want {
              t.Errorf("StateOf(%v,%v)=%q want %q", c.balance, c.threshold, got, c.want)
          }
      }
  }

  func TestShouldAlert_StateTransition(t *testing.T) {
      // 对照 legacy checkAndAlert：仅 prev!=below && cur==below 才告警
      cases := []struct {
          name       string
          prev, cur  string
          want       bool
      }{
          {"首次跌破(ok->below)", "ok", "below", true},
          {"持续不足(below->below)不重复", "below", "below", false},  // 去重核心
          {"恢复(below->ok)不告警", "below", "ok", false},
          {"持续正常(ok->ok)", "ok", "ok", false},
          {"无上次记录(空->below)不告警", "", "below", false},        // 对照 legacy: 无上次记录 return
          {"无上次记录(空->ok)", "", "ok", false},
      }
      for _, c := range cases {
          t.Run(c.name, func(t *testing.T) {
              if got := ShouldAlert(c.prev, c.cur); got != c.want {
                  t.Errorf("ShouldAlert(%q,%q)=%v want %v", c.prev, c.cur, got, c.want)
              }
          })
      }
  }

  // DedupKey 必须与 legacy 一致：balance:{id}:insufficient
  func TestDedupKey_MatchesLegacy(t *testing.T) {
      if got := DedupKey(42); got != "balance:42:insufficient" {
          t.Errorf("DedupKey(42)=%q want balance:42:insufficient", got)
      }
  }
  ```
  跑红：`cd ops-site && go test ./internal/feature/balance/ -run 'TestStateOf|TestShouldAlert|TestDedupKey' -v`

- [ ] **Step 2（绿）: 实现 `dedup.go`**
  ```go
  package balance

  import "fmt"

  const (
      StateOK    = "ok"
      StateBelow = "below"
  )

  // StateOf 二态判定。对照 legacy >= 语义：balance >= threshold（且 threshold>0）为非告警。
  // threshold<=0 视为未配置阈值，恒为 ok。
  func StateOf(balance, threshold float64) string {
      if threshold <= 0 { return StateOK }
      if balance < threshold { return StateBelow }
      return StateOK
  }

  // ShouldAlert 对照 legacy checkAndAlert 状态跳变：仅"上次非 below 且本次 below"告警。
  // prev 为空（无上次记录）时不告警（对照 legacy: err 取不到上次记录则 return）。
  func ShouldAlert(prevState, curState string) bool {
      if prevState == "" { return false }
      return prevState != StateBelow && curState == StateBelow
  }

  // DedupKey 与 legacy 一致：balance:{id}:insufficient
  func DedupKey(targetID int64) string {
      return fmt.Sprintf("balance:%d:insufficient", targetID)
  }
  ```
  跑绿。commit：`test(ops-site/balance): threshold dedup golden cases vs _legacy`

> **去重落地**：poll_job 每轮算本次 state，取上一条 history 的 state（由 `balance_history` 推导或单列存）作 prev，`ShouldAlert` 为真才 `Notify.Send`。这复刻 legacy "上一次状态" 取法，把告警频率收敛为状态边沿触发。

## Task A5: 查余额客户端（移植 legacy providerclient）

**Files:**
- Create: `internal/feature/balance/provider.go`
- Test: `internal/feature/balance/provider_test.go`

移植 `internal/_legacy/upstream/providerclient/new_api.go` 的查余额逻辑（不依赖 _legacy 包，feature 内新写）。**对照 legacy 精确口径**：`GET {base_url}/api/user/self`，Header `Authorization: Bearer {sk}`，响应 `data.quota`/`data.used_quota`（内部单位），余额 = `(quota - used_quota) / 500000.0`（USD）。校验：负值/`used > quota`/超 `maxRawQuota=5e14` 均判错。

- [ ] **Step 1（TDD 红）: 写 `provider_test.go`（httptest mock 被监控站）**
  ```go
  package balance

  import (
      "context"
      "net/http"
      "net/http/httptest"
      "testing"
  )

  func TestQueryBalance_OK(t *testing.T) {
      srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
          if r.Header.Get("Authorization") != "Bearer sk-x" {
              w.WriteHeader(401); return
          }
          w.Header().Set("Content-Type", "application/json")
          w.Write([]byte(`{"success":true,"data":{"quota":50000000,"used_quota":10000000}}`))
      }))
      defer srv.Close()
      bal, err := QueryBalance(context.Background(), srv.URL, "sk-x")
      if err != nil { t.Fatal(err) }
      // (50000000-10000000)/500000 = 80 USD
      if bal != 80 { t.Fatalf("want 80 got %v", bal) }
  }

  func TestQueryBalance_AuthFail(t *testing.T) {
      srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
          w.WriteHeader(401)
      }))
      defer srv.Close()
      if _, err := QueryBalance(context.Background(), srv.URL, "bad"); err == nil {
          t.Fatal("want error on 401")
      }
  }
  ```
  跑红。

- [ ] **Step 2（绿）: 实现 `provider.go`**
  用 `common`-free 的标准 `net/http` + `encoding/json`（ops-site 独立 module，不受主站 Rule 1 约束；若 ops-site 自有 json 包则用之，与 P1/P2 一致）。余额 = `(quota - used_quota) / 500000.0`，常量 `quotaPerUnit = 500000.0`、`maxRawQuota = 5e14`。401/非 2xx/解析失败/校验失败 → 返回 error（poll_job 据此标记该 target 查询失败，不影响其余 target，spec §9）。
  ```go
  func QueryBalance(ctx context.Context, baseURL, sk string) (float64, error)
  ```
  跑绿。commit：`feat(ops-site/balance): provider balance query client`

## Task A6: 采集 job（5min）+ 阈值告警去重落地

**Files:**
- Create: `internal/feature/balance/poll_job.go`
- Test: `internal/feature/balance/poll_job_test.go`

spec §7.3：固定每 5 分钟遍历 enabled target → 查余额 → 写 history → 状态跳变则告警。**故障隔离**（spec §9）：单 target 失败不影响其余，失败写 `ok=0` history 标记。

- [ ] **Step 1（TDD 红）: 写 `poll_job_test.go`**
  注入可替换的 `queryFn func(ctx, url, sk) (float64, error)` 和 mock `notify.DingTalk`，用内存库验证：
  - 余额高于阈值 → 写 ok=1 history、不告警。
  - 余额跌破阈值且上一条为 ok → 告警一次（Notify.Send 调用 1 次，Markdown 含 target 名 + 余额）。
  - 连续两轮均跌破 → 第二轮**不重复**告警（去重，Send 仍累计 1 次）。
  - 恢复到阈值上再跌破 → 再次告警。
  - 查询失败 target → 写 ok=0、err_msg 非空，不影响其他 target 继续。
  ```go
  func TestPollJob_AlertOnceOnBreach(t *testing.T) {
      db := newTestDB(t)
      s := NewStore(db)
      ctx := context.Background()
      tid, _ := s.CreateTarget(ctx, Target{Name:"站A", BaseURL:"https://a", SK:"sk", Threshold:100, Enabled:true})

      spy := &spyNotify{}
      seq := []float64{150, 90, 80, 120, 50} // ok, below(告警), below(去重), ok, below(再告警)
      idx := 0
      job := &PollJob{
          store: s,
          notify: spy,
          queryFn: func(ctx context.Context, url, sk string) (float64, error) {
              v := seq[idx]; idx++; return v, nil
          },
      }
      for range seq { _ = job.runOnce(ctx) }
      _ = tid
      if spy.count != 2 { t.Fatalf("want 2 alerts (breach edges), got %d", spy.count) }
  }
  ```
  （`spyNotify` 实现 `notify.DingTalk`，累加 Send 次数。）跑红。

- [ ] **Step 2（绿）: 实现 `poll_job.go`**
  `PollJob{store, notify, queryFn, logger}`，`runOnce(ctx)`：
  1. `ListEnabledTargets`。
  2. 每 target：`queryFn` → 成功写 `InsertHistory(ok=1)`；失败写 `InsertHistory(ok=0, err_msg)` 并 `continue`。
  3. `cur := StateOf(balance, threshold)`；`prev := 上一条成功 history 的 StateOf`（取倒数第二条成功点的 balance 推导，或读最近一条 history 的 state；采法对照 legacy `Offset(1)`）。
  4. `ShouldAlert(prev, cur)` → `notify.Send(ctx, alert.BalanceMarkdown(...))`（alert 包，Task ALERT 提供；先落最小 Markdown 函数）。
  `Jobs()` 暴露 `{Name:"balance.poll", Interval: 5*time.Minute, Run: job.runOnce}`。
  跑绿。commit：`feat(ops-site/balance): 5min poll job + edge-triggered alert`

## Task A7: 日聚合 job + 清理

**Files:**
- Create: `internal/feature/balance/daily_job.go`
- Test: `internal/feature/balance/daily_job_test.go`

spec §7.3：每日把当日成功原始点用 `ComputeConsume` 聚合进 `balance_daily`（upsert by `target_id+date`），并清理 7 天前 history。

- [ ] **Step 1（TDD 红）: 写 `daily_job_test.go`**
  内存库塞入某 target 当日多个 history 点（含一次充值跳变），跑 `runOnce` 后断言 `balance_daily` 行的 consumed/recharged/open/close/min 与 `ComputeConsume` 黄金用例一致；再塞入 8 天前的 history，断言清理后被删。

- [ ] **Step 2（绿）: 实现 `daily_job.go`**
  `DailyJob{store, logger, retentionDays=7}`，`runOnce(ctx)`：
  1. 对每个 target，取当日（本地时区 `YYYY-MM-DD`）成功 history → `ComputeConsume` → upsert `balance_daily`。
  2. `PurgeHistoryBefore(now - retentionDays*86400)`。
  `Jobs()` 追加 `{Name:"balance.daily", Interval: 1*time.Hour, Run: job.runOnce}`（每小时跑、幂等 upsert 保证当日多次刷新；spec 措辞"每日"，按 interval-only 模型用小时级幂等替代 cron 日界）。
  > 决策 D-BAL-1：jobs 砍 cron，故"每日聚合"用"每小时幂等 upsert 当日聚合"实现，效果等价且不丢当日实时性。
  跑绿。commit：`feat(ops-site/balance): daily aggregation job + history retention`

## Task A8: handler（/f/balance/ API）

**Files:**
- Create: `internal/feature/balance/handler.go`
- Test: `internal/feature/balance/handler_test.go`

前台只读本地库 + target CRUD + 测试连接。API（均经外壳 auth 网关）：
- `GET  /f/balance/api/targets` — 列表：name/当前余额/阈值/今日消耗/近7次趋势/最近检查/状态/enabled。
- `POST /f/balance/api/targets` — 新建（body: name/base_url/sk/threshold/enabled）。
- `PUT  /f/balance/api/targets/{id}` — 更新。
- `DELETE /f/balance/api/targets/{id}` — 删除。
- `GET  /f/balance/api/targets/{id}/trend` — 点行展开：KPI（今日消耗/日均/当前余额/预计可用天数）+ 每日柱图（balance_daily）+ 余额曲线（history）。
- `POST /f/balance/api/test-connection` — 测试连接（body: base_url/sk，调 `QueryBalance` 即返，不入库）。

- [ ] **Step 1（TDD 红）: 写 `handler_test.go`**
  用内存库 + `httptest` 直接打 handler：建 target → list 返回该 target → trend 返回 KPI 结构 → 测试连接走 mock provider。断言响应 JSON 字段齐全、错误归一为 `{error, code}`（spec §9）。

- [ ] **Step 2（绿）: 实现 `handler.go`**
  handler 持有 `store` + `queryFn`。列表的"今日消耗"读 `balance_daily` 当日行（无则现算 history）；"近7次趋势"取最近 7 个成功 history balance；"状态"用 `StateOf`。**预计可用天数** = 当前余额 / 日均消耗（日均取近 7 日 balance_daily consumed 均值；日均 0 则返回 null/∞ 标记）。`{id}` 用 `r.PathValue("id")`（Go 1.22 ServeMux）。
  跑绿。commit：`feat(ops-site/balance): http handlers (CRUD + trend + test-conn)`

## Task A9: UI（//go:embed vanilla 页）

**Files:**
- Create: `internal/feature/balance/ui.go`
- Create: `internal/feature/balance/ui/index.html`

参考 `mockups/balance.html` + 全站基线 `_skeleton.html`（class：`.sb/.ni` 侧栏、`.tb` 顶栏、`.ph(.t/.s)` 页头、`.stats/.sc(.l/.v)` 统计卡、`.tc/.tch/.trh/.tr` 表格、`.pg` 分页）。引 `/static/shell.css`（P0 已 embed 基线样式）。

- [ ] **Step 1: 写 `ui.go`**
  ```go
  package balance

  import _ "embed"

  //go:embed ui/index.html
  var indexHTML string
  ```
  `uiHandler` 写出 `indexHTML`（同 P2 report 范式）。

- [ ] **Step 2: 写 `ui/index.html`**（vanilla JS，无构建链）
  - 页头 `.ph`：标题"余额监控" + 副标题 + "+ 新建监控站"按钮。
  - 表格 `.tc`：列 站点名 / 当前余额 / 阈值 / 今日消耗 / 近7次趋势(内联 sparkline) / 最近检查 / 状态徽章 / 启用开关 / 操作。
  - **表头点击排序**：`data-sort` 属性 + JS 比较器，站点名/余额/阈值/今日消耗/最近检查 升降序切换（点击 toggle，箭头 ↕/↑/↓）。
  - **点行展开**：行下插入展开区，fetch `/api/targets/{id}/trend` → 渲染 KPI 卡（今日消耗/日均/当前余额/预计可用天数）+ 每日消耗柱图（充值日柱标绿、不计消耗）+ 余额曲线（canvas 或 inline SVG，零依赖）。
  - **状态色**：跌破阈值飘红（`#dc2626`）、查询失败标"⚠ SK失效/不可达"、已暂停灰显。
  - **增删改弹窗**：表单 name/base_url/sk(明文 input)/threshold/enabled；SK 输入框下方红字警告"只读余额权限，勿用 relay SK"；"测试连接"按钮调 `/api/test-connection` 显示实时余额。
  - 所有 fetch 带 `?station=` 透传（balance 虽与主站 station 解耦，但保持 URL 形态统一；balance 不依赖 station，忽略该参数即可）。
  - 错误响应 `{error,code}` → 顶部 toast 显式提示。
  commit：`feat(ops-site/balance): embedded vanilla UI`

## Task A10: feature.go + 注册

**Files:**
- Create: `internal/feature/balance/feature.go`
- Modify: 外壳 feature 注册表（同 P1/P2 登记点）

- [ ] **Step 1: 写 `feature.go`**
  ```go
  package balance

  import (
      "database/sql"
      "net/http"
      "time"

      "github.com/QuantumNous/new-api/ops-site/internal/shell"
      "github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
  )

  type feature struct {
      deps  shell.Deps
      store *Store
  }

  func New() shell.Feature { return &feature{} }

  func (f *feature) ID() string    { return "balance" }
  func (f *feature) Title() string { return "余额监控" }

  func (f *feature) Migrations() []string { return migrations() }

  func (f *feature) Mount(r shell.Router, deps shell.Deps) {
      f.deps = deps
      f.store = NewStore(deps.LocalDB("balance"))
      r.Handle(http.MethodGet, "/f/balance/", f.uiHandler)
      r.Handle(http.MethodGet, "/f/balance/api/targets", f.listTargets)
      r.Handle(http.MethodPost, "/f/balance/api/targets", f.createTarget)
      r.Handle(http.MethodPut, "/f/balance/api/targets/{id}", f.updateTarget)
      r.Handle(http.MethodDelete, "/f/balance/api/targets/{id}", f.deleteTarget)
      r.Handle(http.MethodGet, "/f/balance/api/targets/{id}/trend", f.trend)
      r.Handle(http.MethodPost, "/f/balance/api/test-connection", f.testConn)
  }

  func (f *feature) Jobs() []jobs.Job {
      poll := &PollJob{store: f.store, notify: f.deps.Notify, queryFn: QueryBalance, logger: f.deps.Logger}
      daily := &DailyJob{store: f.store, logger: f.deps.Logger, retentionDays: 7}
      return []jobs.Job{
          {Name: "balance.poll", Interval: 5 * time.Minute, Run: poll.runOnce},
          {Name: "balance.daily", Interval: time.Hour, Run: daily.runOnce},
      }
  }
  ```
  > 注：`store` 在 `Mount` 中经 `LocalDB("balance")` 初始化；`Jobs()` 在 `Mount` 后调用（外壳契约保证此顺序，与 P0 一致）。若外壳先调 `Jobs()` 后 `Mount`，则改为 `Jobs()` 内惰性取库——实现时按 P0 Server 实际调用序对齐（见 P0 Task 11 挂载顺序）。

- [ ] **Step 2: 登记到外壳 feature 注册表**，受 `OPS_FEATURES=balance` 开关控制。
- [ ] **Step 3: 全量验证**
  ```bash
  cd ops-site && go build ./... && go test ./internal/feature/balance/... -v
  ```
  commit：`feat(ops-site/balance): wire feature + jobs registration`

---

# 功能组 B：logdegrade 日志驱动降级（有状态，原 probe+degradation 改造）

> spec §7.4。废弃主动探活，改读主站错误日志驱动。命名空间 `logdegrade`，文件 `data/logdegrade.db`。两表：`degradation_rule`（规则）/`degradation_event`（命中历史，删规则保留事件供审计）。**只自动禁用，不自动恢复**（日志驱动固有盲区，恢复走渠道页人工）。
>
> **对照 _legacy（强制）**：窗口判定逐行对照 `internal/_legacy/cron/probe/evaluator.go`：
> - `consecutive_fail`：取最新 N 条，**全部失败**（`len(failed) == N`，==非>=）才触发；记录不足 N 条不触发。
> - `window_fail_count`：`windowStart = now - WindowSec 秒`，取该窗口内记录，失败数 `>= WindowCount` 触发。
> - Action 字面量：`"disable"` / `"alert"` / `"noop"`（来自 `models.DegradationRule.Action`，默认 disable）。
> - 关键差异：legacy 数据源是 `probe_history`（成功=HTTP 2xx）；P3 数据源是主站**错误日志**（type=5），每条错误日志即一次"失败"，无"成功"记录概念。**对照要点是计数窗口边界与触发阈值运算符，而非数据来源**——下文测试用"失败序列"抽象，与 legacy `Success()` 判定等价映射（错误日志 = 失败）。

## Task B1: logdegrade migrations + model

**Files:**
- Create: `internal/feature/logdegrade/migrations.go`
- Create: `internal/feature/logdegrade/model.go`

- [ ] **Step 1: 写 `migrations.go`**
  字段对照 `internal/_legacy/repo/opsdb/models/degradation_rule.go`（name/type/fail_count/window_sec/window_count/action/enabled/config_json）+ event 表（命中历史）：
  ```go
  package logdegrade

  func migrations() []string {
      return []string{
          `CREATE TABLE IF NOT EXISTS degradation_rule (
              id           INTEGER PRIMARY KEY AUTOINCREMENT,
              name         TEXT    NOT NULL,
              type         TEXT    NOT NULL,                 -- consecutive_fail | window_fail_count
              fail_count   INTEGER,                          -- consecutive_fail 用
              window_sec   INTEGER,                          -- window_fail_count 用
              window_count INTEGER,                          -- window_fail_count 用
              action       TEXT    NOT NULL DEFAULT 'disable',-- disable | alert | noop
              enabled      INTEGER NOT NULL DEFAULT 1,
              config_json  TEXT    NOT NULL DEFAULT '',        -- 错误码/内容过滤（本期增强）
              created_at   INTEGER NOT NULL,
              updated_at   INTEGER NOT NULL
          )`,
          `CREATE TABLE IF NOT EXISTS degradation_event (
              id          INTEGER PRIMARY KEY AUTOINCREMENT,
              rule_id     INTEGER NOT NULL,                  -- 删规则保留事件（不加外键约束）
              rule_name   TEXT    NOT NULL,
              channel_id  INTEGER NOT NULL,
              action      TEXT    NOT NULL,
              threshold   INTEGER NOT NULL,
              actual      INTEGER NOT NULL,
              detail      TEXT,                              -- JSON：命中明细（错误码/样本日志id）
              created_at  INTEGER NOT NULL                   -- unix 秒
          )`,
          `CREATE INDEX IF NOT EXISTS idx_degradation_event_ts ON degradation_event(created_at)`,
          `CREATE INDEX IF NOT EXISTS idx_degradation_event_channel ON degradation_event(channel_id)`,
      }
  }
  ```

- [ ] **Step 2: 写 `model.go`（结构 + Action 常量 + ConfigJSON 过滤结构）**
  ```go
  package logdegrade

  const (
      TypeConsecutiveFail = "consecutive_fail"
      TypeWindowFailCount = "window_fail_count"

      ActionDisable = "disable" // 对照 _legacy 字面量
      ActionAlert   = "alert"
      ActionNoop    = "noop"
  )

  type Rule struct {
      ID          int64
      Name        string
      Type        string
      FailCount   *int64 // 指针：consecutive_fail 用，未设为 nil
      WindowSec   *int64
      WindowCount *int64
      Action      string
      Enabled     bool
      ConfigJSON  string
      CreatedAt   int64
      UpdatedAt   int64
  }

  // Filter 本期增强：错误码 / 内容关键词过滤（存 config_json）。
  // 留空 = 不限。对照 spec §7.4：偶发 500 与持续 429 区别对待。
  type Filter struct {
      ErrorCodes []string `json:"error_codes"` // 如 ["429","503"]，空=所有 type=5 错误
      Keywords   []string `json:"keywords"`    // 如 ["rate_limit","timeout"]，OR 关系，空=不限
  }

  // ErrorLog 主站错误日志（report.error_logs_recent 的一行），driver 失败判定的输入。
  type ErrorLog struct {
      ID        int64
      CreatedAt int64 // 秒级 unix（核实口径）
      ChannelID int64
      Content   string
      ModelName string
  }
  ```
  commit：`feat(ops-site/logdegrade): migrations + rule/event model + Action consts`

## Task B2: ConfigJSON 过滤（本期增强）

**Files:**
- Create: `internal/feature/logdegrade/filter.go`
- Test: `internal/feature/logdegrade/filter_test.go`

spec §7.4：job 判定时**先按 ConfigJSON 过滤错误集，再走失败计数判定**。错误码匹配 + 内容关键词 OR 匹配，均留空=不过滤。错误码从日志 content 解析（content 含错误码字符串，按子串包含匹配，与 legacy `error_parser.go` 思路一致）。

- [ ] **Step 1（TDD 红）: 写 `filter_test.go`**
  ```go
  package logdegrade

  import "testing"

  func TestFilter_Apply(t *testing.T) {
      logs := []ErrorLog{
          {ID: 1, Content: "rate_limit_exceeded error code 429"},
          {ID: 2, Content: "upstream timeout after 30s"},
          {ID: 3, Content: "internal server error 500"},
      }
      cases := []struct {
          name   string
          filter Filter
          wantID []int64
      }{
          {"空过滤=全保留", Filter{}, []int64{1, 2, 3}},
          {"错误码429", Filter{ErrorCodes: []string{"429"}}, []int64{1}},
          {"错误码429或500", Filter{ErrorCodes: []string{"429", "500"}}, []int64{1, 3}},
          {"关键词timeout", Filter{Keywords: []string{"timeout"}}, []int64{2}},
          {"关键词OR", Filter{Keywords: []string{"rate_limit", "timeout"}}, []int64{1, 2}},
          {"码+词AND交集", Filter{ErrorCodes: []string{"429"}, Keywords: []string{"rate_limit"}}, []int64{1}},
          {"码命中但词不命中=空", Filter{ErrorCodes: []string{"429"}, Keywords: []string{"timeout"}}, nil},
      }
      for _, c := range cases {
          t.Run(c.name, func(t *testing.T) {
              got := c.filter.Apply(logs)
              var ids []int64
              for _, l := range got { ids = append(ids, l.ID) }
              if !equalInt64(ids, c.wantID) {
                  t.Errorf("got %v want %v", ids, c.wantID)
              }
          })
      }
  }
  ```
  跑红。

- [ ] **Step 2（绿）: 实现 `filter.go`**
  语义锁定：ErrorCodes 与 Keywords 之间是 **AND**（先码后词都要过），各自内部是 **OR**。空集合视为该维度不过滤（恒真）。子串包含匹配（大小写敏感，按 content 原文）。
  ```go
  func (f Filter) Apply(logs []ErrorLog) []ErrorLog {
      var out []ErrorLog
      for _, l := range logs {
          if matchAnyOrEmpty(f.ErrorCodes, l.Content) && matchAnyOrEmpty(f.Keywords, l.Content) {
              out = append(out, l)
          }
      }
      return out
  }
  // matchAnyOrEmpty: needles 空 → true；否则任一子串命中 → true。
  ```
  + `ParseFilter(configJSON string) (Filter, error)`（空串 → 零值 Filter）。跑绿。
  commit：`feat(ops-site/logdegrade): ConfigJSON error-code/keyword filter`

## Task B3: store（rule/event CRUD）

**Files:**
- Create: `internal/feature/logdegrade/store.go`
- Test: `internal/feature/logdegrade/store_test.go`

`database/sql` 实现 rule 增删改查 + event 写入/查询。指针字段 `fail_count`/`window_sec`/`window_count` 用 `sql.NullInt64` scan。

- [ ] **Step 1（TDD 红）: 写 `store_test.go`**
  内存库测：创建 consecutive_fail 规则（fail_count=3, window 为 nil）→ 读回字段一致、未设的窗口字段为 nil；创建 window_fail_count 规则 → 读回；列出 enabled；删规则后 event 仍可查（删规则不删 event）；写 event → 查最近 24h event。

- [ ] **Step 2（绿）: 实现 `store.go`**
  方法：`CreateRule/GetRule/UpdateRule/DeleteRule/ListRules/ListEnabledRules/InsertEvent/RecentEvents(sinceSec)/CountEventsByRule(ruleID, sinceSec)`。指针↔NullInt64 转换封装 helper。`ListEnabledRules` 供 job 用；`CountEventsByRule` 供 UI "近24h命中数" 列。
  跑绿。commit：`feat(ops-site/logdegrade): rule/event store`

## Task B4: evaluator — consecutive_fail 窗口判定（黄金对照用例 ③，对照 _legacy）

**Files:**
- Create: `internal/feature/logdegrade/evaluator.go`
- Test: `internal/feature/logdegrade/evaluator_consecutive_test.go`

**对照源（强制）**：`internal/_legacy/cron/probe/evaluator.go:136-174` `evaluateConsecutiveFail`。精确算法：
- 取该 channel **最新 N 条**记录（N = FailCount）。
- 记录数 `< N` → 不触发（`return nil`）。
- 统计失败数；**`len(failed) == N`**（全部失败，**==** 非 >=）才触发。
- 含义：最新 N 条必须全失败；中间夹一条成功即不触发。

P3 数据源差异处理：logdegrade 读的是错误日志（每条即失败）。为忠实复刻 legacy "最新 N 条含成功则不触发" 的语义，evaluator 抽象为输入 **按时间降序的事件序列** `[]Event{TS int64, Failed bool}`——consecutive_fail 取前 N 个，全 `Failed==true` 才命中。job 层把错误日志映射为 `Failed:true` 事件，并需补充"成功"事件来源（见决策 D-DEG-1）。

> **决策 D-DEG-1（关键，影响行为一致性）**：legacy 的 consecutive_fail 依赖"成功探活"记录打断连续失败。日志驱动模式下**没有成功日志**（成功调用不写 type=5）。因此 P3 的 consecutive_fail 语义调整为：**最近 N 条错误日志在时间上是否"连续紧邻"无法用成功记录判定**。落地方案：consecutive_fail 在日志驱动下退化为"最近时间窗内错误日志条数 >= N"——**与 window_fail_count 行为趋同**。为保留 legacy 两类型并存且行为可对照，evaluator **纯函数层仍按 legacy 原义实现**（输入含 Failed 标志的事件序列），由**单元测试用混合成功/失败序列锁定 legacy 原义**；job 层对 consecutive_fail 采用"取最近 N 条错误日志，若数量 == N 即视为连续命中"的映射（因无成功记录，等价于全失败）。此差异在 spec §12 风险与本计划 R2 显式记录，供评审确认。

- [ ] **Step 1（TDD 红）: 写 `evaluator_consecutive_test.go`（对照 legacy 原义，混合序列）**
  ```go
  package logdegrade

  import "testing"

  // Event: 按时间降序（index 0 = 最新），Failed=true 表示失败。
  // 对照 _legacy evaluateConsecutiveFail：最新 N 条全失败(==N)才命中，不足 N 不命中。
  func TestEvaluateConsecutive_GoldenVsLegacy(t *testing.T) {
      n := int64(3)
      cases := []struct {
          name   string
          events []Event // 降序
          hit    bool
          actual int
      }{
          {"最新3条全失败=命中", []Event{{Failed: true}, {Failed: true}, {Failed: true}}, true, 3},
          {"记录不足3条=不命中", []Event{{Failed: true}, {Failed: true}}, false, 0},
          {"最新3条夹1成功=不命中", []Event{{Failed: true}, {Failed: false}, {Failed: true}}, false, 0},
          {"最新成功=不命中", []Event{{Failed: false}, {Failed: true}, {Failed: true}}, false, 0},
          {"超过3条但最新3条全败=命中", []Event{{Failed: true}, {Failed: true}, {Failed: true}, {Failed: false}}, true, 3},
          {"超过3条最新3含成功=不命中", []Event{{Failed: true}, {Failed: false}, {Failed: true}, {Failed: true}}, false, 0},
      }
      for _, c := range cases {
          t.Run(c.name, func(t *testing.T) {
              hit, actual := EvaluateConsecutiveFail(c.events, n)
              if hit != c.hit || (hit && actual != c.actual) {
                  t.Errorf("hit=%v actual=%d, want hit=%v actual=%d", hit, actual, c.hit, c.actual)
              }
          })
      }
  }
  ```
  跑红。

- [ ] **Step 2（绿）: 实现 `evaluator.go` 的 `EvaluateConsecutiveFail`**
  ```go
  package logdegrade

  type Event struct {
      TS     int64 // 秒级 unix
      Failed bool
  }

  // EvaluateConsecutiveFail 对照 _legacy:136-174。events 按时间降序（0=最新）。
  // 取最新 n 条：不足 n 条不命中；这 n 条全部 Failed 才命中（len(failed)==n）。
  func EvaluateConsecutiveFail(events []Event, n int64) (hit bool, actual int) {
      if n <= 0 || int64(len(events)) < n {
          return false, 0
      }
      latest := events[:n]
      failed := 0
      for _, e := range latest {
          if e.Failed { failed++ }
      }
      if int64(failed) == n { // ==，对照 legacy 全失败语义
          return true, failed
      }
      return false, 0
  }
  ```
  跑绿。commit：`test(ops-site/logdegrade): consecutive_fail golden cases vs _legacy`

## Task B5: evaluator — window_fail_count 窗口判定（黄金对照用例 ④，对照 _legacy）

**Files:**
- Modify: `internal/feature/logdegrade/evaluator.go`（追加 `EvaluateWindowFailCount`）
- Test: `internal/feature/logdegrade/evaluator_window_test.go`

**对照源（强制）**：`internal/_legacy/cron/probe/evaluator.go:177-215` `evaluateWindowFailCount`。精确算法：
- `windowStart = now - WindowSec 秒`。
- `GetSince(channelID, windowStart)` 取窗口内记录（legacy repo `GetSince` 语义：`ts >= windowStart`，**闭区间下界**）。
- 统计失败数；**`len(failed) >= WindowCount`** 触发（**>=** 非 ==）。
- 含义：过去 WindowSec 秒内累计失败 >= WindowCount 即命中，抗抖动。

边界锁定要点：窗口下界 `ts >= now-WindowSec`（含等于）；触发阈值 `>=`（含等于）；恰在窗口边界的事件计入。

- [ ] **Step 1（TDD 红）: 写 `evaluator_window_test.go`（窗口边界 + 阈值边界）**
  ```go
  package logdegrade

  import "testing"

  // 对照 _legacy evaluateWindowFailCount：
  //   windowStart = now - windowSec；事件 ts >= windowStart 计入（闭下界）；failed >= windowCount 命中。
  func TestEvaluateWindow_GoldenVsLegacy(t *testing.T) {
      const now int64 = 10000
      windowSec := int64(300) // 窗口 [9700, now]
      windowCount := int64(3)

      cases := []struct {
          name   string
          events []Event // 任意序，含 TS
          hit    bool
          actual int
      }{
          {"窗口内3次失败=命中(>=)", []Event{
              {TS: 9800, Failed: true}, {TS: 9900, Failed: true}, {TS: 9950, Failed: true}}, true, 3},
          {"窗口内2次失败<3=不命中", []Event{
              {TS: 9800, Failed: true}, {TS: 9900, Failed: true}}, false, 0},
          {"窗口内4次失败>=3=命中", []Event{
              {TS: 9750, Failed: true}, {TS: 9800, Failed: true}, {TS: 9900, Failed: true}, {TS: 9950, Failed: true}}, true, 4},
          {"恰在下界9700计入(闭区间)", []Event{
              {TS: 9700, Failed: true}, {TS: 9800, Failed: true}, {TS: 9900, Failed: true}}, true, 3},
          {"早于下界9699不计入", []Event{
              {TS: 9699, Failed: true}, {TS: 9800, Failed: true}, {TS: 9900, Failed: true}}, false, 0},
          {"窗口内含成功只计失败", []Event{
              {TS: 9800, Failed: true}, {TS: 9850, Failed: false}, {TS: 9900, Failed: true}, {TS: 9950, Failed: true}}, true, 3},
          {"窗口外失败多但内不足", []Event{
              {TS: 9000, Failed: true}, {TS: 9100, Failed: true}, {TS: 9200, Failed: true}, {TS: 9900, Failed: true}}, false, 0},
      }
      for _, c := range cases {
          t.Run(c.name, func(t *testing.T) {
              hit, actual := EvaluateWindowFailCount(c.events, now, windowSec, windowCount)
              if hit != c.hit || (hit && actual != c.actual) {
                  t.Errorf("hit=%v actual=%d, want hit=%v actual=%d", hit, actual, c.hit, c.actual)
              }
          })
      }
  }
  ```
  跑红。

- [ ] **Step 2（绿）: 实现 `EvaluateWindowFailCount`**
  ```go
  // EvaluateWindowFailCount 对照 _legacy:177-215。
  // windowStart = now - windowSec；ts >= windowStart 计入（闭下界，对照 legacy GetSince）；
  // 失败数 >= windowCount 命中（>=，对照 legacy）。
  func EvaluateWindowFailCount(events []Event, now, windowSec, windowCount int64) (hit bool, actual int) {
      if windowSec <= 0 || windowCount <= 0 {
          return false, 0
      }
      windowStart := now - windowSec
      failed := 0
      for _, e := range events {
          if e.TS >= windowStart && e.Failed { // 闭下界 + 仅失败
              failed++
          }
      }
      if int64(failed) >= windowCount { // >=，对照 legacy
          return true, failed
      }
      return false, 0
  }
  ```
  跑绿。commit：`test(ops-site/logdegrade): window_fail_count golden cases vs _legacy`

> **对照用例归档说明**：黄金用例 ③④（consecutive_fail / window_fail_count）位于 `evaluator_consecutive_test.go` 与 `evaluator_window_test.go`，直接锁定 _legacy `evaluator.go` 的计数窗口边界（闭下界）与触发运算符（==/>=），满足契约 §7 + spec §10 强制对照要求。

## Task B6: degrade_job（读日志→过滤→判定→执行→钉钉）

**Files:**
- Create: `internal/feature/logdegrade/degrade_job.go`
- Test: `internal/feature/logdegrade/degrade_job_test.go`

spec §7.4 完整链路：interval job → `Upstream(station).SQLExec("report.error_logs_recent", {cutoff_sec, n})` 读错误日志 → 按 rule.ConfigJSON 过滤 → 按 channel 分组成 Event 序列 → 对每条 enabled rule 跑判定 → 命中按 action 执行（disable 走 `Upstream.DisableChannel`；alert 仅告警；noop 仅记事件）→ 写 `degradation_event` → `Notify.Send` 钉钉。**只禁不恢复**。

job 持有 `store`、`upstreamFn func(station) shell.Upstream`、`notify`、`station`、`logger`、`lookbackSec`（拉日志回溯窗，取所有规则最大 window_sec 与一个下限的较大值）。

- [ ] **Step 1（TDD 红）: 写 `degrade_job_test.go`**
  mock `shell.Upstream`（`SQLExec` 返回构造的错误日志行；记录 `DisableChannel` 调用），mock `notify`，内存库塞规则。验证：
  - window_fail_count 规则命中 → `DisableChannel(channelID)` 调用 1 次 + 写 1 条 event + Notify.Send 1 次。
  - action=alert 命中 → **不**调 DisableChannel，但 Notify.Send + 写 event。
  - action=noop 命中 → 不调 DisableChannel、不 Notify，仅写 event。
  - ConfigJSON 过滤掉全部错误 → 不命中。
  - disabled 规则 → 跳过。
  - SQLExec 返回错误 → job 返回 error（调度器记 log 跳过本轮，spec §9），不 panic。
  - 多 channel：A 命中 B 不命中 → 只禁 A。
  ```go
  func TestDegradeJob_WindowHitDisables(t *testing.T) {
      db := newTestDB(t) // logdegrade 内存库
      st := NewStore(db)
      ctx := context.Background()
      ws, wc := int64(300), int64(3)
      st.CreateRule(ctx, Rule{Name:"R1", Type:TypeWindowFailCount, WindowSec:&ws, WindowCount:&wc, Action:ActionDisable, Enabled:true})

      up := &mockUpstream{errorLogs: []ErrorLog{
          {ID:1, ChannelID:7, CreatedAt: nowSec()-10, Content:"429 rate_limit"},
          {ID:2, ChannelID:7, CreatedAt: nowSec()-20, Content:"429 rate_limit"},
          {ID:3, ChannelID:7, CreatedAt: nowSec()-30, Content:"429 rate_limit"},
      }}
      spy := &spyNotify{}
      job := &DegradeJob{store: st, upstreamFn: func(string) shell.Upstream { return up }, notify: spy, station: "cn", lookbackSec: 3600}
      if err := job.runOnce(ctx); err != nil { t.Fatal(err) }
      if up.disabledCalls[7] != 1 { t.Fatalf("want channel 7 disabled once, got %d", up.disabledCalls[7]) }
      if spy.count != 1 { t.Fatalf("want 1 notify, got %d", spy.count) }
      if n := st.countEvents(ctx); n != 1 { t.Fatalf("want 1 event, got %d", n) }
  }
  ```
  跑红。

- [ ] **Step 2（绿）: 实现 `degrade_job.go`**
  `runOnce(ctx)`：
  1. `cutoff := now - lookbackSec`；`res, err := upstreamFn(station).SQLExec(ctx, "report.error_logs_recent", {"cutoff_sec": cutoff, "n": 1000})`；err 直接返回（调度器处理）。
  2. 把 `res.Rows`（按 Columns 映射）解析成 `[]ErrorLog`（id/created_at/channel_id/content/model_name）。
  3. `rules := store.ListEnabledRules`。对每条 rule：
     a. `filter := ParseFilter(rule.ConfigJSON)`；`filtered := filter.Apply(logs)`。
     b. 按 `channel_id` 分组 → 每组转 `[]Event{TS: created_at, Failed: true}`（错误日志即失败；按 TS 降序排）。
     c. 按 rule.Type 调 `EvaluateConsecutiveFail`(events, *FailCount) 或 `EvaluateWindowFailCount`(events, now, *WindowSec, *WindowCount)。
     d. 命中 → `applyAction(rule, channelID, actual)`：
        - `ActionDisable`：`upstreamFn(station).DisableChannel(ctx, channelID)`（失败记 log 不中断其余）。
        - 所有 action（含 alert/noop）：`store.InsertEvent(event)`。
        - `ActionDisable`/`ActionAlert`：`notify.Send(ctx, alert.DegradeMarkdown(rule, channelID, actual))`；`ActionNoop` 不告警。
  4. 返回 nil（个别 channel/rule 失败只记 log）。
  > **去重**：同一 channel 同一 rule 在禁用后无新流量→无新错误日志→自然不再命中（日志驱动固有特性）；action=alert 类可能重复告警，**本期不做 alert 去重**（spec 未要求，留待 evolve；与 balance 边沿去重不同——logdegrade 命中即事件，审计需要每次记录）。
  `Jobs()` 暴露 `{Name:"logdegrade.scan", Interval: 1*time.Minute, Run: job.runOnce}`（interval 可由 .env 调，默认 1min）。
  跑绿。commit：`feat(ops-site/logdegrade): degrade scan job (filter→evaluate→action→notify)`

## Task B7: handler（/f/logdegrade/ API + 实时规则解读）

**Files:**
- Create: `internal/feature/logdegrade/handler.go`
- Create: `internal/feature/logdegrade/explain.go`
- Test: `internal/feature/logdegrade/explain_test.go`

API：
- `GET    /f/logdegrade/api/rules` — 规则列表（含每条近24h命中数 `CountEventsByRule`）。
- `POST   /f/logdegrade/api/rules` — 新建。
- `PUT    /f/logdegrade/api/rules/{id}` — 更新。
- `DELETE /f/logdegrade/api/rules/{id}` — 删除（保留 event）。
- `GET    /f/logdegrade/api/events?limit=` — 最近命中事件（审计表）。
- `POST   /f/logdegrade/api/explain` — 实时规则解读（参数翻译成人话，UI 弹窗实时调用）。

- [ ] **Step 1（TDD 红）: 写 `explain_test.go`（规则解读纯函数，可单测）**
  ```go
  func TestExplainRule(t *testing.T) {
      n := int64(3)
      r1 := Rule{Type: TypeConsecutiveFail, FailCount: &n, Action: ActionDisable}
      got := ExplainRule(r1)
      // 期望包含"连续 3 次" + "禁用"
      if !strings.Contains(got, "连续 3 次") || !strings.Contains(got, "禁用") {
          t.Errorf("explain consecutive: %q", got)
      }
      ws, wc := int64(300), int64(5)
      r2 := Rule{Type: TypeWindowFailCount, WindowSec: &ws, WindowCount: &wc, Action: ActionAlert}
      got2 := ExplainRule(r2)
      // 期望含"5 分钟内"（300s）+ "5 次" + "仅告警"
      if !strings.Contains(got2, "5 次") || !strings.Contains(got2, "告警") {
          t.Errorf("explain window: %q", got2)
      }
  }
  ```
  跑红。

- [ ] **Step 2（绿）: 实现 `explain.go`**
  `ExplainRule(r Rule) string`：把判定类型+参数+动作翻译成中文人话。窗口秒转友好单位（300→"5 分钟"）。Action 映射：disable→"自动禁用渠道"、alert→"仅钉钉告警不禁用"、noop→"仅记录命中"。附加错误码/关键词过滤说明（若 ConfigJSON 非空）。

- [ ] **Step 3（绿）: 实现 `handler.go`**
  rule CRUD + events 查询 + explain（解析 body 成 Rule 调 `ExplainRule`）。错误归一 `{error,code}`。
  跑绿。commit：`feat(ops-site/logdegrade): handlers + real-time rule explain`

## Task B8: UI（//go:embed）

**Files:**
- Create: `internal/feature/logdegrade/ui.go` + `ui/index.html`

参考 `mockups/logdegrade.html` + 基线 class。

- [ ] **Step 1: `ui.go`**（`//go:embed ui/index.html`，同范式）。
- [ ] **Step 2: `ui/index.html`**：
  - 顶部**机制说明 banner**：强调"query-only 读日志驱动 / 自动禁用 / **不自动恢复**（恢复去渠道页）"。
  - 规则列表 `.tc`：规则名 / 判定类型 / 触发条件（人话，调 explain 或前端拼）/ 命中动作 / 近24h命中数 / 启用开关 / 编辑·删除。
  - **新建/编辑弹窗**：判定类型**卡片式二选一**（两张卡 consecutive_fail / window_fail_count，点击高亮并切换下方参数框）+ 参数填写（FailCount 或 WindowSec+WindowCount）+ 动作下拉（disable/alert/noop）+ **错误码/内容过滤折叠区**（可选，error_codes 逗号分隔 / keywords 逗号分隔，拼成 config_json）+ **实时规则解读**框（onchange 调 `/api/explain` 显示人话）。
  - **"最近命中事件"表**：时间 / 渠道 / 命中规则 / 动作 / 详情，查 `/api/events`。
  - 错误 toast。
  commit：`feat(ops-site/logdegrade): embedded vanilla UI`

## Task B9: feature.go + 注册

**Files:**
- Create: `internal/feature/logdegrade/feature.go`
- Modify: 外壳 feature 注册表

- [ ] **Step 1: `feature.go`**（同 balance 范式）：`ID()="logdegrade"`、`Title()="日志降级"`、`Migrations()` 返回 `migrations()`、`Mount` 挂 UI+API 并 `NewStore(deps.LocalDB("logdegrade"))`、`Jobs()` 返回 `{Name:"logdegrade.scan", Interval: scanInterval, Run: job.runOnce}`。job 的 `station` 取默认 station 或 .env 指定（`OPS_LOGDEGRADE_STATION`，默认 `Registry.Default().ID`）；`upstreamFn` = `deps.Upstream`。
- [ ] **Step 2: 注册到外壳**，`OPS_FEATURES=logdegrade` 开关。
- [ ] **Step 3: 验证**
  ```bash
  cd ops-site && go build ./... && go test ./internal/feature/logdegrade/... -v
  ```
  commit：`feat(ops-site/logdegrade): wire feature + jobs registration`

---

# 功能组 C：alert 钉钉告警（共享 notify 业务封装）

> spec §7.1/§7.4。`notify.DingTalk` 横切组件由 P0 提供（`Send(ctx, markdown)`）。alert 包**不重建 webhook**，而是把"余额告警""降级命中"两类业务事件渲染成统一钉钉 Markdown，供 balance/logdegrade job 复用。再加一个极简"测试发送"页验证 webhook 连通。
>
> 改造说明：legacy `internal/_legacy/alert/` 是 SMTP+多渠道+dedup 重组件，P3 砍到只剩 Markdown 渲染 + 复用 P0 `notify.DingTalk`。dedup 不在 alert 层做——balance 已在状态机层去重（Task A4），logdegrade 命中即审计事件不去重（Task B6 决策）。

## Task C1: alert Markdown 渲染（共享函数）

**Files:**
- Create: `internal/feature/alert/alert.go`
- Test: `internal/feature/alert/alert_test.go`

> **落地顺序提示**：balance Task A6 与 logdegrade Task B6 已引用 `alert.BalanceMarkdown` / `alert.DegradeMarkdown`。实现时本 Task 的两个渲染函数应在 A6 之前先落最小可用版（可先放 balance 包内临时函数，C1 收口时统一抽到 alert 包并改引用）。推荐：A 组开始前先做 C1 Step 1-2，再回 A6。

- [ ] **Step 1（TDD 红）: 写 `alert_test.go`**
  ```go
  package alert

  import (
      "strings"
      "testing"
  )

  func TestBalanceMarkdown(t *testing.T) {
      md := BalanceMarkdown("站A", 45.5, 100)
      if !strings.Contains(md, "站A") || !strings.Contains(md, "45.5") || !strings.Contains(md, "100") {
          t.Errorf("balance md missing fields: %q", md)
      }
      if !strings.Contains(md, "余额") {
          t.Errorf("balance md missing title: %q", md)
      }
  }

  func TestDegradeMarkdown(t *testing.T) {
      md := DegradeMarkdown("R1", 7, "disable", 5)
      if !strings.Contains(md, "R1") || !strings.Contains(md, "7") || !strings.Contains(md, "5") {
          t.Errorf("degrade md missing fields: %q", md)
      }
  }
  ```
  跑红。

- [ ] **Step 2（绿）: 实现 `alert.go`**
  ```go
  package alert

  import "fmt"

  // BalanceMarkdown 余额跌破阈值告警（供 balance poll job）。
  func BalanceMarkdown(targetName string, balance, threshold float64) string {
      return fmt.Sprintf(
          "### ⚠️ 余额不足告警\n\n"+
              "- 站点：**%s**\n"+
              "- 当前余额：**%.2f USD**\n"+
              "- 告警阈值：%.2f USD\n",
          targetName, balance, threshold)
  }

  // DegradeMarkdown 降级规则命中告警（供 logdegrade scan job）。
  func DegradeMarkdown(ruleName string, channelID int64, action string, actual int) string {
      actionText := map[string]string{
          "disable": "已自动禁用渠道",
          "alert":   "仅告警（未禁用）",
          "noop":    "仅记录",
      }[action]
      return fmt.Sprintf(
          "### 🔻 渠道降级命中\n\n"+
              "- 规则：**%s**\n"+
              "- 渠道 ID：**%d**\n"+
              "- 失败计数：%d\n"+
              "- 处置：**%s**\n"+
              "> 自动禁用不自动恢复，确认无误后请到渠道页人工恢复。\n",
          ruleName, channelID, actual, actionText)
  }
  ```
  跑绿。commit：`feat(ops-site/alert): shared dingtalk markdown renderers`

## Task C2: alert 测试发送页（极简 Feature）

**Files:**
- Create: `internal/feature/alert/feature.go` + `handler.go` + `ui.go` + `ui/index.html`
- Test: `internal/feature/alert/feature_test.go`

极简页：展示当前 webhook 配置状态（只读，**不显示 webhook 全文**，脱敏显示尾部）+ "发送测试消息"按钮（调 `Deps.Notify.Send` 推一条测试 Markdown）。

- [ ] **Step 1（TDD 红）: 写 `feature_test.go`**
  mock `notify.DingTalk`，打 `POST /f/alert/api/test` → 断言 `Send` 被调一次、Markdown 含"测试"字样；`Send` 返回 error 时 handler 返回 `{error,code}`。

- [ ] **Step 2（绿）: 实现 `feature.go`/`handler.go`/`ui.go`**
  `ID()="alert"`、`Title()="告警通知"`、`Jobs()`/`Migrations()` 返回 nil（无状态、无本地库——dedup 已下放）。
  - `GET  /f/alert/` — UI。
  - `GET  /f/alert/api/config` — 返回 webhook 是否已配置（bool）+ 脱敏尾部。
  - `POST /f/alert/api/test` — `deps.Notify.Send(ctx, "### ✅ 钉钉告警测试\n\n这是一条来自 ops-site 的测试消息。")`。
  - `ui/index.html`：配置状态卡 + 测试发送按钮 + 结果 toast。
  跑绿。

- [ ] **Step 3: 注册** `OPS_FEATURES=alert`。验证 `cd ops-site && go build ./... && go test ./internal/feature/alert/... -v`。
  commit：`feat(ops-site/alert): test-send feature page`

---

# 功能组 D：dashboard 渠道健康总览（多维分析，有状态预聚合）

> spec §7.8。单站内多维数据分析平台（D3 仅限不做跨 station 聚合，单站内多维不冲突）。命名空间 `analytics`，文件 `data/analytics.db`。核心：interval job 按天增量拉主站 logs → 落本地全维度组合聚合表 `analytics_daily` → 所有维度分析查本地表（主站零压力），当天数据 = 本地聚合 + 当天增量 query 拼接。
>
> **口径（核实）**：金额 USD = `quota/500000`；错误率 = `error_count / (consume_count + error_count)`；缓存 token 在 `logs.Other` JSON（`cache_tokens`/`cache_creation_tokens`/`_5m`/`_1h`）；`created_at` 秒级。

### 设计决策 D-DASH-1：缓存 token 的聚合路径

主站 SQL 层无法跨库统一解析 JSON（SQLite/MySQL/PG 的 JSON 函数语法不一，违反主站 Rule 2 三库兼容）。故 `analytics.logs_daily_agg`（Task 0）只聚合标量列。缓存 token 由 **agg_job 在 ops-site 侧解析**：job 额外用一个明细模板 `analytics.cache_logs_daily`（拉当天 type=2 日志的 `id, channel_id, user_id, token_id, model_name, prompt_tokens, completion_tokens, other`），在 Go 侧解析 `other` JSON 累加 cache_tokens/cache_creation_tokens 到对应维度组合。**权衡**：明细行数大但只拉一天、且 job 后台跑，可接受；analytics_daily 存预聚合结果，查询端零 JSON 解析。

> 该模板在本 Task 内 seed（追加到主站 `sql_template_seed.go`，与 Task 0 同文件）：
> ```sql
> -- analytics.cache_logs_daily（query, MinRole 10）
> SELECT channel_id, channel_name, user_id, username, token_id, token_name, model_name, other
> FROM logs WHERE type = 2 AND created_at >= @from_sec AND created_at < @to_sec
> -- params: from_sec int64, to_sec int64
> ```
> MaxRows 设大（如 200000）、TimeoutMs 30000。若单日明细超限，job 分页按 channel_id 区间多次拉（实现期按主站实际数据量定，见 R3）。

## Task D1: analytics migrations

**Files:**
- Create: `internal/feature/dashboard/migrations.go`

- [ ] **Step 1: 写 `migrations.go`**
  全维度组合主键（date + 四维），指标累加列。`agg_state` 单行表记录"已聚合到哪天"支持增量。
  ```go
  package dashboard

  func migrations() []string {
      return []string{
          `CREATE TABLE IF NOT EXISTS analytics_daily (
              date         TEXT    NOT NULL,                 -- YYYY-MM-DD
              channel_id   INTEGER NOT NULL,
              channel_name TEXT    NOT NULL DEFAULT '',
              user_id      INTEGER NOT NULL,
              username     TEXT    NOT NULL DEFAULT '',
              token_id     INTEGER NOT NULL,
              token_name   TEXT    NOT NULL DEFAULT '',
              model_name   TEXT    NOT NULL DEFAULT '',
              count                  INTEGER NOT NULL DEFAULT 0, -- 消费成功调用数(type=2)
              quota                  REAL    NOT NULL DEFAULT 0, -- 内部单位累加
              prompt_tokens          INTEGER NOT NULL DEFAULT 0,
              completion_tokens      INTEGER NOT NULL DEFAULT 0,
              cache_tokens           INTEGER NOT NULL DEFAULT 0, -- Other.cache_tokens 累加
              cache_creation_tokens  INTEGER NOT NULL DEFAULT 0, -- Other.cache_creation_tokens 累加
              error_count            INTEGER NOT NULL DEFAULT 0, -- type=5 累加
              PRIMARY KEY (date, channel_id, user_id, token_id, model_name)
          )`,
          `CREATE INDEX IF NOT EXISTS idx_analytics_daily_date ON analytics_daily(date)`,
          `CREATE TABLE IF NOT EXISTS agg_state (
              id              INTEGER PRIMARY KEY CHECK (id = 1), -- 单行
              last_agg_date   TEXT NOT NULL DEFAULT ''            -- 已完整聚合到的最后日期 YYYY-MM-DD
          )`,
      }
  }
  ```
  commit：`feat(ops-site/dashboard): analytics_daily migrations`

## Task D2: Other JSON 解析 + 派生指标

**Files:**
- Create: `internal/feature/dashboard/otherjson.go`
- Test: `internal/feature/dashboard/otherjson_test.go`

- [ ] **Step 1（TDD 红）: 写 `otherjson_test.go`**
  ```go
  package dashboard

  import "testing"

  func TestParseCacheTokens(t *testing.T) {
      cases := []struct {
          name              string
          other             string
          cacheRead         int64
          cacheCreate       int64
      }{
          {"完整", `{"cache_tokens":100,"cache_creation_tokens":40,"cache_creation_tokens_5m":30,"cache_creation_tokens_1h":10}`, 100, 40},
          {"仅读", `{"cache_tokens":50}`, 50, 0},
          {"空JSON", `{}`, 0, 0},
          {"空串", ``, 0, 0},
          {"非法JSON容错", `{bad`, 0, 0},
          {"浮点转整", `{"cache_tokens":100.0}`, 100, 0},
      }
      for _, c := range cases {
          t.Run(c.name, func(t *testing.T) {
              r, w := ParseCacheTokens(c.other)
              if r != c.cacheRead || w != c.cacheCreate {
                  t.Errorf("got read=%d create=%d want %d/%d", r, w, c.cacheRead, c.cacheCreate)
              }
          })
      }
  }

  func TestDerivedMetrics(t *testing.T) {
      // 纯新输入 = prompt - cache_read - cache_create；缓存命中率 = cache_read/prompt
      d := DeriveTokenBreakdown(1000, 500, 200, 100) // prompt, completion, cacheRead, cacheCreate
      if d.NetInput != 700 { t.Errorf("net input: %d", d.NetInput) }           // 1000-200-100
      if d.CacheHitRate < 0.199 || d.CacheHitRate > 0.201 { t.Errorf("hit rate: %v", d.CacheHitRate) } // 200/1000
  }
  ```
  跑红。

- [ ] **Step 2（绿）: 实现 `otherjson.go`**
  `ParseCacheTokens(other string) (cacheRead, cacheCreate int64)`：解析 JSON，取 `cache_tokens` 与 `cache_creation_tokens`（数值可能是 float，统一转 int64）；非法/空 → 0,0（容错不报错）。`DeriveTokenBreakdown(prompt, completion, cacheRead, cacheCreate int64) TokenBreakdown`：派生 纯新输入(`prompt-cacheRead-cacheCreate`，下限 0)、缓存读写比(`cacheRead/cacheCreate`，分母 0 → 0)、缓存命中率(`cacheRead/prompt`，分母 0 → 0)。
  跑绿。commit：`feat(ops-site/dashboard): Other JSON cache token parsing + derived metrics`

## Task D3: store（analytics_daily upsert + 多维聚合查询）

**Files:**
- Create: `internal/feature/dashboard/store.go`
- Test: `internal/feature/dashboard/store_test.go`

`database/sql`。两类操作：(1) agg_job 写入用 upsert（SQLite `INSERT ... ON CONFLICT(...) DO UPDATE SET col=col+excluded.col` 累加）；(2) 查询端按维度 group + 多指标聚合。

- [ ] **Step 1（TDD 红）: 写 `store_test.go`（upsert 幂等 + 五维聚合 + 指标正确）**
  ```go
  package dashboard

  func TestUpsertAndAggregate(t *testing.T) {
      s := NewStore(newTestDB(t))
      ctx := context.Background()
      // 同维度组合两次 upsert 应累加（验证幂等增量）
      row := DailyRow{Date:"2026-06-14", ChannelID:1, ChannelName:"chA", UserID:10, TokenID:100, ModelName:"gpt-5.5",
          Count:5, Quota:500000, PromptTokens:1000, CompletionTokens:500, CacheTokens:200, CacheCreationTokens:100, ErrorCount:1}
      s.UpsertDaily(ctx, row)
      s.UpsertDaily(ctx, row) // 再来一次
      // 按渠道维度聚合：金额 = quota/500000 累加
      res, _ := s.AggregateByDim(ctx, DimChannel, "2026-06-14", "2026-06-14", Filter{})
      if len(res) != 1 { t.Fatalf("want 1 channel row, got %d", len(res)) }
      r := res[0]
      if r.Count != 10 { t.Errorf("count not accumulated: %d", r.Count) }       // 5+5
      if r.QuotaUSD != 2.0 { t.Errorf("usd: %v", r.QuotaUSD) }                   // 1000000/500000
      if r.ErrorCount != 2 { t.Errorf("err: %d", r.ErrorCount) }
      // 错误率 = error/(count+error) = 2/(10+2)
      if r.ErrorRate < 0.166 || r.ErrorRate > 0.167 { t.Errorf("error rate: %v", r.ErrorRate) }
  }

  func TestAggregate_AllFiveDims(t *testing.T) {
      // 塞多组合数据，分别按 channel/user/token/model/date 聚合，断言分组数与排序（金额降序）
  }
  ```
  跑红。

- [ ] **Step 2（绿）: 实现 `store.go`**
  ```go
  package dashboard

  type Dim string
  const (
      DimChannel Dim = "channel"
      DimUser    Dim = "user"
      DimToken   Dim = "token"
      DimModel   Dim = "model"
      DimDate    Dim = "date"
  )

  type Filter struct {
      UserID int64 // 0 = 不过滤
  }

  type DailyRow struct { /* 全维度组合 + 指标，对应表列 */ }

  type AggRow struct {
      Key                 string  // 维度值（渠道名/用户名/令牌名/模型名/日期）
      KeyID               int64
      Count               int64
      QuotaUSD            float64
      PromptTokens        int64
      CompletionTokens    int64
      CacheTokens         int64
      CacheCreationTokens int64
      ErrorCount          int64
      ErrorRate           float64
  }
  ```
  `AggregateByDim(ctx, dim, fromDate, toDate, filter)`：按 dim 选 `GROUP BY` 列（channel→`channel_id, channel_name`，user→`user_id, username`，token→`token_id, token_name`，model→`model_name`，date→`date`），`WHERE date BETWEEN ? AND ?`（+ filter.UserID>0 时加 `AND user_id=?`），`SELECT SUM(count), SUM(quota), SUM(prompt_tokens)...`，按 `SUM(quota) DESC` 排。Go 侧算 `QuotaUSD = quota/500000`、`ErrorRate = errorCount/(count+errorCount)`（分母 0 → 0）。
  upsert：
  ```sql
  INSERT INTO analytics_daily(date,channel_id,channel_name,user_id,username,token_id,token_name,model_name,
      count,quota,prompt_tokens,completion_tokens,cache_tokens,cache_creation_tokens,error_count)
  VALUES(?,...)
  ON CONFLICT(date,channel_id,user_id,token_id,model_name) DO UPDATE SET
      count=count+excluded.count, quota=quota+excluded.quota,
      prompt_tokens=prompt_tokens+excluded.prompt_tokens,
      completion_tokens=completion_tokens+excluded.completion_tokens,
      cache_tokens=cache_tokens+excluded.cache_tokens,
      cache_creation_tokens=cache_creation_tokens+excluded.cache_creation_tokens,
      error_count=error_count+excluded.error_count,
      channel_name=excluded.channel_name, username=excluded.username, token_name=excluded.token_name
  ```
  > **幂等性注意**：upsert 累加意味着重复跑同一天会**翻倍**。故 agg_job 对"重算某天"必须先 `DELETE FROM analytics_daily WHERE date=?` 再插（见 Task D4）。upsert 累加仅用于**单次聚合内**把明细行合并进组合（同一 job run 内多条明细 → 同组合累加）。
  额外方法：`DeleteByDate(ctx, date)`、`GetAggState/SetAggState(ctx, lastDate)`、`KPISummary(ctx, from, to, filter)`（总调用/总token/总USD/成功率/错误数）、`TokenBreakdownByToken(ctx, tokenID, from, to)`（令牌下钻）。
  跑绿。commit：`feat(ops-site/dashboard): analytics store (upsert + multi-dim aggregate)`

## Task D4: agg_job（按天增量拉主站 logs → 落 analytics_daily）

**Files:**
- Create: `internal/feature/dashboard/agg_job.go`
- Test: `internal/feature/dashboard/agg_job_test.go`

按天增量聚合。逻辑：
1. 读 `agg_state.last_agg_date`，确定要补的日期区间 `[last_agg_date+1, 昨天]`（历史完整天）+ **今天（每轮重算）**。
2. 对每个待聚合日期 `D`：
   a. `from_sec = D 当日 00:00 本地时区 unix秒`，`to_sec = 次日 00:00`。
   b. 标量聚合：`Upstream(station).SQLExec("analytics.logs_daily_agg", {from_sec, to_sec})` → 得各维度组合的 count/quota/error_count/prompt/completion。
   c. 缓存补充：`SQLExec("analytics.cache_logs_daily", {from_sec, to_sec})` → 逐行 `ParseCacheTokens(other)` 按组合键累加 cache_tokens/cache_creation_tokens。
   d. 合并 b+c 成 `[]DailyRow`（按 date+四维组合键 join）。
   e. **先 `DeleteByDate(D)` 再批量 `UpsertDaily`**（保证重算幂等不翻倍）。
3. 历史天聚合成功后 `SetAggState(昨天)`；今天不写 last_agg_date（今天要反复重算保实时）。

- [ ] **Step 1（TDD 红）: 写 `agg_job_test.go`**
  mock `shell.Upstream`：`SQLExec` 按模板名返回不同 `SQLResult`（标量聚合行 / 含 other 的明细行）。验证：
  - 单日聚合：mock 返回 2 个维度组合 + 缓存明细 → `analytics_daily` 落 2 行、cache_tokens 正确累加、QuotaUSD 经查询正确。
  - 重算同一天（连跑两次 runOnce）→ 行数与指标**不翻倍**（验证 DeleteByDate 幂等）。
  - last_agg_date 推进：历史天聚合后 agg_state 更新到昨天。
  - 缓存模板返回非法 other → 该行 cache=0，不影响标量。
  - SQLExec 报错 → runOnce 返回 error（调度器记 log）。
  ```go
  func TestAggJob_IdempotentRecompute(t *testing.T) {
      s := NewStore(newTestDB(t))
      up := &mockUpstream{
          scalarRows: [][]any{{1,"chA",10,"u1",100,"tk1","gpt-5.5", float64(5), float64(500000), int64(1), int64(1000), int64(500)}},
          cacheRows:  [][]any{{1,"chA",10,"u1",100,"tk1","gpt-5.5", `{"cache_tokens":200,"cache_creation_tokens":100}`}},
      }
      job := &AggJob{store: s, upstreamFn: func(string) shell.Upstream { return up }, station: "cn"}
      _ = job.aggregateDay(context.Background(), "2026-06-14")
      _ = job.aggregateDay(context.Background(), "2026-06-14") // 重算
      res, _ := s.AggregateByDim(context.Background(), DimChannel, "2026-06-14", "2026-06-14", Filter{})
      if len(res) != 1 || res[0].Count != 5 { // 不翻倍
          t.Fatalf("recompute not idempotent: %+v", res)
      }
      if res[0].CacheTokens != 200 {
          t.Errorf("cache tokens: %d", res[0].CacheTokens)
      }
  }
  ```
  跑红。

- [ ] **Step 2（绿）: 实现 `agg_job.go`**
  `AggJob{store, upstreamFn, station, logger, retentionDays}`。`runOnce` 算待聚合日期集合（依赖系统时区 `time.Now()`），逐日调 `aggregateDay`；末尾 `DeleteByDate` 清理超 `retentionDays`（如 30 天）的旧聚合。`aggregateDay` 实现上述 2.a-e。列映射按 `SQLResult.Columns` 名称定位（不硬编码列序，防模板列序变更）。
  `Jobs()` 暴露 `{Name:"dashboard.aggregate", Interval: 10*time.Minute, Run: job.runOnce}`（10min 刷新当天 + 补历史；当天数据实时性靠此 + 查询端拼接）。
  > **当天实时拼接（查询端）**：spec §7.8 "当天数据 = 本地聚合 + 当天增量 query 拼接"。本计划落地为：agg_job 每 10min 已把当天重算进 analytics_daily，查询端直接读本地表即可达到 10min 级实时。**更细实时**（查询时再补最近 10min 增量）列为可选增强 R4，本期默认 10min 粒度，UI 标注"数据延迟约 10 分钟"。
  跑绿。commit：`feat(ops-site/dashboard): daily incremental aggregation job`

## Task D5: handler（KPI + 健康摘要 + 五维聚合 + 下钻）

**Files:**
- Create: `internal/feature/dashboard/handler.go`
- Test: `internal/feature/dashboard/handler_test.go`

API：
- `GET /f/dashboard/api/kpi?from=&to=&user_id=` — 概览 KPI（总调用/总Token/总USD/成功率/错误数 + 环比）。
- `GET /f/dashboard/api/health` — 健康摘要三卡数据（被禁渠道 / 余额告警 / 最近降级事件）。
- `GET /f/dashboard/api/agg?dim=channel&metric=quota&from=&to=&user_id=` — 五维 × 多指标聚合（排行榜+条形图数据）。
- `GET /f/dashboard/api/drill?dim=token&id=&from=&to=` — 下钻（令牌维度返回 token 构成；其他维度返回按模型分布/错误码分布）。

**健康摘要跨 feature 数据来源（spec §7.8）**：
- 被禁渠道：`Upstream(station).ChannelList()`（走 `channels_list_all`），筛 `status != 1` 的渠道。⚡自动/👤人工区分：交叉 `degradation_event`（该 channel 近期有 disable 事件 = 自动；否则人工）。
- 最近降级事件：读 `logdegrade` 库的 `degradation_event`（**跨命名空间读**：dashboard 需 `deps.LocalDB("logdegrade")` 只读访问，见决策 D-DASH-2）。
- 余额告警：读 `balance` 库的低于阈值 target（`deps.LocalDB("balance")` 只读 + `StateOf`）。

### 设计决策 D-DASH-2：健康摘要跨库只读

健康摘要要聚合三个 feature 的状态。方案：dashboard feature 在 `Mount` 时除 `LocalDB("analytics")` 外，再取 `LocalDB("logdegrade")` 与 `LocalDB("balance")` 句柄**只读查询**（localstore 按 ns 返回同一文件句柄，多 feature 共享只读安全）。**只读不写**，避免耦合写路径。若对应 feature 未启用（`OPS_FEATURES` 未开），对应库文件可能不存在 → 查询失败时该卡降级为"未启用/无数据"，不影响其余两卡（故障隔离）。

> 替代方案（更解耦但更重）：dashboard 通过 HTTP 调各 feature 的 API 取摘要。本期选直接读库（同进程、零网络、最简），代价是 dashboard 知道另两个 ns 的表结构——可接受（同一仓库、同一团队、P3 内聚）。

- [ ] **Step 1（TDD 红）: 写 `handler_test.go`**
  - kpi：内存 analytics 库塞数据 → 断言 KPI 各字段 + 环比（环比需对比上一周期，mock 两段数据）。
  - agg：dim=channel metric=quota → 排行榜降序；metric=error_rate → 按错误率排序。
  - health：mock `ChannelList` 返回含禁用渠道 + logdegrade 库塞 event + balance 库塞低余额 target → 三卡数据齐全；balance 库缺失 → 该卡降级不报错。
  - drill：dim=token → 返回 token 构成（纯新输入/缓存读写/命中率，调 `DeriveTokenBreakdown`）。

- [ ] **Step 2（绿）: 实现 `handler.go`**
  - 时间范围 from/to 解析为日期串（今日/近7天/近30天/自定义）。
  - agg：调 `store.AggregateByDim`，按 `metric` 选排序键（quota→QuotaUSD desc，count→Count desc，token→prompt+completion desc，error_rate→ErrorRate desc）。
  - health：三卡各自 try（独立 error 处理），组装 `{disabled_channels:[], balance_alerts:[], degrade_events:[]}`。被禁渠道的⚡/👤判定：channel_id 在近 N 天 degradation_event 中有 action=disable → auto，否则 manual。
  - drill：token 维度 `store.TokenBreakdownByToken` + `DeriveTokenBreakdown`；其他维度 group by model_name / 错误分布。
  错误归一 `{error,code}`。
  跑绿。commit：`feat(ops-site/dashboard): handlers (kpi/health/agg/drill)`

## Task D6: UI（//go:embed，多维分析页）

**Files:**
- Create: `internal/feature/dashboard/ui.go` + `ui/index.html`

参考 `mockups/dashboard.html` + 基线 class。运维首页。

- [ ] **Step 1: `ui.go`**（`//go:embed`）。
- [ ] **Step 2: `ui/index.html`**：
  - **顶部统一过滤**：站点下拉(station) + 时间范围(今日/近7天/近30天/自定义) + 用户筛选；改任一项全局重查、各视图联动。标注"数据延迟约 10 分钟"。
  - **概览 KPI 行** `.stats`：总调用次数 / 总 Token / 总消耗金额(USD) / 成功率 / 错误数，每卡带环比箭头。
  - **健康摘要三卡横排**：被禁渠道（⚡自动/👤人工徽章 + "去恢复"链接跳渠道页）/ 余额告警（跌破阈值 target 列表）/ 最近降级事件时间线。异常飘红。
  - **五维度切换 tab**：渠道 / 用户 / 令牌 / 模型 / 时间趋势，一次查一维。
  - **多指标切换**：消耗金额(默认) / 调用次数 / Token / 错误率；排行榜 + 条形图（inline SVG/canvas 零依赖），异常值飘红。
  - **点行下钻**：展开该对象细分。令牌维度显示 token 构成（总消耗/总Token/纯新输入/输出/缓存读/缓存写/缓存读写比/缓存命中率 + 输入构成拆解条）；其他维度显示按模型分布/错误码分布；"深挖"链接跳 BI 报表(report feature)。
  commit：`feat(ops-site/dashboard): embedded multi-dim analytics UI`

## Task D7: feature.go + 注册 + cache 模板 seed 收口

**Files:**
- Create: `internal/feature/dashboard/feature.go`
- Modify: 外壳 feature 注册表；主站 `sql_template_seed.go`（确认 `analytics.cache_logs_daily` 已 seed）

- [ ] **Step 1: `feature.go`**：`ID()="dashboard"`、`Title()="健康总览"`、`Migrations()` 返回 `migrations()`、`Mount` 取 `LocalDB("analytics")`（+ 只读取 `LocalDB("logdegrade")`/`LocalDB("balance")` 供健康摘要，按 D-DASH-2，缺失则置 nil 并在 handler 降级）、`Jobs()` 返回 aggregate job。station 取 .env `OPS_DASHBOARD_STATION` 默认 `Registry.Default().ID`。
- [ ] **Step 2: 确认 Task 0 + D-DASH-1 的三条模板（`analytics.logs_daily_agg`、`analytics.cache_logs_daily`、`report.error_logs_recent` 扩展）均在主站 seed**，跑 `templates-ensure` 文档化。
- [ ] **Step 3: 注册** `OPS_FEATURES=dashboard`。验证 `cd ops-site && go build ./... && go test ./internal/feature/dashboard/... -v`。
  commit：`feat(ops-site/dashboard): wire feature + jobs + template seed`

---

# 收尾：集成验证 + 风险 + 验收映射

## Task Z1: 全量集成验证

**Files:** 无新增（验证 + 可能的注册表小修）

- [ ] **Step 1: 全量构建 + 测试**
  ```bash
  cd ops-site && go build ./... && go test ./... -v
  cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./... && go vet ./model/...
  ```
- [ ] **Step 2: jobs 注册生效验证**
  启动 `OPS_FEATURES=balance,logdegrade,alert,dashboard` 的实例，确认调度器登记 5 个 job：`balance.poll`(5m)、`balance.daily`(1h)、`logdegrade.scan`(1m)、`dashboard.aggregate`(10m)。可加一个外壳层集成测试：构造启用四 feature 的 server，断言 `scheduler` 注册的 job 名集合 == 期望集合。
- [ ] **Step 3: 分库验证**
  确认 `data/balance.db`、`data/logdegrade.db`、`data/analytics.db` 三个独立文件按需创建，各自表齐全（spec §8 分库）。
- [ ] **Step 4: 单功能单站部署验证**
  `OPS_FEATURES=balance` 单开 → 仅 balance 页与 job 生效，不触碰 logdegrade/analytics 库（D1 单功能部署能力）。
  commit：`test(ops-site): P3 integration — jobs registration + db split`

## 风险与待评审项（spec §12 延伸）

| # | 风险/差异 | 处置 |
|---|---|---|
| **R1** | **`logs.created_at` 是秒级**（`time.Now().Unix()`），但既有模板入参名 `cutoff_ms` 且注释称毫秒。spec §7.6 也写"毫秒"。 | 新模板入参统一用 `cutoff_sec`/`from_sec`/`to_sec` 并标注单位；所有 ops-site 侧时间计算用秒。**评审确认**：是否要同步修正既有模板的 `cutoff_ms` 命名（涉及主站，超 P3 范围，建议单独 issue）。 |
| **R2** | **consecutive_fail 在日志驱动下退化**：无成功日志可打断连续失败序列（D-DEG-1）。 | evaluator 纯函数保留 legacy 原义（含 Failed 标志），job 层映射为"最近 N 条错误即命中"。黄金用例 ③ 锁定纯函数原义；job 行为差异已记录。**评审确认**该退化语义可接受，或 consecutive_fail 在日志驱动下应改判定方式。 |
| **R3** | **cache 明细拉取量**：`analytics.cache_logs_daily` 拉单日全量 type=2 明细，大站可能超 MaxRows。 | MaxRows 设 200000；超限时 agg_job 按 channel_id 区间分页多次拉（实现期按主站实际数据量定）。 |
| **R4** | **当天数据实时性**：本期 10min 粒度（agg_job 周期），非秒级实时。 | UI 标注"数据延迟约 10 分钟"；查询时补最近增量列为可选增强，本期不做。 |
| **R5** | **余额查询 SK 本地明文**（spec §12.2 已接受）。 | 只读最低权限，UI 警告"勿用 relay SK"；不重建加密。 |
| **R6** | **跨库只读耦合**（D-DASH-2）：dashboard 直读 logdegrade/balance 库。 | 只读、故障降级、同仓内聚可接受；若未来拆实例则改 HTTP 取摘要。 |
| **R7** | **Jobs() 与 Mount() 调用顺序**：store 在 Mount 初始化，Jobs() 依赖之。 | 实现时按 P0 Server 实际调用序对齐；若 Jobs 先于 Mount 则改惰性取库。Task A10 已标注。 |

## P3 验收标准覆盖映射（spec §11）

| 验收项 | 覆盖 Task | 对照/测试 |
|---|---|---|
| balance（登记表+查余额 job+钉钉告警） | A1-A10 | store_test / poll_job_test / provider_test |
| logdegrade（读日志+规则引擎+自动禁用+钉钉，只禁不恢复） | B1-B9 | degrade_job_test（只禁不恢复语义） |
| alert（钉钉共享组件） | C1-C2 | alert_test / feature_test |
| **logdegrade 窗口判定行为与 _legacy 一致（强制）** | **B4（consecutive）+ B5（window）** | **黄金用例 ③④：`evaluator_consecutive_test.go`/`evaluator_window_test.go`，对照 `_legacy/cron/probe/evaluator.go` 的 ==/>= 与闭下界** |
| **balance 阈值去重行为与 _legacy 一致（强制）** | **A4** | **黄金用例 ②：`dedup_test.go`，对照 `_legacy/service/balancepoll/alerter_integration.go` 状态跳变 + dedupKey** |
| （附）消耗充值跳变分段累加 | A3 | 黄金用例 ①：`consume_test.go` |
| 本地库分库 | A1/B1/D1 + Z1 Step3 | 三独立 .db 文件 |
| jobs 注册生效 | A10/B9/C2/D7 + Z1 Step2 | 调度器 job 名集合断言 |
| dashboard→渠道健康总览（多维分析 + analytics_daily 预聚合 job） | D1-D7 | store_test（五维聚合）/ agg_job_test（增量幂等）/ handler_test（健康摘要） |

## _legacy 对照用例归档总览

强制对照 _legacy 的边界用例集中在三处（契约 §7 + spec §10）：
1. **`internal/feature/logdegrade/evaluator_consecutive_test.go`**（Task B4）— 对照 `_legacy/cron/probe/evaluator.go:136-174`：最新 N 条全失败（`==N`）、不足不触发、夹成功不触发。
2. **`internal/feature/logdegrade/evaluator_window_test.go`**（Task B5）— 对照 `_legacy/cron/probe/evaluator.go:177-215`：`windowStart=now-WindowSec`、闭下界 `ts>=`、触发 `>=WindowCount`、边界点计入。
3. **`internal/feature/balance/dedup_test.go`**（Task A4）— 对照 `_legacy/service/balancepoll/alerter_integration.go`：状态跳变 `prev!=below && cur==below` 才告警、持续不重复、无上次记录不告警、dedupKey=`balance:{id}:insufficient`、`>=` 边界语义。

辅助黄金用例：`balance/consume_test.go`（充值跳变分段累加，Task A3）。

---

**Task 总数：30 个 Task（Task 0 模板；A1-A10 余额；B1-B9 日志降级；C1-C2 告警；D1-D7 总览；Z1 集成验证）。**



















