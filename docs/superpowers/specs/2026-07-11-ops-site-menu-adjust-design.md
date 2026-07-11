# ops-site 菜单调整 设计文档

- 日期：2026-07-11
- 状态：待评审（Design Approved，待写实施计划）
- 范围：ops-site 侧栏菜单结构调整 + 新增日志归集查询页

---

## 1. 背景与目标

对 ops-site 侧栏菜单做四项调整：

1. **日志降级迁组**：`logdegrade` 属规则类设置，从「渠道」组移到「运维」组。
2. **新增日志归集**：「监控」组加一个日志归集菜单，向各数据源主站实时查询日志，过滤条件与 new-api 官方日志页对齐。
3. **数据维护隐藏**：`maintenance`（数据维护）操作过于危险，暂时隐藏（连路由一起禁用）。
4. **渠道页"老版对接"核查**：经评估，无需改代码（见 §5）。

### 与已有文档的区分

`docs/superpowers/specs/2026-07-04-multi-site-log-centralization-design.md` 是**数据管道级**日志中心化（Vector + ClickHouse + Metabase，用于离线账单聚合与分析），与本设计**互不相关**。本设计的日志归集是 ops-site 内的**实时 REST 查询页**：运维人员在一个页面切换数据源主站、按官方过滤条件即时拉取日志明细，免去逐个登录各主站后台。

---

## 2. 需求处置总览

| 需求 | 处置 | 涉及文件 |
|------|------|---------|
| 1 日志降级迁运维组 | 改分组映射 | `group.go`、`group_test.go` |
| 2 新增日志归集菜单 | 新 feature + upstream 扩展 | 新建 `logaggr/*`、`upstream.go`、`client.go`、`serve.go`、`group.go`、`group_test.go` |
| 3 数据维护隐藏 | serve.go 注销 + 清映射 | `serve.go`、`group.go`、`group_test.go` |
| 4 渠道页老版对接 | 不改代码（配置问题） | 无 |

调整后各分组构成：

- **渠道**：chquality、dashboard、channel
- **监控**：balance、logaggr（新增）
- **运维**：station、sqltpl、logdegrade（迁入）（maintenance 移除）
- **测试**：modeltest、alert、benchmark
- **入口**：portal、report

---

## 3. 需求 1、3：菜单结构调整

### 需求 1 — logdegrade 迁运维组

`internal/shell/server/group.go` 的 `featureGroup` 映射：

```go
"logdegrade": groupOps,  // 原 groupChannel
```

同步更新文件顶部「渠道」组注释（去掉「降级处置」链路描述）。

### 需求 3 — maintenance 连路由禁用

1. `cmd/ops-site/serve.go` 的 `allFeatures()` 注销 `maintenance.NewFeature()`：保留为注释行，方便日后恢复。因 feature 不再注册，`/f/maintenance/` 路由不挂载，直接访问返回 404。
2. `group.go` 移除 `"maintenance": groupOps` 映射项。

### 测试同步

`group_test.go` 的 `TestFeatureGroupAssignsAll` 遍历已知 feature id 断言均有分组归属。已知 id 清单需：移除 `maintenance`、加入 `logaggr`。分组顺序断言（`groupChannel < groupMonitor < groupOps < ...`）不变。

---

## 4. 需求 2：日志归集 feature（logaggr）

### 4.1 架构

薄客户端模式，与 `channel` feature 同构：无本地表、无后台任务，纯代理到数据源主站官方 `GET /api/log/`。

```
internal/feature/logaggr/
  feature.go     — 实现 shell.Feature，挂 /f/logaggr/
  handler.go     — Query 处理器：解析过滤参数 → upstream.LogList → 分页返回
  types.go       — LogView（返回前端的日志行视图）+ 类型标签映射
  ui.go / embed  — 内嵌 UI（复用 channel 的 embed 模式）
  ui/index.html  — 站点选择器 + 全字段过滤表单 + 分页表格
  handler_test.go / types_test.go
```

`feature.go` 骨架同 `channel`：`ID()="logaggr"`、`Title()="日志归集"`、`Mount` 注册 `/api/query` + `/` UI，`Jobs()`/`Migrations()` 返回 nil。`NewFeature()` 加入 `serve.go` 的 `allFeatures()`「监控」段（balance 之后）。

### 4.2 查询模式

**单站点切换**：页面顶部一个站点下拉（复用 `/api/stations`），选一个站点查一个。不做跨站点合并查询——分页、排序、部分站点失败降级的复杂度不值当，且运维排障通常是针对某个具体站点。"归集"体现在：一个页面切站点即可查全部，免去逐个登录各主站后台。

### 4.3 upstream 扩展（关键）

现有 `ErrorLogList` 仅支持 `type=5 + channel + startSec + limit` 且做全量分页抹平，语义窄。需求要全类型全字段对齐，故**新增**通用方法，不改 `ErrorLogList`（保持 channel/chquality 现有调用不受影响）。

`internal/shell/upstream/upstream.go` 接口新增：

```go
// LogFilter 承载官方 GET /api/log/ 的过滤条件。
// 零值语义：Type=0 表示全部类型；字符串空表示不过滤；时间戳 0 表示不设边界；ChannelID=0 不按渠道过滤。
type LogFilter struct {
    Type              int    // 官方 type：0全部 1充值 2消费 3管理 4系统 5错误
    StartSec          int64  // 秒级时间范围下限（start_timestamp）
    EndSec            int64  // 秒级时间范围上限（end_timestamp）
    Username          string
    TokenName         string
    ModelName         string
    ChannelID         int
    Group             string
    RequestID         string
    UpstreamRequestID string
    StreamStatus      string
}

// LogList 走 GET /api/log/ 拉分页日志。page 从 1 起，pageSize 单页条数。
// 返回该页日志行 + total 总数（供前端分页）。全程官方 REST。
LogList(ctx context.Context, f LogFilter, page, pageSize int) ([]LogRow, int64, error)
```

`LogRow` 复用现有结构（id/created_at/channel/username/model/content/other），字段够用。

`client.go` 实现要点：

- 用 `net/url` 的 `url.Values` 编码查询参数，**仅拼接非零字段**，避免手拼字符串与注入风险。
- **返回单页 + total**，不做全量抹平——日志归集是人工翻页浏览，一次不该拉几千条。
- 解析官方 PageInfo 的 `total` 字段（现有 `ErrorLogList` 只解析 `items`，需补 total）。
- 遵循项目 JSON 铁律：本包现用标准 `encoding/json`（`client.go` 既有），保持一致；注意 ops-site 是独立子模块，沿用其既有约定，不引入主站 `common.*`。

### 4.4 数据流

```
前端过滤表单
  → GET /f/logaggr/api/query?station=cn&type=2&username=x&model_name=y&p=1&page_size=20
  → handler 解析参数为 LogFilter + page/pageSize
  → upstream(station).LogList(ctx, filter, page, pageSize)
  → 主站 GET /api/log/?...（AdminAuth，走 station 配置的 admin SK）
  → 返回 {items:[LogView...], total, page, page_size}
```

`page_size` 后端设默认（如 20）与上限（如 100）护栏，防止前端传超大值拖垮主站。

### 4.5 错误处理

复用 channel 的 `writeUpstreamErr`：上游 `*UpstreamError` → 502 带 `{station, code, msg}`；其他 → 500。前端捕获并展示错误提示（哪个 station 失败、原因），不白屏。

### 4.6 前端

- 站点选择器：复用 `/api/stations`，与 channel 页一致的加载/回退逻辑。
- 过滤表单：类型下拉（全部/充值/消费/管理/系统/错误）、时间范围（快捷 today/7d/自定义）、用户名、模型名、渠道 ID、令牌名、分组、request_id、upstream_request_id、stream_status 输入。
- 分页表格：展示 created_at、类型、站点渠道、用户名、模型、content/other 明细。翻页控件基于 total。
- **不脱敏**：ops-site 是内部运维平台且已鉴权，content/other 原样展示，与 new-api 官方日志页一致（符合"查询条件跟 new-api 一致"）。
- i18n：ops-site 为纯中文内部平台，不涉及 i18next。

### 4.7 测试

- **handler**（fake upstream）：参数解析（空参→全部类型、type 映射、分页默认/上限护栏）、上游错误透传为 502。testify + 表驱动 + 确切值断言。
- **upstream client**（httptest mock 主站）：LogFilter → 查询串编码正确（仅含非零字段）、total 解析、分页边界。
- **group_test**：见 §3。

---

## 5. 需求 4：渠道页"老版对接"评估结论

### 现状

三个渠道相关页面的数据来源：

- 「渠道管理」(channel)：最近已迁官方 REST（`ChannelList` + `ErrorLogList`）。
- 「渠道健康总览」(dashboard)：走 `SQLExec`（6 个模板：kpi_summary、rank、trend_daily、user_list、channel_counts、error_count_by_channel）。
- 「渠道质量中心」(chquality)：读 ops-site 本地聚合表 + 远端聚合。

### 结论：无需迁移

dashboard 的 SQLExec 模板**全是聚合类**（汇总、多维排行、按天趋势序列）。`upstream.go` 开头注释明确：**聚合统计、多维排行、趋势序列这类官方 REST 无对应端点的场景，本就应走 SQLExec，不算绕过**。官方 `/api/log/` 只能拉明细日志行，无法做 GROUP BY 聚合。chquality 本地聚合部分压根不经 upstream。

因此 dashboard/chquality 的 sql-exec **是设计上必须如此**，非历史遗留"老版对接"。channel 能迁，是因为它只需渠道列表 + 错误明细，恰好有官方端点。**需求 4 从本次代码范围移除。**

### 配套说明：sql-exec 在目标主站如何开启

（用户追问，记录备查——均为**目标数据源主站**侧配置，非 ops-site）

1. **功能开关**（`setting/system_setting/sql_exec.go`，默认关，动态同步）：
   - `SqlExecEnabled` — 模板 exec 总开关（`/api/sql/exec`），改主站系统设置对应 option 为 `true`，无需重启（`SyncSqlExecEnabled` 由 `updateOptionMap` 调用）。
   - `SqlQueryPassthroughEnabled` — 裸 SELECT 直发（`/api/sql/query`）开关，prod 默认关。
2. **访问控制**：`/api/sql` 路由组挂 `AdminAuth()` + `SqlIPWhitelist()`。ops-site 用的令牌须为 admin，且 ops-site 出口 IP 在主站 SQL IP 白名单内。
3. **模板注册**：`/api/sql/exec` 只认已注册且启用的模板。dashboard/chquality 依赖的模板名须在目标主站预建并 `ToggleSqlTemplate` 启用。

---

## 6. 交付物清单（实现阶段产出）

- `internal/shell/server/group.go`：logdegrade 迁组、移除 maintenance、加入 logaggr。
- `internal/shell/server/group_test.go`：已知 id 清单同步。
- `cmd/ops-site/serve.go`：注销 maintenance、注册 logaggr。
- `internal/shell/upstream/upstream.go`：`LogFilter` 类型 + `LogList` 接口方法。
- `internal/shell/upstream/client.go`：`LogList` 实现（url.Values 编码、单页 + total）。
- `internal/shell/upstream/client_test.go`：LogList 编码/分页/total 测试。
- `internal/feature/logaggr/`：feature.go、handler.go、types.go、ui.go、embed、ui/index.html + 测试。

需求 4 无代码交付物。

---

## 7. 未决/需确认

- 官方 `GET /api/log/` 的 PageInfo 返回结构中 `total` 字段名与层级，实现前须实读 new-api `common.GetPageQuery`/`PageInfo` 与 `controller/log.go` 确认（本设计假定为顶层 `total`，`items` 为数组）。
- `page_size` 默认值/上限（暂定 20/100），实现时与现有页面（channel window 等）习惯对齐。
