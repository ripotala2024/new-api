---
storyKey: 0-4-adminclient-and-secret-store
epic: 0
story: 4
title: 主站 admin API 客户端 + secret store
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-0.4
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/prd/prd-ops-site-20260602/addendum.md
  - ops-site/CLAUDE.md
  - controller/channel.go
  - controller/token.go
  - middleware/auth.go
  - common/constants.go
  - model/channel.go
  - model/token.go
  - model/user.go
  - router/api-router.go
  - docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md
  - docs/bmad/stories-ops-site-20260602/0-3-sqlexec-readonly-client.md
---

# Story 0.4: 主站 admin API 客户端 + secret store

Status: ready-for-dev

<!-- Validation 可选；建议进 dev-story 前用 validate-create-story 跑一遍质量检查。 -->

## Story

As a **ops-site 后端开发者**，
I want 一个封装了主站 admin API 的 HTTP 客户端 `internal/upstream/adminclient/`（首批仅暴露 `DisableChannel(id)` / `RestoreChannel(id)` / `DisableToken(id)` 三个写动作 + 默认安全网络栈：5s 超时、写动作指数退避 ×3、HTTP-only、模式白名单兜底）+ AES-256-GCM 加密的 `internal/secret/` 来存 admin token / 告警通道 secret / SMTP 凭据 + bootstrap 子命令把 env 上的 admin token 一次性灌进 `secret_store` 表，
so that 后续所有写主站动作（W1 Story 1.3 自动禁用渠道、W4 Story 4.2 令牌动作、W3 Story 3.3 告警发送）都走唯一通道、不绕开；admin token / 告警 secret 不进业务表明文（NFR-S）；W0 PoC K2（disable + restore channel 各一次端到端 < 3s）由本 story 兑现，铁律 4「写主站前必先 auditor.Write」由本 story 在 client 内拼装顺序，不依赖调用方记得（这是 fail-safe 设计）。

## Acceptance Criteria

> 复刻自 `epics.md#Story-0.4`（5 组 Given/When/Then），并按主站 channel/token PUT 实际契约 + W0 PoC K2 + CLAUDE.md 铁律 2/4/5/10 拆得更细。每条都已映射到下方 Tasks。

1. **AC-1（secret store：AES-256-GCM 加解密 + 主密钥校验）**
   - **Given** `internal/secret/` 包已实现，env `OPS_SITE_SECRET_KEY` ≥ 32 byte（实际 32 字节作为 AES-256 key 使用）
   - **When** 调用 `secret.Set(ctx, name, plaintext)` 与 `secret.Get(ctx, name)`
   - **Then** Set 流程：(a) 用 `crypto/rand` 生成 12 byte nonce (b) `crypto/cipher.NewGCM(NewCipher(key))` 加密 plaintext (c) 把 `nonce || ciphertext` 一并 base64 → 写 `secret_store(name, value, nonce_hint=base64(nonce[:4]))`（`nonce_hint` 仅用于审计，便于排错；不影响解密）
   - **And** Get 流程：(a) 按 name 读 `secret_store.value` (b) base64 解码 (c) 取前 12 byte 作 nonce、剩余作 ciphertext (d) AES-256-GCM 解密 (e) 返回 plaintext；解密失败（密钥变更、密文损坏）返回 `ErrSecretDecryptFailed` 包装 `errors.Is` 可断言
   - **And** env `OPS_SITE_SECRET_KEY` 缺失或 < 32 byte：**进程启动 fail-fast**（在 `cmd/ops-site/main.go` 早于 `opsdb.Open` 校验，失败直接 `os.Exit(1)` + 输出 `[secret] OPS_SITE_SECRET_KEY missing or < 32 bytes`，配置类报错与 schema 漂移使用同一类 fail-fast 规范）
   - **And** **prod 模式**还要校验 secret key **不能**以 `dev-` 前缀开头（防止 dev key 误带到 prod）；命中 → fail-fast `[secret] dev-prefixed key forbidden in prod mode`

2. **AC-2（secret_store 表 CRUD 接口 + 审计无明文）**
   - **Given** Story 0.2 已落 `secret_store(name, value, nonce_hint, created_at, updated_at)` 表
   - **When** `secret.Set` / `secret.Delete` / `secret.List`（仅返回 name 列表，不返 value）被调用
   - **Then** Set 走 GORM upsert（按 `name UNIQUE` 索引）；Delete 走硬删；List 仅 SELECT name 字段（不带 value）
   - **And** **任何**对 secret_store 的修改都通过 `internal/audit/auditor.Write(actor, action, "secret_store", name, before, after)`：before/after 字段**只**写 name 与 nonce_hint，**不**写 value 或 plaintext（NFR-S；铁律 4）；audit 失败 → 返回错误且 secret 操作回滚（SQLite 事务包裹）
   - **And** Story 0.6 audit 包未就绪时本 story 用最小 stub `internal/audit/stub.go` 实现 `auditor.Write` 同名签名，临时落库到 `audit_log` 表（Story 0.6 接入时替换为完整实现，签名不变）；stub 实现需 1 行注释 `// TODO(Story 0.6): replaced by full auditor` 便于后续替换

3. **AC-3（adminclient：DisableChannel / RestoreChannel / DisableToken 严格匹配主站 PUT 契约）**
   - **Given** adminclient 已实现于 `ops-site/internal/upstream/adminclient/`，admin token 通过 `secret.Get(ctx, "mainstation_admin_token")` 取
   - **When** 调用 `adminclient.DisableChannel(ctx, id, reason string)` / `adminclient.RestoreChannel(ctx, id, reason string)`
   - **Then** 客户端发起 `PUT {OPS_SITE_MAIN_STATION_URL}/api/channel/`，body 严格为 `model.Channel{Id: id, Status: 2}`（`ChannelStatusManuallyDisabled` = 2 [Source: common/constants.go L259]）/ `Status: 1`（restore 用 `ChannelStatusEnabled` [Source: common/constants.go L258]）；序列化复用主站 `model.Channel` json tag，**不**自定义 DTO（避免字段漂移；这是 NFR-4 「复用 model 类型」的兑现路径之一）
   - **And** Headers：`Authorization: Bearer <access_token>` + `New-Api-User: <user_id>`（authHelper 强制要求两个 header 共同生效 [Source: middleware/auth.go]）— `<user_id>` 与 `<access_token>` 是同一个主站 admin 用户的 id 与 access_token，存在 `secret_store(name="mainstation_admin_token")` 与 `secret_store(name="mainstation_admin_user_id")` 两条记录里
   - **And** 响应解析：HTTP 200 + `{"success": true, "message": ""}` → 视为成功；`{"success": false, "message": "..."}` → 包装成 `ErrAdminAPIFailed` 含 message；HTTP 401 → 包装成 `ErrAdminTokenInvalid`（独立 sentinel，便于上层 cron 判定 "token 失效，停止重试，触发告警"）；HTTP 5xx → `ErrAdminAPIServerError`
   - **And** `DisableToken(ctx, id, reason string)`：发起 `PUT /api/token/`（注意：是 `/api/token` 而非 `/api/admin/token`，主站没有独立 admin 的 token 路由 [Source: router/api-router.go L269-280]），body = `model.Token{Id: id, Status: 2}`（`TokenStatusDisabled` = 2 [Source: common/constants.go L245]）；route 走 `UserAuth` 但需要 admin access_token 配合 admin user_id 才能跨用户操作，失败码与 channel 一致

4. **AC-4（写动作三联：audit-before → call-main → audit-after，不允许调用方拆开）**
   - **Given** adminclient 的每个写动作（`DisableChannel` / `RestoreChannel` / `DisableToken`）
   - **When** 上层调用
   - **Then** 客户端**内部**按以下不可拆顺序执行：
     1. `auditor.Write(ctx, actor, "main_station_call_pending", objectType, objectId, before=<current_state>, after=nil, context={reason})` — pending 状态，便于事后查"打了主站但没回包"
     2. `httpDo(ctx, req)` — 实际 PUT
     3. 成功 → `auditor.Write(ctx, actor, "main_station_call_success", objectType, objectId, before=<old>, after=<new>, context={reason, duration_ms})`；失败 → `auditor.Write(ctx, actor, "main_station_call_failure", objectType, objectId, before=<state>, after=nil, context={reason, duration_ms, err_msg, http_status})`
   - **And** **三联失败任一环节客户端必须返回 error**（铁律 4：audit 失败 = 整体失败）；任一环节 panic 由 `defer recover` 兜住但仍返回 error（cron job 不能因 audit panic 卡死）
   - **And** `actor` 字段从 `ctx.Value("ops_site_actor")` 取（cron 任务为 `"ops-site:cron:<job_id>"`，手动操作为 `"ops-site:operator:<user_login>"`）；缺失 ctx 值时 fallback `"ops-site:unknown"` 并记录 `[adminclient] WARNING: actor not in ctx` 警告日志

5. **AC-5（5s 超时 + 写动作指数退避 ×3 + 401 不重试）**
   - **Given** adminclient 配置 `TimeoutMs int`（默认 5000）+ `BackoffMs []int`（默认 `[100, 500, 2000]` ×3 重试）
   - **When** PUT 请求出现网络错误 / 5xx / context deadline
   - **Then** 客户端按 `BackoffMs` 数组逐项重试，每次重试都计入新的一次 `httpDo`；重试期间 ctx 仍受外层 5s 兜底（架构 NFR-1：单次端到端硬上限 5s — `http.Client{Timeout: 5s}` 与 `BackoffMs` 总耗时算在外层 ctx 内，不允许总耗时 > 5s；超时即放弃）
   - **And** **HTTP 401 不重试**（admin token 无效，重试只会刷重试日志）— 直接返回 `ErrAdminTokenInvalid` + 写 `audit_log(action="main_station_call_failure")` + 把 `[admin-token-invalid]` 标记打到 `alert_history`（Story 0.7 接入前用 stub）
   - **And** 单次端到端 < 3s 是 W0 PoC K2 通过判据；本 story 的实现路径上无 sleep / blocking IO 之外的耗时项，正常网络下 P95 < 1s

6. **AC-6（grep 静态扫描红线：禁止任何对主站表的写）**
   - **Given** ops-site 仓库
   - **When** 执行 `bash ops-site/scripts/check_no_main_station_write.sh`
   - **Then** 脚本扫描 `ops-site/internal/` 下所有 `.go` 文件，**禁止**出现以下任何一项：
     - `gorm.DB` 实例上对 `channels` / `tokens` / `users` / `logs` 表的 `Save` / `Create` / `Updates` / `Delete`（grep `repo/mainstation` 包下任意 mutation 方法 → 命中即非 0 退出）
     - 直接 SQL `INSERT|UPDATE|DELETE` 命中主站 4 张表名（grep `INSERT INTO channels|UPDATE channels|DELETE FROM channels` 等模式 → 命中即非 0 退出）
   - **And** 脚本接进 `scripts/build.sh` 顶端，与 Story 0.2 的 `check_no_automigrate.sh` 并列；任一脚本失败 → build 失败
   - **And** adminclient 自身因为是 HTTP 调用，不会触发上述 grep；secret 包仅操作自有 `secret_store` 表，也不会触发；这是 C2/C3 强约束的代码层兜底

7. **AC-7（bootstrap admin token 子命令 + secret store 联调）**
   - **Given** chb 首次部署 ops-site，env `OPS_SITE_ADMIN_TOKEN_BOOTSTRAP=<token>` + `OPS_SITE_ADMIN_USER_ID=<id>`
   - **When** chb 跑 `go run ./cmd/ops-site bootstrap-secret-store` 一次
   - **Then** 子命令把 env 上的 admin token + user_id 通过 `secret.Set` 加密落 `secret_store` 表（name=`mainstation_admin_token` / `mainstation_admin_user_id`）；落库成功后**输出**警告 `[bootstrap-secret-store] WARNING: now remove OPS_SITE_ADMIN_TOKEN_BOOTSTRAP and OPS_SITE_ADMIN_USER_ID from .env`，提醒 chb 删除 env 防 secret 双重存在
   - **And** 子命令幂等：再次执行 → 走 upsert 路径覆盖；audit_log 记录两次（每次都写 `secret_store_set` action，actor=`ops-site:bootstrap`）
   - **And** Story 0.3 sqlexecclient 在 admin token 通过 `secret.Get` 取到后，启动期 `[sqlexecclient]` WARNING 消失（Story 0.3 留的 fallback 注释路径关闭）— 验证：跑 `go run ./cmd/ops-site` 启动日志**不**出现 `admin_token from env fallback`

8. **AC-8（W0 PoC K2 集成冒烟 + 单测全覆盖）**
   - **Given** `internal/upstream/adminclient/adminclient_test.go` + `internal/secret/secret_test.go`
   - **When** `cd ops-site && go test ./internal/upstream/adminclient/... ./internal/secret/...`
   - **Then** 至少 9 个测试用例：
     1. **secret happy path**：Set + Get 同一 plaintext 反序成功
     2. **secret bad key**：用不同的 OPS_SITE_SECRET_KEY 解密 → `ErrSecretDecryptFailed`
     3. **secret missing key**：env 不设 → 包初始化函数返 error
     4. **adminclient disable channel**：mock 主站返回 `success=true` → 客户端无 error，audit_log 写 3 次（pending → success；先写 pending、写 success；中间是 mock httpDo）
     5. **adminclient 401**：mock 401 → 客户端返回 `ErrAdminTokenInvalid` 且**不**进入重试；audit_log 写 2 次（pending → failure）；alert_history 写 1 条
     6. **adminclient 5xx 重试**：mock 前 2 次 503 + 第 3 次 200 → 客户端最终成功 + audit_log 写 4 次（pending → 重试 1 → 重试 2 → success；每次重试中间补一次 retry_attempt audit）
     7. **adminclient 总超时**：mock 每次 sleep 2s + ctx 5s → 第 3 次重试前 ctx 已 deadline → 客户端返回 `context.DeadlineExceeded` + audit_log 末尾 `failure`
     8. **三联 audit 失败回滚**：mock auditor 返回 error → 客户端**不**调主站（铁律 4）→ 直接返回 audit error
     9. **DisableToken 走 /api/token 路径**：mock 主站，验证 URL = `<base>/api/token/`、body json contains `"id":<id>,"status":2`
   - **And** 用例不依赖真实主站；用 `httptest.NewServer` 起本地 mock 端
   - **And** **集成冒烟**（手动，由 dev-story 执行人记录 Completion Notes）：(1) 起本机主站 + ops-site (2) 跑 `bootstrap-secret-store` 落 admin token (3) 创建一个测试 channel（status=1） (4) ops-site 中调用 `adminclient.DisableChannel(ctx, id, "K2 smoke")` (5) 主站 web 看到 channel status=2（manual_disabled） (6) 调用 `RestoreChannel` 恢复 (7) 全程端到端 < 3s（K2 通过判据）；audit_log 表里看到 6 条记录（pending+success ×3 — disable / restore + sql 模板 bootstrap）

## Tasks / Subtasks

> 每条任务标注覆盖的 AC 编号；完成顺序按列表执行；任一 task 编译失败必须先修再进下一项。

- [ ] **Task 1：secret 包骨架 + AES-256-GCM 加解密**（AC: 1, 2）
  - [ ] 1.1 在 `ops-site/internal/secret/` 下新增 5 个文件：`types.go`（`Manager` interface + `Entry` struct）/ `aesgcm.go`（加解密原语）/ `manager.go`（`Manager` 默认实现）/ `errors.go`（`ErrSecretDecryptFailed` / `ErrSecretNotFound` / `ErrSecretKeyMissing` / `ErrSecretKeyTooShort` / `ErrSecretDevKeyInProd`）/ `bootstrap.go`（init 期校验主密钥）
  - [ ] 1.2 `aesgcm.go` 实现 `func encrypt(key []byte, plaintext string) (cipherB64 string, nonceHint string, err error)` 与 `func decrypt(key []byte, cipherB64 string) (plaintext string, err error)`：`cipherB64 = base64(nonce || ciphertext)`、nonce 12 byte 随机；解密失败统一返回 `ErrSecretDecryptFailed` 包裹原错误
  - [ ] 1.3 `bootstrap.go` 实现 `func ValidateMasterKey(cfg *config.Config) error`：(a) `len(key) >= 32` 否则 `ErrSecretKeyTooShort` (b) prod 模式 `strings.HasPrefix(key, "dev-")` 否则 `ErrSecretDevKeyInProd`；该函数在 `cmd/ops-site/main.go` 早于 `opsdb.Open` 调用，失败 fail-fast
  - [ ] 1.4 `manager.go` 实现 `func New(db *gorm.DB, key []byte) *Manager` + 方法 `Set(ctx, name, plaintext)` / `Get(ctx, name)` / `Delete(ctx, name)` / `List(ctx) ([]string, error)`：Set 走 `db.Clauses(clause.OnConflict{...}).Create(&Entry{Name: name, Value: cipherB64, NonceHint: nonceHint})` 实现 upsert；Get 走 `db.Where("name = ?", name).First(&Entry{})` + `decrypt`
  - [ ] 1.5 校验：`cd ops-site && go build ./internal/secret/...` 通过；`grep -rE "fmt.Println.*Set\\(|log\\..*Set\\(" ops-site/internal/secret/` 命中 0 行（确认本包不会 log plaintext）

- [ ] **Task 2：secret 包单测**（AC: 1, 8）
  - [ ] 2.1 写 `ops-site/internal/secret/aesgcm_test.go`：encrypt/decrypt 往返一致；不同 nonce 同 plaintext 产生不同密文（GCM 不重用 nonce）
  - [ ] 2.2 写 `ops-site/internal/secret/manager_test.go`：用 `t.TempDir()` 起临时 SQLite + 跑 Story 0.2 的 baseline migration（注意：测试需 import `internal/repo/opsdb`，引用现成的 `MigrationsFS`） → Set + Get 往返；Set 同名 → upsert 覆盖；Delete + Get → `ErrSecretNotFound`
  - [ ] 2.3 写 `ops-site/internal/secret/bootstrap_test.go`：4 个场景 — key 缺失 / key 短 / key 以 `dev-` 前缀 + prod / 一切正常；前 3 个 fail-fast、最后一个返 nil
  - [ ] 2.4 校验：`cd ops-site && go test -race ./internal/secret/...` 全绿；用例数 ≥ 7

- [ ] **Task 3：audit 包 stub（Story 0.6 占位）**（AC: 2, 4）
  - [ ] 3.1 在 `ops-site/internal/audit/` 下新增 `types.go` + `stub.go`，定义最小 `Auditor` interface：`Write(ctx context.Context, actor, action, objectType, objectId string, beforeJSON, afterJSON, contextJSON string) error`
  - [ ] 3.2 `stub.go` 实现 `func NewStub(db *gorm.DB) Auditor`：直接 INSERT 到 `audit_log` 表，字段对应 Story 0.2 落地的 schema；首行注释 `// TODO(Story 0.6): replaced by full auditor with batching + dedup`
  - [ ] 3.3 校验：`cd ops-site && go build ./internal/audit/...`；`grep -rE "TODO\\(Story 0.6\\)" ops-site/internal/audit/` 命中至少 1 行

- [ ] **Task 4：adminclient 包骨架 + Client struct**（AC: 3, 5）
  - [ ] 4.1 在 `ops-site/internal/upstream/adminclient/` 下新增 6 个文件：`types.go` / `client.go`（`Client` struct + `New(cfg, secret, auditor) (*Client, error)`） / `channel.go`（`DisableChannel` / `RestoreChannel`） / `token.go`（`DisableToken`） / `errors.go`（sentinel errors） / `retry.go`（指数退避封装）
  - [ ] 4.2 `client.go` 构造期：(a) 通过 `secret.Get(ctx, "mainstation_admin_token")` 取 token，缺失 → `ErrNoAdminToken` (b) 同样取 `mainstation_admin_user_id` (c) 配置 `http.Client{Timeout: cfg.AdminAPITimeoutMs * ms}`（默认 5000ms）；构造期不预加载 token，每次写动作调用前都 `secret.Get` 一次（应对 token 滚动）
  - [ ] 4.3 `errors.go` 定义：`ErrNoAdminToken` / `ErrAdminTokenInvalid` / `ErrAdminAPIFailed` / `ErrAdminAPIServerError` / `ErrAdminAPIBadResponse`；`ErrAdminAPIFailed` 携带主站 `message` 字段（`error.Error()` 返回完整文本）
  - [ ] 4.4 `retry.go` 实现 `func (c *Client) doWithRetry(ctx, req) (*http.Response, error)`：循环 `cfg.BackoffMs`，每次睡眠后重试；HTTP 401 直接 break 不重试；ctx.Done() 直接 return；最后一次仍失败 → 返回最后一次的 error
  - [ ] 4.5 校验：`cd ops-site && go build ./internal/upstream/adminclient/...` 通过；`grep -rE 'gorm.io/gorm|database/sql' ops-site/internal/upstream/adminclient/` → 0 命中

- [ ] **Task 5：adminclient.DisableChannel / RestoreChannel / DisableToken**（AC: 3, 4）
  - [ ] 5.1 `channel.go` 实现 `func (c *Client) DisableChannel(ctx context.Context, id int, reason string) error`：(a) 走 `c.writeWithAudit(...)` 包装（pending → http → success/failure 三联） (b) 内部走 `PUT /api/channel/`，body 序列化 `model.Channel{Id: id, Status: common.ChannelStatusManuallyDisabled}`（import 主站包，**不**自定义 DTO）
  - [ ] 5.2 `channel.go` 实现 `func (c *Client) RestoreChannel(ctx context.Context, id int, reason string) error`：同上，body = `model.Channel{Id: id, Status: common.ChannelStatusEnabled}`
  - [ ] 5.3 `token.go` 实现 `func (c *Client) DisableToken(ctx context.Context, id int, reason string) error`：(a) `PUT /api/token/` (b) body = `model.Token{Id: id, Status: common.TokenStatusDisabled}` (c) 注意 `/api/token` 是 `UserAuth` route，仍然以 admin user_id + admin access_token 通过（authHelper 校验 access_token 关联的 user 角色 ≥ admin 即可跨用户）
  - [ ] 5.4 在 `client.go` 实现 `func (c *Client) writeWithAudit(ctx, actor, objectType string, objectId string, before, after any, reason string, doFn func() error) error`：包装 audit 三联；`doFn` 即 PUT 调用本身；一切错误路径走统一日志格式 `[adminclient] tpl=<obj> id=<id> action=<x> status=<y>`
  - [ ] 5.5 401 路径：(a) `auditor.Write(... action="main_station_call_failure", context="http_status=401")` (b) 通过 audit 同时把 `alert_history(rule_id=0, channel="ops-site:internal", payload=<json>, ok=false, dedup_key="admin-token-invalid")` 插入 — 这里因为 Story 0.7 alert 包尚未就绪，先用 raw `db.Create(&AlertHistory{...})` 兜底；首行加 TODO 注释 `// TODO(Story 0.7): replaced by alert.Dispatch`
  - [ ] 5.6 校验：`cd ops-site && go build ./...`；`go vet ./internal/upstream/adminclient/...` 全绿

- [ ] **Task 6：adminclient 单测（mock 主站全覆盖）**（AC: 4, 5, 8）
  - [ ] 6.1 写 `ops-site/internal/upstream/adminclient/adminclient_test.go`：用 `httptest.NewServer` 起 mock 主站；`MockAuditor` 实现 `Auditor` 接口可注入返回 error；`MockSecret` 实现 secret 接口
  - [ ] 6.2 用例 1（disable channel happy）：mock `PUT /api/channel/` 校验 body json `{"id":42,"status":2}` + Authorization Bearer + New-Api-User header → 返回 200 success → 客户端无 error；MockAuditor 收到 2 次 Write（pending + success）
  - [ ] 6.3 用例 2（401 不重试）：mock 返回 401 → 客户端返回 `ErrAdminTokenInvalid`；MockAuditor 收到 2 次 Write（pending + failure）；alert_history 多了 1 条 `dedup_key=admin-token-invalid`
  - [ ] 6.4 用例 3（5xx 重试 ×3）：前 2 次 503 + 第 3 次 200 → 客户端最终成功；audit Write 4 次（pending + retry attempt × 2 + success）
  - [ ] 6.5 用例 4（总超时）：mock 每次 sleep 2s + ctx 5s → 第 3 次重试前 deadline → 客户端返 `context.DeadlineExceeded`；audit 末尾 failure
  - [ ] 6.6 用例 5（audit 失败回滚）：MockAuditor 第 1 次 Write 返 error → 客户端**不**调 mock 主站（断言 mock server requestCount == 0）→ 客户端返回 audit error
  - [ ] 6.7 用例 6（DisableToken 走 /api/token）：mock 校验 URL path = `/api/token/` + body `{"id":7,"status":2}`
  - [ ] 6.8 用例 7（restore channel）：body `{"id":42,"status":1}`
  - [ ] 6.9 用例 8（actor 缺失 ctx）：ctx 不带 actor → 客户端走 `"ops-site:unknown"` + 打印 WARNING 日志（用 `bytes.Buffer` 接 logger 验证）
  - [ ] 6.10 校验：`cd ops-site && go test -race ./internal/upstream/adminclient/...` 全绿；`go test -race -count=10 ./internal/upstream/adminclient/...` 反复跑 10 次依然 stable（防 goroutine race / 重试时序错位）

- [ ] **Task 7：bootstrap-secret-store cobra 子命令**（AC: 7）
  - [ ] 7.1 在 `cmd/ops-site/` 下新增 `bootstrap_secret.go`：用 `cobra.Command{Use: "bootstrap-secret-store", ...}` 注册子命令；从 env 读 `OPS_SITE_ADMIN_TOKEN_BOOTSTRAP` 与 `OPS_SITE_ADMIN_USER_ID`，缺一不可
  - [ ] 7.2 子命令逻辑：(a) 起最小依赖（`config.Load` → `secret.ValidateMasterKey` → `opsdb.Open + Migrate` → `secret.Manager`）— **不**起 router / 不监听端口 (b) 调 `secret.Set` 两次 (c) 输出 `[bootstrap-secret-store] OK: created=<n> updated=<m> | WARNING: now remove OPS_SITE_ADMIN_TOKEN_BOOTSTRAP and OPS_SITE_ADMIN_USER_ID from .env`
  - [ ] 7.3 修改 `cmd/ops-site/main.go`：把现有 main 逻辑搬到 cobra `serve` 子命令（默认）；新增 `bootstrap-secret-store` / `bootstrap-sql-templates`（Story 0.3 已起草，本 task 只是确认 cobra 能挂载，不要改它的实现）；`go run ./cmd/ops-site` 不带参数 → 默认走 `serve` — 与现有 Story 0.1 / 0.2 启动行为完全一致
  - [ ] 7.4 校验：(a) 设 env + `go run ./cmd/ops-site bootstrap-secret-store` → 输出 OK + WARNING；`sqlite3 ./data/ops.db "SELECT name, length(value) FROM secret_store"` 看到 2 条 (b) `go run ./cmd/ops-site` 默认仍跑 serve；(c) `go run ./cmd/ops-site --help` 列出 3 个子命令

- [ ] **Task 8：grep 静态扫描脚本 + build.sh 接入**（AC: 6）
  - [ ] 8.1 写 `ops-site/scripts/check_no_main_station_write.sh`（`set -euo pipefail`）：(a) `! grep -rEn 'INSERT[[:space:]]+INTO[[:space:]]+(channels|tokens|users|logs)\\b' --include='*.go' ops-site/internal` (b) `! grep -rEn 'UPDATE[[:space:]]+(channels|tokens|users|logs)[[:space:]]+SET' --include='*.go' ops-site/internal` (c) `! grep -rEn 'DELETE[[:space:]]+FROM[[:space:]]+(channels|tokens|users|logs)\\b' --include='*.go' ops-site/internal` (d) `! grep -rEn '(\\.Save|\\.Create|\\.Updates|\\.Delete)\\(.*model\\.(Channel|Token|User|Log)' --include='*.go' ops-site/internal/repo/mainstation` 任一命中即非 0 退出
  - [ ] 8.2 修改 `ops-site/scripts/build.sh`：在 Story 0.2 加的 `bash scripts/check_no_automigrate.sh` 后追加一行 `bash scripts/check_no_main_station_write.sh`
  - [ ] 8.3 校验：执行 `bash ops-site/scripts/check_no_main_station_write.sh` 退出码 0；故意在 `internal/repo/mainstation/channel.go` 加 `db.Save(&model.Channel{})` → 退出码非 0；恢复后再跑 → 0；这一来回手动验证一次写在 dev-story 阶段的 Completion Notes

- [ ] **Task 9：env / config / .env.example 增量**（AC: 5, 7）
  - [ ] 9.1 修改 `ops-site/internal/config/config.go`，`Config` struct 追加：`AdminAPITimeoutMs int`（env `OPS_SITE_ADMIN_API_TIMEOUT_MS`，默认 5000）/ `AdminAPIBackoffMs string`（env `OPS_SITE_ADMIN_API_BACKOFF_MS`，逗号分隔，默认 `"100,500,2000"`）/ `MainStationAdminURL string`（保留 — 与 Story 0.1 现有 `MainStationURL` 同 host，不再拆出）
  - [ ] 9.2 `validate()` 校验：`AdminAPITimeoutMs > 0 && AdminAPITimeoutMs <= 5000`；`AdminAPIBackoffMs` 解析后总和 ≤ `AdminAPITimeoutMs`（避免重试本身就超时）；任一失败 fail-fast
  - [ ] 9.3 修改 `ops-site/.env.example`：新增 5 行注释清单 — `OPS_SITE_ADMIN_API_TIMEOUT_MS=5000` / `OPS_SITE_ADMIN_API_BACKOFF_MS=100,500,2000` / `OPS_SITE_ADMIN_TOKEN_BOOTSTRAP=` / `OPS_SITE_ADMIN_USER_ID=` / 一行注释提醒 bootstrap 后清空前两项
  - [ ] 9.4 修改 `ops-site/CLAUDE.md` 「关键 env 变量」段：追加 4 个 env 名 + 1 句"`OPS_SITE_ADMIN_TOKEN_BOOTSTRAP` 仅首次启动 bootstrap 用，bootstrap 后从 .env 删除；运行时通过 `secret.Get('mainstation_admin_token')` 取值"

- [ ] **Task 10：W0 PoC K2 端到端冒烟脚本**（AC: 8）
  - [ ] 10.1 写 `ops-site/scripts/smoke_w0_k2.sh`：`set -euo pipefail` + 注释清单：(1) 假设主站 dev server 已起 + 用户已 `cp .env.example .env` 填好 (2) `go run ./cmd/ops-site bootstrap-sql-templates` (3) `go run ./cmd/ops-site bootstrap-secret-store` (4) 启动 `ops-site` 后台 (5) 用 curl 通过 ops-site 当前没暴露的 internal HTTP 没法测 — 改用 `go run scripts/smoke_w0_k2.go` 程序化调 `adminclient` 包；脚本最末打印 `K2 PASS: disable+restore < 3s, audit_log rows=N, alert_history rows=M`
  - [ ] 10.2 写 `ops-site/scripts/smoke_w0_k2.go`：单文件 main，import ops-site internal 包（`config` / `secret` / `repo/opsdb` / `audit` / `upstream/adminclient`），`main()` 跑 disable + restore + 校验耗时 + 打印 audit_log 行数；`+build ignore` tag 让 `go build ./...` 默认不编译它
  - [ ] 10.3 校验：本 task 不要求 CI 跑通（依赖真实主站）；只要求 dev-story 执行人在 Completion Notes 记录"K2 PASS: 实测 disable+restore 端到端 = <实际 ms>ms（要求 < 3000）"

## Dev Notes

### 架构守则（必须遵守）

- **adminclient 是写主站的唯一通道**（CLAUDE.md 铁律 2）：所有上游业务 story（cron 自动禁用 / 操作员手动禁用 / 令牌动作）只许 import `internal/upstream/adminclient/`，**不**许裸用 `net/http` 调主站 [Source: ops-site/CLAUDE.md 铁律 2]
- **写主站前必先 audit**（铁律 4）：本 story 的 `writeWithAudit` 把这个顺序锁死在 client 内部，不依赖调用方记得；audit 失败 = 整体失败 [Source: ops-site/CLAUDE.md 铁律 4]
- **secret 必经 secret.Get**（铁律 5）：admin token / 告警 secret / SMTP 凭据全部经此通道；env 仅做主密钥 + bootstrap 一次性灌入 [Source: ops-site/CLAUDE.md 铁律 5]
- **不写主站库**（铁律 10）：`repo/mainstation/` 编译期不暴露 Save/Update/Delete；本 story 的 grep 静态扫描脚本是其代码层兜底 [Source: ops-site/CLAUDE.md 铁律 10]
- **复用 model 类型 ≠ 复用 DB 连接**（NFR-4）：本 story 的 PUT body 直接 import `model.Channel{}` / `model.Token{}` 序列化，**不**自定义 DTO；HTTP-only [Source: architecture.md#D3.5]
- **超时硬上限 5s + 写动作重试 ×3**（NFR-1 + 架构 D3.4）：本 story 把这个数字硬编进默认配置，env 仅允许 ≤ 5000 ms 的下调 [Source: architecture.md#D3.4]

### 主站 admin API 契约速查（本 story 权威源 — 偏离主站立即 fail）

| 字段 | 值 | 来源 |
|---|---|---|
| URL（disable channel） | `PUT {base}/api/channel/` | router/api-router.go L240 |
| URL（restore channel） | `PUT {base}/api/channel/` | 同上（status 决定） |
| URL（disable token） | `PUT {base}/api/token/` | router/api-router.go L277 |
| Auth header | `Authorization: Bearer <access_token>` | middleware/auth.go authHelper |
| User header | `New-Api-User: <user_id>` | middleware/auth.go L94-100 |
| Body（channel） | `{"id": <int>, "status": 1\|2}` 完整 model.Channel JSON | model/channel.go |
| Body（token） | `{"id": <int>, "status": 1\|2}` 完整 model.Token JSON | model/token.go |
| 成功响应 | `{"success": true, "message": ""}` | controller pattern |
| 失败响应 | `{"success": false, "message": "..."}` | controller pattern |
| ChannelStatus | 1=enabled / 2=manual_disabled / 3=auto_disabled | common/constants.go L258-260 |
| TokenStatus | 1=enabled / 2=disabled | common/constants.go L244-245 |
| Channel route auth | AdminAuth | router L227 |
| Token route auth | UserAuth（admin access_token + admin user_id 也通过） | router L270, middleware/auth.go authHelper |

### secret_store 表 schema 与 secret 包的关系

```
secret_store table (Story 0.2 落地)
├── id          INTEGER PK
├── name        TEXT NOT NULL UNIQUE  ← secret.Get / Set 的 key
├── value       TEXT NOT NULL          ← base64(nonce || ciphertext)
├── nonce_hint  TEXT                   ← base64(nonce[:4])，仅用于审计
├── created_at  DATETIME NOT NULL
└── updated_at  DATETIME NOT NULL

secret.Set(ctx, "mainstation_admin_token", token):
  nonce = rand(12)
  cipher = AES_256_GCM_encrypt(MASTER_KEY, nonce, token)
  value = base64(nonce || cipher)
  nonce_hint = base64(nonce[:4])
  db.UPSERT secret_store (name, value, nonce_hint)
  audit(actor, "secret_store_set", "secret_store", name,
        before=<nonce_hint_old or empty>, after=<nonce_hint_new>)
```

### adminclient 包文件布局

```
ops-site/internal/upstream/adminclient/
├── types.go        - Client / Config / writeRequest / writeResponse 结构
├── client.go       - New(cfg, secret, auditor) (*Client, error) + writeWithAudit 三联
├── channel.go      - DisableChannel + RestoreChannel
├── token.go        - DisableToken
├── retry.go        - doWithRetry 指数退避
├── errors.go       - sentinel errors
└── adminclient_test.go - httptest mock 全覆盖
```

### 写动作三联调用链（含 Story 0.6 / 0.7 接入点）

```
adminclient.DisableChannel(ctx, id, reason)
  └─ writeWithAudit(ctx, actor, "channel", id, before, after, reason, doFn)
       ├─ auditor.Write(action="main_station_call_pending")    ← Story 0.6 完整版替换 stub
       │     └─ INSERT INTO audit_log
       ├─ doFn() = doWithRetry(ctx, PUT /api/channel/)
       │     ├─ retry × 3 (BackoffMs 100/500/2000)
       │     ├─ 401 → break, return ErrAdminTokenInvalid
       │     └─ 5xx → retry until ctx deadline
       ├─ on success: auditor.Write(action="main_station_call_success")
       └─ on failure:
            ├─ auditor.Write(action="main_station_call_failure")
            └─ if 401: alert_history INSERT (Story 0.7 替换为 alert.Dispatch)
```

### 错误码映射表（adminclient 与主站）

| 主站状态 | adminclient 错误 | 上层处置 |
|---|---|---|
| HTTP 200 + success=true | `nil` | 正常路径 |
| HTTP 200 + success=false | `ErrAdminAPIFailed` | 业务级失败（如 channel 不存在） |
| HTTP 401 | `ErrAdminTokenInvalid` | **不**重试 + 告警 + 等运维换 token |
| HTTP 5xx | `ErrAdminAPIServerError` | 走重试 ×3；最终失败 = 告警 |
| ctx deadline | `context.DeadlineExceeded` | 同 5xx 处置 |
| body 解析失败 | `ErrAdminAPIBadResponse` | **不**重试（主站契约异常，重试无用） |
| auditor.Write 失败 | 透传该 error | 整体失败回滚（铁律 4） |

### W0 PoC K2 通过判据

- ✅ `adminclient.DisableChannel(ctx, id, "K2 smoke")` 端到端 < 3s（架构 NFR-1）
- ✅ `adminclient.RestoreChannel(ctx, id, "K2 smoke")` 端到端 < 3s
- ✅ 主站 web 上看到 channel status 在 1 ↔ 2 之间切换
- ✅ ops-site `audit_log` 表新增 6 条记录（pending+success ×3 — 这里"3"包含 disable / restore / sql_template_bootstrap 各一）
- ✅ ops-site 自身代码静态扫描：无主站表 UPDATE/INSERT/DELETE（铁律 10）

### 测试标准

- **单元测试**（Go）：覆盖 secret 加解密、adminclient 写动作三联、retry/timeout/401 不重试、audit 失败回滚（共 9 用例 ≥）
- **集成冒烟**（手动）：W0 PoC K2 端到端 disable+restore；记录到 Completion Notes
- **静态扫描**：grep 脚本接进 build.sh，无主站表写动作命中
- **Lint**：`bun run lint`（不涉及前端）+ `go vet ./...` 全绿
- **TypeCheck**：本 story 不涉及前端

### Project Structure Notes

- 与 architecture.md §Component Boundaries 完全对齐：adminclient ∈ upstream 客户端三件套之一（与 sqlexecclient / providerclient 并列）
- secret 包是顶层 `internal/secret/` 跨切关注点，与 audit / alert / cron 同级（CLAUDE.md「项目骨架速查」）
- **绝对不能**在本 story 提前实现：cron 框架（Story 0.5）/ audit 完整版（Story 0.6 — 本 story 用 stub）/ alert 完整版（Story 0.7 — 本 story 用 raw insert）/ 主站登录鉴权（Story 0.8）/ 任何业务 cron 或 handler（Epic 1+）
- 本 story 完成后，下一步是 Story 0.5（cron 调度框架与运行状态视图）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-0.4]
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#D2.1] 操作员认证 — 复用主站 admin 登录
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#D2.2] secret 加密：AES-256-GCM + nonce + base64
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#D3.4] 服务间通信 — 5s 超时 + 重试 ×3
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#D3.5] 主站访问模式 — HTTP-only
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#Component-Boundaries] adminclient 在 upstream 三件套中的位置
- [Source: ops-site/CLAUDE.md 铁律 2/4/5/10]
- [Source: controller/channel.go] UpdateChannel 路由 + body 模式
- [Source: controller/token.go] UpdateToken 路由 + body 模式
- [Source: middleware/auth.go] authHelper Authorization Bearer + New-Api-User header 组合鉴权
- [Source: common/constants.go L258-260] ChannelStatus 常量值
- [Source: common/constants.go L244-245] TokenStatus 常量值
- [Source: router/api-router.go L226-281] channel + token 路由清单
- [Source: model/channel.go] `model.Channel` 结构 — 序列化 PUT body 的类型源
- [Source: model/token.go] `model.Token` 结构 — 同上
- [Source: docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md] secret_store / audit_log 表 schema 与 GORM model 来源
- [Source: docs/bmad/stories-ops-site-20260602/0-3-sqlexec-readonly-client.md] admin token 通过 secret.Get 取的对接点 + bootstrap-sql-templates 的 cobra 子命令模板（本 story 的 bootstrap-secret-store 仿照其结构）

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入：模型 ID + 版本）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入：实现差异 / 决策 / 后续 story 应注意的事项；含 W0 PoC K2 集成冒烟实测耗时与 audit_log 行数）

### File List

（dev-story 阶段填入：本 story 创建/修改的文件清单）
