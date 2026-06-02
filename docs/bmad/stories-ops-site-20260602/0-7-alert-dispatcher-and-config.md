---
storyKey: 0-7-alert-dispatcher-and-config
epic: 0
story: 7
title: 告警通道分发器与告警配置页
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-0.7
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/prd/prd-ops-site-20260602/addendum.md
  - ops-site/CLAUDE.md
  - docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md
  - docs/bmad/stories-ops-site-20260602/0-4-adminclient-and-secret-store.md
  - docs/bmad/stories-ops-site-20260602/0-5-cron-scheduler-and-runs-view.md
  - docs/bmad/stories-ops-site-20260602/0-6-audit-api-and-page.md
  - common/email.go
---

# Story 0.7: 告警通道分发器与告警配置页

Status: ready-for-dev

<!-- Validation 可选；建议进 dev-story 前用 validate-create-story 跑一遍质量检查。 -->

## Story

As a **运维成员**，
I want 一个支持钉钉 / 邮件 / webhook 三种通道 + **兜底邮件**（fallback_email）的告警分发器（`internal/alert/dispatcher.go` 提供 `Send(ctx, Event) error` 唯一入口；抖动期默认 15 min 去重；单次失败不重试；落 alert_history；secret 走 secret_store；替换 Story 0.5 留下的 alert stub）+ 后端 alert_rule CRUD API + 前端 `/alert-config` 页（多选 channels、配置阈值、配置抖动期、secret 字段仅显示掩码），
so that 错误趋势 / 余额预警 / cron 失败 / 月度自检失败 4 类告警源共用同一通道（FR-22）；R5 月度自检失败有独立兜底邮件保障（不参与 dedup、绕过 channels 选择）；W0 PoC K5（3 通道各发 1 次 + history 落库 + dedup 生效）由本 story 兑现；Story 0.5 cron OnError 钩子的 stub 由本 story 接入完整实现，签名零变更。

## Acceptance Criteria

> 复刻自 `epics.md#Story-0.7`（4 组 Given/When/Then），并按 PRD §4.7 FR-22 字段定义 + architecture §告警分发 `alert.Event` 结构 + UX-DR12 + Story 0.5 stub 替换路径 + W0 PoC K5 拆得更细。每条都已映射到下方 Tasks。

1. **AC-1（dispatcher.Send 主入口 + Event 结构严格匹配 architecture）**
   - **Given** `ops-site/internal/alert/` 包提供 `Send(ctx context.Context, event Event) error` 唯一对外入口
   - **When** 上层（cron OnError / probe handler / balance threshold / selfcheck）调用
   - **Then** `Event` 字段严格按 architecture §告警分发 [Source: architecture.md L739-748]：
     - `RuleID string`（告警规则名或 cron job 名，例 `channel_disabled_auto` / `cron-fail:dummy_tick`；用于 alert_history.rule_id 反查 alert_rule）
     - `DedupKey string`（去重键，例 `fmt.Sprintf("rule:%s:channel:%d", ruleID, channelID)`；空字符串 → 自动生成 `<RuleID>:<MD5(Title+Body)>` 兜底，避免上层忘传）
     - `Severity Severity`（enum `info` / `warn` / `error`；前端按 severity 显示徽章颜色；与告警通道选择无关）
     - `Channels []string`（**多通道**列表 — 注意与架构示例字段名 `Channel: "default"` 的偏差：本 story 校准为复数 `Channels`，匹配 epics §0.7 AC-3「钉钉 + 邮件 + webhook 三个通道各发 1 条」与 PRD §4.7 FR-22「alert_rule 支持 channels 列表」；架构里的 `Channel` 是早期单通道草稿，本 story 升级为多通道；下方 Dev Notes 「与架构 alert.Event 字段差异说明」同步记录）
     - `Title string` + `Body string`（必填；为空 → `ErrEventTitleRequired` / `ErrEventBodyRequired`）
   - **And** Send 内部串行流程：(a) **dedup 检查**：查 alert_history 最近 `dedup_window_sec`（默认 900s = 15min）内是否有 `dedup_key=event.DedupKey` 且 `ok=true` 的记录 — 有 → **跳过实际发送但仍写一条 history**（`ok=false` + `err_msg="suppressed by dedup window"`），返回 nil (b) **派发**：按 `event.Channels` 列表逐个调用 `channel_<name>.Send(ctx, event)` (c) **history 落库**：每个通道一条 history 行（一次 Send 可能落 N 条 history，N=len(channels)），含 `ok bool` + `err_msg`
   - **And** 单通道发送失败 → alert_history 落 `ok=false` + `err_msg=err.Error()`；**不重试**（FR-22 强约束「不重试以避免风暴」）；**不**因为某通道失败就阻止其他通道发送（dispatcher 内 for 循环 catch error 并继续）
   - **And** Send 返回值规则：所有通道全部成功 → `nil`；任一通道失败 → 返回 `ErrPartialFailure` 包装失败列表；全部失败 → 返回 `ErrAllChannelsFailed` 包装最后一个错误（这两个 sentinel 让上层 cron OnError / probe handler 可以 `errors.Is` 决定是否再触发"告警通道宕机"次级告警）

2. **AC-2（3 通道适配器 + 兜底邮件独立配置）**
   - **Given** `internal/alert/channel_<name>.go` 4 个文件
   - **When** dispatcher 派发到具体通道
   - **Then** 4 个通道适配器：
     - `channel_dingtalk.go`：实现 `Channel` 接口；`Send(ctx, event)` POST 钉钉 webhook，body 按钉钉机器人 Markdown 模板（`{"msgtype":"markdown","markdown":{"title":event.Title,"text":event.Body}}`，**不**支持 @ all 因为非必需）；webhook URL 与 secret 来自 `secret_store`（key=`alert.dingtalk.webhook_url` 与 `alert.dingtalk.secret`，按 [钉钉签名算法](https://open.dingtalk.com/document/robots/customize-robot-security-settings) 计算签名拼到 URL `&timestamp=<ts>&sign=<sign>`）
     - `channel_email.go`：**主邮件 + fallback_email 共用同一文件**；通过参数 `useFallback bool` 区分使用哪一组 SMTP 配置（主：`alert.smtp.host` / `alert.smtp.user` / `alert.smtp.pass` / `alert.smtp.from`；兜底：`alert.smtp_fallback.host` / `...`）；实现优先**复用主站 `common.SendEmail`**（[Source: common/email.go L36]）— 直接 `import "github.com/QuantumNous/new-api/common"` 调，但**不**复用主站 SMTP 全局变量（`common.SMTPServer` 等是主站 system_setting）— 通过 ops-site 自己的 secret_store 临时设值再调用，或者写一个轻量 wrapper `internal/alert/smtp.go` 直接调 `net/smtp` 不依赖主站 — 由 dev-story 阶段评估两种方案后选定，**优先轻量 wrapper**（避免 ops-site 与主站 system_setting 全局状态耦合）
     - `channel_webhook.go`：通用 webhook；POST `alert.webhook.url`（不带 secret，秘密信息走 URL token 或 Header `Authorization: <secret>`）；body = `{"rule_id": ..., "severity": ..., "title": ..., "body": ..., "ts": ...}` JSON
     - **registry.go**：实现 `Channel` 接口注册 — `dingtalk` / `email` / `webhook` / `fallback_email` 4 个 name；`fallback_email` 路由到 `channel_email.go` 的 `useFallback=true` 路径
   - **And** 兜底邮件**独立配置**：env 与 secret_store 都用单独 namespace（`alert.smtp_fallback.*`）；与主邮件**绝不**共享凭据，避免主邮件 SMTP 出问题时兜底也跟着挂；且兜底邮件**不**参与 dedup（架构 §750-751 + epics §0.7 AC-3）— dispatcher 在 dedup 检查前先判断 `event.Channels` 中是否含 `fallback_email`，含则**跳过 dedup**直接发送
   - **And** 通道实现错误隔离：每个 channel 内部 `defer recover` 兜住 panic 转 error；通道 timeout 5s（HTTP / SMTP 都按 5s 上限）；timeout / 5xx → 直接返回 error，不重试

3. **AC-3（替换 Story 0.5 alert stub，签名零变更 + cron OnError 钩子真正激活）**
   - **Given** Story 0.5 已落 `internal/alert/stub.go`，对外仅暴露 `Send(ctx, channels, payload, dedup_key)` 类似的桩签名
   - **When** 本 story 实现完整 dispatcher
   - **Then** 删除 `stub.go`、新增 `dispatcher.go` 等实现文件；**对外签名升级为 `Send(ctx, Event) error`**（更结构化，Event 替换原 4 个零散参数）；同时**保留**一个 `legacy.go` 文件提供向下兼容包装函数 `func SendLegacy(ctx, channels []string, payload string, dedupKey string) error { return Send(ctx, Event{Channels: channels, Body: payload, DedupKey: dedupKey, Title: "alert", Severity: SeverityWarn}) }`，让 Story 0.5 cron 包**最多改一行**（从 `alert.Send(...)` 改 `alert.SendLegacy(...)`，或者直接迁移为新签名 — 二选一由 dev-story 决定，但**回归测试** Story 0.5 cron 用例必须全部通过）
   - **And** Story 0.5 `AlertOnConsecutiveFailures(n)` 钩子内部调用 alert.Send 路径自动激活 — 钩子代码不需要修改（参数名都是 `dedupKey="cron-fail:<jobName>"`、`channels` 来自 `alerter.DefaultChannels()`），完整 dispatcher 接入后跳过 stderr 输出、走真实通道
   - **And** 新增 `func DefaultChannels(ctx) []string`：从 `system_config(key='alert.default_channels')` 读，默认 `["dingtalk"]`（FR-22 「优先钉钉」）；env `OPS_SITE_ALERT_DEFAULT_CHANNELS` 可覆盖（CSV）；启动期 bootstrap 灌一次（与 Story 0.4 admin token bootstrap 同模式）

4. **AC-4（R5 月度自检 cron 失败走兜底邮件，绕过 channels 选择）**
   - **Given** R5 月度自检 cron job 名 `selfcheck.monthly`（W7 Story 7.2 落地，本 story 不实现 job 本身，仅约定接入路径）
   - **When** 该 job 失败（`AlertOnConsecutiveFailures(1)` 触发，注意自检 job 阈值改为 1 立即告警）
   - **Then** 钩子调用 `alert.Send(ctx, Event{Channels: []string{"fallback_email"}, ...})` — `fallback_email` 这一通道名在 dispatcher 内被识别为「绕过 dedup + 走独立 SMTP」（AC-2 已约定）
   - **And** 通用 cron OnError 钩子的 channels 默认值 `["dingtalk"]` **不**包含 `fallback_email`；只有 selfcheck.monthly 这一 job 在自己的 JobSpec.OnError 里显式指定 `cron.AlertOnFailure(1, alert.WithChannels([]string{"fallback_email"}))`（W7 Story 7.2 落地时这样写；本 story 提供 `WithChannels` option 让 W7 复用）
   - **And** 主告警通道全部宕机的次级告警路径**不**在本 story 落地（架构 §751「+主告警通道宕机使用」是 V2 范围；本 story 仅落「R5 自检失败」这一个 fallback_email 触发场景）

5. **AC-5（alert_rule CRUD：后端 4 个 endpoint + 前端 `/alert-config` 页）**
   - **Given** Story 0.2 已落 `alert_rule` 表（字段：name / enabled / kind / params / channels / dedup_window_sec [Source: 0-2-opsdb-init-and-schema-assert.md AC-5 「12 表字段最小骨架」]）
   - **When** 前端通过 `GET/POST/PUT/DELETE /api/alert-rules` 操作
   - **Then** 4 个 endpoint：
     - `GET /api/alert-rules?enabled=&kind=` → `{success, data: {items, total}}`，items 含每条 rule 全部字段；channels 字段以 `[]string` 形式返回（DB 中是 JSON TEXT，handler 反序列化）
     - `POST /api/alert-rules` body = `{name, kind, params, channels, dedup_window_sec, enabled}`，校验 channels 列表内每个 name 都是 `dingtalk|email|webhook|fallback_email` 之一
     - `PUT /api/alert-rules/:id` 同上 body，update by id
     - `DELETE /api/alert-rules/:id` 软删（`enabled=false`）— **不**走硬删（W2/W3 各业务 epic 触发告警时按 `enabled=true` 过滤；硬删丢失 audit 反查上下文）
   - **And** **每次 POST/PUT/DELETE** 必先调 `auditor.Write(ctx, audit.Entry{Actor: UserActor(uid), Action: "alert_rule.<verb>", ObjectType: "alert_rule", ObjectID: <id>, Before: <旧>, After: <新>})` — 兑现铁律 4 + Story 0.6 audit-first 强约束；audit 失败 → 返回 audit_failed 错误，alert_rule 不修改
   - **And** **secret 字段不入 alert_rule.params**（NFR-S）：channels 配置中 `dingtalk` webhook URL / SMTP 密码这类 secret 都通过 secret_store 存（前端通过单独的 `secret-store` 管理页 — Story 0.4 范围，本 story 不实现 — 引导用户去那个页面配置）；alert_rule.params 仅存非 secret 的阈值（如错误窗口、阈值、对哪个 object_type 触发）
   - **And** 前端 `/alert-config` 页面（`web/src/routes/alert-config/index.tsx` — sidebar 之外的运维子页，URL 直达，与 `/cron-status` / `/audit` 同级 — 这 3 个运维页统一走 `_admin` 命名空间还是顶层路由，由 dev-story 阶段对齐 architecture §1181 `routes/_admin/alert.tsx` 决定，**优先 `/_admin/` 前缀**保持架构一致）：
     - 表格视图：列 = name / enabled / kind / channels（badge 列表）/ dedup_window / 操作（编辑/删除）
     - 编辑抽屉：name / kind 下拉 / params JSON 编辑器 / channels 多选（4 个通道 checkbox）/ dedup_window 数字输入；**secret 字段不渲染明文**（NFR-S）— 而是显示一行 "钉钉 webhook secret 在 secret-store 管理页配置（链接 →）"
     - 沿用 Story 0.5 已建立的 sidebar+topbar+main 三段布局 + 设计 token（UX-DR12）

6. **AC-6（不可绕过强约束：所有 alert 触发点必走 dispatcher.Send）**
   - **Given** ops-site 仓库
   - **When** 执行 grep 静态扫描 `bash scripts/check_alert_dispatcher_only.sh`
   - **Then** 命中以下任一项即非 0 退出（fail-fast）：
     1. 任何 `.go` 文件（除 `internal/alert/` 自身）出现直接 `import "net/smtp"` 或 `smtp.SendMail(`（绕过 dispatcher 直接发邮件）
     2. 任何 `.go` 文件（除 `internal/alert/`）出现对钉钉 webhook URL 域名（`oapi.dingtalk.com`）的 hardcoded 字符串
     3. 任何 `.go` 文件出现 `http.Post("https://...alert..."` / `http.Post("https://...webhook..."` 这类直拼 alert webhook 调用（除 `internal/alert/channel_webhook.go` 之外）
   - **And** 脚本接进 `ops-site/scripts/build.sh` 顶端，与 Story 0.2 `check_no_automigrate.sh`、Story 0.6 `check_audit_first.sh` 共同形成 release 前置检查
   - **And** 脚本同时检查 alert_rule.params 字段中**不**含 `webhook_url` / `smtp_pass` / `secret` 这类敏感 key（启动期可选审计：服务启动后跑一次 `SELECT params FROM alert_rule` 扫描，命中 → 启动 fail-fast 提示运维通过 secret-store 配置而非 alert_rule.params）

7. **AC-7（W0 PoC K5 单测 + 集成冒烟）**
   - **Given** `internal/alert/dispatcher_test.go` 与 `channel_*_test.go`
   - **When** `cd ops-site && go test -race ./internal/alert/...`
   - **Then** 至少 8 个测试用例：
     1. **happy path 钉钉**：mock httptest 起钉钉 webhook 端，dispatcher.Send → mock 收到 POST + body 是 markdown 模板 + alert_history 落 1 条 ok=true
     2. **happy path 邮件**：mock SMTP server（用 `github.com/mhale/smtpd` 或 `httptest` 风格的内存 SMTP — 但 SMTP 没有标准 testserver；用 net.Listen 起一个最小 SMTP 协议响应，或者**直接用 mock interface** 把 `channel_email` 内的 `smtpDial` 抽成接口然后 mock — 推荐后者）→ history 落 1 条
     3. **happy path webhook**：mock httptest 端，验证 body JSON
     4. **dedup 命中**：连续 2 次相同 dedupKey → 第 2 次 history 落 `ok=false` + `err_msg="suppressed by dedup window"`，mock httptest 端**只**收到 1 次 POST
     5. **fallback_email 跳过 dedup**：连续 2 次相同 dedupKey + Channels=`["fallback_email"]` → 两次都实际发送 + 两次都收到 SMTP / 都落 `ok=true`
     6. **partial failure**：3 通道发送，钉钉 mock 200 + 邮件 mock 拒连 + webhook 200 → Send 返回 `ErrPartialFailure` + history 落 3 条（2 ok / 1 fail）
     7. **all fail**：3 通道全 mock 拒连 → Send 返回 `ErrAllChannelsFailed`
     8. **替换 stub 回归**：导入 Story 0.5 cron 包，跑 `go test ./internal/cron/...` → 所有用例不修改一行测试代码全过（验证 AC-3 签名零变更）
   - **And** 集成冒烟（W0 PoC K5，落到 dev-story Completion Notes）：本机配 `alert.dingtalk.webhook_url` 指向 chb 钉钉测试群机器人 + `alert.smtp.*` 指向 chb 测试邮箱 + `alert.webhook.url` 指向 RequestBin → 调 dispatcher.Send 一次 channels=["dingtalk","email","webhook"] → 三个目标都收到 + alert_history 落 3 条 ok=true → K5 通过

8. **AC-8（env / config / .env.example 增量 + secret-store 启动期 bootstrap 引导）**
   - **Given** ops-site `.env.example` + `internal/config/config.go`
   - **When** 接入本 story
   - **Then** `.env.example` 追加 9 行（kebab-case 区块标题，参照已有风格）：
     ```
     # alert dispatcher (story 0.7)
     OPS_SITE_ALERT_DEFAULT_CHANNELS=dingtalk
     OPS_SITE_ALERT_DEDUP_WINDOW_SEC=900
     OPS_SITE_ALERT_TIMEOUT_SEC=5
     # 兜底邮件（独立 SMTP，不与主邮件共享）
     OPS_SITE_ALERT_FALLBACK_SMTP_HOST=
     OPS_SITE_ALERT_FALLBACK_SMTP_PORT=587
     OPS_SITE_ALERT_FALLBACK_SMTP_USER=
     # 钉钉 / 主 SMTP / webhook 凭据走 secret-store，禁止写在 .env
     ```
   - **And** `internal/config/config.go` 强类型 struct 增加 `Alert` 子结构（DefaultChannels / DedupWindowSec / TimeoutSec / FallbackSMTPHost / FallbackSMTPPort / FallbackSMTPUser）；启动期校验 `DedupWindowSec > 0`、`TimeoutSec > 0`；prod 模式额外校验 `FallbackSMTPHost != ""`（兜底邮件是 R5 月度自检的最后保险，缺失 → fail-fast）
   - **And** 启动期日志多 1 行：`[alert] dispatcher ready (default_channels=[dingtalk], dedup_window=15min, fallback_smtp=<host or N/A>)` — 在 Story 0.5 的 `[cron] scheduler started` 之前打（因为 cron OnError 钩子依赖 alert，必须先 init）；总启动日志现在 6 行：`config loaded` → `opsdb opened` → `schema-assert` → `alert dispatcher ready` → `cron started` → `router ready` → `listening on :3001`
   - **And** secret-store bootstrap 引导：dev-story 阶段添加 `cmd/ops-site bootstrap-alert-secrets` cobra 子命令（与 Story 0.3 bootstrap-sql-templates 同模式），从 env 一次性灌 `alert.dingtalk.webhook_url` / `alert.dingtalk.secret` / `alert.smtp.*` / `alert.webhook.url` 到 secret_store 表；引导命令成功后输出一行 `bootstrap-alert-secrets: created=<n>, updated=<m>`

## Tasks / Subtasks

> 每条任务标注覆盖的 AC 编号；完成顺序按列表执行；任一 task 编译失败必须先修再进下一项。

- [ ] **Task 1：alert 包骨架 + Event / Severity / Channel 接口**（AC: 1, 2）
  - [ ] 1.1 在 `ops-site/internal/alert/` 下新增 8 个文件：`types.go`（Event / Severity / Channel 接口 / sentinel errors） / `dispatcher.go`（Send 入口 + dedup） / `dedup.go`（独立抖动期判断函数） / `channel_dingtalk.go` / `channel_email.go`（主 + fallback 共用） / `channel_webhook.go` / `registry.go`（by name 派发） / `legacy.go`（向下兼容 SendLegacy 包装）
  - [ ] 1.2 `types.go` 定义 `Event` 严格按 AC-1（`RuleID` / `DedupKey` / `Severity` / `Channels []string` / `Title` / `Body`）；`Severity` 是 string-typed enum（`info|warn|error`）；`Channel` 是接口 `Send(ctx, event Event) error`；sentinel errors `ErrEventTitleRequired` / `ErrEventBodyRequired` / `ErrPartialFailure` / `ErrAllChannelsFailed` / `ErrChannelNotRegistered`
  - [ ] 1.3 `dispatcher.go` 实现 `Send(ctx, event)`：(a) 校验 Event 必填字段 (b) DedupKey 为空时自动生成 `<RuleID>:<MD5(Title+Body)>` (c) 调 `dedup.IsSuppressed(ctx, db, event.DedupKey, dedupWindowSec)` 检查 — 若 channels 含 `fallback_email` 跳过 dedup (d) 派发：for each channel name → registry.Get(name) → channel.Send(ctx, event) → 落 alert_history (e) 汇总返回值
  - [ ] 1.4 `dedup.go` 实现 `IsSuppressed(ctx, db, dedupKey, windowSec) (bool, error)`：`SELECT count(*) FROM alert_history WHERE dedup_key = ? AND ts > now() - ? AND ok = true`，>0 → suppressed
  - [ ] 1.5 校验：`cd ops-site && go build ./internal/alert/...` 通过；`go vet ./internal/alert/...` 全绿

- [ ] **Task 2：3 通道适配器实现**（AC: 2）
  - [ ] 2.1 `channel_dingtalk.go`：`type DingtalkChannel struct { httpClient *http.Client; secret func() (url, sign string, err error) }` — secret 是 lazy 闭包，每次 Send 重新从 secret_store 读（避免重启服务才能换 webhook URL）；Send 内拼 markdown body + 加签 timestamp/sign + POST + 5s timeout
  - [ ] 2.2 `channel_email.go`：把 SMTP 调用抽成 `type smtpDialer interface { Dial(addr, user, pass string) (smtpConn, error) }` + `type smtpConn interface { Mail(...); Rcpt(...); Data() (io.WriteCloser, error); Close() error }`，便于 Task 7 mock；默认实现 `realSMTPDialer` 用 `net/smtp`；Send 路径根据 `useFallback` 标记选 main 或 fallback 配置；不复用 main 站 `common.SMTPServer` 全局变量（避免耦合）
  - [ ] 2.3 `channel_webhook.go`：构造 JSON body（参考 AC-2 字段清单）+ Header `Content-Type: application/json` + Header `Authorization: <secret>`（如配置） + POST + 5s timeout
  - [ ] 2.4 `registry.go`：导出 `func Register(name string, ch Channel)` + `func Get(name string) (Channel, bool)`；启动期由 dispatcher 主动注册 `dingtalk` / `email`（main） / `webhook` / `fallback_email`（同 email 但 useFallback=true）
  - [ ] 2.5 校验：`cd ops-site && go build ./internal/alert/...` 通过

- [ ] **Task 3：alert_history repo + 落库逻辑**（AC: 1, 4）
  - [ ] 3.1 在 `ops-site/internal/repo/opsdb/alert_history.go` 增加 `func InsertAlertHistory(ctx, db, row AlertHistoryRow) error`、`func CountSuppressedDedupKey(ctx, db, dedupKey, windowSec int) (int64, error)`（不修改 Story 0.2 留下的 model；仅增 repo 函数）
  - [ ] 3.2 dispatcher.Send 内调 `InsertAlertHistory` 落每通道一行（fields: rule_id / ts / channel / payload / ok / err_msg / dedup_key — 与 Story 0.2 schema 字段对齐）
  - [ ] 3.3 校验：单测 `repo/opsdb/alert_history_test.go` 用 in-memory SQLite，覆盖 INSERT / Count 两个函数

- [ ] **Task 4：legacy.go + 替换 Story 0.5 alert stub + cron 钩子激活**（AC: 3, 4）
  - [ ] 4.1 `legacy.go` 实现 `func SendLegacy(ctx, channels []string, payload string, dedupKey string) error`，内部调 `Send(ctx, Event{...})`
  - [ ] 4.2 删除 Story 0.5 留下的 `internal/alert/stub.go`（如果存在 — 视 0.5 dev-story 实际落地形态）；如 0.5 dev 直接用了 `Send(ctx, channels, payload, dedup_key)` 旧签名，改成 `SendLegacy` 一行；如 0.5 已用 Event 新签名，跳过此步
  - [ ] 4.3 验证 cron 包回归：`cd ops-site && go test ./internal/cron/...` 全过（Story 0.5 的 7 个用例 + AlertOnConsecutiveFailures 钩子用例）
  - [ ] 4.4 新增 `alert.WithChannels(channels []string)` option（用于 Story 0.5 cron OnError 自定义 channels），实现 `cron.AlertOnFailure(n int, opts ...alert.Option)`（Story 0.5 现有 `AlertOnConsecutiveFailures(n)` 升级，加 ...opts；本 story 在 cron 包加这个新签名，**保留**旧签名向下兼容；Story 0.5 dev-story 完成后 chb 显式 sign-off 是否替换为新签名）

- [ ] **Task 5：handler + service + repo 三层 — alert_rule CRUD**（AC: 5）
  - [ ] 5.1 `internal/repo/opsdb/alert_rule.go` 实现 `List(ctx, filter) ([]AlertRule, total, error)` / `Create(ctx, rule) (id int64, error)` / `Update(ctx, id, fields) error` / `SoftDelete(ctx, id) error`
  - [ ] 5.2 `internal/service/alert_rule/service.go` 串 audit-first 三联：每个写操作（Create/Update/SoftDelete）都先 `auditor.Write(ctx, Entry{...})` 再调 repo；audit 失败 → 不修改 alert_rule 直接返回 error
  - [ ] 5.3 `internal/handler/alert_rule/list.go` / `create.go` / `update.go` / `delete.go` 4 个 handler；request DTO + 参数校验（channels 必须 `dingtalk|email|webhook|fallback_email` 之一，否则 400 `param_invalid`）
  - [ ] 5.4 `cmd/ops-site/main.go` wire：`server.NewRouter` 内注册 `apiRouter.GET/POST/PUT/DELETE("/alert-rules"...)` 4 条路由
  - [ ] 5.5 校验：`go test ./internal/service/alert_rule/...` 与 `go test ./internal/handler/alert_rule/...` 全过

- [ ] **Task 6：前端 `/alert-config` 页面**（AC: 5）
  - [ ] 6.1 创建 `web/src/routes/_admin/alert-config/index.tsx`（与 architecture L1181 `routes/_admin/alert.tsx` 对齐；优先 `_admin` 命名空间）；如 Story 0.5 与 0.6 已用顶层路由，则同步用顶层路由 — dev-story 阶段对齐三个运维页路由风格
  - [ ] 6.2 表格视图：用 `@tanstack/react-table` 或简单 `<table>` 渲染 — 列 = name / enabled toggle / kind / channels（用 badge 渲染数组）/ dedup_window_sec / 操作列（编辑/删除按钮）
  - [ ] 6.3 编辑抽屉：复用 0.6 / 0.5 已建立的抽屉组件；表单用 react-hook-form + zod schema；channels 多选用 checkbox group（4 个 option）；secret 字段一行 readonly 提示 "钉钉 webhook secret 在 secret-store 管理页配置（链接 → /_admin/secret-store）"
  - [ ] 6.4 i18n key 加 `alert_config.*` 命名空间（前缀避免冲突）
  - [ ] 6.5 sidebar 增加入口：本 story 不修改 sidebar 主要 6 项；运维页（cron-status / audit / alert-config）通过 sidebar 底部「运维」二级栏目展开（Story 0.5 / 0.6 已加入；本 story 仅追加 1 项）
  - [ ] 6.6 校验：`cd ops-site/web && bun run typecheck && bun run lint`，访问 `/alert-config` 拉到列表 + 编辑抽屉可保存

- [ ] **Task 7：单测 + 集成冒烟（W0 PoC K5）**（AC: 7）
  - [ ] 7.1 写 `internal/alert/dispatcher_test.go`：覆盖 AC-7 的 8 个用例；用 in-memory SQLite + httptest mock 钉钉 / webhook 端 + smtpDialer interface mock 邮件
  - [ ] 7.2 写 `internal/alert/channel_dingtalk_test.go`：单独测试钉钉签名算法正确性（用钉钉官方文档样例对比签名结果）
  - [ ] 7.3 写 `internal/alert/channel_email_test.go`：mock smtpDialer，验证 main vs fallback 两套配置不串
  - [ ] 7.4 集成冒烟（手动，落到 dev-story Completion Notes）：W0 PoC K5 走 chb 真实测试群 + 真实 SMTP + RequestBin；调 dispatcher.Send 各通道各 1 次 → 三目标都收到 + alert_history 3 条 ok=true → K5 通过

- [ ] **Task 8：grep 静态扫描脚本**（AC: 6）
  - [ ] 8.1 写 `ops-site/scripts/check_alert_dispatcher_only.sh`（`set -euo pipefail`），覆盖 AC-6 三类命中：(a) 除 `internal/alert/` 之外不允许 `import "net/smtp"` (b) 不允许 hardcoded `oapi.dingtalk.com` (c) 不允许 `http.Post` 拼 alert webhook URL（除 `channel_webhook.go`）
  - [ ] 8.2 接进 `ops-site/scripts/build.sh` 与 0.2 / 0.6 检查脚本并列
  - [ ] 8.3 启动期一次性扫描：`internal/alert/bootstrap.go` 内启动期跑 `SELECT params FROM alert_rule` 检查任一 params JSON 中是否含 `webhook_url|smtp_pass|secret` 之一 key，命中 → fail-fast
  - [ ] 8.4 校验：`bash scripts/check_alert_dispatcher_only.sh` 退出 0；故意在 `internal/handler/audit/list.go` 加一行 `import "net/smtp"` 后再跑 → 退出非 0；恢复后 → 0；这一来回手动验证一次写入 Completion Notes

- [ ] **Task 9：env / config / .env.example 增量 + bootstrap-alert-secrets**（AC: 8）
  - [ ] 9.1 修改 `.env.example`：追加 9 行（按 AC-8 清单）
  - [ ] 9.2 修改 `internal/config/config.go`：增加 `Alert` 子结构 + 启动期校验
  - [ ] 9.3 修改 `cmd/ops-site/main.go`：`alert.Init(cfg, db, secretStore)` 调用插入到 `cron.Init` 之前；启动日志多 1 行 `[alert] dispatcher ready (...)`
  - [ ] 9.4 实现 `cmd/ops-site/bootstrap_alert_secrets.go` cobra 子命令：从 env 读 `OPS_SITE_BOOTSTRAP_DINGTALK_WEBHOOK_URL` / `OPS_SITE_BOOTSTRAP_DINGTALK_SECRET` / `OPS_SITE_BOOTSTRAP_SMTP_*` / `OPS_SITE_BOOTSTRAP_WEBHOOK_URL` 等，调用 `secret.Set(...)` 写入 secret_store；输出 `bootstrap-alert-secrets: created=<n>, updated=<m>`
  - [ ] 9.5 校验：`go run ./cmd/ops-site bootstrap-alert-secrets` + `sqlite3 ./data/ops.db "SELECT name FROM secret_store"` 看到 `alert.dingtalk.webhook_url` 等条目

## Dev Notes

### 架构守则（必须遵守）

- **dispatcher 是唯一发告警入口**（铁律 6 「dispatcher 兜底」）：所有 cron OnError / probe handler / balance threshold / selfcheck 触发告警**必须**调 `alert.Send`；禁止任何业务路径直接 `http.Post` 钉钉 / `smtp.SendMail` 邮件 / 直拼 webhook — Task 8 grep 静态扫描脚本兜底 [Source: ops-site/CLAUDE.md 铁律 6 + architecture.md L739-751]
- **secret 走 secret_store，禁明文进 alert_rule.params**（NFR-S）：钉钉 webhook secret / SMTP 密码 / 通用 webhook token 全部走 Story 0.4 的 secret 包；alert_rule.params 仅存非 secret 阈值；Task 8 启动期审计扫描 alert_rule.params 兜底 [Source: architecture.md#NFR-S + addendum.md L393]
- **不重试，避免风暴**（FR-22 强约束）：单通道发送失败 → 落 alert_history `ok=false` 即返回，不指数退避不轮询；上层 cron / probe 等业务自行决定是否再次触发（通过 dedup 自然合并）[Source: prd.md#FR-22]
- **fallback_email 独立 SMTP + 跳过 dedup**：仅 R5 月度自检失败使用；与主邮件凭据**绝不**共享；dispatcher 内识别 channels 含 `fallback_email` → 跳过 dedup 检查 [Source: prd.md L272 + architecture.md L750-751]
- **audit-first 兼容**（铁律 4）：alert_rule CRUD 每次写动作必先 auditor.Write；audit 失败 → 不修改 alert_rule 直接返回 — 与 Story 0.6 audit 规范严格一致 [Source: 0-6-audit-api-and-page.md AC-1]

### 与架构 alert.Event 字段差异说明

architecture §738-748 示例使用 `Channel: "default"`（单通道字符串），但 epics §0.7 AC-3 与 PRD §FR-22 都明确"alert_rule 支持 channels 列表"——存在表述偏差。本 story 以 epics + PRD 为准，校准为 `Channels []string`（多通道）。

校准理由：
1. **PRD 强约束 > architecture 示例**：PRD 是产品契约，架构样例只是参考；冲突时以 PRD 为准
2. **多通道是 V1 真实需求**：钉钉首发 + 邮件次发 + webhook 兜底是常见组合，单通道无法表达
3. **fallback_email 路由依赖多通道**：AC-4 R5 月度自检要 channels=`["fallback_email"]`，单通道无法与默认 channels 区分

architecture 示例的 `Channel: "default"` 解读为「默认走 alert_rule.channels 列表」的简写，本 story 显式化为 `Channels []string` 字段。

### Event 字段速查（本 story 权威源）

```go
// internal/alert/types.go
type Severity string
const (
    SeverityInfo  Severity = "info"
    SeverityWarn  Severity = "warn"
    SeverityError Severity = "error"
)

type Event struct {
    RuleID   string   // alert_rule.name 或 cron job 名
    DedupKey string   // 去重键；空 → auto-gen <RuleID>:<MD5(Title+Body)>
    Severity Severity // 前端徽章颜色
    Channels []string // 多通道；["fallback_email"] 跳过 dedup
    Title    string   // 必填
    Body     string   // 必填，Markdown
}

type Channel interface {
    Send(ctx context.Context, event Event) error
    Name() string
}
```

### dispatcher.Send 调用链

```
[业务调用方]
  alert.Send(ctx, Event{Channels: ["dingtalk","email"], DedupKey: "...", ...})
    │
    ▼
[1. validate Event]   → 必填字段 / channels 列表非空
    │
    ▼
[2. dedup check]      → fallback_email 跳过；否则 SELECT alert_history WHERE dedup_key=? AND ts>now-15m AND ok=true
    │   命中 → 落 ok=false err_msg="suppressed by dedup window" → return nil
    │   未命中 ↓
    ▼
[3. 派发到每个 channel]
    │   for name in event.Channels:
    │     ch = registry.Get(name)
    │     err = ch.Send(ctx, event)        // 5s timeout
    │     InsertAlertHistory(rule_id, ts, channel=name, payload=Body, ok=(err==nil), err_msg, dedup_key)
    │
    ▼
[4. 汇总返回值]
    全部成功 → nil
    部分失败 → ErrPartialFailure
    全部失败 → ErrAllChannelsFailed
```

### secret_store 用到的 keys（本 story 起步覆盖 + 留扩展位）

```
alert.dingtalk.webhook_url        # 钉钉机器人 URL（不含 timestamp/sign）
alert.dingtalk.secret             # 钉钉签名 secret
alert.smtp.host                   # 主 SMTP 服务器
alert.smtp.port
alert.smtp.user
alert.smtp.pass                   # 密码
alert.smtp.from                   # From 地址
alert.smtp_fallback.host          # 兜底 SMTP（独立）
alert.smtp_fallback.port
alert.smtp_fallback.user
alert.smtp_fallback.pass
alert.smtp_fallback.from
alert.webhook.url                 # 通用 webhook URL
alert.webhook.secret              # webhook Authorization header 值（可选）
```

### W0 PoC K5 通过判据

| 判据 | 验证手段 | 落到 |
|---|---|---|
| K5.1 钉钉发出 1 条 | chb 钉钉测试群机器人收到一条消息 | dev-story Completion Notes 截图 |
| K5.2 邮件发出 1 条 | chb 测试邮箱收到一封邮件 | 同上 |
| K5.3 webhook 发出 1 条 | RequestBin 收到一条 POST | 同上 |
| K5.4 dedup 生效 | 单测用例 4（dispatcher_test.go）pass + 集成冒烟连发 2 次相同 dedupKey 仅 1 次实际送达 | dev-story Completion Notes |
| K5.5 history 3 条 | `sqlite3 ./data/ops.db "SELECT count(*) FROM alert_history WHERE ts > datetime('now','-1 hour')"` = 3 | 同上 |

### 测试标准

- 后端：单测覆盖 ≥ 8 用例（AC-7）；in-memory SQLite + httptest + smtpDialer mock，零外部依赖
- 前端：本 story 不强制单测；E2E 走 W0 PoC K5 集成冒烟
- 集成：W0 PoC K5 由 chb 在 dev-story 阶段亲手跑一次（真实通道 + 真实目标）

### Project Structure Notes

- 与架构 §1108-1116 alert/ 目录布局一字对齐：dispatcher.go / dedup.go / channel_dingtalk.go / channel_email.go / channel_webhook.go / registry.go / *_test.go [Source: architecture.md L1108-1116]
- 与架构 §1181 `routes/_admin/alert.tsx` 对齐：本 story 用 `web/src/routes/_admin/alert-config/index.tsx`（运维子页 + URL 直达）[Source: architecture.md L1181]
- 与 0.5 / 0.6 渐进交付一致：本 story 仅落 alert 核心 + alert_rule CRUD + /alert-config 页；具体业务规则（W2 错误趋势、W3 余额预警）的 alert_rule 数据由各业务 epic 自己 INSERT，不在本 story 范围

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-0.7]（4 组 AC 原文）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#告警分发-CC-4]（alerter.Send 样例 L739-751）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#Component-Tree-internal-alert]（alert/ 目录布局 L1108-1116）
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#FR-22]（钉钉/邮件/webhook + 兜底邮件 + 不重试 L267-272）
- [Source: docs/bmad/prd/prd-ops-site-20260602/addendum.md L393, L468, L543, L578]（NFR-S secret 隔离 + 历史三元组）
- [Source: ops-site/CLAUDE.md]（10 条铁律，特别是 4 / 6 / 9）
- [Source: docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md AC-5]（alert_rule + alert_history schema）
- [Source: docs/bmad/stories-ops-site-20260602/0-4-adminclient-and-secret-store.md AC-1, AC-2]（secret 包 Set/Get + bootstrap 模式复用）
- [Source: docs/bmad/stories-ops-site-20260602/0-5-cron-scheduler-and-runs-view.md AC-2]（AlertOnConsecutiveFailures + alert stub 接入点）
- [Source: docs/bmad/stories-ops-site-20260602/0-6-audit-api-and-page.md AC-1]（auditor.Write + audit-first 强约束）
- [Source: common/email.go L36]（主站 SendEmail 函数 — 评估是否复用，**优先轻量 wrapper 不复用全局 SMTP 变量**）

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入：模型 ID + 版本）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入：实现差异 / 决策 / 后续 story 应注意的事项；含 W0 PoC K5 三通道实测截图与 dedup 实测）

### File List

（dev-story 阶段填入：本 story 创建/修改的文件清单）
