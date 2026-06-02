---
storyKey: 0-9-w0-poc-signoff
epic: 0
story: 9
title: W0 PoC pass criteria 验证与 sign-off
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-0.9
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#W0-PoC-Pass-Criteria
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/prd/prd-ops-site-20260602/addendum.md
  - ops-site/CLAUDE.md
  - docs/bmad/stories-ops-site-20260602/0-1-project-skeleton.md
  - docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md
  - docs/bmad/stories-ops-site-20260602/0-3-sqlexec-readonly-client.md
  - docs/bmad/stories-ops-site-20260602/0-4-adminclient-and-secret-store.md
  - docs/bmad/stories-ops-site-20260602/0-5-cron-scheduler-and-runs-view.md
  - docs/bmad/stories-ops-site-20260602/0-6-audit-api-and-page.md
  - docs/bmad/stories-ops-site-20260602/0-7-alert-dispatcher-and-config.md
  - docs/bmad/stories-ops-site-20260602/0-8-auth-pipeline-and-frontend-shell.md
---

# Story 0.9: W0 PoC pass criteria 验证与 sign-off

Status: ready-for-dev

<!-- Validation 可选；建议进 dev-story 前用 validate-create-story 跑一遍质量检查。 -->

## Story

As a **chb（项目主理人 + 决策点）**，
I want W0 PoC 6 项 KPI（K1-K6）的端到端验证脚本（`ops-site/scripts/poc/run-all.sh` 串联 6 个独立子脚本，每项一脚本一退出码）+ 失败登记机制（`docs/bmad/architecture/architecture-ops-site-20260602/poc-failure-log.md` 模板 + 任一 K 失败时自动 append）+ sign-off 模板（`poc-result-YYYYMMDD.md` 自动生成，末尾留 chb 签字行），
so that 在 W1 启动前能基于**客观证据**而非"我感觉跑通了"判断是否可以推进（C8 + Gap-4 兑现）；任一 K 不达标 → W1 启动被脚本物理阻塞（Story 0.1-0.8 已落齐 6 类底座，本 story 把它们串成"一个命令验证一切"的 stop-the-line 闸门）；本 story 是 Epic 0 收官，也是"V1 hard-done 链路的零号石头"被打稳的最后一锤。

## Acceptance Criteria

> 复刻自 `epics.md#Story-0.9`（3 组 Given/When/Then），并按 architecture §W0-PoC-Pass-Criteria 6 项 KPI 通过判据 + PRD §11.4 R-Major-2 stop-the-line + Story 0.1-0.8 已落底座的实测脚本拆得更细。每条都已映射到下方 Tasks。

1. **AC-1（PoC 脚本目录结构 + 一键入口 run-all.sh）**
   - **Given** ops-site 仓库 `ops-site/scripts/poc/` 目录
   - **When** chb 执行 `bash ops-site/scripts/poc/run-all.sh`
   - **Then** 目录结构严格如下：
     ```
     ops-site/scripts/poc/
     ├── run-all.sh                   # 一键入口；串联 K1-K6 共 6 项；任一失败立即退出
     ├── k1-schema-assert.sh          # K1 schema 漂移检测
     ├── k2-admin-api.sh              # K2 admin API 端到端
     ├── k3-sqlexec.sh                # K3 SqlExecAPI 端到端
     ├── k4-cron.sh                   # K4 cron 框架（dummy_tick 5 分钟）
     ├── k5-alert.sh                  # K5 告警通道（3 通道 + dedup）
     ├── k6-auth.sh                   # K6 鉴权链路 + audit 反查
     ├── lib/
     │   ├── log.sh                   # 统一日志：[K1] info / [K1] PASS / [K1] FAIL
     │   ├── env.sh                   # 加载 .env.poc + 校验必要 env 齐全
     │   └── result.sh                # 写 poc-result-YYYYMMDD.md
     └── .env.poc.example             # PoC 专用 env 模板（不进 git，由 chb 拷贝改）
     ```
   - **And** `run-all.sh` 流程：(a) 读 `.env.poc` 校验关键 env（`MAIN_STATION_URL` / `OPS_SITE_URL` / `OPS_SITE_ADMIN_TOKEN` / `OPS_SITE_ADMIN_USER_ID` / `POC_TEST_CHANNEL_ID` / `POC_TEST_TOKEN_ID` / `POC_TEST_USER_LOGIN_COOKIE`；缺失 → fail-fast 报错）(b) 创建 `poc-result-$(date +%Y%m%d).md` 头部（执行时间 / git commit / chb 待签字行占位） (c) 串行跑 K1→K6，每项失败 → append 失败登记到 `poc-failure-log.md` + 写入 result.md 失败状态 + **立即** `exit 1`（stop-the-line 不允许跳过） (d) 全部通过 → result.md 末尾打印 `🟢 ALL PASS — awaiting chb sign-off` 并 `exit 0`
   - **And** 6 个子脚本独立可运行（便于失败后单点重测，例 `bash k4-cron.sh`），但**不**绕过 run-all.sh 的整体串行（chb 末尾签字必须基于 run-all.sh 一次跑通的证据）
   - **And** 所有脚本使用 `set -euo pipefail`；日志统一前缀 `[K<n>]` 便于 grep；耗时长项（K4 跑 5 分钟）内部带进度提示 `[K4] tick <n>/5 — <ts>`

2. **AC-2（K1-K6 6 项 KPI 实测脚本严格对齐 architecture 通过判据）**
   - **Given** 各 K 的实测脚本
   - **When** 跑各项
   - **Then** 严格对齐 [Source: architecture.md#W0-PoC-Pass-Criteria]：
     - **K1（schema 漂移检测）**：`k1-schema-assert.sh` 启动 ops-site 进程一次（dev 模式，env 标记 `POC_MODE=k1`），观察启动日志；通过判据：`grep '\[schema-assert\] 0 drifts' <ops-site.log>` 命中 → PASS；任一 `[schema-drift]` 行命中 → FAIL 并把全部 drift 行写入 result.md
     - **K2（admin API 端到端）**：`k2-admin-api.sh` 通过 ops-site 后端调用 adminclient 三次（disable channel `<POC_TEST_CHANNEL_ID>` → 等 1s → restore → 再 disable token `<POC_TEST_TOKEN_ID>` → 立即 restore），全部端到端 < 3s（NFR-2 [Source: architecture.md K2]）；通过判据：3 次返回 success=true + duration_ms < 3000 + audit_log 落 6 条（每次 pending + success/failure 两条 audit 由 Story 0.4 三联保证）
     - **K3（SqlExecAPI 端到端）**：`k3-sqlexec.sh` 调 ops-site 的 sqlexecclient 4 次，分别走 `tpl.channels.list_enabled` / `tpl.tokens.list_by_user` / `tpl.users.list_recent` / `tpl.logs.list_recent_errors` 4 个模板；通过判据：全部成功 + 行数 ≤ 模板 max_rows + 错误率 0；具体 SQL：`sqlite3 ops-site.db "SELECT count(*) FROM cron_run_history WHERE ..."` 不适用 — 此处直接看 ops-site stdout 输出 4 条 `[k3] tpl=<name> rows=<n> ok` 且无 ERROR
     - **K4（cron 框架）**：`k4-cron.sh` 启动 ops-site → 监听 5 分钟 → 调 ops-site `GET /api/cron-runs?job_id=dummy_tick&limit=10` → 期望 5 条 status=success；通过判据：5 条全部成功 + `OnError` 钩子未触发（grep `[alert-stub] cron-fail` 应 0 命中 — Story 0.7 已替换 stub 后改为 grep `cron-fail:dummy_tick` dedup_key 在 alert_history 0 命中）
     - **K5（告警通道）**：`k5-alert.sh` 调 ops-site `POST /api/alert-rules/test?channels=dingtalk,email,webhook` 一次 → 三通道目标实收（人工肉眼/收件箱确认；自动判据用 alert_history 落库 3 条 ok=true 兜底）；再发同 `dedup_key` 一次 → 期望 alert_history 落 3 条 `ok=false err_msg="suppressed by dedup window"`；通过判据：alert_history 共 6 条新行（3 真发 + 3 dedup 抑制）
     - **K6（鉴权链路）**：`k6-auth.sh` 用 `curl --cookie "$POC_TEST_USER_LOGIN_COOKIE"` 或 `-H "Authorization: Bearer $POC_TEST_USER_TOKEN" -H "New-Api-User: $POC_TEST_USER_ID"` 调 `${OPS_SITE_URL}/api/v1/portal-links` → 期望 200 + `{success:true}` + audit_log 顶条 `actor='ops-site:user:<uid>'` 匹配（**注意**：portal-links 在 W2 才落地，本 story 用 audit-only 替代 — 改成调 `GET /api/v1/audit-logs?limit=1` 这种本 story 已落的端点；`/api/v1/portal-links` 留作 W2 epic 1 兑现）
   - **And** 每个 K 的子脚本第一行注释必须含 `# K<n>: <name> | passing-criteria: <one-line>`，便于 chb / 未来运维肉眼快速对账判据
   - **And** **K6 调整说明**：epics §0.9 原文写"调 ops-site `/api/v1/portal-links`"，但该端点是 Epic 1 范围；本 story 显式用 `/api/v1/audit-logs?limit=1` 替代（Story 0.6 已落）— 若 dev-story 阶段已并行落 W2 portal-links，**回到原 epics 路径**；这种"epic 接力期允许暂代"的策略写入 Dev Notes，不算回归。dev 完成 Epic 1 时**必须**把 K6 脚本 endpoint 切回 `/api/v1/portal-links` 并重跑

3. **AC-3（poc-result.md 自动生成 + chb sign-off 模板）**
   - **Given** `poc-result-YYYYMMDD.md` 文件由 `lib/result.sh` 写入
   - **When** run-all.sh 跑完
   - **Then** result.md 模板严格如下：
     ```markdown
     # W0 PoC 验证报告 — YYYY-MM-DD

     **执行人**：<env $USER>
     **执行时间**：<UTC timestamp>
     **git commit**：<git rev-parse --short HEAD>
     **ops-site 进程版本**：<执行期间 ops-site /health 返回的 version 字段>

     ## K 项验收结果

     | KPI | 项目 | 结果 | 实测值 | 判据 | 详情链接 |
     |---|---|---|---|---|---|
     | K1 | schema 漂移检测 | 🟢 PASS / 🔴 FAIL | 0 drifts | 0 项 diff | logs/k1-<ts>.log |
     | K2 | admin API 端到端 | ... | 3 次平均 1.2s | <3s | logs/k2-<ts>.log |
     | K3 | SqlExecAPI 端到端 | ... | 4 模板全成功 | 错误率 0 | ... |
     | K4 | cron 框架 | ... | 5/5 成功 | 5 条全成功 + OnError 不触发 | ... |
     | K5 | 告警通道 | ... | 3 通道收 + dedup 生效 | 3 条 + 3 条 suppressed | ... |
     | K6 | 鉴权链路 | ... | 200 + audit actor 正确 | 200 + ops-site:user:<uid> | ... |

     ## 综合结论

     - 🟢 **全部通过 — W1 启动闸门已开**（待 chb 签字）
     - 🔴 **<n> 项失败 — W1 启动被阻塞**（详见 poc-failure-log.md）

     ## chb sign-off

     **签字人**：__________
     **签字时间**：__________
     **W1 启动允许**：☐ Yes  ☐ No

     <!-- chb：以上 6 项全绿后请填入签字与时间，提交本文件到 git，作为 W1 启动的客观依据 -->
     ```
   - **And** **任一 K 失败时**：result.md 综合结论自动写 🔴 + 自动 append 一段「失败 K 详情」从 `poc-failure-log.md` 同步过来；chb sign-off 段保持空白（不允许签）
   - **And** result.md 的「详情链接」指向 `ops-site/scripts/poc/logs/k<n>-<UTC-ts>.log`（每次跑 run-all.sh 自动归档）；logs/ 加 `.gitignore` 不进仓库（按 ops-site CLAUDE.md「ops-site/.gitignore」段约定）

4. **AC-4（poc-failure-log.md 失败登记机制 + 重测路径）**
   - **Given** `docs/bmad/architecture/architecture-ops-site-20260602/poc-failure-log.md` 文件
   - **When** 任一 K 失败
   - **Then** 自动 append 一段，模板严格如下：
     ```markdown
     ## 失败登记 — YYYY-MM-DD HH:MM:SS UTC

     - **失败 KPI**：K<n> <name>
     - **执行人**：<env $USER>
     - **git commit**：<short hash>
     - **失败原因**（自动从子脚本 stderr 摘取末 20 行）：
       ```
       <stderr 末 20 行>
       ```
     - **预估修复方向**：（chb 手动填写；脚本不强制）
     - **重测计划日期**：（chb 手动填写）
     - **重测结果**：（重测时 chb 手动 append "重测 PASS — <date>" 或 "重测 FAIL — <date>"）
     ```
   - **And** poc-failure-log.md **进 git**（与 result.md 不同 — result.md 进，logs/ 不进）；这是项目复盘资产，下次 W0 PoC 跑或下游 epic 回头看时直接读
   - **And** **不允许"先做 W1 再补 W0"**（epics §0.9 + PRD §11.4 R-Major-2 stop-the-line 强约束）— 落地手段：
     1. `run-all.sh` 任一失败 `exit 1`
     2. `ops-site/scripts/precheck-w1.sh` 一行 `bash`：`grep -q '🟢 \*\*全部通过' "docs/bmad/architecture/architecture-ops-site-20260602/poc-result-$(date -u +%Y%m%d).md" || (echo "W0 PoC 未签字 — W1 启动被阻塞"; exit 1)`
     3. 该 precheck 在 W1 epic 1 / Story 1.1 的 Tasks 里被显式接入（本 story 同步在 Story 1.1 的 ready-for-dev 阶段加一个 Task 占位 — 但 1.1 暂未创建，留为 Dev Notes 提醒）

5. **AC-5（PoC 配套：本机起主站 + 起 ops-site 的最小 runbook）**
   - **Given** chb 在本机准备跑 W0 PoC
   - **When** 看 `ops-site/scripts/poc/README.md`
   - **Then** runbook 清晰列出 4 步：
     1. **起主站**：`cd <new-api 根>; cp .env.example .env; <按主站 README 起 dev mode 端口 3000>`；强调主站 PG 模式（W0 PoC 期间 chb 主站确认走 PG，与 Story 0.3 假设一致）
     2. **起 ops-site**：`cd ops-site; cp .env.example .env; cp scripts/poc/.env.poc.example scripts/poc/.env.poc;` 然后填 secret 与 token 后 `go run ./cmd/ops-site`，端口 3001
     3. **bootstrap 一次性数据**：`go run ./cmd/ops-site bootstrap-sql-templates`（注册 5 个 SQL 模板到主站，由 Story 0.3 落）+ `bootstrap-secret-store`（灌 admin token，由 Story 0.4 落）+ `bootstrap-alert-secrets`（灌钉钉 / SMTP 凭据，由 Story 0.7 落）
     4. **跑 PoC**：`bash ops-site/scripts/poc/run-all.sh`
   - **And** runbook 同步说明 PoC 在 macOS / Linux 都能跑（`set -euo pipefail` 兼容 bash 4+；macOS 默认 bash 3.2 → 用 `#!/usr/bin/env bash` shebang + 手动确认 brew 装的 bash 5 在 PATH 优先；不强制升级，runbook 里给一行 `bash --version` 的检查）
   - **And** runbook 末尾留「常见问题」段：(a) admin token 失效 → bootstrap-secret-store 重灌 (b) PG 与 SQLite schema 差 → 接受 K1 fail 并登记 poc-failure-log，**不**绕过 (c) 钉钉 webhook 限流（10s 一条）→ K5 子脚本主动 sleep 12s

6. **AC-6（Epic 0 收尾自检 + sprint-status 联动）**
   - **Given** Epic 0 收官前夜
   - **When** chb 执行 `bash ops-site/scripts/poc/run-all.sh` 并签字
   - **Then** 由本 story 落地 `ops-site/scripts/finalize-epic-0.sh` 一键脚本，做：
     1. 校验 Story 0.1-0.8 的 sprint-status 全部 `done`（grep `sprint-status.yaml`）
     2. 校验 result.md 末尾「W1 启动允许：☑ Yes」勾选已填
     3. 把 sprint-status.yaml 中 `epic-0: in-progress` 改成 `done`、`0-9-w0-poc-signoff: ready-for-dev` 改成 `done`
     4. 提示用户运行 retrospective skill：`/bmad:retrospective epic-0`（按 BMAD 决策树 Phase 6 收尾）
   - **And** 校验失败任一项 → 不动 sprint-status；输出「Epic 0 未收尾，原因：<具体项>」并 exit 1
   - **And** 该脚本**不**自动提交 git；chb 自己评估后 `git add docs/bmad/sprint-status.yaml docs/bmad/architecture/.../poc-result-*.md docs/bmad/architecture/.../poc-failure-log.md && git commit`

7. **AC-7（PoC 脚本回归测试 — 最小自验证）**
   - **Given** PoC 脚本本身（这是元层验证 — 防"脚本写错却看起来跑过"）
   - **When** dev-story 阶段 dev 落完脚本后做最小自验证
   - **Then** 至少 3 个反向用例（手动制造失败再跑）：
     1. **K1 反向**：故意改 ops-site 一张表的字段类型，跑 `k1-schema-assert.sh` → 期望 FAIL + 写 poc-failure-log + result.md 标 🔴
     2. **K4 反向**：故意把 dummy_tick 的 Run 改成 `return errors.New("test")`，跑 `k4-cron.sh` → 期望 FAIL + OnError 钩子触发 + alert_history 落 fail
     3. **K5 反向**：故意把钉钉 webhook URL 改错，跑 `k5-alert.sh` → 期望部分通道失败但脚本仍跑完邮件与 webhook（不会因为一个通道失败就 abort 整体）+ result.md 标 🔴
   - **And** 反向自验证完成后**回滚**所有故意制造的故障；落到 dev-story Completion Notes 一行「反向自验证 3 项已跑过并回滚」
   - **And** 反向自验证**不**计入主流程 K1-K6 的 PASS / FAIL — 它是元层质量保证，不是 KPI 本身

## Tasks / Subtasks

> 每条任务标注覆盖的 AC 编号；完成顺序按列表执行；任一 task 编译/运行失败必须先修再进下一项。

- [ ] **Task 1：PoC 脚本目录骨架 + lib 共用函数**（AC: 1）
  - [ ] 1.1 创建 `ops-site/scripts/poc/` 目录 + 6 个空脚本占位 + `lib/` 子目录
  - [ ] 1.2 写 `lib/log.sh`：定义 `log_info "K<n>" <msg>` / `log_pass "K<n>" <msg>` / `log_fail "K<n>" <msg>` 三函数（颜色 ANSI escape，TTY 检测，非 TTY 自动关色）
  - [ ] 1.3 写 `lib/env.sh`：定义 `load_poc_env()` 加载 `.env.poc` 并校验关键 env；缺失任一 → `log_fail` + exit 1
  - [ ] 1.4 写 `lib/result.sh`：定义 `init_result <YYYYMMDD>` / `append_k_row K<n> <status> <metric> <criterion>` / `finalize_result <pass|fail>` 三函数
  - [ ] 1.5 写 `.env.poc.example` 模板，列出 8 个必要 env（带注释说明每项作用）
  - [ ] 1.6 校验：`bash -n ops-site/scripts/poc/lib/*.sh` 语法全过；`bash ops-site/scripts/poc/lib/log.sh` 直接执行不报错（仅函数定义不副作用）

- [ ] **Task 2：K1-K6 6 个子脚本实现**（AC: 2）
  - [ ] 2.1 `k1-schema-assert.sh`：启 ops-site → 监听 stdout 30s → grep `[schema-assert]` 行 → 判定 PASS / FAIL；超时未启 → FAIL
  - [ ] 2.2 `k2-admin-api.sh`：通过 ops-site 自有 endpoint（W2 完成前用 `/api/v1/_poc/admin-api-test` 临时 endpoint，由本 story 在 ops-site 端落一个仅 dev/poc 模式可用的便捷端点；prod 模式禁用）
  - [ ] 2.3 `k3-sqlexec.sh`：同上，临时 endpoint `/api/v1/_poc/sqlexec-test` 调 4 模板
  - [ ] 2.4 `k4-cron.sh`：等 5 分钟（含进度提示）→ 调 `/api/cron-runs?job_id=dummy_tick&limit=10` → JSON 解析判定 5 条 success
  - [ ] 2.5 `k5-alert.sh`：调 `/api/alert-rules/test?channels=dingtalk,email,webhook` 一次 → sleep 5s → 同 dedup_key 再调一次 → SQL 查 alert_history 6 条 ok 状态
  - [ ] 2.6 `k6-auth.sh`：本 story 用 `/api/v1/audit-logs?limit=1` 替代（见 AC-2 K6 调整说明）
  - [ ] 2.7 校验：每个子脚本独立可运行（`bash kN-*.sh` 直接执行不依赖 run-all.sh）；首行注释含 `# K<n>: <name> | passing-criteria: <one-line>`

- [ ] **Task 3：临时 PoC 端点 `/api/v1/_poc/*`（仅 dev/poc 模式）**（AC: 2）
  - [ ] 3.1 在 `internal/handler/_poc/` 落 3 个 handler：admin-api-test / sqlexec-test / cron-trigger（前两个供 K2/K3 用，第三个供未来手动触发 cron job 用）
  - [ ] 3.2 路由注册：`if cfg.Mode != "prod" { v1.POST("/_poc/admin-api-test", ...) }`；prod 模式整个 `_poc` group **不注册**（不是 401，是直接 404 — 防止泄露端点存在）
  - [ ] 3.3 单测：覆盖 prod 模式不注册的回归用例（`go test ./internal/server/...` 检查 router 内不存在 `/_poc/*` 路由）

- [ ] **Task 4：run-all.sh 入口 + 串联**（AC: 1, 4）
  - [ ] 4.1 `run-all.sh` 主流程：(a) source lib/*.sh (b) load_poc_env (c) init_result $(date -u +%Y%m%d) (d) for k in k1-k6: bash k$k.sh && append_k_row PASS || (append_k_row FAIL + write_failure_log + exit 1) (e) finalize_result pass
  - [ ] 4.2 `lib/result.sh` 的 `write_failure_log`：把失败信息 append 到 `docs/bmad/architecture/architecture-ops-site-20260602/poc-failure-log.md`
  - [ ] 4.3 校验：手动制造一个 K1 失败（改 ops-site 一张表字段类型）→ 跑 run-all.sh → 期望 K1 FAIL + result.md 标 🔴 + poc-failure-log.md 多一段；事后回滚

- [ ] **Task 5：poc-result.md / poc-failure-log.md 模板初始化**（AC: 3, 4）
  - [ ] 5.1 创建 `docs/bmad/architecture/architecture-ops-site-20260602/poc-result.md.template`（lib/result.sh 用它做 sed 模板）
  - [ ] 5.2 创建 `docs/bmad/architecture/architecture-ops-site-20260602/poc-failure-log.md`（首日为空文件 + 顶部说明段「W0 PoC 失败登记，按 chb 决策树仅追加不删除」）
  - [ ] 5.3 把这两个文件 commit 到 git（poc-result.md.template 与 poc-failure-log.md 都进；具体 poc-result-YYYYMMDD.md 跑出来的实例也进 git，作为审计资产）

- [ ] **Task 6：runbook + finalize-epic-0.sh**（AC: 5, 6）
  - [ ] 6.1 写 `ops-site/scripts/poc/README.md`，按 AC-5 4 步 runbook + 常见问题段
  - [ ] 6.2 写 `ops-site/scripts/finalize-epic-0.sh`，按 AC-6 6 步校验 + 状态联动；不自动 git commit
  - [ ] 6.3 写 `ops-site/scripts/precheck-w1.sh`（AC-4 落地手段 #2），后续 Story 1.1 接入

- [ ] **Task 7：反向自验证（元层质量）**（AC: 7）
  - [ ] 7.1 dev-story 阶段 dev 跑 K1/K4/K5 三种反向用例 → 期望全 FAIL → 回滚故障 → 重跑 → 期望全 PASS
  - [ ] 7.2 反向用例不写进 PoC 主流程脚本，只在 Completion Notes 落一行执行记录

- [ ] **Task 8：sprint-status / epic-0 完成态联动**（AC: 6）
  - [ ] 8.1 `finalize-epic-0.sh` 跑通后：sprint-status.yaml 中 `0-9-w0-poc-signoff: done` + `epic-0: done`
  - [ ] 8.2 提示 chb 跑 `/bmad:retrospective epic-0` 进入 BMAD 决策树 Phase 6 收尾

## Dev Notes

### 架构守则（必须遵守）

- **本 story 是 Epic 0 收官 — 不引入新功能、不改 Story 0.1-0.8 任何已落代码签名**：本 story 只落"验证脚本"+"sign-off 模板"+"epic 收尾联动"，任何"顺手再加一个 endpoint"或"修一下 cron 实现"的诉求 → 拉到对应 story 反开做修复，不在本 story 越界 [Source: epics.md#Story-0.9 + ops-site/CLAUDE.md "渐进交付"]
- **stop-the-line 是物理约束不是建议**：run-all.sh 任一 K 失败 `exit 1`；precheck-w1.sh 在 W1 启动前必检 — chb 自己若手动跳过这两个闸门，是个人决策、风险自担；脚本层面没有"--force 跳过"参数 [Source: PRD §11.4 R-Major-2]
- **PoC 临时端点 `/api/v1/_poc/*` 仅 dev/poc 模式注册**：prod 模式直接不注册（404，不是 401，避免端点存在性泄露）；与 ops-site CLAUDE.md「prod 模式 fail-closed」一致
- **K6 endpoint 暂代说明写入 Dev Notes 而非主流程**：W2 epic 1 完成 portal-links 后由 dev 把 k6 脚本一行 sed 切回 — 不算回归
- **PoC 脚本 bash 兼容性**：macOS 默认 bash 3.2 不支持关联数组等 4+ 特性；本 story 限制只用 bash 3.2 兼容语法（无 `declare -A` / 无 `${var,,}` lowercase / 无 `mapfile`）；这是为了让 chb 不必额外装 brew bash 就能跑

### W0 PoC 6 项 KPI 速查（本 story 权威源）

| KPI | 项目 | 实测脚本 | 通过判据 | 依赖 story |
|---|---|---|---|---|
| K1 | schema 漂移检测 | `k1-schema-assert.sh` | 0 项 diff | 0.2 + 0.3 |
| K2 | admin API 端到端 | `k2-admin-api.sh` | 3 次成功 + 单次 < 3s | 0.4 |
| K3 | SqlExecAPI 端到端 | `k3-sqlexec.sh` | 4 模板全成功 + 错误率 0 | 0.3 |
| K4 | cron 框架 | `k4-cron.sh` | 5/5 成功 + OnError 不触发 | 0.5 |
| K5 | 告警通道 | `k5-alert.sh` | 3 通道收 + dedup 生效 | 0.7 |
| K6 | 鉴权链路 | `k6-auth.sh` | 200 + audit actor 正确 | 0.6 + 0.8 |

### Epic 0 → Epic 1 闸门

```
[Story 0.1-0.8 全 done]
        │
        ▼
[chb 跑 run-all.sh]
        │
        ├─ 全绿 → result.md 标 🟢 → chb 签字 → finalize-epic-0.sh → epic-0=done
        │                                                            │
        │                                                            ▼
        │                                                   [W1 epic 1 启动允许]
        │
        └─ 任一失败 → exit 1 → poc-failure-log append → STOP-THE-LINE
                                                            │
                                                            ▼
                                                   [回到失败 K 对应的 story 修；不允许跳过]
```

### 反向自验证清单（Task 7 用）

| 反向用例 | 故意制造 | 期望脚本反应 | 回滚步骤 |
|---|---|---|---|
| K1 反向 | 改 ops-site `cron_run_history` 表 `status` 字段类型为 INT | k1 FAIL + 写 failure log | `git checkout migrations/` |
| K4 反向 | dummytick.Run 改 `return errors.New("test")` | k4 FAIL + alert_history 落 cron-fail:dummy_tick | git checkout dummytick |
| K5 反向 | 钉钉 webhook URL 故意改错 | k5 部分 FAIL（其他通道仍跑） + result.md 🔴 | secret_store 重灌 |

### 测试标准

- **本 story 不要求传统 Go 单测**（核心产物是 bash 脚本）；用 bash 反向自验证 3 用例（AC-7）替代
- 脚本语法：`shellcheck ops-site/scripts/poc/**/*.sh`（如 chb 本机有 shellcheck）应 0 警告；CI 不强制装 shellcheck，本地有就跑
- 集成冒烟：dev-story 阶段必须实测「全绿一次 + K1 反向一次 + 回滚后再全绿一次」三轮，落到 Completion Notes

### Project Structure Notes

- 本 story 新增 / 修改文件清单（落到 dev-story File List）：
  - 新增：`ops-site/scripts/poc/run-all.sh` + 6 子脚本 + 3 lib + `.env.poc.example` + `README.md`
  - 新增：`ops-site/scripts/finalize-epic-0.sh` + `precheck-w1.sh`
  - 新增：`docs/bmad/architecture/architecture-ops-site-20260602/poc-result.md.template` + `poc-failure-log.md`
  - 新增：`internal/handler/_poc/{admin_api_test.go, sqlexec_test.go}`（仅 dev/poc 模式注册）
  - 修改：`docs/bmad/sprint-status.yaml`（finalize-epic-0.sh 自动改）
- **不**修改 Story 0.1-0.8 任何已落代码（rigid scope）

### References

- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#W0-PoC-Pass-Criteria — K1-K6 表 + 通过判据]
- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-0.9 — 3 组 Given/When/Then 原文]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#11.4 — R-Major-2 stop-the-line 决策]
- [Source: docs/bmad/prd/prd-ops-site-20260602/addendum.md#risk-register — 8 项风险登记 + mitigation 落点]
- [Source: docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md#AC-3 — K1 schema-assert 日志格式]
- [Source: docs/bmad/stories-ops-site-20260602/0-3-sqlexec-readonly-client.md#AC-3 — K3 4 个 SQL 模板列表]
- [Source: docs/bmad/stories-ops-site-20260602/0-4-adminclient-and-secret-store.md#AC-4 — K2 audit 三联落地]
- [Source: docs/bmad/stories-ops-site-20260602/0-5-cron-scheduler-and-runs-view.md#AC-8 — K4 dummy_tick 5 分钟集成冒烟]
- [Source: docs/bmad/stories-ops-site-20260602/0-7-alert-dispatcher-and-config.md#AC-7 — K5 3 通道 + dedup 集成冒烟]
- [Source: docs/bmad/stories-ops-site-20260602/0-8-auth-pipeline-and-frontend-shell.md#AC-5 — K6 端到端冒烟]
- [Source: ops-site/CLAUDE.md — prod 模式 fail-closed + 渐进交付原则]

## Dev Agent Record

### Agent Model Used

claude-opus-4-7

### Debug Log References

（dev-story 阶段填入：本 story bash 脚本调试过程的关键 log 行）

### Completion Notes List

（dev-story 阶段填入：3 轮反向自验证实测结果 + chb 首次签字时间 + epic-0 收尾时间）

### File List

（dev-story 阶段填入：本 story 创建/修改的文件清单）
