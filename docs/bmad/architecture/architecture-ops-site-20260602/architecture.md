---
stepsCompleted: [1, 2, 3, 4, 5, 6, 7, 8]
workflowType: 'architecture'
lastStep: 8
status: 'complete'
completedAt: '2026-06-02'
inputDocuments:
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/prd/prd-ops-site-20260602/addendum.md
  - docs/bmad/prd/prd-ops-site-20260602/.decision-log.md
  - docs/bmad/briefs/brief-ops-site-20260602/brief.md
  - docs/bmad/briefs/brief-ops-site-20260602/addendum.md
  - ops-site/prototypes/html/报错大屏.html
  - ops-site/prototypes/html/渠道管理.html
  - ops-site/prototypes/html/渠道余额监控.html
  - ops-site/prototypes/html/令牌管理.html
  - ops-site/prototypes/html/号池入口.html
  - ops-site/prototypes/html/模型测试.html
uxConstraint: '严格遵循 ops-site/prototypes/html/* 视觉与交互设计语言（sidebar+topbar+main 三段布局；Noto Sans SC；slate/blue 主色 + 7 色 badge；inline SVG 图标；纯手写 CSS 无 Tailwind/CDN 框架）；只有发现设计不合理时才与 chb 确认变更'
workflowType: 'architecture'
project_name: 'ops-site (new-api 运维管理子站)'
user_name: 'chb'
date: '2026-06-02'
---

# Architecture Decision Document — ops-site

_本文档随 bmad-create-architecture workflow 协作式生成，每一步追加章节，禁止跳步。_

## Project Context Analysis

### Requirements Overview

**Functional Requirements (22 个，按 6 页 + 1 共享分组)：**

| 分组 | FR | 架构含义 |
|---|---|---|
| 4.1 配套系统门户（Portal） | FR-1 / FR-2 | 卡片元数据 CRUD + iframe 嵌入；ops-site 自有 portal_link 表；前端首页路由 |
| 4.2 渠道管理（探活接管） | FR-3 / FR-4 / FR-5 / FR-6 | **V1 唯一硬交付**。cron 探活 + 失败趋势规则引擎 + admin API 自动禁用 + 上下游对比详情。审计闭环 |
| 4.3 报错大屏 | FR-7 / FR-8 / FR-9 | 主站日志聚合（cron 抽取 → ops-site 库）+ 渠道×错误码×时间窗多维查询 + 阈值告警 + 抖动期去重 |
| 4.4 渠道余额监控 | FR-10 / FR-11 / FR-12 | 上游余额轮询 + 三态阈值分类 + 历史趋势 + 阈值告警 |
| 4.5 令牌管理（提权稽核） | FR-15 / FR-16 | 跨用户全表查询（直连主站 PG 只读）+ 写动作走主站 admin API + 审计 |
| 4.6 模型测试 | FR-19 | 手动触发单次 channel×model 测试 + 返回码/延迟展示 |
| 4.7 共享基础设施 | FR-20 / FR-21 / FR-22 | 统一 cron 框架 + 全局审计日志 + 告警通道（钉钉/邮件/webhook + 兜底邮件） |

> FR 编号有意保留 13/14/17/18 gap（PRD D5 决策），架构禁止补 gap、禁止改号。

**Non-Functional Requirements：**

- **NFR-1（不波及主站 SLA）**：读走 SqlExecAPI 只读模式 + 并发上限可配；写走主站 admin API，超时 5s + 指数退避 ×3；主站 5xx/超时不允许导致 ops-site cron 卡死（必须 timeout + 异步隔离）
- **NFR-2（性能预算）**：100+ 渠道 1 分钟周期内全部探完；报错大屏 24h 视图首屏 ≤ 2s；门户首页 ≤ 1s
- **NFR-3（可观测性）**：每条 cron job、每次主站调用、每次告警发送写历史；前端有可视化运行状态视图
- **NFR-4（DB 矩阵跟随主站）**：通过 GORM 抽象访问主站；主站换 MySQL 时 ops-site 自动跟随，不重写
- **NFR-5（易回滚）**：ops-site 整体可下线（关进程） + 主站重启探活 system option → 业务连续。无任何"下不掉"的耦合（**CC-7 兑现**）
- **NFR-6（前端栈一致性）**：与主站 `web/default` 一致（PRD 文字为 "React 19 + Base UI + Tailwind"），但**不**直接 import 主站前端组件。⚠️ 见 Open Conflict #1
- **NFR-S（安全）**：admin token / 告警 secret 走 secret store（不进 portal_link / alert_rule 明文字段）；输入校验拒绝非法 URL
- **NFR-A（审计）**：任何对主站的写动作（直接或间接）必须留 audit_log（actor / before-after / 关联规则 ID）
- **NFR-I（集成）**：与主站契约稳定性是头号工程约束；schema 漂移由 R1 编译期断言 + W0 PoC 兜底

**Scale & Complexity：**

- **规模指标**：22 FR / 9 NFR / 6 用户旅程 / 1 V1 唯一硬交付（FR-3 + FR-4 + FR-5 + FR-21 + chb 关探活 + 1 周无事故）
- **架构估算组件数**：~12 个一级组件（前端 6 页 + 后端 6 模块 + 共享：cron 调度器、告警分发器、审计日志、admin client、PG client、归档器、secret store、月度自检）
- **主域**：full-stack（独立 Go 后端 + 独立 React 前端 + 独立 SQLite 自有库 + 跨进程集成主站）
- **复杂度评级**：**medium-high** — 业务功能 6 页本身复杂度 medium，但跨进程集成（主站 PG schema 漂移敏感 + admin API 错误处理 + cron 性能预算 + 跨 DB 矩阵）把整体抬到 medium-high
- **Tier**：Tier 4 棕地改造（按 aib 决策树）— 独立子站新建但与主站强耦合；走完整 Phase 0-11

### Technical Constraints & Dependencies

**硬约束（不可违反）：**

1. **C1 主站零代码改动** — Go 源码、API、schema 都不被本项目修改。增量必须落在独立进程
2. **C2 直连主站 PG（只读）** — 走 PR #29 SqlExecAPI；GORM 抽象跟随主站；禁止 ops-site 写主站任何表
3. **C3 写动作走主站 admin API** — 禁用渠道、改令牌等；超时 5s、指数退避、最终失败写审计 + 告警
4. **C4 自有 SQLite 库** — ops-site 审计/配置/cron/探活/余额/告警/portal 全部落自有库
5. **C5 90 天滚动 + 月归档** — 归档文件名 `ops-site-archive-YYYYMM.db`
6. **C6 内网/VPC 部署** — V1 不开公网；reverse proxy 前置
7. **C7 前端不 import 主站组件** — 同栈不同代码库（避免反向耦合）
8. **C8 W0 PoC 必须先验证** — PG schema 一致性 + admin API 集成 + 共享基础设施可达性 全部通过才进 W1

**集成契约（NFR-I）：**

- 主站 PG schema：`channels`、`tokens`、`users`、`logs` 等核心表 → ops-site 通过 GORM model 直接复用
- 主站 admin API：`PUT /api/channel/<id>` 禁用、`PUT /api/token/<id>` 改令牌等
- 主站 SqlExecAPI（PR #29）：`POST /api/sql/exec` 只读模式，并发上限可配

**外部依赖（V1 范围内）：**

- 上游 AI provider（探活 + 余额查询，按 channel.type 分支：openai/claude/gemini/azure/aws/...）
- 告警通道：钉钉 webhook / SMTP（兜底邮件）/ 通用 webhook
- 共享基础设施（待 Step 3 starter 决策）

### Cross-Cutting Concerns Identified

1. **跨进程契约稳定性（最高级）**：主站 schema 漂移、admin API 变更、SqlExecAPI 行为变化 → 三道兜底（编译期断言 + W0 PoC + R5 月度自检 cron）
2. **统一 cron 框架（FR-20）**：探活、聚合、余额轮询、月度自检、归档 5 类 job 共用同一调度器；统一历史表 + 失败阈值告警
3. **统一审计（FR-21）**：所有写主站动作（人工 + 自动）必须留审计；actor 区分 `ops-site:user:<id>` vs `ops-site:auto:<rule-id>`
4. **统一告警分发（FR-22）**：错误趋势 / 余额阈值 / cron 失败 / 月度自检失败 共用告警通道；抖动期去重（默认 15min）；兜底邮件通道独立
5. **secret 隔离（NFR-S）**：admin token / 告警 webhook secret / SMTP 凭据全部走 secret store；DB 表禁止存明文
6. **跨 DB 矩阵（NFR-4）**：ops-site 自有库 = SQLite；主站访问 = SQLite/MySQL/PG（三选一跟随主站）→ 两套 GORM dialect 在同进程内并存
7. **可回滚（NFR-5）**：进程下线 + 主站重启探活 → 业务连续；架构禁止引入"主站需要协同回滚"的耦合
8. **观测一致性（NFR-3）**：每个 cron run / 每次主站调用 / 每次告警发送 都要有结构化历史记录 + 前端可视化
9. **设计语言数字化（design tokens）**：原型的调色板/字体/间距/圆角/阴影/badge 7 色规则必须先抽成可被 L3 组件库消费的 token（CSS variables 或 Tailwind theme 扩展），不让 6 页各自硬编码。这是 L1（设计语言，源于原型）落到 L3（实现机制）的桥梁
10. **内部系统审美原则（implicit）**：chb 显式授权 "简单 + 实用 优先"。约束下游所有 step：避免过度抽象、过度组件化、过度工具链；优先选成熟稳定方案而非"看起来更好"的新潮选型

### Open Conflicts to Resolve in Later Steps

经 First Principles 剥层 + chb 反馈澄清（2026-06-02），原 4 条 Open Conflict 收敛为 1 个真正的架构决策 + 3 条已澄清规约：

| 编号 | 类型 | 状态 | 说明 |
|---|---|---|---|
| **C1（重写）** | UX 与栈分层（已澄清，非冲突） | resolved-as-spec | 见下方 §UX 与实现栈分层契约 |
| **C2（保留）** | 图表方案 | open → Step 7 决策 | 内部系统优先"简单+实用"，倾向成熟库（chb 倾向 ECharts，待综合评估给意见、由 chb 决策）。约束：能被主题化对齐原型设计语言 |
| ~~C3~~ | nav 命名/顺序 | dropped | chb 反馈：合理即可，非架构问题 |
| ~~C4~~ | Portal vs 号池入口 | resolved-as-spec | 见下方 §Portal 设计澄清 |

#### UX 与实现栈分层契约（取代原 Conflict #1）

chb 反馈核心：**原型给的是"布局 + 元素 + 设计语言（美感）"，不是"必须照抄的代码"。内部系统优先"简单 + 实用"。**

由此分层固化（下游所有 step 严格遵守，禁止再做"对齐 vs 不对齐"二选一讨论）：

| 层 | 约束源 | 内容 | 是否可改 |
|---|---|---|---|
| L0 build/runtime | PRD NFR-6 | React 19 + 主站 `web/default` 工具链同款 | 不可改 |
| L1 设计语言（视觉 + 美感） | 原型 | 调色板（slate/blue 主 + 7 色 badge）/ Noto Sans SC / 间距 / 圆角 / 阴影 / inline SVG stroke 图标 | **不可改**（原型即规约）|
| L2 IA + 布局 | 原型 | sidebar+topbar+main 三段；sidebar nav；topbar title+time+avatar；page-header+page-sub | **不可改** |
| L3 实现机制（CSS/组件库）| Step 7 决策 | 候选：① TailwindCSS 配合主题化原型 token（默认推荐，符合 chb"简单实用"+ 服务端渲染立场）② Base UI + 主题 ③ 自研轻组件 + Tailwind | **可改**（Step 7） |
| L4 图表 | Step 7 决策 | 候选：ECharts（chb 倾向）/ Recharts / 自绘。约束：能主题化为 L1 视觉 | **可改**（Step 7） |

执行规则：
- 任何 page 设计/Story 拆分 **不得**重新设计 L1/L2，必须复用原型 token + 布局
- 任何对原型设计的"觉得不合理"，必须先与 chb 确认再改（chb 显式授权）
- L3 不要求"代码搬运"原型 HTML；允许把原型 HTML 当模板用 Tailwind 重写
- "简单 + 实用"是审美原则：避免过度抽象、过度组件化、过度工具链

#### Portal 设计澄清（取代原 Conflict #4）

原型的"号池入口"页是**设计错误**（chb 明确）。正确语义：

- 这一页是 **"业务支撑系统快捷入口"**（不限于号池），所有团队配套子系统在此聚合
- 视觉沿用原型的 **region-tabs 形态**（顶部 TAB 切换分类 + 类目内卡片）
- 数据模型：`portal_link` 表（PRD §4.1 FR-1/FR-2 已定义，N≥1）
- TAB = `portal_link.category`（类目，例如：号池 / 工具 / 其它 region 部署）
- 类目下的卡片 = 同 category 的 portal_link 列表
- ops-site 内可配置（FR-2 写动作 → audit_log）
- 入口页面内部的页面命名沿用 PRD 词条 "Portal 配套系统门户"，nav 文案可保持原型"号池入口"或改为"配套系统"，由 Step 8 决定（chb 已授权"合理即可"）

跳转语义：原 PRD §4.1 写 "iframe 打开"。原型实测无 iframe，是**链接卡片**形态。Step 7 决策跳转方式（候选：新标签页 / iframe / 弹层），缺省**新标签页**（最简单、不被 X-Frame-Options 限制）。这是 PRD 与原型间的 minor gap，登记到下游 design doc。

## Starter Template Evaluation

### Primary Technology Domain

**Full-stack split-deployment** — Go backend (HTTP + cron worker 同进程) + React SPA frontend，前后端构建产物分离但同 monorepo。

### Stance: 不引入封装框架

依据 Step 2 已锁定的 CC-10「内部系统简单实用优先」与现有主站工程风格（主站本身亦无 starter，平铺目录 + Gin + GORM v2），ops-site 不套用 NestJS 风格 / clean-architecture 模板 / 微服务框架。手写最小骨架 + 严格分层是更契合"运维子站"性质的选择。

### Backend Starter Decision

**选定方案：手写最小骨架 + 复用主站 Go module。**

**Module 路径**：`github.com/QuantumNous/new-api/ops-site`（monorepo 子路径），使 ops-site 直接 `import` 主站 `model/` 包以兑现 NFR-4「DB 矩阵跟随主站」。

**已决定的技术栈（与主站对齐）：**

| 项 | 选择 | 版本（跟随主站 go.mod） |
|---|---|---|
| Language | Go | 1.25.1 |
| HTTP framework | `github.com/gin-gonic/gin` | v1.9.1 |
| ORM | `gorm.io/gorm` | v1.25.2 |
| 自有库 driver | `gorm.io/driver/sqlite`（via `github.com/glebarez/sqlite`） | v1.9.0 |
| 主站访问 driver | 复用主站现有（mysql/postgres/sqlite 三选一） | 跟随 |
| Cron 调度器 | `github.com/go-co-op/gocron/v2` | latest（2026 活跃维护） |
| Config / env | `github.com/joho/godotenv` + `github.com/spf13/cobra` | 跟随主站 |
| Logger / common | 直接 import 主站 `common/`、`logger/` | N/A |
| HTTP client（探活/admin/balance） | `net/http` + 主站现有 `common/` 工具 | N/A |

**为什么选 `go-co-op/gocron/v2` 而非主站没有的 `robfig/cron/v3`：**
- gocron v2 提供 tag/group 注册、`WithEventListeners` 失败钩子、`WithStartTime`/`WithLimit` 等运行时控制，匹配 CC-2「统一 cron 框架 + 失败阈值告警」要求
- robfig/cron v3 仅提供时间触发，要自己写 run history + 失败计数 wrapper
- gocron v2 仍活跃维护（2026-04-20 最新发布）

**骨架（按 W0 PoC + W1 共享基础设施 + W2-6 6 页 顺序填充）：**

```
ops-site/
├── go.mod                          # module github.com/QuantumNous/new-api/ops-site
├── cmd/ops-site/main.go            # 启动入口：load config → init opsdb → register cron → start gin
├── internal/
│   ├── server/                     # gin route + middleware (auth/cors/recover)
│   ├── handler/                    # 6 模块 HTTP handler
│   │   ├── portal/                 # FR-1, FR-2
│   │   ├── channel/                # FR-3 ~ FR-6
│   │   ├── dashboard/              # FR-7 ~ FR-9 (报错大屏)
│   │   ├── balance/                # FR-10 ~ FR-12
│   │   ├── token/                  # FR-15, FR-16
│   │   └── modeltest/              # FR-19
│   ├── service/                    # 业务服务层
│   │   ├── probe/                  # 探活引擎 (per-channel.type 适配)
│   │   ├── degradation/            # 失败趋势规则引擎 (FR-4)
│   │   ├── aggregator/             # 主站日志聚合 cron (报错大屏)
│   │   ├── balancepoll/            # 上游余额轮询 cron
│   │   ├── selfcheck/              # R5 月度自检 cron
│   │   ├── archiver/               # 90 天滚动 + 月归档 cron
│   │   ├── alerter/                # 告警分发器 (FR-22)
│   │   └── auditor/                # 审计写入 (FR-21)
│   ├── repo/
│   │   └── opsdb/                  # ops-site 自有 SQLite GORM model + queries
│   │                               # （原 mainstation/ 已废弃 → spec 归入 internal/schemaassert/mainstation_spec.go，Story 0.2）
│   ├── upstream/
│   │   ├── adminclient/            # 主站 admin API client (写动作)
│   │   ├── sqlexecclient/          # 主站 SqlExecAPI client (只读路径 wrapper)
│   │   └── providerclient/         # 上游 AI provider 探活 + 余额查询
│   ├── cron/                       # gocron 调度器封装 + run history + 失败阈值告警
│   ├── secret/                     # admin token / webhook secret 加密存储
│   ├── schemaassert/               # 启动期 GORM schema 漂移断言 (W0 PoC 验证项)
│   └── config/                     # 配置加载 + 验证
├── migrations/                     # ops-site 自有 SQLite 迁移脚本
├── web/                            # 前端构建产物 embed (复制 web/default 骨架)
├── Dockerfile
└── README.md
```

**初始化命令（W0 第 1 天执行）：**

```bash
mkdir -p ops-site/{cmd/ops-site,internal/{server,handler,service,repo/opsdb,upstream,cron,secret,schemaassert,config},migrations,web}
cd ops-site
go mod init github.com/QuantumNous/new-api/ops-site
go mod edit -replace github.com/QuantumNous/new-api=../
go get github.com/gin-gonic/gin@v1.9.1
go get gorm.io/gorm@v1.25.2
go get github.com/glebarez/sqlite@v1.9.0
go get github.com/go-co-op/gocron/v2
```

> Note: `replace` 指令使 ops-site 在 monorepo 内直接 import 主站当前 working copy；CI/部署期可改回正式 module path。

### Frontend Starter Decision

**选定方案：复制 `web/default` 骨架，不重新生成。**

理由：
- L0 NFR-6 强约束 = 与主站 `web/default` 工具链**完全同款**
- 主站 `web/default` 已选定 React 19.2.4 + Tailwind 4.2.2 + Base UI 1.4.1 + shadcn 3.7 + Rsbuild 2.0.1 + Bun + TanStack Router/Query/Table + i18next + lucide-react 等 60+ 依赖
- 用 `create-rsbuild --template react-ts` 重新生成需手动追齐 30+ 依赖版本，引入版本漂移风险，违反 CC-10

**已决定的前端技术栈（继承自 web/default）：**

| 项 | 选择 | 版本 |
|---|---|---|
| Build tool | Rsbuild | ^2.0.1 |
| Package manager | Bun | latest |
| React | React + ReactDOM | ^19.2.4 |
| Language | TypeScript | ~5.9.3 |
| Styling | Tailwind CSS + `@tailwindcss/postcss` | ^4.2.2 |
| Headless 组件库 | `@base-ui/react` + `shadcn` (CLI) | 1.4.1 / 3.7.0 |
| 实用合成 | `class-variance-authority` + `clsx` + `tailwind-merge` | 0.7.1 / 2.1.1 / 3.5.0 |
| Routing | `@tanstack/react-router` | ^1.168.23 |
| Server state | `@tanstack/react-query` | ^5.95.2 |
| Table | `@tanstack/react-table` + `@tanstack/react-virtual` | ^8.21.3 / ^3.13.18 |
| Form | `react-hook-form` + `@hookform/resolvers` + `zod` | ^7.71.0 / ^5.2.2 / ^4.3.6 |
| Charting (主) | `@visactor/react-vchart` (VChart 2) | ^2.0.13 |
| Charting (辅) | `recharts` | 3.8.0 |
| Icons (默认) | `lucide-react` | ^1.7.0 |
| Icons (备) | `@hugeicons/react`、`@lobehub/icons`、`react-icons` | 跟随 |
| i18n | `i18next` + `react-i18next` + browser-languagedetector | 跟随 |
| 字体 | Noto Sans SC (原型规约) + 现有 `@fontsource-variable/public-sans` | 自加 |
| Test | Vitest | ^4.1.6 |
| Lint / Format | ESLint 10 + Prettier 3 + typescript-eslint + prettier-plugin-tailwindcss | 跟随 |
| 项目工具 | `knip` (dead code) + `cz` (commit) | 跟随 |

> ⚠️ **Step 2 §UX 与实现栈分层契约 Conflict #2 收敛：** 主站 `web/default` 已同时安装 VChart（主）+ Recharts（辅），所以图表选型在 L4 是"二选一或并用"而非"自绘 vs 引库"。Step 7 评估时应优先比较 VChart 与 ECharts（VChart 是 ECharts 同生态字节系替代品，与主站既有依赖一致）；ECharts 引入意味着新增依赖，需与"简单实用 + 主站已有 VChart"权衡。

**初始化命令（W0 第 1 天执行，紧跟后端）：**

```bash
# 1) 复制 web/default 骨架（仅工程文件，不复制业务 src）
cd ops-site
cp -r ../web/default/{rsbuild.config.ts,postcss.config.mjs,tsconfig.json,tsconfig.app.json,tsconfig.node.json,components.json,knip.config.ts,vitest.config.ts,eslint.config.js,scripts,public} web/
cp ../web/default/.prettierrc* web/ 2>/dev/null || true

# 2) 起新 package.json（精简：只保留 ops-site V1 真正用到的依赖）
cd web
bun init -y
# 然后手工编辑 package.json：scripts 完全照抄 web/default；
# dependencies 仅保留：react / react-dom / @base-ui/react / class-variance-authority / clsx /
#   tailwind-merge / lucide-react / @tanstack/react-router / @tanstack/react-query /
#   @tanstack/react-table / @tanstack/react-virtual / react-hook-form / @hookform/resolvers / zod /
#   i18next / react-i18next / i18next-browser-languagedetector / dayjs / axios /
#   @visactor/react-vchart / @visactor/vchart / sonner（toast）/ @fontsource-variable/public-sans /
#   tw-animate-css / shadcn (devDep)；图表库在 Step 7 决定后增减
bun install

# 3) 初始化 src 目录
mkdir -p src/{routes,components,features/{portal,channel,dashboard,balance,token,modeltest},api,i18n/locales,styles,lib}

# 4) 抽离原型设计 token（CC-9）到 src/styles/tokens.css
#    - slate/blue 调色板、间距、圆角、阴影、badge 7 色 → CSS variables
#    - Tailwind 4 @theme inline 引用 tokens.css

# 5) 启动 dev
bun run dev
```

### Architectural Decisions Made by Starter Choice

后端骨架（Option A）替我们做的决策：

- **目录分层**：handler / service / repo / upstream / cron 五层，禁止跨层短路
- **配置加载**：env first（`joho/godotenv`），其次 cli flag（`spf13/cobra`），与主站完全对齐
- **HTTP 框架**：Gin（与主站一致，复用 middleware 经验）
- **ORM 双实例**：`opsdb *gorm.DB`（SQLite，自有库）+ `mainStationDB *gorm.DB`（跟随主站）；Wire/init 时建立两个独立连接池，**禁止 cross-DB JOIN**（CC-6）
- **Cron 框架**：gocron v2，所有 job 通过 `internal/cron` 包装注册，自动写 `cron_run_history`
- **测试组织**：`*_test.go` 同包；集成测试用 `testdata/` + `httptest`，遵循主站现有约定
- **embed**：前端 `dist/` 通过 `go:embed` 内嵌进二进制（与主站发布形态一致）

前端骨架（Option α）替我们做的决策：

- **构建管线**：Rsbuild + PostCSS + Tailwind v4 plugin（无 Vite/Webpack 选择困扰）
- **样式机制**：Tailwind 4 utility + `@theme inline` 设计 token + cva 变体合成（CC-9 兑现路径）
- **路由**：TanStack Router（file-based + type-safe），6 页 = 6 routes
- **数据获取**：TanStack Query 全局 client + 后端 OpenAPI/REST contract（Step 6 决策）
- **i18n**：i18next 同主站，初期 zh + en（PRD 词条原样）
- **icon 默认**：`lucide-react`；与原型 inline SVG stroke 风格天然兼容；不再引 hugeicons/lobehub（精简，CC-10）
- **测试**：Vitest + 组件测试；E2E 留 Phase 9 (gstack-qa) 决策
- **lint/format**：ESLint 10 + Prettier 3 + prettier-plugin-tailwindcss（class 自动排序）

### Note: Project initialization is the first implementation story

W0 PoC 第 1 天的产出 = 上述两条初始化命令执行完成 + 一个 `/health` 接口返回 OK + 一个 React 空白首页可以加载并显示原型设计 token（如背景色、字体、一个 sidebar 占位）。这条 story 是 V1 hard-done 链路的零号石头，必须在 W0 PoC 通过率验证之前先落地（否则 PoC 无环境可跑）。

## Core Architectural Decisions

### Decision Priority Analysis

**Critical Decisions (Block Implementation):** D1.1 / D1.2 / D2.1 / D2.2 / D2.4 / D3.1 / D3.2 / D3.3 / D3.5 / D4.1 / D4.2 / D5.1 / D5.2 / D5.3 / D5.5

**Important Decisions (Shape Architecture):** D1.3 / D1.4 / D2.3 / D3.4 / D4.3 / D4.4 / D4.5 / D5.4 / D5.6

**Deferred to V2 / Post-MVP:** Redis 缓存、分布式锁/leader election、熔断器、Prometheus 服务接入、SSR、独立 ops-site 发布管线

### Data Architecture

**D1.1 [Critical] ops-site 自有库表清单（12 张主表）**

| 表 | 用途 | 来源 | 保留策略 |
|---|---|---|---|
| `portal_link` | Portal 卡片元数据 + category | FR-1/2 | 永久 |
| `degradation_rule` | 探活失败趋势规则定义 | FR-4 | 永久 |
| `probe_history` | 探活历史（每 cron 周期 × 渠道） | FR-3, NFR-3 | 90 天滚动 |
| `error_aggregation` | 报错大屏聚合结果 | FR-7/8/9 | 90 天滚动 |
| `balance_threshold` | 渠道余额阈值 | FR-11 | 永久 |
| `balance_history` | 余额轮询历史 | FR-10/12 | 90 天滚动 |
| `alert_rule` | 告警规则定义 + 抖动期 | FR-9, FR-22 | 永久 |
| `alert_history` | 告警发送历史（含去重 key） | FR-22, NFR-3 | 90 天滚动 |
| `cron_run_history` | cron job 执行历史 | FR-20, NFR-3 | 90 天滚动 |
| `audit_log` | 审计日志 | FR-21, NFR-A | **永久** |
| `secret_store` | 加密 secret（admin token / webhook / SMTP） | NFR-S | **永久** |
| `system_config` | ops-site 自身可配置项 | 运维 | 永久 |

落 DDL 在 Step 6 (Storage & Data) 完成。

**D1.2 [Critical] 数据保留 + 归档**
- 90 天滚动（仅历史类 5 表）；月初 cron 把 90 天前数据写 `ops-site-archive-YYYYMM.db`
- `audit_log` 与 `secret_store` 永久保留，不滚动不归档
- 归档库为独立 SQLite 文件，不参与运行时查询

**D1.3 [Important] 数据校验**
- HTTP 边界：`go-playground/validator/v10`（与主站一致）
- DDL：`migrations/` 目录手工迁移文件；**禁止**生产开 GORM AutoMigrate
- 主站 GORM model：在 ops-site 内只读 + 启动期 schema 断言（CC-1）

**D1.4 [Important] 缓存策略**
- V1 不引入 Redis（CC-10）
- 内存缓存（rules / portal_link / 阈值）：`sync.Map` + 60s TTL；写动作主动 invalidate
- 主站 Redis 不复用（避免 cross-process 状态污染）

### Authentication & Security

**D2.1 [Critical] 操作员认证 — 复用主站 admin 登录**
- 前端跳主站登录页 → 取主站 cookie/JWT → ops-site 信任并校验
- ops-site `middleware/auth.go` 把 `Authorization` header 转发到主站 `/api/user/self` 验证
- 审计 `actor=ops-site:user:<mainstation_user_id>`
- ⚠️ 依赖：D5.5 域名规划必须支持同源 cookie 或显式 CORS 白名单

**D2.2 [Critical] secret 加密**
- 主密钥：env `OPS_SITE_SECRET_KEY`（≥ 32 byte），缺失则启动失败
- 算法：AES-256-GCM；nonce 随机；密文 base64 入 `secret_store.value`
- 禁止把 secret 明文塞进 `portal_link.url` / `alert_rule.target` 等业务字段

**D2.3 [Important] HTTP 安全 middleware**
- CORS：白名单（reverse proxy 域名）
- CSRF：复用主站 cookie + SameSite=Lax
- gzip：`gin-contrib/gzip`（同主站）
- 限流：单 IP 60 req/s，用 `golang.org/x/time/rate` 或主站 `common/limiter`

**D2.4 [Critical] 主站 admin API 服务账号**
- 主站 admin token 存 `secret_store`，chb 启动期一次性配置
- 所有 ops-site → 主站写动作（auto + user）共用同一 token；调用者区分由 ops-site `audit_log.actor` 兜底
- token 失效检测：调用 401 → 写 audit + 触发告警，cron 不卡死

### API & Communication Patterns

**D3.1 [Critical] API 风格 — REST + JSON**
- 路径：`/api/v1/<resource>/<action>`
- 错误信封：`{ "success": false, "code": "<machine_code>", "message": "<human msg>" }`（沿用主站）
- 不引 GraphQL / RPC（CC-10）

**D3.2 [Critical] OpenAPI 文档**
- 手写 `ops-site/docs/openapi.yaml`，不引 swag/oapi 生成器
- dev mode 内嵌 swagger-ui CDN，生产关闭
- **编写责任与节奏**：W1 共享基础设施阶段产出 v1 skeleton（路径列表 + envelope schema 共用定义 + 6 域 tag 占位）；W2-6 每加一个 handler，PR 必须同步更新对应 path（PR checklist 第 1 条）；遗漏 = PR review 拒绝合并

**D3.3 [Critical] 错误处理标准**
- 4xx：业务错误，envelope `code` 是 machine code
- 5xx：系统错误（DB / 主站不可达），envelope `code = internal_error`
- 主站调用错误（5xx/超时/重试耗尽）→ ops-site 内部转 5xx 或可恢复 4xx；**不直接透传主站错误**

**D3.4 [Important] 服务间通信（ops-site → 主站）**
- HTTP only；`net/http` 自包装 `internal/upstream/{sqlexecclient,adminclient}`
- 超时：5s（NFR-1）；重试：写动作指数退避 ×3，读动作不重试
- 熔断：V1 不引入；timeout + retry 兜底

**D3.5 [Critical] 主站访问模式 — HTTP-only**
> ⚠️ 强制澄清 PRD §11.2 用语：所有主站访问走 HTTP（SqlExecAPI 读 + admin API 写），主站 DB 端口**不**对 ops-site 暴露。
- 理由：CC-1 契约稳定 + 主站 DB 端口收敛 + SqlExecAPI 自带行数上限/超时/审计
- **复用 model 类型 ≠ 复用 DB 连接**（澄清 NFR-4）：ops-site 仅 import 主站 GORM model **类型定义**（用于 `schemaassert` + JSON DTO 反序列化），不持有主站 `*gorm.DB` 实例；运行时所有读取走 `internal/upstream/sqlexecclient/` HTTP，`schemaassert` 启动期亦通过 `sqlexecclient` 拉 `information_schema` 比对（spec 反射快照见 `internal/schemaassert/mainstation_spec.go`，Story 0.2 落地）

### Frontend Architecture

**D4.1 [Critical] 状态管理**
- Server state：`@tanstack/react-query` ✓（starter）
- Client state：默认 React `useState`/`useReducer`；不引 Redux/Zustand/Jotai（CC-10）

**D4.2 [Critical] 路由 — TanStack Router**（starter ✓）file-based；6 路由 + 共享 sidebar+topbar layout

**D4.3 [Important] 组件分层**
- `pages/<page>` ≤ 200 行 TSX
- `features/<domain>/` 业务组件 + hooks + api 三件套
- `components/` 跨 page 复用纯 UI（严格对齐原型 L1/L2 token）
- `lib/` 纯函数工具

**D4.4 [Important] 性能**
- 表格走 `@tanstack/react-virtual`（starter ✓）
- 图表 lazy load（路由级 dynamic import）
- V1 不做 SSR

**D4.5 [Important] Bundle 优化**
- Rsbuild 默认 split chunks
- 图表库（Step 7 决策）单独 chunk
- icon 只引 `lucide-react` 一个

### Infrastructure & Deployment

**D5.1 [Critical] 部署形态**
- 单二进制 + 静态产物 embed（同主站）（**CC-7 可回滚兑现路径**：进程下线 = ops-site 整体不可用，主站不受影响）
- 构建：`cd ops-site/web && bun run build` → `cd ops-site && go build -o ops-site ./cmd/ops-site`
- Docker：复制主站 multi-stage Dockerfile 模式
- 端口：`OPS_SITE_PORT`（env，默认 3001，避开主站）

**D5.2 [Critical] 配置管理**
- env file（`joho/godotenv`） + env vars 覆盖
- 必填项启动期校验：`OPS_SITE_SECRET_KEY` / `OPS_SITE_MAIN_STATION_URL` / `OPS_SITE_PORT`
- secret 类（admin token / webhook）从 `secret_store` 读取，启动期 bootstrap 一次

**D5.2.1 [Critical] 主站 URL / DB 网络边界（dev vs prod 强制分离）**

ops-site 通过 `OPS_SITE_MAIN_STATION_URL`（主站 admin API + SqlExecAPI 入口）与主站交互。两种运行模式：

| Mode | `OPS_SITE_MAIN_STATION_URL` 允许范围 | `OPS_SITE_MAIN_STATION_DB_URL`* | 启动期校验 |
|---|---|---|---|
| `dev`（开发） | 任意可达地址，**允许公网**（如 `https://prod.example.com`）便于本地联调 | 同上，**允许公网** | 不强制 |
| `prod`（生产） | **必须**内网/VPC（10.x / 172.16-31.x / 192.168.x / 自定义白名单 CIDR） | 同上，**必须**内网 | **fail-fast** |

*Note：`MAIN_STATION_DB_URL` 仅当 chb 后续选择直连 PG 模式（D3.5 当前为 HTTP-only，此变量保留为可选）。

**实现：**
- 由 `OPS_SITE_MODE` env 显式声明（`dev` / `prod`），缺失则 `prod`（默认更严格）
- 启动期 `internal/config/network_guard.go`：解析 URL → DNS 解析 → 检查 IP 是否在 RFC1918 私网段或配置 CIDR 白名单
- 不通过 → 启动失败 + 日志写明拒绝原因（`refused: prod mode requires private/whitelisted IP, got 203.0.113.x`）
- 白名单 CIDR 通过 env `OPS_SITE_PROD_ALLOWED_CIDRS=10.0.0.0/8,...` 配置（应对自定义 VPC 段）
- 配套：`config.IsDev()` / `config.IsProd()` 两个布尔，下游可在 dev 模式放宽 CORS、关闭某些限速等

**理由：**
- 防止生产环境运维误把 ops-site 指向公网主站，造成数据/凭据泄漏
- dev 模式不强制是为了远程调试不被卡死（CC-10 简单实用 + 实际调试痛点）

**D5.2.2 [Critical] 配置分层 — .env vs ops-site 自有 SQLite（C4 兑现细则）**

> 强约束：ops-site **自身**所有配置与数据**只**落两处 — `.env` 文件 或 ops-site 自有 SQLite。**禁止**任何 ops-site 自身配置/数据写入主站 PG/MySQL（C4 / NFR-S）。

**分层规则：**

| 维度 | 走 `.env` | 走自有 SQLite |
|---|---|---|
| 修改频次 | 极少（部署期定 + 重启生效） | 频繁（运行时可改 + 立即生效） |
| 修改人 | chb / 运维（机器登录） | 操作员（Web 界面，必经审计） |
| 内容性质 | 启动期必需的基础设施寻址 / 主密钥 / 模式开关 | 业务规则 / 阈值 / 文案 / 卡片 / 告警通道目标 |
| 是否进 git | `.env.example` 进，真实 `.env` 不进 | 完全不进 git（`./data/` 在 `.gitignore`） |
| 是否被审计 | 否（机器配置） | **是**（写入必经 `auditor.Write`，CC-3 / FR-21） |

**走 `.env` 的清单（启动期加载，重启生效）：**

```env
# === 运行模式 ===
OPS_SITE_MODE=prod                          # dev | prod；缺省 prod
OPS_SITE_PORT=3001
OPS_SITE_DB_PATH=./data/ops-site.db          # 自有 SQLite 路径
OPS_SITE_ARCHIVE_DIR=./data/archive           # 归档库目录

# === 主密钥（不入库） ===
OPS_SITE_SECRET_KEY=<≥32 byte>               # 业务 secret 加解密主密钥（D2.2）

# === 主站接入（D5.2.1 网络铁律） ===
OPS_SITE_MAIN_STATION_URL=https://main.internal
OPS_SITE_MAIN_STATION_DB_URL=                # 仅当未来切到直连 PG 时填，V1 留空
OPS_SITE_PROD_ALLOWED_CIDRS=10.0.0.0/8,172.16.0.0/12,192.168.0.0/16

# === 主站 admin 服务账号 bootstrap（首次启动后写入 secret_store，env 可清空） ===
OPS_SITE_ADMIN_TOKEN_BOOTSTRAP=<token>        # 仅 bootstrap 用，非长期凭据来源

# === 日志 / 观测 ===
OPS_SITE_LOG_LEVEL=info
OPS_SITE_LOG_FORMAT=json

# === 限速 / 超时（基础设施级） ===
OPS_SITE_HTTP_TIMEOUT_MS=5000
OPS_SITE_RATE_LIMIT_PER_IP=60
```

**走自有 SQLite 的清单（运行时可改，写动作必经审计）：**

| 表 | 数据性质 | 是否 Web UI 可改 |
|---|---|---|
| `system_config` | ops-site 业务级配置：探活间隔、归档周期、抖动期、行数上限等 | ✅（管理页） |
| `portal_link` | Portal 卡片元数据 | ✅（FR-2） |
| `degradation_rule` | 探活失败趋势规则 | ✅（FR-4） |
| `balance_threshold` | 渠道余额阈值 | ✅（FR-11） |
| `alert_rule` | 告警规则定义 + 抖动期 | ✅（FR-9 / FR-22） |
| `secret_store` | 业务 secret（admin token / 钉钉 webhook / SMTP 密码 / 通用 webhook token） | ✅（管理页，仅显示掩码） |
| `probe_history` / `error_aggregation` / `balance_history` / `alert_history` / `cron_run_history` | 历史数据 | ❌（只读浏览） |
| `audit_log` | 审计日志 | ❌（只读，permanent） |

**`.env` vs `system_config` 选择决策树：**

```
新配置项 → 是否启动期就需要？
├─ Yes → 是否运维机器层面？
│   ├─ Yes → .env
│   └─ No (业务级) → system_config (启动期 + 运行期都从这里读)
└─ No (运行时可调) → system_config
```

**强制路径：**
- 任何 ops-site 自身的持久化数据（包括但不限于 12 张主表）**必须**通过 `internal/repo/opsdb/` GORM 实例写入；**禁止**写主站 PG/MySQL
- 主站读取 100% 走 `internal/upstream/sqlexecclient/` HTTP（read-only enforcer 由 sqlexec API 在主站侧保证）；ops-site 进程内**不持有**主站 `*gorm.DB` 实例
- 配置加载入口 `internal/config/config.go`：`.env` 项严格 typed struct + 启动期校验；`system_config` 项通过 `service/config_service` 运行时读写并加 60s 内存缓存（D1.4）

**理由：**
- 主库（主站 PG/MySQL）属于"主站资产"，ops-site 写入会造成数据所有权混乱、迁移风险扩散、回滚耦合（违反 CC-7）
- 自有 SQLite 完全自治：备份、回滚、删库重建都不影响主站
- `.env` vs `system_config` 分层可让"必须重启的基础配置"和"运维操作员可即时调整的业务参数"边界清晰，避免任何一边膨胀

**D5.3 [Critical] CI/CD**
- 复用主站 CI 流水线（同 monorepo），新增 ops-site 构建 + 测试 job
- V1 与主站一起发版，不单独发；V2 可拆
- **CC-7 兑现**：发布失败可独立回滚 ops-site 二进制（main 站二进制不变即可恢复，无 schema 协同迁移）

**D5.4 [Important] 监控与日志**（**CC-8 观测一致性兑现**）
- 日志：直接 import 主站 `logger/`（CC-10）
- 结构化字段：`actor`、`rule_id`、`channel_id`、`upstream`、`cron_job` 等核心维度
- `/health` + `/metrics`（Prometheus 风格 endpoint，V1 不接服务）
- 告警走 FR-22 通道，与监控解耦
- 三类历史表 (`cron_run_history` / `audit_log` / `alert_history`) 共同构成**全链路可观测三元组**：何时跑过什么 cron / 谁做过什么写动作 / 何时发过什么告警，前端可视化（CC-8）

**D5.5 [Critical] 域名 + 反向代理**
- V1 候选：`ops.<internal-domain>`（独立子域）或主站同域子路径 `/ops/`（chb 选定）
- 复用现有内网 ingress（PRD §11.3 假设）
- ⚠️ D2.1 cookie 同源依赖此项落地

**D5.6 [Important] 扩缩容**
- V1 单实例（无水平扩展需求）
- cron 单进程跑，不引入分布式锁 / leader election
- 假设登记：渠道数 ≤ 200 时单实例满足 NFR-2 性能预算；超过时再改

### Decision Impact Analysis

**Implementation Sequence（W0 → W7）：**
1. **W0 PoC**：D5.1 骨架 + D2.4 admin token + D3.4 HTTP client 基础 + D1.1 12 张表 baseline + schema 断言 + admin API 集成 + 共享基础设施可达性
2. **W1 共享基础设施**：D5.4 日志 + D2.2 secret + D2.1 登录 + D3.1-3.3 REST/error/openapi + cron 框架封装
3. **W2-W6 6 页 FR**：每页一个 story
4. **W7 硬交付验证**：chb 关主站探活 + 1 周观察

**Cross-Component Dependencies：**
- D2.1 操作员登录 ⟶ D5.5 域名规划（同源 cookie）
- D1.2 归档 ⟶ D5.4 日志（写 cron_run_history）
- D5.3 CI/CD ⟶ D5.1 deploy form（构建脚本进 monorepo makefile）
- D3.5 HTTP-only ⟶ D2.2 secret + D3.3 错误标准（所有主站调用都需 secret + 错误信封）
- D4.1/D4.4 前端性能 ⟶ Step 7 图表库决策（VChart vs ECharts）

## Implementation Patterns & Consistency Rules

### Pattern Categories Defined

总原则：ops-site 与主站同 monorepo + 同栈，**模式严格继承主站现有约定**；只在主站没明示的地方做新决策。下面每条标 (S) = 沿用主站 / (N) = ops-site 新建。

### Naming Patterns

#### 数据库命名 (S 主站 GORM 风格 + N ops-site 自有库)

- 表名：snake_case 复数（`portal_links`、`probe_histories`、`audit_logs`）(S)
- 主键：`id` BIGINT，GORM 默认 (S)
- 外键：`<entity>_id`（如 `channel_id`）(S)
- 时间戳：`created_at` / `updated_at` / `deleted_at` (S)
- 列名：snake_case（`error_code`、`hit_at`）(S)
- 索引：`idx_<table>_<columns>`（如 `idx_probe_histories_channel_id_hit_at`）(N)
- 唯一约束：`uniq_<table>_<columns>` (N)
- 主站保留字：`group` / `key` 通过 `commonGroupCol` / `commonKeyCol` 包装（CLAUDE.md Rule 2）(S)

#### API 命名 (S)

- REST 路径：`/api/v1/<resource>`，复数（`/api/v1/portal-links`、`/api/v1/probes`）
- HTTP 动词：GET 列表/详情、POST 创建、PUT 全量更新、PATCH 部分更新、DELETE 删除
- 路径参数：`/api/v1/portal-links/:id`（Gin 风格）
- 查询参数：snake_case（`channel_id`、`time_window`）
- Header：`X-Ops-Site-Request-Id`（请求追踪）
- 错误 code：snake_case machine code（`channel_not_found`、`rule_invalid`、`internal_error`）

#### Go 代码命名 (S Go 标准)

- 包名：单词全小写（`probe`、`alerter`、`adminclient`）
- 类型名：PascalCase（`Channel`、`DegradationRule`）
- 私有字段：lowerCamel（`channelID`、`hitAt`）
- 导出函数：PascalCase（`SchedulePeriodic`、`SendAlert`）
- 接口：行为后缀 `er`（`Auditor`、`Alerter`、`SecretStore`）
- 错误变量：`Err<Reason>`（`ErrChannelNotFound`、`ErrAdminTokenExpired`）
- 常量：PascalCase（`DefaultProbeInterval`），不用 SCREAMING_SNAKE

#### 前端代码命名 (S 主站 web/default 同款)

- 组件文件：PascalCase（`ChannelTable.tsx`、`AlertHistoryDrawer.tsx`）
- Hook 文件：camelCase + `use` 前缀（`useChannelList.ts`）
- 普通模块：camelCase（`apiClient.ts`、`formatTime.ts`）
- 路由：TanStack Router file-based（`routes/portal/index.tsx`）
- CSS class：Tailwind utility 优先；自定义 kebab-case（`btn-tab`、`badge-blue`，对齐原型）
- 设计 token：CSS variable kebab + 命名空间（`--ops-color-slate-50`）

### Structure Patterns

#### 后端目录组织 (N，承自 Step 3 骨架)

- `cmd/ops-site/` 启动入口；`main.go` 仅 wire + run
- `internal/handler/<domain>/` 每域一包，每域 ≤ 5 handler（超出拆 sub-package）
- `internal/service/<domain>/` 业务服务；service 层是事务边界
- `internal/repo/opsdb/` 自有 SQLite 数据访问（仅此一个 repo 子包，主站读取见 upstream/sqlexecclient）；repo 不依赖 service
- `internal/upstream/{adminclient,sqlexecclient,providerclient}/` 跨进程调用
- `internal/cron/` 调度器封装；任何 cron job 必须 `RegisterJob`
- 测试：`<file>_test.go` 同包 (S)；集成测试 `_integration_test.go` 后缀 + build tag

#### 前端目录组织 (N)

```
ops-site/web/src/
  routes/                  # TanStack Router file-based
    __root.tsx             # 全局 layout (sidebar + topbar)
    portal/index.tsx
    channel/index.tsx
    dashboard/index.tsx
    balance/index.tsx
    token/index.tsx
    modeltest/index.tsx
  features/<domain>/       # 业务组件 + hooks + api
    components/
    hooks/
    api/
    types.ts
  components/              # 跨 page 复用纯 UI
  lib/                     # 纯函数工具
  api/                     # 全局 axios + queryClient
  i18n/locales/{zh,en}.json
  styles/tokens.css        # 设计 token (CC-9)
```

#### 文件位置规则 (N)

- DDL 迁移：`ops-site/migrations/<UTC-timestamp>_<purpose>.sql`，顺序执行禁回退
- OpenAPI：`ops-site/docs/openapi.yaml`
- 配置示例：`ops-site/.env.example`（提交进 git，真实 `.env` 不提交）
- Dockerfile：`ops-site/Dockerfile`
- 文档：`docs/bmad/architecture/architecture-ops-site-20260602/` + `docs/dev/OPS_SITE_*` 操作手册

### Format Patterns

#### API 响应格式 (S 主站 envelope)

- 成功：`{ "success": true, "data": <payload>, "message": "" }`
- 失败：`{ "success": false, "code": "<machine_code>", "message": "<human msg>", "data": null }`
- 列表分页：`{ "success": true, "data": { "items": [...], "total": 1234, "page": 1, "page_size": 20 } }`
- HTTP 码：成功 200；业务错 4xx；系统错 5xx

#### 数据交换格式 (S)

- JSON 字段命名：**snake_case**（与主站对齐；前端反序列化时本地转，但**线上协议是 snake_case**）
- 时间：ISO 8601 字符串 with timezone（`2026-06-02T10:30:00+08:00`）
- 布尔：`true` / `false`
- 空值：明确 `null`；不传字段 = 未设置，传 `null` = 显式清空
- 单条 vs 列表：单条返回对象，多条 `{ items: [], total: N }`

#### 前端展示格式 (N)

- 时间显示：`dayjs.tz('Asia/Shanghai')`，格式 `YYYY-MM-DD HH:mm:ss`
- 相对时间：`X 分钟前`（dayjs/relativeTime 中文 locale）
- 数字：千分位；金额用 decimal.js 处理（与主站一致）
- 状态徽章：原型 7 色 badge；状态 → 颜色映射写到 `lib/statusColor.ts` 单一权威表

### Communication Patterns

#### Cron 注册 (N) — CC-2 兑现

```go
cron.RegisterJob(cron.JobSpec{
    Name:     "channel_probe",          // 全局唯一；与 cron_run_history.job_name 对齐
    Schedule: "*/1 * * * *",            // 5 字段 cron
    Tags:     []string{"core","probe"},
    Run:      func(ctx context.Context) error { ... },
    OnError:  cron.AlertOnConsecutiveFailures(3),
})
```

- 禁止 `time.Ticker` / `go func() { for { ... } }` 私自跑周期任务
- 所有 job 自动写 `cron_run_history`

#### 告警分发 (N) — CC-4

```go
alerter.Send(ctx, alert.Event{
    RuleID:   "channel_disabled_auto",
    DedupKey: fmt.Sprintf("rule:%s:channel:%d", ruleID, channelID),
    Severity: alert.SeverityWarn,
    Channel:  "default",                 // R5 月度自检走 fallback_email
    Title:    "渠道 X 已自动禁用",
    Body:     ...,
})
```

- 抖动期 15min 由 alerter 统一处理（FR-9 + FR-22）
- 兜底邮件通道是独立 `Channel: "fallback_email"`，仅 R5 自检失败 + 主告警通道宕机使用

#### 审计写入 (N) — CC-3

```go
auditor.Write(ctx, audit.Entry{
    Actor:    audit.UserActor(uid) | audit.AutoActor(ruleID),
    Action:   "channel.disable",        // <resource>.<verb>
    TargetID: fmt.Sprintf("channel:%d", channelID),
    Before:   serializedJSON,
    After:    serializedJSON,
    RuleID:   ruleID,                    // 自动动作必填
    Note:     "5min 内 6 次失败命中规则 R3",
})
```

- 所有写主站动作（人工 + 自动）**必须先 audit 后调主站**；audit 失败 → 不调主站 + 报错
- 顺序刚性：audit-first（防"调用成功但审计漏写"）

#### 主站调用 (N) — CC-1 + D3.4

读路径：`sqlexecclient.Query(ctx, sqltpl, args...)`；写路径：`adminclient.Do(ctx, req)`。

- timeout 5s
- 写动作：指数退避 ×3；读动作：不重试
- 错误统一转 `upstream.Error`（区分 timeout / 5xx / 4xx / parse-error）
- 失败时**不**panic、**不**透传到前端；调用方决定 audit + alert 或 fallback

#### 前端 → 后端 (S TanStack Query)

- queryKey 命名 `['<domain>', <action>, ...params]`（如 `['channels', 'list', { status: 'enabled' }]`）
- mutation 后 invalidate 相关 queryKey 而非手动 setQueryData
- 错误处理：全局 `QueryClient.defaultOptions` 设 onError → toast；业务级 retry 在具体 query 覆盖

#### 前端状态更新 (S)

- 不可变更新：`{ ...state, foo: bar }`，禁直接 mutate
- form：react-hook-form + zod schema；submit 失败用后端 envelope `code` 映射 i18n key

### Process Patterns

#### 错误处理

**后端：**
- 业务错误：`return errors.New(<machine_code>)`，上层 `errors.Is/As` 判别
- 系统错误：`return fmt.Errorf("...: %w", err)` wrap
- handler recover：`gin.Recovery()` 中间件统一格式化为 envelope

**前端：**
- React Error Boundary 包根 layout（白屏兜底）
- TanStack Query onError 全局 toast；`sonner` 显示 `code → i18n` 映射后的 human msg
- 表单错误：react-hook-form 字段级显示
- 网络错误：axios interceptor 统一捕获 + 401 自动跳主站登录

#### 加载状态

- Query loading：组件级 `isLoading` 显示 skeleton（`auto-skeleton-react`）
- Mutation loading：按钮 disabled + spinner
- 路由切换 loading：`react-top-loading-bar`（starter ✓）显示顶部进度条
- 不引入"全局 loading"；最多 page 维度

#### 重试

- 前端：TanStack Query 默认 retry 3 次；4xx 不重试（`retry: (count, e) => e.status>=500 && count<3`）
- 后端：写主站走指数退避 ×3；其他默认不重试

#### 鉴权流程

- 进入非登录路由 → 检查 cookie / Authorization → 401 跳主站登录 → 登录回跳 ops-site
- 后端 middleware 每请求验主站 token（带本地缓存 60s 防雪崩）
- token 过期：返回 401，前端跳登录

#### UI 铁律 — 所有交互反馈必须自定义实现 (N)

> ⚠️ 强约束（chb 2026-06-02 显式授权）：所有气泡提示、模态弹窗、确认框、Toast 等交互反馈**必须**走自定义组件，**禁止**使用浏览器自带的 `window.alert` / `window.confirm` / `window.prompt`。

**禁止清单：**
- `window.alert(...)` / `alert(...)`
- `window.confirm(...)` / `confirm(...)`
- `window.prompt(...)` / `prompt(...)`
- 任何自动调用上述 API 的第三方库（如部分老 npm 包内部调 `confirm`）

**统一替代方案（与原型设计语言对齐）：**

| 浏览器原生 | 替代组件 | 落点 |
|---|---|---|
| `alert()` | `<Toast>`（错误/警告/成功） | `components/ui/toast/`（基于 starter 的 `sonner` 主题化包装） |
| `confirm()` | `<ConfirmModal>` | `components/ui/confirm-modal/`（对应原型 `confirm-modal` 类） |
| `prompt()` | `<InputModal>` 或表单 + `<Modal>` | `components/ui/modal/` |
| 表单字段错误 | `react-hook-form` + 字段下方红字 | `features/<domain>/` 组件 |
| 操作进度 | `<Spinner>` / 按钮 loading 态 / `react-top-loading-bar` | `components/ui/spinner/` |
| 行内提示气泡 | `<Tooltip>` / `<Popover>`（基于 `@base-ui/react`） | `components/ui/tooltip/`、`components/ui/popover/` |

**强制路径：**
- 所有 toast 调用走 `lib/notify.ts`（导出 `notify.success(...)` / `notify.error(...)` / `notify.warn(...)` / `notify.info(...)`），底层调 sonner 但暴露的是 ops-site 自有 API（CC-10）
- 所有确认框走 `lib/confirm.ts`（promise-based：`const ok = await confirm({ title, body, danger })`），底层用 `<ConfirmModal>` portal 渲染
- 这两个 lib 是**唯一允许**触发反馈的入口；handler / page 不直接调底层库 API

**Lint 规则：**
- ESLint 自定义规则：禁止 `window.alert` / `window.confirm` / `window.prompt` / 直接的 `alert(` / `confirm(` / `prompt(` 调用
- 禁止 `import { toast } from 'sonner'` 在 `pages/` / `features/` 出现（必须走 `lib/notify.ts`）
- **实现位置**：`ops-site/web/eslint-rules/no-native-alert.js`（自写规则） + `ops-site/web/eslint-rules/no-direct-toast-import.js`，在 `eslint.config.js` 中通过 `local-rules` plugin 注册；亦可用 `no-restricted-syntax` + `no-restricted-imports` 配合实现，由 W1 阶段决定具体形态

**理由：**
- 浏览器原生弹窗不可主题化，与原型 L1 设计语言（slate/blue + Noto Sans SC + 圆角 + 阴影）冲突
- 原生 `confirm` 阻塞主线程、无法 Promise 化，破坏 React 异步流
- 统一入口便于后期接入 i18n、可访问性（焦点管理、ESC 键）、行为埋点

### Enforcement Guidelines


**所有 AI agent / dev MUST：**

1. 先读 `architecture.md` + `CLAUDE.md`，再写代码
2. 任何主站调用 必走 `internal/upstream/`，禁止裸用 `net/http`
3. 任何周期任务 必走 `internal/cron/RegisterJob`，禁止 `time.Ticker`
4. 任何写主站动作 必先 `auditor.Write`，audit 失败 = 整体失败
5. 任何 secret 必经 `secret.Get(name)`；禁从 env 直读业务 secret（仅主密钥例外）
6. 任何前端图表 必从 `features/<domain>/components/charts/` 引入主题化包装，禁直接 import 第三方图表库
7. 任何新表/新列 必走 `migrations/` 目录，禁 GORM AutoMigrate
8. 任何前端反馈 必走 `lib/notify.ts` / `lib/confirm.ts`，禁用 `window.alert/confirm/prompt` 与第三方库直接 import（UI 铁律）
9. `OPS_SITE_MODE=prod` 时 主站 URL/DB URL 必须落在 RFC1918 / 白名单 CIDR；启动期 fail-fast（dev/prod 网络边界铁律）
10. ops-site 自身配置/数据 只能落 `.env` 或自有 SQLite；**禁止**写入主站 PG/MySQL；主站读取一律通过 `internal/upstream/sqlexecclient/` HTTP（read-only 由 sqlexec API 端保证），ops-site 进程内不持有主站 `*gorm.DB` 实例（C4 / 配置分层铁律）

**Pattern Enforcement：**
- Lint：后端 `golangci-lint`（自定义规则禁 `time.NewTicker` 在 `internal/service/` 出现）
- Lint：前端 ESLint + 自写规则禁直接 import `@visactor/*` / `echarts` 在 `pages/`
- Code review：PR 模板加 checklist 对应 7 条铁律
- 违反登记：`docs/dev/OPS_SITE_PATTERN_VIOLATIONS.md`

### Pattern Examples

**Good：**

```go
// ✅ 标准 cron 注册
cron.RegisterJob(cron.JobSpec{
    Name:     "balance_poll",
    Schedule: "0 */6 * * *",
    Run:      balancepoll.Tick,
    OnError:  cron.AlertOnConsecutiveFailures(3),
})

// ✅ 标准 audit-first
if err := auditor.Write(ctx, audit.Entry{...}); err != nil {
    return fmt.Errorf("audit failed: %w", err)
}
return adminclient.DisableChannel(ctx, channelID)
```

```tsx
// ✅ TanStack Query 标准
const { data, isLoading } = useQuery({
  queryKey: ['channels', 'list', { status: filter }],
  queryFn: () => api.channels.list({ status: filter }),
});
```

**Anti-patterns：**

```go
// ❌ 禁止：自起 ticker
go func() {
    ticker := time.NewTicker(time.Minute)
    for range ticker.C { probeAll() }
}()

// ❌ 禁止：先调主站再 audit
if err := adminclient.DisableChannel(ctx, id); err != nil { return err }
auditor.Write(ctx, ...)  // 漏写风险
```

```tsx
// ❌ 禁止：在 page 直接 import 图表库
import { LineChart } from '@visactor/react-vchart' // 不能在 pages/dashboard/index.tsx 出现
```

## Project Structure & Boundaries

### Requirements Mapping

| FR | 描述 | 后端落点 | 前端落点 |
|---|---|---|---|
| FR-1 | Portal 卡片浏览 | `internal/handler/portal/list.go`, `service/portal/list.go`, `repo/opsdb/portal_link.go` | `routes/portal/index.tsx`, `features/portal/components/PortalGrid.tsx` |
| FR-2 | Portal 卡片管理（CRUD） | `handler/portal/{create,update,disable}.go`, `service/portal/manage.go` | `features/portal/components/{PortalForm,PortalCardEditor}.tsx` |
| FR-3 | 渠道探活 cron | `service/probe/runner.go`, `upstream/providerclient/{openai,claude,gemini,...}.go` | （无前端，cron 后台）|
| FR-4 | 失败趋势规则引擎 | `service/degradation/{engine,rules}.go`, `repo/opsdb/degradation_rule.go` | `features/channel/components/RuleEditor.tsx`, `routes/channel/rules.tsx` |
| FR-5 | 自动禁用渠道 | `service/probe/handler.go` 调 `upstream/adminclient.DisableChannel`, audit 必先 | `features/channel/components/AutoDisabledBadge.tsx` |
| FR-6 | 系统侧 vs 上游侧对比 | `handler/channel/diff.go`, `service/channel/comparator.go` | `features/channel/components/ChannelDetailDrawer.tsx` |
| FR-7 | 报错大屏多维查询 | `handler/dashboard/query.go`, `service/aggregator/query.go`, `repo/opsdb/error_aggregation.go` | `routes/dashboard/index.tsx`, `features/dashboard/components/ErrorTrendChart.tsx` |
| FR-8 | 主站日志聚合 cron | `service/aggregator/runner.go`, `upstream/sqlexecclient/queries/logs.sql` | （无前端） |
| FR-9 | 错误趋势告警 | `service/aggregator/alertcheck.go` 调 `service/alerter` | `features/dashboard/components/AlertRuleForm.tsx` |
| FR-10 | 余额轮询 cron | `service/balancepoll/runner.go`, `upstream/providerclient/balance_*.go` | （无前端） |
| FR-11 | 余额状态分类 | `service/balancepoll/classifier.go`, `repo/opsdb/balance_threshold.go` | `routes/balance/index.tsx`, `features/balance/components/BalanceTable.tsx` |
| FR-12 | 余额阈值告警 | `service/balancepoll/alertcheck.go` | `features/balance/components/ThresholdEditor.tsx` |
| FR-15 | 跨用户令牌全表 | `handler/token/list.go`, `service/token/query.go`, `upstream/sqlexecclient/queries/tokens.sql` | `routes/token/index.tsx`, `features/token/components/TokenTable.tsx` |
| FR-16 | 令牌写动作 | `handler/token/{disable,update}.go` 调 `upstream/adminclient.UpdateToken`, audit 必先 | `features/token/components/TokenActionMenu.tsx` |
| FR-19 | 模型测试 | `handler/modeltest/run.go`, `service/modeltest/runner.go`, `upstream/providerclient/test_chat.go` | `routes/modeltest/index.tsx`, `features/modeltest/components/TestForm.tsx` |
| FR-20 | cron 调度框架 | `internal/cron/{scheduler,registry,history}.go` | `routes/_admin/cron.tsx`（运维查看） |
| FR-21 | 审计日志 | `internal/audit/{auditor,store}.go`, `repo/opsdb/audit_log.go` | `routes/_admin/audit.tsx`（运维查看） |
| FR-22 | 告警通道 | `internal/alert/{dispatcher,channel_dingtalk,channel_email,channel_webhook,dedup}.go` | `routes/_admin/alert.tsx`（规则配置） |

> 备注：`routes/_admin/*.tsx` 是 sidebar 之外的运维子页（cron 历史 / 审计 / 告警规则），不出现在主导航；通过设置入口或 URL 直达。

### Complete Project Tree

```
new-api/                                 # 主站 monorepo 根
├── ops-site/                            # ★ ops-site 根目录
│   ├── go.mod                           # module github.com/QuantumNous/new-api/ops-site
│   ├── go.sum
│   ├── Dockerfile                       # multi-stage: bun build web → go build → distroless
│   ├── .env.example                     # 配置范例（提交进 git）
│   ├── README.md
│   ├── makefile                         # build/test/lint/migrate
│   │
│   ├── cmd/
│   │   └── ops-site/
│   │       └── main.go                  # wire + run；不写业务
│   │
│   ├── internal/
│   │   ├── config/
│   │   │   ├── config.go                # struct + env load + 启动期校验
│   │   │   ├── network_guard.go         # D5.2.1 dev/prod 主站 URL 网络边界校验（fail-fast on prod 公网）
│   │   │   └── config_test.go
│   │   │
│   │   ├── server/
│   │   │   ├── server.go                # gin engine 构造 + 路由注册
│   │   │   ├── middleware/
│   │   │   │   ├── auth.go              # 主站 token 转发校验 (D2.1)
│   │   │   │   ├── audit_request.go     # 给上下文注入 actor
│   │   │   │   ├── cors.go
│   │   │   │   ├── ratelimit.go         # 60 req/s/ip
│   │   │   │   └── recover.go           # panic → envelope 5xx
│   │   │   └── router.go                # 总路由表（按 domain 注册）
│   │   │
│   │   ├── handler/                     # HTTP handler，每域一包
│   │   │   ├── portal/
│   │   │   │   ├── list.go              # FR-1
│   │   │   │   ├── create.go            # FR-2
│   │   │   │   ├── update.go            # FR-2
│   │   │   │   ├── disable.go           # FR-2
│   │   │   │   └── handler_test.go
│   │   │   ├── channel/
│   │   │   │   ├── list.go              # FR-3 视图
│   │   │   │   ├── detail.go            # FR-6
│   │   │   │   ├── diff.go              # FR-6 上下游对比
│   │   │   │   ├── disable.go           # 人工禁用入口（仍 audit + admin API）
│   │   │   │   ├── rules_crud.go        # FR-4 规则 CRUD
│   │   │   │   └── handler_test.go
│   │   │   ├── dashboard/
│   │   │   │   ├── query.go             # FR-7 多维查询
│   │   │   │   ├── alertrule_crud.go    # FR-9
│   │   │   │   └── handler_test.go
│   │   │   ├── balance/
│   │   │   │   ├── list.go              # FR-11
│   │   │   │   ├── history.go           # FR-12
│   │   │   │   ├── threshold_crud.go    # FR-11
│   │   │   │   └── handler_test.go
│   │   │   ├── token/
│   │   │   │   ├── list.go              # FR-15
│   │   │   │   ├── update.go            # FR-16
│   │   │   │   ├── disable.go           # FR-16
│   │   │   │   └── handler_test.go
│   │   │   ├── modeltest/
│   │   │   │   ├── run.go               # FR-19
│   │   │   │   └── handler_test.go
│   │   │   └── admin/                   # 运维子页（cron / audit / alert 查看）
│   │   │       ├── cron_history.go
│   │   │       ├── audit_query.go
│   │   │       └── alert_history.go
│   │   │
│   │   ├── service/                     # 业务服务层（事务边界）
│   │   │   ├── portal/
│   │   │   │   ├── list.go
│   │   │   │   ├── manage.go
│   │   │   │   └── service_test.go
│   │   │   ├── probe/
│   │   │   │   ├── runner.go            # FR-3 cron job 入口
│   │   │   │   ├── handler.go           # FR-5 联动 degradation + adminclient
│   │   │   │   ├── result.go            # 探活结果模型
│   │   │   │   └── runner_test.go
│   │   │   ├── degradation/
│   │   │   │   ├── engine.go            # FR-4 规则引擎
│   │   │   │   ├── rules.go             # 规则定义 + 命中判定
│   │   │   │   └── engine_test.go
│   │   │   ├── aggregator/
│   │   │   │   ├── runner.go            # FR-8 cron job 入口
│   │   │   │   ├── query.go             # FR-7 多维聚合查询
│   │   │   │   ├── alertcheck.go        # FR-9 阈值检查
│   │   │   │   └── runner_test.go
│   │   │   ├── balancepoll/
│   │   │   │   ├── runner.go            # FR-10 cron job 入口
│   │   │   │   ├── classifier.go        # FR-11 状态分类
│   │   │   │   ├── alertcheck.go        # FR-12
│   │   │   │   └── runner_test.go
│   │   │   ├── token/
│   │   │   │   ├── query.go             # FR-15
│   │   │   │   └── manage.go            # FR-16
│   │   │   ├── modeltest/
│   │   │   │   └── runner.go            # FR-19
│   │   │   ├── selfcheck/
│   │   │   │   └── runner.go            # R5 月度自检 cron
│   │   │   └── archiver/
│   │   │       └── runner.go            # 90 天滚动 + 月归档 cron
│   │   │
│   │   ├── repo/
│   │   │   ├── opsdb/                   # ops-site 自有 SQLite
│   │   │   │   ├── conn.go              # *gorm.DB 构造
│   │   │   │   ├── portal_link.go
│   │   │   │   ├── degradation_rule.go
│   │   │   │   ├── probe_history.go
│   │   │   │   ├── error_aggregation.go
│   │   │   │   ├── balance_threshold.go
│   │   │   │   ├── balance_history.go
│   │   │   │   ├── alert_rule.go
│   │   │   │   ├── alert_history.go
│   │   │   │   ├── cron_run_history.go
│   │   │   │   ├── audit_log.go
│   │   │   │   ├── secret_store.go
│   │   │   │   └── system_config.go
│   │   │                                  # 注：原 mainstation/ 子目录已废弃 (Story 0.2 修订) —
│   │   │                                  # 主站读取统一走 internal/upstream/sqlexecclient/ HTTP，
│   │   │                                  # spec 反射快照归入 internal/schemaassert/mainstation_spec.go
│   │   │
│   │   ├── upstream/                    # 跨进程客户端
│   │   │   ├── adminclient/
│   │   │   │   ├── client.go            # 通用 HTTP client + 5s timeout + 指数退避 ×3
│   │   │   │   ├── channel.go           # DisableChannel / EnableChannel
│   │   │   │   ├── token.go             # UpdateToken / DisableToken
│   │   │   │   └── client_test.go
│   │   │   ├── sqlexecclient/
│   │   │   │   ├── client.go            # 只读 wrapper，强制 ReadOnly mode
│   │   │   │   ├── queries/             # SQL 模板（go embed）
│   │   │   │   │   ├── channels.sql
│   │   │   │   │   ├── tokens.sql
│   │   │   │   │   ├── users.sql
│   │   │   │   │   └── logs.sql
│   │   │   │   └── client_test.go
│   │   │   └── providerclient/          # 上游 AI provider 探活/余额/测试
│   │   │       ├── interface.go         # Prober / BalanceFetcher / ChatTester
│   │   │       ├── openai.go
│   │   │       ├── claude.go
│   │   │       ├── gemini.go
│   │   │       ├── azure.go
│   │   │       ├── aws_bedrock.go
│   │   │       ├── registry.go          # by channel.type 派发
│   │   │       └── *_test.go
│   │   │
│   │   ├── cron/                        # CC-2 统一调度框架
│   │   │   ├── scheduler.go             # 基于 gocron v2 封装
│   │   │   ├── registry.go              # RegisterJob 入口
│   │   │   ├── history.go               # cron_run_history 写入
│   │   │   ├── alerthook.go             # OnError + 连续失败阈值
│   │   │   └── scheduler_test.go
│   │   │
│   │   ├── alert/                       # CC-4 告警分发
│   │   │   ├── dispatcher.go            # alerter.Send 入口 + dedup
│   │   │   ├── dedup.go                 # 抖动期去重（默认 15min）
│   │   │   ├── channel_dingtalk.go
│   │   │   ├── channel_email.go         # 主邮件 + fallback_email 共用
│   │   │   ├── channel_webhook.go
│   │   │   ├── registry.go              # by name 派发
│   │   │   └── *_test.go
│   │   │
│   │   ├── audit/                       # CC-3 审计
│   │   │   ├── auditor.go               # Write 入口
│   │   │   ├── entry.go                 # Entry / Actor / Action 类型
│   │   │   ├── store.go                 # 落 audit_log 表
│   │   │   └── auditor_test.go
│   │   │
│   │   ├── secret/                      # CC-5 secret 隔离
│   │   │   ├── store.go                 # Get / Put / Rotate
│   │   │   ├── crypto.go                # AES-256-GCM
│   │   │   └── store_test.go
│   │   │
│   │   ├── schemaassert/                # CC-1 启动期 schema 漂移断言
│   │   │   ├── assert.go                # 对比主站 GORM model vs 实际 PG schema
│   │   │   └── assert_test.go
│   │   │
│   │   └── apperr/                      # 统一错误类型
│   │       ├── error.go                 # ErrChannelNotFound 等业务错误
│   │       └── error_test.go
│   │
│   ├── migrations/                      # 自有库 DDL
│   │   ├── 20260602T000001_init.sql     # 12 张表 baseline
│   │   ├── 20260602T000002_indexes.sql
│   │   └── README.md                    # 迁移规则
│   │
│   ├── docs/
│   │   └── openapi.yaml                 # 手写 API 契约
│   │
│   ├── web/                             # 前端（复制 web/default 骨架）
│   │   ├── package.json
│   │   ├── bun.lock
│   │   ├── rsbuild.config.ts
│   │   ├── postcss.config.mjs
│   │   ├── tsconfig{,.app,.node}.json
│   │   ├── components.json              # shadcn 配置
│   │   ├── eslint.config.js
│   │   ├── vitest.config.ts
│   │   ├── knip.config.ts
│   │   ├── index.html
│   │   ├── public/
│   │   │   └── fonts/                   # Noto Sans SC 本地化（避免外网依赖）
│   │   ├── scripts/                     # i18n sync / copyright / etc.
│   │   ├── src/
│   │   │   ├── main.tsx
│   │   │   ├── routes/                  # TanStack Router file-based
│   │   │   │   ├── __root.tsx           # sidebar + topbar layout
│   │   │   │   ├── index.tsx            # 默认重定向到 portal 或 dashboard
│   │   │   │   ├── portal/
│   │   │   │   │   └── index.tsx        # FR-1
│   │   │   │   ├── channel/
│   │   │   │   │   ├── index.tsx        # FR-3/5/6 渠道列表
│   │   │   │   │   └── rules.tsx        # FR-4 规则编辑
│   │   │   │   ├── dashboard/
│   │   │   │   │   └── index.tsx        # FR-7/8/9 报错大屏
│   │   │   │   ├── balance/
│   │   │   │   │   └── index.tsx        # FR-10/11/12
│   │   │   │   ├── token/
│   │   │   │   │   └── index.tsx        # FR-15/16
│   │   │   │   ├── modeltest/
│   │   │   │   │   └── index.tsx        # FR-19
│   │   │   │   └── _admin/              # 隐藏运维子页
│   │   │   │       ├── cron.tsx         # FR-20 cron 历史
│   │   │   │       ├── audit.tsx        # FR-21
│   │   │   │       └── alert.tsx        # FR-22
│   │   │   ├── features/
│   │   │   │   ├── portal/
│   │   │   │   │   ├── components/{PortalGrid,PortalForm,PortalCardEditor}.tsx
│   │   │   │   │   ├── hooks/{usePortalList,usePortalMutate}.ts
│   │   │   │   │   ├── api/portal.ts
│   │   │   │   │   └── types.ts
│   │   │   │   ├── channel/
│   │   │   │   │   ├── components/
│   │   │   │   │   │   ├── ChannelTable.tsx
│   │   │   │   │   │   ├── ChannelDetailDrawer.tsx
│   │   │   │   │   │   ├── AutoDisabledBadge.tsx
│   │   │   │   │   │   ├── RuleEditor.tsx
│   │   │   │   │   │   └── charts/      # 主题化图表包装
│   │   │   │   │   │       └── ProbeSuccessChart.tsx
│   │   │   │   │   ├── hooks/
│   │   │   │   │   ├── api/channel.ts
│   │   │   │   │   └── types.ts
│   │   │   │   ├── dashboard/
│   │   │   │   │   ├── components/
│   │   │   │   │   │   ├── ErrorTrendChart.tsx     # 主图
│   │   │   │   │   │   ├── ErrorBreakdownTable.tsx
│   │   │   │   │   │   ├── AlertRuleForm.tsx
│   │   │   │   │   │   └── charts/
│   │   │   │   │   ├── hooks/
│   │   │   │   │   └── api/dashboard.ts
│   │   │   │   ├── balance/
│   │   │   │   │   ├── components/{BalanceTable,BalanceHistoryChart,ThresholdEditor}.tsx
│   │   │   │   │   ├── hooks/
│   │   │   │   │   └── api/balance.ts
│   │   │   │   ├── token/
│   │   │   │   │   ├── components/{TokenTable,TokenActionMenu,TokenFilterBar}.tsx
│   │   │   │   │   ├── hooks/
│   │   │   │   │   └── api/token.ts
│   │   │   │   └── modeltest/
│   │   │   │       ├── components/{TestForm,TestResultPanel}.tsx
│   │   │   │       └── api/modeltest.ts
│   │   │   ├── components/              # 跨 page 复用纯 UI（严格 L1/L2 token）
│   │   │   │   ├── layout/
│   │   │   │   │   ├── Sidebar.tsx
│   │   │   │   │   ├── Topbar.tsx
│   │   │   │   │   └── PageHeader.tsx
│   │   │   │   ├── ui/                  # shadcn-style 基础原子（按需 add）
│   │   │   │   │   ├── button.tsx
│   │   │   │   │   ├── badge.tsx
│   │   │   │   │   ├── drawer.tsx
│   │   │   │   │   ├── modal.tsx
│   │   │   │   │   ├── confirm-modal.tsx
│   │   │   │   │   ├── modal.tsx              # 通用模态容器（替代 window.prompt 等场景）
│   │   │   │   │   ├── toast.tsx              # 自定义 Toast（基于 sonner 主题化包装；UI 铁律唯一入口）
│   │   │   │   │   ├── tooltip.tsx            # @base-ui/react 主题化封装（替代原生 title）
│   │   │   │   │   ├── popover.tsx            # 行内提示气泡
│   │   │   │   │   ├── spinner.tsx
│   │   │   │   │   ├── tabs.tsx
│   │   │   │   │   ├── filter-bar.tsx
│   │   │   │   │   ├── form-input.tsx
│   │   │   │   │   ├── data-table.tsx
│   │   │   │   │   └── skeleton.tsx
│   │   │   │   ├── feedback/
│   │   │   │   │   ├── ErrorBoundary.tsx
│   │   │   │   │   └── EmptyState.tsx
│   │   │   │   └── icons/
│   │   │   │       └── index.tsx        # lucide-react re-export + 个别原型 inline svg
│   │   │   ├── api/
│   │   │   │   ├── client.ts            # axios 实例 + interceptor
│   │   │   │   ├── queryClient.ts       # tanstack query global
│   │   │   │   └── envelope.ts          # success/code/message 解包
│   │   │   ├── lib/
│   │   │   │   ├── notify.ts            # ⭐ 全局 toast 唯一入口（UI 铁律）→ 包装 toast.tsx
│   │   │   │   ├── confirm.ts           # ⭐ 全局确认框唯一入口（UI 铁律）→ Promise-based + ConfirmModal
│   │   │   │   ├── statusColor.ts       # 状态 → 7 色 badge 单一权威表
│   │   │   │   ├── formatTime.ts
│   │   │   │   ├── i18nKey.ts           # error code → i18n key 映射
│   │   │   │   └── cn.ts                # clsx + tailwind-merge
│   │   │   ├── i18n/
│   │   │   │   ├── i18n.ts
│   │   │   │   └── locales/
│   │   │   │       ├── zh.json
│   │   │   │       └── en.json
│   │   │   └── styles/
│   │   │       ├── tokens.css           # CC-9 设计 token (CSS variables)
│   │   │       └── globals.css
│   │   └── dist/                        # 构建产物 (.gitignore)
│   │
│   └── tests/                           # 跨包集成测试
│       ├── integration/
│       │   ├── probe_e2e_test.go        # cron + degradation + adminclient 链路
│       │   ├── audit_e2e_test.go
│       │   └── schema_assert_test.go    # W0 PoC 验证项
│       └── fixtures/
│
├── docs/bmad/architecture/architecture-ops-site-20260602/
│   └── architecture.md                  # ★ 本文件
│
├── docs/dev/
│   ├── OPS_SITE_DEPLOY.md               # 部署手册
│   ├── OPS_SITE_PATTERN_VIOLATIONS.md   # 违规登记
│   └── OPS_SITE_RUNBOOK.md              # 运维手册（cron 失败处理 / 主站漂移应对）
│
└── （主站既有目录不变 — model/, controller/, router/, web/default/, ...）
```

> **修订（Story 0.2，2026-06-02）**：原方案在 `internal/repo/mainstation/` 下放主站只读 spec 文件，
> 但 repo 包惯例语义是"持有 DB 连接 + CRUD"，与铁律 10「主站读取一律 HTTP 不直连」语义冲突；
> 留空壳目录（永远不持 DB）是反模式。
>
> 现行做法：spec 反射快照归入 `internal/schemaassert/mainstation_spec.go` 单文件聚拢；
> Story 0.3 接入 sqlexecclient 后，主站 row → DTO 反序列化结构定义另放 `internal/upstream/sqlexecclient/dto/`。

### Architectural Boundaries

**进程边界：** ops-site 单二进制，独立进程。**禁止**与主站共享内存（无 IPC、无共享 sqlite 文件）。

**代码边界：**
- `ops-site/internal/` 是私有包，外部不可 import（Go 标准 `internal` 语义）
- ops-site 可 `import "github.com/QuantumNous/new-api/model"` 等主站包（仅复用类型与 schema 定义；**不**调用主站业务函数）
- 主站**禁止** import `ops-site/...`（反向耦合 = 违反 C7）

**数据边界：**
- ops-site 自有 SQLite（路径 env `OPS_SITE_DB_PATH`，默认 `./data/ops-site.db`）
- 主站 PG/MySQL：只读 + 仅通过 `sqlexecclient` HTTP 访问
- 归档库：独立 SQLite 文件 `./data/archive/ops-site-archive-YYYYMM.db`
- **禁止** cross-DB JOIN（CC-6 显式约束）

**网络边界：**
- 入站：reverse proxy → ops-site `:OPS_SITE_PORT`
- 出站：① 主站 admin API（HTTPS） ② 主站 SqlExecAPI（同上） ③ 上游 AI provider（HTTPS 公网） ④ 告警通道（钉钉 / SMTP / webhook）
- 无入站对外公开（V1 内网部署 C6）
- **dev / prod 模式分流**（D5.2.1 铁律）：
  - `OPS_SITE_MODE=prod` ⟶ 主站 admin API + SqlExecAPI 出站目标 IP **必须**落在 RFC1918 私网或 `OPS_SITE_PROD_ALLOWED_CIDRS` 白名单；启动期 fail-fast
  - `OPS_SITE_MODE=dev` ⟶ 允许公网（远程联调），但 `Set-Cookie` / 限速等 dev 友好放宽配置仅在此模式生效
  - 模式默认 `prod`（缺省更严格），开发者必须显式声明 `dev`

**前端反馈边界（UI 铁律）：**
- 所有 Toast / Confirm / Modal / Tooltip / Popover **必须**经 `web/src/lib/{notify,confirm}.ts` 或 `web/src/components/ui/*` 自定义组件
- **禁止** `window.alert` / `window.confirm` / `window.prompt` 与"在 page/feature 直接 import sonner"
- ESLint 自定义规则强制（见 Patterns §UI 铁律）

**事务边界：** `service/<domain>` 是事务起点；handler 不开事务、repo 不开事务。一个 service 方法 = 一次 ops-site 自有库事务（如有）。**ops-site 与主站无分布式事务**（CC-1 跨进程契约 + audit-first 模式）

### Integration Points

**ops-site → 主站 admin API：** `internal/upstream/adminclient/client.go`
**ops-site → 主站 SqlExecAPI：** `internal/upstream/sqlexecclient/client.go`
**ops-site → 上游 AI provider：** `internal/upstream/providerclient/{openai,claude,...}.go`，by `channel.type` 派发
**ops-site → 告警通道：** `internal/alert/channel_*.go`，by 配置 name 派发
**前端 → ops-site：** `web/src/api/client.ts` axios 实例；TanStack Query queryKey 命名规范见 Patterns

### Component Boundaries（顶层一级组件清单）

12 个一级组件（与 Step 2 估算对齐）：

1. **portal**（FR-1/2）
2. **channel**（FR-3/4/5/6 + probe + degradation 子组件）
3. **dashboard**（FR-7/8/9 + aggregator 子组件）
4. **balance**（FR-10/11/12 + balancepoll 子组件）
5. **token**（FR-15/16）
6. **modeltest**（FR-19）
7. **cron**（FR-20 共享）
8. **audit**（FR-21 共享）
9. **alert**（FR-22 共享）
10. **adminclient + sqlexecclient + providerclient**（upstream 共享）
11. **secret + config**（基础设施）
12. **schemaassert**（W0 PoC 兜底）

## W0 PoC Pass Criteria（Gap-4 兑现）

W0 PoC 是 V1 hard-done 的零号石头（CC-1 跨进程契约最关键的兜底）。"通过"的判定不是主观感觉，是以下 6 项 KPI 全部通过；任一项不达标 → W0 不算结束、W1 不允许启动：

| KPI | 验证方法 | 通过阈值 |
|---|---|---|
| **K1 schema 漂移检测** | `schemaassert` 启动期对 12 张主站表（channels/tokens/users/logs + 其他被 ops-site 复用的）做字段类型 + 主键 + 唯一索引比对 | **0** 项 diff |
| **K2 admin API 端到端** | 各调用 1 次：`PUT /api/channel/<id>` (disable + 恢复) / `PUT /api/token/<id>` | 全部成功，单次端到端 < 3s（NFR-2 内） |
| **K3 SqlExecAPI 端到端** | 4 个 SQL 模板（channels/tokens/users/logs 各一）通过 sqlexecclient 调一次 | 全部成功且行数 ≤ 配置上限，错误率 0 |
| **K4 cron 框架** | 注册一个 `dummy_tick` job 每分钟跑一次，持续 5 分钟 | 5 次全部成功 + `cron_run_history` 5 条全部落库 + `OnError` 钩子未误触发 |
| **K5 告警通道** | 钉钉 + 邮件（含 fallback_email）+ 通用 webhook 各发 1 条测试告警 | 三个通道目标都收到 + `alert_history` 落库 + dedup key 生效（连发同 key 只入一条） |
| **K6 鉴权链路** | 用真实主站用户登录 → 拿 cookie → 调 ops-site `/api/v1/portal-links` | 200 + audit_log 落库 actor=`ops-site:user:<uid>` 正确 |

**通过判定**：
- 6 项必须全绿；任一项失败 → 在 `docs/bmad/architecture/architecture-ops-site-20260602/poc-failure-log.md` 登记原因 + 修复方向 + 重测日期
- chb 显式 sign-off 后 W1 启动；不允许"先做 W1 再补 W0"

## Architecture Validation Report

> 验证日期 2026-06-02；全文档 1257 行；自检脚本 + 人工 review 双轨。

### Coherence 验证 ✅
- 后端栈（Go 1.25.1 / Gin v1.9.1 / GORM v1.25.2 / gocron v2 / SQLite v1.9.0）相互兼容，全部跟随主站 go.mod
- 前端栈（React 19.2.4 / Tailwind 4.2.2 / Base UI 1.4.1 / Rsbuild 2.0.1 / TanStack Router/Query/Table）已被主站 web/default 实证
- 模式（snake_case 协议 / TanStack queryKey / cron RegisterJob 铁律 / audit-first）跨 step 一致
- 12 张表 ↔ 12 个一级组件 ↔ 22 FR ↔ 9 NFR ↔ 10 CC 全部贯通

### Coverage 验证 ✅
- **FR**：22 个 FR 在 §Project Structure §Requirements Mapping 全部有后端 + 前端落点；保留 gap 编号 13/14/17/18 未误用
- **NFR**：9 个 NFR 全部映射到具体决策或组件
- **CC**：10 个 Cross-Cutting Concerns 全部覆盖（CC-7 / CC-8 通过 Gap-2 / Gap-3 修复后已显式 cite）

### Implementation Readiness 验证 ✅
- 25 条 D-decisions 全部带 [Critical] / [Important] / [Deferred] 标签
- 9 条 Enforcement 铁律（含 UI 铁律、dev/prod 网络铁律）+ Lint 实现路径明确
- 第一个 implementation story（项目骨架 + 空白首页）已落到 W0 任务清单
- 6 项 W0 PoC Pass Criteria 量化（Gap-4 修复）

### Gaps Resolved
| # | 严重度 | Gap | Fix 落点 |
|---|---|---|---|
| Gap-1 | Important | D3.5 vs NFR-4 model 类型/DB 连接语义不分明 | D3.5 末尾澄清"复用 model 类型 ≠ 复用 DB 连接" |
| Gap-2 | Minor | CC-7 可回滚未显式 cite | NFR-5 / D5.1 / D5.3 各加 (CC-7 兑现) 标注 |
| Gap-3 | Minor | CC-8 观测一致性未显式 cite | D5.4 显式标 (CC-8 兑现) + 补"观测三元组"段 |
| Gap-4 | Important | W0 PoC 通过率指标未量化 | 新增 §W0 PoC Pass Criteria，6 项 KPI |
| Gap-5 | Minor | OpenAPI 编写责任未指派 | D3.2 补"W1 起 skeleton + W2-6 PR 同步更新"约束 |
| Gap-6 | Minor | UI 铁律 Lint 实现细节缺失 | Patterns §Lint 规则补具体规则文件路径 |
| Gap-7 | Important | 配置分层（.env vs 自有 SQLite）未集中说明 | 新增 §D5.2.2 配置分层铁律 + 双清单 + Enforcement 第 10 条铁律 |

### 整体结论

ops-site 架构文档**通过验证**，可作为 W0 PoC + W1-W6 实施的权威依据。

下游（实施期）需要持续校核的 3 项：
1. W0 PoC 通过率 6 项 KPI 必须全绿才能进 W1
2. 主站 schema 漂移：每月 1 号 R5 自检 cron 监控
3. UI 铁律 + dev/prod 网络铁律：CI Lint + 启动期 fail-fast 双重护栏


