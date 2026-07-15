# ops-site 上游站点属性扩展 + 余额监控真实消耗接入 实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 上游站点新增「重点渠道(标星)」「站点类型」两属性，余额监控页四个消耗字段(今日/近7日/本月/总消耗)改从上游真实 API 拉取并后台缓存，移除趋势图与展开行。

**Architecture:** 后端加两列 + 两张按天/总消耗表(方案B)；新增 ConsumeJob 每 5min 拉上游 `/api/data/self`(按天) 与 `/api/user/self`(累计)写本地缓存；List 只读本地并内存分窗聚合；内嵌 HTML 两页(upstream/monitor)增标星与类型控件、换四列消耗、删趋势。

**Tech Stack:** Go 1.22 + database/sql + SQLite(:memory: 测试)；ops-site 内嵌 HTML/JS 前端；testify(require/assert)。

## Global Constraints

- 数据库三库兼容(SQLite/MySQL≥5.7.8/PostgreSQL≥9.6)：新表用 `CREATE TABLE IF NOT EXISTS`，新列用 `ALTER TABLE ADD COLUMN`(参照 store.go 里 `ds_linked_sites.region` 那条)；日期存 TEXT `YYYY-MM-DD` 用字符串比较；不用 JSONB/GROUP_CONCAT/DB 特有函数。
- 迁移经 `datasourcestore.Migrations()` 追加，`ApplyMigrations` 已容忍 duplicate column 幂等错误。
- 内部单位换算 `quotaPerUnit = 500000`(500000=1USD)，复用 balance_job.go 常量。
- 上游 `/api/data/self` 单次跨度硬性 ≤ 2592000 秒(1个月)：采集固定用 30 天窗口。
- 上游鉴权头：`Authorization: {sk}`(无 Bearer) + `New-Api-User: {userID}`，与 `QueryBalance` 同款。
- 消耗明细保留窗口 `consumeRetentionDays = 35` 天，不复用 `defaultRetentionDays = 7`。
- 站点类型白名单：`new-api` / `sub2api` / `rpa`，缺省/非法归一为 `new-api`；非 new-api 类型采集直接跳过，不发上游调用、不写空消耗。
- 受保护标识 `new-api` / `QuantumNous` 严禁改动。
- 后端 JSON 若涉及主库业务不直接 import encoding/json；本模块 handler 现用 `encoding/json` 直连(既有风格)，沿用现状即可，勿引入不一致。

---

### Task 1: 数据库迁移 — 两列 + 两张消耗表

**Files:**
- Modify: `ops-site/internal/shell/datasourcestore/store.go`（`Migrations()` 函数，当前 42-116 行）
- Test: `ops-site/internal/shell/datasourcestore/consume_store_test.go`（新建）

**Interfaces:**
- Consumes: 无（起点任务）
- Produces: 表 `ds_upstream_daily_consume(target_id,date,quota_usd,updated_at)`、`ds_upstream_consume_total(target_id,total_usd,checked_at)`；列 `ds_upstream_targets.star_marked INTEGER`、`ds_upstream_targets.site_type TEXT`。测试助手 `newConsumeTestStore(t) *Store`。

- [ ] **Step 1: 写迁移 fixture 与建表断言测试**

新建 `ops-site/internal/shell/datasourcestore/consume_store_test.go`：

```go
package datasourcestore

import (
	"database/sql"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/require"
)

func newConsumeTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	s, err := New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	return s
}

func TestMigrations_ConsumeTablesAndColumns(t *testing.T) {
	s := newConsumeTestStore(t)
	// 新列可查询（存在即不报 no such column）
	_, err := s.db.Exec(`SELECT star_marked, site_type FROM ds_upstream_targets WHERE 1=0`)
	require.NoError(t, err)
	// 新表可写读
	_, err = s.db.Exec(`INSERT INTO ds_upstream_daily_consume(target_id,date,quota_usd,updated_at) VALUES(1,'2026-07-15',1.5,100)`)
	require.NoError(t, err)
	_, err = s.db.Exec(`INSERT INTO ds_upstream_consume_total(target_id,total_usd,checked_at) VALUES(1,9.9,100)`)
	require.NoError(t, err)
}

func TestMigrations_Idempotent(t *testing.T) {
	s := newConsumeTestStore(t)
	// 二次执行全部 DDL 不应致命报错（ADD COLUMN 靠 ApplyMigrations 容错）
	require.NoError(t, ApplyMigrations(s.db))
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run TestMigrations_ -v`
Expected: FAIL，`no such column: star_marked` 或新表不存在。

- [ ] **Step 3: 在 Migrations() 追加 DDL**

编辑 `store.go` 的 `Migrations()`，在 `ds_balance_monitor_config` 建表项之后、`}`(切片闭合) 之前追加：

```go
		// region 同款增量 ADD COLUMN：新库/旧库补列，已存在时靠 ApplyMigrations duplicate-column 容错忽略。
		`ALTER TABLE ds_upstream_targets ADD COLUMN star_marked INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE ds_upstream_targets ADD COLUMN site_type TEXT NOT NULL DEFAULT 'new-api'`,
		`CREATE TABLE IF NOT EXISTS ds_upstream_daily_consume (
			target_id  INTEGER NOT NULL,
			date       TEXT    NOT NULL,
			quota_usd  REAL    NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (target_id, date)
		)`,
		`CREATE TABLE IF NOT EXISTS ds_upstream_consume_total (
			target_id  INTEGER PRIMARY KEY,
			total_usd  REAL    NOT NULL DEFAULT 0,
			checked_at INTEGER NOT NULL
		)`,
```

- [ ] **Step 4: 运行测试确认通过**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run TestMigrations_ -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/shell/datasourcestore/store.go ops-site/internal/shell/datasourcestore/consume_store_test.go
git commit -m "feat(ops-site/datasource): 迁移新增 star_marked/site_type 列与两张消耗表"
```

---

### Task 2: Store 消耗读写方法 + UpstreamTarget 扩展字段

**Files:**
- Modify: `ops-site/internal/shell/datasourcestore/upstream_store.go`（`UpstreamTarget` 结构体 15-27 行）
- Create: `ops-site/internal/shell/datasourcestore/consume_store.go`
- Test: `ops-site/internal/shell/datasourcestore/consume_store_test.go`（追加）

**Interfaces:**
- Consumes: Task 1 的两张表；`newConsumeTestStore`。
- Produces:
  - `UpstreamTarget` 新增字段 `StarMarked bool`、`SiteType string`。
  - `DailyConsumeRow{Date string; QuotaUSD float64}`。
  - `func (s *Store) UpsertDailyConsume(ctx context.Context, targetID int64, date string, quotaUSD float64) error`
  - `func (s *Store) ConsumeWindowSince(ctx context.Context, targetID int64, fromDate string) ([]DailyConsumeRow, error)`（升序，`date >= fromDate`）
  - `func (s *Store) UpsertConsumeTotal(ctx context.Context, targetID int64, totalUSD float64, checkedAt int64) error`
  - `func (s *Store) GetConsumeTotal(ctx context.Context, targetID int64) (total float64, ok bool, err error)`
  - `func (s *Store) PurgeDailyConsumeBefore(ctx context.Context, beforeDate string) (int64, error)`

- [ ] **Step 1: 写 Store 方法测试**

在 `consume_store_test.go` 追加：

```go
func TestUpsertDailyConsume_Idempotent(t *testing.T) {
	s := newConsumeTestStore(t)
	ctx := context.Background()
	require.NoError(t, s.UpsertDailyConsume(ctx, 1, "2026-07-15", 2.0))
	require.NoError(t, s.UpsertDailyConsume(ctx, 1, "2026-07-15", 5.0)) // 覆盖
	rows, err := s.ConsumeWindowSince(ctx, 1, "2026-07-01")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "2026-07-15", rows[0].Date)
	assert.Equal(t, 5.0, rows[0].QuotaUSD)
}

func TestConsumeWindowSince_FilterAndOrder(t *testing.T) {
	s := newConsumeTestStore(t)
	ctx := context.Background()
	require.NoError(t, s.UpsertDailyConsume(ctx, 1, "2026-07-10", 1))
	require.NoError(t, s.UpsertDailyConsume(ctx, 1, "2026-07-14", 2))
	require.NoError(t, s.UpsertDailyConsume(ctx, 1, "2026-07-15", 3))
	require.NoError(t, s.UpsertDailyConsume(ctx, 2, "2026-07-15", 99)) // 别的 target 不混入
	rows, err := s.ConsumeWindowSince(ctx, 1, "2026-07-14")
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, "2026-07-14", rows[0].Date) // 升序
	assert.Equal(t, "2026-07-15", rows[1].Date)
}

func TestConsumeTotal_RoundTrip(t *testing.T) {
	s := newConsumeTestStore(t)
	ctx := context.Background()
	_, ok, err := s.GetConsumeTotal(ctx, 1)
	require.NoError(t, err)
	assert.False(t, ok) // 不存在
	require.NoError(t, s.UpsertConsumeTotal(ctx, 1, 12.5, 100))
	require.NoError(t, s.UpsertConsumeTotal(ctx, 1, 20.0, 200)) // 覆盖
	total, ok, err := s.GetConsumeTotal(ctx, 1)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, 20.0, total)
}

func TestPurgeDailyConsumeBefore(t *testing.T) {
	s := newConsumeTestStore(t)
	ctx := context.Background()
	require.NoError(t, s.UpsertDailyConsume(ctx, 1, "2026-06-01", 1))
	require.NoError(t, s.UpsertDailyConsume(ctx, 1, "2026-07-15", 2))
	n, err := s.PurgeDailyConsumeBefore(ctx, "2026-07-01")
	require.NoError(t, err)
	assert.Equal(t, int64(1), n)
	rows, err := s.ConsumeWindowSince(ctx, 1, "2000-01-01")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "2026-07-15", rows[0].Date)
}
```

测试文件顶部 import 需含 `"context"` 与 `"github.com/stretchr/testify/assert"`（require 已在）。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run 'TestUpsertDailyConsume|TestConsumeWindowSince|TestConsumeTotal|TestPurgeDailyConsume' -v`
Expected: FAIL，方法未定义 / `DailyConsumeRow` 未定义。

- [ ] **Step 3: 新建 consume_store.go 实现方法**

```go
package datasourcestore

import (
	"context"
	"database/sql"
	"errors"
)

// DailyConsumeRow 是 ds_upstream_daily_consume 的一行（供 handler 分窗聚合）。
type DailyConsumeRow struct {
	Date     string
	QuotaUSD float64
}

// UpsertDailyConsume 幂等写某 target 某日消耗（USD）。按 (target_id,date) 覆盖。
func (s *Store) UpsertDailyConsume(ctx context.Context, targetID int64, date string, quotaUSD float64) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ds_upstream_daily_consume(target_id, date, quota_usd, updated_at)
		 VALUES(?, ?, ?, strftime('%s','now'))
		 ON CONFLICT(target_id, date) DO UPDATE SET
		   quota_usd=excluded.quota_usd, updated_at=excluded.updated_at`,
		targetID, date, quotaUSD)
	return err
}

// ConsumeWindowSince 取某 target 自 fromDate(含)起的按天消耗行，date 升序。
func (s *Store) ConsumeWindowSince(ctx context.Context, targetID int64, fromDate string) ([]DailyConsumeRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT date, quota_usd FROM ds_upstream_daily_consume
		 WHERE target_id = ? AND date >= ? ORDER BY date ASC`,
		targetID, fromDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DailyConsumeRow
	for rows.Next() {
		var r DailyConsumeRow
		if err := rows.Scan(&r.Date, &r.QuotaUSD); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpsertConsumeTotal 写某 target 的累计总消耗快照（USD）。
func (s *Store) UpsertConsumeTotal(ctx context.Context, targetID int64, totalUSD float64, checkedAt int64) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ds_upstream_consume_total(target_id, total_usd, checked_at)
		 VALUES(?, ?, ?)
		 ON CONFLICT(target_id) DO UPDATE SET
		   total_usd=excluded.total_usd, checked_at=excluded.checked_at`,
		targetID, totalUSD, checkedAt)
	return err
}

// GetConsumeTotal 取某 target 总消耗；ok=false 表示无记录。
func (s *Store) GetConsumeTotal(ctx context.Context, targetID int64) (float64, bool, error) {
	var total float64
	err := s.db.QueryRowContext(ctx,
		`SELECT total_usd FROM ds_upstream_consume_total WHERE target_id=?`, targetID).Scan(&total)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return total, true, nil
}

// PurgeDailyConsumeBefore 删除 date < beforeDate 的按天消耗行，返回删除行数。
func (s *Store) PurgeDailyConsumeBefore(ctx context.Context, beforeDate string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM ds_upstream_daily_consume WHERE date < ?`, beforeDate)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
```

- [ ] **Step 4: UpstreamTarget 结构体加两字段**

编辑 `upstream_store.go` 的 `UpstreamTarget`(15-27 行)，在 `InvoiceType string` 后追加：

```go
	StarMarked  bool   // 重点渠道，UI 标星 + 排序置顶
	SiteType    string // 站点类型：new-api / sub2api / rpa，默认 new-api
```

- [ ] **Step 5: 运行测试确认通过**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run 'TestUpsertDailyConsume|TestConsumeWindowSince|TestConsumeTotal|TestPurgeDailyConsume' -v`
Expected: PASS。

- [ ] **Step 6: 提交**

```bash
git add ops-site/internal/shell/datasourcestore/consume_store.go ops-site/internal/shell/datasourcestore/upstream_store.go ops-site/internal/shell/datasourcestore/consume_store_test.go
git commit -m "feat(ops-site/datasource): Store 消耗读写方法与 UpstreamTarget 扩展字段"
```

---

### Task 3: 上游站点新属性 CRUD 持久化与类型归一

**Files:**
- Modify: `ops-site/internal/shell/datasourcestore/upstream_store.go`（Create/Get/Update/List/scan 全链路）
- Test: `ops-site/internal/shell/datasourcestore/consume_store_test.go`（追加属性往返测试）

**Interfaces:**
- Consumes: Task 1 两列；Task 2 的 `UpstreamTarget.StarMarked/SiteType`、`newConsumeTestStore`。
- Produces:
  - 包内 `normalizeSiteType(string) string`：仅保留 `new-api/sub2api/rpa`，空/未知值返回 `new-api`。
  - `CreateUpstream/CreateUpstreamTx/GetUpstream/UpdateUpstream/ListEnabledUpstream/ListAllUpstream` 全链路持久化两字段。

- [ ] **Step 1: 写属性往返与归一测试**

在 `consume_store_test.go` 追加：

```go
func TestUpstreamAttrs_CRUDRoundTrip(t *testing.T) {
	s := newConsumeTestStore(t)
	ctx := context.Background()
	id, err := s.CreateUpstream(ctx, UpstreamTarget{
		Name: "重点站", BaseURL: "https://example.com", SK: "sk-test",
		Enabled: true, UserID: 7, StarMarked: true, SiteType: "sub2api",
	})
	require.NoError(t, err)
	got, err := s.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.True(t, got.StarMarked)
	assert.Equal(t, "sub2api", got.SiteType)

	got.Name, got.SK, got.StarMarked, got.SiteType = "普通站", "", false, "rpa"
	require.NoError(t, s.UpdateUpstream(ctx, got))
	updated, err := s.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.False(t, updated.StarMarked)
	assert.Equal(t, "rpa", updated.SiteType)

	all, err := s.ListAllUpstream(ctx)
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, "rpa", all[0].SiteType)
}

func TestUpstreamAttrs_DefaultAndUnknownTypeBecomeNewAPI(t *testing.T) {
	s := newConsumeTestStore(t)
	ctx := context.Background()
	for _, typ := range []string{"", "unknown"} {
		id, err := s.CreateUpstream(ctx, UpstreamTarget{
			Name: "站-" + typ, BaseURL: "https://example.com", SK: "sk-test",
			Enabled: true, SiteType: typ,
		})
		require.NoError(t, err)
		got, err := s.GetUpstream(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, "new-api", got.SiteType)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run TestUpstreamAttrs -v`
Expected: FAIL，读回字段为零值/SQL Scan 列数不匹配（尚未持久化）。

- [ ] **Step 3: 加站点类型归一函数**

在 `upstream_store.go` 的 `UpstreamTarget` 后添加行为明确的包内函数：

```go
func normalizeSiteType(siteType string) string {
	switch siteType {
	case "new-api", "sub2api", "rpa":
		return siteType
	default:
		return "new-api"
	}
}
```

Create/CreateTx/Update 写库前均以该函数归一 `t.SiteType`。

- [ ] **Step 4: 扩展 Create/CreateTx/Update SQL**

三处写 SQL 必须满足：
- Create / CreateTx 的列与 VALUES 新增 `star_marked, site_type`，参数为 `boolToInt(t.StarMarked), normalizeSiteType(t.SiteType)`。
- Update 的 SET 新增 `star_marked=?, site_type=?`；保留现有 `base_url=COALESCE(NULLIF(?, ''), base_url)` 与 SK 保留语义；目标不存在仍返回 `ErrUpstreamNotFound`。
- 不改 threshold/contact/invoice 的分表契约。

- [ ] **Step 5: 扩展 Get/List SELECT 与 Scan**

在 `GetUpstream`、`ListEnabledUpstream`、`ListAllUpstream` 三个 SELECT 的末尾添加：

```sql
, t.star_marked, COALESCE(NULLIF(t.site_type,''),'new-api')
```

在 `GetUpstream` 与 `queryUpstreamTargets` 中新增 `var starMarked int`；Scan 末尾对应 `&starMarked, &t.SiteType`；Scan 后设置 `t.StarMarked = starMarked != 0`，并再次 `t.SiteType = normalizeSiteType(t.SiteType)` 防御脏数据。

- [ ] **Step 6: 运行 Store 全包测试**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -v`
Expected: PASS；属性往返、类型归一、既有 store 行为全通过。

- [ ] **Step 7: 提交**

```bash
git add ops-site/internal/shell/datasourcestore/upstream_store.go ops-site/internal/shell/datasourcestore/consume_store_test.go
git commit -m "feat(ops-site/datasource): 上游站点持久化标星与站点类型"
```

---

### Task 4: 上游消耗查询函数（/api/data/self + /api/user/self）

**Files:**
- Create: `ops-site/internal/feature/datasource/consume_query.go`
- Test: `ops-site/internal/feature/datasource/consume_query_test.go`

**Interfaces:**
- Consumes: 复用 `balance_job.go` 的常量 `quotaPerUnit`、`maxRawQuota`、`maxResponseBodySize`、`dayStringUpstream`。
- Produces:
  - `type DayConsume struct { Date string; QuotaUSD float64 }`
  - `func QueryDailyConsume(ctx context.Context, baseURL, sk string, userID int64, start, end int64) ([]DayConsume, error)`（GET `/api/data/self?start_timestamp=&end_timestamp=`，按天合并 sum(quota)/500000，date 用本地时区 YYYY-MM-DD）
  - `func QueryTotalConsume(ctx context.Context, baseURL, sk string, userID int64) (float64, error)`（GET `/api/user/self`，used_quota/500000）
  - 类型别名 `type consumeDailyFunc = func(ctx context.Context, baseURL, sk string, userID int64, start, end int64) ([]DayConsume, error)` 与 `type consumeTotalFunc = func(ctx context.Context, baseURL, sk string, userID int64) (float64, error)`（供 Task 5 注入 mock）

- [ ] **Step 1: 写查询函数测试（httptest 打桩上游）**

```go
package datasource

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQueryDailyConsume_MergeByDate(t *testing.T) {
	// 上游同一天多条(按 model 分组) → 按 date 合并 sum(quota)/500000
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/data/self", r.URL.Path)
		assert.NotEmpty(t, r.URL.Query().Get("start_timestamp"))
		w.Header().Set("Content-Type", "application/json")
		// 2026-07-15 本地 00:00 附近两条 + 另一天一条；created_at 用当天时间戳
		_, _ = w.Write([]byte(`{"success":true,"data":[
			{"created_at":1752537600,"quota":500000},
			{"created_at":1752537600,"quota":250000},
			{"created_at":1752624000,"quota":1000000}
		]}`))
	}))
	defer srv.Close()
	out, err := QueryDailyConsume(context.Background(), srv.URL, "sk", 1, 1752451200, 1752624000)
	require.NoError(t, err)
	// 按 date 合并成两天；金额 = quota/500000
	m := map[string]float64{}
	for _, d := range out {
		m[d.Date] += d.QuotaUSD
	}
	assert.InDelta(t, 1.5, m[dayStringUpstream(1752537600)], 1e-9)
	assert.InDelta(t, 2.0, m[dayStringUpstream(1752624000)], 1e-9)
}

func TestQueryDailyConsume_RejectFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":false,"data":[]}`))
	}))
	defer srv.Close()
	_, err := QueryDailyConsume(context.Background(), srv.URL, "sk", 1, 0, 100)
	require.Error(t, err)
}

func TestQueryTotalConsume(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/user/self", r.URL.Path)
		_, _ = w.Write([]byte(`{"success":true,"data":{"used_quota":5000000}}`))
	}))
	defer srv.Close()
	total, err := QueryTotalConsume(context.Background(), srv.URL, "sk", 1)
	require.NoError(t, err)
	assert.InDelta(t, 10.0, total, 1e-9) // 5000000/500000
}

func TestQueryTotalConsume_RejectNegative(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"data":{"used_quota":-1}}`))
	}))
	defer srv.Close()
	_, err := QueryTotalConsume(context.Background(), srv.URL, "sk", 1)
	require.Error(t, err)
}
```

> 注：`created_at` 是秒级时间戳；实现里用 `dayStringUpstream(created_at)` 归到本地自然日。测试断言用同一函数换算，避免时区耦合。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run 'TestQueryDailyConsume|TestQueryTotalConsume' -v`
Expected: FAIL，函数未定义。

- [ ] **Step 3: 实现 consume_query.go**

```go
package datasource

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

const consumeDataEndpoint = "/api/data/self"

// DayConsume 是按天合并后的单日消耗（USD）。
type DayConsume struct {
	Date     string
	QuotaUSD float64
}

type consumeDailyFunc = func(ctx context.Context, baseURL, sk string, userID int64, start, end int64) ([]DayConsume, error)
type consumeTotalFunc = func(ctx context.Context, baseURL, sk string, userID int64) (float64, error)

// QueryDailyConsume 拉 /api/data/self 按天消耗，跨度 ≤ 30 天。同一天多条按 date 合并 sum(quota)/500000。
func QueryDailyConsume(ctx context.Context, baseURL, sk string, userID int64, start, end int64) ([]DayConsume, error) {
	q := fmt.Sprintf("?start_timestamp=%d&end_timestamp=%d", start, end)
	url := strings.TrimRight(baseURL, "/") + consumeDataEndpoint + q
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", sk)
	req.Header.Set("New-Api-User", strconv.FormatInt(userID, 10))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("upstream status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodySize))
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	var dataResp struct {
		Success bool `json:"success"`
		Data    []struct {
			CreatedAt int64 `json:"created_at"`
			Quota     int64 `json:"quota"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &dataResp); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}
	if !dataResp.Success {
		return nil, fmt.Errorf("upstream returned success=false")
	}
	byDate := map[string]float64{}
	for _, d := range dataResp.Data {
		if d.Quota < 0 || float64(d.Quota) > maxRawQuota {
			continue // 跳过异常点，不整体失败
		}
		byDate[dayStringUpstream(d.CreatedAt)] += float64(d.Quota) / quotaPerUnit
	}
	out := make([]DayConsume, 0, len(byDate))
	for date, usd := range byDate {
		out = append(out, DayConsume{Date: date, QuotaUSD: usd})
	}
	return out, nil
}

// QueryTotalConsume 拉 /api/user/self 的 used_quota（USD）。
func QueryTotalConsume(ctx context.Context, baseURL, sk string, userID int64) (float64, error) {
	url := strings.TrimRight(baseURL, "/") + balanceQueryEndpoint // 复用 /api/user/self 常量
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", sk)
	req.Header.Set("New-Api-User", strconv.FormatInt(userID, 10))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("upstream status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodySize))
	if err != nil {
		return 0, fmt.Errorf("read body: %w", err)
	}
	var userResp struct {
		Success bool `json:"success"`
		Data    struct {
			UsedQuota int64 `json:"used_quota"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &userResp); err != nil {
		return 0, fmt.Errorf("parse response: %w", err)
	}
	if !userResp.Success {
		return 0, fmt.Errorf("upstream returned success=false")
	}
	raw := userResp.Data.UsedQuota
	if raw < 0 {
		return 0, fmt.Errorf("invalid response: negative used_quota (%d)", raw)
	}
	if float64(raw) > maxRawQuota {
		return 0, fmt.Errorf("invalid response: used_quota (%d) exceeds max", raw)
	}
	return float64(raw) / quotaPerUnit, nil
}
```

> `balanceQueryEndpoint`（=`/api/user/self`）与 `dayStringUpstream`、`quotaPerUnit`、`maxRawQuota`、`maxResponseBodySize` 均已在 `balance_job.go`/`upstream_handler.go` 定义，直接复用。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run 'TestQueryDailyConsume|TestQueryTotalConsume' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/datasource/consume_query.go ops-site/internal/feature/datasource/consume_query_test.go
git commit -m "feat(ops-site/datasource): 上游按天消耗与总消耗查询函数"
```

---

### Task 5: ConsumeJob 采集与清理

**Files:**
- Create: `ops-site/internal/feature/datasource/consume_job.go`
- Test: `ops-site/internal/feature/datasource/consume_job_test.go`

**Interfaces:**
- Consumes: Task 2 store 方法；Task 4 `DayConsume`/`consumeDailyFunc`/`consumeTotalFunc`；复用 `balance_job.go` 的 `nowFunc`、`dayStringUpstream`、`dayStartSecUpstream`、常量 `consumeRetentionDays`（本任务新增到 balance_job.go 常量块）。
- Produces:
  - `type ConsumeJob struct` 含字段 `store *datasourcestore.Store; dailyFn consumeDailyFunc; totalFn consumeTotalFunc; now nowFunc; logger *slog.Logger; retentionDays int64`
  - `func (j *ConsumeJob) runOnce(ctx context.Context) error`
  - `func (j *ConsumeJob) PollByID(ctx context.Context, id int64)`（新增站点后即时采集）
  - `func (j *ConsumeJob) collectTarget(ctx context.Context, t datasourcestore.UpstreamTarget)`
  - 常量 `consumeRetentionDays int64 = 35`、`consumeWindowDays int64 = 30`

- [ ] **Step 1: 写采集测试（注入 mock fn）**

```go
package datasource

import (
	"context"
	"errors"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newJobTestStore(t *testing.T) *datasourcestore.Store {
	// 复用 datasourcestore 测试构造：这里直接建库+迁移
	// （若 datasourcestore 未导出测试助手，本测试用 store 公有 API 构造数据）
	t.Helper()
	return newConsumeJobStore(t) // 见 helper（在同测试文件内用 sql.Open+Migrations 实现）
}

func TestConsumeJob_SkipNonNewAPI(t *testing.T) {
	s := newJobTestStore(t)
	ctx := context.Background()
	_, err := s.CreateUpstream(ctx, datasourcestore.UpstreamTarget{
		Name: "rpa站", BaseURL: "https://x", SK: "sk", Enabled: true, SiteType: "rpa",
	})
	require.NoError(t, err)
	called := false
	j := &ConsumeJob{
		store: s,
		dailyFn: func(ctx context.Context, b, sk string, uid, st, en int64) ([]DayConsume, error) {
			called = true
			return nil, nil
		},
		totalFn: func(ctx context.Context, b, sk string, uid int64) (float64, error) { return 0, nil },
	}
	require.NoError(t, j.runOnce(ctx))
	assert.False(t, called, "非 new-api 类型不得发起上游调用")
}

func TestConsumeJob_FaultIsolation(t *testing.T) {
	s := newJobTestStore(t)
	ctx := context.Background()
	id1, _ := s.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "站1", BaseURL: "https://a", SK: "sk", Enabled: true, SiteType: "new-api"})
	id2, _ := s.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "站2", BaseURL: "https://b", SK: "sk", Enabled: true, SiteType: "new-api"})
	j := &ConsumeJob{
		store: s,
		dailyFn: func(ctx context.Context, b, sk string, uid, st, en int64) ([]DayConsume, error) {
			if b == "https://a" {
				return nil, errors.New("boom") // 站1 失败
			}
			return []DayConsume{{Date: "2026-07-15", QuotaUSD: 3.0}}, nil
		},
		totalFn: func(ctx context.Context, b, sk string, uid int64) (float64, error) { return 7.0, nil },
	}
	require.NoError(t, j.runOnce(ctx)) // 单站失败不返回致命错误
	// 站2 数据落库
	rows, err := s.ConsumeWindowSince(ctx, id2, "2000-01-01")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, 3.0, rows[0].QuotaUSD)
	total, ok, _ := s.GetConsumeTotal(ctx, id2)
	require.True(t, ok)
	assert.Equal(t, 7.0, total)
	_ = id1
}
```

同文件加 helper（避免跨包私有依赖）：

```go
func newConsumeJobStore(t *testing.T) *datasourcestore.Store {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range datasourcestore.Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	s, err := datasourcestore.New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	return s
}
```

helper 需 import `"database/sql"` 与 `_ "github.com/glebarez/go-sqlite"`。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestConsumeJob -v`
Expected: FAIL，`ConsumeJob` 未定义。

- [ ] **Step 3: 实现 consume_job.go**

```go
package datasource

import (
	"context"
	"log/slog"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// ConsumeJob 采集上游真实消耗：每 target 拉 /api/data/self(按天) 与 /api/user/self(累计)，写本地缓存。
// 仅处理 enabled 且 site_type==new-api 的站点；单站失败隔离，不影响其余。
type ConsumeJob struct {
	store         *datasourcestore.Store
	dailyFn       consumeDailyFunc
	totalFn       consumeTotalFunc
	now           nowFunc
	logger        *slog.Logger
	retentionDays int64
}

func (j *ConsumeJob) nowSec() int64 {
	if j.now != nil {
		return j.now()
	}
	return nowSecUpstream()
}

// runOnce 采集全部启用站点，然后清理过期按天消耗。
func (j *ConsumeJob) runOnce(ctx context.Context) error {
	targets, err := j.store.ListEnabledUpstream(ctx)
	if err != nil {
		return err
	}
	for _, t := range targets {
		if t.SiteType != "new-api" {
			continue // 预留类型跳过，不发上游调用
		}
		j.collectTarget(ctx, t)
	}
	retention := j.retentionDays
	if retention <= 0 {
		retention = consumeRetentionDays
	}
	beforeDate := dayStringUpstream(j.nowSec() - retention*86400)
	if _, err := j.store.PurgeDailyConsumeBefore(ctx, beforeDate); err != nil && j.logger != nil {
		j.logger.Warn("purge daily consume failed", "err", err)
	}
	return nil
}

// PollByID 即时采集单站（新增/导入后触发）。未启用/非 new-api/不存在则静默跳过。
func (j *ConsumeJob) PollByID(ctx context.Context, id int64) {
	t, err := j.store.GetUpstream(ctx, id)
	if err != nil {
		return
	}
	if !t.Enabled || t.SiteType != "new-api" {
		return
	}
	j.collectTarget(ctx, t)
}

// collectTarget 采集单站：拉按天消耗逐天 upsert + 拉累计总消耗 upsert。失败仅记日志。
func (j *ConsumeJob) collectTarget(ctx context.Context, t datasourcestore.UpstreamTarget) {
	now := j.nowSec()
	start := dayStartSecUpstream(now) - consumeWindowDays*86400
	days, err := j.dailyFn(ctx, t.BaseURL, t.SK, t.UserID, start, now)
	if err != nil {
		if j.logger != nil {
			j.logger.Warn("consume daily query failed", "target", t.Name, "err", err)
		}
	} else {
		for _, d := range days {
			if e := j.store.UpsertDailyConsume(ctx, t.ID, d.Date, d.QuotaUSD); e != nil && j.logger != nil {
				j.logger.Warn("upsert daily consume failed", "target", t.Name, "err", e)
			}
		}
	}
	total, err := j.totalFn(ctx, t.BaseURL, t.SK, t.UserID)
	if err != nil {
		if j.logger != nil {
			j.logger.Warn("consume total query failed", "target", t.Name, "err", err)
		}
		return
	}
	if e := j.store.UpsertConsumeTotal(ctx, t.ID, total, now); e != nil && j.logger != nil {
		j.logger.Warn("upsert consume total failed", "target", t.Name, "err", e)
	}
}
```

在 `balance_job.go` 常量块追加：

```go
	// consumeRetentionDays 消耗明细保留天数（≥当月最大天数，覆盖本月消耗）。
	consumeRetentionDays int64 = 35
	// consumeWindowDays 单次拉取窗口（上游硬约束 ≤ 1 个月）。
	consumeWindowDays int64 = 30
```

- [ ] **Step 4: 运行测试确认通过**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestConsumeJob -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/datasource/consume_job.go ops-site/internal/feature/datasource/consume_job_test.go ops-site/internal/feature/datasource/balance_job.go
git commit -m "feat(ops-site/datasource): 新增 ConsumeJob 采集上游真实消耗并清理"
```

---

### Task 6: 装配 ConsumeJob 到 Feature + 常量声明

**Files:**
- Modify: `ops-site/internal/feature/datasource/balance_job.go`（常量块，19-30 行附近）
- Modify: `ops-site/internal/feature/datasource/consume_job.go`（若常量放此文件则在此声明；二选一，避免重复定义）
- Modify: `ops-site/internal/feature/datasource/feature.go`（`wireJobs` 98-107 行、`upstreamHandler` 的 poll 注入）

**Interfaces:**
- Consumes: Task 5 `ConsumeJob`；Task 4 `QueryDailyConsume`/`QueryTotalConsume`。
- Produces: job 列表新增 `datasource.consume`（Interval=pollInterval=5min）；`ConsumeJob` 实例经 `withConsumePoll` 注入 `upstreamHandler`，供 Create 后即时采集。

> 决策：常量 `consumeRetentionDays=35`、`consumeWindowDays=30` 在 `consume_job.go` 顶部声明（与使用处同文件），不放 balance_job.go，避免跨文件常量分散。Task 5 Step 3 的实现已假定同文件可见——在 consume_job.go 顶部补 `const ( consumeRetentionDays int64 = 35; consumeWindowDays int64 = 30 )`。

- [ ] **Step 1: 在 consume_job.go 顶部补常量**

确认 `consume_job.go` 含：

```go
const (
	consumeRetentionDays int64 = 35
	consumeWindowDays    int64 = 30
)
```

- [ ] **Step 2: upstreamHandler 增消耗 poller 注入点**

在 `upstream_handler.go` 的 `upstreamHandler` 结构体加字段 `consumePoll upstreamPoller`，并加方法：

```go
// withConsumePoll 注入消耗采集 job（feature.go 构造后调用），供 Create 成功后即时采集。
func (h *upstreamHandler) withConsumePoll(p upstreamPoller) { h.consumePoll = p }
```

（`upstreamPoller` 接口已存在：`PollByID(ctx, id)`；`ConsumeJob.PollByID` 已满足。）

- [ ] **Step 3: Create handler 尾部触发消耗即时采集**

在 `upstream_handler.go` 的 `Create` 末尾，现有 `if h.poll != nil && req.Enabled { go h.poll.PollByID(...) }` 之后追加：

```go
	if h.consumePoll != nil && req.Enabled {
		go h.consumePoll.PollByID(context.Background(), id)
	}
```

- [ ] **Step 4: wireJobs 构造并装配 ConsumeJob**

修改 `feature.go` 的 `wireJobs`：

```go
func (f *Feature) wireJobs(uh *upstreamHandler, store *datasourcestore.Store, deps shell.Deps) {
	poll := &PollJob{store: store, notify: deps.Notify, queryFn: QueryBalance, logger: deps.Logger}
	uh.withPoll(poll)
	daily := &DailyJob{store: store, logger: deps.Logger}
	consume := &ConsumeJob{store: store, dailyFn: QueryDailyConsume, totalFn: QueryTotalConsume, logger: deps.Logger}
	uh.withConsumePoll(consume)
	f.jobList = []jobs.Job{
		{Name: "balance.poll", Interval: pollInterval, Run: func(ctx context.Context) error { return poll.runOnce(ctx) }},
		{Name: "balance.daily", Interval: dailyInterval, Run: func(ctx context.Context) error { return daily.runOnce(ctx) }},
		{Name: "datasource.consume", Interval: pollInterval, Run: func(ctx context.Context) error { return consume.runOnce(ctx) }},
	}
}
```

- [ ] **Step 5: 编译 + 运行 datasource 包全测**

Run: `cd ops-site && go build ./... && go test ./internal/feature/datasource/ ./internal/shell/datasourcestore/ -v`
Expected: 编译通过，全部测试 PASS。

- [ ] **Step 6: 提交**

```bash
git add ops-site/internal/feature/datasource/consume_job.go ops-site/internal/feature/datasource/consume_job_test.go ops-site/internal/feature/datasource/consume_query.go ops-site/internal/feature/datasource/consume_query_test.go ops-site/internal/feature/datasource/feature.go ops-site/internal/feature/datasource/upstream_handler.go
git commit -m "feat(ops-site/datasource): 装配 ConsumeJob 采集上游真实消耗"
```

---

### Task 7: List 视图/入参扩展 + buildTargetView 四消耗字段

**Files:**
- Modify: `ops-site/internal/feature/datasource/upstream_handler.go`（`upstreamTargetView` 40-56 行、`buildTargetView` 102-127 行、`upstreamTargetReq` 129-139 行、`Create` 156-159 行、`Update` 185-187 行）
- Test: `ops-site/internal/feature/datasource/consume_window_test.go`（新建，测分窗聚合纯函数）

**Interfaces:**
- Consumes: Task 2 `ConsumeWindowSince`/`GetConsumeTotal`/`DailyConsumeRow`；Task 3 视图字段。
- Produces:
  - `upstreamTargetView` 新增 `StarMarked bool`、`SiteType string`、`Last7Consumed float64`、`MonthConsumed float64`、`TotalConsumed float64`；移除 `Trend []float64`；`TodayConsumed` 改来源。
  - `upstreamTargetReq` 新增 `StarMarked bool json:"star_marked"`、`SiteType string json:"site_type"`。
  - 纯函数 `func sumConsumeWindows(rows []datasourcestore.DailyConsumeRow, today, monthStart, last7Start string) (todayC, last7C, monthC float64)`（date 字符串比较分窗；rows 已升序）

- [ ] **Step 1: 写分窗纯函数测试**

新建 `consume_window_test.go`：

```go
package datasource

import (
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/stretchr/testify/assert"
)

func TestSumConsumeWindows(t *testing.T) {
	rows := []datasourcestore.DailyConsumeRow{
		{Date: "2026-07-01", QuotaUSD: 10}, // 本月内，7日外
		{Date: "2026-07-09", QuotaUSD: 2},  // 近7日内(含 today-6=07-09)
		{Date: "2026-07-14", QuotaUSD: 3},  // 近7日内
		{Date: "2026-07-15", QuotaUSD: 5},  // 今日
	}
	today, monthStart, last7Start := "2026-07-15", "2026-07-01", "2026-07-09"
	td, l7, mo := sumConsumeWindows(rows, today, monthStart, last7Start)
	assert.Equal(t, 5.0, td)          // 仅今日
	assert.Equal(t, 10.0, l7)         // 07-09+07-14+07-15 = 2+3+5
	assert.Equal(t, 20.0, mo)         // 全部四条
}

func TestSumConsumeWindows_Empty(t *testing.T) {
	td, l7, mo := sumConsumeWindows(nil, "2026-07-15", "2026-07-01", "2026-07-09")
	assert.Zero(t, td)
	assert.Zero(t, l7)
	assert.Zero(t, mo)
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestSumConsumeWindows -v`
Expected: FAIL，`sumConsumeWindows` 未定义。

- [ ] **Step 3: 实现分窗函数 + 改视图结构**

`upstream_handler.go` 加纯函数：

```go
// sumConsumeWindows 用 date 字符串比较把升序按天消耗行分到今日/近7日/本月三窗累加。
func sumConsumeWindows(rows []datasourcestore.DailyConsumeRow, today, monthStart, last7Start string) (todayC, last7C, monthC float64) {
	for _, r := range rows {
		if r.Date >= monthStart {
			monthC += r.QuotaUSD
		}
		if r.Date >= last7Start {
			last7C += r.QuotaUSD
		}
		if r.Date == today {
			todayC += r.QuotaUSD
		}
	}
	return
}
```

改 `upstreamTargetView`：删 `Trend []float64` 行，加：

```go
	StarMarked    bool    `json:"star_marked"`
	SiteType      string  `json:"site_type"`
	Last7Consumed float64 `json:"last7_consumed"`
	MonthConsumed float64 `json:"month_consumed"`
	TotalConsumed float64 `json:"total_consumed"`
```

（`TodayConsumed float64 json:"today_consumed"` 保留字段名不变。）

- [ ] **Step 4: 改 buildTargetView 取数逻辑**

替换 `buildTargetView` 中「今日消耗 + Trend」两段（现 114-125 行）为：

```go
	v.StarMarked, v.SiteType = t.StarMarked, t.SiteType
	now := nowSecUpstream()
	todayStr := dayStringUpstream(now)
	monthStart := time.Unix(now, 0).Format("2006-01") + "-01"
	last7Start := dayStringUpstream(now - 6*86400)
	fromDate := monthStart
	if last7Start < fromDate {
		fromDate = last7Start
	}
	if rows, err := h.store.ConsumeWindowSince(ctx, t.ID, fromDate); err == nil {
		v.TodayConsumed, v.Last7Consumed, v.MonthConsumed = sumConsumeWindows(rows, todayStr, monthStart, last7Start)
	}
	if total, ok, _ := h.store.GetConsumeTotal(ctx, t.ID); ok {
		v.TotalConsumed = total
	}
```

保留视图里余额/state/last_checked 那段不动（`UpstreamLastSuccess`）。删掉原 `UpstreamDailySince` 取今日消耗与 `UpstreamHistorySince` 拼 Trend 的两段。

- [ ] **Step 5: 改入参与 Create/Update 落字段**

`upstreamTargetReq` 加：

```go
	StarMarked bool   `json:"star_marked"`
	SiteType   string `json:"site_type"`
```

`Create` 的 `datasourcestore.UpstreamTarget{...}` 字面量加 `StarMarked: req.StarMarked, SiteType: req.SiteType`；`Update` 的字面量同样加这两字段（归一在 store 层 normalizeSiteType 完成）。

- [ ] **Step 6: 编译 + 运行 datasource 包全测**

Run: `cd ops-site && go build ./... && go test ./internal/feature/datasource/ -v`
Expected: 编译通过（确认 `time` 已 import）；全部 PASS。

- [ ] **Step 7: 提交**

```bash
git add ops-site/internal/feature/datasource/upstream_handler.go ops-site/internal/feature/datasource/consume_window_test.go
git commit -m "feat(ops-site/datasource): List 视图输出四消耗字段与站点属性"
```

---

### Task 8: 前端 upstream.html — 标星开关 + 类型下拉 + 置顶排序

**Files:**
- Modify: `ops-site/internal/feature/datasource/ui/upstream.html`

**Interfaces:**
- Consumes: Task 7 的 List 返回字段 `star_marked`/`site_type`；PUT/POST 接受 `star_marked`/`site_type`。
- Produces: 无（前端终端页面）。手工验证。

> 该页无自动化测试基座（内嵌 HTML）。本任务用「构建通过 + 手工核对渲染」验证；不为静态 HTML 造 JS 单测。

- [ ] **Step 1: 编辑弹窗加两控件**

在 modal body 的「用户ID / 启用」`fg-row`（当前 84-92 行）之后、测试连接按钮之前插入：

```html
      <div class="fg-row">
        <div class="fg"><label>站点类型</label>
          <select id="f_site_type" style="width:100%;padding:9px 12px;border:1px solid #e2e8f0;border-radius:8px;font-size:13px;">
            <option value="new-api">new-api</option>
            <option value="sub2api">sub2api（采集暂未支持）</option>
            <option value="rpa">rpa（采集暂未支持）</option>
          </select>
        </div>
        <div class="fg"><label>重点渠道</label>
          <div style="display:flex;align-items:center;gap:8px;margin-top:8px;">
            <span class="toggle" id="f_star_toggle" onclick="this.classList.toggle('on')"></span>
            <span style="font-size:13px;color:#475569">标星置顶</span>
          </div>
        </div>
      </div>
```

- [ ] **Step 2: payload() 带上两字段**

改 `payload()`（242-250 行）新增两行：

```js
    site_type: document.getElementById('f_site_type').value,
    star_marked: document.getElementById('f_star_toggle').classList.contains('on'),
```

- [ ] **Step 3: openAdd / openEdit 初始化两控件**

`openAdd()`（219-225 行）末尾（`$('#editModal')` 前）加：

```js
  document.getElementById('f_site_type').value='new-api';
  document.getElementById('f_star_toggle').classList.remove('on');
```

`openEdit(id)`（226 行起）在 `$('#editModal')` 前加：

```js
  document.getElementById('f_site_type').value=t.site_type||'new-api';
  document.getElementById('f_star_toggle').classList.toggle('on', !!t.star_marked);
```

- [ ] **Step 4: toggleEnabled 防清零**

`toggleEnabled`（194-205 行）的 PUT body 补两字段原值：

```js
      body:JSON.stringify({name:t.name,base_url:'',sk:'',enabled:!nowOn,user_id:t.user_id||0,
        site_type:t.site_type||'new-api',star_marked:!!t.star_marked})});
```

- [ ] **Step 5: 列表行显示 ★ + 置顶排序**

改 `render()`（169-192 行）站点名单元格，`site-name` 前加星标：

```js
      <td><div class="site-name">${t.star_marked?'★ ':''}${esc(t.name)}</div></td>
```

排序：`render()` 里 `sorted` 计算后，在 `.sort(...)` 基础上追加「标星置顶」——改为先按 star 分组。最简做法：sort 比较函数最前面加一层：

```js
  const sorted = targets.slice().sort((a,b)=>{
    if(!!b.star_marked !== !!a.star_marked) return (b.star_marked?1:0)-(a.star_marked?1:0);
    const x=sortVal(a,sortKey), y=sortVal(b,sortKey);
    if(typeof x==='string') return sortDir==='asc'?x.localeCompare(y):y.localeCompare(x);
    return sortDir==='asc'?x-y:y-x;
  });
```

- [ ] **Step 6: 构建校验 + 手工核对**

Run: `cd ops-site && go build ./...`（embed 变更需重编）
Expected: 编译通过。
手工核对（记录于提交说明，不阻断）：新增站点选类型/开标星→保存→列表名前显示 ★ 且置顶；编辑回填正确；toggle 启用后类型/标星不丢。

- [ ] **Step 7: 提交**

```bash
git add ops-site/internal/feature/datasource/ui/upstream.html
git commit -m "feat(ops-site/datasource): 上游站点页支持标星与站点类型"
```

---

### Task 9: 前端 monitor.html — 四列消耗 + 删趋势/展开行 + 星标置顶

**Files:**
- Modify: `ops-site/internal/feature/datasource/ui/monitor.html`

**Interfaces:**
- Consumes: Task 7 List 字段 `today_consumed`/`last7_consumed`/`month_consumed`/`total_consumed`/`star_marked`。
- Produces: 无（前端终端页面）。手工验证。

- [ ] **Step 1: 表头换列**

改 thead（47-55 行）：把「今日消耗 / 近7次趋势」两列替换为四列消耗，删除趋势列：

```html
      <thead><tr>
        <th class="sortable" data-k="name">站点 <span class="arr">▲▼</span></th>
        <th class="sortable sort-desc" data-k="balance">当前余额 <span class="arr">▼</span></th>
        <th class="sortable" data-k="threshold">阈值 <span class="arr">▲▼</span></th>
        <th class="sortable" data-k="today">今日消耗 <span class="arr">▲▼</span></th>
        <th class="sortable" data-k="last7">近7日 <span class="arr">▲▼</span></th>
        <th class="sortable" data-k="month">本月 <span class="arr">▲▼</span></th>
        <th class="sortable" data-k="total">总消耗 <span class="arr">▲▼</span></th>
        <th class="sortable" data-k="checked">最近检查 <span class="arr">▲▼</span></th>
        <th>状态</th><th style="text-align:right">配置</th>
      </tr></thead>
```

- [ ] **Step 2: sortVal 增三个 key**

改 `sortVal`（104-113 行）switch 增：

```js
    case 'today': return t.today_consumed ?? -1;
    case 'last7': return t.last7_consumed ?? -1;
    case 'month': return t.month_consumed ?? -1;
    case 'total': return t.total_consumed ?? -1;
```

（删除原 `case 'today'` 重复；确保只保留一份 today。）

- [ ] **Step 3: render 改行渲染，删展开与趋势**

替换 `render()`（116-146 行）行模板部分。删掉 `sparkHTML` 调用、`onclick="toggle(...)"`、展开行 `if(expanded===t.id)`：

```js
function render(){
  const sorted = targets.slice().sort((a,b)=>{
    if(!!b.star_marked !== !!a.star_marked) return (b.star_marked?1:0)-(a.star_marked?1:0);
    const x=sortVal(a,sortKey), y=sortVal(b,sortKey);
    if(typeof x==='string') return sortDir==='asc'?x.localeCompare(y):y.localeCompare(x);
    return sortDir==='asc'?x-y:y-x;
  });
  const money = v => (v==null||v===0) ? '—' : ('$'+v.toFixed(2));
  let h = '';
  sorted.forEach(t=>{
    const balFmt = t.balance==null ? '—' : ('$'+t.balance.toFixed(2));
    const balCls = t.state==='below' ? 'bal-warn' : t.balance==null ? '' : 'bal-ok';
    const badge = {ok:'ops-badge-green',below:'ops-badge-red',unknown:'ops-badge-gray'}[t.state] || 'ops-badge-gray';
    const badgeTxt = {ok:'正常',below:'⚠ 低于阈值',unknown:'未知'}[t.state] || t.state;
    const checkedFmt = t.last_checked ? relTime(t.last_checked) : '—';
    h += `<tr style="${t.enabled?'':'opacity:.55;'}">
      <td><div class="site-name">${t.star_marked?'★ ':''}${esc(t.name)}</div><div class="site-url">${esc(t.base_url_masked||'')}</div></td>
      <td><span class="${balCls}">${balFmt}</span></td>
      <td>$${t.threshold.toFixed(2)}</td>
      <td>${money(t.today_consumed)}</td>
      <td>${money(t.last7_consumed)}</td>
      <td>${money(t.month_consumed)}</td>
      <td>${money(t.total_consumed)}</td>
      <td class="ops-table-count">${checkedFmt}</td>
      <td><span class="ops-badge ${badge}">${badgeTxt}</span></td>
      <td style="text-align:right" onclick="event.stopPropagation()">
        <button class="ops-btn ops-btn-sm" onclick="openCfg(${t.id})">配置</button>
      </td></tr>`;
  });
  if(!h) h = `<tr><td colspan="10"><div class="ops-empty">暂无被监控站点，先去「上游站点」添加</div></td></tr>`;
  $('#tbody').innerHTML = h;
}
```

- [ ] **Step 4: 删除死代码**

删除 `sparkHTML`（148-157 行）、`detailRow`（167-199 行）、`toggle`（201 行）三个函数，及 `let ... expanded = null` 声明（90 行里的 `, expanded = null`）。`relTime` 保留（行内 checkedFmt 仍用）。

- [ ] **Step 5: 更新页头说明文案**

改 page-sub（37 行）去掉「点击行展开消耗趋势」，改为：

```html
      <div class="ops-page-sub">5 分钟采集一次余额与消耗 · 低于阈值钉钉通知 · 联系人/开票见「配置」 · 站点信息见「上游站点」页</div>
```

- [ ] **Step 6: 构建校验 + 手工核对**

Run: `cd ops-site && go build ./...`
Expected: 编译通过。
手工核对：监控页显示四列消耗且可排序；无小柱图、行不可展开；标星站点置顶且名前带 ★；配置模态仍可开。

- [ ] **Step 7: 提交**

```bash
git add ops-site/internal/feature/datasource/ui/monitor.html
git commit -m "feat(ops-site/datasource): 余额监控页改四列真实消耗并移除趋势图"
```

---

### Task 10: 全量验证与三库迁移确认

**Files:**
- 无新增；跨模块回归。

**Interfaces:**
- Consumes: Task 1-9 全部产物。
- Produces: 通过的构建 + 测试 + PG 迁移实测记录。

- [ ] **Step 1: 全包编译**

Run: `cd ops-site && go build ./...`
Expected: 无编译错误。

- [ ] **Step 2: 全量单测**

Run: `cd ops-site && go test ./internal/feature/datasource/... ./internal/shell/datasourcestore/... -v`
Expected: 全部 PASS。

- [ ] **Step 3: go vet**

Run: `cd ops-site && go vet ./internal/feature/datasource/... ./internal/shell/datasourcestore/...`
Expected: 无告警。

- [ ] **Step 4: PostgreSQL 迁移实测**

本机 docker PG 环境（见 CLAUDE.md dev-specs：`docker ps` 找容器执行 SQL）。确认新 DDL 在 PG 可执行：
- 将 `Migrations()` 的四条新 DDL 逐条在 PG 容器内 psql 执行一次，确认无语法错误（`ALTER TABLE ADD COLUMN ... DEFAULT` / `CREATE TABLE IF NOT EXISTS` / `ON CONFLICT` 均 PG 兼容）。
- 若 ops-site 有 PG 集成测试入口则跑之；否则以手工 psql 验证为准并记录到提交说明。

Expected: 四条 DDL 在 PG 均成功；`star_marked`/`site_type` 列与两表存在。

- [ ] **Step 5: 联调冒烟（本地 dev 栈）**

按 MEMORY.md dev-stack-compose 起本地栈（主站 :3000 + PG + Redis + ops-site）。
- 上游站点页：新增一个 new-api 类型、开标星的站点（填真实只读 SK + user_id）。
- 等一个采集周期或触发即时采集后，余额监控页应显示今日/近7日/本月/总消耗四列非空（若上游该 SK 有消耗数据）。
- 验证 SK 权限假设：若消耗列全为 —，用 `curl -H "Authorization: <sk>" -H "New-Api-User: <uid>" <baseurl>/api/data/self?start_timestamp=<t>&end_timestamp=<now>` 确认上游放行。若上游拒绝，记录为风险回报给设计方（可能需换 SK 权限）。

Expected: 四列消耗字段有值；标星站点置顶。

- [ ] **Step 6: 最终提交（如有联调修正）**

```bash
git add -A
git commit -m "test(ops-site/datasource): 消耗接入全量验证与三库迁移确认"
```

## Self-Review 记录

- **Spec 覆盖**：两字段(Task 1/3/7/8/9)、方案B两表(Task 1/2)、ConsumeJob 采集+35天清理(Task 5/6)、四消耗字段(Task 4/7/9)、移除趋势与展开行(Task 9)、标星置顶(Task 8/9)、非 new-api 跳过(Task 5)、类型归一(Task 3)、三库迁移(Task 1/10) — 全部有对应任务。
- **类型一致性**：`DailyConsumeRow`(store) 贯穿 Task 2/7；`DayConsume`(query) 贯穿 Task 4/5；`consumeDailyFunc`/`consumeTotalFunc` 定义于 Task 4、注入于 Task 5/6；`normalizeSiteType` 定义于 Task 3、复用于 Store 与 Task 5 的 `SiteType=="new-api"` 判定一致；`sumConsumeWindows` 定义与调用同在 Task 7。
- **保留窗口一致**：`consumeRetentionDays=35` 定义在 Task 5 Step 3/Task 6 Step 1（同 consume_job.go），Task 1 建表不含 TTL 由 job 清理。
- **行为不锁实现校验**：SQL/结构体是接口契约(✅ 写死)；采集频率、故障隔离等以行为描述 + 测试锁定。
- **占位扫描**：无 TBD/TODO/"类似上文"；每个改码步骤附完整代码或精确锚点。

## Global Notes

- `git log` 显示核心作者为项目维护者；当前 git user 为 `chb`。本计划不含 PR 创建步骤；若后续提 PR，按 AGENTS.md Rule 8 在 PR body 标注 AI 辅助，并用仓库 PR 模板。origin 若为 cnb.cool 走 `git-cnb-pr`。
- 不改动受保护标识 `new-api` / `QuantumNous`。

