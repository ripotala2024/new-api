# ops-site — AI 实施铁律

> 本文件仅作用于 `ops-site/` 子目录及其后代。在 `ops-site/` 下工作的任何 AI agent **必须**先读完本文 + 权威 spec 再写代码。
> 主站根 `CLAUDE.md` 仍然适用（含 Rule 5 品牌保护、commonGroupCol 等通用规则）；本文是 ops-site 子站的**叠加约束**。
> 架构形态：一个轻量 Go host（独立 module、`net/http.ServeMux`、React/Tailwind SPA 静态资源经 Go embed 提供）挂一组自包含功能页。SPA 外层框架与公共组件沿用分析站的视觉与写法；已迁移的功能页在 SPA 内原生渲染（`web/src/features/`），旧地址重定向到 `/app/#<路径>`。未迁移的旧 Feature 页面继续保留业务 DOM 与脚本，加载独立构建的 Tailwind 共享样式层，再按页面逐步迁移。bootstrap 超管走 `.env`、运维账号/角色走 authz 库（`/admin/` 页面管理），按 station 切目标主站。
> Go module 根：`github.com/QuantumNous/new-api/ops-site`（独立 module，代码 import 标识，品牌标识按根 `CLAUDE.md` Rule 5 原样保留）。
> 仓库托管：`https://cnb.cool/lingmiaoai.com/CC/EXTENDS/new-api`（origin；module 路径与托管地址是两回事，互不影响）。

## 必读文档（按顺序）

1. `docs/superpowers/specs/2026-06-15-ops-site-shell-design.md` — 架构权威单一来源
2. `docs/superpowers/plans/_shared-contract.md` — 跨 P0-P4 共享接口/路径/命名契约
3. `docs/superpowers/specs/mockups/*.html` — 各功能页视觉与交互真值（设计基线 `_skeleton.html`）
4. 根 `CLAUDE.md` — 主站通用规则（含 Rule 5 品牌保护，强制遵守）

## 12 条铁律（违反 = PR 一票拒绝）

### 后端

1. **先读 spec 再写代码**：先读上方必读文档（spec + `_shared-contract`），再动键盘。写 plan 前说不清"做完是什么样"就别写代码。
2. **主站调用走 `Deps.Upstream(stationID)`**：禁止裸用 `net/http` 直连主站；一切主站读写经 `internal/shell/upstream`（`SQLExec` 模板化 SQL + adminREST 渠道操作）。功能模块从 `Deps` 取上游，不自持 SK、不自建 HTTP client。
3. **周期任务走 `Feature.Jobs()`**：有状态功能用 `Jobs()` 返回 interval-only `jobs.Job`，由外壳 `internal/shell/jobs` 统一调度；禁止 `time.NewTicker` / 自起 goroutine 跑周期。job 出错只记 log + 跳过本轮，不中断调度，**不写 cron_run_history**（已砍）。
4. **本地表 DDL 走 `Feature.Migrations()` + 命名空间分库**：有状态功能用 `Migrations()` 返回建表 DDL，经 `Deps.LocalDB(ns)` 取本功能独立 SQLite（`datasource` / `modeltest` / `logdegrade` / `dashboard` / `benchmark` / `authz`）；禁止跨功能共库、禁止生产 GORM AutoMigrate。薄客户端不调 `LocalDB`、`Migrations()` 返回 nil。
5. **功能页实现 `Feature` 接口**：每功能实现 `internal/shell/feature.go` 的 `Feature{ID/Title/Mount/Jobs/Migrations}`，路由前缀 `/f/<id>/`，UI 内嵌或经 `/static/`。新增功能 = 新增一个实现 `Feature` 的包并在外壳注册，不改外壳横切代码。
6. **station 注册表是寻址单一来源**：目标主站唯一真源是本地 SQLite（datasource 库 `ds_operate_stations` 表，「数据源设置 → 运营站点」页面管理），SK 以 `OPS_SECRET_KEY` AES-GCM 加密落库；registry 空起步、运行期从 DB 热加载，经 `Deps.Stations.Get(id)` 取 `{base_url, sk, uid}`。**`stations.yaml` / `OPS_SK_*` 环境变量已废弃**。禁止在功能代码硬编码主站地址或 SK。页面顶部 station 下拉只切目标、不跨站合并（D3）。
7. **SK 最小权限，禁 relay**：常规 station SK 只需「读日志(SQL query) + 管渠道(channel admin)」两种权限，**严禁请求或依赖 relay/真实调用权限**。降级判定走只读错误日志驱动，不做主动探活。
   > 例外：benchmark feature 是 ops-site 中唯一依赖 relay 真实调用权限的功能，使用独立压测 SK（单模型加密 SK > 全局加密 SK > 环境变量 `OPS_BENCH_SK`，绝不入站点注册表、不复用 station SK），仅用于压测。页面配置存 `benchmark.db`，由 `OPS_SECRET_KEY` 派生 AES-256-GCM 子密钥加密，读接口不得回显密文或明文。除此之外任何 feature 严禁依赖 relay 权限。

### 安全与边界

8. **modeltest 凭证零持久化**：禁止入库任何 SK / token / url 等凭证（测完即丢），不复用 station 注册表的 SK。模板体（name/category/prompt/params/expect，不含任何凭证）可入 modeltest 本地库以支持编辑。
9. **prod 网段白名单**：`OPS_SITE_MODE=prod` 时，所有出站目标（station base_url、被监控站点）IP 必须落 RFC1918 私网或 `OPS_SITE_PROD_ALLOWED_CIDRS`，启动期 fail-fast；dev 模式允许公网（远程联调）。
10. **不写主站库**：ops-site 自身数据只能落 `.env` 或自有命名空间 SQLite（`data/<ns>.db`）；**禁止写主站 PG/MySQL**；主站访问全部经 `Deps.Upstream` 接口，不直连主站数据库。
    > **API 优先原则**：所有主站读操作**优先走官方 REST API**（`GET /api/channel/`、`GET /api/log/` 等），经 `internal/shell/upstream` 封装为具名方法（`ChannelList`、`ErrorLogList`、`DeleteLogs` 等）。`SQLExec`（模板化 SQL）是补充手段，**仅用于官方 REST API 无法覆盖的场景**（聚合统计、多维排行、趋势序列、部门消费、quota 清理等）。新增主站读操作时，先确认官方是否有对应端点，有则必须走 REST。
    > `SQLQuery`（只读裸 SQL）：可经主站 `POST /api/sql/query` 直发裸 SELECT（受 `SqlQueryPassthroughEnabled` 开关 + SELECT 护栏 + 行数上限 + `sql_exec_logs` 审计四重约束，prod 默认关）。`SQLExec` exec（写）类仍强制走 `sql_template` 登记，不得直发。

### 前端 UI

11. **禁用原生弹窗，统一走 `OpsUI`**：严禁使用 `alert()` / `confirm()` / `prompt()`（含 `window.*` 形式）。一切二次确认走 `window.OpsUI.confirm(...)`（Promise 化，`await` 取布尔），提示走 `window.OpsUI.toast(text, {type})`，单按钮告知走 `OpsUI.alert(...)`。三者定义在全站公共 `internal/shell/server/static/shell-nav.js`，各功能页已引入 shell-nav 即可直接调用，不得自行重复实现确认弹窗。
    > 确认弹窗铁律：遮罩点击、ESC 一律**不关闭**（只吞事件），只能显式点「取消/确认」；删除等不可逆操作传 `danger:true`。
    > React 原生页面使用 `web/src/components/Feedback.tsx` 的 `useFeedback()`（`toast` / `confirm` / `alert`，参数与默认值同 `OpsUI`）实现同一语义；表单弹窗使用 `web/src/components/Overlay.tsx` 的 `Modal`（默认 `mode="form"`，遮罩与 ESC 不关闭），纯展示弹窗与抽屉才用 `mode="display"` / `Drawer`。
12. **表单模态防误触**：新增/编辑等承载用户输入的模态，**禁止点击遮罩即关闭**（`overlay.onclick -> closeModal` 是反模式）。关闭只能经显式「取消」按钮或右上角关闭键，避免误触丢失已填数据。纯展示型弹窗不受此限。

> 注：旧版铁律中的「auditor.Write 审计」「secret.Get secret store」「图表/反馈主题化包装」「单体 migrations/」已随架构演进废弃——写操作由主站 `sql_exec_logs` 审计（actor=SK 服务账号），SK 入 `.env`。Web 前端正在迁移到 React/Tailwind SPA，旧 Feature 页面先通过共享 Tailwind 样式层统一视觉，再逐步替换业务 DOM 与脚本。

## 配置分层速查

| 维度 | 走 `.env` | 走自有命名空间 SQLite |
|---|---|---|
| 修改频次 | 极少（重启生效） | 频繁（运行时立即生效） |
| 内容 | bootstrap 超管口令 / 会话与 SK 加密密钥 / 钉钉 webhook / RPA CDP 端点 / benchmark 兜底 SK | station 注册表（含加密 SK）/ 运维账号与角色 / 业务规则 / 阈值 / 降级规则 / 告警收敛状态 / 预聚合 / benchmark 在线参数及加密 SK |
| 进 git | `.env.example` 进；真实 `.env`、`data/` 不进 | `data/` 不进 git |

## 关键 env 变量

```env
OPS_SITE_MODE=prod                  # dev | prod；缺省 prod
OPS_SITE_PORT=3002                  # HTTP 监听端口（默认 3002）
OPS_ADMIN_USER=ops                  # bootstrap 超管账号（唯一能进 /admin/ 管账号/角色/审计）
OPS_ADMIN_PASSWORD=<...>            # bootstrap 超管口令（凭 env 校验，不依赖数据库）
OPS_SESSION_KEY=<≥32 byte>          # 会话 HMAC-SHA256 签名密钥
OPS_SECRET_KEY=<≥32 byte>           # 站点令牌 AES-GCM 静态加密密钥（部署必备，缺失 fail-fast）
OPS_BENCH_SK=<benchmark 专用 relay SK，铁律7 例外，绝不入站点注册表>
OPS_DINGTALK_WEBHOOK=<...>          # 钉钉共享通知（可选加 OPS_DINGTALK_SECRET 加签）
# 钉钉应用管理使用 data/dingtalk.db 加密托管，推荐超管后台在线配置。
OPS_DINGTALK_CLIENT_ID=<...>         # 可选：仅首次建库导入旧 Client ID
OPS_DINGTALK_CLIENT_SECRET=<...>     # 可选：仅首次建库导入旧 AppSecret
OPS_DINGTALK_USER_MAP=<json-or-csv>   # 可选：仅首次建库导入旧映射作为审批建议，不自动授权
# 小程序签名密钥由独立托管存储自动生成和在线轮换，不复用普通 Web 会话密钥。
OPS_DINGTALK_API_BASE_URL=https://api.dingtalk.com
OPS_RPA_CDP_URL=http://localhost:9222  # RPA 余额抓取 CDP 端点
OPS_SITE_PROD_ALLOWED_CIDRS=10.0.0.0/8,172.16.0.0/12,192.168.0.0/16
```

## 项目骨架速查

```
ops-site/
├── cmd/ops-site/main.go            # cobra: serve / version
├── .env.example
├── data/                           # 各命名空间 SQLite（不进 git）
├── web/                            # React/Tailwind SPA 源码与构建入口
├── dingtalk-miniapp/                # 原生钉钉小程序与 ding CLI 入口，配置走 .env
├── .claude/skills/ops-site-dingtalk-publish/ # 钉钉小程序标准发布技能
├── internal/
│   ├── shell/                      # 外壳 = 横切
│   │   ├── config/ auth/ authz/ station/ upstream/ jobs/ notify/
│   │   ├── localstore/ datasourcestore/ server/
│   │   └── feature.go              # Feature 接口定义
│   └── feature/
│       ├── channel/ sqltpl/ maintenance/ modeltest/ chquality/          # 薄客户端
│       └── datasource/ alert/ logdegrade/ dashboard/ benchmark/
│           logaggr/ tokenaggr/                                          # 有状态
└── docs/superpowers/               # spec + plans + mockups
```

## 红线总结

写代码前问自己 3 个问题：

1. 我读 spec + `_shared-contract` 了吗？
2. 我违反 12 条铁律的哪一条？
3. 我动的是横切外壳还是单个 Feature？改外壳要有充分理由——多数需求只该新增/改一个 Feature。
