# 令牌归集（tokenaggr）设计文档

- 日期：2026-07-13
- 模块：ops-site / 监控组 / 令牌归集
- 类型：新增薄客户端 feature（对标日志归集 logaggr）

## 1. 背景与目标

ops-site 需在「监控」菜单下新增「令牌归集」，用于查看各主站下的令牌列表（key 脱敏）。
展示形态与既有「日志归集（logaggr）」一致：顶部选一个主站、只看该站数据、精简表格 + 详情滑窗、支持搜索与额度换算。

非目标（YAGNI）：
- 不做跨主站聚合到一张表（明确选择单站切换）。
- 不做令牌增删改（只读归集）。
- 不代理主站完整 key 端点，ops-site 永不接触未脱敏 key。
- 无本地表、无后台任务。

## 2. 关键决策（已与用户确认）

| 决策点 | 结论 |
|--------|------|
| 多主站展示 | 单站切换，顶部选一个 station，仅看该站（同 logaggr） |
| key 脱敏 | 直接透传主站已脱敏 key（前4 + `**********` + 后4），ops-site 零处理 |
| 展示字段 | 精简表格 + 详情滑窗补全字段 |
| 搜索与额度 | 支持多维搜索 + quota → 人民币换算 |
| 上游接入 | 完全对标 logaggr 薄客户端；REST 优先，代理主站官方端点 |

## 3. 架构与目录

新建 `ops-site/internal/feature/tokenaggr/`：

```
internal/feature/tokenaggr/
  feature.go        — Feature 定义，ID="tokenaggr" Title="令牌归集"，挂 /f/tokenaggr/
  handler.go        — HTTP handler：Query（列表/搜索）、Currency（额度换算配置）
  types.go          — TokenView 展示 DTO、QueryResult 分页响应、状态名映射
  ui.go             — go:embed 内嵌 index.html
  ui/index.html     — 前端单页（表格 + 搜索 + 详情滑窗，仿 logaggr）
  handler_test.go   — handler 单测
```

改动既有文件（最小面）：

- `internal/shell/upstream/upstream.go` — Upstream 接口新增 `TokenList` / `TokenSearch` 方法 + `TokenRow` / `TokenFilter` 结构
- `internal/shell/upstream/client.go` — 实现这两个方法（代理主站 REST，分页抹平）
- `cmd/ops-site/serve.go` — `allFeatures()` 注册 `tokenaggr.NewFeature()`（放「监控」注释下，logaggr 旁）
- `internal/shell/server/group.go` — `featureGroup` 加 `"tokenaggr": groupMonitor`

薄客户端约束：`Jobs()` 返回 nil、`Migrations()` 返回 nil，不持有 SK。

## 4. 数据流

```
浏览器 → GET /f/tokenaggr/api/query?station=cn&keyword=&username=&group=&status=&p=1&page_size=20
       → handler.Query → resolveUpstream(station)
       → 无过滤条件 → up.TokenList（GET /api/token/all）
         有过滤条件 → up.TokenSearch（GET /api/token/all/search）
       → 分页抹平 → TokenView[] → JSON

浏览器 → GET /f/tokenaggr/api/currency?station=cn
       → up.CurrencyConfig（GET /api/status，复用现成方法）→ JSON
```

上游方法选择：keyword/token/username/group/status 任一非零 → `TokenSearch`；否则 → `TokenList`。
两者主站均为 AdminAuth + 已脱敏（`buildMaskedTokenResponsesForAdmin`）。

## 5. 上游接口契约

`internal/shell/upstream/upstream.go` 新增：

```go
// TokenList 走 GET /api/token/all 拉分页令牌（管理员全站视图，key 已脱敏）。
// page 从 1 起。返回该页行 + total 总数。全程官方 REST。
TokenList(ctx context.Context, page, pageSize int) ([]TokenRow, int64, error)

// TokenSearch 走 GET /api/token/all/search 多维搜索令牌（key 已脱敏）。
// 复用分页语义。
TokenSearch(ctx context.Context, f TokenFilter, page, pageSize int) ([]TokenRow, int64, error)

// TokenFilter 承载官方 GET /api/token/all/search 的过滤条件。
// 零值语义：字符串空不过滤；Status=0 不过滤。
type TokenFilter struct {
    Keyword  string // 关键词（令牌名/key 模糊，主站 keyword 参数）
    Username string
    Group    string
    Status   int // 0 不过滤；1启用 2禁用 3过期 4耗尽
}

// TokenRow 是令牌的一行（对应主站 GET /api/token/all 返回的 Token 对象子集，key 已脱敏）。
type TokenRow struct {
    ID                 int64
    Name               string
    Key                string // 主站已脱敏
    Status             int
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
    AllowIps           string // 主站 *string，nil → 空
    Remark             string
    DeptName           string
}
```

`client.go` 实现要点：
- 分页抹平循环，单页上限 100（主站 `GetPageQuery` 硬 cap 100），设 maxPages 保护，同 `ChannelList` / `ErrorLogList` 模式。
- 主站响应为 PageInfo `{items:[...], total, page, page_size}`；`TokenList` / `TokenSearch` 返回该页行 + total（分页由前端翻，抹平仅用于容错单页 cap，与 LogList 一致：按 page/pageSize 单次请求 + total）。
  - 注：`LogList` 是单次请求返回一页 + total（不循环）；`TokenList` / `TokenSearch` 采用相同单次请求语义（前端分页），非全量循环。`ChannelList` 的循环抹平仅用于「取全量」场景，此处不适用。
- `AllowIps` 主站为 `*string`，nil 归一化为空字符串。

主站 token status 常量（已核对 `common/constants.go`）：
`TokenStatusEnabled=1 / TokenStatusDisabled=2 / TokenStatusExpired=3 / TokenStatusExhausted=4`。

## 6. 展示 DTO 与状态映射

`types.go`：

```go
const (
    defaultPageSize = 20
    maxPageSize     = 100
)

// tokenStatusNames 主站 token status → 可读名。
var tokenStatusNames = map[int]string{
    1: "启用", 2: "禁用", 3: "已过期", 4: "已耗尽",
}

// TokenView 是令牌归集表格行的展示 DTO。表格用精简字段预览，
// 详情滑窗消费全量字段。
type TokenView struct {
    ID                 int64  `json:"id"`
    Name               string `json:"name"`
    Key                string `json:"key"`         // 主站已脱敏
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

type QueryResult struct {
    Items    []TokenView `json:"items"`
    Total    int64       `json:"total"`
    Page     int         `json:"page"`
    PageSize int         `json:"page_size"`
}
```

## 7. 前端 index.html（仿 logaggr）

- 顶部：主站下拉切换（station）+ 搜索栏（关键词 / 用户名 / 分组 / 状态下拉）+ 查询按钮。
- 表格精简列：令牌名 · 脱敏 key · 所属用户 · 状态（彩色标签）· 分组 · 已用额度 · 剩余额度 · 过期时间。
- 额度换算：拉 `/api/currency` 得 `quota_per_unit` / `usd_exchange_rate`，把 quota 换算成人民币展示。
  - `UnlimitedQuota=true` 显示「无限」；`ExpiredTime=-1` 显示「永不过期」。
- 详情滑窗：点行展开，补全创建 / 最后访问时间、RPM 限制、模型限制、IP 限制、备注、部门、UnlimitedQuota。
- 分页：底部翻页，page_size 默认 20 上限 100。

## 8. 错误处理

复用 logaggr 既有函数模式：
- `resolveUpstream` 拿不到 station → 502 `invalid_station`。
- 上游 `UpstreamError` → 502 带 msg / code / station。
- 其他 → 500。
- 前端对 502 / 500 显示错误提示，不崩表格。

## 9. 测试（handler_test.go）

对标 logaggr，用 fake upstream（实现 Upstream 接口）做表驱动断言，testify require/assert：
- Query 无过滤 → 走 `TokenList` 分支；有过滤（任一条件）→ 走 `TokenSearch` 分支。
- 分页边界：page<=0 → 1；page_size<=0 → 20；page_size>100 → 100。
- status 名称映射正确（1/2/3/4 → 启用/禁用/已过期/已耗尽；未知 → 未知）。
- station 缺失/无效 → 502 `invalid_station`。
- 上游返回 UpstreamError → 502 透传 code/msg/station。

## 10. 验证方式

- `go build ./...` 通过。
- `go test ./ops-site/internal/feature/tokenaggr/...` 通过。
- 起本地 ops-site，「监控」组出现「令牌归集」，切站可查、搜索生效、key 脱敏、额度换算正确、详情滑窗字段完整。
