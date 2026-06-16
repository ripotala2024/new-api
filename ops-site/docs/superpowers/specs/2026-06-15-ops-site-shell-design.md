# ops-site 重构设计：benchmark 式主站工具集

- 文档日期：2026-06-15
- 状态：设计已定稿，待 writing-plans 拆实现计划
- 范围：全量 P0-P4，单份架构 spec + 阶段验收标准
- 上游依据：本文细化并修订 `ops-site/docs/refactor-plan-20260615.md`；与其冲突处以本文为准
- 品牌约束：`new-api` / `QuantumNous` 品牌标识按根 CLAUDE.md Rule 5 **原样保留，不改不删**

---

## 1. 目标与动机

后端从"单一主站"演进为**多主站**（国内模型总站、国外模型总站……）。现 ops-site 是围绕单主站设计的单体控制台（React SPA + 12 表大库 + 重基建），多主站化需侵入式大改。

改用**分而治之**：以 benchmark 形态重建——一个轻量 Go host 挂载一组自包含功能模块，统一 `.env` 鉴权，按 station 切换目标主站。底座（主站 `POST /api/sql/exec` 模板化 SQL + admin REST）已存在并验证，问题在外壳太重且处处假设单主站。

### 核心安全主线（本次重构的灵魂）

**SK 权限收敛**。旧设计 ops-site 持有的 SK 权限过大（含 relay/主动探活），令牌传递面广、爆炸半径大。本次：

- 常规主站 station SK 只需 **读日志(SQL query) + 管渠道(channel admin)** 两种权限，**不需要 relay**。
- 废弃主动探活（需 relay/真实调用），改为**日志驱动降级**（只读错误日志即可）。
- modeltest 不持久化任何 SK——用户临时输 url+sk，测完即丢。
- 删除 token 令牌管理功能，避免令牌反复传递。

---

## 2. 三个已定方向（沿用 refactor-plan §4）

| # | 决策 | 结论 |
|---|---|---|
| D1 | 拆分/部署粒度 | **单外壳 + 功能开关**：一个小二进制挂所有功能页，统一 .env 鉴权；支持"只开某功能 + 指定单主站"的单独部署。开发单进程全开，生产按站/按功能拆实例。 |
| D2 | 有状态功能处置 | **保留为自包含小工具**：余额监控、日志降级、钉钉告警、模型测试等各带命名空间小 SQLite + interval 后台 job。 |
| D3 | 跨站总览 | **每站独立、暂不做跨站聚合**：每实例面向单站上下文，页面有 station 选择器但只切目标不跨站合并。**注**：单站内的多维数据分析（渠道/用户/令牌/模型/时间）已纳入渠道健康总览（§7.8），D3 仅指"跨多个 station 实例合并"这一层暂不做。 |

### 本次新增/修订的拍板项

| 项 | 结论 |
|---|---|
| go.mod | **保持 ops-site 独立 module**，与主站依赖解耦，改动最小 |
| SK 粒度 | **按主站统一**：每 station 一把 SK，功能模块从 station 取、不自持。砍掉"每功能发 token" |
| 审计 actor | **接受服务账号粒度**：主站 sql_exec_logs 的 actor = SK 服务账号，不留人维度 |
| UI 策略 | **复用 mockups 视觉层 + 自写数据层**：抽各 feature mockup 的 CSS/布局成共享 shell.css，各页只新写 fetch+渲染 JS |
| jobs 调度 | **极简 interval-only**：只有间隔无 cron 表达式，砍连续失败告警/cron_run_history |
| 迁移策略 | **legacy 隔离 + 新地基**：旧 internal/→internal/_legacy/(不编译可对照)，新代码写 shell/+feature/，P4 一次性删 |
| 恢复机制 | **只自动禁用 + 钉钉 webhook 通知 + 人工恢复**：规避日志驱动盲区，无需 relay SK |

---

## 3. 总体架构：ops 外壳 + 功能模块

一个轻量 Go host（benchmark 形态：独立 module、`net/http.ServeMux`、vanilla 内嵌 UI、零前端构建链），提供横切能力，其余全是自包含功能页。

```
            ┌────────────── ops shell（一个小二进制）──────────────┐
.env ──────▶│ ① 统一鉴权 (admin/password → HMAC 签名 cookie)        │
stations ──▶│ ② 主站注册表 {id,name,base_url,sk,uid} + 按 id 取上游 │
            │ ③ 静态资源/路由挂载 + 极简 interval job 调度          │
            │ ④ 钉钉 webhook 共享通知组件                           │
            │ ┌────────┐ ┌────────┐ ┌────────┐ ┌────────┐          │
            │ │ 渠道页 │ │ 报表BI │ │余额监控│ │日志降级│ …一功能一页│
            │ │(薄客户端)│ │(薄客户端)│ │(有状态)│ │(有状态)│ 自包含  │
            │ └───┬────┘ └───┬────┘ └───┬────┘ └───┬────┘          │
            └─────┼──────────┼──────────┼──────────┼───────────────┘
                  ▼          ▼          ▼          ▼
   主站 /api/sql/exec · /api/channel …（按所选 station 的 base_url+SK）
   被监控 newapi 站点（余额监控用本地登记表各自 SK）
```

> 同一份代码 + 不同 `.env`/`OPS_FEATURES`，即可"国内一套、国外一套、或按功能拆实例"。这就是 D1。

### 3.1 外壳 = 四件横切

1. **统一鉴权**：`/login`(admin/password from `.env`) → HMAC 签名 cookie，网关全部页面。无人维度、无委托主站。
2. **主站注册表**：`stations.yaml`(进 git，SK 只放 env 引用名) + 按 `?station=cn` 取 `{base_url, sk, uid}`。页面顶部 station 下拉，只切目标不跨站合并(D3)。
3. **静态资源/路由挂载 + interval job 调度**：挂各功能 UI/API，调度有状态功能的后台 job。
4. **钉钉 webhook 共享通知组件**：配一次地址，日志降级/余额告警等多功能复用。

### 3.2 目录骨架（沿用 ops-site/，内部重做）

```
ops-site/
├── cmd/ops-site/main.go        # cobra: serve / templates-ensure / version
├── stations.yaml               # 主站注册表（SK 只放 env 引用名）
├── .env.example                # admin/password、各站 SK、功能开关、钉钉 webhook
├── Dockerfile + 启停脚本        # 照搬 benchmark 形态
├── internal/
│   ├── _legacy/                # 旧 internal/ 整体挪入，Go 不编译，迁移时对照、P4 删
│   ├── shell/                  # 外壳 = 横切
│   │   ├── config/             # .env + stations.yaml 加载、prod 网段守门
│   │   ├── auth/               # admin/password → HMAC 签名 cookie
│   │   ├── station/            # 注册表 + 按 id 取 upstream client
│   │   ├── upstream/           # SK HTTP 客户端：sqlexec + adminREST
│   │   ├── jobs/               # 极简 interval 调度
│   │   ├── notify/             # 钉钉 webhook 共享组件
│   │   ├── localstore/         # 每功能命名空间小 SQLite + 建表
│   │   └── server/             # net/http mux + 模块挂载 + 静态资源 + shell.css
│   └── feature/
│       ├── channel/ report/ sqltpl/ maintenance/ modeltest/ portal/   # 薄客户端
│       └── balance/ logdegrade/ alert/                        # 有状态
└── 废弃：web/(React SPA)
```

---

## 4. 配置：一份 .env + 一份 stations.yaml

不是两级 .env，是两类配置项 + 一份 yaml 引用解析。

```yaml
# stations.yaml（进 git，无明文 SK）
default_station: cn
stations:
  - { id: cn, name: 国内模型总站, base_url: https://cn.main.internal, sk_env: OPS_SK_CN, uid: 1 }
  - { id: us, name: 国外模型总站, base_url: https://us.main.internal, sk_env: OPS_SK_US, uid: 1 }
```

```env
# .env（不进 git）
# —— 外壳级（全局）——
OPS_ADMIN_USER=ops
OPS_ADMIN_PASSWORD=...
OPS_SESSION_KEY=<≥32B 用于 cookie 签名>
OPS_FEATURES=channel,report,balance,logdegrade,alert   # 该实例开哪些页
OPS_DINGTALK_WEBHOOK=https://oapi.dingtalk.com/robot/send?access_token=...
# —— 各站 SK（敏感值，按主站统一，每站一把）——
OPS_SK_CN=sk-...      # 只需 query + channel admin 权限，不需 relay
OPS_SK_US=sk-...
```

- yaml 里 `sk_env` 只是指针，真值在 `.env`。加站 = yaml 加一条 + `.env` 加一行。
- **被监控 newapi 站点的查余额 SK 不在这里**——它们多且动态，存余额监控的本地登记表（见 §7.1）。

两类 SK 来源对照：

| SK 用途 | 存放 | 权限 | 数量 |
|---|---|---|---|
| 主站 station 操作 | `.env`（yaml 引用） | query + channel admin | 固定少量（按主站） |
| 余额监控对象查余额 | 本地登记表（明文） | 只读余额 | 动态多量（页面增删） |

---

## 5. Feature 接口 + 依赖注入

每个功能模块只对外暴露一个小接口，外壳按 `OPS_FEATURES` 开关挂载：

```go
type Feature interface {
    ID() string                  // "channel"，路由前缀 /f/channel/
    Title() string               // 侧栏导航名
    Mount(r Router, deps Deps)   // 挂 API + 内嵌 UI
    Jobs() []jobs.Job            // 可选：interval-only 后台任务（有状态用）
    Migrations() []string        // 可选：本地表 DDL（有状态用）
}
```

外壳通过 `Deps` 注入横切能力，**station 是请求级参数不是模块级**：

```go
type Deps struct {
    Stations *station.Registry              // 按 id 取 {base_url, sk, uid}
    Upstream func(stationID string) Upstream // 按 station 取上游客户端（sqlexec + adminREST）
    LocalDB  func(ns string) *sql.DB         // 按功能命名空间取本地 SQLite（有状态才用）
    Notify   notify.DingTalk                 // 钉钉 webhook 共享组件
    Logger   *slog.Logger
}
```

关键：**功能模块不持有 SK、不持有 station 列表**，全部经 `Deps` 按需取，加站/换站对模块零改动。薄客户端模块 `Jobs()`/`Migrations()` 返回空。

### 5.1 数据流：薄客户端（如渠道页）

```
浏览器 → GET /f/channel/?station=cn
  → 外壳 auth middleware 验 HMAC cookie
  → channel handler 取 station=cn → Deps.Upstream("cn")
  → 上游客户端用 cn 的 base_url+SK 调主站 POST /api/sql/exec {name:"channels_list_all"}
  → 主站校验 SK + role + IP白名单 + 落 sql_exec_logs → 返回 JSON
  → handler 透传 → embed UI 的 JS fetch 渲染表格
```

写操作（禁用/恢复）同理，走 `Deps.Upstream("cn").AdminREST` 调 `/api/channel`。

### 5.2 数据流：有状态（如日志降级）

额外有 `Jobs()` 返回 `{Name, Interval, Run(ctx)}`，外壳调度器按 interval 跑；`Run` 内用 `Deps.Upstream(station)` 读日志、`Deps.LocalDB(ns)` 读写本地表、`Deps.Notify` 推钉钉。前台页面读本地库。

---

## 6. 鉴权与 jobs

### 6.1 统一鉴权（HMAC cookie）

`/login`(admin/password) → HMAC 签名 cookie 网关所有页面，替代委托主站登录。
**代价（已接受）**：主站 sql_exec_logs 的审计 actor 变成 SK 服务账号，非具体操作人。

### 6.2 极简 interval jobs

```go
type Job struct {
    Name     string
    Interval time.Duration   // 只有间隔，无 cron 表达式
    Run      func(ctx context.Context) error
}
```

每个 job 一个 goroutine + `time.Ticker`，到点跑 `Run`，错误只记 log（砍掉连续失败告警、cron_run_history 落库、strict/宽松模式）。优雅退出靠 ctx cancel。job `Run` 出错只记 log + 该轮跳过，不中断调度。

### 6.3 模板供给

`ops-site templates-ensure --station cn` 幂等 `CreateTemplate` 到目标主站。换新主站跑一次补齐模板。每个功能模块自带依赖的模板清单。

---

## 7. 功能映射（迁移权威清单）

基于 legacy `internal/handler` + `internal/service` + 前端 19 路由交叉核实。

### 7.1 保留 / 改造的功能

| 功能 | 类别 | 处置 | 说明 |
|---|---|---|---|
| **channel** 渠道 | 薄客户端 | 保留(P1 试点) | 列表/详情/diff 走 `channels_list_all`；禁用/恢复走 adminREST。**恢复 = 人工降级恢复入口**。**列表内联"最近错误数"列 + 时间窗切换（1h/3h/12h/24h/自定义），见 §7.6** |
| **report/BI** 报表 | 薄客户端 | 保留+强化 | 渠道日志统计分析（消费 TopN/错误率/按模型按渠道）。**报错大屏并入此处**，走 `report.*` 模板 |
| **maintenance** 维护 | 薄客户端 | 保留 | 清理旧 logs/quota，走 `maintenance.*` |
| **sql-templates** 模板 | 薄客户端 | 保留 | 浏览/管理 SQL 模板 |
| **modeltest** 模型测试 | 薄客户端 | 保留(极简版) | **用户手动输 url+sk，测完即丢，零持久化**。不入库任何 SK。**模型分类(GPT/Claude/Gemini/画图)+提示词模板库(身份识别/智力题/探测/画图/自定义)，见 §7.7** |
| **balance** 余额监控 | 有状态 | 保留+改造 | 见 §7.3 |
| **logdegrade** 日志驱动降级 | 有状态 | **新（原 probe+degradation 改造）** | 见 §7.4 |
| **alert** 钉钉告警 | 有状态/横切 | **改造（SMTP→钉钉）** | webhook 推钉钉群，作为外壳共享 notify 组件 |
| **dashboard** | 薄客户端+轻状态 | 改造+扩展 | → **渠道健康总览（多维分析）**：健康摘要(被禁渠道+余额告警+降级事件) + 五维度分析(渠道/用户/令牌/模型/时间) × 多指标(消耗金额/调用数/Token/错误率)。参考主站分类统计，数据源主站 logs 表，**本地预聚合表**支撑。见 §7.8 |
| **portal** 号池入口 | 薄客户端(简) | 保留(简化) | yaml 配站点列表，页面 iframe 内嵌各内部站点。无本地库、无 SK，见 §7.5 |

### 7.2 删除 / 降级的功能

| 功能 | 处置 | 理由 |
|---|---|---|
| **token** 令牌管理 | **删** | 不传令牌，避免 SK/token 反复传递 |
| **probe** 主动探活 | **删** | 需 relay/真实调用，交还主站（主站持渠道密钥自己探） |
| **audit** 审计页 | **删** | SQL 写已由主站 sql_exec_logs 审计 |
| **cron-status** 任务状态 | **删** | jobs 砍掉 cron_run_history |
| `internal/secret` secret_store | **删** | 主站 SK 入 .env；余额 SK 本地明文，不重建 AES |
| `internal/audit` auditor | **删** | 写操作走主站已审计 |
| `internal/schemaassert` | **删** | 大库没了，断言失去对象 |

### 7.3 余额监控（独立有状态，与主站 station 解耦）

监控对象是一批**被监控的 newapi 站点**（数量多、动态增删），与"主站 station"是不同概念。

本地三张表（命名空间 `balance`）：

```sql
balance_target  -- 登记表，页面可增删改
  id / name / base_url / sk(明文) / threshold(低于此值告警) / enabled / created_at
balance_history -- 原始采集点（5分钟/次），保留 7 天滚动清理
  id / target_id / balance / checked_at
balance_daily   -- 日聚合，永久存
  id / target_id / date / open_balance / close_balance / consumed / recharged / min_balance
```

- 采集 job：**固定每 5 分钟**遍历 `balance_target`(enabled) → 各自 SK 查该 newapi 余额 → 写 history → 低于 threshold → `Deps.Notify` 推钉钉。
- 日聚合 job：每日滚动把当日原始点聚合进 `balance_daily`，原始点过期(7天)清理。
- **消耗计算必须处理充值跳变**：消耗 = 余额下降量；检测正向跳变 = 充值事件，分段累加（只计下降段），充值不计入消耗。日聚合记录当日 consumed/recharged 分离。
- 监控页（mockup 已确认）：
  - 列表显示 name / 当前余额 / 阈值 / 今日消耗 / 近7次趋势 / 最近检查 / 状态 / 启用开关。
  - **表头点击排序**（站点名/余额/阈值/今日消耗/最近检查，升降序切换）。
  - **点行展开消耗趋势**：KPI(今日消耗/日均/当前余额/预计可用天数) + 每日消耗柱图(充值日标绿不计消耗) + 余额曲线。
  - 边界状态：余额跌破阈值飘红、查询失败/SK失效、已暂停灰显。
  - 增删改站点弹窗，含 SK 明文输入(下方警告"只读余额权限，勿用 relay SK")+ 测试连接。
- 查余额 SK 只读最低权限，本地明文存（够用、最简，不重建加密）。
- **待定细节**（实现期定）：采集间隔是否允许每站单独调（当前定固定 5 分钟）；预计可用天数派生指标保留；原始点保留天数(7天)可配。

> mockup 已确认：`mockups/balance.html`

### 7.4 日志驱动降级（原 probe+degradation 改造）

废弃主动探活，改为读主站错误日志驱动：

- interval job：定时 `query` 主站错误日志（`report.error_logs_recent` 已 seed）。
- 规则引擎：保留 legacy 两种判定类型（**不可简化，迁移时对照现有 `degradation_rule` model + service 逐条搬**）：
  - `consecutive_fail`：连续失败 N 次触发（参数 `FailCount`）。响应快，适合快速熔断。
  - `window_fail_count`：X 秒内累计失败 Y 次触发（参数 `WindowSec`+`WindowCount`）。抗抖动，适合容忍波动。
  - 动作 `Action`：disable（禁用渠道）/ alert（仅钉钉告警不禁用）/ noop（仅记录命中事件）。
- **本期增强：错误码 / 内容匹配过滤**（缩小统计范围，避免误伤——偶发 500 与持续 429 限流区别对待）：
  - 复用 model 已有 `ConfigJSON` 字段装，**不改表结构、不破坏 legacy 迁移**。
  - 错误码匹配（如 `429,503`，留空=所有 type=5 错误）；内容关键词匹配（如 `rate_limit,timeout`，OR 关系，留空=不限）。
  - job 判定时先按 ConfigJSON 过滤错误集，再走失败计数判定。
- 命中 → 按 action 执行（disable 走 adminREST `DisableChannel`）→ `Deps.Notify` 推钉钉群。
- **只自动禁用，不自动恢复**：禁用后无流量→无新日志→收不到恢复信号，是日志驱动固有盲区。恢复由人工在渠道页点"恢复"按钮决定。
- 本地表（命名空间 `logdegrade`）：`degradation_rule`(name/type/fail_count/window_sec/window_count/action/enabled/config_json) + `degradation_event`(命中历史，供总览页和本页"最近命中事件"展示，删规则保留事件供审计)。
- 规则页 UI（mockup 已确认）：
  - 顶部机制说明 banner（强调 query-only、自动禁用不自动恢复）。
  - 规则列表：规则名 / 判定类型 / 触发条件 / 命中动作 / 近24h命中数 / 启用开关 / 编辑删除。
  - 新建/编辑弹窗：判定类型**卡片式二选一**（点击切换参数框）+ 参数填写 + 动作选择 + 错误码/内容过滤（可选折叠区）+ **实时规则解读**（把参数翻译成人话，解决窗口语义不直观）。
  - "最近命中事件"表：时间/渠道/命中规则/动作/详情，供审计追溯。

> 此改造同时实现安全主线：日志降级只需 query 权限，彻底去掉 relay 需求。

> mockup 已确认：`mockups/logdegrade.html`

### 7.5 portal 号池入口（简化保留）

把各内部站点地址 iframe 聚合到一个页面，做导航入口用。极简：

- 站点列表直接配在 `stations.yaml`（或独立 `portal.yaml`）：`[{name, url}]`。
- 页面读配置渲染入口（卡片/侧栏），点击在 iframe 内嵌打开对应站点。
- **无本地库、无 SK、无后台 job**——纯静态配置 + iframe 容器。改站点改 yaml 即可。
- 注意：iframe 内嵌依赖目标站点未禁止被嵌（X-Frame-Options/CSP frame-ancestors）；若某站禁嵌，降级为新标签页打开链接。

### 7.6 渠道页错误数 + 时间窗（P1 范式，已 mockup 确认）

渠道列表内联展示每渠道"最近错误数"，并支持时间窗切换。这是日志驱动降级（§7.4）的**前台可视化**，与后台 job 共用同一数据源。

- **数据源**：主站 `logs` 表，`type = 5`(LogTypeError) + `channel_id`(索引) + `created_at`(毫秒，索引)。只需 query 权限，不需 relay。
- **时间窗**：前端传 `cutoff_ms = now - Nh`(1/3/12/24h) 或自定义起点，重查即切窗口。
- **聚合列**：渠道列表每行显示该窗口内错误 count，彩色分级（0 灰 / <10 黄 / <50 橙 / ≥50 红）。点 count 看明细。
- **新增 SQL 模板**（需 seed 到主站 `model/sql_template_seed.go`）：

  ```sql
  -- report.error_count_by_channel（新增，query，MinRole 10）
  SELECT channel_id, channel_name, COUNT(*) AS error_count
  FROM logs WHERE type = 5 AND created_at >= @cutoff_ms
  GROUP BY channel_id, channel_name ORDER BY error_count DESC
  -- params: cutoff_ms int64 required
  ```

- **明细**：复用现有 `report.error_logs_recent`，带 `channel_id` 过滤（注：现模板未含 channel_id 入参，需补一个可选 `channel_id` 参数，或新增带过滤的变体）。
- **联动**：切 station 或切时间窗 → 整页重查；错误总数卡片、表头窗口标注同步更新。

> P1 验收纳入此特性。mockup 已确认：`mockups/channel.html`。

---


## 7.7 模型测试页（极简零持久化，已 mockup 确认）

手动输入任意 newapi 站点 url + SK，按分类选模型、套用提示词模板，发起一次性测试。**SK 零持久化是铁律**。

**安全约束**：
- URL 和 SK 仅用于本次请求，不写数据库、刷新页面即清空。页面三处显式提示该约束（顶部 banner / SK 输入框下 / 副标题）。
- 提示词模板**不含 SK**，可持久化（本地库或 yaml），与 SK 解耦。

**模型分类**（内置固定名单，可手输自定义补充）：
- GPT 系：`gpt-5.5`、`gpt-5.4`
- Claude 系：`claude-opus-4-8`、`claude-sonnet-4-6`
- Gemini 系：`gemini-3.1-pro`、`gemini-3.0-flash`
- 画图：`gpt-image-2`（结果区展示图片而非文本）

> 注：`claude-opus-4-8`/`claude-sonnet-4-6`/`gpt-5.5`/`gpt-image-2` 为官方真实 ID；`gpt-5.4` 及 Gemini 简化名按部署渠道别名配置。官方 Gemini 现役 ID 实为 `gemini-3.1-pro-preview`/`gemini-3-flash-preview`，直连官方时需用全名，过中转站按站点别名。内置名单集中一处便于随官方更新维护。

**提示词模板库**（5 分类）：
- 🪪 身份识别：核验渠道名实相符（声称 A 实际是 B）。模板如模型自述/知识截止/厂商识别。
- 🧩 智力题：**自带标准答案**，测试后自动比对（精确包含匹配，命中/未命中判定）。支持用户录入自己的题库。
- 🔍 探测性：长上下文/拒答边界/多语言等能力探测。
- 🎨 画图：图像生成测试，结果展示图片。
- ✏️ 自定义：空白手输。

**结果展示**：多模型逐个测，每个显示状态（请求中/成功/失败）、延迟、token 用量、返回内容；智力题附命中判定；画图附图片。顶部汇总成功率。

**待定细节**（实现期定）：智力题判分是否需更宽松匹配（如模型辅助判分）；"拉取模型列表"（调目标站 /v1/models）本期暂不做，按固定内置名单。

> mockup 已确认：`mockups/modeltest.html`

---

## 7.8 渠道健康总览（多维数据分析，已 mockup 确认）

dashboard 从轻量健康页升级为**单站多维数据分析平台**，参考主站"分类统计"能力扩展。运维首页。

> 范围说明：D3 决策维持"不做**跨 station 实例**聚合"。本节是**单站内**的多维分析，不冲突。

### 数据源与口径

- **唯一全维度数据源：主站 `logs` 表**（只此表同时含渠道+用户+令牌+模型维度）。只需 `query` 权限，守安全主线。
- 维度字段：`channel_id`/`channel_name`、`user_id`/`username`、`token_id`/`token_name`、`model_name`、`group`、`created_at`。
- 指标字段：`quota`、`prompt_tokens`、`completion_tokens`、`Other`(JSON) 内的缓存明细。
- **金额口径**（与主站一致，强制）：消耗金额(USD) = `quota / 500000`（`common.QuotaPerUnit = 500000`，即 $0.002/1K tokens）。
- **错误率口径**：错误数(type=5) / (消费成功 type=2 + 错误 type=5)。
- **令牌 token 细分**（数据全部落在 `logs.Other` JSON，已确认持久化）：
  - 缓存读 = `Other.cache_tokens`；缓存写 = `Other.cache_creation_tokens`（含 `_5m`/`_1h` 分档）。
  - 总输入 = `prompt_tokens`；输出 = `completion_tokens`。
  - 派生：纯新输入 = `prompt_tokens − cache_tokens − cache_creation_tokens`；缓存读写比 = `cache_tokens / cache_creation_tokens`；缓存命中率 = `cache_tokens / prompt_tokens`。

### 本地预聚合（性能关键）

直接扫主站大 `logs` 表做多维聚合在近30天范围会很慢。方案：

- **interval job 按天增量 `query` 主站 logs**（只 query、不碰 relay、不写主站）→ 落本地**全维度组合聚合表** `analytics_daily`：
  ```sql
  analytics_daily  -- 命名空间 analytics
    date / channel_id / user_id / token_id / model_name   -- 维度组合主键
    count / quota / prompt_tokens / completion_tokens
    cache_tokens / cache_creation_tokens / error_count     -- 指标累加
  ```
- 所有维度分析查**本地聚合表**，主站零压力。当天数据 = 本地聚合 + 当天增量 query 拼接保实时。
- 全维度组合粒度：查询最灵活（任意维度交叉，如"某用户在某渠道用某模型的消耗"都能算）；行数 = 每天活跃的 渠道×用户×令牌×模型 组合数，远小于明细 logs；配保留期滚动清理。

### 页面设计（mockup 已确认）

- **顶部统一过滤**：站点 + 时间范围(今日/近7天/近30天/自定义) + 用户筛选，全局生效、各视图联动。
- **概览 KPI**：总调用次数 / 总 Token / 总消耗金额 / 成功率 / 错误数，带环比。
- **健康摘要**（合并原总览健康监控，三卡横排）：被禁渠道(⚡自动/👤人工区分 + 去恢复入口) / 余额告警 / 最近降级事件时间线。数据聚一屏，异常一眼可见。
  - 数据源：被禁渠道走 `channels_list_all`；降级事件读 `degradation_event`(§7.4)；余额告警读 `balance`(§7.3)。
- **五维度切换 tab**：渠道 / 用户 / 令牌 / 模型 / 时间趋势，一次查一维(性能可控且聚焦)。
- **多指标切换**：消耗金额(默认) / 调用次数 / Token / 错误率，排行榜+条形图，异常值飘红。
- **点行下钻**：展开该对象细分。令牌维度下钻显示 **token 构成**(总消耗/总Token/纯新输入/输出/缓存读/缓存写/缓存读写比/缓存命中率 + 输入构成拆解)；其他维度显示按模型分布/错误码分布。可继续跳 BI 报表深挖。

> mockup 已确认：`mockups/dashboard.html`

---


## 8. 本地存储

不再有 12 表大库。每个有状态功能 `Migrations()` 返回自己的 DDL，外壳 `Deps.LocalDB(ns)` 给独立命名空间 SQLite，**分库**（`data/balance.db` / `data/logdegrade.db`…），删功能即删文件。

| 功能 | 命名空间 | 表 | 来源 |
|---|---|---|---|
| balance | balance | `balance_target` / `balance_history` | 改造（target 替代旧 upstream_station+threshold） |
| logdegrade | logdegrade | `degradation_rule` / `degradation_event` | 改造自 legacy degradation_rule + probe_history |
| dashboard | analytics | `analytics_daily`（全维度组合按天聚合） | 新（interval job 按天增量 query 主站 logs 聚合，见 §7.8） |
| modeltest | （无持久化 SK） | 会话/步骤历史（可选，不存 SK） | benchmark store 同构 |

被删 legacy 表：`error_aggregation`(并入 BI 报表)、`cron_run_history`(jobs 砍)、`audit_log`(主站审计)、`secret_store`(SK 入 env/本地明文)、`portal_link`(改 yaml 配置)、`system_config`(降级 .env)、`balance_threshold`+`balance_history` 旧形态(重建)、`alert_*`(钉钉化重建)、`probe_history`(并入 degradation_event)。

---

## 9. 错误处理

- 上游 HTTP 失败（主站 5xx/超时/SK 失效 401）→ 客户端层归一结构化错误 → handler 转 `{error, code}` JSON → UI 显式提示"主站 cn 不可达 / SK 失效"，不静默吞。
- SQL 模板不存在（换新主站没跑 `templates-ensure`）→ 主站 404 → UI 提示"该主站缺模板，请先 `ops-site templates-ensure --station cn`"。
- 鉴权失败 → cookie 失效跳 `/login`。
- job `Run` 出错 → 只记 log + 该轮跳过，不中断调度。
- 余额查询：单个 target 失败不影响其余 target，该 target 标记"查询失败"展示。

---

## 10. 测试策略

- 外壳横切（auth HMAC 签发/校验、station 注册表解析 yaml+env、jobs 调度起停、notify 钉钉组件）→ 单元测试，不依赖主站。
- 薄客户端模块 → `httptest` mock 主站 `/api/sql/exec` + `/api/channel`，验证请求构造（station→base_url+SK 映射正确）+ 响应透传 + 错误归一。
- 有状态模块 → 内存 SQLite 测本地库 CRUD + job `Run`；**logdegrade 窗口判定、balance 阈值告警去重要有专门边界用例（对照 _legacy 行为）**。
- 不做真连主站的 e2e（属 gstack-qa 阶段）。

---

## 11. 阶段验收标准

单份 spec 统领，每阶段后续各自走 writing-plans 出实现 plan。

| 阶段 | 验收标准（达成才算完） |
|---|---|
| **P0 外壳骨架** | config 加载(.env+stations.yaml)、HMAC 登录、空 Feature 挂载、interval jobs 调度器、`Deps.LocalDB`、notify 钉钉组件、Dockerfile+启停脚本 跑通；`go build` + 外壳单测绿；旧 `internal/`→`_legacy/` 完成且新代码独立编译 |
| **P1 渠道试点** | 渠道列表走 `channels_list_all`、禁用/恢复走 adminREST，全链路打通；station 下拉切换生效；**渠道列表内联错误数列 + 时间窗切换（新增 `report.error_count_by_channel` 模板已 seed）**；复用 mockups 视觉层；mock 主站单测绿。**这是"注册表+SK+薄客户端+vanilla UI"范式样板** |
| **P2 薄客户端复制** | report/BI（含报错大屏并入）、sql-templates、maintenance、modeltest（极简零持久化）按 P1 范式落地；各自 mock 单测绿 |
| **P3 有状态迁移** | balance（登记表+查余额 job+钉钉告警）→ logdegrade（读日志+规则引擎+自动禁用+钉钉，只禁不恢复）→ alert(钉钉共享组件)；**logdegrade 窗口判定 + balance 阈值去重 行为与 _legacy 一致（强制）**；本地库分库；jobs 注册生效；dashboard→渠道健康总览（多维分析 + analytics_daily 预聚合 job，见 §7.8） |
| **P4 收尾** | `rm -rf internal/_legacy web/`；portal yaml 配置 + iframe 页（P2 随薄客户端落地）；重写 `ops-site/CLAUDE.md` 10 铁律（**`new-api`/`QuantumNous` 品牌标识按 Rule 5 原样保留**）；更新 CHANGELOG；全量编译+测试绿 |

---

## 12. 权衡与风险

1. **SK 扩散**：主站 SK 进 N 份 .env。缓解：每站一把最小权限 token（只 query+channel admin，无 relay）+ 主站 IP 白名单。本次安全主线已大幅压缩权限面。
2. **余额 SK 明文**：被监控站点查余额 SK 本地明文存。缓解：只读最低权限，泄露仅暴露余额可见性。
3. **审计 actor 降级**：服务账号粒度，不留人维度（已接受）。
4. **日志降级盲区**：禁后无流量收不到恢复信号 → 只自动禁、人工恢复 + 钉钉通知兜底。
5. **跨站单屏丢失**：D3 已接受；确需总览再加 fan-out 聚合页。
6. **模板供给耦合**：主站须先有模板才能跑 → `templates-ensure` 部署前置。
7. **ops-site/CLAUDE.md 10 铁律要重写**：现规则强制"委托主站鉴权/secret 必经 secret store/单体迁移顺序"，与本方案冲突，P4 重写；**品牌标识(Rule 5)原样保留**。

---

## 附：关键代码锚点

| 关注点 | 位置 |
|---|---|
| benchmark 服务器/UI 内嵌/配置 | `benchmark/internal/server/server.go`、`ui.go`、`internal/config/config.go` |
| benchmark worker 调度（jobs 蓝本） | `benchmark/internal/worker/scheduler.go` |
| benchmark 薄客户端蓝本 | `benchmark/internal/client/client.go` |
| SQL exec 入口/校验/预置模板 | `controller/sql_exec.go`、`pkg/sqltpl/validator.go`、`model/sql_template_seed.go` |
| 现成 sqlexec/admin 客户端 | `ops-site/internal/upstream/sqlexecclient/`、`adminclient/` |
| 余额查询客户端（移入 balance） | `ops-site/internal/upstream/providerclient/` |
| 现 legacy 功能（迁移对照） | `ops-site/internal/handler/`、`internal/service/` |
| 现前端问题清单 | `ops-site/docs/design-review-20260611.md` |
| 视觉 mockups 素材 | `ops-site/docs/superpowers/specs/mockups/` |
