# 渠道质量中心 实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 新建 ops-site「渠道质量中心」聚合页，以当天错误率评判渠道品质、可钻取原始错误日志，并把 logdegrade 规则引擎从纯频次升级为「错误码精确匹配 + content 正则 + 窗口累计 N 次」。

**Architecture:** C 路线——新建独立 feature `chquality`（聚合展示 + 钻取联动），dashboard 5min job 扩展为按渠道采集 calls+errors 双层快照（5min 表留 14 天 / 天表留 180 天），查询层本地优先、超期或跨界整段回源；logdegrade 规则模型与评估器扩展，UI 增强。各 feature 经 `shell.Feature` 挂载，互不破坏。

**Tech Stack:** Go 1.22+，标准库 `database/sql` + SQLite/MySQL/PG 三库兼容，`net/http` ServeMux，内嵌 HTML UI，Go `regexp`(RE2)，钉钉 notify 复用。

**全局约束（CLAUDE.md）:**
- 三库兼容：DDL 仅用 `INTEGER/TEXT`，参数化 SQL，无 DB 特定函数/类型；SQLite 用 `ADD COLUMN` 不用 `ALTER COLUMN`。
- 业务代码 JSON 走 `common/*`；ops-site 现有模块用标准库 `encoding/json`（沿用模块既有风格，保持一致）。
- 函数 ≤50 行 / 文件 ≤500 行 / 嵌套 ≤3。
- 后台 job 启动即跑一次（jobs.Scheduler 行为），故无需额外触发。
- 代码检索优先 acemcp `search_context`（不可用回退 Grep/Glob），定义/引用导航用 LSP。

## 文件结构

**新增 feature `internal/feature/chquality/`:**
- `feature.go` — 实现 shell.Feature，挂 API + UI + 注册（无独立 job，复用 dashboard 采集）
- `model.go` — ChannelRate / KPI DTO
- `query.go` — 区间解析 + 数据源选择（本地优先/回源）核心逻辑
- `handler.go` — rank / kpi / channel logs / trend / events 端点
- `store.go` — 读 channel_daily / channel_snapshot_5min
- `embed.go` + `ui/index.html` — 内嵌前端

**修改 dashboard:**
- `migrations.go` — 新增 channel_snapshot_5min + channel_daily 两表 DDL
- `model.go` — 新增 ChannelCount DTO
- `store.go` — 新增按渠道快照写入 / 天表汇总 / 查询 / 清理
- `aggregate.go` — 扩展聚合：按渠道拉 calls+errors
- `feature.go` — 注册天级滚动 job + 5min job 增写按渠道快照

**修改 logdegrade:**
- `model.go` — Rule 增 StatusCodes/MessageRegex/Priority 字段 + 新 Action
- `migrations.go` — degradation_rule ADD COLUMN（三库兼容增列）
- `filter.go` — ErrorLog 增 StatusCode/Content 字段
- `degrade_job.go` — fetch 解析 other.status_code+content；评估接增强规则
- `evaluator.go` — 新增 EvaluateCodeRegexWindow
- `explain.go` — ValidateRule 校验正则可编译 + 新字段；ExplainRule 增强类型文案
- `store.go` — 读写新列
- `handler.go` — ruleReq 增字段
- `ui/index.html` — 规则表单增强

**修改注册:** `cmd/ops-site/serve.go` — allFeatures 增 chquality；featureMigrations 增 chquality.NS（若用独立库）

## 里程碑 1：dashboard 采集双层快照

数据底座先行。chquality 与 logdegrade 都依赖此处产出的按渠道时序数据。

### Task 1.1：新增两张本地表 DDL

**Files:**
- Modify: `ops-site/internal/feature/dashboard/migrations.go`
- Test: `ops-site/internal/feature/dashboard/migrations_test.go`（新建）

- [ ] **Step 1: 写失败测试** — 验证 Migrations() 含两张新表的建表语句

```go
package dashboard

import (
	"strings"
	"testing"
)

func TestMigrationsIncludeChannelTables(t *testing.T) {
	all := strings.Join(Migrations(), "\n")
	for _, want := range []string{
		"channel_snapshot_5min", "channel_daily",
		"idx_channel_snapshot_5min", "idx_channel_daily",
	} {
		if !strings.Contains(all, want) {
			t.Fatalf("Migrations 缺少 %q", want)
		}
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/dashboard/ -run TestMigrationsIncludeChannelTables -v`
Expected: FAIL（缺少表名）

- [ ] **Step 3: 实现** — 在 dashboard/migrations.go 的 Migrations() 返回切片追加（保持现有 health_snapshot 不动）

```go
		`CREATE TABLE IF NOT EXISTS channel_snapshot_5min (
			ts         INTEGER NOT NULL,
			channel_id INTEGER NOT NULL,
			calls      INTEGER NOT NULL DEFAULT 0,
			errors     INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS idx_channel_snapshot_5min_ch ON channel_snapshot_5min(channel_id, ts)`,
		`CREATE INDEX IF NOT EXISTS idx_channel_snapshot_5min_ts ON channel_snapshot_5min(ts)`,
		`CREATE TABLE IF NOT EXISTS channel_daily (
			day        INTEGER NOT NULL,
			channel_id INTEGER NOT NULL,
			calls      INTEGER NOT NULL DEFAULT 0,
			errors     INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS idx_channel_daily_ch ON channel_daily(channel_id, day)`,
		`CREATE INDEX IF NOT EXISTS idx_channel_daily_day ON channel_daily(day)`,
```

> 三库兼容：纯 INTEGER + IF NOT EXISTS，无主键自增（这两表按 (channel_id,ts)/(channel_id,day) 逻辑唯一，不需要代理键）。

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ops-site && go test ./internal/feature/dashboard/ -run TestMigrationsIncludeChannelTables -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/dashboard/migrations.go ops-site/internal/feature/dashboard/migrations_test.go
git commit -m "feat(ops-site/dashboard): 新增 channel_snapshot_5min + channel_daily 双层快照表"
```

### Task 1.2：ChannelCount DTO + 按渠道聚合

**Files:**
- Modify: `ops-site/internal/feature/dashboard/model.go`
- Modify: `ops-site/internal/feature/dashboard/aggregate.go`
- Test: `ops-site/internal/feature/dashboard/aggregate_test.go`（新建或追加）

主站模板（开放项，实施时确认）：需要按渠道返回 calls+errors 计数的模板。若主站无现成模板，新增 `dashboard.channel_calls_errors`，入参 `from_sec/to_sec`，出参列 `channel_id, calls, errors`。本任务先实现解析逻辑，模板名以常量集中定义便于后续替换。

- [ ] **Step 1: 写失败测试** — AggregateChannelCounts 把 SQLResult 解析为 []ChannelCount

```go
func TestAggregateChannelCounts(t *testing.T) {
	fake := fakeUpstream{res: upstream.SQLResult{
		Columns: []string{"channel_id", "calls", "errors"},
		Rows:    [][]any{{int64(42), int64(1000), int64(50)}, {int64(17), int64(200), int64(4)}},
	}}
	got, err := AggregateChannelCounts(context.Background(), fake, 1000, 2000)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ChannelID != 42 || got[0].Calls != 1000 || got[0].Errors != 50 {
		t.Fatalf("解析错误: %+v", got)
	}
}
```

> fakeUpstream 实现 upstream.Upstream 接口（SQLExec 返回固定 res，DisableChannel/EnableChannel 空实现）。若 dashboard 测试包已有等价 fake，复用之；否则在 aggregate_test.go 内定义。

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/dashboard/ -run TestAggregateChannelCounts -v`
Expected: FAIL（AggregateChannelCounts 未定义）

- [ ] **Step 3a: model.go 增 DTO**

```go
// ChannelCount 是单渠道在某时间窗的调用与错误计数。
type ChannelCount struct {
	ChannelID int64 `json:"channel_id"`
	Calls     int64 `json:"calls"`
	Errors    int64 `json:"errors"`
}
```

- [ ] **Step 3b: aggregate.go 增聚合函数 + 模板常量**

```go
// channelCountsTemplate 按渠道聚合 calls+errors 的主站模板名。
// 开放项：实施时确认主站是否已有等价模板，否则需主站新增此模板。
const channelCountsTemplate = "dashboard.channel_calls_errors"

// AggregateChannelCounts 拉 [from,to) 窗口内按渠道的 calls+errors 计数（成功只取计数，不拉明细）。
func AggregateChannelCounts(ctx context.Context, up upstream.Upstream, fromSec, toSec int64) ([]ChannelCount, error) {
	res, err := up.SQLExec(ctx, channelCountsTemplate, map[string]any{"from_sec": fromSec, "to_sec": toSec})
	if err != nil {
		return nil, err
	}
	idx := colIndex(res.Columns)
	out := make([]ChannelCount, 0, len(res.Rows))
	for _, row := range res.Rows {
		out = append(out, ChannelCount{
			ChannelID: toInt64(cell(row, idx, "channel_id")),
			Calls:     toInt64(cell(row, idx, "calls")),
			Errors:    toInt64(cell(row, idx, "errors")),
		})
	}
	return out, nil
}
```

> `colIndex` / `cell` / `toInt64` 已存在于 dashboard/query.go，直接复用。

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ops-site && go test ./internal/feature/dashboard/ -run TestAggregateChannelCounts -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/dashboard/model.go ops-site/internal/feature/dashboard/aggregate.go ops-site/internal/feature/dashboard/aggregate_test.go
git commit -m "feat(ops-site/dashboard): 按渠道聚合 calls+errors 计数"
```

### Task 1.3：store 写入 5min 快照 + 天表汇总 + 查询 + 清理

**Files:**
- Modify: `ops-site/internal/feature/dashboard/store.go`
- Test: `ops-site/internal/feature/dashboard/store_channel_test.go`（新建）

- [ ] **Step 1: 写失败测试** — 用内存 SQLite 验证：写 5min 行 → 汇总到天表 → 查天表 → 清理

```go
func TestChannelSnapshotRoundtrip(t *testing.T) {
	db := openTestDB(t) // 打开内存 sqlite 并执行 Migrations()
	s := NewStore(db)
	ctx := context.Background()
	// 同一天两个 5min 点，同渠道
	day := int64(1718668800) // 2024-06-18 00:00:00 UTC
	must(t, s.InsertChannel5min(ctx, day+300, []ChannelCount{{42, 100, 5}}))
	must(t, s.InsertChannel5min(ctx, day+600, []ChannelCount{{42, 50, 3}}))
	// 汇总当天 → 天表应得 calls=150 errors=8
	if err := s.RollupDaily(ctx, day, day+86400); err != nil {
		t.Fatal(err)
	}
	rows, err := s.QueryDailyRange(ctx, day, day+86400)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Calls != 150 || rows[0].Errors != 8 {
		t.Fatalf("天表汇总错误: %+v", rows)
	}
	// 清理：cutoff 在 day 之后应删光 5min 行
	if _, err := s.PruneChannel5minBefore(ctx, day+10000); err != nil {
		t.Fatal(err)
	}
}
```

> `openTestDB` / `must`：若 dashboard 测试包已有 helper 则复用；否则在本文件定义（`sql.Open("sqlite", ":memory:")` 后逐条执行 `Migrations()`）。driver 名以现有 localstore 使用的为准（实施时查 localstore 包确认，如 `sqlite` / `sqlite3`）。

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/dashboard/ -run TestChannelSnapshotRoundtrip -v`
Expected: FAIL（方法未定义）

- [ ] **Step 3: 实现 store 方法**（store.go 追加；每个函数 ≤50 行）

```go
// InsertChannel5min 批量写入一个 5min 时间点的各渠道计数。
func (s *Store) InsertChannel5min(ctx context.Context, ts int64, counts []ChannelCount) error {
	for _, c := range counts {
		if _, err := s.db.ExecContext(ctx,
			`INSERT INTO channel_snapshot_5min(ts, channel_id, calls, errors) VALUES(?,?,?,?)`,
			ts, c.ChannelID, c.Calls, c.Errors); err != nil {
			return err
		}
	}
	return nil
}

// RollupDaily 把 [dayStart,dayEnd) 的 5min 行按渠道汇总，UPSERT 进 channel_daily（day=dayStart）。
// 先删该 day 已有行再插，保证可重复执行（幂等）。
func (s *Store) RollupDaily(ctx context.Context, dayStart, dayEnd int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM channel_daily WHERE day=?`, dayStart); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO channel_daily(day, channel_id, calls, errors)
		 SELECT ?, channel_id, SUM(calls), SUM(errors)
		 FROM channel_snapshot_5min WHERE ts >= ? AND ts < ?
		 GROUP BY channel_id`, dayStart, dayStart, dayEnd)
	return err
}

// QueryDailyRange 取 [from,to) 天表行（按 day,channel_id 升序）。
func (s *Store) QueryDailyRange(ctx context.Context, from, to int64) ([]ChannelDailyRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT day, channel_id, calls, errors FROM channel_daily
		 WHERE day >= ? AND day < ? ORDER BY day, channel_id`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChannelDailyRow
	for rows.Next() {
		var r ChannelDailyRow
		if err := rows.Scan(&r.Day, &r.ChannelID, &r.Calls, &r.Errors); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Query5minRange 取 [from,to) 5min 表行（按 ts,channel_id 升序）。签名同 QueryDailyRange，表名换 channel_snapshot_5min、列 ts。
// PruneChannel5minBefore / PruneChannelDailyBefore：DELETE WHERE ts<? / day<?，返回 RowsAffected。
```

> 在 model.go 增 `ChannelDailyRow{Day, ChannelID, Calls, Errors int64}`（含 json tag）。Query5min/Prune 两方法按注释照同模式补全。

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ops-site && go test ./internal/feature/dashboard/ -run TestChannelSnapshotRoundtrip -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/dashboard/store.go ops-site/internal/feature/dashboard/model.go ops-site/internal/feature/dashboard/store_channel_test.go
git commit -m "feat(ops-site/dashboard): 5min快照写入+天表汇总+区间查询+清理"
```

### Task 1.4：聚合 job 增写按渠道快照 + 天级滚动 job

**Files:**
- Modify: `ops-site/internal/feature/dashboard/feature.go`
- Modify: `ops-site/internal/feature/dashboard/agg_job.go`
- Test: `ops-site/internal/feature/dashboard/agg_job_test.go`（追加）

保留期常量可配置（读 env，缺省默认）。本任务把"按渠道采集"挂进现有 5min job，并新增每日滚动 job。

- [ ] **Step 1: 写失败测试** — AggJob.runOnce 后 5min 表有当前渠道计数行

```go
func TestAggJobWritesChannel5min(t *testing.T) {
	db := openTestDB(t)
	s := NewStore(db)
	fake := fakeUpstream{channelCounts: upstream.SQLResult{
		Columns: []string{"channel_id", "calls", "errors"},
		Rows:    [][]any{{int64(42), int64(100), int64(5)}},
	}, listRes: emptyChannelList()}
	job := &AggJob{store: s, up: fake, windowSec: 10800, now: func() int64 { return 1718668800 }}
	if err := job.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	rows, _ := s.Query5minRange(context.Background(), 1718668000, 1718669000)
	if len(rows) != 1 || rows[0].Calls != 100 {
		t.Fatalf("5min 未写入: %+v", rows)
	}
}
```

> fakeUpstream 需按 template 名分流返回（channel_calls_errors → channelCounts；channels_list_all → listRes）。AggJob 现无 `now` 字段，本任务补一个 `now nowFunc`（缺省 time.Now().Unix），便于测试。

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/dashboard/ -run TestAggJobWritesChannel5min -v`
Expected: FAIL

- [ ] **Step 3a: agg_job.go** — runOnce 末尾追加按渠道采集（失败隔离，不影响 health_snapshot）

```go
	// 按渠道 calls+errors 采集（新增；失败不影响主快照）
	// 用精确 5min 增量窗口 [now-aggIntervalSec, now)，使 5min 点即"本周期增量"，天表 SUM 不翻倍。
	const aggIntervalSec = 300
	counts, err := AggregateChannelCounts(ctx, j.up, now-aggIntervalSec, now)
	if err != nil {
		if j.logger != nil {
			j.logger.Warn("dashboard channel counts failed", "err", err)
		}
	} else if err := j.store.InsertChannel5min(ctx, now, counts); err != nil && j.logger != nil {
		j.logger.Warn("dashboard insert 5min failed", "err", err)
	}
```

> `now` 取 j.nowSec()（新增 helper，模式同 logdegrade DegradeJob.nowSec）。**采集窗口用 5min 增量 `[now-300, now)`，不是 health_snapshot 的 3h 错误窗口** —— 见下方 Step 3b 语义说明（这是为避免天表汇总翻倍的关键，方案 a）。

- [ ] **Step 3b: 采集语义说明（写入计划，供执行者理解，避免汇总翻倍）**

5min 点存的应是「该 5min 周期内新增的 calls/errors」，而非「截至 now 的累计窗口值」，否则天表 SUM 会重复累加。**行为约束（锁行为）**：天表某渠道某天的 calls 必须等于当天实际调用数，不得因 5min 窗口重叠而放大。实现方式两选一，执行者择一并加测试固化：
  - (a) 主站模板 `channel_calls_errors` 入参用 `[now-300, now)`（精确 5min 增量窗口），5min 点即增量，天表直接 SUM；
  - (b) 模板取累计值，store 写入前减去上一点累计值得增量。
  推荐 (a)：窗口 = 上次采集到本次（5min），语义最直观。Task 1.2 的模板入参已是 `from_sec/to_sec`，此处传 `now-300, now`。

- [ ] **Step 3c: feature.go** — 注册天级滚动 job + 保留期配置

```go
const (
	snapshot5minRetainDaysDefault = 14
	dailyRetainDaysDefault        = 180
)

// 在 Mount 内 up != nil 分支，jobList 追加：
job2 := &RollupJob{store: store, retain5minDays: envInt("OPS_CHQUALITY_SNAPSHOT_5MIN_DAYS", snapshot5minRetainDaysDefault), retainDailyDays: envInt("OPS_CHQUALITY_DAILY_DAYS", dailyRetainDaysDefault), logger: deps.Logger}
f.jobList = append(f.jobList, jobs.Job{Name: "dashboard.rollup_daily", Interval: 24 * time.Hour, Run: func(ctx context.Context) error { return job2.runOnce(ctx) }})
```

> `envInt(key, def)` helper：os.Getenv 解析，失败回退 def。RollupJob.runOnce：算昨天 [dayStart,dayEnd) → RollupDaily → PruneChannel5minBefore(now - retain5min) → PruneChannelDailyBefore(now - retainDaily)。dayStart 时区基准与主站 logs.created_at 对齐（开放项；实施时确认主站用本地时区还是 UTC，默认按服务器本地零点）。

- [ ] **Step 4: 跑测试确认通过 + 全包测试**

Run: `cd ops-site && go test ./internal/feature/dashboard/ -v`
Expected: PASS（含既有 dashboard 测试不回归）

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/dashboard/
git commit -m "feat(ops-site/dashboard): 5min job增写按渠道快照+天级滚动汇总与清理job"
```

## 里程碑 2：chquality feature — 查询层 + DTO

### Task 2.1：feature 骨架 + NS + 注册

**Files:**
- Create: `ops-site/internal/feature/chquality/feature.go`
- Create: `ops-site/internal/feature/chquality/embed.go`
- Create: `ops-site/internal/feature/chquality/ui/index.html`（占位，Task 4 充实）
- Modify: `ops-site/cmd/ops-site/serve.go`
- Test: `ops-site/cmd/ops-site/features_test.go`（追加断言）

**关键决策（开放项已定）：** chquality 不建自己的本地库，直接复用 dashboard 的 LocalDB(dashboard.NS) 读 channel_daily/5min，并复用 logdegrade 的 LocalDB(logdegrade.NS) 读 degrade_event。故 chquality.Migrations() 返回 nil。这避免数据复制，符合"信息聚合"定位。

- [ ] **Step 1: 写失败测试** — allFeatures 含 chquality

```go
func TestAllFeaturesIncludesChquality(t *testing.T) {
	found := false
	for _, f := range allFeatures() {
		if f.ID() == "chquality" {
			found = true
		}
	}
	if !found {
		t.Fatal("allFeatures() 缺少 chquality feature")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./cmd/ops-site/ -run TestAllFeaturesIncludesChquality -v`
Expected: FAIL

- [ ] **Step 3a: feature.go** — 实现 shell.Feature

```go
package chquality

import (
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 渠道质量中心：聚合错误率品质 + 钻取错误日志。无自有库/job，复用 dashboard+logdegrade。
type Feature struct{}

func NewFeature() *Feature { return &Feature{} }
func (f *Feature) ID() string           { return "chquality" }
func (f *Feature) Title() string        { return "渠道质量中心" }
func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return nil }

func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	h := NewHandler(deps) // handler 内按需取 dashboard/logdegrade 库 + upstream
	r.Handle(http.MethodGet, "/api/rank", h.Rank)
	r.Handle(http.MethodGet, "/api/kpi", h.KPI)
	r.Handle(http.MethodGet, "/api/channel/{id}/logs", h.ChannelLogs)
	r.Handle(http.MethodGet, "/api/channel/{id}/trend", h.ChannelTrend)
	r.Handle(http.MethodGet, "/api/channel/{id}/events", h.ChannelEvents)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
}
```

- [ ] **Step 3b: embed.go + ui/index.html 占位**

```go
// embed.go
package chquality

import _ "embed"

//go:embed ui/index.html
var indexHTML []byte
```

ui/index.html 先放最小占位：`<!doctype html><title>渠道质量中心</title><h1>渠道质量中心</h1>`（Task 4 替换为完整 UI）。

- [ ] **Step 3c: serve.go 注册** — allFeatures() 切片追加 `chquality.NewFeature(),`，import 增 chquality 包。featureMigrations 不加（返回 nil）。

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ops-site && go test ./cmd/ops-site/ -run TestAllFeaturesIncludesChquality -v && go build ./...`
Expected: PASS + 编译通过（Handler 此时可先留桩，下个任务实现）

> 注：本任务为让编译通过，可先建 handler.go 空桩（NewHandler 返回 &Handler{}，各方法写 `http.Error(w,"not implemented",501)`），Task 2.3 再填实现。

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/chquality/ ops-site/cmd/ops-site/serve.go ops-site/cmd/ops-site/features_test.go
git commit -m "feat(ops-site/chquality): feature 骨架与外壳注册"
```

### Task 2.2：区间解析 + 数据源选择（纯函数，核心逻辑）

**Files:**
- Create: `ops-site/internal/feature/chquality/query.go`
- Test: `ops-site/internal/feature/chquality/query_test.go`

锁行为：数据源选择必须满足——区间完全在本地保留期内读本地；超出保留期或跨界则整段回源，不拼接。

- [ ] **Step 1: 写失败测试** — 三分支 + 边界

```go
func TestChooseSource(t *testing.T) {
	now := int64(1_000_000_000)
	dailyRetainSec := int64(180 * 86400)
	cases := []struct {
		name       string
		from, to   int64
		wantSource string
	}{
		{"完全本地-今天", now - 3600, now, sourceLocal},
		{"完全本地-150天前", now - 150*86400, now - 149*86400, sourceLocal},
		{"超期-200天前", now - 200*86400, now - 199*86400, sourceRemote},
		{"跨界-一半超期", now - 200*86400, now, sourceRemote},
		{"边界-恰好保留下界", now - dailyRetainSec, now, sourceLocal},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := chooseSource(c.from, c.to, now, dailyRetainSec)
			if got != c.wantSource {
				t.Fatalf("from=%d to=%d 期望 %s 得 %s", c.from, c.to, c.wantSource, got)
			}
		})
	}
}

func TestErrorRate(t *testing.T) {
	if r := errorRate(50, 1000); r < 0.047 || r > 0.048 { // 50/(1000+50)
		t.Fatalf("errorRate 错误: %v", r)
	}
	if r := errorRate(0, 0); r != 0 { // 分母 0 → 0
		t.Fatalf("零调用应为 0, 得 %v", r)
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/chquality/ -run 'TestChooseSource|TestErrorRate' -v`
Expected: FAIL

- [ ] **Step 3: 实现 query.go**

```go
package chquality

const (
	sourceLocal  = "local"
	sourceRemote = "remote"
)

// chooseSource 决定数据源：区间 [from,to) 完全落在本地保留期内 → local；否则（超期/跨界）→ remote。
func chooseSource(from, to, now, dailyRetainSec int64) string {
	if from >= now-dailyRetainSec {
		return sourceLocal
	}
	return sourceRemote
}

// errorRate 计算错误率 errors/(calls+errors)；分母为 0 返回 0。
func errorRate(errors, calls int64) float64 {
	denom := calls + errors
	if denom <= 0 {
		return 0
	}
	return float64(errors) / float64(denom)
}

// parseRange 把 range 关键字 / 自定义 from,to 解析为秒级 [from,to)。
// today=当天0点→now；7d/30d=now-N天→now；custom 用传入 from,to。
func parseRange(key string, customFrom, customTo, now int64) (int64, int64) {
	switch key {
	case "custom":
		if customFrom > 0 && customTo > customFrom {
			return customFrom, customTo
		}
		fallthrough
	case "today":
		return now - (now % 86400), now
	case "7d":
		return now - 7*86400, now
	case "30d":
		return now - 30*86400, now
	default:
		return now - (now % 86400), now
	}
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ops-site && go test ./internal/feature/chquality/ -run 'TestChooseSource|TestErrorRate' -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/chquality/query.go ops-site/internal/feature/chquality/query_test.go
git commit -m "feat(ops-site/chquality): 区间解析+数据源选择+错误率纯函数"
```

### Task 2.3：handler — rank / kpi（本地优先 + 回源）+ DTO

**Files:**
- Create: `ops-site/internal/feature/chquality/model.go`
- Create/Replace: `ops-site/internal/feature/chquality/handler.go`（替换 2.1 的桩）
- Create: `ops-site/internal/feature/chquality/store.go`
- Test: `ops-site/internal/feature/chquality/handler_test.go`

- [ ] **Step 1: 写失败测试** — Rank 端点：本地有数据走本地，聚合出错误率排行

```go
func TestRankUsesLocalAndSortsByRate(t *testing.T) {
	db := dashboardTestDB(t) // 打开 dashboard 库并写入 channel_daily 测试数据
	seedDaily(t, db, /*day*/ todayStart(), []row{{42, 1000, 200}, {17, 1000, 10}})
	h := newTestHandler(db, nil, nil, func() int64 { return testNow() })
	req := httptest.NewRequest("GET", "/api/rank?range=today", nil)
	rec := httptest.NewRecorder()
	h.Rank(rec, req)
	var resp rankResp
	json.NewDecoder(rec.Body).Decode(&resp)
	if resp.Source != "local" {
		t.Fatalf("应走本地, 得 %s", resp.Source)
	}
	if len(resp.Rows) != 2 || resp.Rows[0].ChannelID != 42 {
		t.Fatalf("应按错误率降序(#42 在前): %+v", resp.Rows)
	}
}
```

> 测试 helper（newTestHandler / dashboardTestDB / seedDaily）在 handler_test.go 内定义。Handler 通过注入的 dashboard *Store + logdegrade 只读查询 + upstream 工厂 + now 构造，便于测试替换。

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/chquality/ -run TestRankUsesLocalAndSortsByRate -v`
Expected: FAIL

- [ ] **Step 3a: model.go** — DTO

```go
package chquality

// ChannelRate 是排行表一行：渠道 + 区间错误率 + 计数。
type ChannelRate struct {
	ChannelID int64   `json:"channel_id"`
	Calls     int64   `json:"calls"`
	Errors    int64   `json:"errors"`
	ErrorRate float64 `json:"error_rate"`
}

type rankResp struct {
	Source string        `json:"source"` // local | remote
	Rows   []ChannelRate `json:"rows"`
}

type kpiResp struct {
	Source       string  `json:"source"`
	AvgErrorRate float64 `json:"avg_error_rate"`
	HighRisk     int     `json:"high_risk"`     // 错误率超阈值的渠道数
	Healthy      int     `json:"healthy"`
}
```

- [ ] **Step 3b: store.go + handler.go** — 聚合逻辑（行为锁定如下，实现自由）

行为约束：
1. Rank 调 parseRange → chooseSource。
2. source==local：读 dashboard Store.QueryDailyRange（或 Query5minRange，按区间），按 channel_id 聚合 SUM(calls/errors)，算 errorRate，按 errorRate 降序排序。
3. source==remote：调 dashboard.AggregateChannelCounts(up, from, to)（同一模板，只取计数），同样聚合排序。
4. resp.Source 如实标注。
5. KPI：复用 rank 的聚合结果，算平均错误率、高风险数（errorRate ≥ 0.1，阈值设常量 highRiskThreshold=0.1）、健康数（errorRate < 0.01）。

```go
// store.go：chquality 读 dashboard 库的薄封装
type DashboardReader struct{ db *sql.DB }
func NewDashboardReader(db *sql.DB) *DashboardReader { return &DashboardReader{db: db} }
// AggregateDailyByChannel 读 channel_daily [from,to) 并按渠道 SUM。
func (r *DashboardReader) AggregateDailyByChannel(ctx context.Context, from, to int64) (map[int64][2]int64, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT channel_id, SUM(calls), SUM(errors) FROM channel_daily
		 WHERE day >= ? AND day < ? GROUP BY channel_id`, from, to)
	if err != nil { return nil, err }
	defer rows.Close()
	m := map[int64][2]int64{}
	for rows.Next() {
		var cid, calls, errs int64
		if err := rows.Scan(&cid, &calls, &errs); err != nil { return nil, err }
		m[cid] = [2]int64{calls, errs}
	}
	return m, rows.Err()
}
```

> handler.go 用上述拼装 []ChannelRate，sort.Slice 按 ErrorRate 降序。highRiskThreshold/healthyThreshold 定义为包级常量。每函数 ≤50 行，拆 buildRates / sortByRate 辅助。

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ops-site && go test ./internal/feature/chquality/ -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/chquality/
git commit -m "feat(ops-site/chquality): rank/kpi 端点(本地优先+回源)与错误率排行"
```

### Task 2.4：钻取端点 — channel logs / trend / events

**Files:**
- Modify: `ops-site/internal/feature/chquality/handler.go`
- Modify: `ops-site/internal/feature/chquality/store.go`（增 logdegrade event 读取）
- Test: `ops-site/internal/feature/chquality/handler_test.go`（追加）

- [ ] **Step 1: 写失败测试** — ChannelEvents 读 logdegrade degrade_event

```go
func TestChannelEventsReadsLogdegrade(t *testing.T) {
	db := logdegradeTestDB(t) // 打开 logdegrade 库
	seedEvent(t, db, /*channel*/ 42, "disable", "429限速")
	h := newTestHandler(nil, db, nil, testNowFn)
	req := httptest.NewRequest("GET", "/api/channel/42/events", nil)
	rec := httptest.NewRecorder()
	h.ChannelEvents(rec, req)
	if !strings.Contains(rec.Body.String(), "429") {
		t.Fatalf("应返回该渠道事件: %s", rec.Body.String())
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/chquality/ -run TestChannelEventsReadsLogdegrade -v`
Expected: FAIL

- [ ] **Step 3: 实现三端点（行为锁定）**

1. **ChannelLogs** `GET /api/channel/{id}/logs?n=` — 实时查主站错误日志（复用扩展后的错误日志模板，Task 3.2 产出），按 channel_id 过滤，返回时间/状态码/信息/模型。失败返回局部降级提示（502 + code）。
2. **ChannelTrend** `GET /api/channel/{id}/trend?range=&from=&to=` — 读 dashboard 库该渠道按天错误率序列（QueryDailyRange 过滤 channel_id），返回 [{day, error_rate}]。
3. **ChannelEvents** `GET /api/channel/{id}/events` — 读 logdegrade 库 degrade_event WHERE channel_id=? ORDER BY created_at DESC LIMIT 50。store.go 加只读查询：

```go
// EventReader 读 logdegrade degrade_event（只读，不耦合 logdegrade.Store）。
type EventReader struct{ db *sql.DB }
func (r *EventReader) ByChannel(ctx context.Context, channelID int64, limit int) ([]ChannelEvent, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT rule_name, action, threshold, actual_value, created_at
		 FROM degrade_event WHERE channel_id=? ORDER BY created_at DESC, id DESC LIMIT ?`,
		channelID, limit)
	// ... scan into []ChannelEvent{RuleName, Action, Threshold, ActualValue, CreatedAt}
}
```

> path 参数取 `r.PathValue("id")` 解析 int64（ServeMux 1.22 模式，同 logdegrade pathID）。pathID 非法返回 400。

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ops-site && go test ./internal/feature/chquality/ -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/chquality/
git commit -m "feat(ops-site/chquality): 钻取端点 channel logs/trend/events"
```

## 里程碑 3：logdegrade 规则引擎增强

从纯频次升级为「错误码精确匹配 + content 正则 + 窗口累计 N 次」。保留旧规则类型兼容。

### Task 3.1：Rule 模型扩展 + 三库兼容增列迁移

**Files:**
- Modify: `ops-site/internal/feature/logdegrade/model.go`
- Modify: `ops-site/internal/feature/logdegrade/migrations.go`
- Test: `ops-site/internal/feature/logdegrade/migrations_test.go`（新建）

- [ ] **Step 1: 写失败测试** — 迁移含新列且幂等（重复执行不报错）

```go
func TestMigrationsAddRuleColumns(t *testing.T) {
	all := strings.Join(Migrations(), "\n")
	for _, c := range []string{"status_codes", "message_regex", "priority"} {
		if !strings.Contains(all, c) {
			t.Fatalf("迁移缺少新列 %q", c)
		}
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/logdegrade/ -run TestMigrationsAddRuleColumns -v`
Expected: FAIL

- [ ] **Step 3a: migrations.go** — 追加增列语句（三库兼容：ADD COLUMN 带默认值，幂等靠 localstore 的迁移执行容错）

```go
		// 增强规则字段（错误码+正则+优先级）。
		// 三库兼容：均用 ADD COLUMN ... DEFAULT，不用 ALTER COLUMN。
		`ALTER TABLE degradation_rule ADD COLUMN status_codes  TEXT    NOT NULL DEFAULT ''`,
		`ALTER TABLE degradation_rule ADD COLUMN message_regex TEXT    NOT NULL DEFAULT ''`,
		`ALTER TABLE degradation_rule ADD COLUMN priority      INTEGER NOT NULL DEFAULT 100`,
```

> 重要（执行者必读）：现有 localstore 迁移执行器若对"列已存在"报错会导致重启失败。实施前确认 localstore.Store.DB 如何执行迁移——若它逐条 Exec 且不容忍重复，需把这三条增列包成"列存在性检查后再加"的形式，或在 localstore 层加 ADD COLUMN 错误忽略。**这是必须落实的兼容点**，在本步骤一并处理（查 `ops-site/internal/shell/localstore/`）。新规则类型常量 `TypeCodeRegexWindow = "code_regex_window"`。

- [ ] **Step 3b: model.go** — Rule 增字段 + 新 Action + 新 Type

```go
const TypeCodeRegexWindow = "code_regex_window"
const ActionDisableNotify = "disable_notify" // 禁用+通知（区别于现有 disable）

// Rule 增字段：
	StatusCodes  string // 错误码精确匹配，逗号分隔/范围串，如 "429" 或 "500-599"；空=不限
	MessageRegex string // content 正则(RE2)；空=不限
	Priority     int    // 小=先；多规则按此升序，先命中先执行
```

- [ ] **Step 4: 跑测试确认通过 + 全包测试不回归**

Run: `cd ops-site && go test ./internal/feature/logdegrade/ -v`
Expected: PASS（旧规则测试不回归）

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/logdegrade/model.go ops-site/internal/feature/logdegrade/migrations.go ops-site/internal/feature/logdegrade/migrations_test.go
git commit -m "feat(ops-site/logdegrade): Rule 增 status_codes/message_regex/priority 字段(三库兼容增列)"
```

### Task 3.2：错误日志拉取扩展 status_code + content

**Files:**
- Modify: `ops-site/internal/feature/logdegrade/filter.go`
- Modify: `ops-site/internal/feature/logdegrade/degrade_job.go`
- Test: `ops-site/internal/feature/logdegrade/degrade_job_test.go`（追加）

主站错误日志模板需返回 `content` 与 `other`(JSON 文本)；ops-site Go 端解析 `other.status_code`。模板入参不变，仅出参列增加（开放项：实施时确认模板出参是否已含 content/other，否则需主站补列）。

- [ ] **Step 1: 写失败测试** — FetchErrorLogs 解析出 StatusCode 与 Content

```go
func TestFetchErrorLogsParsesStatusCode(t *testing.T) {
	fake := fakeUpstream{res: upstream.SQLResult{
		Columns: []string{"id", "created_at", "channel_id", "model_name", "content", "other"},
		Rows: [][]any{
			{int64(1), int64(1000), int64(42), "gpt-4", "rate limit", `{"status_code":429}`},
		},
	}}
	logs, err := FetchErrorLogs(context.Background(), fake, 0, 0)
	if err != nil { t.Fatal(err) }
	if logs[0].StatusCode != 429 || logs[0].Content != "rate limit" {
		t.Fatalf("解析错误: %+v", logs[0])
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/logdegrade/ -run TestFetchErrorLogsParsesStatusCode -v`
Expected: FAIL

- [ ] **Step 3a: filter.go** — ErrorLog 增字段

```go
type ErrorLog struct {
	ID         int64
	CreatedAt  int64
	ChannelID  int64
	Model      string
	StatusCode int    // 解析自 other.status_code（缺失=0）
	Content    string // 脱敏错误文本，供正则匹配
}
```

- [ ] **Step 3b: degrade_job.go** — FetchErrorLogs 解析新列（Go 端解析 other JSON，DB 零 JSON 函数）

```go
// 在 FetchErrorLogs 的行解析循环内追加：
		content := toStr(at(row, idx["content"]))
		statusCode := parseStatusFromOther(toStr(at(row, idx["other"])))
		out = append(out, ErrorLog{
			ID: ..., CreatedAt: ..., ChannelID: ..., Model: ...,
			StatusCode: statusCode, Content: content,
		})

// 新增 helper：
func parseStatusFromOther(otherJSON string) int {
	if otherJSON == "" { return 0 }
	var m struct{ StatusCode int `json:"status_code"` }
	if err := json.Unmarshal([]byte(otherJSON), &m); err != nil { return 0 }
	return m.StatusCode
}
```

> idx["content"]/idx["other"] 缺列时 at() 返回 nil → toStr 得 ""→ StatusCode=0，向后兼容旧模板（无新列时退化为不限码，仍能跑旧规则）。

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ops-site && go test ./internal/feature/logdegrade/ -run TestFetchErrorLogsParsesStatusCode -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/logdegrade/filter.go ops-site/internal/feature/logdegrade/degrade_job.go ops-site/internal/feature/logdegrade/degrade_job_test.go
git commit -m "feat(ops-site/logdegrade): 错误日志拉取解析 status_code+content"
```

### Task 3.3：增强评估器 EvaluateCodeRegexWindow + 错误码/正则匹配

**Files:**
- Create: `ops-site/internal/feature/logdegrade/match.go`
- Modify: `ops-site/internal/feature/logdegrade/evaluator.go`
- Test: `ops-site/internal/feature/logdegrade/match_test.go`

锁行为：窗口内（非严格连续）累计匹配「错误码精确 ∧ content 正则」的错误日志数 ≥ threshold 即命中。错误码空=不限码；正则空=不限信息。

- [ ] **Step 1: 写失败测试**

```go
func TestMatchStatusCode(t *testing.T) {
	set := parseStatusCodes("429,500-502")
	if !matchStatusCode(set, 429) || !matchStatusCode(set, 501) {
		t.Fatal("应匹配 429 与 500-502")
	}
	if matchStatusCode(set, 503) {
		t.Fatal("503 不应匹配")
	}
	if !matchStatusCode(parseStatusCodes(""), 999) {
		t.Fatal("空码集=不限，应恒匹配")
	}
}

func TestEvaluateCodeRegexWindow(t *testing.T) {
	rule := Rule{ID: 1, Name: "429限速", Type: TypeCodeRegexWindow,
		StatusCodes: "429", WindowSec: 300, WindowCount: 3, Action: ActionDisableNotify}
	logs := []ErrorLog{
		{ID: 1, StatusCode: 429, Content: "rate"}, {ID: 2, StatusCode: 429, Content: "rate"},
		{ID: 3, StatusCode: 429, Content: "rate"}, {ID: 4, StatusCode: 503, Content: "x"},
	}
	hit, err := EvaluateCodeRegexWindow(rule, 42, logs)
	if err != nil { t.Fatal(err) }
	if hit == nil || hit.ActualValue != 3 {
		t.Fatalf("应命中累计3次: %+v", hit)
	}
}

func TestEvaluateCodeRegexWindow_RegexFilter(t *testing.T) {
	rule := Rule{ID: 2, Name: "503欠费", Type: TypeCodeRegexWindow,
		StatusCodes: "503", MessageRegex: "欠费|balance", WindowSec: 300, WindowCount: 1, Action: ActionDisableNotify}
	logs := []ErrorLog{{ID: 1, StatusCode: 503, Content: "账户欠费"}, {ID: 2, StatusCode: 503, Content: "其他"}}
	hit, _ := EvaluateCodeRegexWindow(rule, 42, logs)
	if hit == nil || hit.ActualValue != 1 {
		t.Fatalf("仅欠费那条匹配: %+v", hit)
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/logdegrade/ -run 'TestMatch|TestEvaluateCodeRegex' -v`
Expected: FAIL

- [ ] **Step 3a: match.go** — 错误码解析+匹配 + 正则编译缓存

```go
package logdegrade

import (
	"regexp"
	"strconv"
	"strings"
)

type codeRange struct{ start, end int }

// parseStatusCodes 解析 "429,500-502" → []codeRange；空串=空集（=不限）。
func parseStatusCodes(s string) []codeRange {
	s = strings.TrimSpace(s)
	if s == "" { return nil }
	var out []codeRange
	for _, tok := range strings.Split(s, ",") {
		tok = strings.TrimSpace(tok)
		if tok == "" { continue }
		if i := strings.Index(tok, "-"); i > 0 {
			a, _ := strconv.Atoi(strings.TrimSpace(tok[:i]))
			b, _ := strconv.Atoi(strings.TrimSpace(tok[i+1:]))
			if a > 0 && b >= a { out = append(out, codeRange{a, b}) }
		} else if a, err := strconv.Atoi(tok); err == nil {
			out = append(out, codeRange{a, a})
		}
	}
	return out
}

// matchStatusCode 空集=不限(恒 true)；否则 code 落任一范围即 true。
func matchStatusCode(set []codeRange, code int) bool {
	if len(set) == 0 { return true }
	for _, r := range set {
		if code >= r.start && code <= r.end { return true }
	}
	return false
}

// compileRegex 编译 content 正则；空串返回 nil(不限)；编译失败返回 error。
func compileRegex(expr string) (*regexp.Regexp, error) {
	if strings.TrimSpace(expr) == "" { return nil, nil }
	return regexp.Compile(expr)
}

// matchContent nil 正则=不限(恒 true)；否则 FindString。
func matchContent(re *regexp.Regexp, content string) bool {
	if re == nil { return true }
	return re.MatchString(content)
}
```

- [ ] **Step 3b: evaluator.go** — 新增 EvaluateCodeRegexWindow

```go
// EvaluateCodeRegexWindow 窗口内累计「错误码精确 ∧ content 正则」的日志数 >= WindowCount 即命中。
// logs 为该渠道窗口内错误日志（调用方已按 channel + 时间窗筛好）。
func EvaluateCodeRegexWindow(rule Rule, channelID int64, logs []ErrorLog) (*RuleHit, error) {
	if rule.WindowSec <= 0 || rule.WindowCount <= 0 {
		return nil, fmt.Errorf("invalid window_sec or window_count for code_regex_window rule")
	}
	codes := parseStatusCodes(rule.StatusCodes)
	re, err := compileRegex(rule.MessageRegex)
	if err != nil {
		return nil, fmt.Errorf("invalid message_regex: %w", err)
	}
	var ids []int64
	for _, l := range logs {
		if matchStatusCode(codes, l.StatusCode) && matchContent(re, l.Content) {
			ids = append(ids, l.ID)
		}
	}
	if len(ids) >= rule.WindowCount {
		return &RuleHit{RuleID: rule.ID, RuleName: rule.Name, ChannelID: channelID,
			Action: rule.Action, Threshold: rule.WindowCount, ActualValue: len(ids), ProbeIDs: ids}, nil
	}
	return nil, nil
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ops-site && go test ./internal/feature/logdegrade/ -run 'TestMatch|TestEvaluateCodeRegex' -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/logdegrade/match.go ops-site/internal/feature/logdegrade/evaluator.go ops-site/internal/feature/logdegrade/match_test.go
git commit -m "feat(ops-site/logdegrade): 错误码精确匹配+content正则+窗口累计评估器"
```

### Task 3.4：store 读写新列 + handler ruleReq + 优先级排序 + 校验

**Files:**
- Modify: `ops-site/internal/feature/logdegrade/store.go`
- Modify: `ops-site/internal/feature/logdegrade/handler.go`
- Modify: `ops-site/internal/feature/logdegrade/explain.go`
- Test: `ops-site/internal/feature/logdegrade/explain_test.go`（追加）

- [ ] **Step 1: 写失败测试** — ValidateRule 拒绝非法正则；增强类型校验；ExplainRule 文案

```go
func TestValidateRuleRejectsBadRegex(t *testing.T) {
	r := Rule{Name: "x", Type: TypeCodeRegexWindow, StatusCodes: "429",
		MessageRegex: "(unclosed", WindowSec: 300, WindowCount: 1, Action: ActionDisableNotify}
	if err := ValidateRule(r); err == nil {
		t.Fatal("非法正则应被拒绝")
	}
}

func TestValidateRuleCodeRegexWindow(t *testing.T) {
	r := Rule{Name: "429", Type: TypeCodeRegexWindow, StatusCodes: "429",
		WindowSec: 300, WindowCount: 3, Action: ActionDisableNotify}
	if err := ValidateRule(r); err != nil {
		t.Fatalf("合法规则不应报错: %v", err)
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/logdegrade/ -run 'TestValidateRule' -v`
Expected: FAIL

- [ ] **Step 3a: explain.go** — ValidateRule 增分支 + ExplainRule 文案

```go
// ValidateRule 的 switch r.Type 增分支：
	case TypeCodeRegexWindow:
		if r.WindowSec <= 0 || r.WindowCount <= 0 {
			return fmt.Errorf("code_regex_window 规则的 window_sec 与 window_count 必须 > 0")
		}
		if _, err := compileRegex(r.MessageRegex); err != nil {
			return fmt.Errorf("message_regex 正则编译失败: %w", err)
		}
		if r.StatusCodes == "" && r.MessageRegex == "" {
			return fmt.Errorf("code_regex_window 规则须至少指定 status_codes 或 message_regex 之一")
		}
// Action 校验分支增 ActionDisableNotify。
// ExplainRule 的 switch 增 TypeCodeRegexWindow 文案 + actionText 增 ActionDisableNotify="自动禁用该渠道并通知"。
```

- [ ] **Step 3b: store.go** — 所有 SELECT/INSERT/UPDATE 增 status_codes/message_regex/priority 三列；ListEnabledRules 排序改 `ORDER BY priority ASC, id ASC`（先命中先执行）

```go
// CreateRule INSERT 列表增三列与占位符；queryRules 的 SELECT 增三列；Scan 增三个目标。
// 锁行为：ListEnabledRules 必须按 priority 升序返回，job 遍历即优先级顺序。
```

- [ ] **Step 3c: handler.go** — ruleReq 增三字段 + toRule 映射

```go
// ruleReq 增：
	StatusCodes  string `json:"status_codes"`
	MessageRegex string `json:"message_regex"`
	Priority     int    `json:"priority"`
// toRule 映射这三字段到 Rule。
```

- [ ] **Step 4: 跑测试确认通过 + 全包**

Run: `cd ops-site && go test ./internal/feature/logdegrade/ -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/logdegrade/store.go ops-site/internal/feature/logdegrade/handler.go ops-site/internal/feature/logdegrade/explain.go ops-site/internal/feature/logdegrade/explain_test.go
git commit -m "feat(ops-site/logdegrade): store/handler/校验支持新规则字段+优先级排序+正则编译校验"
```

### Task 3.5：degrade_job 接入增强规则评估

**Files:**
- Modify: `ops-site/internal/feature/logdegrade/degrade_job.go`
- Test: `ops-site/internal/feature/logdegrade/degrade_job_test.go`（追加）

- [ ] **Step 1: 写失败测试** — runOnce 对 code_regex_window 规则命中并写 event + 禁用

```go
func TestRunOnceCodeRegexWindowDisables(t *testing.T) {
	db := logdegradeTestDB(t)
	s := NewStore(db)
	s.CreateRule(context.Background(), Rule{Name: "429", Type: TypeCodeRegexWindow,
		StatusCodes: "429", WindowSec: 300, WindowCount: 2, Action: ActionDisableNotify, Enabled: true})
	fakeUp := &recordingUpstream{errorLogs: upstream.SQLResult{
		Columns: []string{"id", "created_at", "channel_id", "model_name", "content", "other"},
		Rows: [][]any{
			{int64(1), int64(0), int64(42), "m", "rate", `{"status_code":429}`},
			{int64(2), int64(0), int64(42), "m", "rate", `{"status_code":429}`},
		},
	}}
	job := &DegradeJob{store: s, up: fakeUp, now: func() int64 { return 1000 }}
	if err := job.runOnce(context.Background()); err != nil { t.Fatal(err) }
	if fakeUp.disabledChannel != 42 {
		t.Fatalf("应禁用渠道 42, 得 %d", fakeUp.disabledChannel)
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/logdegrade/ -run TestRunOnceCodeRegexWindow -v`
Expected: FAIL

- [ ] **Step 3: degrade_job.go** — evaluate 增 code_regex_window 分支 + cutoffFor 支持新类型

```go
// evaluate 的 switch 增：
	case TypeCodeRegexWindow:
		return EvaluateCodeRegexWindow(rule, ch, logsInWindow) // 直接用 ErrorLog，不转 Probe
// 注意：现有 consecutive/window 用 ErrorLogsToProbes；新类型直接吃 ErrorLog（含 StatusCode/Content）。
// 需调整 runOnce：对新类型把 FilterByChannel(logs, ch) 的结果直接传给评估器，
// 而非转 Probe（Probe 不带 code/content）。按 rule.Type 分流。
// cutoffFor 对 TypeCodeRegexWindow 同 window 语义：cutoff=now-WindowSec, windowStart=cutoff。
```

> 锁行为：新类型评估输入是带 StatusCode/Content 的 ErrorLog 窗口子集；处置路径（写 event→禁用→通知→冷却去重）完全复用现有 handleHit，ActionDisableNotify 走禁用分支且必发通知。需在 handleHit 把 `hit.Action == ActionDisable || hit.Action == ActionDisableNotify` 都触发禁用；通知条件 `!= ActionNoop` 已涵盖。

- [ ] **Step 4: 跑测试确认通过 + 全包**

Run: `cd ops-site && go test ./internal/feature/logdegrade/ -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/logdegrade/degrade_job.go ops-site/internal/feature/logdegrade/degrade_job_test.go
git commit -m "feat(ops-site/logdegrade): degrade_job 接入错误码+正则+窗口累计规则评估"
```

## 里程碑 4：UI + 集成验证

UI 任务锁行为（消费哪些端点、关键交互），不锁 HTML 逐行实现。视觉沿用现有 dashboard UI 设计语言（蓝 #2563eb、Noto Sans SC、卡片圆角），参考原型 `.superpowers/brainstorm/17086-*/content/proto-final.html` 与 `proto-rules.html`。

### Task 4.1：chquality 前端页面

**Files:**
- Replace: `ops-site/internal/feature/chquality/ui/index.html`
- Test: 手动验证 + 端点冒烟（下方 Task 4.3 覆盖）

- [ ] **Step 1: 实现 UI（行为约束）**

页面须实现：
1. 顶栏时间区间（今天/7天/30天/自定义起止）+ 站点切换；默认"今天"。改区间重新拉 `/api/rank` 与 `/api/kpi`。
2. KPI 卡渲染 `/api/kpi` 返回（平均错误率、高风险数、健康数）。
3. 排行表渲染 `/api/rank` 的 rows（渠道、错误率色阶、calls、errors、近7天趋势迷你图、状态）。`source` 字段在页面标注"本地快照/主站实时"。
4. 点击渠道行 → 右侧钻取面板，并发拉 `/api/channel/{id}/logs`、`/trend`、`/events` 渲染。
5.「去配规则」按钮 → `window.location` 跳到 `/f/logdegrade/`（带 `?channel={id}` query，供 logdegrade UI 预填）。
6. 所有 fetch 失败局部降级提示，不白屏。

> 禁止 localStorage/sessionStorage（环境约束）；状态用 JS 变量。color 阈值：错误率 ≥10% 红、≥1% 黄、否则绿，与 KPI 阈值常量一致。

- [ ] **Step 2: 构建验证**

Run: `cd ops-site && go build ./... && go vet ./internal/feature/chquality/`
Expected: 编译通过（embed 正确）

- [ ] **Step 3: 提交**

```bash
git add ops-site/internal/feature/chquality/ui/index.html
git commit -m "feat(ops-site/chquality): 渠道质量中心前端(排行+钻取+联动跳转)"
```

### Task 4.2：logdegrade 规则表单增强

**Files:**
- Modify: `ops-site/internal/feature/logdegrade/ui/index.html`

- [ ] **Step 1: 实现表单增强（行为约束）**

1. 规则类型选择增 "错误码+正则+窗口"(code_regex_window)；选中时显示新字段：错误码（文本，如 `429,503` / `500-599`）、信息正则（文本）、统计窗口、累计阈值、优先级。
2. 动作下拉增"禁用+通知"(disable_notify)。
3. 正则字段失焦时调 `/api/explain`（已存在）预览校验结果，编译失败显示红色提示、阻止保存。
4. 规则列表表格增列：优先级、错误码、信息正则；按 priority 升序展示。
5. 读取 URL `?channel=` query：若存在，新建规则表单预填 channel_id（配合 chquality 跳转）。

- [ ] **Step 2: 构建验证**

Run: `cd ops-site && go build ./...`
Expected: 编译通过

- [ ] **Step 3: 提交**

```bash
git add ops-site/internal/feature/logdegrade/ui/index.html
git commit -m "feat(ops-site/logdegrade): 规则表单支持错误码+正则+优先级+渠道预填"
```

### Task 4.3：集成验证 + gitignore + 全量回归

**Files:**
- Modify: `ops-site/.gitignore`
- Test: 全量 `go test ./...`

- [ ] **Step 1: gitignore 加 .superpowers/**

```
.superpowers/
```

（brainstorm 原型不应入库）

- [ ] **Step 2: 全量测试 + 构建 + vet**

Run:
```bash
cd ops-site && go build ./... && go vet ./... && go test ./...
```
Expected: 全 PASS，无回归

- [ ] **Step 3: 三库迁移冒烟（若 CI/脚本支持）**

确认 dashboard 新两表 + logdegrade 三增列在 SQLite/MySQL/PG 均能建（重点验 ADD COLUMN 幂等不报错）。Run 现有迁移测试或集成测试：`go test ./cmd/ops-site/ -run Integration -v`（参见 integration_test.go）。

- [ ] **Step 4: 端到端冒烟（本地起服务）**

```bash
cd ops-site && OPS_CHQUALITY_DAILY_DAYS=180 ./ops-dev.sh   # 或现有启动脚本
# 浏览器访问 /f/chquality/ 看排行；点渠道看钻取；/f/logdegrade/ 配 code_regex_window 规则
```
Expected: 页面正常、端点返回 source 标注、规则可保存且正则非法被拒。

- [ ] **Step 5: 提交**

```bash
git add ops-site/.gitignore
git commit -m "chore(ops-site): gitignore 忽略 .superpowers/ 原型目录"
```

## 验收标准

- [ ] dashboard 5min job 按渠道写 calls+errors，天级 job 滚动汇总并按保留期清理（默认 5min/14天、daily/180天，env 可配）。
- [ ] chquality 排行按区间错误率降序，本地优先、超期/跨界回源，source 如实标注。
- [ ] 钻取面板：原始错误日志（实时查主站，含状态码/信息）、按天趋势、命中降级事件、去配规则跳转。
- [ ] logdegrade 支持 code_regex_window 规则：错误码精确匹配 + content 正则 + 窗口累计 N 次，动作含 disable_notify，优先级先命中先执行，非法正则拒绝保存。
- [ ] 旧规则类型（consecutive_fail/window_fail_count）不回归。
- [ ] 三库兼容；全量 go test/vet/build 通过。

## 开放项（实施时必须核实，见 spec §11）

1. 主站是否已有"按渠道 calls+errors 计数"模板，否则需新增 `dashboard.channel_calls_errors`（出参 channel_id/calls/errors，入参 from_sec/to_sec）。
2. 主站错误日志模板出参是否已含 `content` 与 `other`，否则需补列。
3. `channel_daily.day` 时区基准与主站 logs.created_at 对齐。
4. localstore 迁移执行器对 ADD COLUMN "列已存在"的容错处理（Task 3.1 必须落实）。
5. localstore 用的 sqlite driver 名（测试 openTestDB 用）。
