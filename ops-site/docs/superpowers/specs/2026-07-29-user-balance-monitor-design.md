# 用户余额监控 — 设计文档

> 日期：2026-07-29
> 功能 ID：`userbalance` ｜ 本地库命名空间：`data/userbalance.db` ｜ 侧栏分组：监控
> 关联：`internal/feature/userbalance/`、`internal/shell/upstream/`（新增 UserList/UserSearch）、`internal/feature/alert/`（新增 3 个模板）

## 1. 背景与边界

ops-site 已有一个「余额监控」页（`/f/datasource/monitor`，nav 虚拟项 `datasource-monitor`），监控的是 **ops 自己在上游供应商站点的账户余额**（`ds_upstream_targets` + RPA/HTTP 采集）。

本功能监控的是 **主站自身的用户额度与令牌额度/过期时间**。两者数据源、告警对象、配置表完全不相交，故新建独立 feature 而非扩展 datasource：

| 维度 | datasource-monitor（既有） | userbalance（本功能） |
|---|---|---|
| 监控对象 | 上游供应商账户 | 主站用户 + 用户令牌 |
| 数据来源 | 被监控站 `/api/user/self` 或 RPA 抓页 | 运营站点官方 REST `/api/user/`、`/api/token/all` |
| 寻址 | `ds_upstream_targets` 自建清单 | `stations.yaml`/`ds_operate_stations` 全部运营站点 |
| 阈值配置 | 每个 target 一个 threshold | 站点级双档 + 对象级覆盖 |
| 过期语义 | 无 | 令牌有（`expired_time`） |

## 2. 需求确认结论

1. **监控范围：全量看板 + 名单告警**。列表展示全部站点的所有用户/令牌（可排序筛选），但只对被显式「加入监控」的对象推钉钉。避免主站上千用户造成告警风暴，同时保留全局可见性。
2. **阈值粒度：站点级默认 + 对象级覆盖**。每站配「用户额度阈值」「令牌额度阈值」「令牌临期天数」三个默认值；单个对象可覆盖阈值与临期天数。
3. **显示口径对齐业务站，判定用 quota**。主站 API 返回的 `quota` 是无货币属性的整数，各站前端按自己的 `quota_display_type`/`usd_exchange_rate`/`custom_currency_*` 渲染成用户看到的金额。运管端照搬主站 `currency.ts` 的规则（USD→$、CNY→¥×汇率、CUSTOM→自定义、TOKENS→原始 quota），换算集中在 `upstream.CurrencyConfig.DisplayScale/QuotaToDisplay/DisplayToQuota`。**判定与存储一律用 quota 整数**（精确、不受汇率漂移影响）；阈值用户按显示货币填，`DisplayToQuota` 转 quota 存，回显 `QuotaToDisplay` 反算。曾经试过两个极端——「折算成固定 USD」在配 CNY 的站会与业务站对不上（582404217 quota 业务站显示 ¥8026 却被算成 $1164），「只显示原始 quota」又让运维看到一串七八位数字无法与业务站对照——最终定为「照搬业务站口径」。`unlimited_quota=true` 的令牌不参与余额告警，但仍参与临期告警。
4. **跨站聚合**：数据源里有几个站就从几个站拿。看板默认聚合全部运营站点，每行标注所属站点；也可用下拉切到单站。
5. **令牌临期也告警**：除额度不足外，令牌剩余天数进入窗口或已过期时各发一次钉钉。

### 一个事实澄清

主站 `model.User` **没有过期时间字段**（只有 `status`、`created_at`、`last_login_at`）。过期语义只存在于令牌（`Token.ExpiredTime`，`-1` = 永不过期，另有 `status=3` 已过期态）。因此：

- 「过期时间」列只有令牌行有真值，用户行显示 `—`；
- 用户侧展示 `status` + 最后登录时间；
- `ExpiryStateOf` 对用户恒返回 `ok`，`PollJob` 也只对 `kind=token` 做临期判定。

## 3. 数据模型

三张表，独立命名空间库（铁律 4：禁止跨功能共库）。

```sql
ub_station_config(station_id PK, user_threshold, token_threshold, expiry_days, updated_at)
ub_watch(id PK, station_id, kind, object_id, object_name, owner,
         threshold, expiry_days, enabled, created_at,
         UNIQUE(station_id, kind, object_id))
ub_alert_state(station_id, kind, object_id, state, expiry_state, balance, checked_at,
               PRIMARY KEY(station_id, kind, object_id))
```

- `ub_watch.threshold` / `expiry_days` 为 `0` 表示「沿用站点默认」，`>0` 表示覆盖。
- `object_name` / `owner` 是快照，仅用于告警文案与页面回显；每轮 upsert 会刷新。
- `UNIQUE(station_id, kind, object_id)` 让同一 `object_id` 在不同站点互不冲突（多站部署下用户 id 会重复）。
- `ub_alert_state` 是边沿检测的唯一依据；移出名单时连带删除（见 §6）。

## 4. 上游能力扩展

遵守铁律 10 的 API 优先原则，全部走官方 REST，不用 `SQLExec`/`SQLQuery`：

| 方法 | 端点 | 说明 |
|---|---|---|
| `UserList(ctx, page, pageSize)` | `GET /api/user/` | 管理员全站用户分页；主站已 Omit password/access_token |
| `UserSearch(ctx, filter, page, pageSize)` | `GET /api/user/search` | keyword/group/role/status 过滤 |

已有的 `TokenList` / `TokenSearch` / `CurrencyConfig` 直接复用。

**`UserSearch` 的一个坑**：主站用 `c.Query("role") != ""` 判断是否过滤，传 `role=0` 会被解析成「角色 0」这一不存在的角色而查空。故 `Role`/`Status` 为 0 时必须省略参数，已由 `TestUserSearch_OmitsZeroRoleAndStatus` 锁定。

同时抽出 `normalizePage(page, pageSize)`，把原先 `TokenList`/`TokenSearch` 里重复的分页收敛逻辑统一（page<=0 归 1，pageSize 超 100 收敛到 100 —— 主站 `GetPageQuery` 硬 cap）。

## 5. 采集与判定

### 采集（`collect.go`）

`collector.collectStation` 逐站拉全量用户 + 令牌，归一到统一的 `ObjectView`（用户与令牌共用一个结构，差异字段用零值表达）。

- 分页上限 `defaultMaxPages = 50`（× 100 条 = 5000 对象/站/类型）。触上限时置 `UsersTrunc`/`TokensTrunc`，job 记 warn、页面卡片显示「数据可能不完整」，而不是静默截断。
- `CurrencyConfig` 取不到不算失败（`DisplayScale` 回落 USD + 默认基数 500000），只影响展示金额，不影响判定（判定用 quota）。
- `DisplayScale` 对 `quota_per_unit <= 0`、汇率 `<= 0` 均回落安全默认（基数 500000、汇率 1），避免除零。已由 `currency_test.go` 锁定四种口径的换算与回落。

### 判定（`model.go`，纯函数，可直接测）

```
EffectiveThreshold(watch, cfg)   → 对象覆盖 > 站点同类型默认 > 0（不告警）
EffectiveExpiryDays(watch, cfg)  → 同上
StateOf(balance, threshold)      → threshold<=0 恒 ok；balance < threshold 为 below
ExpiryStateOf(expiredAt, now, d) → -1/0/d<=0 恒 ok；已过期 expired；窗口内 soon
```

`StateOf` 采用 `>=` 阈值即非告警的语义，与 `datasource.StateOf` 保持一致，避免两处监控口径漂移。

### 告警收敛（对齐 datasource.alertGate）

与 `datasource` 共用同一套节奏，由本包的 `alertGate` 实现（规则同、门槛同，只有键不同：
datasource 的对象是单个 `target_id`，这里是 `(station_id, kind, object_id)`）：

```
第 1 报：立即
第 2 报：距上次 ≥5 分钟   （alertSecondGapSec = 300）
第 3 报：距上次 ≥30 分钟  （alertThirdGapSec  = 1800）
之后：静默，直到条件消失或人工确认
```

判定逻辑抽成纯函数 `NextSend(state, found, now) (bool, int)` 便于直接测；
`alertGate` 只负责读写状态并调它。文案尾部由 `alert.throttleFooter(seq)` 渲染
「第 N/3 次提醒」；`seq=0`（gate 读库失败降级）不加尾注。

**为什么必须与 datasource 一致**：两处监控推同一个钉钉群。若一半消息带「第 N/3 报」、
另一半不带，接收方无法判断这条告警之后还会不会再来，收敛机制的意义就被抵消了。
门槛常量本身即契约，由 `TestConvergenceGapsMatchDatasource` 锁定。

**「无记录 = 首报」同时承担了原边沿检测的职责**：条件消失时 `Resolve` 删掉收敛记录，
再次触发即新一轮首报。这也让「刚加入名单且已欠费」的对象立刻拿到第一条告警 ——
运维加名单的意图恰恰是想立刻知道。

余额与过期是两类独立告警（`alert_type` = `balance` / `expiry`），各走各的三报，
互不覆盖；同一对象可同时处于两类告警中。

**人工静默**：页面行内「🔕」按钮调 `POST /api/ack/{id}`，把该对象全部活跃告警置
`acked=1` 提前静默；条件恢复后由 job 的 `Resolve` 自动重置。与 datasource 监控页语义一致。

### 状态与采集记录分离

收敛状态（`ub_alert_state`）在条件消失时会被删除，但页面仍需显示「最近检查时间/余额」，
故另设 `ub_check` 表记录每轮采集结果，两者解耦。

## 6. 一个易错点：移出名单必须清收敛状态

`DeleteWatch` 在同一事务里同时删 `ub_watch`、`ub_alert_state` 与 `ub_check`。

如果只删名单：对象重新加入时会读到残留的 `sent_count=3`，被判定为「已发满三报」而永久静默，运维再也收不到这个对象的通知，且完全没有报错。已由 `TestDeleteWatchAlsoClearsAlertState` 锁定。

## 7. Job

`userbalance.poll`，interval-only（铁律 3），默认 5 分钟，`OPS_USERBALANCE_POLL_SEC` 可调。

每轮流程：

1. 拉全部名单，按 station 分组，**跳过没有名单的站点**（避免对未启用监控的站做无谓全量拉取）
2. 逐站：读站点配置 → 采集全量 → 按 `kind+object_id` 建索引 → 名单逐条查表
3. 每个对象：余额判定 + 临期判定，各自边沿触发告警，最后写回 `ub_alert_state`

故障隔离：
- 单站采集失败只记 warn 并继续，整轮不返回错误（`TestPollStationFailureIsolated`）
- 钉钉发送失败只记 warn，**状态仍然写回**（否则下轮会重复告警）
- 名单对象在主站已被删除时跳过并记 warn，不写状态

`pollIntervalFromEnv` 对 `0`/负数/非法值一律回落默认值 —— `time.NewTicker(0)` 会 panic。

## 8. 权限与安全

- SK 权限：只需「读用户 + 读令牌」，**不依赖 relay 权限**（铁律 7）
- 不写主站库，不碰主站 PG/MySQL；ops 侧数据只落自有命名空间 SQLite（铁律 10）
- 模块不持有 SK / base_url，全部经 `Deps.Upstream(stationID)` 与 `Deps.Stations`（铁律 2、6）
- `GET /api/stations` 只回 `id`/`name`/阈值，**绝不泄露 base_url 与 SK**（`TestStationsEndpointHidesSecrets` 锁定）
- 令牌 key 由主站侧脱敏；本功能不展示、不存储任何 key

## 9. API

前缀 `/f/userbalance`：

```
GET    /api/overview?station=&kind=&keyword=&group=&status=&only_watched=&only_below=
GET    /api/stations                  # 站点列表 + 各站阈值配置
PUT    /api/config                    # 写站点默认阈值
GET    /api/watches?station=          # 名单（含最近判定结果）
POST   /api/watches                   # 加入监控
PUT    /api/watches/{id}              # 改覆盖阈值 / 临期天数 / 启停
DELETE /api/watches/{id}              # 移出监控
```

`/api/overview` 的局部降级：某站采集失败时，其余站数据照常返回，失败信息进 `errors` 字段，HTTP 仍是 200。**一个坏站不该让整个看板不可用**（`TestOverviewPartialFailureDegrades`）。

未入名单的对象也按站点默认阈值试算 `state`，让运维在加入监控前就能预判「按当前阈值它会不会告警」。

## 10. 前端

`ui/index.html` + `ui/app.js`（JS 单独成文件避免 HTML 过长，经 `/f/userbalance/ui/` 静态路由内嵌服务）。

- 站点汇总卡：每站用户数/令牌数/额度告警数/临期数 + 当前阈值 + 「配置阈值」入口；采集失败的站显示红色错误卡
- 筛选栏：站点、类型（用户/令牌）、名称、分组、仅已监控、仅告警
- 表格：余额按站点显示口径渲染（后端算好带符号文本，前端不碰货币），告警行标红徽标；过期列显示剩余天数与具体时间；行尾「加入监控」或「★ 已监控 + 阈值…」
- 铁律 11：全部提示走 `OpsUI.toast`，移出监控确认走 `OpsUI.confirm(..., {danger:true})`，无任何原生 `alert/confirm`
- 铁律 12：两个模态均**不给 overlay 绑关闭事件**，只能显式点「取消」
- `window.OPS_ACTIVE` 在 `index.html` 里、`shell-nav.js` **之前**赋值 —— nav 是 IIFE，在 `DOMContentLoaded`/立即 init 时就读它，放到 app.js 里会赶不上侧栏高亮

## 11. 上线注意

**新 feature 需要手动补权限。** `authz.NewStore` 只在**首次建库**（`ops_role` 为空）时给「只读」角色播种全部 feature 权限；存量部署不会自动补 `userbalance`。上线后需在「系统管理 → 用户与角色」给相关角色显式添加 `userbalance` 权限，否则侧栏看不到该菜单。这是既有机制，本次未改动。

**主站压力评估。** 每轮 job = 站点数 × 2 类型 × 页数次 REST 调用。默认 5 分钟一轮，若某站用户上万（≥100 页），建议把 `OPS_USERBALANCE_POLL_SEC` 调到 900（15 分钟）。看板页每次刷新也会实时全量拉取，属交互触发，未做缓存。

## 12. 测试覆盖

| 文件 | 覆盖的契约 |
|---|---|
| `model_test.go` | 阈值优先级、阈值边界（等于阈值算充足）、负余额告警、过期态五种情形、千分位分组边界、收敛节奏 |
| `currency_test.go`（upstream 包） | 四种显示口径换算（USD/CNY/CUSTOM/TOKENS）、缺省与除零回落、显示货币↔quota 往返 |
| `store_test.go` | 迁移幂等、配置缺失回零值、名单 upsert 非重复插入、跨站同 id 不冲突、**移出名单连带清告警态** |
| `poll_job_test.go` | 用户/令牌额度告警、**三报收敛全节奏（1→+5min→+30min→静默，含门槛边界）**、人工静默即刻生效、恢复后收敛重置并从第 1 报重算、对象覆盖生效、无限额度跳过、临期/已过期文案区分、用户不产生过期收敛记录、名单外与停用条目不告警、未配阈值不告警、单站失败隔离、无名单站点不采集、钉钉失败仍写状态、对象消失跳过、按站点基数折算、env 间隔回落 |
| `handler_test.go` | 跨站聚合与站点标注、单站过滤、局部失败降级、watched/state 标注、only_below、kind+keyword 过滤、无站点回 502、配置校验（未知站/负值）、**stations 接口不泄露 SK/base_url**、名单 CRUD 校验、路由 id 校验 |
| `upstream/user_client_test.go` | 端点路径、分页归一、字段映射、**role/status=0 必须省略**、中文分组编码、401 与 success=false 归一 |
| `alert/user_balance_alert_test.go` | 三个新模板字段完整性、已过期与临期文案可区分、**既有上游余额告警文案未被影响** |
| `cmd/ops-site/userbalance_wiring_test.go` | feature 已登记、NS 迁移已登记、命名空间未与他人撞库 |

补充两类不靠 handler 直调的测试：

| 文件 | 覆盖的契约 |
|---|---|
| `mount_test.go` | 用真 `ServeMux`（复刻外壳 `muxRouter` 前缀拼接）验证功能页可打开、**`app.js` 能经 `/f/userbalance/ui/` 取到**、`index.html` 引用的每个静态资源都真能取到、依赖缺失时 API 回 503 而非 panic、依赖缺失时不注册 job |
| `qa/userbalance-ui/smoke.mjs` | jsdom 真实渲染页面 + 桩后端驱动交互（见下） |

### 前端验证

Go 单测证明不了页面能否渲染。`qa/userbalance-ui/smoke.mjs` 用 jsdom 真实渲染
`index.html` + `app.js`，以严格按 handler JSON tag 构造的桩响应驱动一遍主要交互，
断言汇总卡/表格渲染、无 `undefined`/`NaN` 泄漏（字段名与后端不一致的主要症状）、
四类写操作发出的请求体正确、筛选参数透传、以及铁律 11/12 的静态检查。

属可选手工执行，不进 CI —— ops-site 的架构约定是零前端构建链，不引入 `node_modules` 依赖。
运行方式见 `qa/userbalance-ui/README.md`。

### 验证中发现并修复的问题

**`Feature.Mount` 在 `deps.LocalDB == nil` 时 panic。** 原代码裸调 `deps.LocalDB(NS)`
再判 `db == nil`，函数本身为 nil 时先崩了 —— 注释还写着「不 panic」。生产 `serve.go`
总会注入 `LocalDB` 故线上不触发，但任何不带完整 deps 挂载的路径都会崩。
已加判空，并由 `mount_test.go` 覆盖该降级路径。这个 bug 纯 handler 直调的单测发现不了，
是补 `mount_test.go` 时暴露的。

（附注：`benchmark`/`dashboard`/`datasource`/`logdegrade`/`modeltest` 同样裸调 `LocalDB`，
只有 `chquality` 判了空。本次未一并修改，属既有代码、超出本功能范围。）

### 验证环境与结论

本机无 Go 工具链，经 Docker `golang:1.25` 容器执行：`go build ./...` 通过、
`go vet ./...` 干净、改动文件 `gofmt` 合规、**30 个包测试通过**
（`userbalance` 60 个子测试全绿）。前端 jsdom 冒烟：0 运行期 JS 错误、断言全过。

**未验证的部分**：服务未真实启动、未连过真实主站、钉钉未真发过消息、页面未在真实浏览器
中打开过。jsdom 不等于 Chrome（CSS 布局、真实网络时序均未覆盖）。上线前建议在预发环境
接一个真station 跑一轮 job，确认钉钉能收到。

`internal/feature/benchmark/internal/prompts` 的 `TestStuff_ConvergesToTarget` 失败，
已 stash 全部改动在干净 HEAD 上复现，确认为**既有问题**，与本次改动无关。
