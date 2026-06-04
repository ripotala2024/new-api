---
stepsCompleted: [1, 2, 3, 4]
inputDocuments:
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/prd/prd-ops-site-20260602/addendum.md
  - docs/bmad/prd/prd-ops-site-20260602/.decision-log.md
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/architecture/architecture-ops-site-20260602/addendum.md
  - docs/bmad/briefs/brief-ops-site-20260602/brief.md
project_name: ops-site
date: 2026-06-02
language: zh-CN
---

# ops-site - Epic Breakdown

## Overview

This document provides the complete epic and story breakdown for **ops-site**（new-api 运维管理子站），decomposing the requirements from the PRD and Architecture decisions into implementable stories.

V1 唯一硬交付 = 渠道探活接管（FR-3 + FR-4 + FR-5 + FR-21）+ chb 关闭主站探活开关 + 1 周无生产事故。其余 FR 为 soft-done，达成最好但不阻塞 V1 收口。

## Requirements Inventory

### Functional Requirements

> FR 编号沿用 PRD（保留 13/14/17/18 gap，禁止补号）。

**§4.1 配套系统门户（Portal）**
- **FR-1**：Portal 卡片浏览 — 管理员可在首页看到所有 enabled 的 portal_link，按 category 分组、按 display_order 排序。首页加载 ≤ 1s（V1 卡片数 ≤ 50）；隐藏 link 不出现在前端
- **FR-2**：Portal 卡片管理 — 管理员可新增/编辑/禁用 portal_link，写动作触发审计；name 必填，url 校验为合法 http(s) URL，非法输入拒绝

**§4.2 渠道管理（探活接管）— V1 唯一硬交付**
- **FR-3**：周期探活 cron — ops-site 按可配置间隔（默认 1 分钟）对全部 enabled 渠道发起最小代价探活，结果写入 probe_history。100+ 渠道在 1 分钟周期内全部完成探测；每次记录渠道 ID/上游 endpoint/HTTP 状态/错误信息（截断）/耗时/ts；探活动作本身**不**调用主站任何写接口
- **FR-4**：失败趋势规则判定 — 管理员可定义/编辑 degradation rule（默认提供至少两条 starter rule：连续 N 次失败 / 5 分钟窗口 ≥M 次失败）。规则评估在每次探活后立即触发；评估结果（命中规则 ID + 判定动作）写 audit_log；规则禁用后立即停止评估，无需重启进程
- **FR-5**：自动禁用渠道 — 当 degradation rule 命中"应禁用"动作时，ops-site 调主站 admin API 把渠道置为 disabled。禁用动作走主站 admin API（不直接 UPDATE 主站 PG）；禁用动作生成 audit_log（actor=`ops-site:auto`、规则 ID、命中明细）；admin API 失败重试指数退避最多 3 次，最终失败写 audit_log + 触发告警
- **FR-6**：系统侧 vs 上游侧元数据比对 — 渠道详情页同时呈现主站记录的渠道配置（系统侧）与最近一次成功探活拿到的上游元数据（上游侧），并标记差异。差异字段以视觉标记区分（V1 至少覆盖：模型列表/可用 region/限流配置三类，[ASSUMPTION]）；上游侧无法获取的字段显示为 "unavailable"，不报错

**§4.3 报错大屏**
- **FR-7**：错误聚合 cron — ops-site 按可配置间隔（默认 5 分钟）从主站 PG（通过 SqlExecAPI 只读模式）拉取最近增量错误日志，按渠道 × 错误码 × 时间窗聚合后写入自身库。单次聚合作业不超时阈值（[ASSUMPTION] 5 min 周期下 95P ≤ 30s）；聚合作业失败不影响主站；ops-site 端记录失败 + 触发告警；不向主站写任何数据
- **FR-8**：报错大屏视图 — 管理员可查看：当前 24h 错误趋势（按渠道/错误码维度切换）、Top-N 渠道、Top-N 错误码，并下钻到具体错误样本。默认时间窗 24h，用户可切换 1h / 24h / 7d；下钻样本仅展示主站日志已有字段，ops-site 不二次脱敏（[ASSUMPTION]）
- **FR-9**：错误趋势告警 — 管理员可定义阈值规则（如"渠道 X 在 5min 内错误率 > 30%"），命中后通过告警通道发送。告警载荷包含渠道名、错误码、采样错误样本、时间窗、规则 ID；同一规则在抖动期内（默认 15 min）只发一次（防告警风暴）

**§4.4 渠道余额监控**
- **FR-10**：余额轮询 cron — ops-site 按可配置间隔（默认每小时）轮询所有支持余额查询的上游，写入 balance_history。不支持余额查询的上游显式标注为 "unsupported"（不重复尝试也不报错）
- **FR-11**：余额状态分类 — 管理员可为每个渠道定义余额阈值（充足 / 预警 / 不足），余额状态在前端按颜色与排序优先级呈现。阈值变更后立即按最新阈值评估（无需等下一轮 cron）；状态来源（cron 时间戳）与原值同时呈现
- **FR-12**：余额预警告警 — 状态从"充足/预警"跳到"不足"或长时间停留在"不足"时通过告警通道发出。状态跳变即时发；长时间停留按可配频率（默认每 6 小时）重提醒一次；告警去抖：同一渠道 + 同一状态在去抖窗内只发一次

**§4.5 令牌管理（提权稽核）**
- **FR-15**：令牌跨用户查询 — 管理员可按用户 / 状态 / 额度区间 / 创建时间窗过滤主站全部令牌。数据来源走 SqlExecAPI 只读模式（不直接 SELECT 主站 PG）；查询结果分页，单页 ≤ 200 条，总条数大时优雅降级；含敏感字段（如 token 全文）的展示遵循主站 admin 已有的脱敏策略，ops-site 不增加可见性
- **FR-16**：令牌稽核动作 — 当管理员决定对某令牌做禁用 / 改额度等写动作时，ops-site 跳转或代理调用主站 admin API。ops-site 自身代码路径**不存在**对主站令牌表的 UPDATE/DELETE；写动作生成 audit_log（before/after 由 ops-site 在调用前后查询拼接）

**§4.6 模型测试**
- **FR-19**：单次模型测试 — 管理员可手动触发一次 channel × model 测试，结果立即返回并写 probe_history（与探活共表，区分 source 字段为 manual）。单次测试 timeout 上限可配（默认 30s）；不影响周期探活节奏；并发上限独立配置；不会自动写主站任何状态（即使返回失败也只是记录，不触发自动禁用）

**§4.7 共享基础设施（页面外能力）**
- **FR-20**：cron 调度框架 — ops-site 提供统一的 cron 注册与执行视图，所有周期作业（探活、聚合、余额轮询、月度自检、归档）走同一框架。每次执行写 cron_run_history（job ID、开始时间、结束时间、状态、错误信息）；前端可看到所有 job 的最近 N 次运行状态；job 失败 ≥ 阈值次连续后触发告警
- **FR-21**：全局审计日志 — 任何"被审计的动作"都通过统一 audit API 落 audit_log。字段：ts/actor（user 或 `ops-site:auto`）/object_type/object_id/action/before_json/after_json/context（规则 ID/cron job ID/调用栈摘要）；前端审计页可按 actor/object_type/时间窗过滤；audit API 不可绕过——所有对主站的写调用以及 ops-site 自有配置变更都必须经过它
- **FR-22**：告警通道 — ops-site 支持钉钉 / 邮件 / webhook 三种告警通道，外加**兜底邮件**强制配置；alert_rule 支持 channels 列表。业务首发任选其一（优先钉钉）；兜底邮件**单独**用于 R5 月度自检失败（绕过告警通道选择）；单次告警发送失败 alert_history 记录失败原因，不重试以避免风暴

### NonFunctional Requirements

- **NFR-1（不波及主站 SLA）**：读走 SqlExecAPI 只读模式 + 并发上限可配（默认不超过主站现有 admin 工具产生的总和）；写走主站 admin API，超时 5s + 指数退避最多 3 次，仍失败写 audit_log + 触发告警；主站 5xx/超时不允许导致 ops-site cron 卡死（必须 timeout + 异步隔离）
- **NFR-2（性能预算）**：100+ 渠道在 1 分钟周期内全部探完；报错大屏 24h 视图首屏 ≤ 2s（自身库已聚合）；门户首页 ≤ 1s
- **NFR-3（可观测性）**：每条 cron job、每次主站调用、每次告警发送都写历史；前端有可视化运行状态视图
- **NFR-4（兼容性 — 主站 DB 矩阵跟随）**：ops-site 的主站 PG 访问通过现有 GORM 抽象。**主站换 MySQL，ops-site 自动跟随**，不要求 ops-site 重写
- **NFR-5（易回滚）**：ops-site 整体可下线（关进程） → 主站重启探活 system option → 业务连续。无任何"下不掉"的耦合
- **NFR-6（前端栈一致性）**：React 19 + Base UI + Tailwind，与主站 web/default 一致；但**不**直接 import 主站前端组件（避免反向耦合）
- **NFR-S（安全）**：admin token / 告警 secret 走 secret store（不进 portal_link / alert_rule 明文字段）；输入校验拒绝非法 URL
- **NFR-A（审计）**：任何对主站的写动作（直接或间接）必须留 audit_log（actor / before-after / 关联规则 ID）
- **NFR-I（集成）**：与主站契约稳定性是头号工程约束；schema 漂移由 R1 编译期断言 + W0 PoC 兜底

### Additional Requirements

> 来自 architecture.md 的硬约束与跨切关注点，必须在 stories 中显式落地。

**硬约束（来自 §Technical Constraints）：**
- C1 主站零代码改动 — Go 源码、API、schema 均不被修改
- C2 直连主站 PG 仅只读（PR #29 SqlExecAPI）；GORM 抽象跟随主站；禁止 ops-site 写主站任何表
- C3 写动作走主站 admin API；超时 5s、指数退避、最终失败写审计 + 告警
- C4 ops-site 自有 SQLite 库（审计/配置/cron/探活/余额/告警/portal 等全部 12 张主表）
- C5 90 天滚动 + 月归档（归档文件名 `ops-site-archive-YYYYMM.db`，audit_log 与 secret_store 永久保留）
- C6 内网/VPC 部署；reverse proxy 前置
- C7 前端不 import 主站组件（同栈不同代码库）
- C8 W0 PoC 必须先验证（PG schema 一致性 + admin API 集成 + 共享基础设施可达性）通过才进 W1

**跨切关注点（CC）：**
- CC-1 跨进程契约稳定性：编译期断言 + W0 PoC + R5 月度自检 cron 三道兜底
- CC-2 统一 cron 框架（所有周期作业用同一调度器，统一历史表 + 失败阈值告警）
- CC-3 统一审计（actor 区分 `ops-site:user:<id>` vs `ops-site:auto:<rule-id>`）
- CC-4 统一告警分发（共用通道；抖动期去重默认 15min；兜底邮件通道独立）
- CC-5 secret 隔离（admin token / webhook secret / SMTP 凭据全部走 secret store）
- CC-6 跨 DB 矩阵（ops-site 自有库 SQLite + 主站访问 SQLite/MySQL/PG 三选一；两套 GORM dialect 同进程并存；禁止 cross-DB JOIN）
- CC-7 可回滚（进程下线 + 主站重启探活 system option → 业务连续）
- CC-8 观测一致性（每个 cron run / 每次主站调用 / 每次告警 都要有结构化历史 + 前端可视化）
- CC-9 设计语言数字化（原型调色板/字体/间距/圆角/阴影/badge 7 色规则抽成可消费的 token）
- CC-10 简单实用原则（避免过度抽象、过度组件化、过度工具链）

**W0 PoC 关键 KPI（K1-K6 必须全绿才进 W1）：**
- K1 schema 漂移检测（schemaassert 启动期 0 项 diff）
- K2 admin API 端到端（disable + 恢复，单次 < 3s）
- K3 SqlExecAPI 端到端（4 个 SQL 模板成功，错误率 0）
- K4 cron 框架（dummy_tick 5 次全部成功 + cron_run_history 落库）
- K5 告警通道（钉钉 + 邮件 + webhook 各 1 条；dedup key 生效）
- K6 鉴权链路（主站登录 → ops-site → audit_log actor 正确）

**部署/运维：**
- 单二进制 + 静态产物 embed（同主站发布形态）
- 端口 `OPS_SITE_PORT`（默认 3001，避开主站）
- R5 月度自检 cron：每月 1 号触发，验证 (1) PG 连通 (2) admin API 连通 (3) 告警通道连通 (4) 归档完整性；任意失败走兜底邮件

### UX Design Requirements

> 来自 architecture.md frontmatter `uxConstraint` 与 §Open Conflicts §Frontend Architecture 沉淀的设计语言契约。

- **UX-DR1**：sidebar+topbar+main 三段布局（L2 不可改）— 所有 6 页共用同一外壳；sidebar 含 nav；topbar 含 title + time + avatar；main 含 page-header + page-sub
- **UX-DR2**：设计 token 数字化（CC-9）— 把原型调色板（slate/blue 主色 + 7 色 badge）、Noto Sans SC 字体、间距、圆角、阴影、inline SVG stroke 图标抽成 Tailwind v4 `@theme inline` token 或 CSS variables，6 页强制消费同一 token
- **UX-DR3**：Tailwind v4 + cva 变体合成机制（L3 实现机制） — 不复用主站组件库（C7 + NFR-6 约束）；自研轻组件 + Tailwind utility；class 用 prettier-plugin-tailwindcss 自动排序
- **UX-DR4**：lucide-react 图标统一 — V1 不引第二套图标库（CC-10）；与原型 inline SVG stroke 风格兼容
- **UX-DR5**：TanStack Router file-based 路由 + 共享 layout — 6 路由 = 6 页（portal / channel / dashboard / balance / token / modeltest）
- **UX-DR6**：Portal 视觉沿用 region-tabs 形态（顶部 TAB = portal_link.category；类目下卡片 = 同 category 链接列表）；跳转方式默认新标签页（避开 X-Frame-Options 限制）
- **UX-DR7**：渠道详情页系统侧/上游侧字段差异以视觉标记区分（FR-6 落地约束；至少覆盖模型列表/可用 region/限流配置三类）
- **UX-DR8**：报错大屏首屏 ≤ 2s（NFR-2 性能预算）— 表格走 `@tanstack/react-virtual`；图表 lazy load（路由级 dynamic import）
- **UX-DR9**：i18n（i18next，初期 zh + en，PRD 词条原样作为 key）— 沿用主站 i18n 工具链
- **UX-DR10**：cron 运行状态视图（NFR-3 可观测性）— 前端可看到所有 job 的最近 N 次运行状态、失败次数、最后一次错误信息
- **UX-DR11**：审计页面三维过滤 — actor / object_type / 时间窗（FR-21 前端落地约束）
- **UX-DR12**：告警通道配置页 — 三种通道（钉钉/邮件/webhook）+ 兜底邮件独立配置；secret 字段走 secret store 不直接渲染

### FR Coverage Map

| FR | Epic | 落点 |
|---|---|---|
| FR-1 / FR-2 | Epic 6 配套系统门户 | Portal 卡片浏览 + 管理 |
| FR-3 / FR-4 / FR-5 / FR-6 | Epic 1 渠道探活接管 | 探活 cron + 失败趋势规则 + 自动禁用 + 元数据比对 |
| FR-7 / FR-8 / FR-9 | Epic 2 报错大屏 | 错误聚合 + 大屏视图 + 趋势告警 |
| FR-10 / FR-11 / FR-12 | Epic 3 渠道余额监控 | 余额轮询 + 状态分类 + 预警告警 |
| FR-15 / FR-16 | Epic 4 令牌跨用户稽核 | 令牌跨用户查询 + 稽核动作 |
| FR-19 | Epic 5 模型测试 | 单次模型测试 |
| FR-20 / FR-21 / FR-22 | Epic 0 项目骨架与共享基础设施 | cron 调度 + 全局审计 + 告警通道 |

> 编号 13/14/17/18 是 PRD 的有意 gap，禁止补号、禁止改号。

## Epic List

### Epic 0: 项目骨架与共享基础设施（W0 PoC 兑现）

ops-site 进程作为运维子站的骨架立起来——cron 调度框架可见、统一审计可写、告警通道（钉钉/邮件/webhook + 兜底邮件）可达、admin/sqlexec/secret 三客户端就位、schema 漂移断言生效。这是 V1 hard-done 的零号石头。

**FRs covered:** FR-20, FR-21, FR-22
**附带交付:** 项目骨架（Go module + Gin + 双 GORM dialect + React 19 + Tailwind v4 + TanStack Router）、W0 PoC 6 项 KPI（K1-K6）通过、登录鉴权链路（复用主站 admin login）、设计 token 数字化骨架（CC-9 兑现路径）
**完成判据:** 空白首页能登录 → cron 能注册并跑 → 审计可写可查 → 三类告警可发 → schemaassert 启动期 0 项 diff
**独立性:** 完成后已可空白部署、无任何业务页面，但所有底座可观测可触发

### Epic 1: 渠道探活接管（V1 唯一硬交付，UJ-2）

ops-site 接管原本由主站每分钟运行的渠道探活；自动按 degradation rule 禁用退化渠道；chb 可关闭主站探活 system option。**这是 V1 hard-done 的全部判据**。

**FRs covered:** FR-3, FR-4, FR-5, FR-6
**依赖:** Epic 0 的 cron 框架 + audit + alert + adminclient + sqlexecclient
**完成判据:** SM-1（hard-done 三条标准 100% 达成：FR-3/4/5/21 上线 + chb 关探活开关 + 1 周无生产事故）

### Epic 2: 报错大屏（UJ-1）

早晨打开报错大屏，按渠道 × 错误码 × 24h 趋势看完，判断哪条线需要介入；不登服务器、不写 SQL；阈值规则触发告警。

**FRs covered:** FR-7, FR-8, FR-9
**依赖:** Epic 0 的 cron 框架 + alert + sqlexecclient
**完成判据:** 24h 视图首屏 ≤ 2s（NFR-2）；5 min 聚合作业 95P ≤ 30s；阈值告警抖动期默认 15min 去重生效

### Epic 3: 渠道余额监控（UJ-3）

余额状态分类（充足 / 预警 / 不足）大屏一眼看到，跳变即告警，闭环到充值或停用决策。

**FRs covered:** FR-10, FR-11, FR-12
**依赖:** Epic 0 的 cron 框架 + alert + providerclient + secret store
**完成判据:** 不支持余额查询的上游显式标注 unsupported；阈值变更立即生效；状态跳变即时发告警，长时间停留按可配频率重提醒

### Epic 4: 令牌跨用户稽核（UJ-4）

客服反馈"某用户额度异常"时，跨用户全表查询令牌，过滤后定位问题；写动作走主站 admin API + 留审计。

**FRs covered:** FR-15, FR-16
**依赖:** Epic 0 的 sqlexecclient + adminclient + audit
**完成判据:** 单页 ≤ 200 条；ops-site 自身代码路径**不存在**对主站令牌表的 UPDATE/DELETE；写动作 audit_log 含 before/after

### Epic 5: 模型测试（UJ-5）

排障期间，单次 channel × model 测试一键发起，看返回码与延迟，判断是否继续深查。

**FRs covered:** FR-19
**依赖:** Epic 0 + Epic 1 的 probe_history 表（共表，source=manual）+ providerclient
**完成判据:** 单次测试 timeout 默认 30s 可配；不影响周期探活节奏；测试失败不触发自动禁用

### Epic 6: 配套系统门户（UJ-6）

团队所有配套子系统（号池 / 工具 / 其它 region 部署）入口收口到 ops-site 首页，按 category TAB 分组，点击新标签页打开。

**FRs covered:** FR-1, FR-2
**依赖:** Epic 0 的 audit + 鉴权链路
**完成判据:** 首页加载 ≤ 1s（V1 ≤ 50 卡片）；name 必填 + url 校验为合法 http(s)；写动作触发审计

### Epic 7: 数据治理与自我闭环

历史数据按 90 天滚动 + 月初归档（`ops-site-archive-YYYYMM.db`）；R5 月度自检 cron 验证 PG 连通 / admin API 连通 / 告警通道连通 / 归档完整性；任意失败走兜底邮件。

**FRs covered:** 无独立 FR（兑现 NFR-3 / NFR-5 / PRD §6.1 + §11.3）
**依赖:** Epic 0 的 cron 框架 + 告警通道 + 兜底邮件
**完成判据:** 月初归档 cron 跑通；R5 月度自检 4 项验证全部触发；audit_log 与 secret_store 永久保留不被滚动

---

## Epic 0: 项目骨架与共享基础设施（W0 PoC 兑现）

ops-site 进程的骨架与 6 页共用底座。所有页面 Epic 都依赖本 Epic 完成。完成后 ops-site 已可空白部署、cron 可跑、审计可写、三类告警可发、schema 漂移断言生效。

### Story 0.1: 项目骨架与开发环境

As a ops-site 开发者，
I want 在 monorepo 子路径 `ops-site/` 下建立 Go module + React 前端骨架并能本地启动，
So that 后续所有 W0 PoC 与业务 story 都有可运行环境。

**Acceptance Criteria:**

**Given** 开发者在 monorepo `extends/new-api/` 下
**When** 执行 `cd ops-site && go run ./cmd/ops-site` 与 `cd ops-site/web && bun run dev`
**Then** 后端启动在 `OPS_SITE_PORT`（默认 3001）+ 前端 dev server 启动
**And** 后端 `GET /health` 返回 200 与 JSON `{"success":true}`
**And** 前端首页能加载并渲染 sidebar+topbar+main 三段布局占位

**Given** 后端 `go.mod` module 路径
**When** 检查 module 声明
**Then** 是 `github.com/QuantumNous/new-api/ops-site`，依赖 Gin v1.9.1 + GORM v1.25.2 + gocron/v2，跟随主站 go.mod 版本

**Given** 前端 `package.json`
**When** 检查依赖
**Then** 包含 React 19 + Tailwind v4 + TanStack Router/Query/Table + lucide-react，且**不**直接 import 主站 web/default 组件（C7 / NFR-6）

**Given** 仓库中存在 `ops-site/README.md`
**When** 阅读 dev runbook 章节
**Then** 给出本地启动、构建（`cd ops-site/web && bun run build` → `cd ops-site && go build -o ops-site ./cmd/ops-site`）、单二进制 embed 前端产物的步骤

### Story 0.2: ops-site 自有库初始化与主站 schema 断言

As a ops-site 开发者，
I want 在启动期建好 ops-site 自有 SQLite 库的 12 张主表 + 对主站表做 schema 漂移断言，
So that 后续 cron / audit / alert / portal 都有落库能力，并避免主站 schema 变更悄悄打穿。

**Acceptance Criteria:**

**Given** ops-site 首次启动且自有库不存在
**When** 启动流程执行 `migrations/` 目录下的 baseline 迁移
**Then** 12 张主表（portal_link / degradation_rule / probe_history / error_aggregation / balance_threshold / balance_history / alert_rule / alert_history / cron_run_history / audit_log / secret_store / system_config）全部创建成功
**And** 生产模式**禁止**开 GORM AutoMigrate

**Given** ops-site 启动且配置已指向主站 PG
**When** `internal/upstream/schemaassert` 通过 sqlexecclient HTTP 拉 `information_schema` 与本地 import 的主站 GORM model 类型定义比对
**Then** channels / tokens / users / logs 等被 ops-site 复用的表的字段类型 + 主键 + 唯一索引差异为 0 项时进入下一阶段
**And** 任一项 diff 都触发 fail-fast（进程退出 + 启动日志输出 diff 明细）

### Story 0.3: SqlExecAPI 只读客户端

As a ops-site 后端开发者，
I want 一个封装了主站 PR #29 SqlExecAPI 只读模式的 HTTP 客户端 sqlexecclient + 一组通过白名单的 SQL 模板，
So that 后续所有读主站数据（探活元数据 / 错误日志 / 令牌列表 / 用户）都走唯一通道，不绕开。

**Acceptance Criteria:**

**Given** sqlexecclient 已实现于 `internal/upstream/sqlexecclient/`
**When** 调用方传入 SQL 模板 + 参数
**Then** 客户端通过 HTTP POST 调主站 SqlExecAPI 只读端点，**不**直连主站 DB
**And** 响应结果按 GORM model 类型反序列化为 DTO

**Given** 4 个 W0 PoC SQL 模板（channels / tokens / users / logs 各一）
**When** 通过 sqlexecclient 各调用 1 次
**Then** 全部成功返回，行数不超过配置上限，错误率 0（W0 K3 通过判据）

**Given** sqlexecclient 配置中并发上限可配
**When** 并发调用超过上限
**Then** 客户端排队或拒绝（不绕过限制），且默认上限不超过主站 admin 工具产生的总和（NFR-1）

### Story 0.4: 主站 admin API 客户端 + secret store

As a ops-site 后端开发者，
I want 一个封装了主站 admin API 的 HTTP 客户端 adminclient + AES-256-GCM 加密的 secret store 来存 admin token / 告警 secret / SMTP 凭据，
So that 后续所有写主站动作（禁用渠道 / 改令牌）都走唯一通道、超时 + 重试可控、secret 不入业务表明文。

**Acceptance Criteria:**

**Given** secret store 已实现于 `internal/secret/`，env `OPS_SITE_SECRET_KEY` ≥ 32 byte
**When** 调用 `secret.Set("mainstation_admin_token", value)`
**Then** value 经 AES-256-GCM 加密 + 随机 nonce，密文 base64 入 `secret_store.value`
**And** env `OPS_SITE_SECRET_KEY` 缺失时进程启动失败

**Given** adminclient 已实现于 `internal/upstream/adminclient/`，admin token 来自 secret store
**When** 调用 `adminclient.DisableChannel(id)` 与 `adminclient.RestoreChannel(id)` 各 1 次
**Then** 两次调用均成功，单次端到端 < 3s（W0 K2 通过判据）
**And** 超时硬上限 5s，写动作重试指数退避最多 3 次（NFR-1）

**Given** adminclient 调用 401（admin token 失效）
**When** 错误返回
**Then** 客户端写 audit_log + 触发告警，但不卡死调用栈，cron 任务继续推进

**Given** ops-site 代码仓库
**When** 执行静态扫描（grep / Lint）
**Then** 不存在任何对主站 channels / tokens / users / logs 表的 UPDATE / INSERT / DELETE 路径（C2 / C3 强约束）

### Story 0.5: cron 调度框架与运行状态视图

As a 运维成员，
I want 一个统一的 cron 调度框架（gocron v2 + cron_run_history）+ 前端可视化所有 job 的运行状态，
So that 探活 / 聚合 / 余额 / 月度自检 / 归档 5 类周期作业共享同一调度器、可观测、可触发告警（FR-20 + UX-DR10）。

**Acceptance Criteria:**

**Given** `internal/cron/` 提供 `RegisterJob(id, schedule, fn)` 与 `WithEventListeners` 失败钩子
**When** 注册一个 `dummy_tick` job 每分钟跑一次，持续 5 分钟
**Then** 5 次全部成功 + `cron_run_history` 落 5 条记录（含 job ID / 开始时间 / 结束时间 / 状态 / 错误信息）+ `OnError` 钩子未误触发（W0 K4 通过判据）

**Given** 任意 cron job 连续失败 ≥ 阈值次（默认 3 次，可配）
**When** 失败钩子触发
**Then** 通过 §0.7 告警通道分发器发送告警，载荷含 job ID + 最后一次错误信息

**Given** 前端 `/cron-status` 页面
**When** 用户访问
**Then** 显示所有已注册 job 的最近 N 次（默认 20 次）运行状态 + 失败次数 + 最后一次错误信息（NFR-3 + UX-DR10）
**And** 视图沿用 sidebar+topbar+main 三段布局，复用 §0.9 的设计 token

### Story 0.6: 全局审计日志（audit API + 审计页）

As a 运维成员，
I want 一个不可绕过的全局审计 API + 三维过滤的审计页，
So that 任何对主站的写动作（人工或自动）以及 ops-site 自有配置变更都可被回查（FR-21 + UX-DR11）。

**Acceptance Criteria:**

**Given** `internal/audit/` 提供 `Write(ctx, entry)` + middleware 包装器
**When** 任何对主站 admin API 的调用与对 ops-site 自有配置（degradation_rule / alert_rule / portal_link / 阈值 / system_config）的写动作发生
**Then** 必先通过 audit middleware 写 audit_log 再执行真实调用，audit_log 字段完整（ts / actor / object_type / object_id / action / before_json / after_json / context）

**Given** 审计 actor 命名约定
**When** 操作来自人工
**Then** actor=`ops-site:user:<mainstation_user_id>`
**When** 操作来自自动 cron 命中规则
**Then** actor=`ops-site:auto:<rule-id>` 或 `ops-site:auto`，context 含规则 ID + 命中明细

**Given** 前端 `/audit` 页面
**When** 用户访问
**Then** 可按 actor / object_type / 时间窗三维过滤；分页（单页 ≤ 50 条）；before/after JSON 可展开查看（UX-DR11）

**Given** 代码静态扫描
**When** 检查所有对 adminclient 与配置写库的访问
**Then** 100% 经过 audit middleware 包装（不可绕过强约束 §11.1）

### Story 0.7: 告警通道分发器与告警配置页

As a 运维成员，
I want 一个支持钉钉 / 邮件 / webhook 三种通道 + 兜底邮件的告警分发器 + 一个告警配置页，
So that 错误趋势 / 余额预警 / cron 失败 / 月度自检失败 共用统一通道，且兜底邮件单独保障 R5 月度自检（FR-22 + UX-DR12）。

**Acceptance Criteria:**

**Given** `internal/alert/` 提供 `Send(ctx, channels, payload, dedup_key)` 三方法
**When** 同一 dedup_key 在抖动期窗口内（默认 15 min，可配）连续触发
**Then** 只发送一次，其余记录到 alert_history 但不发送（防告警风暴）

**Given** 钉钉 + 邮件 + webhook 三个通道各发 1 条测试告警
**When** 调用 `Send` 各一次
**Then** 三个通道目标都收到 + alert_history 落库 + dedup key 生效（W0 K5 通过判据）
**And** 单次告警发送失败：alert_history 记录失败原因；**不重试**以避免风暴

**Given** R5 月度自检 cron 失败
**When** 触发告警
**Then** 直接走兜底邮件（独立 SMTP 配置，不参与 dedup），绕过通用 alert_rule.channels 选择

**Given** 前端 `/alert-config` 页面
**When** 用户访问并编辑某 alert_rule
**Then** 可选择 channels（多选）+ 配置阈值 + 配置抖动期；secret 字段（钉钉 webhook secret / SMTP 密码）走 secret store，前端**不**直接渲染明文（NFR-S + UX-DR12）

### Story 0.8: 鉴权链路与前端外壳

As a 运维成员，
I want 复用主站 admin 登录的鉴权链路 + 沿用原型设计语言的前端外壳（sidebar+topbar+main 三段布局 + 设计 token + 6 路由占位），
So that 不引入二套登录系统、视觉与原型一致、6 页可被持续填充（D2.1 + UX-DR1/2/3/4/5 + W0 K6）。

**Acceptance Criteria:**

**Given** 用户已通过浏览器登录主站
**When** 访问 ops-site 首页
**Then** ops-site `middleware/auth.go` 把 `Authorization` header 转发到主站 `/api/user/self` 验证；验证通过后请求继续
**And** 调用 ops-site `/api/v1/portal-links` 返回 200 + audit_log 落库 actor=`ops-site:user:<uid>` 正确（W0 K6 通过判据）

**Given** 用户未登录或 token 失效
**When** 访问任意 ops-site 受保护接口
**Then** 401 响应 + 前端跳转主站登录页

**Given** 前端 `web/src/styles/theme.css` 与 Tailwind v4 `@theme inline`
**When** 检查设计 token
**Then** 已数字化原型调色板（slate/blue 主色 + 7 色 badge）、Noto Sans SC 字体、间距、圆角、阴影规则；6 页强制消费同一 token（CC-9）

**Given** 前端路由配置（TanStack Router file-based）
**When** 检查 `web/src/routes/`
**Then** 6 路由占位齐全：`/portal`（含 region-tabs 形态占位）、`/channel`、`/dashboard`、`/balance`、`/token`、`/modeltest`，且共享 sidebar+topbar layout（UX-DR1 / UX-DR5）
**And** 所有图标走 `lucide-react`，未引入第二套图标库（CC-10 + UX-DR4）

### Story 0.9: W0 PoC pass criteria 验证与 sign-off

As a chb，
I want W0 PoC 6 项 KPI（K1-K6）的端到端验证脚本 + 失败登记机制，
So that 在 W1 启动前能基于客观证据判断是否可以推进（C8 + Gap-4 兑现）。

**Acceptance Criteria:**

**Given** 一套 PoC 验证脚本（`ops-site/scripts/poc/`）
**When** chb 在 W0 末执行 `bash scripts/poc/run-all.sh`
**Then** 脚本依次跑 K1-K6 共 6 项验证（schema 漂移 / admin API 端到端 / SqlExecAPI 端到端 / cron 框架 / 告警通道 / 鉴权链路），结果输出到 `poc-result-YYYYMMDD.md`

**Given** 6 项 KPI
**When** 全部绿
**Then** chb 在 `poc-result-YYYYMMDD.md` 末尾签字，W1 允许启动

**Given** 任一项失败
**When** 验证脚本退出
**Then** 在 `docs/bmad/architecture/architecture-ops-site-20260602/poc-failure-log.md` 登记失败 KPI / 原因 / 修复方向 / 重测日期；**不允许**"先做 W1 再补 W0"

---

## Epic 1: 渠道探活接管（V1 唯一硬交付）

ops-site 接管原本由主站每分钟运行的渠道探活；自动按 degradation rule 禁用退化渠道；chb 可关闭主站探活 system option。本 Epic 完成 = V1 hard-done 三条标准 100% 达成。

### Story 1.1: 周期探活 cron 与 probe_history

As a ops-site，
I want 按可配置间隔（默认 1 分钟）对全部 enabled 渠道发起最小代价探活并记录历史，
So that 替代主站每分钟探活的负载（FR-3）。

**Acceptance Criteria:**

**Given** ops-site 已启动且主站现有 ≥ 100 个 enabled 渠道
**When** cron `probe_tick` 触发一次
**Then** 1 分钟内对全部 enabled 渠道完成探测；并发上限可配（默认满足 100+ 规模）
**And** 每次探测写 probe_history（渠道 ID / 上游 endpoint / HTTP 状态 / 错误信息（截断到固定长度，例如 500 char）/ 耗时 ms / ts / source=`auto`）

**Given** 探活动作执行
**When** 检查代码路径
**Then** 探活本身**不**调用主站任何写接口；元数据读取走 sqlexecclient（C2）

**Given** 渠道列表来源
**When** cron 拉取 enabled 渠道列表
**Then** 走 sqlexecclient 只读模式，60s TTL 内存缓存（D1.4），写动作主动 invalidate

### Story 1.2: degradation rule 引擎与编辑

As a 运维成员，
I want 定义/编辑失败趋势规则（至少两条 starter rule），
So that ops-site 能客观判定渠道是否需要禁用（FR-4 + SM-C2 不允许默认值 = "1 次失败即禁用"）。

**Acceptance Criteria:**

**Given** ops-site 首次启动
**When** baseline 迁移完成
**Then** degradation_rule 表预置至少 2 条 starter rule：连续 N 次失败（默认 N=5）+ 5 分钟窗口 ≥ M 次失败（默认 M=10），均为 enabled

**Given** 探活 cron 完成一次
**When** 触发规则评估
**Then** 立即对每个渠道按全部 enabled 规则评估；命中规则 ID + 判定动作（disable / alert / noop）写 audit_log

**Given** 运维在前端编辑或禁用某规则
**When** 提交保存
**Then** 写动作经 audit middleware → 落 degradation_rule + audit_log（before/after JSON）；下一次探活立即按新规则评估，无需重启进程

**Given** 默认规则不允许激进化
**When** 用户在前端尝试创建"1 次失败即禁用"规则
**Then** 前端给出 SM-C2 警告并要求二次确认（提示：误杀正常瞬时抖动的风险）

### Story 1.3: 自动禁用渠道 + 重试 + 告警

As a ops-site，
I want 当 degradation rule 命中"应禁用"动作时调主站 admin API 自动禁用渠道并发告警，
So that 退化渠道在无人干预下被及时止损（FR-5 + V1 hard-done 核心动作）。

**Acceptance Criteria:**

**Given** 规则评估命中"应禁用"动作
**When** ops-site 调 adminclient.DisableChannel(id)
**Then** 写动作走主站 admin API（不直接 UPDATE 主站 PG）；禁用动作生成 audit_log（actor=`ops-site:auto`，context 含规则 ID + 命中明细）

**Given** admin API 调用失败
**When** 失败原因为 5xx 或超时
**Then** 指数退避重试最多 3 次；最终失败写 audit_log（含错误信息）+ 触发告警（dedup_key=`channel:<id>:auto-disable-failed`）

**Given** 自动禁用成功
**When** 状态发生变化
**Then** 通过 §0.7 告警通道发送告警，载荷含渠道名 / 命中规则 ID / 禁用原因 / 时间戳

**Given** ops-site 代码仓库
**When** 检查写主站表的代码路径
**Then** 不存在任何对 channels 表的 UPDATE/INSERT/DELETE（C2 强约束验证）

### Story 1.4: 渠道详情：系统侧 vs 上游侧元数据比对

As a 运维成员，
I want 在渠道详情页同时看到主站记录的渠道配置（系统侧）与最近一次成功探活拿到的上游元数据（上游侧）并标记差异，
So that 一眼判断主站配置是否与上游真实状态对齐（FR-6 + UX-DR7）。

**Acceptance Criteria:**

**Given** 某渠道最近一次探活成功
**When** 用户访问该渠道详情页
**Then** 页面分两栏渲染：左栏 = 主站 channels 表元数据（来自 sqlexecclient），右栏 = 上游元数据（来自 probe_history.metadata_json）
**And** 至少覆盖三类字段比对：模型列表、可用 region、限流配置（[ASSUMPTION]）；差异字段以视觉标记区分（UX-DR7）

**Given** 上游侧某字段未能获取
**When** 渲染该字段
**Then** 显示为 "unavailable"，不报错（FR-6 落地约束）
**And** 页面整体不因部分字段缺失而失败

### Story 1.5: 手动触发探活与撤销自动禁用

As a 运维成员，
I want 在渠道详情页手动触发一次探活 + 在被自动禁用的渠道上一键恢复（走主站 admin API），
So that 排障期间可以即时验证状态、误杀渠道可以快速恢复。

**Acceptance Criteria:**

**Given** 用户在渠道列表点击"立即探活"
**When** ops-site 接收请求
**Then** 立即对该渠道发起一次探活，结果写 probe_history（source=`manual`），不影响周期 cron 节奏

**Given** 某渠道被自动禁用（actor=`ops-site:auto`）
**When** 用户在详情页点击"恢复（启用）"
**Then** ops-site 调 adminclient.RestoreChannel(id)，写动作经 audit middleware → audit_log（actor=`ops-site:user:<uid>`，context 含原命中规则 ID）
**And** V1 不做"自动恢复"——只人工恢复（OQ-6 默认）

**Given** 审计页查询某次自动禁用记录
**When** 用户点击"反查触发原因"
**Then** 可下钻到对应的命中规则 ID + 触发时刻前后窗口的 probe_history（满足 FR-21 落地约束 §4.2 注 audit_log 反查链路）

---

## Epic 2: 报错大屏（错误聚合 + 趋势告警）

实现 5 分钟周期主站日志聚合 + 24h 趋势视图 + 阈值告警，让团队成员到岗第一件事看大屏判断渠道健康。

### Story 2.1: 错误聚合 cron 与 error_aggregation 表

As a ops-site 后端，
I want 一个 5 分钟周期的错误聚合 cron 从主站 PG 拉取增量错误日志按渠道 × 错误码 × 时间窗聚合写入 error_aggregation 表，
So that 报错大屏前端读自身库即可，不阻塞主站（FR-7）。

**Acceptance Criteria:**

**Given** 一个 cron job 注册到 §0.5 调度框架，间隔默认 5 分钟可配
**When** job 触发
**Then** 通过 sqlexecclient 拉取主站 logs 表自上次运行以来的增量错误日志
**And** 按 (channel_id, error_code, time_bucket) 聚合后写入 error_aggregation 表
**And** 单次聚合作业 95P ≤ 30s（[ASSUMPTION] NFR-2）

**Given** 主站 PG 不可达或返回 5xx
**When** 聚合 job 触发
**Then** ops-site 端记录失败到 cron_run_history + 触发告警（dedup_key=`cron:error_aggregation:failed`）
**And** 不向主站写任何数据（FR-7 强约束）

### Story 2.2: 报错大屏视图（趋势图 + Top-N + 下钻）

As a 运维成员，
I want 报错大屏首屏展示 24h 错误趋势 + Top-N 渠道 + Top-N 错误码 + 错误样本下钻，
So that 不登服务器、不写 SQL 即可判断渠道健康（FR-8 + UJ-1）。

**Acceptance Criteria:**

**Given** error_aggregation 表已被聚合 cron 写入
**When** 用户访问 `/dashboard`
**Then** 默认时间窗 24h；用户可切换 1h / 24h / 7d
**And** 同时渲染：渠道维度趋势图、错误码维度趋势图、Top-N 渠道（默认 N=10）、Top-N 错误码
**And** 首屏 ≤ 2s（NFR-2 + UX-DR8）

**Given** 用户在某趋势图节点点击下钻
**When** 触发下钻
**Then** 展示对应窗口内的具体错误样本（仅展示主站日志已有字段，ops-site 不二次脱敏，[ASSUMPTION]）
**And** 下钻样本表格走 `@tanstack/react-virtual` 虚拟滚动（NFR-2 + UX-DR8）

**Given** 图表渲染机制（架构 D4.5）
**When** 检查 bundle
**Then** 图表库（ECharts，由架构 Step 7 决策）走单独 chunk + 路由级 dynamic import lazy load

### Story 2.3: 错误趋势告警阈值规则

As a 运维成员，
I want 在前端定义错误趋势阈值规则（如"渠道 X 在 5min 内错误率 > 30%"）并接入告警通道，
So that 不依赖人盯大屏也能在错误率超阈值时被动接收（FR-9）。

**Acceptance Criteria:**

**Given** 用户在 `/dashboard/alert-rules` 创建一条阈值规则
**When** 提交保存
**Then** 写入 alert_rule 表（type=`error_trend`），写动作经 audit middleware → audit_log
**And** 抖动期默认 15 min 可配

**Given** 错误聚合 cron 完成本周期写入
**When** 立即触发该规则评估
**Then** 命中后通过 §0.7 alert.Send 发送告警，载荷含渠道名 + 错误码 + 采样错误样本 + 时间窗 + 规则 ID
**And** dedup_key=`error_trend:<rule_id>`，抖动期内重复命中只发一次（防告警风暴）

---

## Epic 3: 渠道余额监控

每小时轮询上游真实余额，三态阈值分类（充足/预警/不足），状态跳变即告警。

### Story 3.1: 余额轮询 cron 与 providerclient

As a ops-site 后端，
I want 一个每小时周期的余额轮询 cron + providerclient（按上游类型路由到不同的余额查询 endpoint），
So that 余额数据自动落库供前端展示（FR-10）。

**Acceptance Criteria:**

**Given** providerclient 已实现于 `internal/upstream/providerclient/`，按上游类型（OpenAI / Claude / Azure / 其它）路由
**When** 调用 `providerclient.QueryBalance(channel)`
**Then** 主流上游（OpenAI / Claude / Azure）返回真实余额（[ASSUMPTION]）
**And** 不支持余额查询的上游显式标注 source=`unsupported`（不重复尝试也不报错）

**Given** 一个 cron job 注册到 §0.5 调度框架，间隔默认每小时可配
**When** job 触发
**Then** 遍历所有 enabled 渠道，写入 balance_history（含 ts / channel_id / amount / currency / source）

**Given** 上游 5xx 或超时
**When** providerclient 调用失败
**Then** balance_history 记录 source=`error` + 错误信息；不阻塞下一渠道；不重试（避免对上游限流加压）

### Story 3.2: 余额状态分类 + balance_threshold 编辑

As a 运维成员，
I want 为每个渠道在前端配置三态余额阈值（充足 / 预警 / 不足）并按状态着色排序，
So that 大屏一眼看到红色渠道（FR-11）。

**Acceptance Criteria:**

**Given** 用户在 `/balance` 页面对某渠道设置阈值
**When** 提交保存
**Then** 写入 balance_threshold 表，写动作经 audit middleware → audit_log
**And** 状态评估**立即**按最新阈值计算（无需等下一轮 cron）

**Given** balance_history 最新一条数据
**When** 前端渲染余额列表
**Then** 按"不足 → 预警 → 充足"排序优先级展示，颜色按 §0.8 设计 token 中的 7 色 badge 规则
**And** 状态来源（balance_history.ts 时间戳）与原值同时呈现（避免误判）

### Story 3.3: 余额预警告警（跳变即时 + 长期停留重提醒）

As a 运维成员，
I want 余额状态从"充足/预警"跳到"不足"或长时间停留在"不足"时被告警通道通知，
So that 闭环到充值或停用决策（FR-12 + UJ-3）。

**Acceptance Criteria:**

**Given** 同一渠道连续两次 balance_history 跨过阈值
**When** 状态从"充足/预警"跳到"不足"
**Then** 即时通过 §0.7 alert.Send 发告警，载荷含渠道名 + 当前余额 + 阈值
**And** dedup_key=`balance:<channel_id>:<status>`，去抖窗内只发一次

**Given** 某渠道状态长时间停留在"不足"
**When** 时间累积达到可配频率（默认 6 小时）
**Then** 重提醒一次，写 alert_history

---

## Epic 4: 令牌跨用户稽核

跨用户全表查询主站令牌，写动作走主站 admin API + 留审计；客服反馈"某用户额度异常"时定位问题。

### Story 4.1: 令牌跨用户查询页

**Status:** completed
**Commits:** fc77657b5..424edb920 (service ListTokens / SQL templates / GET handler+wire / 前端 hooks+FilterBar+TokenTable+TokenPage)

As a 运维成员，
I want 在 `/token` 页面按用户 / 状态 / 额度区间 / 创建时间窗过滤主站全部令牌，
So that 跨用户视角排查异常额度（FR-15 + UJ-4）。

**Acceptance Criteria:**

**Given** 用户在 `/token` 页面输入过滤条件
**When** 提交查询
**Then** 通过 sqlexecclient 走 SqlExecAPI 只读模式查询（**不**直接 SELECT 主站 PG）
**And** 分页返回，单页 ≤ 200 条；总条数大时优雅降级（前端给出"结果过多请缩小范围"提示）

**Given** 含敏感字段（如 token 全文）
**When** 渲染列表
**Then** 遵循主站 admin 已有的脱敏策略，ops-site **不增加**可见性（NFR-S）

**Given** 表格走 `@tanstack/react-virtual`
**When** 单页 200 条数据渲染
**Then** 滚动流畅，首屏 ≤ 2s

### Story 4.2: 令牌稽核动作（禁用 / 改额度 + 审计）

**Status:** completed
**Commits:** 050ad76bc..02f6aba23 (admin client snapshot+update / service 层写动作+快照 / handler disable/enable/update-quota / 前端 TokenActionsForm+TokenDrawer+wire)

As a 运维成员，
I want 在令牌列表对某令牌做禁用 / 改额度等写动作 + 留审计，
So that 写动作走主站 admin API、ops-site 不直接写主站表（FR-16）。

**Acceptance Criteria:**

**Given** 用户对某令牌点击"禁用"或"改额度"
**When** 提交
**Then** ops-site 调主站 admin API 完成写动作；audit_log 的 before/after 由 ops-site 在调用前后查询拼接（不依赖主站返回）

**Given** ops-site 代码仓库
**When** 检查写主站表的代码路径
**Then** 不存在任何对 tokens 表的 UPDATE / INSERT / DELETE（C2 + FR-16 强约束）

**Given** admin API 调用失败
**When** 失败原因为 5xx 或超时
**Then** 指数退避重试最多 3 次；最终失败写 audit_log + 触发告警（dedup_key=`token:<id>:write-failed`）

### Story 4.3: 令牌稽核 hardening（review follow-up）

**Status:** pending
**Source:** Epic 4 代码审查（5 specialist + adversarial pass）发现的剩余问题

As a 运维成员/平台开发者，
I want Story 4.1/4.2 的剩余 hardening 项落地，
So that 多实例部署、API 一致性、可维护性达到生产标准。

**已修复（在 Story 4.1/4.2 范围内补丁，commits 54b5eb5..4ab20a3）：**

- C1: `UpdateQuotaRequest.Quota` 改 `*int`，允许合法 quota=0
- C2: `ErrTokenNotFound` 哨兵 + handler `errors.Is` 区分 404/502
- C3: `writeWithAudit` success/failure 用 `context.WithoutCancel`，防孤儿 audit pending 行
- C4: per-tokenID 进程内 `sync.Map` 串行化锁（**单实例 best-effort**）
- C5: `EnableToken` 拒绝 status ∈ {3 expired, 4 exhausted}，防 enable→expire 噪音
- C6: 主站索引验证清单 + GIN trigram 文档化
- C7-C13: handler/service/adminclient +13 测试用例（铁律 #4 关键保证有回归保护）

**Story 4.3 范围（剩余 follow-up）：**

#### P1 - 多实例并发安全（C4 完整解）

**Given** ops-site 多实例部署
**When** 不同实例并发调用同一 tokenID 的写动作
**Then** in-process mutex 失效，需主站层乐观锁（version/etag 列）保证 audit before 快照真实

**Acceptance:**
- 主站 tokens 表加 `version BIGINT NOT NULL DEFAULT 0` 列（DBA 协调）
- snapshot 时取 version；admin PUT 带 `If-Match: <version>`；主站 mismatch 返回 409
- ops-site service 层捕获 409 → 重试一次（重新 snapshot）；二次 mismatch 返回错误
- 测试：双实例同时改同一 tokenID，断言 audit_log 有清晰的 v1→v2 链

#### P2 - API 响应一致性（API contract findings）

**Given** ops-site 各 handler 包
**When** 返回 List/Write 响应
**Then** 全部对齐统一格式：
- List: `{success, data: {items: [], total, page, page_size}}`（与 alert_rule 对齐）
- Write: `{success, data: {token_id, status, quota}}`（前端无需再 GET 拿新状态）
- 错误：`{success: false, code: stable_code, message: i18n_key}`，不泄露内部包路径

**Acceptance:**
- token / channel / alert_rule / degradation_rule 4 个 handler 包响应格式一致
- 前端 `TokenActionsForm` 改用响应中的 `data.status` 直接更新 UI，去掉手动 invalidate

#### P3 - 重复代码抽象（Maintainability findings）

**Given** Disable/Enable/UpdateQuota 三方法在 handler/service/adminclient 三层各重复一次
**When** 引入新的写动作（如 SetExpiry）
**Then** 应能复用同一模板函数，新增一个写动作只需 ~20 行

**Acceptance:**
- adminclient 抽 `tokenWriteAction[T any](ctx, id, body T, action, path, before, after, contextJSON)`
- service 抽 `(s *Service) writeAction(ctx, tokenID, action, adminCall)`
- handler 抽 `writeActionHandler(c *gin.Context, action string, fn func(ctx, id) error)`

#### P4 - 数据健壮性（Red team findings）

**Given** sqlexec 返回的 row 含 NaN/Inf 浮点列
**When** snapshotToken 调用 json.Marshal
**Then** 不应整个写动作被静默阻断为 502，而是把 NaN/Inf 转 null 或 string

**Acceptance:**
- `audit.go snapshotToken` 加 NaN/Inf 防御（用 `math.IsNaN/IsInf` 检测）
- 测试：传入 NaN 列的 fake row，断言 snapshot 成功且 admin 被调用

#### P5 - 跨前后端 token status 常量

**Given** Token status 1/2/3/4 在 adminclient.token.go / service.go / TokenTable.tsx / TokenFilterBar.tsx 共 4 处硬编码
**When** 引入新状态（如 5=Quarantined）
**Then** 应一处修改、全栈生效

**Acceptance:**
- ops-site/internal/constant 加 TokenStatus 枚举
- web 通过 OpenAPI 类型生成或共享 .ts 常量文件复用
- 前端 grep `status === [1-4]` 应仅命中常量定义处

#### P6 - 前端测试设施

**Given** ops-site/web 有 5 个 Token 组件 + 3 个 API hook，0 测试覆盖
**When** 引入回归（误改 confirm 文案、TanStack Query key 变化）
**Then** 应有 vitest + msw 至少覆盖 TokenActionsForm 的二次确认流程 + invalidate 路径

**Acceptance:**
- ops-site/web 引入 vitest + msw
- TokenActionsForm 至少 3 用例：禁用确认 / 改额度二次确认 / 错误 toast
- CI 跑前端测试

---

## Epic 5: 模型测试

手动触发的单次 channel × model 测试工具，排障期间快速验证。

### Story 5.1: 单次模型测试触发与结果展示

As a 运维成员，
I want 在 `/modeltest` 页面给定 channel + model + prompt 触发一次真实调用并立即看到 HTTP 状态 / 延迟 / 错误 / 采样响应片段，
So that 排障期间快速判断 channel × model 是否真的可用（FR-19 + UJ-5）。

**Acceptance Criteria:**

**Given** 用户在 `/modeltest` 输入 channel + model + prompt
**When** 点击"立即测试"
**Then** ops-site 通过 providerclient 发起一次真实调用，timeout 默认 30s 可配
**And** 结果立即返回前端：HTTP 状态、延迟（ms）、错误信息（如有）、采样响应片段
**And** 同步写入 probe_history，source=`manual`，与周期探活共表（FR-19）

**Given** 单次测试结果为失败
**When** 写库
**Then** 仅记录到 probe_history，**不**触发自动禁用（即使返回失败也只是记录，FR-19 强约束）

**Given** 并发测试请求
**When** 多个用户同时触发
**Then** 模型测试并发上限独立配置（与周期探活独立），不影响周期探活节奏（FR-19）

---

## Epic 6: 配套系统门户

团队所有配套子系统（号池 / 工具 / 其它 region 部署）入口收口到 ops-site 首页。

### Story 6.1: Portal 卡片浏览页（region-tabs 形态）

As a 团队成员，
I want 在 ops-site 首页（`/portal`）看到所有 enabled 的 portal_link，按 category 分组（顶部 TAB 切换）+ 按 display_order 排序的卡片，点击新标签页打开，
So that 团队所有配套子系统入口收口到一个门面，无需翻钉钉历史链接（FR-1 + UJ-6 + UX-DR6）。

**Acceptance Criteria:**

**Given** portal_link 表已有若干条记录
**When** 用户访问 `/portal`
**Then** 顶部 TAB = `portal_link.category`（去重 + 按字典序）；当前 TAB 下卡片 = 同 category 的 enabled link 按 display_order 排序
**And** 首页加载 ≤ 1s（V1 ≤ 50 卡片，NFR-2）
**And** 隐藏（enabled=false）的 link 不出现在前端

**Given** 用户点击某卡片
**When** 触发跳转
**Then** 默认在新标签页打开（避开 X-Frame-Options 限制，UX-DR6）；不使用 iframe

### Story 6.2: Portal 卡片管理（CRUD + 校验 + 审计）

As a 运维成员，
I want 在 `/portal/admin` 新增 / 编辑 / 禁用 portal_link 卡片，
So that 配套系统的门户可被持续维护（FR-2）。

**Acceptance Criteria:**

**Given** 用户提交新增 portal_link
**When** 校验输入
**Then** name 必填；url 校验为合法 http(s) URL；非法输入拒绝并给出可读错误
**And** 写动作经 audit middleware → audit_log（before=null / after=新记录 JSON）

**Given** 用户编辑或禁用某 portal_link
**When** 提交
**Then** 写动作经 audit middleware → audit_log（before=旧记录 / after=新记录 JSON）
**And** 禁用后立即不在 §6.1 浏览页可见（无需重启进程）

**Given** secret 字段（若 portal_link 含访问密钥）
**When** 检查表结构
**Then** secret 不进 portal_link.url 等业务字段明文（NFR-S 强约束）；如需密钥跳转走 secret store 引用

---

## Epic 7: 数据治理与自我闭环

90 天滚动 + 月初归档 + R5 月度自检 cron，让 ops-site 自我闭环可被信任。

### Story 7.1: 90 天滚动归档 cron

As a ops-site 自身，
I want 一个月初触发的归档 cron 把 90 天前的历史类数据滚动到 `ops-site-archive-YYYYMM.db` 并从主库清理，
So that 自有库不会无限膨胀，归档可被审计回查（C5 + PRD §6.1）。

**Acceptance Criteria:**

**Given** 一个 cron job 注册到 §0.5 调度框架，schedule=`0 0 1 * *`（每月 1 日 00:00）
**When** job 触发
**Then** 把 5 张历史类表（probe_history / error_aggregation / balance_history / alert_history / cron_run_history）中 90 天前的数据导出到 `ops-site-archive-YYYYMM.db`（独立 SQLite 文件），导出成功后从主库删除

**Given** audit_log 与 secret_store 表
**When** 归档 job 触发
**Then** **不**滚动、**不**归档（永久保留，C5 强约束）

**Given** 归档文件
**When** 检查
**Then** 文件名严格匹配 `ops-site-archive-YYYYMM.db` 格式；归档库不参与运行时查询（仅供事后审计）

### Story 7.2: R5 月度自检 cron + 兜底邮件

As a chb，
I want 一个月初触发的 R5 月度自检 cron 验证 4 项关键路径（PG 连通 / admin API 连通 / 告警通道连通 / 归档完整性），任意失败走兜底邮件，
So that ops-site 自身的健康可被周期性回声验证（PRD §11.3 + Counter-metric SM-5）。

**Acceptance Criteria:**

**Given** 一个 cron job 注册到 §0.5 调度框架，schedule=`0 1 1 * *`（每月 1 日 01:00，避开归档 job）
**When** job 触发
**Then** 依次执行 4 项验证：(1) sqlexecclient 调主站 PG 测试 query (2) adminclient 调主站 admin API 健康 endpoint (3) §0.7 告警通道分发器对每个 enabled channel 发一条测试消息 (4) 检查上月归档文件 `ops-site-archive-YYYYMM.db` 存在且非空

**Given** 任一项验证失败
**When** 失败发生
**Then** 直接走**兜底邮件**（独立 SMTP 配置，不参与 dedup，绕过通用 alert_rule.channels），载荷含失败项 + 错误信息 + 时间戳

**Given** 全部 4 项通过
**When** 验证完成
**Then** 写 cron_run_history 状态=success；不发告警；不写 alert_history
**And** 兜底邮件月度自测可达率 100%（SM-5 验证依据）
