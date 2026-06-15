# ops-site 重构方案：从单体控制台到 benchmark 式主站工具集

- 文档日期：2026-06-15
- 状态：方案已定（3 个关键方向已拍板，见 §4），待启动 P0
- 适用范围：`ops-site/` 子站整体形态重构
- 关系说明：本文取代 `docs/bmad/architecture/architecture-ops-site-20260602/` 的总体形态部分；落地后需同步重写 `ops-site/CLAUDE.md` 的 10 条铁律（**`new-api` / `QuantumNous` 品牌标识按根 CLAUDE.md Rule 5 原样保留，不改不删**）。

---

## 1. 背景与动机

后端架构即将从"单一主站"演进为**多主站**（如：国内模型总站、国外模型总站……）。现 ops-site 是围绕"只有一个主站"设计的单体控制台，多主站化需要侵入式大改。

因此改用**分而治之**策略：

- 以 new-api 的**用户 SK** + 主站预留的**远程执行 SQL 接口**（`POST /api/sql/exec`）+ 主站 admin REST 为底座；
- 把 ops-site 拆成一组 **benchmark 式**的"主站薄客户端"小页面，**一个功能一个独立页**；
- **统一鉴权**：直接从 `.env` 配 admin/password；
- 现单体 React SPA + 自有大库 + 重基建按阶段废弃或重构。

一句话结论：**底座已存在并被验证**——现 `ops-site/internal/upstream/sqlexecclient` 已经在用 `Bearer SK + New-Api-User` 调主站 `POST /api/sql/exec`，主站 `model/sql_template_seed.go` 也已预置 `report.*` / `maintenance.*` / `channels_list_*` 模板。问题不在底座，而在**外壳太重、且处处假设单主站**。

---

## 2. 现状梳理

### 2.1 benchmark 模式（要照搬的模板）

证据：`benchmark/`

- 单个 Go 二进制，跟在**根 `go.mod`** 里（非独立 module），cobra 子命令 `run / view / prompts lint / version`。
- `net/http.ServeMux` + JSON handler，**无 gin、无 React**（`benchmark/internal/server/server.go`）。
- 单页 UI 是**纯 vanilla HTML/CSS/JS（~1200 行）**，`//go:embed ui/*` 打进二进制，**零前端构建链**（`benchmark/internal/server/ui.go`）。
- 配置 = `config.yaml` + `.env`（godotenv），**SK 从 `.env` 取**（`BENCHMARK_API_KEY`，见 `benchmark/internal/config/config.go`）。
- 本地状态用纯 Go SQLite（`benchmark/internal/store/`）；自带 `Dockerfile` / `docker-compose.yml` + `benchmark.sh` 启停脚本；**与主站零耦合，纯当 HTTP 客户端**（`benchmark/internal/client/client.go`）。

### 2.2 SQL-over-API 契约（底座，已验证）

证据：`controller/sql_exec.go`、`router/api-router.go`、`pkg/sqltpl/`、`model/sql_template_seed.go`

`POST /api/sql/exec`，body `{name, params}`：

- **模板化**（不是任意 SQL）。`pkg/sqltpl/validator.go` 静态校验：
  - `query` 必须以 `SELECT` / `WITH` 开头；
  - `exec` 只能以 `INSERT` / `UPDATE` / `DELETE` 开头；
  - DDL/危险关键字拉黑（`DROP/TRUNCATE/ALTER/CREATE/RENAME/GRANT/REVOKE/ATTACH/DETACH/LOAD_FILE/OUTFILE/DUMPFILE/COPY/PG_READ_FILE/PG_LS_DIR/LO_IMPORT/LO_EXPORT`）；
  - 单语句、禁注释；参数带类型/范围/长度校验（`pkg/sqltpl/types.go` 的 `ParamSpec`）。
- **主站侧已自带防线**：`AdminAuth`(role≥10) + `SqlIPWhitelist` + 开关 `SqlExecEnabled` + 全局 IP 白名单 + 每条模板的 `min_role / allowed_ips / max_rows / timeout_ms`，且**每次执行都落 `sql_exec_logs` 审计**。
- 鉴权头：`Authorization: Bearer <SK/access_token>` + `New-Api-User: <uid>`。
- 已预置模板（`model/sql_template_seed.go`）：
  - 报表 query：`report.consume_by_user_top_n`、`report.consume_by_dept_daily`、`report.consume_by_model_daily`、`report.token_usage_distribution`、`report.error_logs_recent`
  - 维护 exec：`maintenance.purge_old_logs`、`maintenance.purge_old_quota_data`
  - ops 内部 query：`channels_list_all`、`channels_list_enabled`

**关键推论**：主站这条线已经把"鉴权 + 限权 + 审计 + 安全校验"做完了。ops-site 自己那套 `auditor` + `secret_store`（为"写主站前必先审计""secret 不入 env"而生）在薄客户端模型下**大部分变成冗余**。

### 2.3 现 ops-site（要废弃/重构的部分）

证据：`ops-site/`、`ops-site/CLAUDE.md`、`ops-site/docs/design-review-20260611.md`

- 独立 Go module（`github.com/QuantumNous/new-api/ops-site`）+ **React 19 SPA**（TanStack Router，19 条路由，Rsbuild/shadcn/react-query），`//go:embed all:web_dist` 内嵌。
- **自有 SQLite 12 表**：`portal_link / degradation_rule / probe_history / error_aggregation / balance_threshold / balance_history / alert_rule / alert_history / cron_run_history / audit_log / secret_store / system_config`。
- 重基建：cron 调度（8 个 job）、alert 分发、auditor、AES-GCM secret store、schema-assert、prod 网络白名单。
- 上游三客户端：`sqlexecclient`(读) / `adminclient`(写+审计：`DisableChannel/RestoreChannel/DisableToken/UpdateTokenQuotaWithSnapshot`) / `providerclient`(余额 `QueryBalance`)。
- 鉴权：**委托主站** `GET /api/user/self`（role≥10）+ 本地缓存（`internal/server/middleware/auth.go` 的 `MainStationAuth`），**不是** .env admin/password。
- **处处单主站**：`OPS_SITE_MAIN_STATION_URL` 单数、secret 里只有一个 `mainstation_admin_token`、鉴权也只委托一个主站。（`upstream_station` 表是给"上游 provider 账号余额"用的，不是多主站。）
- `docs/design-review-20260611.md` 已自曝前端一堆问题：信息架构断裂、`/audit` 路由重复、dashboard 意图错位、共享组件建了没人用、balance 页自带 CSS 破坏设计系统、base path bug 等——**这本身就是"该重构"的内部佐证**。

---

## 3. 核心错配：为什么现设计扛不住多主站

1. **单主站假设被焊死**：URL 单数、单 admin token、单鉴权目标。要变国内/国外总站，单体里每个 handler、secret、cron 都得改成"带 station 维度"，侵入式大改。
2. **单体把"所有功能 × 所有主站"耦在一起**：一个前端、一个库、一套 cron；任何一站的特殊性都污染全局。
3. **重基建现在是负债**：auditor/secret_store 当初为"安全地写主站"而建；现在写操作走主站 `/api/sql/exec`（已审计）和 `adminclient`，这套自有审计/加密的边际价值被主站吃掉了。

---

## 4. 已定方向（3 个关键决策）

| # | 决策点 | 结论 | 含义 |
|---|---|---|---|
| D1 | 拆分/部署粒度 | **单外壳 + 功能开关** | 一个小二进制挂所有功能页，统一 .env 鉴权；同时支持"只开某功能 + 指定单一主站"的单独部署。开发时一个进程全开，生产按站/按功能拆实例。 |
| D2 | 有状态功能处置 | **保留为自包含小工具** | 余额监控/探活降级/告警/模型测试历史等，各带自己的小 SQLite + 后台 worker（与 benchmark 同构）。外壳需支持注册后台 job 与本地建表。 |
| D3 | 跨站总览 | **每站独立、暂不做聚合** | 不做 fan-out 合并大屏。每个部署实例面向单站上下文；页面有 station 选择器，但只切换目标、不跨站合并。 |

---

## 5. 目标架构

### 5.1 总体形态：`ops 外壳` + `功能模块`

一个轻量 Go host（benchmark 形态：根/独立 module、`net/http`、vanilla 内嵌 UI），提供三件横切的事，其余全是自包含功能页：

```
            ┌─────────────────── ops shell（一个小二进制）───────────────────┐
.env ──────▶│ ① 统一鉴权 (admin/password → 签名 cookie)                       │
stations ──▶│ ② 主站注册表 {id,name,base_url,sk,uid} + 按 station 取上游客户端 │
            │ ③ 静态资源/路由挂载 + 后台 job 调度                              │
            │ ┌─────────┐ ┌─────────┐ ┌─────────┐ ┌─────────┐                 │
            │ │ 渠道页  │ │ Token页 │ │ 报表页  │ │ 余额页  │ … 一功能一页    │
            │ │(薄客户端)│ │(薄客户端)│ │(薄客户端)│ │(有状态) │   自包含        │
            │ └────┬────┘ └────┬────┘ └────┬────┘ └────┬────┘                 │
            └──────┼───────────┼───────────┼───────────┼──────────────────────┘
                   ▼           ▼           ▼           ▼
               主站 /api/sql/exec · /api/channel · /api/token …（按所选 station 的 base_url+SK）
```

> 同一份代码 + 不同 `.env` / `OPS_FEATURES`，即可"国内一套、国外一套、或按功能拆实例"。这就是 D1。

### 5.2 目录骨架（沿用 `ops-site/`，内部重做）

```
ops-site/
├── cmd/ops-site/main.go        # cobra: serve / templates-ensure / version
├── stations.yaml               # 主站注册表（SK 只放 env 引用名）
├── .env.example                # admin/password、各站 SK、功能开关
├── Dockerfile + 同款启停脚本     # 照搬 benchmark 形态
├── internal/
│   ├── shell/                  # 外壳 = 横切
│   │   ├── config/             # .env + stations.yaml 加载、prod 网段守门（沿用现边界校验）
│   │   ├── auth/               # admin/password → HMAC 签名 cookie，网关全部页面
│   │   ├── station/            # 注册表 + 按 id 取 upstream client
│   │   ├── upstream/           # SK HTTP 客户端：sqlexec + adminREST（从现 upstream/ 精简移植）
│   │   ├── jobs/               # 轻量后台调度（替代重 cron；benchmark worker 为蓝本）
│   │   ├── localstore/         # 每功能命名空间小 SQLite + 建表
│   │   └── server/             # net/http mux + 模块挂载 + 静态资源
│   └── feature/
│       ├── channel/ token/ report/ sqltpl/      # ① 薄客户端：handler + ui/(html,js,css)
│       └── balance/ probe/ alert/ modeltest/    # ② 有状态：上面 + store + jobs
└── 废弃：web/(React SPA)、repo/opsdb(12表大库)、secret_store、auditor、schemaassert
```

### 5.3 功能模块接口

每个功能模块对外只暴露一个小接口，外壳按开关挂载：

```go
type Feature interface {
    ID() string                  // "channel"，路由前缀 /f/channel/
    Title() string               // 侧栏导航名
    Mount(r Router, deps Deps)   // 挂 API + 内嵌 UI
    Jobs() []jobs.Job            // 可选：后台任务（balance/probe/alert 用）
    Migrations() []string        // 可选：本地表 DDL（有状态功能用）
}
```

> 薄客户端模块 `Jobs()` / `Migrations()` 返回空——它就是个纯 HTTP 转发页。有状态模块（D2）才带本地库和后台 job。

### 5.4 主站注册表 + .env

```yaml
# stations.yaml（进 git，无明文 SK）
default_station: cn
stations:
  - { id: cn, name: 国内模型总站, base_url: https://cn.main.internal, sk_env: OPS_SK_CN, uid: 1 }
  - { id: us, name: 国外模型总站, base_url: https://us.main.internal, sk_env: OPS_SK_US, uid: 1 }
```

```env
OPS_ADMIN_USER=ops
OPS_ADMIN_PASSWORD=...
OPS_SESSION_KEY=<≥32B 用于 cookie 签名>
OPS_SK_CN=sk-...      # 建议最小权限 token，主站侧配 IP 白名单
OPS_SK_US=sk-...
OPS_FEATURES=channel,token,report,balance   # 该实例开哪些页
```

页面顶部一个 station 下拉，请求带 `?station=cn`；外壳据此取 base_url+SK。**不做跨站合并**（D3）。

### 5.5 统一鉴权（.env admin/password）

一个 `/login`（admin/password）→ HMAC 签名 cookie 网关所有页面，替代"委托主站登录"。
**代价**：主站 `sql_exec_logs` 的审计 actor 变成"那把 ops SK 对应的服务账号"，而非具体操作人（现 K6 是按人留痕）。若按人留痕不重要，可接受此简化。

### 5.6 后台任务（轻量）

`shell/jobs` 提供极简调度：功能模块注册 `Job{Name, Spec(interval/cron), Run(ctx)}`，运行记录可选落该功能本地 SQLite。这是对现重 `internal/cron`（8 job + cron_run_history + 连续失败告警）的瘦身替代，蓝本是 `benchmark/internal/worker/scheduler.go`。

### 5.7 模板供给（消除"工具↔主站"隐性耦合）

每个功能模块自带它依赖的 SQL 模板清单；新增子命令 `ops-site templates-ensure --station cn` 幂等地 `CreateTemplate` 到目标主站。换新主站时跑一次即可补齐模板，不用手搓。

---

## 6. 功能分类与迁移映射

| 类别 | 功能 | 数据来源 | 现成可复用 |
|---|---|---|---|
| **① 薄客户端**（无需本地库，读写都打主站 HTTP） | 渠道 列表/详情/diff | `sql/exec` query + `/api/channel` | `channels_list_all` 已 seed |
| | 渠道 禁用/恢复 | `adminclient` | `DisableChannel/RestoreChannel` 已实现 |
| | Token 审计/启停/改额度 | `sql/exec` query + `adminclient` | `DisableToken/UpdateTokenQuotaWithSnapshot` 已实现 |
| | 报表（消费TopN/按部门/按模型/错误日志） | `sql/exec` query | `report.*` 5 条已 seed |
| | 维护（清理旧 logs/quota） | `sql/exec` exec | `maintenance.*` 已 seed |
| | SQL 模板浏览/管理 | template admin API | `GetTemplate/CreateTemplate` 已实现 |
| **② 有状态 + 后台任务**（需本地 SQLite + worker，benchmark 式） | 余额监控（轮询+阈值+历史+告警） | `providerclient` + 本地表 | 逻辑可移植 |
| | 探活/降级（probe+rule+disabler） | 本地探活 job + `adminclient` | 逻辑可移植 |
| | 告警（rule/history+分发） | 本地表 + 后台分发 | 逻辑可移植 |
| | 模型测试（会话/步骤历史） | 主站 relay(chat) via SK + 本地表 | **几乎和 benchmark 同构** |
| **③ 可被主站吸收/弱化** | audit_log | SQL 写已由主站 `sql_exec_logs` 审计 | 大幅弱化 |
| | secret_store | SK 入 .env 后基本不需要 | 仅 provider key 可选保留 |
| | portal_link | 偏静态 | 降级为 .env/yaml 或小本地表 |

---

## 7. 权衡与风险（先说清楚再动手）

1. **SK 扩散**：SK 进 N 份 .env，比 secret store 更暴露。缓解：给每个工具/每站发**最小权限 token**（role 刚好够、模板 `min_role` 卡死）+ 主站 IP 白名单限爆炸半径。
2. **审计 actor 降级**：见 §5.5，变服务账号粒度。
3. **跨站单屏丢失**：D3 已接受；确有总览需求时再加 fan-out 聚合页（一个页面并发拉 N 站再合并）。
4. **模板供给耦合**：主站必须先有模板工具才能跑（部署前置）；用 §5.7 的 `templates-ensure` 消化。
5. **进程/任务变多**：D1 选了单外壳，单进程内多 job，运维面可控；若未来拆多实例，后台 job 会有多份调度。
6. **`ops-site/CLAUDE.md` 的 10 铁律要重写**：现规则强制"委托主站鉴权 / secret 必经 secret store / 单体迁移顺序"，与本方案冲突——这是项目自有规则，改它属本次范围；**`new-api` / `QuantumNous` 品牌标识（Rule 5）原样保留**。

---

## 8. 分阶段落地

- **P0 外壳骨架**：config + stations.yaml + .env 鉴权 + mux + Feature 接口 + 空模块 + Dockerfile/启停脚本跑通。
- **P1 试点（渠道页）**：列表走 `channels_list_all` 模板，禁用/恢复走 adminclient——打通"注册表 + SK + 薄客户端 + vanilla UI"全链路。
- **P2 复制薄客户端**：token / report / sqltpl / 维护清理。
- **P3 有状态迁移**：balance（轮询+阈值+历史+后台 job）→ probe/降级 → alert → modeltest（relay + 本地会话库）。
- **P4 收尾**：下线 React SPA、12 表大库、secret_store/auditor/schemaassert；重写 `ops-site/CLAUDE.md`（保留品牌标识）。

---

## 9. 待实现期确认的小决定

- **go.mod**：建议保持 `ops-site` 独立 module（隔离性好、改动小）；若要完全 benchmark 化也可并回根 module。倾向**保持独立**。
- **SK 权限**：给每站发"刚好够用"的 token + 主站 IP 白名单，缩小 SK 扩散爆炸半径。
- **启动起点**：P0 外壳骨架 + P1 渠道页一起做成首个可跑试点，先不动现有 React/大库；试点验证 OK 再进 P2–P4 的删除收尾。

---

## 附：关键代码锚点

| 关注点 | 位置 |
|---|---|
| benchmark 服务器/路由 | `benchmark/internal/server/server.go` |
| benchmark UI 内嵌 | `benchmark/internal/server/ui.go`（`//go:embed ui/*`） |
| benchmark 配置/.env | `benchmark/internal/config/config.go`（`BENCHMARK_API_KEY`） |
| SQL exec 入口 | `controller/sql_exec.go`、`router/api-router.go` |
| SQL 模板静态校验 | `pkg/sqltpl/validator.go`、`pkg/sqltpl/types.go` |
| SQL 模板预置 | `model/sql_template_seed.go` |
| 现成 sqlexec HTTP 客户端 | `ops-site/internal/upstream/sqlexecclient/client.go` |
| 现成 admin 写客户端 | `ops-site/internal/upstream/adminclient/` |
| 现 ops-site 鉴权（委托主站） | `ops-site/internal/server/middleware/auth.go`（`MainStationAuth`） |
| 现前端问题清单 | `ops-site/docs/design-review-20260611.md` |
