# 余额监控从上游站点页拆分 — 设计

> 状态：已定稿，待实施
> 日期：2026-07-13
> 范围：ops-site `datasource` feature + 外壳 nav
> 关联铁律：4（本地表命名空间分库，禁跨 feature 共库）、5（Feature 接口）、7（SK 最小权限）、10（不写主站库）、11/12（UI 弹窗规范）

## 背景与问题

`datasource` feature 现有「上游站点」Tab（`ui/upstream.html` + `upstream_handler.go`）把两类语义揉在一张 `ds_upstream_targets` 表里：

- **站点身份**：`name / base_url / sk_cipher / sk_nonce / user_id / enabled / created_at`
- **监控配置**：`threshold / contact_type / contact / invoice_type`，以及派生监控视图 `balance / trend / today_consumed / state`

页面标题是「被监控站点」，实际上承担了余额监控职责——与「上游站点应只管理站点信息」的定位冲突。余额监控（余额现值、趋势、今日消耗、告警状态）应独立成页，归入「监控」菜单组，与 `logaggr`（日志归集）同组。

## 目标

1. 上游站点页回归纯站点信息管理（身份 CRUD / 导入 / 测试连接 / 启停开关）。
2. 新增余额监控页，独立整页，挂「监控」组，专注余额监控 + 告警配置。
3. 监控配置字段（阈值/联系人/开票）从身份表剥离到独立表。
4. 采集/日聚合 job 位置与行为不变，告警逻辑零改动。
5. 纯增量迁移，可无损回滚。

## 非目标（YAGNI）

- 不新增采集维度（不做日/周消耗趋势曲线、多站排行、可用天数预估）——本期只恢复现有能力。
- 不做多阈值分级 / 静默期 / 可配置告警规则引擎——告警仍是「单阈值 ok→below 跳变发钉钉」。
- 不删 `ds_upstream_targets` 旧列（SQLite ADD-only 惯例）。
- 不新建独立 feature、不新建独立库（受铁律 4 + SK 最小权限约束，见下）。

## 关键约束：为什么同库拆表而非独立 feature/另库

余额采集必须用站点 SK（`Authorization: {sk}` 直连被监控站查余额），SK 加密存于 `datasource` 库。铁律 4 禁止跨 feature 共库，铁律 7 要求 SK 最小化、不重复持有。

- 若余额监控做成独立 feature + 独立库 → 采集方要么自存一份 SK（违反最小化），要么跨库读 datasource（违反铁律 4）。
- 结论：采集 job 与监控数据必须留在能合法访问 SK 的 `datasource` feature 内。**职责拆分落在页面语义与数据表，而非 feature 边界。**

采点历史 `ds_upstream_history`、日聚合 `ds_upstream_daily` 本就是独立表，无需改动。真正需要拆的只有身份表里的 4 个监控配置列。

## 数据层设计

### 表结构

`ds_upstream_targets` 瘦身为纯身份表（旧列保留不删，代码停止读写）：

```
id / name / base_url / sk_cipher / sk_nonce / user_id / enabled / created_at
-- 遗留死列（不再读写）：threshold / contact_type / contact / invoice_type
```

新增监控配置表（同 `datasource` 库）：

```sql
CREATE TABLE IF NOT EXISTS ds_balance_monitor_config (
    target_id    INTEGER PRIMARY KEY,
    threshold    REAL NOT NULL DEFAULT 0,
    contact_type TEXT NOT NULL DEFAULT '',
    contact      TEXT NOT NULL DEFAULT '',
    invoice_type TEXT NOT NULL DEFAULT ''
);
```

`ds_upstream_history` / `ds_upstream_daily`：不动。

### 迁移策略（幂等，随启动跑）

1. `datasourcestore.Migrations()` 追加上述 `CREATE TABLE IF NOT EXISTS`。
2. 一次性回填：`INSERT OR IGNORE INTO ds_balance_monitor_config(target_id, threshold, contact_type, contact, invoice_type) SELECT id, threshold, contact_type, contact, invoice_type FROM ds_upstream_targets`。
   - `INSERT OR IGNORE` 保证幂等，已存在的 target_id 不覆盖（不冲掉用户在监控页改过的配置）。
3. 旧列保留：SQLite 删列代价大且铁律禁 `ALTER COLUMN`；置为死列，下次大迁移再清。

### store 层改动

- `UpstreamTarget` 结构体：`Threshold/Contact/ContactType/InvoiceType` 改由 config 表提供。
- `queryUpstreamTargets`：SELECT 改为 `ds_upstream_targets LEFT JOIN ds_balance_monitor_config ON target_id = id`，一次查全，避免 N+1。config 缺失时 Threshold=0（视为不告警）。
- 新增 `GetMonitorConfig(ctx, targetID)`、`UpsertMonitorConfig(ctx, cfg)`。
- 建站 `CreateUpstream/UpdateUpstream`：只写身份列，不再写监控列。

## 菜单与路由设计

### nav 虚拟项（改外壳，唯一合规路径）

一个 feature 默认只在一个组出现一个入口（`s.nav` 挂载序 + `groupOf(id)`）。要让余额监控在「监控」组另出入口，在 `handleNav` 注入虚拟 navItem：

- `group.go` 的 `featureGroup` 追加 `"datasource-monitor": groupMonitor`。
- `handleNav` 聚合时注入 `{ID:"datasource-monitor", Title:"余额监控", Path:"/f/datasource/monitor"}`。
- 权限：虚拟项复用 datasource 的 authz 判定（`PermLevel(user,"datasource")`），不单独建权限实体。虚拟项仅当 datasource 对该用户可见时出现。
- `datasource` 主项仍属运维组，Title 保持「数据源设置」。

> 说明：此处改动横切外壳，违背「多数需求只改一个 feature」的惯例。但让一个 feature 在两组各出一个入口，除改 nav 外无合规路径——已在设计评审中确认接受。

### 子页路由

`datasource.Mount` 追加：`r.Handle(GET, "/monitor", servePage("ui/monitor.html"))` → `/f/datasource/monitor`，与 `/operate` `/upstream` `/linked` 平级。

余额监控页是独立整页（自带侧栏 chrome，`window.OPS_ACTIVE="datasource-monitor"`），不是 index.html 的 iframe Tab——因为要在监控组独立高亮。

### API 端点

- 读：复用 `GET /api/upstream/targets`（含 balance/trend/today_consumed/state，靠 JOIN 补 Threshold/Contact）；趋势复用 `GET /api/upstream/targets/{id}/trend`。
- 写监控配置：新增 `PUT /api/monitor/config/{id}` → `UpsertMonitorConfig`。
- 建站 `Create/Update`、导入 `ImportCommit`：入参去掉监控字段。

## 页面 UI 设计

### 上游站点页（`ui/upstream.html`，datasource 第 2 Tab，瘦身）

- 标题「被监控站点」→「上游站点」；「添加监控站点」→「添加上游站点」。
- 表列砍到身份维度：站点名 / base_url / SK(masked) / 用户ID / 启用 / 操作。删除余额、阈值、今日消耗、近7次趋势、最近检查、状态列。
- 建站表单去掉 threshold / contact / contact_type / invoice_type，只留 name/url/sk/user_id/enabled。
- 「测试连接」保留（验证 SK 能查通余额，属身份校验）。
- 批量导入模板去掉监控列（只导身份）。

### 余额监控页（新增 `ui/monitor.html`，独立整页，监控组）

- 自带侧栏 chrome（引 `shell-nav.js`），`OPS_ACTIVE="datasource-monitor"`。
- 主表「余额监控」：站点名 / 当前余额 / 阈值 / 今日消耗 / 近7次趋势 / 最近检查 / 状态徽标(ok/below)。点行展开趋势（沿用现有交互）。表头排序沿用现有 `data-k` 逻辑。
- 每行「配置」按钮弹模态编辑阈值 + 联系人(contact/contact_type/invoice_type) → `PUT /api/monitor/config/{id}`。模态遵守铁律 12（禁点遮罩关闭），二次确认走 `OpsUI`（铁律 11）。
- 站点在本页只读：不能增删站点（去上游站点页），只配监控。

### 流程取舍

建站与配监控分两步：新增站点后监控配置默认空（threshold=0 视为不告警），需去监控页配阈值才生效。避免两页字段耦合。

## job 改动（最小）

- `PollJob.runOnce` 取 target 时经 LEFT JOIN 已补 Threshold，`t.Threshold` 语义不变，`StateOf`/`ShouldAlert`/告警发送逻辑零改动。
- job 名 `balance.poll`/`balance.daily` 不变，interval 不变。

## 测试计划

- **迁移**：幂等（跑两次结果一致）；回填正确（旧 threshold 值进 config）；`INSERT OR IGNORE` 不覆盖已改配置。
- **store**：`GetMonitorConfig`/`UpsertMonitorConfig` 读写；`queryUpstreamTargets` JOIN 后字段正确；config 缺失时 Threshold=0。
- **job**：LEFT JOIN 后 Threshold 正确 → 告警状态判定与迁移前一致（table test，含 config 缺失边界）。
- **handler**：建站不再写监控字段；`PUT /api/monitor/config/{id}` 生效；导入只导身份。
- 断言用 `testify` require/assert（项目铁律）。

## 回滚

纯增量：新增表 + 新增读取路径，旧列/旧表不删。回滚代码即恢复旧行为，数据无损，config 表遗留无害。

## 文件改动清单（预估）

| 文件 | 改动 |
|---|---|
| `internal/shell/datasourcestore/store.go` | 追加 config 表 DDL + 回填 SQL |
| `internal/shell/datasourcestore/upstream_store.go` | JOIN 查询；新增 config 读写方法；建站去监控列 |
| `internal/feature/datasource/feature.go` | 挂 `/monitor` 子页；新增 config PUT 路由 |
| `internal/feature/datasource/upstream_handler.go` | 建站入参去监控字段；新增 config handler |
| `internal/feature/datasource/import.go` | 导入去监控列 |
| `internal/feature/datasource/ui/upstream.html` | 瘦身为身份表 |
| `internal/feature/datasource/ui/monitor.html` | 新增余额监控整页 |
| `internal/shell/server/group.go` | `featureGroup` 追加 datasource-monitor→监控组 |
| `internal/shell/server/server.go` | `handleNav` 注入虚拟项 |
| 对应 `*_test.go` | 迁移/store/job/handler 回归测试 |
