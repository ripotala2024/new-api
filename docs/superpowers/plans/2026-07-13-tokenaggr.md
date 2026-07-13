# 令牌归集（tokenaggr）Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** ops-site「监控」组新增「令牌归集」薄客户端，单站切换查看各主站令牌列表（key 脱敏），精简表格 + 详情滑窗 + 搜索 + 额度换算。

**Architecture:** 完全对标现有 logaggr 薄客户端：新建 `internal/feature/tokenaggr/` 五件套 + 测试，代理主站官方 REST（`GET /api/token/all` 与 `/api/token/all/search`，主站侧已脱敏 key），无本地表无后台任务。Upstream 接口新增 `TokenList`/`TokenSearch`，同时补齐 logaggr 测试 fake 的接口实现。

**Tech Stack:** Go 1.22（标准库 net/http + encoding/json）、go:embed 内嵌前端、原生 HTML/JS 单页。

## Global Constraints

- 语言/依赖：仅用标准库，不引入新依赖（对标 logaggr，全程 `encoding/json` + `net/http`）。
- 受保护标识：`github.com/QuantumNous/new-api` module path、QuantumNous 品牌不得改动。
- REST 优先铁律：主站有官方端点必须走 REST，禁止绕过走 SQLExec。令牌数据用 `GET /api/token/all` 及 `/api/token/all/search`。
- ops-site 不接触未脱敏 key：仅透传主站已脱敏 `Key`，不代理任何完整 key 端点。
- 主站 token status 常量（已核对 common/constants.go）：1启用 / 2禁用 / 3过期 / 4耗尽。
- 主站单页上限 100（GetPageQuery 硬 cap）。TokenList/TokenSearch 采用单次请求返回一页 + total（前端翻页），非全量循环抹平。
- 主站搜索参数名：`keyword`（令牌名）/ `token`（密钥）/ `username` / `status`（int）/ `group`。

## File Structure

- `ops-site/internal/shell/upstream/upstream.go` — 修改：接口加 `TokenList`/`TokenSearch`，加 `TokenRow`/`TokenFilter`。
- `ops-site/internal/shell/upstream/client.go` — 修改：实现两方法。
- `ops-site/internal/feature/logaggr/handler_test.go` — 修改：fakeUp 补两方法（否则编译失败）。
- `ops-site/internal/feature/tokenaggr/types.go` — 新建：TokenView / QueryResult / 状态映射。
- `ops-site/internal/feature/tokenaggr/handler.go` — 新建：Query / Currency handler。
- `ops-site/internal/feature/tokenaggr/feature.go` — 新建：Feature 挂载。
- `ops-site/internal/feature/tokenaggr/ui.go` — 新建：go:embed。
- `ops-site/internal/feature/tokenaggr/ui/index.html` — 新建：前端单页。
- `ops-site/internal/feature/tokenaggr/handler_test.go` — 新建：handler 单测。
- `ops-site/cmd/ops-site/serve.go` — 修改：注册 feature。
- `ops-site/internal/shell/server/group.go` — 修改：加监控分组映射。

---

### Task 1: Upstream 接口扩展（TokenRow / TokenFilter / 两方法签名）

**Files:**
- Modify: `ops-site/internal/shell/upstream/upstream.go`

**Interfaces:**
- Produces: `Upstream.TokenList(ctx, page, pageSize) ([]TokenRow, int64, error)`、`Upstream.TokenSearch(ctx, TokenFilter, page, pageSize) ([]TokenRow, int64, error)`、结构体 `TokenRow`、`TokenFilter`。后续 Task 2/3/5/6 依赖这些类型名与字段名。

- [ ] **Step 1: 在 Upstream 接口 REST 方法区加入两方法声明**

在 `upstream.go` 接口 `CurrencyConfig(...)` 声明之后、`GetSqlExecStatus` 之前插入：

```go
	// TokenList 走 GET /api/token/all 拉分页令牌（管理员全站视图，key 已脱敏）。
	// page 从 1 起。返回该页行 + total 总数。全程官方 REST。
	TokenList(ctx context.Context, page, pageSize int) ([]TokenRow, int64, error)
	// TokenSearch 走 GET /api/token/all/search 多维搜索令牌（key 已脱敏）。
	// 复用分页语义（page 从 1 起），返回该页行 + total。
	TokenSearch(ctx context.Context, f TokenFilter, page, pageSize int) ([]TokenRow, int64, error)
```

- [ ] **Step 2: 在 LogFilter 定义之后追加 TokenRow / TokenFilter**

在 `upstream.go` 文件末尾追加：

```go
// TokenRow 是令牌的一行（对应主站 GET /api/token/all 返回的 Token 对象子集，key 已脱敏）。
type TokenRow struct {
	ID                 int64
	Name               string
	Key                string // 主站已脱敏（前4+**********+后4）
	Status             int    // 1启用 2禁用 3过期 4耗尽
	Username           string
	Group              string
	RemainQuota        int64
	UsedQuota          int64
	UnlimitedQuota     bool
	ExpiredTime        int64 // -1 永不过期
	CreatedTime        int64
	AccessedTime       int64
	RPMLimit           int64
	ModelLimitsEnabled bool
	ModelLimits        string
	AllowIps           string // 主站 *string，nil 归一化为空
	Remark             string
	DeptName           string
}

// TokenFilter 承载官方 GET /api/token/all/search 的过滤条件。
// 零值语义：字符串空不过滤；Status=0 不过滤。
type TokenFilter struct {
	Keyword  string // 关键词（令牌名，主站 keyword 参数）
	Token    string // 密钥（主站 token 参数，前缀/精确）
	Username string
	Group    string
	Status   int // 0 不过滤；1启用 2禁用 3过期 4耗尽
}
```

- [ ] **Step 3: 编译验证接口新增（此时 Client/fakeUp 未实现，预期报错）**

Run: `cd ops-site && go build ./internal/shell/upstream/`
Expected: FAIL — `*Client` 未实现 TokenList/TokenSearch（下一 Task 修复）。确认错误指向缺方法即可。

- [ ] **Step 4: 提交**

```bash
git add ops-site/internal/shell/upstream/upstream.go
git commit -m "feat(ops-site): upstream 接口新增令牌列表/搜索契约"
```

---

### Task 2: Client 实现 TokenList / TokenSearch

**Files:**
- Modify: `ops-site/internal/shell/upstream/client.go`

**Interfaces:**
- Consumes: `TokenRow`、`TokenFilter`（Task 1）；既有 `c.do`、`setNonEmpty`、`UpstreamError`。
- Produces: `*Client.TokenList`、`*Client.TokenSearch` 具体实现。

主站 `GET /api/token/all` 与 `/api/token/all/search` 均返回 PageInfo `{items:[Token...], total, page, page_size}`，`c.do` 已剥外层 envelope，`data` 即 PageInfo 本体。Token 对象字段名见 model/token.go：`id/name/key/status/username/group/remain_quota/used_quota/unlimited_quota/expired_time/created_time/accessed_time/rpm_limit/model_limits_enabled/model_limits/allow_ips/remark/dept_name`。`allow_ips` 为 `*string`。

- [ ] **Step 1: 加 tokenListPageSize 常量 + 私有解析结构**

在 client.go 适当位置（如 logListPageSize 常量附近）加：

```go
// tokenListPageSize 是官方 GET /api/token/ 单页上限（主站 GetPageQuery 硬 cap 100）。
const tokenListPageSize = 100
```

- [ ] **Step 2: 实现 TokenList**

在 CurrencyConfig 实现之后插入：

```go
// TokenList 走 GET /api/token/all 拉分页令牌（管理员全站视图，key 已脱敏）。
func (c *Client) TokenList(ctx context.Context, page, pageSize int) ([]TokenRow, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > tokenListPageSize {
		pageSize = tokenListPageSize
	}
	path := fmt.Sprintf("/api/token/all?p=%d&page_size=%d", page, pageSize)
	data, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, 0, err
	}
	return decodeTokenPage(c.station, data)
}
```

- [ ] **Step 3: 实现 TokenSearch**

紧接 TokenList 之后：

```go
// TokenSearch 走 GET /api/token/all/search 多维搜索令牌（key 已脱敏）。
func (c *Client) TokenSearch(ctx context.Context, f TokenFilter, page, pageSize int) ([]TokenRow, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > tokenListPageSize {
		pageSize = tokenListPageSize
	}
	q := url.Values{}
	q.Set("p", strconv.Itoa(page))
	q.Set("page_size", strconv.Itoa(pageSize))
	setNonEmpty(q, "keyword", f.Keyword)
	setNonEmpty(q, "token", f.Token)
	setNonEmpty(q, "username", f.Username)
	setNonEmpty(q, "group", f.Group)
	if f.Status > 0 {
		q.Set("status", strconv.Itoa(f.Status))
	}
	data, err := c.do(ctx, http.MethodGet, "/api/token/all/search?"+q.Encode(), nil)
	if err != nil {
		return nil, 0, err
	}
	return decodeTokenPage(c.station, data)
}
```

- [ ] **Step 4: 实现共享解析 decodeTokenPage**

TokenList/TokenSearch 响应结构一致，解析逻辑复用一处（这是稳定的领域概念：主站令牌 PageInfo 解析），紧接其后：

```go
// decodeTokenPage 解析主站令牌 PageInfo（{items,total}），归一化为 TokenRow。
// allow_ips 主站为 *string，nil 归空。
func decodeTokenPage(station string, data json.RawMessage) ([]TokenRow, int64, error) {
	var pg struct {
		Total int64 `json:"total"`
		Items []struct {
			ID                 int64   `json:"id"`
			Name               string  `json:"name"`
			Key                string  `json:"key"`
			Status             int     `json:"status"`
			Username           string  `json:"username"`
			Group              string  `json:"group"`
			RemainQuota        int64   `json:"remain_quota"`
			UsedQuota          int64   `json:"used_quota"`
			UnlimitedQuota     bool    `json:"unlimited_quota"`
			ExpiredTime        int64   `json:"expired_time"`
			CreatedTime        int64   `json:"created_time"`
			AccessedTime       int64   `json:"accessed_time"`
			RPMLimit           int64   `json:"rpm_limit"`
			ModelLimitsEnabled bool    `json:"model_limits_enabled"`
			ModelLimits        string  `json:"model_limits"`
			AllowIps           *string `json:"allow_ips"`
			Remark             string  `json:"remark"`
			DeptName           string  `json:"dept_name"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &pg); err != nil {
		return nil, 0, &UpstreamError{Station: station, Code: "decode", Msg: err.Error()}
	}
	out := make([]TokenRow, 0, len(pg.Items))
	for _, it := range pg.Items {
		row := TokenRow{
			ID: it.ID, Name: it.Name, Key: it.Key, Status: it.Status,
			Username: it.Username, Group: it.Group,
			RemainQuota: it.RemainQuota, UsedQuota: it.UsedQuota, UnlimitedQuota: it.UnlimitedQuota,
			ExpiredTime: it.ExpiredTime, CreatedTime: it.CreatedTime, AccessedTime: it.AccessedTime,
			RPMLimit: it.RPMLimit, ModelLimitsEnabled: it.ModelLimitsEnabled, ModelLimits: it.ModelLimits,
			Remark: it.Remark, DeptName: it.DeptName,
		}
		if it.AllowIps != nil {
			row.AllowIps = *it.AllowIps
		}
		out = append(out, row)
	}
	return out, pg.Total, nil
}
```

- [ ] **Step 5: 编译验证（此时 logaggr fakeUp 仍缺方法 → 只 build upstream 包）**

Run: `cd ops-site && go build ./internal/shell/upstream/`
Expected: PASS（Client 已满足接口）。

- [ ] **Step 6: 提交**

```bash
git add ops-site/internal/shell/upstream/client.go
git commit -m "feat(ops-site): Client 实现令牌列表/搜索代理主站 REST"
```

---

### Task 3: 补齐 logaggr 测试 fakeUp 接口方法

**Files:**
- Modify: `ops-site/internal/feature/logaggr/handler_test.go`

**Interfaces:**
- Consumes: `upstream.TokenRow`、`upstream.TokenFilter`（Task 1）。

接口新增两方法后，logaggr 的 `fakeUp` 不再满足 `upstream.Upstream`，导致该包测试编译失败。补最小空实现。

- [ ] **Step 1: 给 fakeUp 加两方法**

在 handler_test.go 中 `fakeUp` 的 `SQLQuery` 方法之后追加：

```go
func (f *fakeUp) TokenList(context.Context, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUp) TokenSearch(context.Context, upstream.TokenFilter, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}
```

- [ ] **Step 2: 验证 logaggr 测试恢复编译并通过**

Run: `cd ops-site && go test ./internal/feature/logaggr/`
Expected: PASS（ok）。

- [ ] **Step 3: 提交**

```bash
git add ops-site/internal/feature/logaggr/handler_test.go
git commit -m "test(ops-site): logaggr fake 补齐令牌接口方法"
```

---

### Task 4: tokenaggr types.go（展示 DTO + 状态映射）

**Files:**
- Create: `ops-site/internal/feature/tokenaggr/types.go`

**Interfaces:**
- Produces: `TokenView`、`QueryResult`、`tokenStatusName(int) string`、常量 `defaultPageSize`/`maxPageSize`。Task 5/6 依赖。

- [ ] **Step 1: 写 types.go**

```go
package tokenaggr

// 分页常量。
const (
	defaultPageSize = 20
	maxPageSize     = 100
)

// tokenStatusNames 主站 token status → 可读名。
var tokenStatusNames = map[int]string{
	1: "启用", 2: "禁用", 3: "已过期", 4: "已耗尽",
}

func tokenStatusName(s int) string {
	if n, ok := tokenStatusNames[s]; ok {
		return n
	}
	return "未知"
}

// TokenView 是令牌归集表格行的展示 DTO。表格用精简字段预览，
// 详情滑窗消费全量字段。
type TokenView struct {
	ID                 int64  `json:"id"`
	Name               string `json:"name"`
	Key                string `json:"key"` // 主站已脱敏
	Status             int    `json:"status"`
	StatusName         string `json:"status_name"`
	Username           string `json:"username"`
	Group              string `json:"group"`
	RemainQuota        int64  `json:"remain_quota"`
	UsedQuota          int64  `json:"used_quota"`
	UnlimitedQuota     bool   `json:"unlimited_quota"`
	ExpiredTime        int64  `json:"expired_time"`
	CreatedTime        int64  `json:"created_time"`
	AccessedTime       int64  `json:"accessed_time"`
	RPMLimit           int64  `json:"rpm_limit"`
	ModelLimitsEnabled bool   `json:"model_limits_enabled"`
	ModelLimits        string `json:"model_limits"`
	AllowIps           string `json:"allow_ips"`
	Remark             string `json:"remark"`
	DeptName           string `json:"dept_name"`
}

// QueryResult 是 /api/query 的响应体。
type QueryResult struct {
	Items    []TokenView `json:"items"`
	Total    int64       `json:"total"`
	Page     int         `json:"page"`
	PageSize int         `json:"page_size"`
}
```

- [ ] **Step 2: 编译验证**

Run: `cd ops-site && go build ./internal/feature/tokenaggr/`
Expected: FAIL — 缺 handler/feature/ui（后续 Task）。确认仅报缺符号、types.go 本身无语法错。

- [ ] **Step 3: 提交**

```bash
git add ops-site/internal/feature/tokenaggr/types.go
git commit -m "feat(ops-site): tokenaggr 展示 DTO 与状态映射"
```

---

### Task 5: tokenaggr handler.go（Query / Currency）+ 单测（TDD）

**Files:**
- Create: `ops-site/internal/feature/tokenaggr/handler.go`
- Create: `ops-site/internal/feature/tokenaggr/handler_test.go`

**Interfaces:**
- Consumes: `upstream.Upstream`、`upstream.TokenRow`、`upstream.TokenFilter`、`upstream.UpstreamError`、`upstream.CurrencyConfig`（Task 1/2）；`TokenView`、`QueryResult`、`tokenStatusName`、`defaultPageSize`、`maxPageSize`（Task 4）。
- Produces: `Handler`、`New(func(string) upstream.Upstream) *Handler`、方法 `Query`/`Currency`、`resolveUpstream`。Task 6（feature.go）依赖 `New`、`Query`、`Currency`。

行为契约（本 Task 锁定的行为，不锁实现）：
- Query 无任何过滤参数（keyword/token/username/group/status 全空/0）→ 调 `TokenList`；任一非空 → 调 `TokenSearch` 并把参数装进 `TokenFilter`。
- 分页：`p<=0`→1；`page_size<=0`→20；`page_size>100`→100。
- 每行 `StatusName` 由 `tokenStatusName(status)` 填充。
- station 工厂返回 nil → 502 且响应体含 `invalid_station`，绝不 panic。
- 上游 `*UpstreamError` → 502 带 code/msg/station；其他 error → 500。
- Currency 代理 `CurrencyConfig`，透传 quota_per_unit/usd_exchange_rate。

- [ ] **Step 1: 写 handler_test.go 的 fake + 用例（先失败）**

```go
package tokenaggr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeUp struct {
	listCalled   bool
	searchCalled bool
	gotFilter    upstream.TokenFilter
	gotPage      int
	gotPageSize  int
	rows         []upstream.TokenRow
	total        int64
	err          error
	currency     upstream.CurrencyConfig
	currencyErr  error
}

func (f *fakeUp) TokenList(_ context.Context, page, pageSize int) ([]upstream.TokenRow, int64, error) {
	f.listCalled, f.gotPage, f.gotPageSize = true, page, pageSize
	return f.rows, f.total, f.err
}
func (f *fakeUp) TokenSearch(_ context.Context, flt upstream.TokenFilter, page, pageSize int) ([]upstream.TokenRow, int64, error) {
	f.searchCalled, f.gotFilter, f.gotPage, f.gotPageSize = true, flt, page, pageSize
	return f.rows, f.total, f.err
}
func (f *fakeUp) CurrencyConfig(context.Context) (upstream.CurrencyConfig, error) {
	return f.currency, f.currencyErr
}

// 其余接口方法空实现以满足 upstream.Upstream。
func (f *fakeUp) ChannelList(context.Context) ([]upstream.ChannelRow, error) { return nil, nil }
func (f *fakeUp) DisableChannel(context.Context, int) error                  { return nil }
func (f *fakeUp) EnableChannel(context.Context, int) error                   { return nil }
func (f *fakeUp) DeleteLogs(context.Context, int64) (int64, error)           { return 0, nil }
func (f *fakeUp) ErrorLogList(context.Context, int, int64, int) ([]upstream.LogRow, error) {
	return nil, nil
}
func (f *fakeUp) LogList(context.Context, upstream.LogFilter, int, int) ([]upstream.LogRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUp) LogStat(context.Context, upstream.LogFilter) (upstream.LogStatData, error) {
	return upstream.LogStatData{}, nil
}
func (f *fakeUp) GetSqlExecStatus(context.Context) (upstream.SqlExecStatus, error) {
	return upstream.SqlExecStatus{}, nil
}
func (f *fakeUp) SetSqlExecEnabled(context.Context, bool) error     { return nil }
func (f *fakeUp) SetSqlExecWhitelist(context.Context, string) error { return nil }
func (f *fakeUp) SQLExec(context.Context, string, map[string]any) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}
func (f *fakeUp) SQLQuery(context.Context, string, int) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}

func TestQueryNoFilterUsesList(t *testing.T) {
	fu := &fakeUp{rows: []upstream.TokenRow{{ID: 1, Status: 1, Name: "t1"}}, total: 5}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet, "/f/tokenaggr/api/query?station=cn", nil)
	rec := httptest.NewRecorder()
	h.Query(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.True(t, fu.listCalled)
	assert.False(t, fu.searchCalled)
	var res QueryResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	assert.Equal(t, int64(5), res.Total)
	require.Len(t, res.Items, 1)
	assert.Equal(t, "启用", res.Items[0].StatusName)
}

func TestQueryWithFilterUsesSearch(t *testing.T) {
	fu := &fakeUp{}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet,
		"/f/tokenaggr/api/query?station=cn&keyword=k&username=u&group=g&status=2&p=3&page_size=50", nil)
	rec := httptest.NewRecorder()
	h.Query(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.True(t, fu.searchCalled)
	assert.False(t, fu.listCalled)
	assert.Equal(t, "k", fu.gotFilter.Keyword)
	assert.Equal(t, "u", fu.gotFilter.Username)
	assert.Equal(t, "g", fu.gotFilter.Group)
	assert.Equal(t, 2, fu.gotFilter.Status)
	assert.Equal(t, 3, fu.gotPage)
	assert.Equal(t, 50, fu.gotPageSize)
}

func TestQueryPagingBounds(t *testing.T) {
	fu := &fakeUp{}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet, "/f/tokenaggr/api/query?station=cn&p=0&page_size=999", nil)
	rec := httptest.NewRecorder()
	h.Query(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, 1, fu.gotPage)
	assert.Equal(t, maxPageSize, fu.gotPageSize)
}

func TestCurrencyProxies(t *testing.T) {
	fu := &fakeUp{currency: upstream.CurrencyConfig{QuotaPerUnit: 500000, USDExchangeRate: 6.9}}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet, "/f/tokenaggr/api/currency?station=cn", nil)
	rec := httptest.NewRecorder()
	h.Currency(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var cfg upstream.CurrencyConfig
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &cfg))
	assert.Equal(t, float64(500000), cfg.QuotaPerUnit)
}

func TestInvalidStationReturns502NotPanic(t *testing.T) {
	h := New(func(string) upstream.Upstream { return nil })
	for _, p := range []string{"/f/tokenaggr/api/query?station=bad", "/f/tokenaggr/api/currency?station=bad"} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		rec := httptest.NewRecorder()
		if strings.Contains(p, "currency") {
			h.Currency(rec, req)
		} else {
			h.Query(rec, req)
		}
		require.Equal(t, http.StatusBadGateway, rec.Code)
		assert.Contains(t, rec.Body.String(), "invalid_station")
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/feature/tokenaggr/ -run TestQuery -v`
Expected: FAIL — `New`/`Query`/`Currency` 未定义（handler.go 未建）。

- [ ] **Step 3: 写 handler.go**

```go
package tokenaggr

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

// New 构造 tokenaggr handler。
func New(up func(stationID string) upstream.Upstream) *Handler {
	return &Handler{upstream: up}
}

// Query GET /f/tokenaggr/api/query?station=cn&keyword=&token=&username=&group=&status=&p=&page_size=
// 无过滤走 TokenList，有过滤走 TokenSearch，代理主站官方 REST（key 已脱敏）。
func (h *Handler) Query(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := upstream.TokenFilter{
		Keyword:  q.Get("keyword"),
		Token:    q.Get("token"),
		Username: q.Get("username"),
		Group:    q.Get("group"),
	}
	if s, _ := strconv.Atoi(q.Get("status")); s > 0 {
		f.Status = s
	}
	page, _ := strconv.Atoi(q.Get("p"))
	if page <= 0 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(q.Get("page_size"))
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}

	up := h.resolveUpstream(w, q.Get("station"))
	if up == nil {
		return
	}

	var (
		rows  []upstream.TokenRow
		total int64
		err   error
	)
	if tokenFilterEmpty(f) {
		rows, total, err = up.TokenList(r.Context(), page, pageSize)
	} else {
		rows, total, err = up.TokenSearch(r.Context(), f, page, pageSize)
	}
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}

	items := make([]TokenView, 0, len(rows))
	for _, t := range rows {
		items = append(items, TokenView{
			ID: t.ID, Name: t.Name, Key: t.Key, Status: t.Status, StatusName: tokenStatusName(t.Status),
			Username: t.Username, Group: t.Group,
			RemainQuota: t.RemainQuota, UsedQuota: t.UsedQuota, UnlimitedQuota: t.UnlimitedQuota,
			ExpiredTime: t.ExpiredTime, CreatedTime: t.CreatedTime, AccessedTime: t.AccessedTime,
			RPMLimit: t.RPMLimit, ModelLimitsEnabled: t.ModelLimitsEnabled, ModelLimits: t.ModelLimits,
			AllowIps: t.AllowIps, Remark: t.Remark, DeptName: t.DeptName,
		})
	}
	writeJSON(w, http.StatusOK, QueryResult{Items: items, Total: total, Page: page, PageSize: pageSize})
}

// tokenFilterEmpty 判断是否无任何过滤条件（决定走 List 还是 Search）。
func tokenFilterEmpty(f upstream.TokenFilter) bool {
	return f.Keyword == "" && f.Token == "" && f.Username == "" && f.Group == "" && f.Status == 0
}

// Currency GET /f/tokenaggr/api/currency?station=xxx 代理主站计费展示配置。
func (h *Handler) Currency(w http.ResponseWriter, r *http.Request) {
	up := h.resolveUpstream(w, r.URL.Query().Get("station"))
	if up == nil {
		return
	}
	cfg, err := up.CurrencyConfig(r.Context())
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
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

// resolveUpstream 按 station 取上游客户端；无效时写 502 并返回 nil。
// 调用方必须在返回 nil 时立即 return，避免对 nil 上游解引用 panic。
func (h *Handler) resolveUpstream(w http.ResponseWriter, station string) upstream.Upstream {
	up := h.upstream(station)
	if up == nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"error":   "station not found or not configured",
			"code":    "invalid_station",
			"station": station,
		})
		return nil
	}
	return up
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `cd ops-site && go test ./internal/feature/tokenaggr/ -v`
Expected: PASS（所有用例 ok）。

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/tokenaggr/handler.go ops-site/internal/feature/tokenaggr/handler_test.go
git commit -m "feat(ops-site): tokenaggr handler 查询/搜索/额度 + 单测"
```

---

### Task 6: tokenaggr feature.go + ui.go + index.html

**Files:**
- Create: `ops-site/internal/feature/tokenaggr/feature.go`
- Create: `ops-site/internal/feature/tokenaggr/ui.go`
- Create: `ops-site/internal/feature/tokenaggr/ui/index.html`

**Interfaces:**
- Consumes: `New`、`Query`、`Currency`（Task 5）；`shell.Router`、`shell.Deps`、`shell.Feature`、`jobs.Job`（既有）。
- Produces: `NewFeature() *Feature` 满足 `shell.Feature`。Task 7（serve.go）依赖 `NewFeature`。

- [ ] **Step 1: 写 ui.go**

```go
package tokenaggr

import _ "embed"

//go:embed ui/index.html
var indexHTML []byte
```

- [ ] **Step 2: 写 feature.go**

对标 logaggr/feature.go，挂两个 API + 内嵌 UI：

```go
package tokenaggr

import (
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 把令牌归集薄客户端挂到 /f/tokenaggr/。
type Feature struct {
	h *Handler
}

// NewFeature 构造 tokenaggr feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "tokenaggr" }
func (f *Feature) Title() string { return "令牌归集" }

// Mount 挂载 API + 内嵌 UI。pattern 相对于外壳注入的 /f/tokenaggr 前缀。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	f.h = New(deps.Upstream)
	r.Handle(http.MethodGet, "/api/query", f.h.Query)
	r.Handle(http.MethodGet, "/api/currency", f.h.Currency)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
}

// 薄客户端：无后台任务、无本地表。
func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return nil }
```

- [ ] **Step 3: 写 index.html（对照 logaggr/ui/index.html 复用样式与骨架）**

先读参照文件：`ops-site/internal/feature/logaggr/ui/index.html`。复用它的整体 CSS、station 下拉、表格/滑窗/分页交互骨架，仅替换字段与端点。行为契约（必须实现，实现方式对照 logaggr）：

- 顶部控件：station 下拉（复用 logaggr 取 station 列表的方式）；搜索栏输入 keyword、username、group，status 下拉（选项：全部=空 / 1启用 / 2禁用 / 3已过期 / 4已耗尽）；查询按钮。
- 数据请求：`GET api/query?station=<station>&keyword=&username=&group=&status=&p=<page>&page_size=<size>`，`page_size` 默认 20。空参数不必强制省略（后端已处理），但 status=空 时不要传 `status=0`。
- 额度换算：页面加载与切站时 `GET api/currency?station=<station>` 得 `quota_per_unit`/`usd_exchange_rate`，人民币金额 = quota / quota_per_unit * usd_exchange_rate，保留 2 位小数；换算配置缺失时回退直接显示原始 quota 数值。
- 表格精简列（用 `items[].*` 字段）：令牌名(name) · 脱敏key(key，等宽字体) · 所属用户(username) · 状态(status_name，按 status 上色：1绿/2灰/3橙/4红) · 分组(group) · 已用额度(used_quota 换算) · 剩余额度(unlimited_quota=true 显示「无限」，否则 remain_quota 换算) · 过期时间(expired_time=-1 显示「永不过期」，否则 Unix 秒转本地时间)。
- 详情滑窗：点行展开，补全 创建时间(created_time)、最后访问(accessed_time；0 显示「从未」)、RPM限制(rpm_limit；0 显示「不限」)、模型限制(model_limits_enabled ? model_limits : 「未启用」)、IP限制(allow_ips；空显示「不限」)、备注(remark)、部门(dept_name)、是否无限额度(unlimited_quota)。
- 分页：底部翻页，展示 total；上一页/下一页按边界禁用。
- 错误处理：响应非 2xx 或含 `error` 字段时，表格区显示错误文案（含 station），不留空白崩溃。
- 所有面向用户文案用中文（ops-site 既有约定，非 i18next 体系，对照 logaggr 直接写中文字符串）。

- [ ] **Step 4: 编译验证整包**

Run: `cd ops-site && go build ./internal/feature/tokenaggr/`
Expected: PASS。

- [ ] **Step 5: 运行 tokenaggr 测试确认仍通过**

Run: `cd ops-site && go test ./internal/feature/tokenaggr/`
Expected: PASS。

- [ ] **Step 6: 提交**

```bash
git add ops-site/internal/feature/tokenaggr/feature.go ops-site/internal/feature/tokenaggr/ui.go ops-site/internal/feature/tokenaggr/ui/index.html
git commit -m "feat(ops-site): tokenaggr feature 挂载 + 前端页面"
```

---

### Task 7: 注册 feature + 菜单分组

**Files:**
- Modify: `ops-site/cmd/ops-site/serve.go`
- Modify: `ops-site/internal/shell/server/group.go`

**Interfaces:**
- Consumes: `tokenaggr.NewFeature`（Task 6）。

- [ ] **Step 1: serve.go 加 import**

在 import 块 logaggr 那一行下方加：

```go
	"github.com/QuantumNous/new-api/ops-site/internal/feature/tokenaggr"
```

- [ ] **Step 2: serve.go allFeatures 注册（「监控」组内 logaggr 旁）**

把「监控」区块改为：

```go
		// 监控
		logaggr.NewFeature(),
		tokenaggr.NewFeature(),
```

- [ ] **Step 3: group.go featureGroup 加映射**

在 `featureGroup` map 中 `"logaggr": groupMonitor,` 一行下方加：

```go
	"tokenaggr":  groupMonitor,
```

- [ ] **Step 4: 编译整个 ops-site**

Run: `cd ops-site && go build ./...`
Expected: PASS。

- [ ] **Step 5: 跑全量测试**

Run: `cd ops-site && go test ./...`
Expected: PASS（logaggr、tokenaggr 及其余包 ok）。

- [ ] **Step 6: 提交**

```bash
git add ops-site/cmd/ops-site/serve.go ops-site/internal/shell/server/group.go
git commit -m "feat(ops-site): 注册令牌归集并归入监控菜单组"
```

---

### Task 8: 端到端手工验证

**Files:** 无（运行验证）。

- [ ] **Step 1: 本地起 ops-site**

按项目既有方式启动 ops-site（参照 dev-stack）。

- [ ] **Step 2: 逐项核对**

- 侧栏「监控」组出现「令牌归集」。
- 顶部切换 station，表格加载对应主站令牌。
- key 显示为脱敏形态（前4+**********+后4），无完整 key 泄漏。
- 搜索（令牌名/用户名/分组/状态）生效，命中走 search 端点。
- 额度换算成人民币，无限额度/永不过期正确显示。
- 点行弹详情滑窗，字段完整。
- 分页翻页正确，total 正确。
- 切到无效 station 或上游异常时页面显示错误提示、不白屏。

- [ ] **Step 3: 记录验证结果**

若全部通过，本 plan 完成；若有偏差，回到对应 Task 修复。

---

## Self-Review

**1. Spec coverage：**
- 单站切换 → Task 6 前端 station 下拉 ✅
- 透传主站脱敏 key → Task 2 decodeTokenPage 直取 key + Task 6 展示 ✅
- 精简表格 + 详情滑窗 → Task 6 ✅
- 搜索 + 额度换算 → Task 2 TokenSearch / Task 5 分流 / Task 6 currency ✅
- 监控菜单 → Task 7 ✅
- REST 优先、不接触未脱敏 key、无本地表 → Task 1/2/6 约束 ✅
- 状态映射 1/2/3/4 → Task 4 ✅
- logaggr 测试不被接口扩展打断 → Task 3 ✅

**2. Placeholder scan：** 无 TBD/TODO；前端 index.html 以行为契约 + 参照文件方式给出（1173 行样式不宜全量复制，属"锁行为不锁实现"），其余代码步骤均含完整代码。

**3. Type consistency：** `TokenRow`/`TokenFilter`/`TokenView` 字段名跨 Task 1/2/4/5 一致；`New`/`Query`/`Currency`/`NewFeature` 命名跨 Task 5/6/7 一致；主站 JSON tag（remain_quota/used_quota/expired_time/allow_ips 等）对齐 model/token.go。

**4. 实现层检查：** handler 分流逻辑、分页边界、状态上色以行为描述给出；client 代理路径与解析为具体代码（属接口契约与主站协议对接，需写死字段名）。前端交互全部行为化。

---

**依赖顺序：** Task 1 → 2 → 3（3 依赖 1 的类型）；4 独立可并行；5 依赖 2+4；6 依赖 5；7 依赖 6；8 最后。建议串行执行。








