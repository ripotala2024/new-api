---
discoveryRef: ops-site-analytics-ui
title: ops-site 前端按分析站方式重构（外层框架、公共组件、首批页面）
contractVersion: dev-discover/v1
createdAt: 2026-11-29
inputKinds: [natural-language, existing-project]
sourceRefs: [src-01, src-02, src-03, src-04, src-05, src-06, src-07, src-08, src-09, src-10, src-11, src-12, src-13]
next: [dev-spec]
sourceCommit: aa3c8f384d792252450fdfdaf710354bbd05d750
implementationState: hybrid
knowledgeState: partial
---

# ops-site 前端按分析站方式重构：发现记录

## Goal and Problem

用户原话（src-11）：「把运管站 ops-site 的前端进行重构，想跟分析站的 UI 风格统一下（因为分析站和检测站等以后会以 token 免登嵌入的方式融合进来），而且现在 ops-site 的前端似乎是 html 模板化的，所以显得效果不太稳定，你以现在分析站前端方式来进行重构吧。」

整理后的目标：

- 视觉统一：ops-site 的外层框架和页面采用分析站的配色、排版和组件形态，为以后在 ops-site 内嵌分析站、检测站做准备（src-11、src-05、src-06）。
- 稳定性：页面内容不再由 iframe 加载 vanilla HTML，改为与分析站相同的原生 React 组件（src-01、src-05）。
- 成功信号：首批页面在新框架中原生渲染，视觉与分析站一致；旧页面在迁移期内继续可用；钉钉告警深链、权限只读、确认弹窗规则保持不变（src-03、src-09）。

## Actors and Context

- 运维操作者：通过 ops-site Web 查看渠道健康、报错、延迟、余额并处理事件（src-02）。
- 超管与只读账号：同一页面按 `/api/nav` 返回的 `level`（read/write）区分可否写（src-02、src-08）。
- 钉钉告警接收者：点击告警中的 `/f/errmon/detail?event=<id>` 进入事件详情（src-09）。
- 并行开发者：ops-site 近两周有 chb、吐泡泡的鱼、郑晓旭三人提交；分析站分支当天仍在推送（src-07 提交时间，见 Evidence）。
- 受影响系统：ops-site Go 服务（embed 静态资源）、Web 构建链（build.sh、Dockerfile）、分析站（未来嵌入方）。

## Evidence

| id | 来源 | 版本 | 读取日期 | 可信度 |
|---|---|---|---|---|
| src-01 | `ops-site/web/src/main.tsx` | aa3c8f384 | 2026-11-29 | 代码事实 |
| src-02 | `ops-site/internal/shell/server/server.go` | aa3c8f384 | 2026-11-29 | 代码事实 |
| src-03 | `ops-site/CLAUDE.md` | aa3c8f384 | 2026-11-29 | 项目规则 |
| src-04 | `ops-site/docs/superpowers/specs/2026-11-21-ops-site-tailwind-dingtalk-design.md` | aa3c8f384 | 2026-11-29 | 已批准设计 |
| src-05 | `analytics-site/web/src/main.tsx` | 90b89eb0c（github-private/feat/ranking-duckdb-lab） | 2026-11-29 | 代码事实 |
| src-06 | `analytics-site/web/src/style.css` | 90b89eb0c | 2026-11-29 | 代码事实 |
| src-07 | `ops-site/internal/shell/server/analytics_embed.go` | 90b89eb0c（未合入 main） | 2026-11-29 | 代码事实 |
| src-08 | `ops-site/internal/shell/server/static/shell-nav.js` | aa3c8f384 | 2026-11-29 | 代码事实 |
| src-09 | `ops-site/internal/feature/errmon/poll_job.go` | aa3c8f384 | 2026-11-29 | 代码事实 |
| src-10 | `ops-site/scripts/build.sh` | aa3c8f384 | 2026-11-29 | 代码事实 |
| src-11 | 用户需求原文（本会话） | — | 2026-11-29 | 用户陈述 |
| src-12 | 用户选择：迁移范围（本会话） | — | 2026-11-29 | 用户决定 |
| src-13 | 用户选择：旧页处理与旧页配色（本会话） | — | 2026-11-29 | 用户决定 |

观察到的事实：

- ops-site 已是 React 19 + Vite 6 + Tailwind 4 SPA，但只做外层框架。`FeatureFrame` 对每个导航项用 iframe 加载 `/f/<id>/` 的 vanilla 页面（src-01#FeatureFrame）。用户感知的「html 模板化」来自这些 iframe 页面，Go 侧没有使用 `html/template` 渲染页面（src-02）。
- Go 用 `/app/` FileServer 提供 SPA 产物；功能页面和 API 挂在 `/f/<id>/`；`/api/nav` 返回带 `level` 的分组导航，并注入 `datasource-monitor` 虚拟项（src-02#New、#handleNav）。
- 旧页依赖 `shell-nav.js` 的 `OpsUI`、`OpsPerm`、`OpsSubview`、`OpsPortalSites` 等全局对象（src-08）。
- 铁律 11/12：确认弹窗的遮罩和 ESC 不关闭，删除类操作传 `danger`；表单模态禁止点遮罩关闭（src-03）。
- 11-21 设计已确定 Web 迁移到 React + TypeScript + Tailwind SPA，并列出 TanStack Router/Query 与 Zod；旧页作为兼容入口（src-04#1、#4.1）。
- 报错监控的钉钉告警链接固定为 `baseURL + /f/errmon/detail?event=<id>`（src-09）。
- `build.sh` 把 SPA 的 CSS 产物复制为 `static/tailwind.css`，旧页通过它取样式；Dockerfile 用 `cp dist/assets/*.css dist/tailwind.css`，依赖产物只有一个 CSS 文件（src-10）。
- 分析站前端：React 19 + Tailwind v4 `@theme` token + 手写组件（Btn、Panel、Badge、Input、Select、DataTable、Modal、Empty、ErrorBanner、Loading、Metric）+ 内联 SVG 图标，没有路由库和 UI 组件库（src-05、src-06）。
- 分析站 token：ink `#172538`、muted `#68788c`、line `#e2e8f0`、accent `#126f68`、shell `#101e31`，根字号 14px，背景 `#f3f6fa`（src-06）。
- 分析站 `?embed=1` 时隐藏侧栏，嵌入页限 overview/logs/rank；ops-site 侧的 `/analytics/embed` 只给 env 超管签 90 秒 HMAC SKey（src-05、src-07）。该桥接只在 duckdb-lab 分支。

推断：

- 因为 SPA CSS 同时充当旧页样式层，直接改 SPA 的全局 token 或元素样式会改变仍在 iframe 中的旧页外观（inferred，依据 src-10、src-01 的 `import './legacy.css'`）。

## Current State

- 实现状态 `hybrid`：React 外层框架 + 18 个功能约 34 个 vanilla 页面，内嵌 HTML/JS 共约 1.09 万行（命令：`git ls-files ops-site/internal | grep -E '/ui/.*\.(html|js)$' | xargs cat | wc -l`，结果 10884）。
- 首批页面体量（字节）：dashboard 21989；errmon 列表、详情和日志抽屉合计 73534；latmon 28755；userbalance 27624；datasource/monitor 24668。
- 首批页面数据全部来自已有 JSON API（`/f/<id>/api/...`），React 化不需要新增后端接口（src-02，以及各 feature 的 `Mount`）。
- 与旧 UI 耦合的 Go 测试：`errmon`、`latmon`、`userbalance` 的 `mount_test.go`，`dashboard/ui_contract_test.go`。
- `web/src/routeTree.gen.ts`、`routes/modeltest/`、`features/modeltest/` 是 2026-06 的遗留文件，`tsconfig` 只包含 `main.tsx`，构建不引用它们。
- 构建链：`build.sh` 与 Dockerfile 都用 npm；Go build 前必须存在 `static/app` 与 `static/tailwind.css` 产物（src-10、src-04#4.2）。
- 知识状态 `partial`：已读外壳、构建、路由和首批页面的接口清单；首批页面内部交互细节在实施时逐页阅读。

## Candidate Directions

1. 外层框架 + 公共组件 + 首批原生页面（已选，src-12）。其余页面继续在新框架中用 iframe 承载，后续 PR 逐页迁移。冲突面小，每页能单独验收。
2. 一次性全量迁移 34 个页面与 `/admin`、`/login`。改动预计上万行，评审困难，与同事并行改动冲突概率高。未选。
3. 只换外层框架和配色。速度最快，但页面仍是 iframe 里的旧 HTML，不解决不稳定问题。未选。

## Constraints and Non-goals

约束：

- 铁律 5：只改单个 Feature 包与外壳必要部分；Feature 路由前缀 `/f/<id>/` 不变（src-03）。
- 铁律 6：页面站点下拉只切目标，不跨站合并（src-03）。
- 铁律 11/12：React 版确认、提示和表单弹窗必须保留相同语义（src-03）。
- 钉钉告警深链 `/f/errmon/detail?event=<id>` 必须继续可用（src-09）。
- 只读账号在新页面中同样不能执行写操作（src-02、src-08）。
- 未迁移的旧页外观本次保持不变（src-13）。
- 构建产物继续 embed 进 Go 单二进制，运行镜像不含 Node（src-04）。

非目标：

- 不在本 PR 中接入分析站或检测站的嵌入入口（等 duckdb-lab 合入后单独处理）。
- 不迁移 `/admin`、`/login` 与其余旧页面。
- 不修改后端 API 的请求或响应结构。
- 不改钉钉原生小程序。

## Decisions and Assumptions

| id | 内容 | 状态 | 来源 |
|---|---|---|---|
| D1 | 本 PR 范围：外层框架 + 公共组件 + 首批原生页面（渠道健康、报错监控含详情、延迟预警、用户余额、渠道余额监控） | confirmed（用户） | src-12 |
| D2 | 采用分析站前端方式：React + Tailwind v4 `@theme` token + 手写组件与内联 SVG 图标，视觉沿用分析站 | confirmed（用户） | src-11 |
| D3 | 首批页面迁移后删除旧 HTML/JS；直接访问 `/f/<id>/` 或钉钉深链时，Go 重定向到新框架的对应页面 | confirmed（用户） | src-13 |
| D4 | 其余旧页面本次不换配色 | confirmed（用户） | src-13 |
| D5 | 分析站基线取 `github-private/feat/ranking-duckdb-lab` 的最新提交 | confirmed（用户指正分支位置） | src-11 |
| A1 | 不引入 TanStack Router/Query/Zod，沿用分析站的无路由库写法，保留现有 hash 路由格式；与 11-21 设计的技术栈列表不同，需在设计中说明 | assumption（Agent） | src-04、src-05 |
| A2 | SPA 自身 CSS 与旧页 `tailwind.css` 拆成两个产物，保证 D4 | assumption（Agent） | src-10 |
| A3 | 继续使用 npm（package-lock、build.sh、Dockerfile 现状），不切换 bun | assumption（Agent） | src-10 |
| A4 | 基于 `aa3c8f384`（GitHub 私有 main 与 CNB main 的共同祖先）开分支，交付时再按目标仓库同步 | assumption（Agent） | 命令 `git merge-base github-private/main cnb-sync/main` |

## Handoff

- `next`: `dev-spec`，状态 `ready`。
- 进入 `dev-spec` 所需材料：本记录、`2026-11-29-ops-site-analytics-ui-open-questions.md`、src-03 铁律、src-04 设计、分析站 src-05/src-06。
- 非阻塞未决项：OQ-1（PR 目标仓库）、OQ-3（是否引入路由/数据库）、OQ-4（浏览器验证环境）、OQ-5（分析站基线漂移）。OQ-2 已暂缓。

## Verification

- 状态：PASS（复核范围：逐条回查 Evidence 与 Current State 对应的源文件和命令输出；检查每条断言均有 sourceRef；用户提议与决定已分开）。
- 研究运行：`.aib-runtime/discovery/ops-site-analytics-ui/run-20261129`（pinned aa3c8f384）与 `run-20261129-analytics`（pinned 90b89eb0c），本机过程数据，不提交。
