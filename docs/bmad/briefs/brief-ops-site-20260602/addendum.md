---
title: "Addendum: ops-site Brief 深度细节"
parent_brief: brief.md
created: 2026-06-02
language: zh-CN
purpose: |
  收纳 brief 中无法承载、但下游 PRD / Architecture / Solution Design
  会用到的内容：方案对比、技术取舍证据、风险登记、open polish 清单。
  brief 是窄的；这里是宽的。
---

# Addendum — ops-site Brief 深度细节

## approach-comparisons

design doc 评估了 3 个 approach，最终选 A。证据完整保留以备 PRD/architecture 回查。

### Approach A — 基础设施先行（infrastructure-first，✅ 已选）

- **取舍**：W0 PoC 验证最高风险点（PG schema 漂移 + 主站 admin API 集成）→ W1 共享基础设施（cron / 告警 / 审计 / PG client / admin client）→ W2-W6 6 页全部建在共享基础设施之上 → W7 release
- **优势**：6 页共用同一套底座，边际成本低；W0 PoC 把最高不确定性提前；**单版交付避免半成品交接**
- **风险**：W3 末若 hard-done 没希望，需要 stop-the-line 决策（详见 R-Low-8）

### Approach B — 纵向切片（vertical-slice）

- 一次只做一页，每页都自带它需要的局部基础设施
- 优势：能更快上线第一页 demo
- 劣势：4-6 个页面会重复造 cron / 告警 / 审计；后期合并基础设施成本高于一次性建好；与"主站零改动 + 单版交付"哲学不符

### Approach C — 前后端双轨并行（parallel-track）

- 前后端两条线分别推进
- 优势：理论上吞吐高
- 劣势：3-4 人团队不具备双轨 scaling；并行更可能产生契约不一致返工，得不偿失

**结论**：A 在 3-4 人 + 6-7 周 + 共享基础设施密度高的语境下唯一合理。

## tech-tradeoffs

### TT-1 主站交互通道：直连 PG vs 主站新增只读 admin API

**选直连 PG**。理由：

- C1 硬约束（主站零改动）—— 加只读 admin API 违反 C1
- 主站 GORM 抽象本身就跨 SQLite/MySQL/PG 矩阵；ops-site 直接复用同一套 GORM model 包，主站换 DB ops-site 自动跟随
- 写动作（禁用渠道、改令牌等）依然走主站 admin API 走原有鉴权链路
- 风险：主站 schema 漂移会无声打穿 ops-site → 由 R-Medium-4 + R1 编译期断言兜底（detail in design doc § Risks）

### TT-2 仓库形态：M1 共仓共 module vs 双 module vs 双仓

**M1 共仓共 module（ops-site 在 new-api 仓内 `ops-site/` 子目录、共享 go.mod）**：

- 优势：复用主站 model 包零成本（直接 import），CI 改动小
- 劣势：ops-site 任何依赖升级都会触发主站 go.sum diff，增加主站 PR 噪音
- 缓解：所有 ops-site 专属依赖固定到 ops-site 子包内，主站不引用；CI 拆分两条 pipeline，模板化检测 cross-import

如果 R-Major-1（生命周期耦合）实际触发到不可忍受，预案是后续切到 M2（同仓双 module）。

### TT-3 告警通道：先做哪个

V1 业务首发任选其一（钉钉 / 邮件 / webhook），剩余两个按需补。**兜底邮件强制配置**：专供 R5 月度自检失败时单独使用，避免"告警通道挂了但没人知道告警通道挂了"的死锁。

### TT-4 前端栈：对齐主站 web/default（React 19 + Base UI）但禁止 import 主站组件

- 对齐：版本、规范、Tailwind 习惯一致，团队学习成本零
- 不 import：避免 ops-site 的视觉/交互改动反向波及主站前端发版

## sqlite-schema-summary

ops-site 自有 SQLite 库的表清单（schema baseline 详见 design doc Appendix A）：

| 表 | 用途 | 保留期 |
|---|---|---|
| `audit_log` | 全局审计 | 90 天 + 归档 |
| `cron_run_history` | cron 运行记录 | 90 天 + 归档 |
| `probe_history` | 渠道探活历史 | 90 天 + 归档 |
| `balance_history` | 渠道余额历史 | 90 天 + 归档 |
| `alert_history` | 告警发送历史 | 90 天 + 归档 |
| `alert_rule` | 告警规则配置 | 永不归档 |
| `portal_link` | 配套系统门户配置 | 永不归档 |

归档策略：月初 R5 月度自检触发，把 90 天前数据 INSERT 到 `ops-site-archive-YYYYMM.db`、原表 DELETE。

## risk-register

design doc 已做 8 项风险评估，复制到这里方便 PRD/architecture 阶段直接接力。

| ID | 严重度 | 风险 | 缓解 |
|---|---|---|---|
| R-Major-1 | Major | M1 共享 go.mod 导致代码生命周期耦合 | 子包依赖隔离 + CI 双 pipeline + 必要时切 M2 |
| R-Major-2 | Major | V1 范围过载、半成品风险 | 硬/软标准分级 + R1 编译期断言 + R5 月度自检 + W3 末 stop-the-line |
| R-Medium-3 | Medium | 告警通道单点 | 兜底邮件强制配置 |
| R-Medium-4 | Medium | 直连主站 PG 的 schema 漂移 | R1 编译期断言（启动期 schema diff 检测）+ ops-site 启动失败 fail-fast |
| R-Medium-5 | Medium | 主站 admin token 泄露 | token 走 ops-site 自有 secret store；审计所有调用 |
| R-Low-6 | Low | SqlExecAPI 双语义混淆（PR #29） | 读路径明确走 SqlExecAPI 只读模式；写路径禁用 |
| R-Low-7 | Low | 测试矩阵覆盖不全 | W0 PoC 显式覆盖 SQLite/MySQL/PG 三库 |
| R-Low-8 | Low | W3 末未达硬标准的 stop-the-line | 决策树：hard 失败先冻结新页开发，集中修探活；硬标准达不到全部回滚到 V0 探查 |

## open-polish

V1 上线后追加，不阻塞 V1 hard-done：

- 报错大屏的趋势对比窗口可调（默认 1h / 24h）
- 渠道余额监控加历史曲线
- 令牌稽核加导出 CSV
- 模型测试加批量触发
- 配套系统门户支持分组拖拽排序
- 审计日志增加全文检索

## open-questions-unresolved

brief 中只列了三类，详细如下，PRD 阶段需要消化：

1. **数据归档落盘位置**：本机 SQLite 文件 vs 对象存储（OSS/S3）。本机简单但不防主机丢失；对象存储多一层依赖。
2. **告警通道 V1 首发**：钉钉 / 邮件 / webhook 三选一 + 兜底邮件强制。倾向钉钉，但需 chb 决定。
3. **部署网络**：内网 / VPC 内访问优先（C6 软约束）；公网形态延后。
4. **W0 PoC 失败回退路径**：PoC 跑不动是回 brief 还是回 office-hours？倾向于回 office-hours 重看是否需要更激进的方案（M2 双 module / 主站补一个只读 admin API 等）。

## process-notes

- 本 brief 的 demand 论证在 design doc 中经历过 3 次 reframe（"主站颗粒度不够" → "被动观测 > 主动探活" → "事务面 vs 分析+自动化面 按发版节奏分离"），第三次最硬。reframe 全过程见 design doc § Demand Evidence。
- 第三方冷读评审建议把 V1 砍到 2 页（#2 + #3）、其余 4 页延 V2。chb 评估后保留 6 页，理由见 brief `What Makes This Different` 与 `Scope`，决策记录见 `.decision-log.md`。
- design doc 已 APPROVED（4 轮评审、综合 8/10）。本 brief 的角色是把 design doc 浓缩为下游 PRD 可直接接力的窄文件。
