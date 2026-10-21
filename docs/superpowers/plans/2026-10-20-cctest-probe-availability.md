# cctest-probe 模型可用性检测实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在现有 cctest-probe 上新增一个与质量检测并列的可用性维度：按档位独立的模型清单与 cron，用档位 sk 直连目标站发最小非流式请求，分钟级回答「此刻通不通」，结果落独立表并在新页面上以卡片 + 气泡展示。

**Architecture:** 新增 `internal/availability` 包承载探针、调度、状态机、清理四件事，完全不复用 cctest 异步任务状态机（直连探针是同步单次往返，没有 credit 丢失风险，故无 pending/running 中间态与重启恢复）。复用既有 `config`/`settings`/`store`/`cron`/`httpapi` 五层的机制与骨架：配置走同一份 override revision 与原子快照换指针，持久化走同一个 SQLite 句柄但独立建表，对外走同一套鉴权与「唯一脱敏出口」规矩。前端新增两个路由（普通页 + 独立嵌入页）与一个配置段子组件。

**Tech Stack:** 沿用现有栈，**不引入任何新依赖**。Go 1.25.1、`database/sql` + `github.com/glebarez/go-sqlite`、`gopkg.in/yaml.v3`、`github.com/stretchr/testify`；前端 React 19 + antd 5 + Vite 6 + TypeScript 5.7。探针用标准库 `net/http`。

**Spec:** `docs/superpowers/specs/2026-10-20-cctest-probe-availability-design.md`

## Global Constraints

- 工作目录 `/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/.claude/worktrees/cctest-probe`，分支 `feat/cctest-probe-portal`，Go 代码在其下 `cctest-probe/` 子目录。
- **不引入任何新依赖**。探针用标准库 `net/http`，不引 HTTP 客户端库；百分位自算，不引统计库。
- **不新增任何密钥或 env 变量**。sk 复用档位已有的（spec §1.2）。
- **不改主站 new-api 的任何代码**。cctest-probe 与主站零耦合是刻意的（spec §1.2、§13）。
- **唯一允许触及质量侧的改动**是 `public.enabled` 中间件（spec §7.3.1）。除此之外 `internal/cctest`、`scheduler.Runner`、`probe_runs` 表及其数据一行不动（spec §13）。
- `probe.yaml` 进仓且不得含密钥；可用性配置块不含任何 `${VAR}` 占位符。
- 日志绝不打印 sk 的值。探针错因入库前必过 `redactCredentials`（spec §7.2）。
- `provider` 合法取值只有 `claude` 和 `codex`，由现成的 `config.ResolveProvider` 判定；探针按它选端点与请求体格式（spec §3.1）。
- 本服务私有 SQLite，不适用主站三库兼容铁律；用 `database/sql`，不用 GORM。
- 前端只做中文，不引 i18next。
- 所有 Go 测试用 `stretchr/testify`：`require` 做 setup 与致命断言，`assert` 做值检查。确定性表驱动，不做随机 fuzz / 大循环 / sleep 比时。
- 阈值默认值：`fail_threshold=2`、`recover_threshold=2`、`probe_timeout=30s`、`retention_days=30`、`concurrency=4`（spec §5.3）。

## Review Focus

spec 隐含但任务测试未必覆盖的输入与失败模式，按「最可能咬到人」排序。每条都已在对应 Task 中补了测试。

1. **GPT 模型请求体参数名猜错** — 新版 GPT 只吃 `max_completion_tokens` 而拒 `max_tokens`，表现是 codex 档位全常红，但成因是我们请求不合法而非目标站故障。期望：实施第一步实测确认再写死，且分类逻辑能区分「400 参数错」与真实故障（Task 1、Task 3）。
2. **探针侧网络抖动被画成目标站故障** — 出口/DNS/容器网络一挂，全档位同时标红而目标站好着。期望：同轮全 `transport_error` 判为 `probe_side`，落库但不计连败、不入可用率分母、不用故障色（Task 5、Task 6）。
3. **`public.enabled` 生效后误关导致嵌入方白屏** — 这个开关今天是死的，关掉无后果；一旦生效，误关会让所有客户 iframe 立刻空掉。期望：中间件只 404 公开读端点，`healthz` 与 `login` 必须保持可达，配置页上有明确警示（Task 10）。
4. **`unknown` 与 `probe_side` 被当成故障** — 服务刚部署、某档刚加模型、清理任务刚删完老数据，都会产生无数据态。期望：两者都不标红、文案各异，且公开面归 `no_data` 而非 `failed`（Task 6、Task 9、Task 12）。
5. **清理任务误删质量记录** — `probe_runs` 是付费得来的且永不删除，写错一个表名不可逆。期望：清理只触 `availability_probes`，测试显式断言 `probe_runs` 一行不少（Task 7）。

## File Structure

```
cctest-probe/
  probe.yaml                                    + availability 配置块、各档 availability_models/cron
  internal/config/config.go                     + AvailabilityConfig、Tier 两字段、校验与默认值
  internal/config/override.go                   + Override/TierOverride 可用性字段、叠加逻辑
  internal/settings/settings.go                 + 快照预解析可用性 cron、AvailSchedule/AvailNextRun
  internal/store/migrations.go                  + availability_probes 表与两个索引
  internal/store/availability.go                新建：探针写入、查询、聚合、清理
  internal/availability/prober.go               新建：单次探针（构造 → 发送 → 分类四态）
  internal/availability/state.go                新建：连败计数 → 五态的纯函数
  internal/availability/scheduler.go            新建：按档 cron 派发、并发闸门、同轮全失败判定
  internal/availability/cleanup.go              新建：到期清理循环
  internal/httpapi/sanitize.go                  + SanitizeProbe / SanitizeProbes
  internal/httpapi/availability.go              新建：四个端点
  internal/httpapi/server.go                    + 注册路由、public.enabled 中间件
  internal/httpapi/settings.go                  + 配置视图的可用性段
  cmd/cctest-probe/main.go                      + 装配可用性调度器与清理任务
  web/src/lib/types.ts                          + ProbeView / AvailabilityResponse 类型
  web/src/lib/api.ts                            + 四个端点的调用函数
  web/src/lib/availability.ts                   新建：五态 → 色/文案映射
  web/src/pages/Availability.tsx                新建：看板页
  web/src/components/ProbeTooltip.tsx           新建：详情气泡
  web/src/pages/settings/AvailabilitySection.tsx 新建：配置段子组件
  web/src/pages/Settings.tsx                    + 引入可用性段
  web/src/App.tsx                               + /availability 与 /embed/availability 路由
  web/src/shell/AppLayout.tsx                   + 菜单项
```

责任边界：`prober` 只管「发一次请求并说清结果是什么」，`state` 只管「一串结果意味着什么状态」，`scheduler` 只管「何时发、几个并发、这一轮整体是否可信」，`store/availability.go` 只管持久化与聚合，`httpapi` 只管「对外怎么说」。

包依赖方向（已核对现有代码，不成环）：

```
redact        → 无依赖（叶子包，新建）
availability  → config, store, cron, settings, redact
httpapi       → availability, config, store, settings, redact
                （httpapi → scheduler 已是现有先例，此处同构）
scheduler     → 不依赖 availability，availability 也不依赖 scheduler
```

两个调度器之间刻意零依赖：它们没有任何共享状态，`SnapshotSource` 各自定义一份同形接口，靠 Go 的隐式满足让 `*settings.Live` 同时服务两者。

`state.go` 是深模块：接口是一个纯函数，却承担五态语义、连败计数、`probe_side` 剔除、手工探针计入四条规则。跑 deletion test——内联回调用方的话，这些规则会散到看板端点、气泡端点、前端三处，而三处必然逐渐不一致。该保留。

`prober.go` 同样深：对外一个 `Probe()`，内部吃下两套协议格式、四态分类、超时、凭据脱敏。内联回 scheduler 会让「何时探」与「怎么探」耦在一起，而前者要测 cron 边界、后者要测 HTTP 桩，混在一处两边都难测。

---

### Task 1: 实测确认目标站请求体契约

**Files:**
- Create: `cctest-probe/docs/probe-contract.md`（实测记录，供后续实施者查证）

**Interfaces:**
- Consumes: 无（首个任务）
- Produces: 两套请求体的确切形状（端点、认证头、参数名、最小 `max_tokens` 值）、各模型的实测响应形状，供 Task 3 写死

这个任务不写生产代码，只做实测并留痕。spec §12 把它列为「实施第一步必须做」：猜错的表现是 codex 档位全常红，而原因是我们的请求不合法——这种假故障最费时间排查。

- [ ] **Step 1: 取一个可用的档位 sk**

从 worktree 的 `cctest-probe/.env` 读 `CCP_SK_TIER2`（2 档同时有 claude 与 gpt 模型，一个 sk 能覆盖两套协议）。**不要把 sk 值写进任何文件或提交**。

- [ ] **Step 2: 实测 claude 协议**

对 `https://api.lingmiaoai.com/v1/messages` 发一次最小请求，模型取 `claude-sonnet-5-5`：
- 头：`x-api-key`、`anthropic-version: 2023-06-01`、`content-type: application/json`
- 体：`model`、`max_tokens: 1`、`messages: [{"role":"user","content":"hi"}]`

记录：HTTP 状态、响应体结构（`content` 数组的实际形状）、往返耗时。

- [ ] **Step 3: 实测 codex 协议的参数名**

对 `https://api.lingmiaoai.com/v1/chat/completions` 发请求，模型取 `gpt-6.1-sol`，分别试三种体：
1. `max_tokens: 1`
2. `max_completion_tokens: 1`
3. 两者都不带

记录每种的 HTTP 状态与错误信息。再用 `gpt-6-astra`、`gpt-5.6-sol` 各复一遍——不同模型可能不一致。

- [ ] **Step 4: 确认最小 token 值是否被接受**

若 `max_tokens: 1` 被拒（部分模型有下界），逐步试 2、4、16，记录最小可用值。

- [ ] **Step 5: 写实测记录**

`cctest-probe/docs/probe-contract.md` 记录：日期、每个模型 × 每种参数名的 HTTP 状态与错因、最终选定的请求体形状、成功响应的 JSON 结构。**不含 sk**。这份记录是 Task 3 的输入，也是将来模型换代时的对照基线。

- [ ] **Step 6: Commit**

```bash
git add cctest-probe/docs/probe-contract.md
git commit -m "docs(cctest-probe): 实测记录目标站可用性探针请求体契约"
```

---

### Task 2: 配置结构与启动校验

**Files:**
- Modify: `cctest-probe/internal/config/config.go`
- Modify: `cctest-probe/probe.yaml`
- Test: `cctest-probe/internal/config/config_test.go`（追加）

**Interfaces:**
- Consumes: 无
- Produces:
  - `config.AvailabilityConfig{Enabled bool, Cron string, ProbeTimeout time.Duration, FailThreshold int, RecoverThreshold int, RetentionDays int, Concurrency int}`
  - `Config.Availability AvailabilityConfig`（yaml key `availability`）
  - `Tier.AvailabilityModels []string`（yaml key `availability_models`）、`Tier.AvailabilityCron string`（yaml key `availability_cron`）
  - `(Tier) EffectiveAvailabilityModels() []string` —— 返回 `AvailabilityModels` 原样，**不回落**
  - `(Tier) EffectiveAvailabilityCron(global string) string` —— 自身非空则用之，否则回落 global

- [ ] **Step 1: 写失败测试**

在 `config_test.go` 追加表驱动用例，覆盖 spec §5.3 的七条校验与默认值表：

```go
func TestAvailabilityValidation(t *testing.T) {
	// 每个 case 给一份最小 yaml，断言 Load 的 error 是否出现、以及错误文本点名了哪个字段/档位
	cases := []struct{ name, yaml, wantErrContains string }{
		{"enabled 但 cron 不可解析", /*...*/, "availability.cron"},
		{"档位 availability_cron 不可解析", /*...*/, "tier2"},
		{"档位 availability_cron 为空合法", /*...*/, ""},
		{"availability_models 含无法归类的模型名", /*...*/, "无法归类"},
		{"availability_models 含重复模型", /*...*/, "重复"},
		{"availability_models 含空模型名", /*...*/, "空模型名"},
		{"fail_threshold 为 0 被拒", /*...*/, "fail_threshold"},
		{"recover_threshold 为 0 被拒", /*...*/, "recover_threshold"},
		{"probe_timeout 为负被拒", /*...*/, "probe_timeout"},
		{"probe_timeout 不小于 cron 最小间隔被拒", /*...*/, "probe_timeout"},
		{"availability_models 为空合法（该档不做可用性检测）", /*...*/, ""},
	}
}

func TestAvailabilityDefaults(t *testing.T) {
	// 省略全部可选字段，断言取到 30s / 2 / 2 / 30 / 4
}

func TestEffectiveAvailabilityModels(t *testing.T) {
	// 关键断言：AvailabilityModels 为空时返回空，**不回落** Models 或 DefaultModels
}

func TestEffectiveAvailabilityCron(t *testing.T) {
	// 自身非空用自身；自身为空回落 global
}
```

`probe_timeout` 与 cron 间隔的校验需要知道「这个 cron 的最小间隔」。用 `cron.Parse` 后连续取两次 `Next` 求差即可，不必解析表达式语义。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/config/ -run 'TestAvailability|TestEffectiveAvailability' -v`
Expected: 编译失败，`AvailabilityConfig` / `AvailabilityModels` 未定义

- [ ] **Step 3: 加结构体与取值方法**

在 `config.go` 加 `AvailabilityConfig`、`Config.Availability`、`Tier` 两字段与两个 `Effective*` 方法。

`EffectiveAvailabilityModels` 刻意不回落，在方法上写注释说明：回落意味着管理员清空后探针仍按质量清单跑而页面显示为空（spec §5.2）。

- [ ] **Step 4: 加默认值与校验**

`applyDefaults` 补五个默认值（见 Global Constraints）。`RetentionDays <= 0` 视为不清理，与 `public.retention_days` 的「0 = 不限」语义一致，故**不要**给它补默认值后再判负。

`validate` 加 `validateAvailability()`，实现 spec §5.3 七条。错误信息必须点名具体档位或字段——错误信息的定位能力是它的全部价值。

`clone()` 要把 `AvailabilityModels` 真拷贝，否则覆盖会写回基线（现有 `clone` 已处理 `Models`，照同样写法加一行）。

- [ ] **Step 5: 更新 probe.yaml**

照 spec §5.1 加 `availability` 块与各档 `availability_models` / `availability_cron`。注释照抄 spec 里的理由说明（为什么不复用 `tiers[].cron`、为什么 recover 取 2）。三档的可用性清单先与各档质量清单一致。

- [ ] **Step 6: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/config/ -v`
Expected: PASS，含既有用例全绿（回归）

- [ ] **Step 7: Commit**

```bash
git add cctest-probe/internal/config/config.go cctest-probe/internal/config/config_test.go cctest-probe/probe.yaml
git commit -m "feat(cctest-probe): 可用性检测配置结构与启动校验"
```

---

### Task 3: 单次探针

**Files:**
- Create: `cctest-probe/internal/availability/prober.go`
- Test: `cctest-probe/internal/availability/prober_test.go`

**Interfaces:**
- Consumes: `config.ResolveProvider`、`config.Tier`、Task 1 的实测请求体契约
- Produces:
  - `const OutcomeOK = "ok"`、`OutcomeHTTPError = "http_error"`、`OutcomeBadResponse = "bad_response"`、`OutcomeTransportError = "transport_error"`
  - `type Result struct { Outcome string; HTTPStatus int; LatencyMs int; ErrorMessage string }`
  - `type Prober struct{ ... }`，`NewProber(targetURL string, hc *http.Client, logger *slog.Logger) *Prober`
  - `(p *Prober) Probe(ctx context.Context, tier config.Tier, model string, timeout time.Duration) (Result, error)` —— 返回的 `error` 仅表示**探针前置错误**（provider 解析不出），此时 `Result` 无意义且调用方不得落库（spec §3.2）

- [ ] **Step 1: 写失败测试**

用 `httptest.NewServer` 作桩，覆盖 spec §9「探针结果分类」全部用例：

```go
func TestProbeOutcomes(t *testing.T) {
	// 2xx + 合法 claude 响应体 → OutcomeOK
	// 2xx + 合法 codex 响应体 → OutcomeOK
	// 2xx + content 为空数组 → OutcomeBadResponse
	// 2xx + HTML 而非 JSON → OutcomeBadResponse
	// 401 / 404 / 429 / 500 → OutcomeHTTPError，且 HTTPStatus 落对
}

func TestProbeTransportError(t *testing.T) {
	// 桩服务器关闭后再探 → OutcomeTransportError，HTTPStatus 为 0
	// 桩服务器 sleep 超过 timeout → OutcomeTransportError，HTTPStatus 为 0
}

func TestProbeRequestShapeByProvider(t *testing.T) {
	// 桩服务器断言收到的 path 与 header：
	//   claude-* → /v1/messages + x-api-key + anthropic-version
	//   gpt-*    → /v1/chat/completions + Authorization: Bearer
	// 并断言请求体里的 model 是 ResolveProvider 返回的**净模型名**
	// （配置里写 my-alias@codex 时，发给上游的是 my-alias）
}

func TestProbeRedactsCredentialsInError(t *testing.T) {
	// 桩服务器回 401 且响应体里带 sk-xxxxxxxx
	// 断言 Result.ErrorMessage 含 [已脱敏]、不含原串
}

func TestProbeRejectsUnresolvableProvider(t *testing.T) {
	// 模型名无法归类 → 返回 error，且不发出任何 HTTP 请求（桩计数为 0）
}

func TestProbeLatencyRecorded(t *testing.T) {
	// 成功与失败都要有 LatencyMs > 0
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/availability/ -v`
Expected: 包不存在

- [ ] **Step 3: 实现 `Prober`**

按 Task 1 的实测契约构造请求：provider 决定端点、认证头与参数名。超时用 `context.WithTimeout` 而非 `http.Client.Timeout`——后者不可按次覆盖，而 `probe_timeout` 是可配的。

四态分类按 spec §3.2 表。判成功要求 HTTP 2xx **且**响应体能解析出非空 content/choices，两者缺一即 `bad_response`。

错因入库前过 `redactCredentials`——该函数当前在 `httpapi` 包（`sanitize.go:132`）。**不要** import `httpapi`（会成环：`httpapi` 要 import `availability` 拿状态机）。把 `redactCredentials` 与 `credentialRe` 下移到一个两边都能用的位置：新建 `internal/redact/redact.go`，`httpapi` 与 `availability` 都 import 它，并把 `httpapi/sanitize.go` 改为调用新位置。这是一次纯搬迁，现有 `sanitize_test.go` 的凭据用例必须继续通过。

读响应体要限长（现有 `cctest/client.go:17` 的 `maxErrorBodyBytes = 4 << 10` 是同类处理），防止上游回一整页 HTML 时把内存吃掉。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/availability/ ./internal/httpapi/ ./internal/redact/ -v`
Expected: PASS（含 `httpapi` 脱敏回归）

- [ ] **Step 5: Commit**

```bash
git add cctest-probe/internal/availability/ cctest-probe/internal/redact/ cctest-probe/internal/httpapi/sanitize.go cctest-probe/internal/httpapi/sanitize_test.go
git commit -m "feat(cctest-probe): 可用性单次探针与四态分类"
```

---

### Task 4: 存储层

**Files:**
- Modify: `cctest-probe/internal/store/migrations.go`
- Create: `cctest-probe/internal/store/availability.go`
- Test: `cctest-probe/internal/store/availability_test.go`

**Interfaces:**
- Consumes: 现有 `store.Store`、`store.New` 的迁移机制
- Produces:
  - `type Probe struct { ID int64; TierID, Model, Provider, Outcome string; HTTPStatus, LatencyMs int; ErrorMessage string; Manual bool; RoundVerdict string; ProbedAt int64 }`
  - `const RoundProbeSide = "probe_side"`（正常轮为空串）
  - `(s *Store) CreateProbes(ctx context.Context, probes []Probe) error` —— **批量**写入，一轮一次调用（见下）
  - `(s *Store) RecentProbes(ctx context.Context, tierID, model string, limit int) ([]Probe, error)` —— 按 `probed_at` 倒序
  - `(s *Store) LatestProbePerCombo(ctx context.Context) ([]Probe, error)`
  - `type ProbeStats struct { Total, Succeeded int; LatencyP50, LatencyP95 int }`
  - `(s *Store) ProbeStats(ctx context.Context, tierID, model string, since int64) (ProbeStats, error)` —— **剔除** `round_verdict = 'probe_side'` 的行
  - `(s *Store) DeleteProbesBefore(ctx context.Context, before int64) (int64, error)`

写入做成批量而非单条：`round_verdict` 要等整轮结果出齐才能定（spec §3.2.1），调度器本就是攒完一轮再落库。单条接口会诱使实施者边探边写，那样 `round_verdict` 就只能永远是空串。

- [ ] **Step 1: 写失败测试**

```go
func TestCreateAndRecentProbes(t *testing.T) {
	// 批量写 3 条，RecentProbes 按 probed_at 倒序返回，字段逐一回读相符
}

func TestLatestProbePerCombo(t *testing.T) {
	// 两个组合各写 3 条，返回 2 条且各为其组合最新
}

func TestProbeStatsExcludesProbeSide(t *testing.T) {
	// 写 4 条正常轮（3 ok + 1 failed）+ 2 条 probe_side
	// 断言 Total=4 而非 6，Succeeded=3
	// 这条是 spec §3.2.1「不计入可用率分母」的直接防线
}

func TestProbeStatsEmptyWindow(t *testing.T) {
	// since 之后无样本 → Total=0，调用方据此显示 null 而非 0%
}

func TestProbeStatsPercentiles(t *testing.T) {
	// 给定一组确定的 latency 值，断言 P50/P95 的确切取值
}

func TestDeleteProbesBeforeKeepsProbeRuns(t *testing.T) {
	// 同一库里写入 probe_runs 与 availability_probes 各若干
	// 删除后断言 availability_probes 过期行消失、**probe_runs 一行不少**
	// 这条必须有：清理写错表名不可逆（Review Focus 5）
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/store/ -run TestProbe -v`
Expected: 编译失败，`Probe` 未定义

- [ ] **Step 3: 加迁移**

在 `Migrations()` 返回切片**末尾**追加 spec §6.1 的建表语句与两个索引。注释照抄 spec 里的理由（为什么不复用 `probe_runs`、为什么 `outcome` 不加 CHECK、为什么 `round_verdict` 标在行上）。

现有 `applyMigrations` 已幂等，不需改动。

- [ ] **Step 4: 实现查询层**

`CreateProbes` 用单条事务批量插入——一轮 8 条各开一次事务在 SQLite 上会明显变慢，且中途失败会留下半轮数据而 `round_verdict` 语义要求整轮一致。

`ProbeStats` 在 SQL 层聚合，不把行拉回 Go 侧（窗口可能上千行）。百分位用 `ORDER BY latency_ms LIMIT 1 OFFSET (n*p/100)` 子查询；样本数为 0 时返回零值 `ProbeStats` 且不报错。

- [ ] **Step 5: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/store/ -v`
Expected: PASS（含既有用例全绿）

- [ ] **Step 6: Commit**

```bash
git add cctest-probe/internal/store/
git commit -m "feat(cctest-probe): availability_probes 表与查询层"
```

---

### Task 5: 状态机

**Files:**
- Create: `cctest-probe/internal/availability/state.go`
- Test: `cctest-probe/internal/availability/state_test.go`

**Interfaces:**
- Consumes: `store.Probe`、`store.RoundProbeSide`
- Produces:
  - `type State string`，取值 `StateUnknown = "unknown"`、`StateNormal = "normal"`、`StateWatching = "watching"`、`StateDown = "down"`、`StateProbeSide = "probe_side"`
  - `func ComputeState(probes []store.Probe, failThreshold, recoverThreshold int) State` —— 入参按 `probed_at` 倒序（最新在前），与 `RecentProbes` 的返回顺序一致
  - `func ConsecutiveFailures(probes []store.Probe) int` —— 供看板显示当前连败数

纯函数，不持有状态。重启后状态始终从库里的序列重算，无需恢复任何内存状态。

- [ ] **Step 1: 写失败测试**

表驱动，覆盖 spec §9「状态机」全部用例：

```go
func TestComputeState(t *testing.T) {
	cases := []struct {
		name             string
		probes           []store.Probe // 倒序，最新在前
		failThreshold    int
		recoverThreshold int
		want             State
	}{
		{"空序列判 unknown 而非 down", nil, 2, 2, StateUnknown},
		{"单次失败未达阈值判 watching", /*1 failed*/, 2, 2, StateWatching},
		{"连续两次失败判 down", /*2 failed*/, 2, 2, StateDown},
		{"down 后一次成功判 watching", /*ok, failed, failed*/, 2, 2, StateWatching},
		{"down 后两次成功判 normal", /*ok, ok, failed, failed*/, 2, 2, StateNormal},
		{"失败成功交替不判 down", /*failed, ok, failed, ok*/, 2, 2, StateWatching},
		{"全是 probe_side 判 unknown", /*3 probe_side*/, 2, 2, StateUnknown},
		{"最新是 probe_side 判 probe_side", /*probe_side, ok, ok*/, 2, 2, StateProbeSide},
		{"probe_side 夹在两次失败间仍判 down", /*failed, probe_side, failed*/, 2, 2, StateDown},
		{"probe_side 不洗绿已有的 down", /*probe_side 剔除后仍是连败*/, 2, 2, StateProbeSide},
		{"手工探针计入恢复计数", /*ok(manual), ok(manual), failed, failed*/, 2, 2, StateNormal},
	}
}

func TestConsecutiveFailures(t *testing.T) {
	// 连败数正确递增；probe_side 被跳过不打断计数；成功后归零
}
```

注意第 10 个 case 的意图：最新一条是 `probe_side` 时规则 2 短路返回 `StateProbeSide`，这正是「此刻我们对目标站无知」的表达——不能因为剔除后的历史是连败就报 `down`，也不能报 `normal`。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/availability/ -run 'TestComputeState|TestConsecutive' -v`
Expected: FAIL，`ComputeState` 未定义

- [ ] **Step 3: 实现 `ComputeState` 与 `ConsecutiveFailures`**

按 spec §7.1 的五条规则**顺序短路**求值。计数时跳过 `RoundProbeSide` 条目——不是算成功也不是算失败，是当它不存在。

在函数注释里写明为什么跳过而非计为成功：算成功会把真实的 `down` 洗回绿灯，算失败则等于没有抑制。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/availability/ -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add cctest-probe/internal/availability/state.go cctest-probe/internal/availability/state_test.go
git commit -m "feat(cctest-probe): 可用性五态状态机"
```

---

### Task 6: 调度器与同轮全失败判定

**Files:**
- Create: `cctest-probe/internal/availability/scheduler.go`
- Test: `cctest-probe/internal/availability/scheduler_test.go`
- Modify: `cctest-probe/internal/settings/settings.go`
- Test: `cctest-probe/internal/settings/settings_test.go`（追加）

**Interfaces:**
- Consumes: Task 3 的 `Prober.Probe`、Task 4 的 `store.CreateProbes`、`settings.Snapshot`
- Produces:
  - `(s *Snapshot) AvailSchedule(tierID string) *cron.Schedule` —— 可用性停用或档位不存在时返回 nil
  - `(s *Snapshot) AvailNextRun(tierID string, from time.Time) (time.Time, bool)`
  - `type ProbeExecutor interface { Probe(ctx context.Context, tier config.Tier, model string, timeout time.Duration) (Result, error) }` —— 测试缝，桩掉真实 HTTP。签名与 Task 3 的 `(*Prober).Probe` 逐字相同，`*Prober` 隐式满足它
  - `NewScheduler(ex ProbeExecutor, st *store.Store, live SnapshotSource, logger *slog.Logger) *Scheduler`
  - `(s *Scheduler) Start(ctx context.Context)` / `(s *Scheduler) Wait()`
  - `(s *Scheduler) TriggerManual(ctx context.Context, tierID, model string) error`
  - `(s *Scheduler) TriggerAll(ctx context.Context) ([]ComboResult, error)`
  - `type ComboResult struct { TierID, Model string; Outcome string; Error string }`

`SnapshotSource` 复用 `scheduler` 包已有的同名接口定义还是另立一个：**另立**。让 `availability` 不 import `scheduler`——两个调度器之间没有依赖关系，共享一个接口定义会在包图上造出一条假边。Go 的隐式接口满足让 `*settings.Live` 同时满足两者，无需改动 `settings`。

- [ ] **Step 1: 写快照层失败测试**

```go
func TestSnapshotAvailSchedule(t *testing.T) {
	// availability.enabled=false → 所有档位返回 nil
	// enabled=true 且档位有自身 cron → 用自身
	// enabled=true 且档位 cron 为空 → 回落 availability.cron
	// 档位 availability_models 为空 → 仍返回 schedule（空清单由调度器层跳过，不在快照层特判）
}

func TestSnapshotAvailNextRun(t *testing.T) {
	// 停用时返回 ok=false，供页面显示「永不触发」
}
```

- [ ] **Step 2: 实现快照层**

`newSnapshot` 里加 `availByTier map[string]*cron.Schedule`，构造方式照现有 `deepByTier`（预解析，解析失败则该档无节奏并留日志，不让整个快照构造失败）。

- [ ] **Step 3: 写调度器失败测试**

```go
func TestRoundVerdictAllTransportError(t *testing.T) {
	// 一轮 4 个组合全 transport_error → 落库 4 条均标 RoundProbeSide
}

func TestRoundVerdictPartialFailureNotSuppressed(t *testing.T) {
	// 3 个 transport_error + 1 个 ok → 全部正常轮（空串）
	// 3 个 transport_error + 1 个 http_error → 全部正常轮
	//   （http_error 证明网络是通的）
}

func TestRoundVerdictSingleComboNeverSuppressed(t *testing.T) {
	// 一轮只有 1 个组合且 transport_error → 正常轮
	// spec §3.2.1 的单组合边界。缺这条会导致单组合配置下永不标红
}

func TestSchedulerSkipsEmptyAvailabilityModels(t *testing.T) {
	// 某档 availability_models 为空 → 该档不产生任何探针
}

func TestSchedulerConcurrencyGate(t *testing.T) {
	// 并发闸门限制同时在飞的探针数不超过配置值
	// 用 ProbeExecutor 桩记录峰值并发，不用 sleep 比时
}

func TestSchedulerPreProbeErrorNotPersisted(t *testing.T) {
	// Prober 返回前置 error（provider 解析不出）→ 不落库、不计连败
	// spec §3.2 末段
}

func TestTriggerManualRejectsUnconfigured(t *testing.T) {
	// 未在配置中声明的 tier/model → 报错且不发请求
	// 这个端点若不校验，等于一个用我们 sk 对任意模型发请求的公开服务
}

func TestTriggerManualDedupe(t *testing.T) {
	// 去重窗口内重复触发 → 第二次报错
}

func TestTriggerAllIsOneRound(t *testing.T) {
	// 一键全测全 transport_error → 同样标 RoundProbeSide
}
```

- [ ] **Step 4: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/availability/ ./internal/settings/ -v`
Expected: FAIL，`NewScheduler` / `AvailSchedule` 未定义

- [ ] **Step 5: 实现调度器**

每分钟 tick，逐档判定 `AvailSchedule(tierID).Due(now)`。到点的档位把其 `EffectiveAvailabilityModels()` 全部组合并发探测，**攒齐一轮结果后**判定 `round_verdict`，再一次性 `CreateProbes`。

同轮判定规则（spec §3.2.1）：组合数 >= 2 且全部为 `OutcomeTransportError` 时，整轮标 `RoundProbeSide`；否则空串。

并发闸门独立于质量侧的 `schedule.concurrency`，用 `availability.concurrency`。容量在构造时固定（channel 容量不可变），与质量侧同理不开放热改。

手工单组合触发不适用同轮规则（组合数为 1），且 `manual` 列置 true。

- [ ] **Step 6: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/availability/ ./internal/settings/ -v`
Expected: PASS

- [ ] **Step 7: Commit**

```bash
git add cctest-probe/internal/availability/scheduler.go cctest-probe/internal/availability/scheduler_test.go cctest-probe/internal/settings/
git commit -m "feat(cctest-probe): 可用性调度器与同轮全失败抑制"
```

---

### Task 7: 到期清理

**Files:**
- Create: `cctest-probe/internal/availability/cleanup.go`
- Test: `cctest-probe/internal/availability/cleanup_test.go`

**Interfaces:**
- Consumes: Task 4 的 `store.DeleteProbesBefore`、`settings.Snapshot`
- Produces: `NewCleaner(st *store.Store, live SnapshotSource, logger *slog.Logger) *Cleaner`、`(c *Cleaner) Start(ctx context.Context)`、`(c *Cleaner) Wait()`、`(c *Cleaner) RunOnce(ctx context.Context) (int64, error)`

`RunOnce` 导出是为了能直接测一轮清理，不必等定时器。

- [ ] **Step 1: 写失败测试**

```go
func TestCleanupDeletesExpiredOnly(t *testing.T) {
	// retention_days=30，写入 31 天前与 29 天前各若干
	// RunOnce 后断言只有 31 天前的消失
}

func TestCleanupDisabledWhenZero(t *testing.T) {
	// retention_days=0 → 一行不删（0 = 不清理）
}

func TestCleanupNeverTouchesProbeRuns(t *testing.T) {
	// 库里同时有过期的 probe_runs 与 availability_probes
	// RunOnce 后 probe_runs 一行不少
	// 与 Task 4 的同名防线重复是故意的：一个护查询层、一个护调用层
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/availability/ -run TestCleanup -v`
Expected: FAIL，`NewCleaner` 未定义

- [ ] **Step 3: 实现 `Cleaner`**

`Start` 先立刻跑一次再起每小时定时器——不先跑的话，重启频繁的环境里清理永远不发生（spec §6.3）。

每次从快照重取 `retention_days`（可被管理员改），`<= 0` 时跳过。删除行数 > 0 时记一条 Info 日志。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/availability/ -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add cctest-probe/internal/availability/cleanup.go cctest-probe/internal/availability/cleanup_test.go
git commit -m "feat(cctest-probe): 可用性探针到期清理"
```

---

### Task 8: 覆盖层（运行时可改配置）

**Files:**
- Modify: `cctest-probe/internal/config/override.go`
- Test: `cctest-probe/internal/config/override_test.go`（追加）

**Interfaces:**
- Consumes: Task 2 的 `AvailabilityConfig`
- Produces:
  - `Override` 新增 `AvailEnabled *bool`、`AvailCron *string`、`AvailFailThreshold *int`、`AvailRecoverThreshold *int`、`AvailRetentionDays *int`、`AvailProbeTimeoutSec *int`（JSON key 见 spec §5.4）
  - `TierOverride` 新增 `AvailabilityModels *[]string`、`AvailabilityCron *string`

- [ ] **Step 1: 写失败测试**

```go
func TestAvailabilityOverrideAcceptsEmptyModels(t *testing.T) {
	// AvailabilityModels 指向空切片 → **被接受**
	// 与质量 Models 清空被拒绝相反（spec §5.4）
	// 语义：这个档位不做可用性检测，是合法的明确意图
}

func TestQualityModelsStillRejectsEmpty(t *testing.T) {
	// 回归：质量 Models 清空仍被拒绝，不因本次改动而放宽
}

func TestAvailabilityCronOverrideEmptyFallsBack(t *testing.T) {
	// AvailabilityCron 覆盖成空串 → 回落兜底节奏，不报错
}

func TestAvailabilityOverrideRejectsOrphanTier(t *testing.T) {
	// 覆盖引用 yaml 中不存在的档位 → 拒绝（沿用现有孤儿覆盖规则）
}

func TestAvailabilityOverrideRevalidates(t *testing.T) {
	// 覆盖后配置不合法（如 fail_threshold=0、cron 不可解析）→ 拒绝
	// 且断言 base 未被就地修改（现用配置不受影响）
}

func TestProbeTimeoutSecOverride(t *testing.T) {
	// 整数秒正确转成 time.Duration
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/config/ -run 'TestAvailabilityOverride|TestQualityModels|TestProbeTimeoutSec' -v`
Expected: FAIL，字段未定义

- [ ] **Step 3: 实现覆盖叠加**

`applyScalarOverrides` 加六个可用性标量。`applyTierOverrides` 加两个档位字段。

**关键差异**：`AvailabilityModels` 非 nil 时直接赋值，**不检查长度**。质量 `Models` 那里有一句「清空等于让该档静默停止检测」的拒绝，可用性这里**不要**抄。在代码里就地写注释说明差异，否则下一个读到这段的人会以为是漏了校验。

`AvailProbeTimeoutSec` 用 `time.Duration(*v) * time.Second` 转换。

`concurrency` 不开放覆盖（spec §5.4 末段），不要加字段。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/config/ -v`
Expected: PASS（含既有覆盖用例全绿）

- [ ] **Step 5: Commit**

```bash
git add cctest-probe/internal/config/override.go cctest-probe/internal/config/override_test.go
git commit -m "feat(cctest-probe): 可用性配置运行时覆盖"
```

---

### Task 9: 脱敏出口与端点

**Files:**
- Modify: `cctest-probe/internal/httpapi/sanitize.go`
- Create: `cctest-probe/internal/httpapi/availability.go`
- Modify: `cctest-probe/internal/httpapi/server.go`
- Test: `cctest-probe/internal/httpapi/sanitize_test.go`（追加）
- Test: `cctest-probe/internal/httpapi/availability_test.go`

**Interfaces:**
- Consumes: Task 4 的 `store.Probe` 与查询方法、Task 5 的 `ComputeState`、Task 6 的 `Scheduler.TriggerManual`/`TriggerAll`
- Produces:
  - `type ProbeView struct{...}`（字段见 spec §7.2，敏感字段指针 + omitempty）
  - `SanitizeProbe(p store.Probe, isAdmin bool) ProbeView`、`SanitizeProbes([]store.Probe, bool) []ProbeView`
  - `const ProbeClassOK = "ok"`、`ProbeClassFailed = "failed"`、`ProbeClassNoData = "no_data"`
  - `type AvailTrigger interface { TriggerManual(ctx, tierID, model string) error; TriggerAll(ctx) ([]availability.ComboResult, error) }`
  - 四个端点（见下表）

| 方法 | 路径 | 鉴权 |
|------|------|------|
| `GET` | `/api/availability` | 无（内容脱敏） |
| `GET` | `/api/availability/probes` | 无（内容脱敏） |
| `POST` | `/api/availability/probe` | 管理员 |
| `POST` | `/api/availability/probe-all` | 管理员 |

- [ ] **Step 1: 写脱敏失败测试**

```go
func TestSanitizeProbeHidesAdminFields(t *testing.T) {
	// isAdmin=false 时序列化 JSON，断言以下键**完全不存在**
	// （断言键缺失，不是断言值为零）：
	//   http_status / error_message / provider / manual / round_verdict
}

func TestSanitizeProbeOutcomeMerging(t *testing.T) {
	// 按 spec §7.2 的表：
	//   ok                                  → ok
	//   http_error / bad_response / transport_error（正常轮） → failed
	//   任意 outcome + round_verdict=probe_side → no_data
}

func TestSanitizeProbeProbeSideIsNoDataNotFailed(t *testing.T) {
	// 单拎一条：probe_side 对未登录必须是 no_data
	// 归成 failed 等于在公开页凭空指控自己的服务挂了（产品底线）
}

func TestSanitizeProbeRedactsForAdmin(t *testing.T) {
	// isAdmin=true 时 error_message 仍抹凭据
}
```

- [ ] **Step 2: 写端点失败测试**

```go
func TestAvailabilityOverviewSkeleton(t *testing.T) {
	// 从未探测过的组合也要出现在响应里（以配置为骨架）
	// state=unknown，latest=null，uptime_24h=null
	// 否则看不出是「没探」还是「没配」
}

func TestAvailabilityOverviewDisabled(t *testing.T) {
	// availability.enabled=false → 仍返回骨架而非 500
	// enabled 字段为 false，next_probe 为 0
}

func TestAvailabilityOverviewUptimeNullWhenNoValidSample(t *testing.T) {
	// 窗口内全是 probe_side → uptime_24h 为 null 而非 0
	// 报 0% 等于说服务全程挂着，而真相是我们没有有效观测
}

func TestAvailabilityProbesRejectsUnconfigured(t *testing.T) {
	// /api/availability/probes 对未配置组合返回 400，防枚举
}

func TestTriggerProbeRejectsUnconfigured(t *testing.T) {
	// POST /api/availability/probe 未配置组合 → 400
}

func TestTriggerProbeDedupeReturns409(t *testing.T) {
	// 去重窗口内重复触发 → 409（时机冲突，不是请求有问题）
}
```

- [ ] **Step 3: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/httpapi/ -v`
Expected: FAIL，`SanitizeProbe` 未定义

- [ ] **Step 4: 实现脱敏与端点**

`SanitizeProbe` 照现有 `SanitizeRun` 的写法：敏感字段指针 + omitempty，未登录时置 nil 使键消失。`RoundVerdict` 对未登录也不下发——它是内部判据，`no_data` 已把结论说完。

`/api/availability` 的响应形状照 spec §7.3。`next_probe` 取 `snap.AvailNextRun`，不可达时为 0——节奏可改，「被改成永不触发」必须看得见。

`uptime_24h` 由 `ProbeStats` 算；`Total=0` 时给 JSON `null` 而非 0（用 `*float64`）。

- [ ] **Step 5: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/httpapi/ -v`
Expected: PASS（含既有端点用例全绿）

- [ ] **Step 6: Commit**

```bash
git add cctest-probe/internal/httpapi/
git commit -m "feat(cctest-probe): 可用性端点与脱敏出口"
```

---

### Task 10: public.enabled 中间件（唯一触及质量侧的改动）

**Files:**
- Modify: `cctest-probe/internal/httpapi/server.go`
- Test: `cctest-probe/internal/httpapi/server_test.go`（追加）

**Interfaces:**
- Consumes: `settings.Live`、`Auth.IsAdmin`
- Produces: 一个包内中间件，包装公开读端点

现状：`public.enabled` 是死开关，配置页能改但没有任何端点检查它（`internal/httpapi/` 零引用）。spec §7.3.1 要求补上，**质量侧与可用性侧都补**。这是本计划唯一一处改动质量侧既有行为的地方。

- [ ] **Step 1: 写失败测试**

```go
func TestPublicDisabledBlocksPublicEndpoints(t *testing.T) {
	// public.enabled=false + 未登录 → 以下六个端点全 404：
	//   /api/config /api/overview /api/detail /api/runs
	//   /api/availability /api/availability/probes
	// 用 404 而非 403：403 等于确认了这里有东西
}

func TestPublicDisabledAllowsAdmin(t *testing.T) {
	// public.enabled=false + 管理员 → 六个端点全部正常返回
}

func TestPublicDisabledKeepsHealthz(t *testing.T) {
	// public.enabled=false + 未登录 → /api/healthz 仍 200
	// **这条必须有**：被 404 会导致 k8s 反复重启 Pod
}

func TestPublicDisabledKeepsLogin(t *testing.T) {
	// public.enabled=false + 未登录 → /api/login、/api/session 仍可用
	// 否则管理员被锁在门外
}

func TestPublicEnabledUnchanged(t *testing.T) {
	// public.enabled=true → 四个质量端点行为与改动前完全一致（回归）
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/httpapi/ -run TestPublic -v`
Expected: FAIL（当前开关不生效，未登录仍能拿到 200）

- [ ] **Step 3: 实现中间件**

在 `NewServer` 里为六个公开读端点套一层：`public.enabled == false && !auth.IsAdmin(r)` 时回 404。

**不得包装**：`/api/healthz`（k8s 探针不带 cookie）、`/api/login`、`/api/logout`、`/api/session`、全部 `RequireAdmin` 端点。

`public.enabled` 每次请求从快照现取（管理员可在页面上改），不在构造时读死。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/httpapi/ -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add cctest-probe/internal/httpapi/server.go cctest-probe/internal/httpapi/server_test.go
git commit -m "feat(cctest-probe): 让 public.enabled 对公开端点生效"
```

---

### Task 11: 配置视图与装配

**Files:**
- Modify: `cctest-probe/internal/httpapi/settings.go`
- Modify: `cctest-probe/cmd/cctest-probe/main.go`
- Test: `cctest-probe/internal/httpapi/settings_test.go`（追加）

**Interfaces:**
- Consumes: Task 2 的配置结构、Task 6 的 `availability.NewScheduler`、Task 7 的 `availability.NewCleaner`
- Produces:
  - `settingsView` 新增 `Availability availabilitySettingsView`
  - `tierSettingsView` 新增 `AvailabilityModels []string`、`AvailabilityModelsYAML []string`、`AvailabilityCron string`、`AvailabilityCronYAML string`、`EffectiveAvailabilityCron string`、`AvailNextRun int64`

- [ ] **Step 1: 写失败测试**

```go
func TestSettingsViewIncludesAvailabilityYAMLBaseline(t *testing.T) {
	// 每个可用性字段都有 *_yaml 兄弟字段，值取自 live.Base()
	// 这类「文件给初值、库为准」设计的经典翻车点是运维改了 yaml 没反应查不出原因
}

func TestSettingsViewNeverLeaksSK(t *testing.T) {
	// 回归 + 新字段：序列化后不含任何 sk / api_key 字样
	// settingsView 这个结构体本身就是「配置页能看到什么」的边界
}

func TestSettingsViewAvailNextRunZeroWhenDisabled(t *testing.T) {
	// availability.enabled=false → AvailNextRun 为 0，页面据此显示「已停用」
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/httpapi/ -run TestSettingsView -v`
Expected: FAIL，字段未定义

- [ ] **Step 3: 扩配置视图**

照现有 `scheduleView` 的写法，每项配一个 `*_yaml` 兄弟字段。`concurrency` 只读（不可覆盖）。

- [ ] **Step 4: 装配**

`main.go` 里在现有质量调度器之后：构造 `availability.Prober`（注入带超时的 `http.Client`）、`availability.NewScheduler`、`availability.NewCleaner`，各自 `Start(ctx)`，并在关停路径 `Wait()`。

`availability.enabled=false` 时**仍然构造并 Start**：调度器内部按快照判定是否派发，这样运行时打开开关不需要重启。清理任务同理照跑（过期数据该清的还得清）。

HTTP server 的 `AvailTrigger` 参数传可用性调度器。

- [ ] **Step 5: 运行测试与构建确认通过**

Run: `cd cctest-probe && go build ./... && go test ./... -v`
Expected: 构建成功，全部测试 PASS

- [ ] **Step 6: Commit**

```bash
git add cctest-probe/internal/httpapi/settings.go cctest-probe/internal/httpapi/settings_test.go cctest-probe/cmd/cctest-probe/main.go
git commit -m "feat(cctest-probe): 可用性配置视图与服务装配"
```

---

### Task 12: 前端看板与气泡

**Files:**
- Modify: `cctest-probe/web/src/lib/types.ts`
- Modify: `cctest-probe/web/src/lib/api.ts`
- Create: `cctest-probe/web/src/lib/availability.ts`
- Create: `cctest-probe/web/src/pages/Availability.tsx`
- Create: `cctest-probe/web/src/components/ProbeTooltip.tsx`
- Modify: `cctest-probe/web/src/App.tsx`
- Modify: `cctest-probe/web/src/shell/AppLayout.tsx`
- Modify: `cctest-probe/web/src/styles/theme.css`

**Interfaces:**
- Consumes: Task 9 的四个端点与 `ProbeView` 形状
- Produces: `/availability` 与 `/embed/availability` 两个可访问路由

- [ ] **Step 1: 加类型与 API 调用**

`types.ts` 加 `ProbeView`、`AvailabilityModel`、`AvailabilityTier`、`AvailabilityResponse`，字段与 Task 9 的 Go 结构逐一对齐。管理员专属字段标成可选（`?`）——未登录时键不存在。

`api.ts` 加 `fetchAvailability()`、`fetchProbes(tier, model)`、`triggerAvailProbe(tier, model)`、`triggerAvailProbeAll()`。

- [ ] **Step 2: 加五态映射**

`lib/availability.ts` 导出 `stateTone(state): 'good'|'warn'|'bad'|'void'` 与 `stateLabel(state): string`，按 spec §8.2 的表。

`unknown` 与 `probe_side` 同为 `void` 色但**文案必须不同**（「从未探测」vs「探针侧异常」）：对运维的下一步动作指向完全不同。

- [ ] **Step 3: 写看板页**

`pages/Availability.tsx` 结构照 `pages/Overview.tsx`：按档位分区、每档卡片网格。卡面信息层级见 spec §8.2。

档位的 `availability_models` 为空时，该档显示明确空态文案（「该档位未配置可用性检测」），**不是**让档位整个消失——消失会让人以为配置丢了。

嵌入模式（`useSession().embedded`）下定时自刷，非嵌入模式不自刷（照现有 Overview 的处理）。可用性是分钟级数据，自刷间隔取 1 分钟而非 5 分钟。

- [ ] **Step 4: 写详情气泡**

`components/ProbeTooltip.tsx` 用 antd `Popover`（不是 `Tooltip`——要装多行且鼠标要能移进去读），内容见 spec §8.3。**气泡内不提供跳转**。

失败条目的 HTTP 状态码与错因原文仅在 `isAdmin` 时渲染。未登录时这两项的键根本不存在，故用可选链读取即可，不需要额外判空分支。

- [ ] **Step 5: 加路由**

`App.tsx` 加两处：

1. 普通树里 `AppLayout` 下加 `/availability`，**不加** `RequireAdmin`（双角色页面）。
2. `/embed` 树里加 `<Route path="availability" element={<Availability />} />`，**必须排在现有 `path="*"` 通配之前**（`App.tsx:44`）——排在后面会被吞掉并静默跳回质量总览。

`AppLayout.tsx` 菜单加「可用性」一项。

- [ ] **Step 6: 加样式**

`theme.css` 复用现有 `mcard` 族类名，按需加可用性专属的 uptime 文本与状态大字样式。不新建一套平行的卡片样式。

- [ ] **Step 7: 构建确认通过**

Run: `cd cctest-probe/web && bun install && bun run build`
Expected: 构建成功，无 TypeScript 错误

- [ ] **Step 8: Commit**

```bash
git add cctest-probe/web/src/ cctest-probe/web/src/styles/theme.css
git commit -m "feat(cctest-probe): 可用性看板页与详情气泡"
```

---

### Task 13: 配置段与端到端验收

**Files:**
- Create: `cctest-probe/web/src/pages/settings/AvailabilitySection.tsx`
- Modify: `cctest-probe/web/src/pages/Settings.tsx`

**Interfaces:**
- Consumes: Task 11 的 `settingsView` 可用性字段、Task 8 的 `Override` JSON key
- Produces: 配置页上的可用性段，与质量段共用同一个保存动作

- [ ] **Step 1: 写配置段子组件**

`AvailabilitySection.tsx` 接收当前视图与 onChange，渲染 spec §8.4 的可改项：总开关、兜底 cron、探针超时、两个阈值、保留天数、每档的可用性模型清单与 cron。

拆成独立文件的理由是 `Settings.tsx` 已 470 行，内联会到 700 行上下（超出 500 行软约束）。但**只拆组件，不拆路由、不拆保存动作**。

每项并排显示 yaml 初值与当前生效值（照质量段现有写法）。

可用性模型清单**允许清空**，且清空时要有明确提示文案说明后果（该档不再做可用性检测）——与质量清单清空被拒绝的行为不同，不给提示的话用户会以为是 bug。

`public.enabled` 开关旁加警示文案：「关闭后所有嵌入页对客户不可见」。Task 10 让这个开关真正生效了，而它此前是死的，误关的后果从「无」变成「客户 iframe 全部白屏」。

- [ ] **Step 2: 引入到配置页**

`Settings.tsx` 引入该组件。保存仍是整页一次 `POST /api/settings`，带完整 override（质量段 + 可用性段）。**不要**为可用性段单开保存按钮——同一份 revision 两个入口会互相覆盖。

- [ ] **Step 3: 构建确认通过**

Run: `cd cctest-probe/web && bun run build`
Expected: 构建成功

- [ ] **Step 4: 后端全量验证**

Run: `cd cctest-probe && go build ./... && go test ./... && go vet ./...`
Expected: 全绿

- [ ] **Step 5: 端到端人工验收**

按 spec §10 的 11 条逐条验收。以下四条最容易漏，单独列出：

1. **第 5 条**：`/embed/availability` 打开后无顶栏无菜单，且按未登录角色渲染（无错因、无状态码、无手工触发按钮）。
2. **第 9 条**：把 `target_url` 临时改成不可达地址（或断容器网络），确认整轮判为 `probe_side`：卡片显示「探针侧异常」而**不是**故障色，连败数不增长，可用率不被拉低。
3. **第 10 条**：关掉 `public.enabled`，确认未登录访问 `/` 与 `/availability` 显示明确的「公开页已关闭」态，管理员登录后一切正常，且 `/api/healthz` 仍返回 200。
4. **第 11 条**：在 `down` 状态下手工触发一次成功探针，确认状态变为 `watching` 而非直接 `normal`（`recover_threshold=2` 的行为）。

验收中发现偏差，修复后重跑对应那条，不要只改代码不复验。

- [ ] **Step 6: Commit**

```bash
git add cctest-probe/web/src/pages/
git commit -m "feat(cctest-probe): 可用性配置段"
```

---

## 执行提示

**Task 1 不可跳过。** 它不写生产代码，容易被当成可选的调研步骤跳过去，但 Task 3 的请求体是照它的实测结果写死的。猜错的表现是 codex 档位全常红，排查时会先怀疑目标站、再怀疑网络、最后才想到是自己的请求不合法——这条路很长。

**三处与质量侧行为刻意不同，不要"顺手统一"：**

| 处 | 质量侧 | 可用性侧 | 所在 |
|---|---|---|---|
| 模型清单清空 | 拒绝 | 接受（= 该档不做可用性检测） | Task 8 |
| 失败重试 | 平台错误退避重试 | 不重试（连败阈值已承担抗抖动） | Task 3 |
| 记录删除 | 永不删 | 按保留天数真删 | Task 7 |

**`round_verdict` 要求整轮一起落库。** Task 4 的 `CreateProbes` 刻意只给批量接口，就是为了挡住"边探边写"的写法——那样 `round_verdict` 只能永远是空串，Task 6 的抑制逻辑会变成死代码而测试仍然能过（因为测试直接构造 Probe 切片）。实施 Task 6 时确认探针结果是攒齐一轮再写。

**`redactCredentials` 的搬迁（Task 3 Step 3）会动 `httpapi`。** 这是一次纯位置迁移，不改行为。搬完务必跑 `go test ./internal/httpapi/` 确认既有凭据脱敏用例全绿。

**前端路由顺序（Task 12 Step 5）。** `/embed/availability` 排在 `path="*"` 之后会被静默吞掉并跳回质量总览，表现像"路由没生效"，很容易让人去改别的地方。写完立刻在浏览器里访问一次确认。
