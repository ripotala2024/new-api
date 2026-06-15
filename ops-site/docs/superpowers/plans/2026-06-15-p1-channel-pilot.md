# P1 渠道试点 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 实现 ops-site 第一个功能模块 `channel`（渠道管理薄客户端），打通"注册表→SK→上游客户端→vanilla UI"全链路，作为 P2 所有薄客户端的范式样板。

**Architecture:** `channel` 实现 P0 定义的 `Feature` 接口，挂在 `/f/channel/`。列表走主站 `channels_list_all` SQL 模板，禁用/恢复走 adminREST（`PUT /api/channel/` status=2/1），错误数列走新增 `report.error_count_by_channel` 模板 + 时间窗切换。全程经 `Deps.Upstream(stationID)` 取上游，模块不持有 SK/station 列表。

**Tech Stack:** Go (net/http.ServeMux), vanilla 内嵌 UI（go:embed）, httptest mock 测试

**依赖:** P0 外壳骨架（`Feature`/`Deps`/`Upstream`/`Router` 接口已就绪）
**共享契约:** 见 `docs/superpowers/plans/_shared-contract.md`

## 已核实的主站事实（写计划时从主站源码确认，实现时直接采用）

- `channels_list_all` 模板：`SELECT id, name, type, status, base_url, models FROM channels ORDER BY id LIMIT @limit`，参数 `limit`(default 1000)，DbOp=query。
- 渠道状态枚举（`common/constants.go`）：`1`=enabled、`2`=manually_disabled、`3`=auto_disabled。
- 禁用/恢复：adminREST `PUT /api/channel/`，body 含 `{id, status}`，status=2 禁用、status=1 恢复；请求头 `Authorization: Bearer <SK>` + `New-Api-User: <uid>`（P0 upstream 客户端已封装）。
- `logs.created_at` 是**秒级** Unix 时间戳（`time.Now().Unix()`，已对照主站源码；spec 旧注释"毫秒"有误，P3 已列为 R1）。错误数时间窗模板入参用 `from_sec`（秒级下界）。
- error_count 口径：只计最终失败，排除重试成功的中间错误（参考 `model/ranking.go` 重试修正逻辑）。P1 模板做简化版：按 channel 分组计 `type=5` 错误日志数，`created_at >= from_sec`。
- legacy 迁移蓝本：`ops-site/internal/handler/channel/handler.go`（gin 版，含 statusLabel 枚举映射），P1 改写为 net/http + 经 Deps.Upstream。

## File Structure

- Create: `ops-site/internal/feature/channel/feature.go` — Feature 接口实现（ID/Title/Mount/Jobs/Migrations）
- Create: `ops-site/internal/feature/channel/handler.go` — HTTP handlers（list/disable/enable/error_counts）
- Create: `ops-site/internal/feature/channel/types.go` — ChannelView/统计行 DTO + statusLabel
- Create: `ops-site/internal/feature/channel/ui.go` — go:embed 内嵌 UI
- Create: `ops-site/internal/feature/channel/ui/index.html` — 渠道页 HTML/CSS/JS（复用 mockup）
- Create: `ops-site/internal/feature/channel/feature_test.go` — Feature 装配测试
- Create: `ops-site/internal/feature/channel/handler_test.go` — httptest mock 主站，验证请求构造/透传/错误归一
- Modify: `ops-site/internal/shell/server/server.go` — 注册 channel feature（若 P0 用 OPS_FEATURES 动态挂载，则改 feature 注册表）
- Modify: 主站 `model/sql_template_seed.go` — 新增 `report.error_count_by_channel` seed 模板

## Task 1: 主站新增 `report.error_count_by_channel` SQL 模板（前置）

P1 渠道列表的"错误数"列需要此模板。它按 channel 分组统计指定时间窗内的错误日志数。部署前 `templates-ensure` 注入主站。

**Files:**
- Modify: `model/sql_template_seed.go`（在 channels_list_all seed 附近追加）
- Test: `model/sql_template_seed_test.go`

- [ ] **Step 1: 写失败测试**

在 `model/sql_template_seed_test.go` 追加：

```go
func TestErrorCountByChannelTemplateSeeded(t *testing.T) {
    tpl := findSeedTemplate("report.error_count_by_channel")
    if tpl == nil {
        t.Fatal("report.error_count_by_channel template not found in seed")
    }
    if tpl.DbOp != "query" {
        t.Errorf("DbOp = %q, want query", tpl.DbOp)
    }
    // 入参必须是秒级 from_sec（不是毫秒）
    if !strings.Contains(tpl.ParamsSchema, "from_sec") {
        t.Errorf("ParamsSchema must use from_sec, got %s", tpl.ParamsSchema)
    }
    // 必须按 channel 分组、只计 type=5 错误
    if !strings.Contains(tpl.SqlText, "channel_id") || !strings.Contains(tpl.SqlText, "type = 5") {
        t.Errorf("SqlText must group by channel_id and filter type=5, got %s", tpl.SqlText)
    }
}
```

> 若无 `findSeedTemplate` 辅助，在测试文件加：
> ```go
> func findSeedTemplate(name string) *SqlTemplate {
>     for i := range seedTemplates() {
>         if seedTemplates()[i].Name == name { return &seedTemplates()[i] }
>     }
>     return nil
> }
> ```
> （`seedTemplates()` 为 seed 切片的访问函数；若 seed 是包级变量则直接遍历该变量。）

- [ ] **Step 2: 跑测试确认失败**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./model/ -run TestErrorCountByChannelTemplateSeeded -v`
Expected: FAIL — "report.error_count_by_channel template not found in seed"

- [ ] **Step 3: 添加 seed 模板**

在 `model/sql_template_seed.go` 的 `channels_list_all` 条目之后插入：

```go
{
    Name:  "report.error_count_by_channel",
    DbOp:  "query",
    SqlText: "SELECT channel_id, COUNT(*) AS error_count " +
        "FROM logs WHERE type = 5 AND created_at >= @from_sec " +
        "GROUP BY channel_id ORDER BY error_count DESC LIMIT @limit",
    ParamsSchema: `[{"name":"from_sec","type":"int64","required":true,"min":0},{"name":"limit","type":"int","required":false,"default":1000,"min":1,"max":2000}]`,
    Description:  "ops-site 渠道页：按渠道统计指定时间窗(秒级 from_sec)内错误日志数",
    MinRole:      10,
    Enabled:      true,
    MaxRows:      2000,
    TimeoutMs:    5000,
},
```

> **列名核实**：`logs` 表渠道列名为 `channel_id`（见 `model/ranking.go:102` `l.channel_id`、既有模板 `report.error_logs_recent` 用 `channel_id`/`channel_name`），错误类型 `type = 5`（`LogTypeError`）。
>
> **时间戳口径（关键，与 P3 R1 一致）**：`logs.created_at` 实际是**秒级** Unix 时间戳。既有模板入参名为 `cutoff_ms` 实为误导（其值实际按秒传）。P1 新模板统一用 `from_sec` 明确秒级语义，避免重蹈覆辙。本计划 Task 4 的 handler 据此按秒计算时间窗下界。

- [ ] **Step 4: 跑测试确认通过**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./model/ -run TestErrorCountByChannelTemplateSeeded -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add model/sql_template_seed.go model/sql_template_seed_test.go
git commit -m "feat(ops-site/channel): seed report.error_count_by_channel SQL 模板（秒级时间窗）"
```

## Task 2: channel 类型定义 + statusLabel

**Files:**
- Create: `ops-site/internal/feature/channel/types.go`
- Test: `ops-site/internal/feature/channel/types_test.go`

- [ ] **Step 1: 写失败测试**

`types_test.go`:

```go
package channel

import "testing"

func TestStatusLabel(t *testing.T) {
    cases := map[int]string{1: "enabled", 2: "manually_disabled", 3: "auto_disabled", 0: "unknown"}
    for raw, want := range cases {
        if got := statusLabel(raw); got != want {
            t.Errorf("statusLabel(%d) = %q, want %q", raw, got, want)
        }
    }
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/channel/ -run TestStatusLabel -v`
Expected: FAIL — undefined: statusLabel

- [ ] **Step 3: 实现 types.go**

```go
package channel

// ChannelView 是渠道页列表行的展示 DTO。
type ChannelView struct {
    ID         int    `json:"id"`
    Name       string `json:"name"`
    Type       int    `json:"type"`
    Status     string `json:"status"`      // enabled / manually_disabled / auto_disabled
    StatusRaw  int    `json:"status_raw"`  // 1 / 2 / 3
    BaseURL    string `json:"base_url"`
    Models     string `json:"models"`
    ErrorCount int64  `json:"error_count"` // 当前时间窗内错误日志数
}

// 主站 channel.status 枚举：1=enabled, 2=manually_disabled, 3=auto_disabled
func statusLabel(s int) string {
    switch s {
    case 1:
        return "enabled"
    case 2:
        return "manually_disabled"
    case 3:
        return "auto_disabled"
    default:
        return "unknown"
    }
}

// 时间窗选项（秒）。UI 下拉：1h/3h/12h/24h/自定义。
var windowSeconds = map[string]int64{
    "1h": 3600, "3h": 10800, "12h": 43200, "24h": 86400,
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ops-site && go test ./internal/feature/channel/ -run TestStatusLabel -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/internal/feature/channel/types.go ops-site/internal/feature/channel/types_test.go
git commit -m "feat(ops-site/channel): ChannelView DTO + statusLabel 枚举映射"
```

## Task 3: handler — 渠道列表（合并错误数 + 时间窗）

列表 handler：调 `channels_list_all` 拿渠道，再调 `report.error_count_by_channel`（按 UI 传的时间窗算 from_sec）拿错误数，合并成 ChannelView 列表。

**Files:**
- Create: `ops-site/internal/feature/channel/handler.go`
- Test: `ops-site/internal/feature/channel/handler_test.go`

- [ ] **Step 1: 写失败测试（httptest mock 主站）**

`handler_test.go`:

```go
package channel

import (
    "context"
    "encoding/json"
    "net/http"
    "net/http/httptest"
    "strings"
    "testing"

    "github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// fakeUpstream 实现 upstream.Upstream，记录调用并返回预置数据。
type fakeUpstream struct {
    listRows   [][]any
    errRows    [][]any
    lastSQL    []string
    lastParams []map[string]any
    disableErr error
}

func (f *fakeUpstream) SQLExec(ctx context.Context, name string, params map[string]any) (upstream.SQLResult, error) {
    f.lastSQL = append(f.lastSQL, name)
    f.lastParams = append(f.lastParams, params)
    switch name {
    case "channels_list_all":
        return upstream.SQLResult{Columns: []string{"id", "name", "type", "status", "base_url", "models"}, Rows: f.listRows}, nil
    case "report.error_count_by_channel":
        return upstream.SQLResult{Columns: []string{"channel_id", "error_count"}, Rows: f.errRows}, nil
    }
    return upstream.SQLResult{}, nil
}
func (f *fakeUpstream) DisableChannel(ctx context.Context, id int) error { return f.disableErr }
func (f *fakeUpstream) EnableChannel(ctx context.Context, id int) error  { return f.disableErr }
func (f *fakeUpstream) ChannelList(ctx context.Context) ([]upstream.ChannelRow, error) {
    return nil, nil
}

func TestListMergesErrorCount(t *testing.T) {
    fu := &fakeUpstream{
        listRows: [][]any{{1, "cn-gpt", 1, 1, "https://a", "gpt-5.5"}, {2, "cn-claude", 14, 2, "https://b", "claude"}},
        errRows:  [][]any{{1, int64(42)}},
    }
    h := New(func(string) upstream.Upstream { return fu })
    req := httptest.NewRequest(http.MethodGet, "/f/channel/api/list?station=cn&window=3h", nil)
    rec := httptest.NewRecorder()
    h.List(rec, req)

    if rec.Code != http.StatusOK {
        t.Fatalf("code = %d, body = %s", rec.Code, rec.Body.String())
    }
    var views []ChannelView
    if err := json.Unmarshal(rec.Body.Bytes(), &views); err != nil {
        t.Fatal(err)
    }
    if len(views) != 2 {
        t.Fatalf("want 2 views, got %d", len(views))
    }
    if views[0].ErrorCount != 42 {
        t.Errorf("channel 1 error_count = %d, want 42", views[0].ErrorCount)
    }
    if views[1].Status != "manually_disabled" {
        t.Errorf("channel 2 status = %q, want manually_disabled", views[1].Status)
    }
    // 验证错误数模板入参用秒级 from_sec，3h 窗 = 10800 秒前
    var p map[string]any
    for i, n := range fu.lastSQL {
        if n == "report.error_count_by_channel" {
            p = fu.lastParams[i]
        }
    }
    if p == nil {
        t.Fatal("error_count_by_channel not called")
    }
    if _, ok := p["from_sec"]; !ok {
        t.Errorf("expected from_sec param, got %v", p)
    }
    if strings.Contains(rec.Body.String(), "channel_id") {
        // DTO 用 error_count，不应泄漏内部列名
    }
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/channel/ -run TestListMergesErrorCount -v`
Expected: FAIL — undefined: New

- [ ] **Step 3: 实现 handler.go**

```go
package channel

import (
    "encoding/json"
    "net/http"
    "strconv"
    "time"

    "github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

type Handler struct {
    upstream func(stationID string) upstream.Upstream
}

func New(up func(stationID string) upstream.Upstream) *Handler {
    return &Handler{upstream: up}
}

// List GET /f/channel/api/list?station=cn&window=3h
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
    station := r.URL.Query().Get("station")
    up := h.upstream(station)
    ctx := r.Context()

    // 1) 渠道列表
    listRes, err := up.SQLExec(ctx, "channels_list_all", map[string]any{"limit": 1000})
    if err != nil {
        writeUpstreamErr(w, err)
        return
    }

    // 2) 错误数（按时间窗）
    win := r.URL.Query().Get("window")
    secs, ok := windowSeconds[win]
    if !ok {
        secs = 10800 // 默认 3h
    }
    fromSec := time.Now().Unix() - secs
    errRes, err := up.SQLExec(ctx, "report.error_count_by_channel", map[string]any{
        "from_sec": fromSec, "limit": 2000,
    })
    if err != nil {
        writeUpstreamErr(w, err)
        return
    }
    errByChannel := map[int]int64{}
    for _, row := range errRes.Rows {
        id := toInt(row[0])
        errByChannel[id] = toInt64(row[1])
    }

    // 3) 合并
    views := make([]ChannelView, 0, len(listRes.Rows))
    for _, row := range listRes.Rows {
        id := toInt(row[0])
        views = append(views, ChannelView{
            ID:         id,
            Name:       toStr(row[1]),
            Type:       toInt(row[2]),
            StatusRaw:  toInt(row[3]),
            Status:     statusLabel(toInt(row[3])),
            BaseURL:    toStr(row[4]),
            Models:     toStr(row[5]),
            ErrorCount: errByChannel[id],
        })
    }
    writeJSON(w, http.StatusOK, views)
}

// 类型转换辅助（SQLResult.Rows 是 []any，driver 可能返回 int64/float64/[]byte）
func toInt(v any) int { return int(toInt64(v)) }
func toInt64(v any) int64 {
    switch n := v.(type) {
    case int64:
        return n
    case int:
        return int64(n)
    case float64:
        return int64(n)
    case []byte:
        i, _ := strconv.ParseInt(string(n), 10, 64)
        return i
    case string:
        i, _ := strconv.ParseInt(n, 10, 64)
        return i
    }
    return 0
}
func toStr(v any) string {
    switch s := v.(type) {
    case string:
        return s
    case []byte:
        return string(s)
    }
    return ""
}

func writeJSON(w http.ResponseWriter, code int, v any) {
    w.Header().Set("Content-Type", "application/json")
    w.WriteHeader(code)
    _ = json.NewEncoder(w).Encode(v)
}

func writeUpstreamErr(w http.ResponseWriter, err error) {
    if ue, ok := err.(*upstream.UpstreamError); ok {
        writeJSON(w, http.StatusBadGateway, map[string]string{"error": ue.Msg, "code": ue.Code, "station": ue.Station})
        return
    }
    writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ops-site && go test ./internal/feature/channel/ -run TestListMergesErrorCount -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/internal/feature/channel/handler.go ops-site/internal/feature/channel/handler_test.go
git commit -m "feat(ops-site/channel): 渠道列表 handler，合并错误数+秒级时间窗"
```

## Task 4: handler — 禁用 / 恢复渠道（adminREST）

**Files:**
- Modify: `ops-site/internal/feature/channel/handler.go`
- Test: `ops-site/internal/feature/channel/handler_test.go`

- [ ] **Step 1: 追加失败测试**

在 `handler_test.go` 追加：

```go
func TestDisableEnableChannel(t *testing.T) {
    fu := &fakeUpstream{}
    h := New(func(string) upstream.Upstream { return fu })

    // 禁用
    req := httptest.NewRequest(http.MethodPost, "/f/channel/api/disable?station=cn", strings.NewReader(`{"id":7}`))
    rec := httptest.NewRecorder()
    h.Disable(rec, req)
    if rec.Code != http.StatusOK {
        t.Fatalf("disable code = %d, body=%s", rec.Code, rec.Body.String())
    }

    // 恢复（= 人工降级恢复入口）
    req2 := httptest.NewRequest(http.MethodPost, "/f/channel/api/enable?station=cn", strings.NewReader(`{"id":7}`))
    rec2 := httptest.NewRecorder()
    h.Enable(rec2, req2)
    if rec2.Code != http.StatusOK {
        t.Fatalf("enable code = %d", rec2.Code)
    }
}

func TestDisableUpstreamErrorPropagates(t *testing.T) {
    fu := &fakeUpstream{disableErr: &upstream.UpstreamError{Station: "cn", Code: "401", Msg: "SK 失效"}}
    h := New(func(string) upstream.Upstream { return fu })
    req := httptest.NewRequest(http.MethodPost, "/f/channel/api/disable?station=cn", strings.NewReader(`{"id":7}`))
    rec := httptest.NewRecorder()
    h.Disable(rec, req)
    if rec.Code != http.StatusBadGateway {
        t.Errorf("code = %d, want 502", rec.Code)
    }
    if !strings.Contains(rec.Body.String(), "SK 失效") {
        t.Errorf("body should surface upstream msg, got %s", rec.Body.String())
    }
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/channel/ -run 'TestDisable|TestEnable' -v`
Expected: FAIL — undefined: h.Disable

- [ ] **Step 3: 追加实现到 handler.go**

```go
type idReq struct {
    ID int `json:"id"`
}

func (h *Handler) Disable(w http.ResponseWriter, r *http.Request) {
    h.setStatus(w, r, false)
}
func (h *Handler) Enable(w http.ResponseWriter, r *http.Request) {
    h.setStatus(w, r, true)
}

func (h *Handler) setStatus(w http.ResponseWriter, r *http.Request, enable bool) {
    var body idReq
    if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ID == 0 {
        writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
        return
    }
    up := h.upstream(r.URL.Query().Get("station"))
    var err error
    if enable {
        err = up.EnableChannel(r.Context(), body.ID) // adminREST PUT status=1
    } else {
        err = up.DisableChannel(r.Context(), body.ID) // adminREST PUT status=2
    }
    if err != nil {
        writeUpstreamErr(w, err)
        return
    }
    writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": body.ID})
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ops-site && go test ./internal/feature/channel/ -run 'TestDisable|TestEnable' -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/internal/feature/channel/handler.go ops-site/internal/feature/channel/handler_test.go
git commit -m "feat(ops-site/channel): 禁用/恢复渠道 handler（adminREST，含错误归一）"
```

## Task 5: 内嵌 UI（go:embed，复用 mockup 视觉层）

**Files:**
- Create: `ops-site/internal/feature/channel/ui.go`
- Create: `ops-site/internal/feature/channel/ui/index.html`
- Test: `ops-site/internal/feature/channel/ui_test.go`

视觉层参考 `docs/superpowers/specs/mockups/channel.html`（已确认稿）。核心交互：station 下拉、时间窗下拉(1h/3h/12h/24h/自定义)、列表含错误数列、每行禁用/恢复按钮。

- [ ] **Step 1: 写失败测试**

`ui_test.go`:

```go
package channel

import (
    "strings"
    "testing"
)

func TestEmbeddedUINonEmpty(t *testing.T) {
    if len(indexHTML) == 0 {
        t.Fatal("indexHTML embed is empty")
    }
    for _, must := range []string{"window", "station", "error_count", "/f/channel/api/list"} {
        if !strings.Contains(string(indexHTML), must) {
            t.Errorf("UI missing %q", must)
        }
    }
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/channel/ -run TestEmbeddedUINonEmpty -v`
Expected: FAIL — undefined: indexHTML

- [ ] **Step 3: 创建 ui.go**

```go
package channel

import _ "embed"

//go:embed ui/index.html
var indexHTML []byte
```

- [ ] **Step 4: 创建 ui/index.html**

复用 mockup 的结构与样式（蓝灰配色、卡片布局）。最小可用版本：

```html
<!DOCTYPE html>
<html lang="zh">
<head>
<meta charset="utf-8">
<title>渠道管理 · ops-site</title>
<style>
body{font-family:system-ui,sans-serif;margin:0;background:#f8fafc;color:#1e293b}
.bar{display:flex;gap:12px;align-items:center;padding:14px 18px;background:#fff;border-bottom:1px solid #e2e8f0}
select{padding:6px 10px;border:1px solid #cbd5e1;border-radius:8px}
table{width:100%;border-collapse:collapse;font-size:14px}
th,td{padding:9px 14px;text-align:left;border-bottom:1px solid #eef2f7}
th{color:#64748b;font-weight:600;font-size:12px}
.err{color:#dc2626;font-weight:600}
.badge{font-size:11px;padding:2px 8px;border-radius:20px}
.b-enabled{background:#dcfce7;color:#16a34a}.b-manually_disabled{background:#fee2e2;color:#dc2626}.b-auto_disabled{background:#fef3c7;color:#ca8a04}
button{padding:5px 12px;border:1px solid #cbd5e1;border-radius:7px;background:#fff;cursor:pointer}
button:hover{background:#f1f5f9}
</style>
</head>
<body>
<div class="bar">
  <strong>渠道管理</strong>
  <label>站点 <select id="station"></select></label>
  <label>错误时间窗 <select id="window">
    <option value="1h">近 1 小时</option><option value="3h" selected>近 3 小时</option>
    <option value="12h">近 12 小时</option><option value="24h">近 24 小时</option>
  </select></label>
  <span id="msg" style="color:#64748b;font-size:12px"></span>
</div>
<table>
  <thead><tr><th>ID</th><th>名称</th><th>类型</th><th>状态</th><th>错误数(error_count)</th><th>Base URL</th><th>操作</th></tr></thead>
  <tbody id="rows"></tbody>
</table>
<script>
const $=s=>document.querySelector(s);
async function loadStations(){
  // 站点列表由外壳注入：GET /api/stations -> [{id,name}]
  try{const r=await fetch('/api/stations');const arr=await r.json();
    $('#station').innerHTML=arr.map(s=>`<option value="${s.id}">${s.name}</option>`).join('');}
  catch(e){$('#station').innerHTML='<option value="cn">cn</option>';}
}
async function load(){
  const st=$('#station').value,win=$('#window').value;
  $('#msg').textContent='加载中…';
  try{
    const r=await fetch(`/f/channel/api/list?station=${st}&window=${win}`);
    if(!r.ok){const e=await r.json();throw new Error(e.error||'请求失败');}
    const list=await r.json();
    $('#rows').innerHTML=list.map(c=>`<tr>
      <td>${c.id}</td><td>${c.name}</td><td>${c.type}</td>
      <td><span class="badge b-${c.status}">${c.status}</span></td>
      <td class="${c.error_count>0?'err':''}">${c.error_count}</td>
      <td>${c.base_url||''}</td>
      <td>${c.status_raw===1
        ? `<button onclick="act('disable',${c.id})">禁用</button>`
        : `<button onclick="act('enable',${c.id})">恢复</button>`}</td>
    </tr>`).join('');
    $('#msg').textContent='';
  }catch(e){$('#msg').textContent='错误：'+e.message;}
}
async function act(kind,id){
  const st=$('#station').value;
  try{
    const r=await fetch(`/f/channel/api/${kind}?station=${st}`,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({id})});
    if(!r.ok){const e=await r.json();throw new Error(e.error||'操作失败');}
    load();
  }catch(e){$('#msg').textContent='错误：'+e.message;}
}
$('#station').onchange=load;$('#window').onchange=load;
(async()=>{await loadStations();load();})();
</script>
</body>
</html>
```

- [ ] **Step 5: 跑测试确认通过 + Commit**

Run: `cd ops-site && go test ./internal/feature/channel/ -run TestEmbeddedUINonEmpty -v`
Expected: PASS

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/internal/feature/channel/ui.go ops-site/internal/feature/channel/ui/index.html ops-site/internal/feature/channel/ui_test.go
git commit -m "feat(ops-site/channel): 内嵌 vanilla UI（station+时间窗+错误数列，复用 mockup）"
```

## Task 6: Feature 接口装配

实现 P0 定义的 `Feature` 接口，把 handlers + UI 挂到 `/f/channel/`。薄客户端，`Jobs()`/`Migrations()` 返回 nil。

**Files:**
- Create: `ops-site/internal/feature/channel/feature.go`
- Test: `ops-site/internal/feature/channel/feature_test.go`

- [ ] **Step 1: 写失败测试**

`feature_test.go`:

```go
package channel

import (
    "testing"

    "github.com/QuantumNous/new-api/ops-site/internal/shell"
)

func TestFeatureContract(t *testing.T) {
    var f shell.Feature = NewFeature()
    if f.ID() != "channel" {
        t.Errorf("ID = %q, want channel", f.ID())
    }
    if f.Title() == "" {
        t.Error("Title empty")
    }
    if f.Jobs() != nil {
        t.Error("薄客户端 Jobs() 应为 nil")
    }
    if f.Migrations() != nil {
        t.Error("薄客户端 Migrations() 应为 nil")
    }
}

// recordRouter 记录注册的路由，验证 Mount 行为。
type recordRouter struct{ routes []string }

func (r *recordRouter) Handle(method, pattern string, h func(/*http.HandlerFunc*/)) {}
```

> 注：`recordRouter` 的 `Handle` 签名以 P0 契约 `Router` 为准（`Handle(method, pattern string, h http.HandlerFunc)`）。实现时直接 import P0 的 shell.Router，用真实签名；上面是占位示意，落地用真实 http.HandlerFunc 类型。

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/channel/ -run TestFeatureContract -v`
Expected: FAIL — undefined: NewFeature

- [ ] **Step 3: 实现 feature.go**

```go
package channel

import (
    "net/http"

    "github.com/QuantumNous/new-api/ops-site/internal/shell"
    "github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

type Feature struct {
    h *Handler
}

func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "channel" }
func (f *Feature) Title() string { return "渠道管理" }

func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
    f.h = New(deps.Upstream)
    r.Handle(http.MethodGet, "/f/channel/api/list", f.h.List)
    r.Handle(http.MethodPost, "/f/channel/api/disable", f.h.Disable)
    r.Handle(http.MethodPost, "/f/channel/api/enable", f.h.Enable)
    r.Handle(http.MethodGet, "/f/channel/", func(w http.ResponseWriter, _ *http.Request) {
        w.Header().Set("Content-Type", "text/html; charset=utf-8")
        _, _ = w.Write(indexHTML)
    })
}

func (f *Feature) Jobs() []jobs.Job    { return nil }
func (f *Feature) Migrations() []string { return nil }
```

- [ ] **Step 4: 跑测试确认通过 + Commit**

Run: `cd ops-site && go test ./internal/feature/channel/ -run TestFeatureContract -v`
Expected: PASS

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/internal/feature/channel/feature.go ops-site/internal/feature/channel/feature_test.go
git commit -m "feat(ops-site/channel): 实现 Feature 接口，挂载 /f/channel/"
```

## Task 7: 注册 channel feature 到外壳 + 全链路验收

**Files:**
- Modify: `ops-site/internal/shell/server/server.go`（或 P0 的 feature 注册处，按 OPS_FEATURES 挂载）
- Test: `ops-site/internal/shell/server/server_channel_test.go`

- [ ] **Step 1: 写集成失败测试**

`server_channel_test.go`（验证 channel 在 OPS_FEATURES 含 channel 时被挂载、路由可达）:

```go
package server

import (
    "net/http"
    "net/http/httptest"
    "strings"
    "testing"
)

func TestChannelFeatureMounted(t *testing.T) {
    // 用测试装配构造 server，OPS_FEATURES=channel，注入 fake upstream
    srv := newTestServer(t, "channel")
    ts := httptest.NewServer(srv.Handler())
    defer ts.Close()

    resp, err := http.Get(ts.URL + "/f/channel/")
    if err != nil {
        t.Fatal(err)
    }
    defer resp.Body.Close()
    if resp.StatusCode != http.StatusOK {
        t.Fatalf("/f/channel/ status = %d", resp.StatusCode)
    }
    body := make([]byte, 256)
    n, _ := resp.Body.Read(body)
    if !strings.Contains(string(body[:n]), "渠道管理") {
        t.Error("channel UI not served")
    }
}
```

> `newTestServer(t, features...)` 是 P0 server 包应提供的测试辅助（注入 fake Deps）。若 P0 未提供，本 Task Step 3 先补一个最小版（注入 fakeUpstream、内存 station 注册表）。

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/shell/server/ -run TestChannelFeatureMounted -v`
Expected: FAIL — channel 未注册 / newTestServer 未定义

- [ ] **Step 3: 在 feature 注册表登记 channel**

P0 的 server 装配处有一个可用 features 列表（按 `OPS_FEATURES` 过滤挂载）。加入 channel：

```go
// internal/shell/server/features.go（或 P0 装配 main 处）
import "github.com/QuantumNous/new-api/ops-site/internal/feature/channel"

func availableFeatures() []shell.Feature {
    return []shell.Feature{
        channel.NewFeature(),
        // P2 续加 report/sqltpl/maintenance/modeltest/portal
        // P3 续加 balance/logdegrade/alert/dashboard
    }
}
```

> 若 P0 已有 `availableFeatures()`，只在切片里加 `channel.NewFeature()` 一行。补 `newTestServer` 测试辅助（如 P0 未提供）。

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ops-site && go test ./internal/shell/server/ -run TestChannelFeatureMounted -v`
Expected: PASS

- [ ] **Step 5: 全包构建 + 全测试**

Run:
```bash
cd ops-site && go build ./... && go test ./internal/feature/channel/... ./internal/shell/server/... -v
```
Expected: build 无错，所有测试 PASS

- [ ] **Step 6: Commit**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/internal/shell/server/
git commit -m "feat(ops-site): 注册 channel feature 到外壳，全链路打通（P1 范式样板）"
```

---

## 验收映射（spec §11 P1）

| P1 验收点 | 对应 Task |
|---|---|
| 渠道列表走 `channels_list_all` | Task 3 Step 3（`up.SQLExec(ctx, "channels_list_all", ...)`） |
| 禁用/恢复走 adminREST | Task 4（Disable→DisableChannel status=2 / Enable→EnableChannel status=1） |
| station 下拉切换生效 | Task 3（station 请求级参数→`h.upstream(station)`）+ Task 5 UI station 下拉 |
| 内联错误数列 + 时间窗切换 | Task 1（模板）+ Task 3（合并+秒级 from_sec）+ Task 5 UI window 下拉 |
| `report.error_count_by_channel` 模板已 seed | Task 1 |
| 复用 prototypes 视觉层 | Task 5（参考 mockups/channel.html） |
| mock 主站单测绿 | Task 3/4 handler_test（httptest fakeUpstream）+ Task 7 集成 |
| 范式样板（注册表+SK+薄客户端+vanilla UI） | 全部 Task；feature 目录结构 = P2 模板 |

## 留给执行者的范式要点（P2 复用）

1. **feature 目录结构**：`feature.go`(接口) + `handler.go`(纯 net/http) + `types.go`(DTO) + `ui.go`+`ui/*.html`(go:embed) + `*_test.go`。
2. **station 是请求级参数**：handler 从 `?station=` 取，经 `deps.Upstream(station)` 拿客户端，模块不持有 SK。
3. **测试范式**：fakeUpstream 实现 `upstream.Upstream`，httptest 驱动 handler，断言①模板名+入参正确 ②响应透传 ③`*upstream.UpstreamError`→502 归一。
4. **薄客户端** `Jobs()`/`Migrations()` 一律返回 nil。








