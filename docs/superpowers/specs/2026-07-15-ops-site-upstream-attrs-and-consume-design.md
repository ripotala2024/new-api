# ops-site 上游站点属性扩展 + 余额监控真实消耗接入 · 设计文档

- 日期：2026-07-15
- 范围：ops-site 数据源设置（上游站点）+ 余额监控页
- 类型：Tier 2 维护性增强（跨后端数据模型 / 采集 job / API / 内嵌 HTML 前端两页）

## 1. 背景与目标

数据源设置里的「上游站点」需新增两个属性；余额监控页的「今日消耗」需从上游站点真实拉取，并扩展为四个消耗字段。

需求拆解：

1. 上游站点新增参数：
   - **重点渠道**：布尔标记，UI 层表现为标星（★），并支持「标星置顶」排序。
   - **站点类型**：默认 `new-api`，另预留 `sub2api` / `rpa` 两种（本期先落字段 + UI 可选，采集逻辑只实现 new-api）。
2. 余额监控页消耗字段：展示 **今日消耗 / 近7日消耗 / 本月消耗 / 总消耗** 四列，数据从上游站点真实接口拉取。
3. 移除监控页的「近7次趋势」小柱图与展开行的「余额趋势」SVG 曲线；展开行整体去掉。

## 2. 现状盘点（探索结论）

- 上游站点模型 `UpstreamTarget`（表 `ds_upstream_targets`）字段：Name/BaseURL/SK/Threshold/Enabled/UserID/联系人/开票。SK 加密落库。
- 现有「今日消耗」实现：`PollJob` 每 5min 轮询上游 `/api/user/self` 拿余额，`DailyJob` 每小时把当日余额 history 聚合进 `ds_upstream_daily`，用 `ComputeConsume` 按余额下降差分推算消耗。**缺陷**：充值/退款污染差分结果；受采集覆盖度影响；无「总消耗」概念；近7日/本月无法追溯。
- 前端为内嵌 HTML（非 React）：`internal/feature/datasource/ui/upstream.html`（站点设置）、`ui/monitor.html`（余额监控页）。经 `ui.go` embed。

### 上游 new-api 真实消耗接口契约（已用代码图谱核验）

| 接口 | 鉴权 | 返回 | 用途 |
|------|------|------|------|
| `GET /api/data/self?start_timestamp=&end_timestamp=` | UserAuth（普通 SK 即可，`c.GetInt("id")` 取 SK 用户身份） | `data: []QuotaData`，按天+模型聚合，`quota` 为内部单位 | 今日/近7日/本月消耗 |
| `GET /api/user/self` | UserAuth | `data.used_quota` 累计消耗（内部单位） | 总消耗 |

关键约束：
- `/api/data/self` 单次请求**时间跨度硬性 ≤ 1 个月**（`end - start > 2592000` 直接拒绝）。30 天窗口刚好覆盖今日/近7日/本月，单次请求即可。
- 内部单位换算：`quotaPerUnit = 500000`（500000 = 1 USD），与现有 `balance_job.go` 常量一致。
- `QuotaData.CreatedAt` 为按天时间戳；同一天可能有多条（按 model 分组），需在采集侧按天再合并。
- ops-site 存的是「只读余额权限」SK。`/api/data/self`、`/api/user/self` 均为 UserAuth，普通 SK 可访问，**无需退回 AdminAuth 的 `/api/log/stat`**。

> 鉴权头与 `balance_job.go` 的 `QueryBalance` 完全同款：`Authorization: {sk}`（无 Bearer 前缀）+ `New-Api-User: {userID}`。

## 3. 方案选型

消耗数据采集与存储采用**方案 B：按天明细表 + 总消耗快照表**（用户已确认）。

- 后台定时拉取 + 本地缓存（用户已确认），List 只读本地，前端秒开、不受单站点慢拖累。
- 一份按天明细推导所有时间窗口，口径统一；未来加任意区间零成本；可追溯。
- 与项目现有 `ds_upstream_daily` 的「幂等 upsert + 保留 N 天清理」范式同构，复用度最高。

被否决：
- 方案 A（存算好的 4 个数）：滚动窗口 + 跨月边界固化，扩展成本高。
- 方案 C（打开页面实时并发拉取）：站点多时慢、单站点超时拖累整页，与「后台缓存」选择冲突。

## 4. 数据模型设计

### 4.1 `ds_upstream_targets` 扩展两列

```
star_marked  INTEGER  DEFAULT 0        -- 重点渠道，1=标星
site_type    TEXT     DEFAULT 'new-api'-- 站点类型：new-api / sub2api / rpa
```

`UpstreamTarget` 结构体新增：

```go
StarMarked bool   // 重点渠道
SiteType   string // 站点类型，默认 "new-api"
```

迁移：沿用 `model/main.go` / ops-site 现有 `ALTER TABLE ... ADD COLUMN` 范式，三库兼容。存量行由默认值补齐（`star_marked=0`、`site_type='new-api'`），向后兼容。

### 4.2 新表 `ds_upstream_daily_consume`（按天消耗明细）

```
target_id   INTEGER  NOT NULL
date        TEXT     NOT NULL          -- 本地时区 YYYY-MM-DD
quota_usd   REAL     NOT NULL          -- 当天消耗 USD = 上游当天 sum(quota) / 500000
updated_at  INTEGER  NOT NULL          -- 秒级 unix
PRIMARY KEY (target_id, date)
```

- 幂等 upsert（`ON CONFLICT(target_id, date) DO UPDATE`），与 `ds_upstream_daily` 同构。
- 今日/近7日/本月三窗口均由此表按日期区间聚合。

### 4.3 新表 `ds_upstream_consume_total`（总消耗快照）

```
target_id   INTEGER  PRIMARY KEY
total_usd   REAL     NOT NULL          -- used_quota / 500000
checked_at  INTEGER  NOT NULL
```

单行快照，存最近一次 `/api/user/self` 的 used_quota。

### 4.4 保留窗口

`ds_upstream_daily_consume` 保留窗口必须 ≥ 当月最大天数（本月消耗要跨到月初）。定为 **35 天**（覆盖本月 + 缓冲）。以独立常量 `consumeRetentionDays = 35` 表达，不复用余额 history 的 `defaultRetentionDays = 7`。

## 5. 采集 Job 设计

新增 `ConsumeJob`（建议新文件 `internal/feature/datasource/consume_job.go`，与 `balance_job.go` 并列）。

- 频率：跟随余额轮询节奏（现有 5min）。
- 遍历 enabled 且 `site_type == "new-api"` 的 target；其余类型跳过（预留，不报错、不写空数据）。
- 每站点两次上游调用：

```
① GET /api/data/self?start_timestamp=<今天00:00 - 30天>&end_timestamp=<now>
   → 返回按天 QuotaData（可能多条/天，按 model 分组）
   → 按 date 合并 sum(quota) → /500000 → 逐天 UpsertDailyConsume
② GET /api/user/self
   → used_quota / 500000 → UpsertConsumeTotal
```

- 故障隔离：单站点失败仅记 slog.Warn 跳过，不影响其余（对照 `pollTarget` 范式）。
- 复用常量：`quotaPerUnit`、`maxRawQuota`、`maxResponseBodySize` 与鉴权头逻辑。
- 清理：`ds_upstream_daily_consume` 挂到现有 `DailyJob`（或 ConsumeJob 自带）按 `consumeRetentionDays=35` 清理过期行。
- 新增站点后即时采集：可复用 `PollByID` 同款「Create 成功后 go 触发单站点即时采集」模式，让新站点不必干等一个周期。

### 上游查询函数

新增 `queryConsumeFunc`（签名类似 `QueryBalance`）：

```go
// QueryDailyConsume 拉 /api/data/self 按天消耗（USD/天），跨度 ≤ 30 天。
func QueryDailyConsume(ctx, baseURL, sk string, userID int64, start, end int64) ([]DayConsume, error)
// QueryTotalConsume 拉 /api/user/self 的 used_quota（USD）。
func QueryTotalConsume(ctx, baseURL, sk string, userID int64) (float64, error)
```

`DayConsume{Date string; QuotaUSD float64}`。解析防御：负值/超 `maxRawQuota` 拒绝，`success=false` 报错，`LimitReader` 限流。

## 6. API 设计

### 6.1 List 行视图 `upstreamTargetView` 扩展

```go
StarMarked    bool    `json:"star_marked"`
SiteType      string  `json:"site_type"`
TodayConsumed float64 `json:"today_consumed"`  // 改读 daily_consume 今日聚合
Last7Consumed float64 `json:"last7_consumed"`  // 新增
MonthConsumed float64 `json:"month_consumed"`  // 新增
TotalConsumed float64 `json:"total_consumed"`  // 新增，读 total 表
// Trend []float64 —— 移除
```

`buildTargetView`：
- 今日/近7日/本月：一次 `ConsumeWindowSince(target, min(本月1号, today-6))` 拿区间明细，内存内按三窗累加（减少查询次数）。
- 总消耗：读 `ds_upstream_consume_total`。
- 移除原 `UpstreamDailySince` 余额差分那路取今日消耗的逻辑；移除 `Trend`（近7次余额）组装。

### 6.2 入参 `upstreamTargetReq` 扩展

```go
StarMarked bool   `json:"star_marked"`
SiteType   string `json:"site_type"`
```

- Create：落 `star_marked` / `site_type`（缺省 `site_type` 归一为 `new-api`）。
- Update：纳入 `star_marked` / `site_type` 更新；toggle-enabled 场景（前端只传 name/enabled/user_id）保持兼容——需保证 Update 不会把未传字段清零。**决策**：Update 入参新增字段用指针或前端 toggle 时带上原值。沿用现有 toggle 逻辑（前端 `toggleEnabled` 已传完整 name/user_id），本期让前端 toggle 时一并带上 `star_marked` / `site_type` 原值，后端保持全量 UPDATE 语义，最简。
- `site_type` 白名单校验：仅接受 `new-api` / `sub2api` / `rpa`，非法值拒绝或归一为 `new-api`。

### 6.3 Store 新增方法

```go
UpsertDailyConsume(ctx, targetID int64, date string, quotaUSD float64) error
ConsumeWindowSince(ctx, targetID int64, fromDate string) ([]DailyConsumeRow, error) // 供内存分窗
UpsertConsumeTotal(ctx, targetID int64, totalUSD float64) error
GetConsumeTotal(ctx, targetID int64) (float64, bool, error)
PurgeDailyConsumeBefore(ctx, beforeDate string) (int64, error)
```

三库兼容：日期用 TEXT `YYYY-MM-DD` 字符串比较（`WHERE date >= ?`），不用 DB 特有函数；布尔用 `commonTrueVal`/`commonFalseVal` 或 GORM 抽象；不使用 JSONB/GROUP_CONCAT 等。

### 6.4 `/trend` 端点

保留后端 `/api/upstream/targets/{id}/trend` 端点不动（其仍计算 days_left，可能有其他调用方），仅监控页前端不再调用它画曲线。

## 7. 前端设计

### 7.1 `ui/upstream.html`（站点设置页）

- 新增/编辑 modal 增两控件：
  - **重点渠道**开关（toggle，同 enabled 样式），映射 `star_marked`。
  - **站点类型**下拉：`new-api`（默认）/ `sub2api` / `rpa`。后两项可选但标注「（采集暂未支持）」占位提示。
- 列表行：`star_marked` 时站点名前加 ★；排序规则改为「标星置顶 + 原有 key 排序」。
- `openAdd` / `openEdit` / `save` / `toggleEnabled` 同步带上两个新字段（toggle 时带原值，避免被清零）。

### 7.2 `ui/monitor.html`（余额监控页）

- 表头「近7次趋势」列 → 拆为四列：今日消耗 / 近7日 / 本月 / 总消耗（均可排序）。
- 移除主行 `sparkHTML` 小柱图。
- **移除展开行**：删掉 `detailRow`、`toggle`、`expanded` 状态、余额趋势 SVG，行不再可展开。联系人/开票信息若仍需查看，走「配置」模态查看（现有配置模态已含这些字段）。
- 站点名前同步显示 ★；排序支持标星置顶。
- `sortVal` 增 `last7` / `month` / `total` 三个 key。

## 8. 测试计划

- **Store 层**（testify 表测，显式初始化 DB/fixture）：
  - `ConsumeWindowSince` 区间聚合：今日单点、近7日跨天、跨月边界（本月1号）、空数据返回 0。
  - `UpsertDailyConsume` 幂等（同 target+date 重复写覆盖）。
  - `UpsertConsumeTotal` / `GetConsumeTotal` 往返。
  - `PurgeDailyConsumeBefore` 按 35 天边界清理。
- **采集 job**：单站点上游失败不影响其余站点（故障隔离，注入 mock queryFn）；非 new-api 类型被跳过；按天多条 QuotaData 正确按 date 合并。
- **换算**：quota 内部单位 → USD（/500000）正确；负值/超限拒绝。
- **DB 三库兼容**：新表 DDL / ALTER 在 SQLite/MySQL/PG 均可迁移（本地 PG docker 实测）。
- 不写只提覆盖率的空测；不写随机 fuzz/sleep 计时测。

## 9. 风险与约束

- `/api/data/self` 跨度 ≤ 1 个月硬约束：采集固定用 30 天窗口，勿超。
- 保留窗口 35 天：清理逻辑必须晚于本月消耗依赖的月初数据，勿误用 7 天。
- Update 全量语义与 toggle：前端 toggle 必须带全新字段原值，否则会被清零（已在 6.2 处理）。
- SK 权限：依赖只读余额 SK 能访问 `/api/data/self`（UserAuth，已核验路由）。上线前用真实 SK 实测一次确认。
- 站点类型非 new-api：本期只落字段与 UI，采集跳过，不得对未支持类型发起上游调用或写空消耗。
- 遵守项目铁律：JSON 走 `common.*`（若涉及后端 marshal）；受保护标识 new-api / QuantumNous 不改动。

## 10. 交付范围（本期）

做：两字段（含迁移/API/前端两页标星与下拉）、按天消耗采集 job、四消耗字段展示、移除趋势图与展开行。

不做：sub2api/rpa 的实际采集适配、自定义时间区间、消耗趋势图表、告警按重点渠道分级。
