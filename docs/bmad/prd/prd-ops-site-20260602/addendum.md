---
title: "Addendum: ops-site PRD 深度细节"
parent_prd: prd.md
created: 2026-06-02
language: zh-CN
purpose: |
  PRD 是 capabilities 视角的窄文件。本 addendum 收纳 PRD 故意从主体剥离的：
  实施 how-to / approach 对比 / 风险登记 / SQLite schema 摘要 /
  rejected alternatives / 前期论证 reframe 历程 / V2 候补清单。
  这些是 architecture 阶段的直接接力对象。
---

# Addendum — ops-site PRD 深度细节

## tech-tradeoffs

PRD 不应规定实施手段；以下取舍属 architecture 阶段决策，但 PRD 阶段已落定的方向先在此固化。

### TT-1 主站交互通道：直连主站 PG（GORM）+ 调主站 admin API

| 维度 | 直连 PG（已选） | 主站新增只读 admin API |
|---|---|---|
| 主站零改动 | ✅ | ❌ 违反 brief C1 |
| 跨 DB 矩阵 | ✅ 复用主站 GORM model 包 | 需主站 admin 二次封装 |
| schema 漂移风险 | ⚠ R-Medium-4，需启动期断言兜底 | ✅ 主站明确版本契约 |
| 写动作 | 仍走主站 admin API（不 UPDATE 主站表） | 同 |

**决策**：直连 PG（读） + admin API（写）。R-Medium-4 用启动期 schema 断言 + fail-fast 兜底（PRD §11.2）。

### TT-2 仓库形态：M1 共仓共 module（V1 默认）

- ops-site 在 new-api 仓内 `ops-site/` 子目录，共享 go.mod
- 优势：复用主站 model 包零成本（直接 import），CI 改动小
- 劣势：ops-site 任何依赖升级触发主站 go.sum diff
- **逃逸条件**：R-Major-1 实际触发到不可忍受 → 切 M2（同仓双 module）。PRD §11.4 已声明这条逃逸合法

### TT-3 探活并发模型

- 100+ 渠道在 1 分钟周期内完成 → 并发上限可配
- [ASSUMPTION] V1 假设以 token bucket / worker pool 即可满足；具体实现在 architecture 决定

### TT-4 前端栈：对齐主站 web/default 但禁止 import 主站组件

- 对齐：React 19 + Base UI + Tailwind，团队学习成本零
- 不 import：避免视觉/交互改动反向影响主站前端发版
- 视觉风格 V1 不要求与主站完全一致，允许 ops-site 用更密集的"运维大屏"风格

## sqlite-schema-summary

ops-site 自有库表清单（schema baseline 详见 [`design-doc Appendix A`](../../../gstack/office-time-design-20260527-092246.md#appendix-a-sqlite-schema-v1-baseline)）：

| 表 | 用途 | 保留期 |
|---|---|---|
| `audit_log` | 全局审计 | 90 天滚动 + 月初归档 |
| `cron_run_history` | cron 运行记录 | 90 天 + 归档 |
| `probe_history` | 渠道探活历史 | 90 天 + 归档 |
| `balance_history` | 渠道余额历史 | 90 天 + 归档 |
| `alert_history` | 告警发送历史 | 90 天 + 归档 |
| `alert_rule` | 告警规则配置 | 永不归档 |
| `portal_link` | 门户配置 | 永不归档 |

归档策略：月初 R5 月度自检触发，把 90 天前数据 INSERT 到 `ops-site-archive-YYYYMM.db`、原表 DELETE。

## risk-register（PRD §11.4 详细版）

| ID | 严重度 | 风险 | mitigation 落点 |
|---|---|---|---|
| R-Major-1 | Major | M1 共享 go.mod 导致代码生命周期耦合 | 子包依赖隔离 + CI 双 pipeline；不可忍受时切 M2（PRD §11.4 已声明合法） |
| R-Major-2 | Major | V1 范围过载、半成品风险 | hard/soft 标准分级（PRD §6.3/§6.4） + W0 PoC 提前 + W3 末 stop-the-line |
| R-Medium-3 | Medium | 告警通道单点 | 兜底邮件强制配置（PRD §4.7 FR-22 + §11.3） |
| R-Medium-4 | Medium | 直连主站 PG 的 schema 漂移 | 启动期 schema 断言（PRD §11.2） + fail-fast |
| R-Medium-5 | Medium | 主站 admin token 泄露 | secret store 隔离（PRD §11.3）+ 调用审计 |
| R-Low-6 | Low | SqlExecAPI 双语义混淆 | 只读 wrapper 强制 read-only mode（PRD §11.2） |
| R-Low-7 | Low | 测试矩阵覆盖不全 | W0 PoC 显式覆盖 SQLite/MySQL/PG 三库 |
| R-Low-8 | Low | W3 末未达硬标准 | stop-the-line 决策树（PRD §11.4） |

## rejected-alternatives

记录被否决的方案 + 否决理由，避免下游 architecture 重新提议。

### RA-1 第三方冷读评审建议：V1 仅做 #3 探活 + #2 错误墙

- **建议**：V1 砍到 2 页，其余 4 页延 V2
- **否决理由**：
  1. 4 页（门户、余额、令牌稽核、模型测试）共享同一套基础设施，边际成本低
  2. 单版交付避免半成品交接成本（chb 离职 / 长假场景靠 R1 编译期断言 + R5 月度自检兜底）
- **由 chb 在 office-hours 阶段决定**，PRD §6.2 已显式声明"已评估，保留 6 页范围"
- 决策记录见 [`brief decision-log`](../../briefs/brief-ops-site-20260602/.decision-log.md) D4

### RA-2 主站新增只读 admin API 替代直连 PG

- **建议**：避免直连 PG schema 漂移
- **否决理由**：违反 brief C1 主站零改动硬约束。schema 漂移用启动期断言兜底
- 见 TT-1

### RA-3 引入 RBAC

- **建议**：分客服/开发/管理员三角色
- **否决理由**：3-4 人团队、全员管理员权限拉平 + 审计日志兜底已经够用；引入 RBAC 等于把 V1 范围撑大一圈而当下没有需求证据
- PRD §2.2 / §11.1 已声明审计兜底策略

### RA-4 引入 Go 之外的后端语言

- **否决理由**：team C4 软约束（团队栈统一），且 ops-site 不存在 Go 不擅长的负载

### RA-5 公网暴露 ops-site

- **否决理由**：V1 内网/VPC 默认（PRD §11.3）；公网暴露按场景再议，至少要等 RBAC + WAF + 速率限制三件套到位

## demand-reframe-history

design doc 中 demand 论证经历 3 次 reframe，最终落地"事务面 vs 分析+自动化面 按发版节奏分离"。本 addendum 保留过程，PRD 主体只采用最终（最硬）论证。

| # | reframe 主张 | 被否决/演进的原因 |
|---|---|---|
| 1 | 主站 dashboard 颗粒度不够 | 感性表达，无量化证据 |
| 2 | 被动观测错误日志 > 主站每分钟主动探活 | 推翻——渠道管理页仍要做主动探活 |
| 3（终）| 分析+自动化面 vs 事务面 按发版节奏分离 | 能挡住"为什么不直接加在主站"的反问；但**真假仍要靠 V1 上线后实际是否被团队使用来验证**——这是 PRD §6.3 hard-done 标准设置严格的根本原因 |

## v2-candidates

PRD §5 + §6.2 中明确不做的项 + 各 NOTE FOR PM 的归集：

| 项 | 来源 | 触发条件 |
|---|---|---|
| RBAC / 角色分级 | RA-3 | 团队规模 > 5 人或出现具体的权限错误事故 |
| 业务用户面向功能 | brief Scope.Out | 不会触发——ops-site 永远是运维站 |
| 预测性告警（ML / 异常检测） | design doc inferred | 月度自检数据积累后再议 |
| 探活历史长期趋势分析（>90 天） | PRD §6.2 NOTE | 团队对 trend 有具体判断需求 |
| 报错大屏交互式 drill-down 到原始日志 | PRD §6.2 NOTE | 大屏聚合不够时 |
| 余额自动充值 | PRD §6.2 NOTE | 上游支持 + 财务流程接通 |
| 告警通道补齐另两个（钉钉/邮件/webhook 三选二未首发） | PRD §11.3 | 业务需要 |
| 公网暴露形态 + WAF + RBAC 三件套 | RA-5 | 跨团队协作或外部访问需求 |
| 数据归档落对象存储（OSS/S3） | brief addendum open Q | 主机磁盘容量预警或多机部署 |

## open-questions-extended

PRD §8 列了 7 项；以下是 architecture 阶段需要消化的扩展：

1. **W0 PoC 失败回退路径**：PoC 跑不动 → 回 PRD 还是回 office-hours？倾向回 office-hours 重看是否需要更激进方案（M2 双 module / 主站补只读 admin API 等）
2. **告警通道首发**：钉钉 / 邮件 / webhook 三选一，倾向钉钉（团队当前协作即在钉钉），需 chb 拍板
3. **数据归档位置**：本机 SQLite 文件 vs 对象存储，V1 默认本机
4. **R5 月度自检的 trigger 机制**：cron in-process vs 外部 systemd timer，影响进程生命周期假设
5. **令牌稽核的"高风险动作"具体清单**：FR-16 中"批量禁用 / 重置额度"等需要二次确认的动作具体边界

## process-notes

- design doc 已 APPROVED（4 review rounds, 综合 8/10）。本 PRD 是把 design doc 浓缩为下游 architecture / epics / stories 可直接接力的 capability 视角文件
- brief 已生成（D1-D9 决策审计）。本 PRD 在 brief 之上做了：(1) FR 全局编号 + UJ 引用 (2) Glossary 锚定术语 (3) 跨切 NFR / Audit / Risk 分块 (4) Hard-Done 标准上升为 PRD §6.3 唯一规范来源
- 没有在 PRD 中：实施排期 / 目录结构 / 完整 SQL DDL（这些在 design doc 与 architecture 阶段）

## related-docs

- 上游：[`brief.md`](../../briefs/brief-ops-site-20260602/brief.md)
- 上游：[`brief addendum`](../../briefs/brief-ops-site-20260602/addendum.md)
- 源材料：[`design-doc`](../../../gstack/office-time-design-20260527-092246.md)（含完整工程视角：W0-W7 排期、目录结构、SQL DDL、风险评估全文）
