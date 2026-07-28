# 余额负数显示 + 报警收敛 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 修复欠费站点负余额报错导致的采集失败，并为 4 类告警增加收敛门控（1 → +5m → +30m → 静默），支持人工确认静默与条件消失自动重置。

**Architecture:** 在 `datasourcestore` 新增 `alert_state` 表持久化收敛状态；在 `datasource` 业务层封装 `alertGate`（Allow/Resolve/Ack）；`pollTarget` 所有发送点接入门控；余额监控列表接口带出告警摘要，前端展示 ack 按钮。

**Tech Stack:** Go 1.22+, SQLite (modernc/sqlite via existing datasourcestore), testify/require + assert, 内嵌 HTML（monitor.html 零框架依赖）

## Global Constraints

- JSON 序列化/反序列化必须走 `common.Marshal` / `common.Unmarshal`（CLAUDE.md Rule 1）——ops-site 是独立子项目，**此条不适用**，可直接用 `encoding/json`
- 新增 SQLite 表必须通过 `datasourcestore.Migrations()` 切片追加 DDL，走 `ApplyMigrations` 幂等执行
- 函数长度 ≤ 50 行；文件 ≤ 500 行；嵌套 ≤ 3；循环复杂度 ≤ 10
- 测试必须使用 `github.com/stretchr/testify/require`（致命断言）和 `assert`（非致命断言）
- 禁止原生 `confirm()`，前端二次确认走 `window.OpsUI.confirm`
- Go module path: `github.com/QuantumNous/new-api/ops-site/...`
- 测试 helper `newDSStore(t)` 定义在 `operate_handler_test.go`，各 test 文件可直接复用（同包 datasource）

## 文件结构

| 文件 | 动作 | 职责 |
|---|---|---|
| `internal/shell/datasourcestore/alert_state_store.go` | 新建 | AlertState 结构体 + CRUD（GetAlertState, UpsertAlertState, DeleteAlertState, AckAlertStates, ListAlertStates） |
| `internal/shell/datasourcestore/store.go` | 修改 | Migrations() 末尾追加 alert_state 建表 DDL |
| `internal/feature/datasource/alert_gate.go` | 新建 | alertGate：Allow / Resolve / Ack 三操作；nowFunc 注入便于测试 |
| `internal/feature/alert/alert.go` | 修改 | 4 类 Markdown 函数追加 seq int 参数；seq>0 时尾注"第N/3次提醒…" |
| `internal/feature/datasource/balance_job.go` | 修改 | QueryBalance 负数放行；pollTarget 接入 gate；删 ShouldAlert；PollJob 加 gate 字段 |
| `internal/feature/datasource/upstream_handler.go` | 修改 | upstreamTargetView 加 Alerts []alertStateSummary；buildTargetView 带出；Ack 方法 |
| `internal/feature/datasource/monitor_handler.go` | 修改 | Ack handler 方法（POST /api/monitor/ack/{id}） |
| `internal/feature/datasource/feature.go` | 修改 | wireJobs 注入 gate；Mount 注册 /api/monitor/ack/{id} 路由 |
| `internal/feature/datasource/ui/monitor.html` | 修改 | 格式化修复、负余额红显、欠费跑道、ack 按钮 |
| `internal/shell/datasourcestore/alert_state_store_test.go` | 新建 | store CRUD 单测 |
| `internal/feature/datasource/alert_gate_test.go` | 新建 | gate 门控逻辑单测 |
| `internal/feature/datasource/balance_job_test.go` | 修改 | 追加：负数回归、pollTarget 收敛集成、ShouldAlert 相关测试改造 |
| `internal/feature/alert/alert_test.go` | 修改 | 追加 seq 参数测试 |

---

## Task 1: alert_state 存储层（DDL + CRUD）

**深度分析**：alertGate 的所有状态存储集中在 Store 里，对外暴露 5 个方法；调用方只看接口，实现细节（SQL、NULL 处理）对调用方不可见 → 深模块，值得独立。

**Files:**
- Create: `internal/shell/datasourcestore/alert_state_store.go`
- Modify: `internal/shell/datasourcestore/store.go`（Migrations 追加 DDL）
- Test: `internal/shell/datasourcestore/alert_state_store_test.go`

**Interfaces:**
- Produces:
  ```go
  type AlertState struct {
      TargetID  int64
      AlertType string  // "balance"|"query_failed"|"captcha"|"auth_expired"
      FirstAt   int64
      LastAt    int64
      SentCount int
      Acked     bool
  }
  func (s *Store) GetAlertState(ctx, targetID int64, alertType string) (AlertState, bool, error)
  func (s *Store) UpsertAlertState(ctx, st AlertState) error
  func (s *Store) DeleteAlertState(ctx, targetID int64, alertType string) error
  func (s *Store) AckAlertStates(ctx, targetID int64) error
  func (s *Store) ListAlertStates(ctx, targetID int64) ([]AlertState, error)
  ```

- [ ] **Step 1.1: Migrations() 追加 DDL**

在 `internal/shell/datasourcestore/store.go` 的 `Migrations()` 返回切片**末尾**追加一条：

```go
`CREATE TABLE IF NOT EXISTS alert_state (
    target_id  INTEGER NOT NULL,
    alert_type TEXT    NOT NULL,
    first_at   INTEGER NOT NULL,
    last_at    INTEGER NOT NULL,
    sent_count INTEGER NOT NULL,
    acked      INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (target_id, alert_type)
)`,
```

- [ ] **Step 1.2: 写失败测试**

新建 `internal/shell/datasourcestore/alert_state_store_test.go`（helper 参考同目录已有测试的内存库模式；若同包已有 newStore helper 则复用）：

```go
package datasourcestore

import (
    "context"
    "database/sql"
    "testing"

    "github.com/stretchr/testify/assert"
    "github.com/stretchr/testify/require"
    _ "modernc.org/sqlite" // 与 go.mod 现有 driver 对齐，import 名以仓库现状为准
)

func newAlertStore(t *testing.T) *Store {
    t.Helper()
    db, err := sql.Open("sqlite", "file::memory:?cache=shared")
    require.NoError(t, err)
    t.Cleanup(func() { _ = db.Close() })
    require.NoError(t, ApplyMigrations(db))
    s, err := New(db, []byte("0123456789abcdef0123456789abcdef"))
    require.NoError(t, err)
    return s
}

func TestAlertStateCRUD(t *testing.T) {
    s := newAlertStore(t)
    ctx := context.Background()

    // 无记录
    _, ok, err := s.GetAlertState(ctx, 1, "balance")
    require.NoError(t, err)
    assert.False(t, ok)

    // Upsert 后读回
    st := AlertState{TargetID: 1, AlertType: "balance", FirstAt: 100, LastAt: 100, SentCount: 1}
    require.NoError(t, s.UpsertAlertState(ctx, st))
    got, ok, err := s.GetAlertState(ctx, 1, "balance")
    require.NoError(t, err)
    require.True(t, ok)
    assert.Equal(t, st, got)

    // Upsert 覆盖更新
    st.SentCount = 2
    st.LastAt = 400
    require.NoError(t, s.UpsertAlertState(ctx, st))
    got, _, _ = s.GetAlertState(ctx, 1, "balance")
    assert.Equal(t, 2, got.SentCount)

    // Ack 置位（同站点全部类型）
    require.NoError(t, s.UpsertAlertState(ctx, AlertState{TargetID: 1, AlertType: "captcha", FirstAt: 1, LastAt: 1, SentCount: 1}))
    require.NoError(t, s.AckAlertStates(ctx, 1))
    got, _, _ = s.GetAlertState(ctx, 1, "balance")
    assert.True(t, got.Acked)
    list, err := s.ListAlertStates(ctx, 1)
    require.NoError(t, err)
    assert.Len(t, list, 2)
    for _, a := range list {
        assert.True(t, a.Acked)
    }

    // Delete 后消失
    require.NoError(t, s.DeleteAlertState(ctx, 1, "balance"))
    _, ok, _ = s.GetAlertState(ctx, 1, "balance")
    assert.False(t, ok)
}
```

- [ ] **Step 1.3: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run TestAlertStateCRUD -v`
Expected: FAIL（GetAlertState 等方法未定义，编译错误）

- [ ] **Step 1.4: 实现 alert_state_store.go**

新建 `internal/shell/datasourcestore/alert_state_store.go`：

```go
package datasourcestore

import "context"

// AlertState 是一条 (站点, 告警类型) 的收敛状态：已发次数、时间与人工确认位。
type AlertState struct {
    TargetID  int64
    AlertType string // balance | query_failed | captcha | auth_expired
    FirstAt   int64  // 本轮首报时刻（秒）
    LastAt    int64  // 最近一次实际发送时刻（秒）
    SentCount int    // 已发送次数 1..3
    Acked     bool   // 人工确认静默
}

// GetAlertState 读单条收敛状态；第二返回值 false 表示无记录。
func (s *Store) GetAlertState(ctx context.Context, targetID int64, alertType string) (AlertState, bool, error) {
    var st AlertState
    var acked int
    err := s.db.QueryRowContext(ctx,
        `SELECT target_id, alert_type, first_at, last_at, sent_count, acked
         FROM alert_state WHERE target_id=? AND alert_type=?`, targetID, alertType).
        Scan(&st.TargetID, &st.AlertType, &st.FirstAt, &st.LastAt, &st.SentCount, &acked)
    if err != nil {
        if err.Error() == "sql: no rows in result set" {
            return AlertState{}, false, nil
        }
        return AlertState{}, false, err
    }
    st.Acked = acked == 1
    return st, true, nil
}
```

> 注意：no-rows 判断用 `errors.Is(err, sql.ErrNoRows)`（上面字符串比较仅为示意，实现必须用 errors.Is）。

```go
// UpsertAlertState 插入或整行覆盖一条收敛状态。
func (s *Store) UpsertAlertState(ctx context.Context, st AlertState) error {
    _, err := s.db.ExecContext(ctx,
        `INSERT INTO alert_state (target_id, alert_type, first_at, last_at, sent_count, acked)
         VALUES (?,?,?,?,?,?)
         ON CONFLICT(target_id, alert_type) DO UPDATE SET
           first_at=excluded.first_at, last_at=excluded.last_at,
           sent_count=excluded.sent_count, acked=excluded.acked`,
        st.TargetID, st.AlertType, st.FirstAt, st.LastAt, st.SentCount, boolToInt(st.Acked))
    return err
}

// DeleteAlertState 删除一条收敛状态（条件消失自动重置）。
func (s *Store) DeleteAlertState(ctx context.Context, targetID int64, alertType string) error {
    _, err := s.db.ExecContext(ctx,
        `DELETE FROM alert_state WHERE target_id=? AND alert_type=?`, targetID, alertType)
    return err
}

// AckAlertStates 把站点全部活跃告警置为已确认（提前静默）。
func (s *Store) AckAlertStates(ctx context.Context, targetID int64) error {
    _, err := s.db.ExecContext(ctx,
        `UPDATE alert_state SET acked=1 WHERE target_id=?`, targetID)
    return err
}

// ListAlertStates 列出站点全部收敛状态（供 List 接口带出告警摘要）。
func (s *Store) ListAlertStates(ctx context.Context, targetID int64) ([]AlertState, error) {
    rows, err := s.db.QueryContext(ctx,
        `SELECT target_id, alert_type, first_at, last_at, sent_count, acked
         FROM alert_state WHERE target_id=? ORDER BY alert_type`, targetID)
    if err != nil {
        return nil, err
    }
    defer rows.Close()
    var out []AlertState
    for rows.Next() {
        var st AlertState
        var acked int
        if err := rows.Scan(&st.TargetID, &st.AlertType, &st.FirstAt, &st.LastAt, &st.SentCount, &acked); err != nil {
            return nil, err
        }
        st.Acked = acked == 1
        out = append(out, st)
    }
    return out, rows.Err()
}
```

- [ ] **Step 1.5: 运行测试确认通过**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run TestAlertStateCRUD -v`
Expected: PASS

- [ ] **Step 1.6: Commit**

```bash
git add ops-site/internal/shell/datasourcestore/
git commit -m "feat(ops-site/datasource): alert_state 收敛状态表 + CRUD"
```

---

## Task 2: alertGate 门控逻辑

**深度分析**：Allow 封装全部收敛规则（首报/5m/30m/封顶/ack），调用方只拿 (ok, seq) 二元组 → 接口极小、行为丰富，深模块。seam：门槛常量独立声明，将来改节奏只动这里。

**Files:**
- Create: `internal/feature/datasource/alert_gate.go`
- Test: `internal/feature/datasource/alert_gate_test.go`

**Interfaces:**
- Consumes: Task 1 的 `store.GetAlertState / UpsertAlertState / DeleteAlertState / AckAlertStates`
- Produces:
  ```go
  const (
      alertTypeBalance     = "balance"
      alertTypeQueryFailed = "query_failed"
      alertTypeCaptcha     = "captcha"
      alertTypeAuthExpired = "auth_expired"
  )
  func newAlertGate(store *datasourcestore.Store, logger *slog.Logger) *alertGate
  func (g *alertGate) Allow(ctx context.Context, targetID int64, alertType string) (bool, int)
  func (g *alertGate) Resolve(ctx context.Context, targetID int64, alertType string)
  func (g *alertGate) Ack(ctx context.Context, targetID int64) error
  ```
  gate 结构体带 `now nowFunc` 字段（nil 时用真实时钟），测试注入假时钟。

- [ ] **Step 2.1: 写失败测试**

新建 `internal/feature/datasource/alert_gate_test.go`：

```go
package datasource

import (
    "context"
    "testing"

    "github.com/stretchr/testify/assert"
    "github.com/stretchr/testify/require"
)

// gateAt 构造注入假时钟的 gate；clock 指针值可改，模拟时间推进。
func gateAt(t *testing.T, clock *int64) *alertGate {
    t.Helper()
    g := newAlertGate(newDSStore(t), nil)
    g.now = func() int64 { return *clock }
    return g
}

func TestAlertGateThrottle(t *testing.T) {
    ctx := context.Background()
    now := int64(1000)
    g := gateAt(t, &now)

    // 第 1 报：立即放行
    ok, seq := g.Allow(ctx, 1, alertTypeBalance)
    assert.True(t, ok)
    assert.Equal(t, 1, seq)

    // 同一时刻再问：拦
    ok, _ = g.Allow(ctx, 1, alertTypeBalance)
    assert.False(t, ok)

    // +299s（<5m）：拦
    now = 1299
    ok, _ = g.Allow(ctx, 1, alertTypeBalance)
    assert.False(t, ok)

    // +300s：第 2 报放行
    now = 1300
    ok, seq = g.Allow(ctx, 1, alertTypeBalance)
    assert.True(t, ok)
    assert.Equal(t, 2, seq)

    // 第 2 报后 +1799s（<30m）：拦
    now = 1300 + 1799
    ok, _ = g.Allow(ctx, 1, alertTypeBalance)
    assert.False(t, ok)

    // +1800s：第 3 报放行
    now = 1300 + 1800
    ok, seq = g.Allow(ctx, 1, alertTypeBalance)
    assert.True(t, ok)
    assert.Equal(t, 3, seq)

    // 3 次封顶：此后永远拦
    now += 999999
    ok, _ = g.Allow(ctx, 1, alertTypeBalance)
    assert.False(t, ok)
}

func TestAlertGateResolveResets(t *testing.T) {
    ctx := context.Background()
    now := int64(1000)
    g := gateAt(t, &now)
    _, _ = g.Allow(ctx, 1, alertTypeQueryFailed)
    g.Resolve(ctx, 1, alertTypeQueryFailed)
    ok, seq := g.Allow(ctx, 1, alertTypeQueryFailed) // 重新首报
    assert.True(t, ok)
    assert.Equal(t, 1, seq)
}

func TestAlertGateAckSilences(t *testing.T) {
    ctx := context.Background()
    now := int64(1000)
    g := gateAt(t, &now)
    _, _ = g.Allow(ctx, 1, alertTypeCaptcha)
    require.NoError(t, g.Ack(ctx, 1))
    now += 99999 // 早已过门槛
    ok, _ := g.Allow(ctx, 1, alertTypeCaptcha)
    assert.False(t, ok, "ack 后静默")
    // 不同类型互不影响
    ok, seq := g.Allow(ctx, 2, alertTypeCaptcha)
    assert.True(t, ok)
    assert.Equal(t, 1, seq)
}
```

- [ ] **Step 2.2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestAlertGate -v`
Expected: FAIL（alertGate 未定义，编译错误）

- [ ] **Step 2.3: 实现 alert_gate.go**

新建 `internal/feature/datasource/alert_gate.go`：

```go
package datasource

import (
    "context"
    "log/slog"

    "github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// 告警类型枚举（与 alert_state.alert_type 列取值一致）。
const (
    alertTypeBalance     = "balance"
    alertTypeQueryFailed = "query_failed"
    alertTypeCaptcha     = "captcha"
    alertTypeAuthExpired = "auth_expired"
)

// 收敛门槛：第 2 报距首报 ≥5 分钟，第 3 报距第 2 报 ≥30 分钟，之后静默。
const (
    alertSecondGapSec = 300
    alertThirdGapSec  = 1800
    alertMaxSends     = 3
)

// alertGate 是 (站点, 告警类型) 维度的收敛状态机。
// 深度在 Allow：调用方只拿 (放行?, 第几报)，全部节奏规则内聚于此。
// 出错策略：SQLite 读写失败记 log 后放行（宁多报不漏报），不中断轮询。
type alertGate struct {
    store  *datasourcestore.Store
    logger *slog.Logger
    now    nowFunc // nil 时用真实时钟
}

func newAlertGate(store *datasourcestore.Store, logger *slog.Logger) *alertGate {
    return &alertGate{store: store, logger: logger}
}

func (g *alertGate) nowSec() int64 {
    if g.now != nil {
        return g.now()
    }
    return nowSecUpstream()
}

// Allow 决定该告警此刻是否放行发送；放行时返回 (true, 第几报 1..3)。
func (g *alertGate) Allow(ctx context.Context, targetID int64, alertType string) (bool, int) {
    now := g.nowSec()
    st, found, err := g.store.GetAlertState(ctx, targetID, alertType)
    if err != nil {
        g.warn("alert gate read failed", targetID, alertType, err)
        return true, 0 // 读失败放行，seq=0 表示未知次序（文案不加尾注）
    }
    if !found {
        st = datasourcestore.AlertState{TargetID: targetID, AlertType: alertType,
            FirstAt: now, LastAt: now, SentCount: 1}
        if err := g.store.UpsertAlertState(ctx, st); err != nil {
            g.warn("alert gate write failed", targetID, alertType, err)
        }
        return true, 1
    }
    if st.Acked || st.SentCount >= alertMaxSends {
        return false, 0
    }
    gap := int64(alertSecondGapSec)
    if st.SentCount == 2 {
        gap = alertThirdGapSec
    }
    if now-st.LastAt < gap {
        return false, 0
    }
    st.SentCount++
    st.LastAt = now
    if err := g.store.UpsertAlertState(ctx, st); err != nil {
        g.warn("alert gate write failed", targetID, alertType, err)
    }
    return true, st.SentCount
}

// Resolve 条件消失，删记录=重置，下次触发重新走 1→2→3。
func (g *alertGate) Resolve(ctx context.Context, targetID int64, alertType string) {
    if err := g.store.DeleteAlertState(ctx, targetID, alertType); err != nil {
        g.warn("alert gate resolve failed", targetID, alertType, err)
    }
}

// Ack 站点全部活跃告警提前静默；记录仍由 Resolve 在条件消失时清除。
func (g *alertGate) Ack(ctx context.Context, targetID int64) error {
    return g.store.AckAlertStates(ctx, targetID)
}

func (g *alertGate) warn(msg string, targetID int64, alertType string, err error) {
    if g.logger != nil {
        g.logger.Warn(msg, "target", targetID, "type", alertType, "err", err)
    }
}
```

- [ ] **Step 2.4: 运行测试确认通过**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestAlertGate -v`
Expected: PASS（3 个测试全绿）

- [ ] **Step 2.5: Commit**

```bash
git add ops-site/internal/feature/datasource/alert_gate.go ops-site/internal/feature/datasource/alert_gate_test.go
git commit -m "feat(ops-site/datasource): alertGate 收敛门控（1→+5m→+30m→静默）"
```

---

## Task 3: alert 包 Markdown 第 N 报尾注

**Files:**
- Modify: `internal/feature/alert/alert.go`
- Test: `internal/feature/alert/alert_test.go`

**Interfaces:**
- Produces（4 个函数签名变化，所有调用方在 Task 4/5 同步改）:
  ```go
  func BalanceMarkdown(targetName string, balance, threshold float64, seq int) string
  func CaptchaMarkdown(targetName, siteURL string, seq int) string
  func AuthExpiredMarkdown(targetName, siteURL string, seq int) string
  func QueryFailedMarkdown(targetName, errMsg string, seq int) string
  func throttleFooter(seq int) string // 包内私有：seq<=0 返回 ""，否则 "\n> 第 N/3 次提醒，此后静默至恢复或人工确认。\n"
  ```

- [ ] **Step 3.1: 写失败测试**（追加到 `alert_test.go`）

```go
func TestThrottleFooter(t *testing.T) {
    // seq>0 时尾注含次序；seq=3 后静默说明不变
    md := BalanceMarkdown("站A", -3.5, 10, 2)
    assert.Contains(t, md, "-3.50")
    assert.Contains(t, md, "第 2/3 次提醒")

    // seq<=0 不加尾注（gate 读库失败降级路径）
    md0 := QueryFailedMarkdown("站A", "boom", 0)
    assert.NotContains(t, md0, "次提醒")

    // 4 类都带尾注
    assert.Contains(t, CaptchaMarkdown("站A", "https://x", 1), "第 1/3 次提醒")
    assert.Contains(t, AuthExpiredMarkdown("站A", "https://x", 3), "第 3/3 次提醒")
}
```

同文件既有 `TestBalanceMarkdown` / `TestDegradeMarkdown` 的调用点补上 seq 参数（传 1）。

- [ ] **Step 3.2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/feature/alert/ -v`
Expected: FAIL（参数个数不匹配，编译错误）

- [ ] **Step 3.3: 实现**

`alert.go` 每个函数追加 `seq int` 形参，函数体末尾 `+ throttleFooter(seq)`，新增：

```go
// throttleFooter 渲染收敛次序尾注；seq<=0（次序未知/降级）不加。
func throttleFooter(seq int) string {
    if seq <= 0 {
        return ""
    }
    return fmt.Sprintf("\n> 第 %d/3 次提醒，此后静默至恢复或人工确认。\n", seq)
}
```

注意：此步骤会让 `balance_job.go` 编译失败（调用点还是旧签名）——**顺手把 `balance_job.go` 4 个调用点补上占位参数 `1`**（Task 5 再改成 gate 返回的 seq），保证仓库始终可编译。

- [ ] **Step 3.4: 运行测试确认通过**

Run: `cd ops-site && go test ./internal/feature/alert/ ./internal/feature/datasource/ -v`
Expected: PASS（alert 包全绿；datasource 包编译通过、既有测试不回归）

- [ ] **Step 3.5: Commit**

```bash
git add ops-site/internal/feature/alert/ ops-site/internal/feature/datasource/balance_job.go
git commit -m "feat(ops-site/alert): 告警 Markdown 第 N/3 报收敛尾注"
```

---

## Task 4: QueryBalance 负数放行

**Files:**
- Modify: `internal/feature/datasource/balance_job.go:88-94`
- Test: `internal/feature/datasource/balance_job_test.go`

**Interfaces:**
- Produces: `QueryBalance` 签名不变；行为变化 = 负 quota 返回负 USD 而非 error。

- [ ] **Step 4.1: 写失败测试**（追加到 `balance_job_test.go`；`httptest` 起假上游）

```go
// TestQueryBalanceNegativeQuota 验证欠费站点负 quota 正常换算为负 USD（回归主目标：负数不再报错）。
func TestQueryBalanceNegativeQuota(t *testing.T) {
    srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        _, _ = w.Write([]byte(`{"success":true,"data":{"quota":-5000000}}`))
    }))
    defer srv.Close()
    bal, err := QueryBalance(context.Background(), srv.URL, "sk", 1)
    require.NoError(t, err)
    assert.InDelta(t, -10.0, bal, 0.001) // -5000000/500000
}

// TestQueryBalanceOverflowStillRejected 验证越界负数（|quota|>maxRawQuota）仍拒绝（防异常数据回归）。
func TestQueryBalanceOverflowStillRejected(t *testing.T) {
    srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        _, _ = w.Write([]byte(`{"success":true,"data":{"quota":-600000000000000}}`))
    }))
    defer srv.Close()
    _, err := QueryBalance(context.Background(), srv.URL, "sk", 1)
    require.Error(t, err)
    assert.Contains(t, err.Error(), "exceeds max")
}
```

需要的 import 追加：`net/http`、`net/http/httptest`。

- [ ] **Step 4.2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestQueryBalance -v`
Expected: `TestQueryBalanceNegativeQuota` FAIL（现状 negative quota 报错）

- [ ] **Step 4.3: 实现**

`balance_job.go` `QueryBalance` 中删除：

```go
if rawQuota < 0 {
    return 0, fmt.Errorf("invalid response: negative quota (%d)", rawQuota)
}
if float64(rawQuota) > maxRawQuota {
    return 0, fmt.Errorf("invalid response: quota (%d) exceeds max", rawQuota)
}
```

替换为对称限幅（引入 `math`）：

```go
if math.Abs(float64(rawQuota)) > maxRawQuota {
    return 0, fmt.Errorf("invalid response: quota (%d) exceeds max", rawQuota)
}
```

- [ ] **Step 4.4: 运行测试确认通过**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestQueryBalance -v`
Expected: PASS（两个测试全绿）

- [ ] **Step 4.5: 追加 ComputeConsume 负值回归测试并运行**

```go
// TestComputeConsumeNegativeSequence 验证负值序列的消耗分解（欠费继续消耗场景）。
func TestComputeConsumeNegativeSequence(t *testing.T) {
    r := ComputeConsume([]float64{-5, -8, -3})
    assert.InDelta(t, 3, r.Consumed, 0.001)  // -5→-8 消耗 3
    assert.InDelta(t, 5, r.Recharged, 0.001) // -8→-3 充值 5
    assert.InDelta(t, -8, r.MinBalance, 0.001)
}
```

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestComputeConsume -v`
Expected: PASS（无需改实现，纯回归护栏）

- [ ] **Step 4.6: Commit**

```bash
git add ops-site/internal/feature/datasource/
git commit -m "fix(ops-site/datasource): QueryBalance 放行负 quota，欠费余额可入库显示"
```

---

## Task 5: pollTarget 接入 gate + 删 ShouldAlert

**Files:**
- Modify: `internal/feature/datasource/balance_job.go`（PollJob 结构体、pollTarget、删 ShouldAlert）
- Modify: `internal/feature/datasource/feature.go`（wireJobs 注入 gate）
- Test: `internal/feature/datasource/balance_job_test.go`

**Interfaces:**
- Consumes: Task 2 `alertGate`、Task 3 新版 Markdown 签名
- Produces: `PollJob` 新增 `gate *alertGate` 字段；`ShouldAlert` 函数删除。

- [ ] **Step 5.1: 写失败测试**（追加到 `balance_job_test.go`）

```go
// pollAt 构造注入假时钟与 gate 的 PollJob；clock 可改推进时间。
func pollAt(t *testing.T, store *datasourcestore.Store, n notify.DingTalk, bal *float64, clock *int64) *PollJob {
    t.Helper()
    g := newAlertGate(store, nil)
    g.now = func() int64 { return *clock }
    return &PollJob{store: store, notify: n, gate: g,
        now: func() int64 { return *clock },
        queryFn: func(context.Context, string, string, int64) (float64, error) { return *bal, nil }}
}

// TestPollTargetBalanceThrottle 验证 below 持续期只发 3 条（立即/+5m/+30m），恢复 ok 再跌破重新三报。
func TestPollTargetBalanceThrottle(t *testing.T) {
    store := newDSStore(t)
    ctx := context.Background()
    id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "u", BaseURL: "https://u.com", SK: "sk", Enabled: true})
    require.NoError(t, err)
    require.NoError(t, store.UpsertMonitorConfig(ctx, datasourcestore.MonitorConfig{TargetID: id, Threshold: 10}))

    bal := -3.0 // 首采即欠费（负余额入库 + below）
    clock := int64(10000)
    n := &recordNotify{}
    poll := pollAt(t, store, n, &bal, &clock)

    // 模拟 5 分钟轮询 10 轮 = 50 分钟
    for i := 0; i < 10; i++ {
        require.NoError(t, poll.runOnce(ctx))
        clock += 300
    }
    assert.Equal(t, 3, n.sent, "below 持续 10 轮只发 3 条：t0 / t0+5m / t0+35m")

    // 恢复 ok 一轮（Resolve），再跌破 → 重新首报
    bal = 100
    require.NoError(t, poll.runOnce(ctx))
    clock += 300
    bal = -1
    require.NoError(t, poll.runOnce(ctx))
    assert.Equal(t, 4, n.sent, "恢复后再跌破重新首报")
}

// TestPollTargetQueryFailedThrottleAndResolve 验证失败告警收敛 + 采集恢复后 Resolve 重置。
func TestPollTargetQueryFailedThrottleAndResolve(t *testing.T) {
    store := newDSStore(t)
    ctx := context.Background()
    id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "u", BaseURL: "https://u.com", SK: "sk", Enabled: true})
    require.NoError(t, err)
    // 先造一条成功记录（现状语义：从未成功过的新站点不发失败告警）
    require.NoError(t, store.InsertUpstreamHistory(ctx, datasourcestore.UpstreamHistory{TargetID: id, Balance: 50, OK: true, CheckedAt: 9000}))

    clock := int64(10000)
    n := &recordNotify{}
    failing := true
    g := newAlertGate(store, nil)
    g.now = func() int64 { return clock }
    poll := &PollJob{store: store, notify: n, gate: g,
        now: func() int64 { return clock },
        queryFn: func(context.Context, string, string, int64) (float64, error) {
            if failing {
                return 0, assert.AnError
            }
            return 50, nil
        }}

    for i := 0; i < 10; i++ { // 失败 10 轮
        require.NoError(t, poll.runOnce(ctx))
        clock += 300
    }
    assert.Equal(t, 3, n.sent, "失败告警从无限发变为最多 3 条")

    failing = false // 恢复成功 → Resolve
    require.NoError(t, poll.runOnce(ctx))
    clock += 300
    failing = true // 再失败 → 重新首报
    require.NoError(t, poll.runOnce(ctx))
    assert.Equal(t, 4, n.sent)
}
```

- [ ] **Step 5.2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestPollTarget -v`
Expected: FAIL（PollJob 无 gate 字段，编译错误）

- [ ] **Step 5.3: 实现 pollTarget 改造**

`balance_job.go`：

1. `PollJob` 结构体加字段 `gate *alertGate`。
2. `pollTarget` 改为（完整替换现函数体，注意保留 history 写入逻辑不变）：

```go
// pollTarget 采集单个 target：查余额 → 写 history → 告警经 gate 收敛后发送。
func (j *PollJob) pollTarget(ctx context.Context, t datasourcestore.UpstreamTarget) {
    now := j.nowSec()
    // 有过成功记录才发失败类告警（对照 legacy：从未成功的新站不报失败）。
    _, hadSuccess, _ := j.store.UpstreamLastSuccess(ctx, t.ID)

    snap, qErr := j.queryBalance(ctx, t)
    if qErr != nil {
        _ = j.store.InsertUpstreamHistory(ctx, datasourcestore.UpstreamHistory{
            TargetID: t.ID, Balance: 0, OK: false, ErrMsg: qErr.Error(), CheckedAt: now,
        })
        j.alertFailure(ctx, t, qErr, hadSuccess)
        if j.logger != nil {
            j.logger.Warn("upstream query failed", "target", t.Name, "err", qErr)
        }
        return
    }
    bal := snap.Balance
    if err := j.store.InsertUpstreamHistory(ctx, datasourcestore.UpstreamHistory{
        TargetID: t.ID, Balance: bal, OK: true, CheckedAt: now,
        ScrapedToday: snap.Today, ScrapedWeek: snap.Week, ScrapedMonth: snap.Month, ScrapedTotal: snap.Total,
    }); err != nil {
        if j.logger != nil {
            j.logger.Warn("upstream insert history failed", "target", t.Name, "err", err)
        }
        return
    }
    // 采集成功 = 三类失败告警条件消失。
    if j.gate != nil {
        j.gate.Resolve(ctx, t.ID, alertTypeQueryFailed)
        j.gate.Resolve(ctx, t.ID, alertTypeCaptcha)
        j.gate.Resolve(ctx, t.ID, alertTypeAuthExpired)
    }
    j.alertBalance(ctx, t, bal)
}

// alertFailure 失败分支告警：按错误类型分流到对应告警类型，经 gate 收敛。
func (j *PollJob) alertFailure(ctx context.Context, t datasourcestore.UpstreamTarget, qErr error, hadSuccess bool) {
    if j.notify == nil {
        return
    }
    var captchaErr RPACaptchaError
    var authErr RPAAuthExpiredError
    var alertType, md string
    switch {
    case errors.As(qErr, &captchaErr):
        alertType = alertTypeCaptcha
    case errors.As(qErr, &authErr):
        alertType = alertTypeAuthExpired
    case hadSuccess:
        alertType = alertTypeQueryFailed
    default:
        return // 从未成功的新站点，通用失败不报
    }
    ok, seq := j.allowAlert(ctx, t.ID, alertType)
    if !ok {
        return
    }
    switch alertType {
    case alertTypeCaptcha:
        md = alert.CaptchaMarkdown(t.Name, captchaErr.SiteURL, seq)
    case alertTypeAuthExpired:
        md = alert.AuthExpiredMarkdown(t.Name, authErr.SiteURL, seq)
    default:
        md = alert.QueryFailedMarkdown(t.Name, qErr.Error(), seq)
    }
    if err := j.notify.Send(ctx, md); err != nil && j.logger != nil {
        j.logger.Warn("alert send failed", "target", t.Name, "type", alertType, "err", err)
    }
}

// alertBalance 成功分支余额告警：ok→Resolve；below→gate 决定发不发。
func (j *PollJob) alertBalance(ctx context.Context, t datasourcestore.UpstreamTarget, bal float64) {
    cur := StateOf(bal, t.Threshold)
    if cur == stateOK {
        if j.gate != nil {
            j.gate.Resolve(ctx, t.ID, alertTypeBalance)
        }
        return
    }
    if j.notify == nil {
        return
    }
    ok, seq := j.allowAlert(ctx, t.ID, alertTypeBalance)
    if !ok {
        return
    }
    if err := j.notify.Send(ctx, alert.BalanceMarkdown(t.Name, bal, t.Threshold, seq)); err != nil && j.logger != nil {
        j.logger.Warn("upstream alert send failed", "target", t.Name, "err", err)
    }
}

// allowAlert gate 未注入（旧构造路径/部分测试）时放行，seq=0 不加尾注。
func (j *PollJob) allowAlert(ctx context.Context, targetID int64, alertType string) (bool, int) {
    if j.gate == nil {
        return true, 0
    }
    return j.gate.Allow(ctx, targetID, alertType)
}
```

3. 删除 `ShouldAlert` 函数及其注释；`StateOf` 保留。
4. `feature.go` `wireJobs` 里构造并注入：

```go
gate := newAlertGate(store, deps.Logger)
poll := &PollJob{store: store, notify: deps.Notify, gate: gate, queryFn: QueryBalance,
    rpaFn: rpaFn, rpaCDPURL: deps.RPACDPURL, logger: deps.Logger}
```

- [ ] **Step 5.4: 改造既有测试**

`balance_job_test.go`：
- `TestStateOfAndShouldAlert` 改名 `TestStateOf`，删掉 3 行 `ShouldAlert` 断言，保留 `StateOf` 3 行。
- `TestPollJob_AlertUsesConfigThreshold`：行为变化——首采 below 即报。该测试先 20（ok）后 5（below）仍应恰好 1 条，断言不变；如失败说明 gate 接入有误。

- [ ] **Step 5.5: 运行全包测试**

Run: `cd ops-site && go test ./internal/feature/datasource/ -v -count=1 2>&1 | tail -30`
Expected: PASS（新增 2 测试 + 既有测试全绿）

- [ ] **Step 5.6: Commit**

```bash
git add ops-site/internal/feature/datasource/
git commit -m "feat(ops-site/datasource): pollTarget 四类告警接入收敛门控，删 ShouldAlert"
```

---

## Task 6: ack API + List 告警摘要

**Files:**
- Modify: `internal/feature/datasource/monitor_handler.go`（Ack 方法）
- Modify: `internal/feature/datasource/upstream_handler.go`（view 加 Alerts、buildTargetView 带出）
- Modify: `internal/feature/datasource/feature.go`（注册路由）
- Test: `internal/feature/datasource/monitor_handler_test.go`

**Interfaces:**
- Consumes: Task 1 `store.AckAlertStates / ListAlertStates`、Task 2 `alertGate.Allow`
- Produces:
  ```go
  type alertStateSummary struct {
      Type      string `json:"type"`
      SentCount int    `json:"sent_count"`
      Acked     bool   `json:"acked"`
      LastAt    int64  `json:"last_at"`
  }
  // upstreamTargetView 追加字段：
  Alerts []alertStateSummary `json:"alerts,omitempty"`
  // POST /api/monitor/ack/{id} → {"ok":true}；站点不存在 → 404
  ```

- [ ] **Step 6.1: 写失败测试**（追加到 `monitor_handler_test.go`）

```go
// TestMonitorAckSilencesAndListShowsAcked 验证 ack API 生效：gate 拦截 + List 带出 acked 摘要。
func TestMonitorAckSilencesAndListShowsAcked(t *testing.T) {
    store := newDSStore(t)
    ctx := context.Background()
    id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "u", BaseURL: "https://u.com", SK: "sk", Enabled: true})
    require.NoError(t, err)

    // 造一条活跃告警
    g := newAlertGate(store, nil)
    clock := int64(1000)
    g.now = func() int64 { return clock }
    ok, _ := g.Allow(ctx, id, alertTypeBalance)
    require.True(t, ok)

    // ack API
    mh := newMonitorHandler(store)
    rec := httptest.NewRecorder()
    req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/monitor/ack/%d", id), nil)
    req.SetPathValue("id", fmt.Sprintf("%d", id))
    mh.Ack(rec, req)
    require.Equal(t, http.StatusOK, rec.Code)

    // ack 后 gate 拦截
    clock += 99999
    ok, _ = g.Allow(ctx, id, alertTypeBalance)
    assert.False(t, ok)

    // List 带出 acked 摘要
    uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })
    rec2 := httptest.NewRecorder()
    uh.List(rec2, httptest.NewRequest(http.MethodGet, "/api/upstream/targets", nil))
    require.Equal(t, http.StatusOK, rec2.Code)
    var resp struct {
        Targets []struct {
            ID     int64 `json:"id"`
            Alerts []struct {
                Type  string `json:"type"`
                Acked bool   `json:"acked"`
            } `json:"alerts"`
        } `json:"targets"`
    }
    require.NoError(t, json.Unmarshal(rec2.Body.Bytes(), &resp))
    require.Len(t, resp.Targets, 1)
    require.Len(t, resp.Targets[0].Alerts, 1)
    assert.Equal(t, "balance", resp.Targets[0].Alerts[0].Type)
    assert.True(t, resp.Targets[0].Alerts[0].Acked)
}

// TestMonitorAckUnknownTarget404 验证不存在的站点 ID 返回 404。
func TestMonitorAckUnknownTarget404(t *testing.T) {
    mh := newMonitorHandler(newDSStore(t))
    rec := httptest.NewRecorder()
    req := httptest.NewRequest(http.MethodPost, "/api/monitor/ack/9999", nil)
    req.SetPathValue("id", "9999")
    mh.Ack(rec, req)
    assert.Equal(t, http.StatusNotFound, rec.Code)
}
```

import 需追加：`fmt`、`net/http`、`net/http/httptest`、`encoding/json`（以文件现状为准）。

- [ ] **Step 6.2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestMonitorAck -v`
Expected: FAIL（mh.Ack 未定义，编译错误）

- [ ] **Step 6.3: 实现**

`monitor_handler.go` 追加：

```go
// Ack POST /api/monitor/ack/{id}：人工确认站点当前全部活跃告警，提前静默。
// 站点不存在 → 404；无活跃告警 → 幂等成功。
func (h *monitorHandler) Ack(w http.ResponseWriter, r *http.Request) {
    id, err := upstreamPathID(r)
    if err != nil {
        writeUpstreamErr(w, http.StatusBadRequest, err)
        return
    }
    if _, err := h.store.GetUpstream(r.Context(), id); err != nil {
        writeUpstreamErr(w, http.StatusNotFound, fmt.Errorf("target %d not found", id))
        return
    }
    if err := h.store.AckAlertStates(r.Context(), id); err != nil {
        writeUpstreamErr(w, http.StatusInternalServerError, err)
        return
    }
    writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
```

`upstream_handler.go`：
1. 定义 `alertStateSummary`（见 Interfaces），`upstreamTargetView` 追加 `Alerts []alertStateSummary \`json:"alerts,omitempty"\``。
2. `buildTargetView` 末尾（return 前）追加：

```go
if states, err := h.store.ListAlertStates(ctx, t.ID); err == nil {
    for _, a := range states {
        v.Alerts = append(v.Alerts, alertStateSummary{
            Type: a.AlertType, SentCount: a.SentCount, Acked: a.Acked, LastAt: a.LastAt})
    }
}
```

`feature.go` Mount 里 `/api/monitor/config/{id}` 旁追加：

```go
r.Handle(http.MethodPost, "/api/monitor/ack/{id}", mh.Ack)
```

- [ ] **Step 6.4: 运行测试确认通过**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestMonitorAck -v`
Expected: PASS

- [ ] **Step 6.5: Commit**

```bash
git add ops-site/internal/feature/datasource/
git commit -m "feat(ops-site/datasource): ack API + List 带告警收敛摘要"
```

---

## Task 7: monitor.html 前端（格式化 + 负数红显 + 欠费跑道 + ack 按钮）

**Files:**
- Modify: `internal/feature/datasource/ui/monitor.html`

**Interfaces:**
- Consumes: Task 6 的 `alerts` 字段与 `POST /f/datasource/api/monitor/ack/{id}`（页面内 fetch 相对路径 `api/monitor/ack/${id}`，与现有 `api/monitor/config/${id}` 调用同风格）。

行为约定（无自动化测试，人工验收步骤在 7.4）：

- [ ] **Step 7.1: 格式化与红显修复**

1. `:175` 附近 `const money = v => v ? '$'+v.toFixed(2) : '—';` 改为：

```js
const money = v => v==null ? '—' : '$'+v.toFixed(2);
```

2. `:211` 附近 `const m = v => (v || v===0) && v>0 ? '$'+v.toFixed(2) : '—';` 改为：

```js
const m = v => v==null ? '—' : '$'+v.toFixed(2);
```

3. `:179` 附近行余额颜色：

```js
const balCls = (t.state==='below' || (t.balance!=null && t.balance<0)) ? 'bal-warn' : t.balance==null ? '' : 'bal-ok';
```

- [ ] **Step 7.2: 欠费跑道**

展开面板 runway 计算处（`:239` 附近取 `bal` 后），余额 ≤ 0 显示"已欠费"：跑道文案分支加 `bal<=0 ? '已欠费' : ...`（沿用现有 runway DOM 结构，只改文案分支；剩余天数计算仅在 `bal>0` 时执行）。

- [ ] **Step 7.3: ack 按钮**

1. 渲染行处（badge 附近）：`t.alerts` 里存在 `acked===false` 的项 → 追加按钮 `<button class="ops-btn-xs" data-ack="${t.id}">🔕 确认静默</button>`；全部 `acked===true` → 追加灰标 `<span class="ops-badge-gray">已确认</span>`；无 alerts → 不加。
2. 事件委托（表格 click 处理内）：

```js
const ackBtn = e.target.closest('[data-ack]');
if (ackBtn) {
  e.stopPropagation();
  const id = ackBtn.dataset.ack;
  const yes = await window.OpsUI.confirm('确认静默该站点当前全部告警？条件恢复后自动重置。');
  if (!yes) return;
  const r = await fetch(`api/monitor/ack/${id}`, {method:'POST'});
  const d = await r.json().catch(()=>({}));
  if (d.ok) { window.OpsUI.toast('已确认静默'); load(); }
  else window.OpsUI.toast(d.error||'操作失败', {type:'error'});
  return;
}
```

（`load()` 为页面现有的列表刷新函数名，以文件实际为准；按钮样式类沿用页面已有 `.mon-refresh` 或内联最小样式，不新建样式体系。）

- [ ] **Step 7.4: 人工验收（agent-browser 或本地起服务）**

1. `cd ops-site && go build ./... && go test ./... -count=1`（全绿再验收）
2. 起 dev 服务，造一个欠费站点（或 mock）：监控页应显示负余额（红色 `$-3.50`），趋势图正常画负值曲线，跑道显示"已欠费"。
3. 触发告警后行上出现「🔕 确认静默」按钮 → 点击 → OpsUI 确认弹窗 → 确认后变"已确认"灰标。

- [ ] **Step 7.5: Commit**

```bash
git add ops-site/internal/feature/datasource/ui/monitor.html
git commit -m "feat(ops-site/monitor): 负余额如实显示+欠费红显，告警确认静默按钮"
```

---

## 收尾验证（全部 Task 完成后）

- [ ] `cd ops-site && go vet ./... && go test ./... -count=1` 全绿
- [ ] `grep -rn "ShouldAlert" ops-site/internal/` 无残留
- [ ] 更新 `ops-site/CHANGELOG.md`：负余额显示修复 + 4 类告警收敛（1→+5m→+30m→静默，ack 提前静默，恢复自动重置）
- [ ] Commit CHANGELOG：`docs(ops-site): CHANGELOG 记录余额负数显示与报警收敛`

