# ops-site 菜单调整 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 调整 ops-site 侧栏菜单：日志降级迁运维组、新增日志归集查询页、隐藏数据维护菜单。

**Architecture:** logaggr 为薄客户端 feature，代理数据源主站官方 `GET /api/log/`；单站点切换查询。upstream 新增通用 `LogList`（全类型全字段、单页+total），不改现有 `ErrorLogList`。菜单结构靠 `group.go` 映射 + `serve.go` 注册控制。

**Tech Stack:** Go 1.22、标准库 net/http + encoding/json + net/url、go:embed 内嵌 UI、原生 testing。

## Global Constraints

- ops-site 是独立 Go module（`github.com/QuantumNous/new-api/ops-site`），不 import 主仓 `common`/`constant`；本地维护映射。
- ops-site 的 upstream 包沿用标准 `encoding/json`（既有约定），不引入主站 `common.*` JSON 铁律。
- 官方 log type 枚举：0=全部、1=充值、2=消费、3=管理、4=系统、5=错误。
- 官方 `GET /api/log/` 返回 envelope `{success,message,data}`，`data` 内为 PageInfo `{page,page_size,total,items}`；页码参数名 `p`，页大小 `page_size`。
- `do()` 已剥 envelope，返回 `data` 原文（`json.RawMessage`）。
- 保护信息（new-api / QuantumNous 品牌）不得改动。
- 每个 feature 骨架：`ID()`/`Title()`/`Mount()`/`Jobs()=nil`/`Migrations()=nil`。

## File Structure

- `internal/shell/upstream/upstream.go` — 加 `LogFilter` 类型 + `LogList` 接口方法。
- `internal/shell/upstream/client.go` — 加 `LogList` HTTP 实现。
- `internal/shell/upstream/client_test.go` — LogList 编码/分页/total 测试。
- 6 个测试 fake 补 `LogList` 存根（channel/report/logdegrade/maintenance 的 `fakeUpstream`、chquality 的 `fakeUp`、dashboard 的 `fakeChannelCounts`）。
- `internal/feature/logaggr/{feature,handler,types,ui}.go` + `ui/index.html` + 测试 — 新 feature。
- `internal/shell/server/group.go` + `group_test.go` — logdegrade 迁组、移除 maintenance、加 logaggr。
- `cmd/ops-site/serve.go` — 注销 maintenance、注册 logaggr。

---

### Task 1: upstream 接口扩展 LogList + 全部 fake 补存根

一个原子提交：加接口方法会破坏所有实现 `Upstream` 的 fake，故同一 task 内补齐，保证包可编译。

**Files:**
- Modify: `ops-site/internal/shell/upstream/upstream.go`
- Modify: `ops-site/internal/feature/channel/handler_test.go`
- Modify: `ops-site/internal/feature/report/handler_test.go`
- Modify: `ops-site/internal/feature/logdegrade/degrade_job_test.go`
- Modify: `ops-site/internal/feature/maintenance/handler_test.go`
- Modify: `ops-site/internal/feature/chquality/handler_test.go`
- Modify: `ops-site/internal/feature/dashboard/aggregate_channel_test.go`

**Interfaces:**
- Produces: `upstream.LogFilter` 结构体；`Upstream.LogList(ctx, LogFilter, page, pageSize int) ([]LogRow, int64, error)`。Task 2（client 实现）、Task 4（logaggr handler）依赖。

- [ ] **Step 1: 在 upstream.go 接口加 LogFilter 类型与 LogList 方法**

在 `Upstream` 接口 `ErrorLogList` 方法后追加：

```go
	// LogList 走 GET /api/log/ 拉分页日志（全类型全字段过滤）。
	// page 从 1 起，pageSize 单页条数。返回该页日志行 + total 总数。全程官方 REST。
	LogList(ctx context.Context, f LogFilter, page, pageSize int) ([]LogRow, int64, error)
```

在文件末尾（`LogRow` 结构体后）追加：

```go
// LogFilter 承载官方 GET /api/log/ 的过滤条件。
// 零值语义：Type=0 全部类型；字符串空不过滤；时间戳 0 不设边界；ChannelID=0 不按渠道过滤。
type LogFilter struct {
	Type              int    // 0全部 1充值 2消费 3管理 4系统 5错误
	StartSec          int64  // start_timestamp（秒）
	EndSec            int64  // end_timestamp（秒）
	Username          string
	TokenName         string
	ModelName         string
	ChannelID         int
	Group             string
	RequestID         string
	UpstreamRequestID string
	StreamStatus      string
}
```

- [ ] **Step 2: 给 6 个测试 fake 补 LogList 存根**

channel/report/logdegrade/maintenance（接收器 `*fakeUpstream`）各追加：

```go
func (f *fakeUpstream) LogList(context.Context, upstream.LogFilter, int, int) ([]upstream.LogRow, int64, error) {
	return nil, 0, nil
}
```

chquality（接收器 `*fakeUp`）追加：

```go
func (f *fakeUp) LogList(context.Context, upstream.LogFilter, int, int) ([]upstream.LogRow, int64, error) {
	return nil, 0, nil
}
```

dashboard（接收器 `*fakeChannelCounts`，在 aggregate_channel_test.go）追加：

```go
func (f *fakeChannelCounts) LogList(context.Context, upstream.LogFilter, int, int) ([]upstream.LogRow, int64, error) {
	return nil, 0, nil
}
```

- [ ] **Step 3: 编译验证全包通过**

Run: `cd ops-site && go build ./... && go vet ./internal/shell/upstream/ ./internal/feature/...`
Expected: 无错误（接口新增方法后全部 fake 已补齐）。

- [ ] **Step 4: 跑受影响包测试确认未回归**

Run: `cd ops-site && go test ./internal/feature/channel/ ./internal/feature/report/ ./internal/feature/chquality/ ./internal/feature/dashboard/ ./internal/feature/logdegrade/ ./internal/feature/maintenance/`
Expected: 全部 PASS。

- [ ] **Step 5: Commit**

```bash
git add ops-site/internal/shell/upstream/upstream.go ops-site/internal/feature/*/handler_test.go ops-site/internal/feature/logdegrade/degrade_job_test.go ops-site/internal/feature/dashboard/aggregate_channel_test.go
git commit -m "feat(ops-site): upstream 新增通用 LogList 接口 + fake 存根补齐"
```

---

### Task 2: client.go 实现 LogList

**Files:**
- Modify: `ops-site/internal/shell/upstream/client.go`
- Test: `ops-site/internal/shell/upstream/client_test.go`

**Interfaces:**
- Consumes: `LogFilter`（Task 1）、`do()`（已剥 envelope 返回 `data`）、`LogRow`。
- Produces: `(*Client).LogList` 满足接口。Task 4 handler 依赖其单页+total 语义。

- [ ] **Step 1: 写失败测试（编码仅含非零字段 + total 解析）**

在 `client_test.go` 追加：

```go
func TestLogListEncodesNonZeroFiltersAndParsesTotal(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.Write([]byte(`{"success":true,"data":{"page":1,"page_size":20,"total":57,` +
			`"items":[{"id":9,"created_at":1700000000,"channel":42,"channel_name":"cn",` +
			`"username":"alice","model_name":"gpt-5.5","content":"ok","other":"{}"}]}}`))
	}))
	defer srv.Close()
	c := NewClient("cn", srv.URL, "sk", 1, srv.Client())

	f := LogFilter{Type: 2, Username: "alice", ModelName: "gpt-5.5", StartSec: 1699990000}
	rows, total, err := c.LogList(context.Background(), f, 1, 20)
	if err != nil {
		t.Fatalf("LogList err: %v", err)
	}
	if total != 57 {
		t.Errorf("total = %d, want 57", total)
	}
	if len(rows) != 1 || rows[0].Username != "alice" || rows[0].ChannelID != 42 {
		t.Fatalf("rows 解析异常: %+v", rows)
	}
	// 仅非零字段应出现：type/username/model_name/start_timestamp/p/page_size；
	// 不应出现空的 token_name/group/end_timestamp/channel。
	for _, want := range []string{"type=2", "username=alice", "model_name=gpt-5.5", "start_timestamp=1699990000", "p=1", "page_size=20"} {
		if !strings.Contains(gotQuery, want) {
			t.Errorf("query 缺 %q，实际 %q", want, gotQuery)
		}
	}
	for _, bad := range []string{"token_name=", "group=", "end_timestamp=", "channel="} {
		if strings.Contains(gotQuery, bad) {
			t.Errorf("query 不该含空字段 %q，实际 %q", bad, gotQuery)
		}
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `cd ops-site && go test ./internal/shell/upstream/ -run TestLogListEncodes -v`
Expected: FAIL（`c.LogList` undefined）。

- [ ] **Step 3: 实现 LogList**

在 `client.go` 的 `ErrorLogList` 之后追加（复用 `net/url`，import 加 `"net/url"`）：

```go
// LogList 走 GET /api/log/ 拉分页日志，仅拼接非零过滤字段。返回该页行 + total。
func (c *Client) LogList(ctx context.Context, f LogFilter, page, pageSize int) ([]LogRow, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = logListPageSize
	}
	q := url.Values{}
	q.Set("type", strconv.Itoa(f.Type)) // type=0 表全部，官方语义明确，始终带
	q.Set("p", strconv.Itoa(page))
	q.Set("page_size", strconv.Itoa(pageSize))
	if f.StartSec > 0 {
		q.Set("start_timestamp", strconv.FormatInt(f.StartSec, 10))
	}
	if f.EndSec > 0 {
		q.Set("end_timestamp", strconv.FormatInt(f.EndSec, 10))
	}
	if f.ChannelID > 0 {
		q.Set("channel", strconv.Itoa(f.ChannelID))
	}
	setNonEmpty(q, "username", f.Username)
	setNonEmpty(q, "token_name", f.TokenName)
	setNonEmpty(q, "model_name", f.ModelName)
	setNonEmpty(q, "group", f.Group)
	setNonEmpty(q, "request_id", f.RequestID)
	setNonEmpty(q, "upstream_request_id", f.UpstreamRequestID)
	setNonEmpty(q, "stream_status", f.StreamStatus)

	data, err := c.do(ctx, http.MethodGet, "/api/log/?"+q.Encode(), nil)
	if err != nil {
		return nil, 0, err
	}
	var pg struct {
		Total int64 `json:"total"`
		Items []struct {
			ID          int64  `json:"id"`
			CreatedAt   int64  `json:"created_at"`
			ChannelID   int64  `json:"channel"`
			ChannelName string `json:"channel_name"`
			Username    string `json:"username"`
			ModelName   string `json:"model_name"`
			Content     string `json:"content"`
			Other       string `json:"other"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &pg); err != nil {
		return nil, 0, &UpstreamError{Station: c.station, Code: "decode", Msg: err.Error()}
	}
	out := make([]LogRow, 0, len(pg.Items))
	for _, it := range pg.Items {
		out = append(out, LogRow{
			ID: it.ID, CreatedAt: it.CreatedAt, ChannelID: it.ChannelID,
			ChannelName: it.ChannelName, Username: it.Username,
			ModelName: it.ModelName, Content: it.Content, Other: it.Other,
		})
	}
	return out, pg.Total, nil
}

// setNonEmpty 仅在 val 非空时写入查询参数。
func setNonEmpty(q url.Values, key, val string) {
	if val != "" {
		q.Set(key, val)
	}
}
```

若 `logListPageSize` 常量不存在则复用 `ErrorLogList` 处已定义的同名常量（实现前 grep 确认；已存在，勿重复定义）。

- [ ] **Step 4: 运行确认通过**

Run: `cd ops-site && go test ./internal/shell/upstream/ -run TestLogListEncodes -v`
Expected: PASS。

- [ ] **Step 5: 全 upstream 包测试**

Run: `cd ops-site && go test ./internal/shell/upstream/`
Expected: PASS。

- [ ] **Step 6: Commit**

```bash
git add ops-site/internal/shell/upstream/client.go ops-site/internal/shell/upstream/client_test.go
git commit -m "feat(ops-site): 实现 upstream.LogList（非零字段编码 + 单页 total）"
```

---

### Task 3: logaggr types + handler + 测试

**Files:**
- Create: `ops-site/internal/feature/logaggr/types.go`
- Create: `ops-site/internal/feature/logaggr/handler.go`
- Test: `ops-site/internal/feature/logaggr/handler_test.go`

**Interfaces:**
- Consumes: `upstream.LogList`（Task 2）、`upstream.LogFilter`、`upstream.LogRow`、`upstream.UpstreamError`。
- Produces: `New(up func(string) upstream.Upstream) *Handler`、`(*Handler).Query`。Task 4 feature.go 挂载。

- [ ] **Step 1: 写 types.go（LogView + 类型标签 + 常量）**

```go
package logaggr

// 分页与类型标签常量。
const (
	defaultPageSize = 20
	maxPageSize     = 100
)

// logTypeNames 官方 log type → 可读名。0=全部不入表，仅 1..5。
var logTypeNames = map[int]string{
	1: "充值", 2: "消费", 3: "管理", 4: "系统", 5: "错误",
}

func logTypeName(t int) string {
	if n, ok := logTypeNames[t]; ok {
		return n
	}
	return "未知"
}

// LogView 是日志归集表格行的展示 DTO。
type LogView struct {
	ID          int64  `json:"id"`
	CreatedAt   int64  `json:"created_at"`
	ChannelID   int64  `json:"channel_id"`
	ChannelName string `json:"channel_name"`
	Username    string `json:"username"`
	ModelName   string `json:"model_name"`
	Content     string `json:"content"`
	Other       string `json:"other"`
}

// QueryResult 是 /api/query 的响应体。
type QueryResult struct {
	Items    []LogView `json:"items"`
	Total    int64     `json:"total"`
	Page     int       `json:"page"`
	PageSize int       `json:"page_size"`
}
```

- [ ] **Step 2: 写失败测试（handler_test.go：参数解析 + 分页护栏 + 上游错误透传）**

```go
package logaggr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

type fakeUp struct {
	gotFilter   upstream.LogFilter
	gotPage     int
	gotPageSize int
	rows        []upstream.LogRow
	total       int64
	err         error
}

func (f *fakeUp) LogList(_ context.Context, flt upstream.LogFilter, page, pageSize int) ([]upstream.LogRow, int64, error) {
	f.gotFilter, f.gotPage, f.gotPageSize = flt, page, pageSize
	if f.err != nil {
		return nil, 0, f.err
	}
	return f.rows, f.total, nil
}
func (f *fakeUp) ChannelList(context.Context) ([]upstream.ChannelRow, error) { return nil, nil }
func (f *fakeUp) DisableChannel(context.Context, int) error                  { return nil }
func (f *fakeUp) EnableChannel(context.Context, int) error                   { return nil }
func (f *fakeUp) DeleteLogs(context.Context, int64) (int64, error)           { return 0, nil }
func (f *fakeUp) ErrorLogList(context.Context, int, int64, int) ([]upstream.LogRow, error) {
	return nil, nil
}
func (f *fakeUp) SQLExec(context.Context, string, map[string]any) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}
func (f *fakeUp) SQLQuery(context.Context, string, int) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}

func TestQueryParsesFiltersAndPaging(t *testing.T) {
	fu := &fakeUp{rows: []upstream.LogRow{{ID: 1, ChannelID: 42, Username: "a"}}, total: 88}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet,
		"/f/logaggr/api/query?station=cn&type=2&username=a&model_name=gpt&p=3&page_size=50", nil)
	rec := httptest.NewRecorder()
	h.Query(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	var res QueryResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Total != 88 || len(res.Items) != 1 || res.Items[0].ChannelID != 42 {
		t.Fatalf("res 异常: %+v", res)
	}
	if fu.gotFilter.Type != 2 || fu.gotFilter.Username != "a" || fu.gotFilter.ModelName != "gpt" {
		t.Errorf("filter 解析错: %+v", fu.gotFilter)
	}
	if fu.gotPage != 3 || fu.gotPageSize != 50 {
		t.Errorf("page/size 解析错: %d/%d", fu.gotPage, fu.gotPageSize)
	}
}

func TestQueryClampsPageSize(t *testing.T) {
	fu := &fakeUp{}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet, "/f/logaggr/api/query?station=cn&page_size=9999", nil)
	h.Query(httptest.NewRecorder(), req)
	if fu.gotPageSize != maxPageSize {
		t.Errorf("pageSize 未被夹到上限: got %d want %d", fu.gotPageSize, maxPageSize)
	}
}

func TestQueryUpstreamErrorReturns502(t *testing.T) {
	fu := &fakeUp{err: &upstream.UpstreamError{Station: "cn", Code: "401", Msg: "SK 失效"}}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet, "/f/logaggr/api/query?station=cn", nil)
	rec := httptest.NewRecorder()
	h.Query(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Errorf("code=%d want 502", rec.Code)
	}
}
```

- [ ] **Step 3: 运行确认失败**

Run: `cd ops-site && go test ./internal/feature/logaggr/ -v`
Expected: FAIL（`New`/`Query`/类型未定义）。

- [ ] **Step 4: 写 handler.go**

```go
package logaggr

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// Handler 持有按 station 取上游客户端的工厂。模块不持有 SK。
type Handler struct {
	upstream func(stationID string) upstream.Upstream
}

// New 构造 logaggr handler。
func New(up func(stationID string) upstream.Upstream) *Handler {
	return &Handler{upstream: up}
}

// Query GET /f/logaggr/api/query?station=cn&type=&...&p=&page_size=
// 单站点全类型全字段日志查询，代理官方 GET /api/log/。
func (h *Handler) Query(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	atoi := func(k string) int { n, _ := strconv.Atoi(q.Get(k)); return n }
	atoi64 := func(k string) int64 { n, _ := strconv.ParseInt(q.Get(k), 10, 64); return n }

	f := upstream.LogFilter{
		Type:              atoi("type"),
		StartSec:          atoi64("start_timestamp"),
		EndSec:            atoi64("end_timestamp"),
		Username:          q.Get("username"),
		TokenName:         q.Get("token_name"),
		ModelName:         q.Get("model_name"),
		ChannelID:         atoi("channel"),
		Group:             q.Get("group"),
		RequestID:         q.Get("request_id"),
		UpstreamRequestID: q.Get("upstream_request_id"),
		StreamStatus:      q.Get("stream_status"),
	}
	page := atoi("p")
	if page <= 0 {
		page = 1
	}
	pageSize := atoi("page_size")
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}

	up := h.upstream(q.Get("station"))
	rows, total, err := up.LogList(r.Context(), f, page, pageSize)
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}

	items := make([]LogView, 0, len(rows))
	for _, lg := range rows {
		items = append(items, LogView{
			ID: lg.ID, CreatedAt: lg.CreatedAt, ChannelID: lg.ChannelID,
			ChannelName: lg.ChannelName, Username: lg.Username,
			ModelName: lg.ModelName, Content: lg.Content, Other: lg.Other,
		})
	}
	writeJSON(w, http.StatusOK, QueryResult{Items: items, Total: total, Page: page, PageSize: pageSize})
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

- [ ] **Step 5: 运行确认通过**

Run: `cd ops-site && go test ./internal/feature/logaggr/ -v`
Expected: 三个测试全 PASS。

- [ ] **Step 6: Commit**

```bash
git add ops-site/internal/feature/logaggr/types.go ops-site/internal/feature/logaggr/handler.go ops-site/internal/feature/logaggr/handler_test.go
git commit -m "feat(ops-site): logaggr handler——单站点全字段日志查询"
```

---

### Task 4: logaggr feature.go + embed + UI

**Files:**
- Create: `ops-site/internal/feature/logaggr/feature.go`
- Create: `ops-site/internal/feature/logaggr/ui.go`
- Create: `ops-site/internal/feature/logaggr/ui/index.html`

**Interfaces:**
- Consumes: `New`（Task 3）、`shell.Feature`/`shell.Router`/`shell.Deps`、`jobs.Job`。
- Produces: `NewFeature() *Feature` 满足 `shell.Feature`。Task 6 serve.go 注册。

- [ ] **Step 1: 写 ui.go（embed）**

```go
package logaggr

import _ "embed"

//go:embed ui/index.html
var indexHTML []byte
```

- [ ] **Step 2: 写 feature.go**

```go
package logaggr

import (
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 把日志归集薄客户端挂到 /f/logaggr/。
type Feature struct {
	h *Handler
}

// NewFeature 构造 logaggr feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "logaggr" }
func (f *Feature) Title() string { return "日志归集" }

// Mount 挂载 API + 内嵌 UI。pattern 相对于外壳注入的 /f/logaggr 前缀。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	f.h = New(deps.Upstream)
	r.Handle(http.MethodGet, "/api/query", f.h.Query)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
}

// 薄客户端：无后台任务、无本地表。
func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return nil }
```

- [ ] **Step 3: 写 ui/index.html**

参照 `internal/feature/channel/ui/index.html` 的骨架（`ops-shell` body class、引入 `shell-nav.js`、`window.OPS_ACTIVE="logaggr"`、`/api/stations` 站点下拉、`ops-page`/`ops-main` 布局、`esc()` 转义、`OpsUI.toast` 报错）。页面需含：

- 站点下拉（`#station`，加载 `/api/stations`，回退单选项）。
- 过滤表单：类型下拉（全部/充值/消费/管理/系统/错误，value=0/1/2/3/4/5）、时间范围（快捷 today/7d + 自定义 datetime-local 起止）、用户名、模型名、渠道 ID、令牌名、分组、request_id、upstream_request_id、stream_status 输入框，查询按钮。
- 结果表格：列 时间(created_at 格式化)/类型/渠道(channel_name)/用户名/模型/content/other；表格下方分页控件（上一页/下一页 + 第 N 页/共 total 条），基于 `QueryResult.total` 与当前 page/page_size。
- 查询逻辑：`fetch('/f/logaggr/api/query?'+params)`，非 2xx 或含 `error` 字段时 `OpsUI.toast(错误信息, {type:'err'})` 不白屏；空结果显示"无数据"。
- `created_at` 为秒级，渲染用 `new Date(sec*1000).toLocaleString('zh-CN')`。
- 参照 channel 页仅拼接有值的过滤参数到 query string。

（HTML 具体实现在执行时对照 channel 页写就，保持同款 class 与交互；此处不内联全量 HTML 以免与既有样式脱节。）

- [ ] **Step 4: 编译 + 站点起验证 embed**

Run: `cd ops-site && go build ./... && go test ./internal/feature/logaggr/`
Expected: 编译通过、handler 测试仍 PASS（embed 不影响单测）。

- [ ] **Step 5: Commit**

```bash
git add ops-site/internal/feature/logaggr/feature.go ops-site/internal/feature/logaggr/ui.go ops-site/internal/feature/logaggr/ui/index.html
git commit -m "feat(ops-site): logaggr feature 骨架 + 日志归集查询 UI"
```

---

### Task 5: 菜单分组调整（group.go + group_test.go）

需求 1（logdegrade 迁运维）+ 需求 3（移除 maintenance）+ 需求 2（加 logaggr 到监控）的分组映射。

**Files:**
- Modify: `ops-site/internal/shell/server/group.go`
- Test: `ops-site/internal/shell/server/group_test.go`

- [ ] **Step 1: 改 group_test.go 已知 id 清单（先让测试反映目标）**

把 `ids` 改为：移除 `maintenance`、`logdegrade` 保留、新增 `logaggr`：

```go
	ids := []string{
		"chquality", "dashboard", "channel",
		"balance", "logaggr",
		"logdegrade", "sqltpl",
		"modeltest", "alert", "benchmark",
		"portal", "report",
	}
```

追加一条断言：logdegrade 现属运维、logaggr 属监控：

```go
	if groupOf("logdegrade") != groupOps {
		t.Errorf("logdegrade 应属运维组，实际 %q", groupOf("logdegrade"))
	}
	if groupOf("logaggr") != groupMonitor {
		t.Errorf("logaggr 应属监控组，实际 %q", groupOf("logaggr"))
	}
	if groupOf("maintenance") != groupOther {
		t.Errorf("maintenance 已下线，应落其他组，实际 %q", groupOf("maintenance"))
	}
```

- [ ] **Step 2: 运行确认失败**

Run: `cd ops-site && go test ./internal/shell/server/ -run TestFeatureGroupAssignsAll -v`
Expected: FAIL（logdegrade 仍属渠道、logaggr 未登记、maintenance 仍在映射）。

- [ ] **Step 3: 改 group.go 映射**

`featureGroup` map 调整为：

```go
var featureGroup = map[string]string{
	"chquality":  groupChannel,
	"dashboard":  groupChannel,
	"channel":    groupChannel,
	"balance":    groupMonitor,
	"logaggr":    groupMonitor,
	"station":    groupOps,
	"logdegrade": groupOps,
	"sqltpl":     groupOps,
	"modeltest":  groupTest,
	"alert":      groupTest,
	"benchmark":  groupTest,
	"portal":     groupEntry,
	"report":     groupEntry,
}
```

同步改文件顶部注释：把「渠道」组的「降级处置」链路描述去掉，说明日志降级归入运维（规则类设置）、logaggr 归监控。

- [ ] **Step 4: 运行确认通过**

Run: `cd ops-site && go test ./internal/shell/server/ -run TestFeatureGroupAssignsAll -v`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add ops-site/internal/shell/server/group.go ops-site/internal/shell/server/group_test.go
git commit -m "feat(ops-site): 分组调整——日志降级迁运维/日志归集入监控/移除数据维护"
```

---

### Task 6: serve.go 注销 maintenance + 注册 logaggr

**Files:**
- Modify: `ops-site/cmd/ops-site/serve.go`

**Interfaces:**
- Consumes: `logaggr.NewFeature()`（Task 4）。

- [ ] **Step 1: 改 allFeatures()**

在 import 段加 `logaggr` 包导入（路径 `github.com/QuantumNous/new-api/ops-site/internal/feature/logaggr`）。

`allFeatures()` 的「监控」段加入 logaggr、「运维」段注释掉 maintenance：

```go
		// 监控
		balance.NewFeature(),
		logaggr.NewFeature(),
		// 运维
		stationfeat.NewFeature(),
		sqltpl.NewFeature(),
		// maintenance.NewFeature(), // 暂时下线：数据维护操作过于危险，路由不挂载（需求 3）
```

注意：`maintenance` 包 import 若因注释而未使用会编译报错——若 import 仅此一处引用，需一并注释该 import 行（执行时 `go build` 报 unused 时处理）。

- [ ] **Step 2: 编译验证**

Run: `cd ops-site && go build ./...`
Expected: 通过（若报 maintenance import unused，注释掉该 import 再编译）。

- [ ] **Step 3: 启动冒烟——确认 /api/nav 无数据维护、有日志归集**

Run:
```bash
cd ops-site && go vet ./... && echo "vet ok"
```
Expected: vet 通过。（运行期 /api/nav 校验放在 Task 7 全量验证。）

- [ ] **Step 4: Commit**

```bash
git add ops-site/cmd/ops-site/serve.go
git commit -m "feat(ops-site): 注册 logaggr、下线 maintenance 路由"
```

---

### Task 7: 全量验证 + 运行期冒烟

**Files:** 无新增，纯验证。

- [ ] **Step 1: 全量编译 + vet + 测试**

Run:
```bash
cd ops-site && go build ./... && go vet ./... && go test ./...
```
Expected: 全部通过。

- [ ] **Step 2: 运行期校验 /api/nav 分组**

起本地 ops-site（参照仓库既有启动方式/环境变量），请求 `GET /api/nav`，人工确认：

- 「监控」组含 `balance`、`logaggr`（日志归集）。
- 「运维」组含 `logdegrade`（日志降级），不含 `maintenance`。
- 「渠道」组不再含 logdegrade。
- 直接访问 `/f/maintenance/` 返回 404（路由未挂载）。
- 访问 `/f/logaggr/` 返回查询页 HTML。

- [ ] **Step 3: 日志归集端到端冒烟（有可用 station 时）**

在日志归集页选一个数据源站点，设类型=消费、时间范围=today，查询：确认返回日志明细、分页可翻页、切换站点重查生效；构造一个失效 station（错 SK）验证报错 toast 不白屏。

- [ ] **Step 4: 无回归确认**

Run: `cd ops-site && go test ./internal/feature/... ./internal/shell/...`
Expected: 全 PASS，确认 channel/chquality/dashboard/report 等因接口变更补的 fake 存根未破坏原有断言。

- [ ] **Step 5: 最终提交（若前序有未纳入的收尾改动）**

```bash
git add -A ops-site/
git commit -m "test(ops-site): 菜单调整全量验证收尾" || echo "无待提交改动"
```

---

## Self-Review

**1. Spec coverage：**
- 需求 1（logdegrade 迁运维）→ Task 5 ✅
- 需求 2（日志归集：upstream LogList + logaggr feature + UI + 监控组）→ Task 1/2/3/4 + Task 5 分组 ✅
- 需求 3（maintenance 连路由禁用）→ Task 6 注销 + Task 5 移映射 ✅
- 需求 4（不改代码）→ 无 task，符合设计结论 ✅
- 全类型全字段对齐 → Task 1 LogFilter 全字段 + Task 2 编码 + Task 3 解析 ✅
- 单站点切换 → Task 3 handler 按 station 取 upstream ✅
- 不脱敏 → Task 3 content/other 原样映射 ✅

**2. Placeholder scan：** Task 4 Step 3 的 UI 未内联全量 HTML，但给了明确的元素清单、交互契约、参照文件与数据格式，属"对照既有页面写就"的合理指引（HTML 内联会与既有 shell.css/nav 脱节），非占位空话。其余步骤均含完整代码与命令。

**3. Type consistency：**
- `LogFilter` 字段（Task 1）↔ client 编码（Task 2）↔ handler 填充（Task 3）字段名一致。
- `LogList(ctx, LogFilter, page, pageSize) ([]LogRow, int64, error)` 签名在 Task 1/2/3/4 一致。
- 6 个 fake 存根签名与接口一致（Task 1）；logaggr 自己的 `fakeUp`（Task 3）实现全部接口方法。
- `QueryResult`/`LogView` 字段（Task 3 types）↔ handler 构造（Task 3）↔ UI 消费（Task 4）一致。

**4. 实现层检查（锁行为不锁实现）：** 代码块均为测试契约或明确接口实现；UI 任务已改为行为/元素描述而非写死 HTML。分页护栏（default 20 / max 100）是明确业务规则，写死合理。

---

## Execution Handoff

按 `/goal` 指令：采用 **Subagent-Driven** 方式执行，每 task 派新 subagent，task 间 review，直到 Task 1-7 全部完成。


