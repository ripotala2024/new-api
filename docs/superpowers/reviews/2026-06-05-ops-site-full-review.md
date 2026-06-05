---
title: ops-site 全量代码审查报告（8 epic 合入主干后回顾）
date: 2026-06-05
reviewers: Claude × Codex（双模型独立审查 + 交叉验证）
scope: ops-site/ 子项目，421 文件 / 40,163 行 / 8 epic / 28 story
baseline: 7ac550446ed1adcf476a92b1c73f63ee9690b7c9（ops-site 引入主干前一个 commit）
head: 8f70ce6ad（含 PR #43 Epic 6 portal 合并）
verdict: 主干稳定可用；10 条真 CRITICAL（其中 2 条为架构红线）+ ~10 条 INFORMATIONAL；主要欠账集中在测试覆盖与上游边界防御
---

# ops-site 全量代码审查报告

## 1. 背景

ops-site 是 new-api 主站旁的运维子站，从 W0 PoC 启动到 V1 GA 共 8 epic / 28 story / 4 周内全部合入主干（截至 2026-06-05）。每个 PR 走过 review，但子站从未做过**跨 epic 的整体回顾**。本次审查在所有 epic 合并后做事后扫描，目的是定位被分散 review 漏掉的系统性欠账。

## 2. 审查方法

| 阶段 | 方法 | 产出 |
|---|---|---|
| 1. 范围切片 | 按 8 epic 切片，每个 epic 1-3k 行可控范围 | 模块映射表 |
| 2. Critical pass | 6 个 Claude subagent 并行扫 SQL/Race/LLM/Shell/Enum 5 大高敏类目 + ops-site CLAUDE.md 10 条铁律 | 14 条 CRITICAL 候选 |
| 3. 源码核对 | 每条 finding 直接读源码引行验证（拒绝抽象描述） | 14 条全数定位 |
| 4. 交叉验证 | Codex（gpt-5.5）独立读源码逆向判定每条 | 4 条降级、10 条共识 |

无 PR diff 可用（所有 epic 已 merge 到 main），baseline 取 ops-site 引入前的 commit 做 diff 锚点。

## 3. 调整后真问题分级

### 🔴 CRITICAL — 架构红线 / 数据安全（2 条，必修）

#### **C11 — urlvalidator SSRF 防护缺失**
- **位置**：`ops-site/internal/service/urlvalidator/validate.go`
- **问题**：URL 校验只看 scheme/host 非空；接受 `http://127.0.0.1:6379`、`http://169.254.169.254/latest/meta-data/`、`http://192.168.1.1/admin`
- **当前影响**：portal_link 仅存储不主动请求 → 攻击面有限
- **未来风险**：任何加预览/健康检查/抓 favicon 的功能立即被利用
- **双模型置信度**：Claude 10/10 + Codex 10/10
- **修复**：`net.ParseIP` 拒绝 loopback / link-local / RFC1918 / multicast / metadata IP；DNS 解析后再次校验；HTTP client 禁用或校验重定向后的目标 IP

#### **C1 — erroraggr 直连主站 PG，违反铁律 #10**
- **位置**：`ops-site/internal/job/erroraggr/source_mainstation.go:41-46` + `ops-site/cmd/ops-site/main.go:215-226`
- **问题**：`m.db.WithContext(ctx).Table("logs").Where(...)` 直接 GORM 连主站 Postgres；main.go 在 `OPS_SITE_MAIN_STATION_DSN` 存在时还会 `gorm.Open(postgres.Open(...))` 注入 MainStationSource
- **违规**：ops-site/CLAUDE.md 铁律 #10 — "主站只读访问统一走 internal/upstream/sqlexecclient/"
- **绕过**：模板白名单、超时、审计、网络边界隔离
- **既存模板**：`logs_list_recent_errors.json` 已写但未启用（且需补 until 条件、other 字段、created_at 单位、批次策略才完全等价）
- **双模型置信度**：Claude 10/10 + Codex 10/10
- **修复**：删 `OPS_SITE_MAIN_STATION_DSN` 直连路径，改为 `sqlExecClient.Exec("logs_list_recent_errors", ...)`，模板补齐 until/other/分页

### 🔴 CRITICAL — 运行时崩溃 / 数据损坏（5 条，应修）

#### **C2 — parser.go 类型断言无 ok-check 触发 panic**
- **位置**：`ops-site/internal/handler/channel_detail/parser.go:14-20` + `handler.go:107-109`
- **问题**：parseSystemMetadata 中 7 处 `row[k].(float64)`/`(string)` 无 ok-check；handler.go 还有未校验 `Rows[0]` 长度的二级风险
- **影响**：sqlexecclient 返回类型漂移（主站 schema 变更）→ ops-site 整页 500 panic
- **置信度**：Claude 9/10 + Codex 8/10
- **修复（优于原方案）**：用 `sqlexecclient.ScanRows` 反射到 typed struct，让 handler 返回 502/400 而非 panic；顺手补缺失/未嵌入的 `channels_get_by_id` 模板

#### **C4 — disabler 成功路径未失效 channel cache**
- **位置**：`ops-site/internal/cron/probe/disabler.go:135-169`
- **问题**：handleJob 成功禁用渠道后未调 `d.cache.Invalidate()`；对照 `restore.go:64-67` 已正确处理
- **影响**：probe cron 在 cache TTL 内仍读到旧"启用"状态，可能再次触发禁用或重发告警
- **置信度**：Claude 9/10 + Codex 9/10
- **修复**：成功禁用后立即 invalidate cache + 单测断言（成功 invalidate / 失败不 invalidate）

#### **C12 — archive 单事务全量复制无分批**
- **位置**：`ops-site/internal/service/archive/archiver.go:107-113`
- **问题**：`INSERT OR IGNORE INTO archive.<t> SELECT * FROM main.<t> WHERE <ts> < cutoff` + `DELETE` 全量，无 LIMIT 分批；SQLite 持表级写锁
- **影响**：90 天 `probe_history` 50 万行时归档锁表 5-10s 阻塞所有写入
- **置信度**：Claude 9/10 + Codex 9/10
- **修复**：按 rowid 分批 1000-5000；显式列名 INSERT 避免 schema 漂移；每批独立事务 + busy_timeout

#### **C3 — channel status 枚举不全 + Disabler 用错 status 值**
- **位置**：`ops-site/internal/upstream/adminclient/channel.go`
- **原结论**：仅定义 1/2，漏 3
- **Codex 实测**：实际影响是 Disabler 把规则触发的禁用写成 `status=2`（手动禁用）而非 `status=3`（自动禁用），加上 RestoreChannel 盲目 `status=1` 会一键复活规则禁用的渠道
- **置信度**：Claude 8/10 + Codex 8/10
- **修复（优于原方案）**：
  - 拆出 `AutoDisableChannel(status=3)` / `ManualDisableChannel(status=2)` 两条 API
  - Restore 前先通过 sqlexec 读当前 status，按状态机做条件恢复
  - 前端区分三态展示

#### **C7 — system_config_repo SetValue 并发写竞态**
- **位置**：`ops-site/internal/repo/opsdb/system_config_repo.go:35-47`
- **问题**：SELECT-then-INSERT/UPDATE，并发写同 key 触发 SQLite BUSY 或冲突
- **置信度**：Claude 8/10 + Codex 8/10
- **修复（Codex 关键纠错）**：GORM `clause.OnConflict` **跨 SQLite/MySQL/Postgres 都支持**，单语句 UPSERT 即可，不需要 mutex；SQLite 配 busy_timeout 即可

### 🔴 CRITICAL — 上游边界 / 测试欠账（3 条，必修）

#### **C8 — providerclient 0 测试覆盖**
- **位置**：`ops-site/internal/upstream/providerclient/`
- **问题**：核心可信边界（HTTP + JSON + 上游响应校验）零测试
- **置信度**：Claude 10/10 + Codex 10/10（Codex 提醒：严格说是质量风险，不是运行时漏洞）
- **修复**：补 httptest 至少 7 case：200 正常 / 200 负数 / 200 NaN / 401 / 5xx / 畸形 JSON / 超大 Content-Length / used_quota>quota 矛盾

#### **C6 — encoding/json 直接 import 系统性违规**
- **位置**：13 个生产 Go 文件（adminclient/sqlexecclient/service/token/auth/erroraggr/...）
- **问题**：违反根 CLAUDE.md Rule 1 "业务代码必须 common.Marshal/Unmarshal"
- **置信度**：Claude 9/10 + Codex 9/10
- **修复**：全树替换 + lint 规则禁止业务代码直接 import encoding/json（仅保留 RawMessage/Number 类型引用 + 测试代码）

#### **C9 — PollAll 串行 + 无 ctx + 扩容线性变慢**（降级，非超时危险）
- **位置**：`ops-site/internal/service/balancepoll/poller.go:38-69`
- **Codex 关键纠错**：cron timeout 实际是 **10 分钟**而非 5 分钟，27 站 297s 远低于阈值 → 不会立即超时
- **真正问题**：`QueryBalance` 不接收 context.Context，超时取消不可靠；扩容到 50+ 站后线性变慢；单慢站拖累整批
- **置信度**：Claude 8/10 + Codex 8/10
- **修复**：QueryBalance 接 ctx；errgroup + semaphore.Weighted(5) 限并发；per-host rate limiter 替代固定 1s sleep

### 🟡 INFORMATIONAL（4 条降级 + 8 条新发现）

| 位置 | 等级 | 问题 | 备注 |
|---|---|---|---|
| `cron/probe/evaluator.go:42-46` | ~~CRITICAL~~ → ✅ **撤回** | C5 误报 | 当前调用链无并发写 slice，封装隐患不是运行时 race |
| `bootstrap_alert_secrets.go:58-66` | ~~CRITICAL~~ → INFO | C13 产品语义未明 | 是否覆盖取决于"bootstrap 仅初始化"还是"也用于轮换"；建议加 `--force` flag |
| `service/token/service.go:31-33` | ~~CRITICAL~~ → INFO | C14 多副本检测缺失 | 取决于实际部署模式 + 主站是否已有 CAS；先在 ops-site/CLAUDE.md 写死单副本约束 |
| `poller.go Error 分支不写 status` | CRITICAL → INFO | C10 数据语义不清 | 前端 `status \|\| 'unknown'` 不会崩；建议补 `unreachable` enum |
| `cron/probe/job.go:31` | INFO | `lastRuleHits` dead field | 删 |
| `handler/channel_detail/probe.go:44` | INFO | `ManualProbe` 占位符 BaseURL/Key 为空（TODO） | 实现 |
| `service/audit/`, `service/cron/`, `service/errors/`, `handler/balance/`, `handler/cron/`, `handler/audit/`, `handler/alert_rule/`, `handler/errors/` | INFO | 8 个模块 0 测试覆盖 | 系统性欠账，分批补 |
| `service/balancepoll/alerter` | INFO | 无 1h 窗口去重 → 短时连发 2 条 critical 告警 | 加去重窗口 |
| `service/balancepoll/poller.go:66` | INFO | `p.db.Create(history)` 未检查 `.Error` | 加日志 |
| `service/balancepoll/evaluator.go` | INFO | float64 `>=` 直接比较余额阈值 | 注释或加 epsilon |
| `repo/opsdb/cron_run_history.go:10` | INFO | Status 注释 success/fail/running 无 const 约束 | 加 const |
| `service/selfcheck/runner.go` | INFO | 邮件 body 拼上游 error 未做 CRLF 清洗 | 依赖 fallbackmail.Sender 兜底，建议防御性清洗 |
| `service/selfcheck` | INFO | 三态分级阈值硬编码 | MVP 可接受，规模化后配置化 |
| `upstream/providerclient/new_api.go:45,76` | INFO | `defer resp.Body.Close()` 缺失；Content-Length 不提前拒绝 | 补 |
| `service/balancepoll/persistent_check + alerter` | INFO | 共享 alerter 无去重 | 同上去重窗口 |

## 4. 验证通过的 hardening 闭环

- **Epic 4.3 token hardening**：C1 quota=0 / C2 ErrTokenNotFound / C3 audit WithoutCancel / C5 EnableToken 拒 expired+exhausted / P4 NaN/Inf 防御 / P5 TokenStatus 常量 — 全部源码核对，闭环成立
- **Epic 6 portal review #1-#3 #5**：unique constraint + 409 映射 + gorm default tag 移除 + Lucide 图标统一 — 闭环成立
- **portal 软禁用机制**（`enabled=false` 而非 `deleted_at`）+ 全写动作 audit + starter URL 用 `.invalid` TLD — 闭环成立

## 5. 系统性欠账（跨 epic 模式）

通过本次扫描看到三类**模式级**问题：

1. **测试覆盖断层**：8 个 service/handler 模块 0 测试，集中在 `service/cron`、`service/audit`、`service/errors`、`handler/balance`、`handler/cron`、`handler/audit`、`handler/alert_rule`、`handler/errors`、`upstream/providerclient`。这些是**接口最稳定、改动成本最低**的层，建议优先补
2. **`encoding/json` 系统性违规**：13 个生产文件，明显是 review 时未执行 lint 检查；建议加 ci linter 兜底
3. **上游边界防御不足**：providerclient 无测试 + parser.go 无 ok-check + urlvalidator 无 SSRF — 三处都是"信任上游 / 信任输入"的同一类心智欠账

## 6. PR Quality Score

调整后：`max(0, 10 - (10 真 critical × 2 + 12 informational × 0.5)) = 0/10`

注：分数是机械算的，**不能反映实际工程意义**。ops-site 跨 4 周 8 epic 28 story 节奏是健康的；本报告记录的是"被分散 review 漏掉的留存欠账"，不是阻塞主干稳定性的紧急问题。除 C11 SSRF + C1 铁律 #10 违规外，其它都是 hardening 类。

## 7. 落地建议（按 sprint 优先级）

| 优先级 | Issues | 工作量估算 |
|---|---|---|
| **P0**（下个 sprint 必修） | C11 SSRF + C1 erroraggr 走 sqlexecclient | ~2 人日 |
| **P1**（sprint 内补） | C2 parser ok-check + C4 disabler invalidate + C6 encoding/json 全树替换 + C12 archive 分批 | ~3 人日 |
| **P2**（双 sprint 内补） | C3 channel status 拆 API + C7 OnConflict UPSERT + C8 providerclient 测试 + C9 ctx 传递 | ~5 人日 |
| **P3**（持续 hardening） | 8 模块测试补齐 + INFORMATIONAL 12 条 | ~2 周分散落实 |

详细 follow-up 文档见 `docs/bmad/follow-ups-ops-site-20260605/`。

---

**审查耗时**：~25 分钟（6 specialist 并行 + 1 codex 交叉）
**双模型一致率**：10/14 共识、4/14 调整或撤回
**最大教训**：c5（slice escape RLock）误报提示我们 specialist subagent 的并发判断需要调用链验证才能定级
