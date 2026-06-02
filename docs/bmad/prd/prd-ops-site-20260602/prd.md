---
title: "PRD: ops-site —— new-api 运维管理子站"
status: draft
created: 2026-06-02
updated: 2026-06-02
project_name: ops-site
host_repo: lingmiao-cc/extends/new-api
upstream:
  brief: docs/bmad/briefs/brief-ops-site-20260602/brief.md
  brief_addendum: docs/bmad/briefs/brief-ops-site-20260602/addendum.md
  design_doc: docs/gstack/office-time-design-20260527-092246.md
intent: create
mode: fast-path
language: zh-CN
---

# PRD: ops-site —— new-api 运维管理子站
*Working title — confirm.*

## 0. Document Purpose

本 PRD 面向 ops-site 项目相关的 PM（chb）、内部团队（3-4 人，全员管理员）、下游 architecture / epics / stories / 实施工作流。它接力自 [`brief.md`](../../briefs/brief-ops-site-20260602/brief.md)（产品视角）与已 APPROVED 的 [`design-doc`](../../../gstack/office-time-design-20260527-092246.md)（工程评审版），并对二者进行 PRD 讨论形态收敛——只描述能力（capabilities），不再展开 W0-W7 排期、目录结构、具体 SQL DDL（这些属 architecture/spec 层）。

文档结构：Glossary 锚定术语 → Features 分组（FR 全局编号、引用 UJ） → 跨切 NFR / 运维 SLA / Audit / Risk → MVP Scope 与硬交付标准 → Success Metrics（含反向指标）。Assumption 行内 `[ASSUMPTION]` 标记 + §12 Assumptions Index 索引。

**FR 编号约定**：FR-1~FR-19 为 §4.1~§4.6 的页面 FR；FR-20~FR-22 为 §4.7 共享基础设施 FR（与页面 FR 在视觉上分区）。中间编号 gap（13/14/17/18）是有意保留的命名空间分区，不影响下游稳定引用——FR 号是稳定 ID，gap 不补。

## 1. Vision

ops-site 是 new-api 的**运维管理子站**：以"按发版节奏分离两类负载"为底层边界，主站继续做事务面与高可用 relay，ops-site 承接所有周期性、分析性、跨租户视角的运维负载——错误聚合、上游探活、余额监控、令牌稽核、配套系统门户、模型可用性测试。

它对团队产生的可见价值：

- 把 100+ 渠道每分钟探活从主站搬出来，让团队**真正信任并启用**自动化探活
- 把"人肉登服务器、翻日志、群里问"的判断链路系统化为"大屏读、按钮点、审计留痕"
- 让主站发版节奏彻底解耦于运维迭代节奏——主站不再为运维需求让步

它**不是**主站功能的扩展或更漂亮的 dashboard。它是一道发版节奏的边界。

## 2. Target User

### 2.1 Jobs To Be Done

- 在不登服务器、不写 SQL 的前提下，看清"哪个渠道在退化、为什么退化、退化多久了"
- 在主站不为运维让步的前提下，让上游探活自动化、可调整、可信任
- 在跨用户视角上稽核令牌（哪些异常额度、哪些静默失效、哪些待清理）
- 把团队所有配套系统（号池、其他工具、不同 region 部署）的入口收口到一个门面
- 在不引入 RBAC 的前提下，让"谁在什么时候做了什么"可被回查

### 2.2 Non-Users (V1)

- 主站终端 API 用户（ops-site 不暴露给业务用户）
- 多角色 / 分权的运维场景（V1 不做 RBAC）
- 公网未授信访问者（V1 默认内网/VPC 内部署）

### 2.3 Key User Journeys

V1 单一操作员角色，UJ 用 Lighter 形态：每条一句话。

- **UJ-1. 早晨判断渠道健康。** 团队成员，到岗第一件事，打开 ops-site 报错大屏（默认首页旁路），按渠道 × 错误码 × 24h 趋势看完 → 判断哪条线需要介入，无需登服务器。realizes FR-7 / FR-8。
- **UJ-2. 自动禁用退化渠道。** ops-site 后台 cron，每 1 分钟探活全部启用渠道 → 触发失败趋势规则 → 调主站 admin API 自动禁用 + 写审计 → 同步告警到首发通道。realizes FR-3 / FR-4 / FR-5 / FR-21。
- **UJ-3. 余额预警闭环。** ops-site 周期轮询上游余额 → 状态分类（充足/预警/不足） → 阈值触发告警。运维成员在大屏上一眼看到红色 → 决定充值或停用 → 操作走主站 admin（或上游充值流程） → 留审计。realizes FR-11 / FR-12 / FR-21。
- **UJ-4. 令牌跨用户稽核。** 客服收到反馈"某用户额度异常" → ops-site 令牌页跨用户全表查询 → 按用户/状态/额度过滤 → 确认问题后写动作走主站 admin API → ops-site 留审计。realizes FR-15 / FR-16 / FR-21。
- **UJ-5. 单次模型可用性快速验证。** 排障期间，运维需要确认某个 channel × model 组合是否真的可用，从 ops-site 模型测试页一键发起单次测试 → 看返回码与延迟 → 判断需不需要继续深查。realizes FR-19。
- **UJ-6. 子系统门面跳转。** 团队成员需要进号池或某 region 的辅助工具，从 ops-site 首页门户点击对应链接，在 ops-site 内 iframe 打开。无需在钉钉群翻历史链接。realizes FR-1。

## 3. Glossary

下游 architecture/stories 必须使用以下术语原词，不得引入同义词。

- **主站（main / new-api）** — 既有 new-api 进程，承担用户/渠道/令牌 CRUD、HTTP relay、计费扣费。本 PRD 中"主站零改动"特指主站 Go 源码、API、schema 都不被本项目修改。
- **ops-site** — 本产品本身。new-api 的运维管理子站，独立进程、独立部署、独立迭代节奏。
- **渠道（channel）** — 主站中已有的实体，对应一条上游 AI provider 配置。多对一映射到上游账号。
- **上游（upstream）** — 渠道指向的真实 AI provider（OpenAI / Claude / Gemini / 各 Azure 部署 / 各 AWS 区域 等）。
- **探活（probe / probing）** — 周期性向上游发出最小代价请求，判断渠道是否存活的动作。V1 默认每 1 分钟一次（沿用主站现行频率）。
- **失败趋势规则（degradation rule）** — 基于探活历史的判定条件（如"连续 N 次失败" / "5 分钟内 ≥M 次失败"），用于决定是否自动禁用渠道。
- **告警通道（alert channel）** — ops-site 把告警送出去的目的地：钉钉 / 邮件 / webhook。**兜底邮件**特指 R5 月度自检失败时单独使用的强制邮件配置。
- **配套系统（portal link）** — 团队使用的非主站子系统：号池、其他 region 部署、辅助运营/开发工具。
- **审计日志（audit log）** — ops-site 自有数据库中的操作流水。任何对主站的写动作（直接或间接）必须留审计。
- **主站 admin API** — 主站现有管理端 API，写动作（禁用渠道、改令牌等）走它。
- **PR #29 / SqlExecAPI** — 主站已落地的只读 SQL 执行接口，是 ops-site 直连主站数据视角的现成资产。
- **W0 PoC** — V1 启动期的 1 周小步验证，覆盖共享基础设施 + 最高风险点（PG schema 漂移 + admin API 集成）。
- **V1 hard-done** — 唯一硬交付标准（见 §6 与 §7）：渠道探活接管 + chb 关闭主站探活开关 + 1 周无生产事故。

## 4. Features

V1 6 个页面 + 1 个共享基础设施"页面外"能力（cron / 告警 / 审计 / PG client / admin client）。共 22 条 FR。

### 4.1 配套系统门户（Portal）

**Description.** ops-site 首页，承担"运维门面"角色。展示团队所有配套系统的入口卡片，可按 region / category 分组，点击在 ops-site 内 iframe 打开（避免出站后丢失上下文）。配置可在 ops-site 后台编辑、立即生效。realizes UJ-6。

**Functional Requirements:**

#### FR-1: Portal 卡片浏览
管理员可在首页看到所有 enabled 的 portal_link，按 category 分组、按 display_order 排序。

**Consequences (testable):**
- 首页加载在 1s 内完成（V1 卡片数量 ≤ 50 假设下）
- 隐藏（enabled=false）的 link 不出现在前端

#### FR-2: Portal 卡片管理
管理员可新增/编辑/禁用 portal_link，写动作触发审计。

**Consequences (testable):**
- 任何 portal_link 写操作生成 audit_log 记录（actor、动作、before/after JSON）
- 输入校验：name 必填，url 校验为合法 http(s) URL；非法输入拒绝

### 4.2 渠道管理（探活接管）

**V1 的核心。** ops-site 接管原本由主站每分钟运行的渠道探活逻辑，并提供更灵活的判定与告警。本特性达成**就是 V1 hard-done 的全部判据**。

**Description.** ops-site 后台 cron 周期性探活全部 enabled 渠道，记录历史，按可配置的 degradation rule 判定退化，调主站 admin API 自动禁用，并发出告警。前端提供：渠道列表（系统侧 vs 上游侧元数据比对呈现）、探活历史、规则编辑、手动触发探活、自动禁用动作的撤销/恢复（走 admin API）。realizes UJ-2。

**Functional Requirements:**

#### FR-3: 周期探活 cron
ops-site 按可配置间隔（默认 1 分钟）对全部 enabled 渠道发起最小代价探活，结果写入 probe_history。

**Consequences (testable):**
- 100+ 渠道在 1 分钟周期内全部完成探测（并发上限可配，默认满足该规模）
- 每次探测记录：渠道 ID、上游 endpoint、HTTP 状态、错误信息（截断到固定长度）、耗时、ts
- 探活动作本身**不调用主站任何写接口**

#### FR-4: 失败趋势规则判定
管理员可定义/编辑 degradation rule（默认提供至少两条 starter rule：连续 N 次失败、5 分钟窗口 ≥M 次失败）。

**Consequences (testable):**
- 规则评估在每次探活后立即触发
- 评估结果（命中规则 ID、判定动作）写 audit_log
- 规则禁用后立即停止评估，不需要重启进程

#### FR-5: 自动禁用渠道
当 degradation rule 命中"应禁用"动作时，ops-site 调主站 admin API 把渠道置为 disabled。

**Consequences (testable):**
- 禁用动作走主站 admin API（不直接 UPDATE 主站 PG）—— ops-site 中无任何主站表的 UPDATE/INSERT 路径
- 禁用动作生成 audit_log（actor=`ops-site:auto`、规则 ID、命中明细）
- admin API 失败时进入重试（指数退避，最多 3 次），最终失败写 audit_log + 触发告警

#### FR-6: 系统侧 vs 上游侧元数据比对
渠道详情页同时呈现：主站记录的渠道配置（系统侧）与最近一次成功探活拿到的上游元数据（上游侧），并标记差异。

**Consequences (testable):**
- 差异字段以视觉标记区分（V1 至少覆盖：模型列表、可用 region、限流配置三类，[ASSUMPTION] 上游能在探活响应中暴露这三类元数据）
- 上游侧无法获取的字段显示为"unavailable"，不报错

#### FR-21（cross-ref）: 渠道操作审计统一走 §4.7 FR-21（全局审计日志）
4.2 全部 FR（FR-3~FR-6）的所有状态变更动作（探活记录、规则命中、自动禁用、手动触发）必须接入 §4.7 FR-21 的全局审计日志，以下条款是 §4.7 FR-21 在本特性的具体落地约束。

**Consequences (testable):**
- 任何"渠道从 enabled 变 disabled"路径必有对应 audit_log，且能反向查到触发原因（命中规则 ID + 探活历史窗口）
- 审计页面可按渠道 ID / 时间窗 / actor 三维过滤

### 4.3 报错大屏

**Description.** ops-site 周期性聚合主站日志，按"渠道 × 错误码 × 时间窗"分桶呈现，提供趋势图与告警接入。聚合数据存 ops-site 自有库，前端读自身库（不阻塞主站）。realizes UJ-1。

**Functional Requirements:**

#### FR-7: 错误聚合 cron
ops-site 按可配置间隔（默认 5 分钟）从主站 PG（通过 SqlExecAPI 只读模式）拉取最近增量错误日志，按渠道 × 错误码 × 时间窗聚合后写入自身库。

**Consequences (testable):**
- 单次聚合作业不超时阈值（[ASSUMPTION] 5 min 周期下 95P ≤ 30s）
- 聚合作业失败不影响主站；ops-site 端记录失败 + 触发告警
- 不向主站写任何数据

#### FR-8: 报错大屏视图
管理员可查看：当前 24h 错误趋势（按渠道 / 错误码维度切换）、Top-N 渠道、Top-N 错误码，并下钻到具体错误样本。

**Consequences (testable):**
- 默认时间窗 24h；用户可切换 1h / 24h / 7d
- 下钻样本仅展示**主站日志已有字段**，ops-site 不二次脱敏（[ASSUMPTION] 主站日志已合规）

#### FR-9: 错误趋势告警
管理员可定义阈值规则（如"渠道 X 在 5min 内错误率 > 30%"），命中后通过告警通道发送。

**Consequences (testable):**
- 告警载荷包含渠道名、错误码、采样错误样本、时间窗、规则 ID
- 同一规则在抖动期内（默认 15 min）只发一次（防告警风暴）

### 4.4 渠道余额监控

**Description.** ops-site 周期轮询上游真实余额，按阈值分类为"充足/预警/不足"，提供大屏与告警接入。realizes UJ-3。

**Functional Requirements:**

#### FR-10: 余额轮询 cron
ops-site 按可配置间隔（默认每小时）轮询所有支持余额查询的上游，写入 balance_history。

**Consequences (testable):**
- 不支持余额查询的上游显式标注为 "unsupported"（不重复尝试也不报错）
- [ASSUMPTION] 主流上游（OpenAI / Claude / Azure）均提供余额查询；其余按需逐步补

#### FR-11: 余额状态分类
管理员可为每个渠道定义余额阈值（充足 / 预警 / 不足），余额状态在前端按颜色与排序优先级呈现。

**Consequences (testable):**
- 阈值变更后立即按最新阈值评估（无需等下一轮 cron）
- 状态来源（cron 时间戳）与原值同时呈现（避免误判）

#### FR-12: 余额预警告警
状态从"充足/预警"跳到"不足"或长时间停留在"不足"时通过告警通道发出。

**Consequences (testable):**
- 状态跳变即时发；长时间停留按可配频率（默认每 6 小时）重提醒一次
- 告警去抖：同一渠道 + 同一状态在去抖窗内只发一次

### 4.5 令牌管理（提权稽核）

**Description.** 跨用户全表查询主站令牌，做读视角的稽核与排查。所有写动作走主站 admin API。realizes UJ-4。

**Functional Requirements:**

#### FR-15: 令牌跨用户查询
管理员可按用户 / 状态 / 额度区间 / 创建时间窗过滤主站全部令牌。

**Consequences (testable):**
- 数据来源走 SqlExecAPI 只读模式（详见 §11.2 集成约束），不直接 SELECT 主站 PG
- 查询结果分页，单页 ≤ 200 条；总条数大时优雅降级
- 含敏感字段（如 token 全文）的展示遵循主站 admin 已有的脱敏策略，ops-site 不增加可见性

#### FR-16: 令牌稽核动作
当管理员决定对某令牌做禁用 / 改额度等写动作时，ops-site 跳转或代理调用主站 admin API。

**Consequences (testable):**
- ops-site 自身代码路径**不存在**对主站令牌表的 UPDATE/DELETE
- 写动作生成 audit_log（before/after 由 ops-site 在调用前后查询拼接，不依赖主站返回）

### 4.6 模型测试

**Description.** 手动触发的单次模型可用性测试工具。给定 channel + model + prompt，触发一次真实调用，返回 HTTP 状态、延迟、错误（如有）、采样响应片段。realizes UJ-5。

**Functional Requirements:**

#### FR-19: 单次模型测试
管理员可手动触发一次 channel × model 测试，结果立即返回并写 probe_history（与探活共表，区分 source 字段为 manual）。

**Consequences (testable):**
- 单次测试 timeout 上限可配（默认 30s）
- 不影响周期探活节奏；并发上限独立配置
- 不会自动写主站任何状态（即使返回失败也只是记录，不触发自动禁用）

### 4.7 共享基础设施（页面外能力）

**Description.** 6 页背后共享一套底座：cron 调度、告警通道、审计日志、PG 直连 client、主站 admin API client。底座本身不是页面，但在 PRD 中以 FR 形式锁住其能力契约。

**Functional Requirements:**

#### FR-20: cron 调度框架
ops-site 提供统一的 cron 注册与执行视图，所有周期作业（探活、聚合、余额轮询、月度自检、归档）走同一框架。

**Consequences (testable):**
- 每次执行写 cron_run_history（job ID、开始时间、结束时间、状态、错误信息）
- 前端可看到所有 job 的最近 N 次运行状态
- job 失败 ≥ 阈值次连续后触发告警

#### FR-21: 全局审计日志
任何"被审计的动作"都通过统一 audit API 落 audit_log。

**Consequences (testable):**
- audit_log 字段：ts、actor（user / `ops-site:auto`）、object_type、object_id、action、before_json、after_json、context（规则 ID / cron job ID / 调用栈摘要）
- 前端审计页可按 actor / object_type / 时间窗过滤
- audit API 不可绕过：所有对主站的写调用以及 ops-site 自有配置变更都必须经过它（见 §11.1 强约束）

#### FR-22: 告警通道
ops-site 支持钉钉 / 邮件 / webhook 三种告警通道，外加**兜底邮件**强制配置；alert_rule 支持 channels 列表。

**Consequences (testable):**
- 业务首发任选其一（优先钉钉，待 chb 决策见 §8 OQ-2），其余两个 V1 内可补
- 兜底邮件**单独**用于 R5 月度自检失败：该 job 失败时直接走兜底邮件，绕过告警通道选择
- 单次告警发送失败：alert_history 记录失败原因；不重试以避免风暴

## 5. Non-Goals (Explicit)

- **不修改主站任何 Go 源码、API、schema**——这是 ops-site 不会污染主站节奏的物理边界。任何"主站需要配合改 X"的提议直接拒掉
- **不引入 RBAC**：V1 全员管理员权限拉平，靠审计兜底
- **不暴露公网**：V1 默认内网/VPC；公网形态延后
- **不引入 Go 之外的后端语言**
- **不做业务用户面向的功能**（用户 portal / 计费可视化）—— ops-site 是运维站，不是用户站
- **不重做 / 不绕开 PR #29 SqlExecAPI**——它是已落地资产
- **不直接写主站 PG**——任何主站状态变更都走主站 admin API
- **不接收冷读评审"V1 仅做 #2 + #3"的范围裁剪建议**（已评估，保留 6 页范围；详见 brief addendum 与 brief decision-log）

## 6. MVP Scope

### 6.1 In Scope

- 上述 §4.1-§4.7 全部 FR（FR-1 至 FR-22）
- W0 PoC：1 周内验证共享基础设施可达性 + 主站 admin API 集成 + PG schema 一致性检测
- ops-site 自有 SQLite 库：审计、配置、cron 历史、探活历史、余额历史、告警规则、告警历史、portal 配置（schema baseline 见 [design doc Appendix A](../../../gstack/office-time-design-20260527-092246.md)）
- 数据保留：90 天滚动 + 月初归档到 `ops-site-archive-YYYYMM.db`
- 部署形态：内网/VPC 内访问；前端栈对齐主站 web/default（React 19 + Base UI），但**不**直接 import 主站前端组件
- R5 月度自检 cron：自检关键路径（PG 连通、admin API 连通、告警通道连通、归档作业完整性）

### 6.2 Out of Scope for MVP

- RBAC / 角色分级 — 由审计兜底
- 公网部署形态 — V1 内网即可
- 前端组件直接复用主站 — 避免反向耦合
- 双 module / 双仓 — V1 选 M1 共仓共 module；如 R-Major-1 实际触发到不可忍受再切 M2 [NOTE FOR PM]
- 业务用户面向功能 — 不在 ops-site 范围
- ops-site 自有库切到 PG — V1 SQLite 足以；V2 视体量再议 [NOTE FOR PM]
- 告警通道 V1 三种全部首发 — 业务首发任一即可，兜底邮件强制 [NOTE FOR PM]
- 报错大屏深度下钻（按 trace ID / requestID 链路） — V2

### 6.3 V1 Hard-Done 标准（唯一硬标准）

> **必须达成，否则视为整体未达标**：
>
> 1. FR-3 / FR-4 / FR-5 / FR-21 上线
> 2. chb 手动关闭主站探活 system option
> 3. 关闭后运行 1 周**无生产事故**

任何"6 页都做了但 hard-done 没达成"的状态都不视为 V1 done。

### 6.4 V1 Soft-Done（达成最好，达不到不阻塞）

- 其余 FR（除 4.2 之外的全部）功能可用
- 6 页全部接入审计日志
- R5 月度自检 cron 跑完，关键路径无 unplanned drift
- 告警通道首发版上线

## 7. Success Metrics

**Primary**

- **SM-1**：V1 hard-done 三条标准 100% 达成（FR-3/4/5/21 上线 + chb 关探活开关 + 1 周无生产事故）。是/否，硬关。Validates §4.2 全部 FR + FR-21。
- **SM-2**：W3 末（V1 上线后第 3 周）至少 **N=3 次**团队成员主动用 ops-site 替代某个 SSH/查日志/钉钉群提问的真实动作，并在审计中可被识别。Validates UJ-1 / UJ-2 / UJ-3 / UJ-4 全链路真实使用。

**Secondary**

- **SM-3**：cron 调度框架稳定性 — V1 上线第 1 个月内任意 cron job 单日失败 ≥ 阈值次连续告警的次数 ≤ 2。Validates FR-20。
- **SM-4**：审计日志完整性 — 抽样 30 条主站状态变更，反向能查到对应 audit_log 的覆盖率 100%。Validates FR-21（强约束验证）。
- **SM-5**：告警通道可达 — 兜底邮件月度自测可达率 100%；业务首发通道可达率 ≥ 99%。Validates FR-22。

**Counter-metrics（do not optimize）**

- **SM-C1**：探活频率不**进一步**提高（V1 默认 1 min，与主站现行一致）。如果团队感觉 1 min 不够要冲到 30s，必须先讨论"为什么"，因为更高频率会反向放大上游限流压力。Counterbalances FR-3。
- **SM-C2**：自动禁用规则不**进一步**激进（不允许默认值 = "1 次失败即禁用"）。Counterbalances FR-4 / FR-5——避免误杀正常的瞬时抖动。
- **SM-C3**：ops-site 不被反向用作"业务面"工具（不引入用户侧功能）。Counterbalances "Vision 2-3 年期模式扩展"——避免 ops-site 自己变成第二个主站。

## 8. Open Questions

- **OQ-1**（PRD 阶段需澄清）：ops-site 自有库归档落盘位置 —— 本机 SQLite 文件 vs 对象存储（OSS/S3）。本机简单但不防主机丢失。**默认假设本机 + 月度备份到对象存储（按需）**，待 chb 确认。
- **OQ-2**（PRD 阶段需澄清）：告警通道 V1 首发哪一个 —— 钉钉 / 邮件 / webhook。**默认假设钉钉**（团队已有钉钉），待 chb 确认。
- **OQ-3**（架构阶段消化）：W0 PoC 失败回退路径 —— PoC 跑不动是回 brief 还是回 office-hours 重新评估方案（M2 / 轻量主站 admin 增量）。
- **OQ-4**（架构阶段消化）：M1 共仓共 module 在多大程度上会污染主站 go.sum / CI 噪音；缓解策略具体形态。
- **OQ-5**（架构阶段消化）：审计日志的字段冻结时机 —— V1 还是 V2 之后才允许字段调整。
- **OQ-6**（运行期消化）：自动禁用后渠道恢复策略 —— 完全人工恢复 vs ops-site 周期性试探恢复。**V1 默认完全人工**（保守起见），V2 再议。

## 9. Why Now

[NOTE FOR PM] timing 不是 V1 范围决定因素，是 V1 优先级决定因素。

- 主站每分钟探活已经在生产中持续产生**性能与判定逻辑两类怀疑**——团队既不信任它也不能简单关掉它。这是当前最具体的动力
- 团队规模仍是 3-4 人。如果不在小团队期把"机器替代人肉"沉淀下来，未来人员增加时审计链路会更难补
- 主站的发版节奏要求只会持续收紧（用户量增 + 计费链路灵敏度提升）。运维需求与主站节奏的矛盾会越来越大

## 10. Cross-Cutting NFRs

- **NFR-1（Operational SLA — 不波及主站）**：ops-site 全部对主站的访问遵循下表：
  - 读：通过 SqlExecAPI 只读模式（PR #29），并发上限可配，默认不超过主站现有 admin 工具产生的总和
  - 写：通过主站 admin API；超时 5s，失败重试指数退避最多 3 次，仍失败写 audit_log + 触发告警
  - 主站任何 5xx / 超时不允许导致 ops-site cron 卡死（需要 timeout + 异步隔离）
- **NFR-2（性能预算）**：100+ 渠道在 1 分钟周期内全部探完；报错大屏 24h 视图首屏 ≤ 2s（自身库已聚合）；门户首页 ≤ 1s
- **NFR-3（可观测性）**：每条 cron job、每次主站调用、每次告警发送都写历史；前端有可视化运行状态视图
- **NFR-4（兼容性 — 主站 DB 矩阵跟随）**：ops-site 的主站 PG 访问通过现有 GORM 抽象。**主站换 MySQL，ops-site 自动跟随**，不要求 ops-site 重写
- **NFR-5（易回滚）**：ops-site 整体可下线（关进程） → 主站重启探活 system option → 业务连续。无任何"下不掉"的耦合
- **NFR-6（前端栈一致性）**：React 19 + Base UI + Tailwind，与主站 web/default 一致；但**不直接 import 主站前端组件**（避免反向耦合）

## 11. Constraints and Guardrails

### 11.1 Audit Trail / Decision Provenance（强约束）

- **任何"对主站状态产生写效果"的动作（无论 ops-site 自动还是用户触发）必须先写 audit_log，再调主站 admin API**
- ops-site 自有配置变更（degradation rule / alert_rule / portal_link / 阈值）也必须留审计
- audit_log **不可绕过**：代码层面任何对主站 admin API client 与配置写库的访问都要走经过 audit middleware 的 wrapper（见 architecture 阶段的具体落地）
- **"不可绕过"在 V1 也是 review-time 强制项**：CI 上加 lint 规则（grep 出未走 wrapper 的 admin client 直接调用即 fail），不允许"先做完再补"

### 11.2 Integration Constraints（与主站契约）

- **读路径**：主站 PG 直连只走 SqlExecAPI 只读模式 —— 不绕开。SqlExecAPI 双语义混淆风险（R-Low-6）通过 ops-site 端 wrapper 显式只暴露只读路径来规避
- **写路径**：所有对主站状态的写都走主站 admin API；ops-site 代码库内**不存在**直接 UPDATE/INSERT/DELETE 主站表的代码路径
- **schema 漂移检测**：ops-site 启动期对接 GORM 的 schema 定义做断言（见 architecture 阶段的实现），不通过则 fail-fast，不允许悄悄读出脏字段（R-Medium-4）

### 11.3 Operational Requirements

- **部署形态**：V1 内网/VPC 内；reverse proxy 前置（[ASSUMPTION] 已有内网 ingress 可复用）
- **配置存储**：admin token / 告警通道 secret 走 ops-site 自有 secret store（不进 portal_link / alert_rule 明文字段）
- **R5 月度自检 cron**：每月 1 号触发，验证 (1) PG 连通 (2) admin API 连通 (3) 告警通道连通 (4) 归档完整性；任意失败走兜底邮件

### 11.4 Risk and Mitigations

8 项风险登记参见 `addendum.md#risk-register`，PRD 层主控制项：

- **R-Major-1 / 共享 go.mod 生命周期耦合** → mitigation 在 architecture 阶段决定；PRD 仅约束"出现不可忍受耦合时切 M2 是合法逃逸"
- **R-Major-2 / V1 范围过载** → mitigation 是本 PRD §6.3 的 hard-done 标准 + §6.4 soft-done 分级 + W0 PoC 提前
- **R-Medium-3 / 告警通道单点** → mitigation 是兜底邮件强制
- **R-Medium-4 / PG schema 漂移** → mitigation 是 §11.2 的 schema 断言
- **R-Medium-5 / admin token 泄露** → mitigation 是 §11.3 secret store + audit
- **R-Low-6 / SqlExecAPI 双语义** → mitigation 是 §11.2 的只读 wrapper
- **R-Low-7 / 测试矩阵不全** → mitigation 是 W0 PoC 显式覆盖三库
- **R-Low-8 / W3 末未达硬标准的 stop-the-line** → mitigation 决策树：W3 末 hard-done 看不到希望 → 冻结非 4.2 特性开发 → 集中修探活 → W6 末仍未达 → 全盘回滚到主站探活，V1 视为不达标

## 12. Assumptions Index

PRD 各处的 `[ASSUMPTION]` 集中索引：

- §4.2 FR-6：上游能在探活响应中暴露至少"模型列表 / 可用 region / 限流配置"三类元数据 → 待 W0 PoC 验证
- §4.3 FR-7：5 min 错误聚合周期下 95P ≤ 30s → 待 W0 PoC 量级验证（日志条数）
- §4.3 FR-8：主站日志已合规、ops-site 不需二次脱敏 → 待 chb / 主站 owner 确认
- §4.4 FR-10：主流上游（OpenAI / Claude / Azure）均提供余额查询接口 → 已知大致成立，需逐一确认 endpoint 形态
- §11.3：内网 ingress 已可复用（ops-site 不引入新 reverse proxy 形态） → 待 chb 确认
- §6.2 NOTE FOR PM 的 V2 项均为 PM 待办

## 13. Document Version History

- 2026-06-02 — v0.1 draft（fast-path 接力自 brief + design doc，sirius via aib bmad-prd）
