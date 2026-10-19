# cctest-probe 模型探测监控 Portal 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 新建独立子服务 `cctest-probe/`，按两档位 × 四模型定时调 cctest.ai 探测模型掺假/降智，结果落 SQLite，Portal 双角色展示。

**Architecture:** 独立 Go 模块 + 独立容器，与主站零代码耦合。进程内 cron 调度两档节奏（浅测/深测）→ cctest.ai 异步两段式 API（POST 拿 taskId，轮询到 done）→ SQLite 留痕 → HTTP API 按角色脱敏下发 → React 前端 `go:embed` 进二进制。

**Tech Stack:** Go 1.25.1、`github.com/glebarez/go-sqlite` v1.21.2（driver 名 `sqlite`）、`gopkg.in/yaml.v3` v3.0.1、`github.com/joho/godotenv` v1.5.1、`github.com/stretchr/testify` v1.11.1；前端 React 19 + antd 5.22.5 + Vite 6 + TypeScript 5.7。

**Spec:** `docs/superpowers/specs/2026-10-19-cctest-probe-portal-design.md`

## Global Constraints

- Go 模块路径 `github.com/QuantumNous/new-api/cctest-probe`，Go 1.25.1。
- 依赖版本与 ops-site 逐一对齐，不引入 ops-site 没有的新依赖。cron 自行实现，不引 cron 库；图表自绘，不引图表库。
- 不 import 主站包、不 import ops-site/token-portal 任何包、不读它们的数据库。
- 环境变量前缀统一 `CCP_`。
- 配置文件 `probe.yaml` 进仓且**不得含任何密钥**；密钥只经 `.env` 与 `${VAR}` 占位符注入。
- 日志**绝不打印** sk / `cct-` key 的值，只打印长度或掩码。
- `provider` 必须显式传给 cctest，合法取值**只有** `claude` 和 `codex`（spec §3.6，实测）。
- 浅测与深测的 `total` 不可直接比较，趋势图不得画在同一条线上（spec §3.7，实测）。
- 本服务私有 SQLite，**不适用**主站三库兼容铁律；用 `database/sql`，不用 GORM。
- 前端只做中文，不引 i18next。
- 所有 Go 测试用 `stretchr/testify`：`require` 做 setup 与致命断言，`assert` 做值检查。

## Review Focus

spec 隐含但任务测试未必覆盖的输入与失败模式，按"最可能咬到人"排序。每条都已在对应 Task 中补了测试。

1. **未登录响应泄漏敏感字段** — 新增一个返回 run 数据的端点时忘记过脱敏出口，11 维或 tokenAudit 直接下发给公网。期望：所有返 run 的端点统一经 `sanitize`，测试遍历端点断言键不存在（Task 9）。
2. **cctest 返回未知 `verdictKey`** — spec §12 已知浅测可能有未观测到的第三种取值。期望：未知取值按"未知判定"降级显示，不 panic、不丢记录（Task 4、Task 11）。
3. **重启时 in-flight 任务被重发** — credit 已扣却重新 POST，白烧钱。期望：恢复只轮询不重发；taskId 已失效则收尾为 `platform_error`（Task 7）。
4. **cron 在月末/整点边界误触发或漏触发** — 自实现 cron 的典型 bug 区。期望：`*/n` 与区间在边界上行为确定（Task 5）。
5. **目标站返回 503 被误判为平台故障** — 把"我们服务有问题"记成"监控系统失效"，异常被掩盖。期望：cctest 跑完并报告 target 错误时记 `target_error`，cctest 自身不可达才记 `platform_error`（Task 6）。

## File Structure

```
cctest-probe/
  go.mod                             模块定义，依赖对齐 ops-site
  probe.yaml                         配置（进仓，无密钥）
  .env.example                       密钥模板
  .gitignore                         .env / data/ / web/dist
  Dockerfile                         三阶段：前端构建 → Go 编译 → 运行时
  ccp-dev.sh                         本地起后端+前端 dev server
  cmd/cctest-probe/main.go           装配：.env → config → store → scheduler → http
  internal/config/config.go          probe.yaml 结构体、env 占位符展开、启动校验
  internal/config/provider.go        模型名 → provider 归类（claude/codex）
  internal/cctest/client.go          cctest.ai API client（标准库 net/http）
  internal/cctest/types.go           请求/响应类型，两套 verdict 体系
  internal/store/migrations.go       DDL 切片（仿 ops-site latmon/migrations.go）
  internal/store/store.go            打开库 + 执行迁移 + 写入
  internal/store/query.go            主看板 / 详情页 / 历史的读取
  internal/scheduler/cron.go         5 字段 cron 解析与 due 判定
  internal/scheduler/scheduler.go    两档节奏触发、并发闸门、重启恢复
  internal/scheduler/runner.go       单任务状态机：POST → 轮询 → 落库 → 失败分类
  internal/httpapi/server.go         路由装配、静态资源
  internal/httpapi/auth.go           管理密码、session、失败限速
  internal/httpapi/sanitize.go       统一脱敏出口（唯一允许产出对外 run 数据的地方）
  internal/httpapi/handlers.go       各端点 handler
  internal/web/embed.go              go:embed 前端产物
  web/                               React 前端（结构仿 token-portal/web）
  data/                              SQLite 文件（挂卷，gitignore）
```

责任边界：`config` 只管"读进来并验对"，`cctest` 只管"和外部 API 说话"，`store` 只管持久化，`scheduler` 只管"何时跑、跑的状态机"，`httpapi` 只管"对外怎么说"。

`sanitize.go` 是深模块——接口只有一个函数，却承担全部权限语义。跑一遍 deletion test：删掉它把逻辑内联回各 handler，复杂度不是被消除而是扩散到每个端点，且新增端点必然漏。该保留。

---

### Task 1: 模块骨架与配置文件

**Files:**
- Create: `cctest-probe/go.mod`, `cctest-probe/probe.yaml`, `cctest-probe/.env.example`, `cctest-probe/.gitignore`

**Interfaces:**
- Consumes: 无（首个任务）
- Produces: 模块路径 `github.com/QuantumNous/new-api/cctest-probe`；`probe.yaml` 的字段名供 Task 2 的结构体 tag 对齐

- [ ] **Step 1: 建 `go.mod`**

模块路径 `github.com/QuantumNous/new-api/cctest-probe`，`go 1.25.1`。require：`github.com/glebarez/go-sqlite v1.21.2`、`gopkg.in/yaml.v3 v3.0.1`、`github.com/joho/godotenv v1.5.1`、`github.com/stretchr/testify v1.11.1`。不加 `replace` 指向主站（本服务不 import 主站）。

- [ ] **Step 2: 建 `probe.yaml`**

内容照抄 spec §4.4 的配置示例（`target_url`、`cctest.*`、`schedule.shallow/deep`、`schedule.concurrency`、`default_models` 四模型、`tiers` 两档、`public.*`）。sk 字段写 `${CCP_SK_TIER1}` / `${CCP_SK_TIER2}` 占位符，**不写真实密钥**。

- [ ] **Step 3: 建 `.env.example` 与 `.gitignore`**

`.env.example` 列 spec §4.4 的全部 `CCP_*` 变量名，值留空或写 `...`。`.gitignore` 含 `.env`、`data/`、`web/dist/`、`web/node_modules/`。

- [ ] **Step 4: 验证模块可解析**

Run: `cd cctest-probe && go mod tidy && go list ./...`
Expected: 无 error（此时无 Go 源码，输出为空或仅模块名）

- [ ] **Step 5: Commit**

提交 `cctest-probe/` 全部新文件，消息 `feat(cctest-probe): 模块骨架与配置模板`。

---

### Task 2: 配置加载与启动校验

**Files:**
- Create: `cctest-probe/internal/config/config.go`, `cctest-probe/internal/config/config_test.go`

**Interfaces:**
- Consumes: Task 1 的 `probe.yaml` 字段名
- Produces:
  - `type Config struct` 含 `TargetURL string`、`CCTest CCTestConfig`、`Schedule ScheduleConfig`、`DefaultModels []string`、`Tiers []Tier`、`Public PublicConfig`
  - `type Tier struct { ID, Name, SK string; Models []string }`
  - `type CCTestConfig struct { APIKey, BaseURL string; PollInterval, TaskTimeout time.Duration; MaxRetries int }`
  - `type ScheduleConfig struct { Shallow, Deep RhythmConfig; Concurrency int }`
  - `type RhythmConfig struct { Cron string; AttributionOnly, CheckTokenUsage, Enabled bool }`
  - `type PublicConfig struct { Enabled bool; RetentionDays int }`
  - `func Load(yamlPath string) (*Config, error)` — 读 yaml、展开 `${VAR}`、校验
  - `func (t Tier) EffectiveModels(defaults []string) []string` — `Models` 非空则用之，否则用 `defaults`

- [ ] **Step 1: 写失败测试**

```go
func TestLoad_ExpandsEnvPlaceholder(t *testing.T) {
	t.Setenv("CCP_SK_TIER1", "sk-from-env")
	path := writeTempYAML(t, `
target_url: https://api.example.com
cctest:
  api_key: cct-test
  poll_interval: 3s
  task_timeout: 15m
  max_retries: 2
schedule:
  shallow: {cron: "0 */4 * * *", attribution_only: true, enabled: true}
  deep: {cron: "0 3 * * *", check_token_usage: true, enabled: true}
  concurrency: 1
default_models: [claude-opus-5-5]
tiers:
  - {id: tier1, name: "1 档", sk: "${CCP_SK_TIER1}"}
`)
	got, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, "sk-from-env", got.Tiers[0].SK)
}

func TestLoad_InlineSKAlsoWorks(t *testing.T)
// sk 直接写字面值时原样保留

func TestLoad_RejectsMissingEnvVar(t *testing.T)
// ${CCP_SK_NOPE} 未设置 → error 消息含变量名 CCP_SK_NOPE

func TestLoad_ValidationFailures(t *testing.T) {
	// 表驱动，每条一个 spec §4.5 的校验规则，断言 error 非 nil 且消息含关键词：
	// 空 target_url / target_url 非法 URL / api_key 不以 cct- 开头 /
	// tier id 重复 / tier sk 为空 / 生效模型集合为空 / 同 tier 内模型重复
}

func TestEffectiveModels_FallsBackToDefaults(t *testing.T) {
	// Tier.Models 为空 → 返回 defaults；非空 → 返回自身
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/config/ -run TestLoad -v`
Expected: FAIL，`undefined: Load`

- [ ] **Step 3: 实现 `config.go`**

yaml tag 对齐 Task 1 的字段名。`${VAR}` 展开**只作用于** `cctest.api_key` 和 `tiers[].sk` 两处——其他字段不该引 env，全文档展开会让配置行为难预测。校验失败的 error 消息必须指出是哪个 tier、违反哪条规则。cron 字符串的可解析性校验留到 Task 5 回填（此处仅校验非空）。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/config/ -v`
Expected: PASS

- [ ] **Step 5: Commit**

提交 `cctest-probe/internal/config/`，消息 `feat(cctest-probe): 配置加载、env 占位符展开与启动校验`。

---

### Task 3: 模型名到 provider 的归类

**Files:**
- Create: `cctest-probe/internal/config/provider.go`, `cctest-probe/internal/config/provider_test.go`
- Modify: `cctest-probe/internal/config/config.go`（校验阶段接入）

**Interfaces:**
- Consumes: Task 2 的 `Config` / `Tier`
- Produces:
  - `const ProviderClaude = "claude"`、`const ProviderCodex = "codex"`
  - `func ResolveProvider(model string) (provider, cleanModel string, err error)` — 解析 `模型名` 或 `模型名@provider` 覆盖语法

独立成 Task 的理由：它承载一条实测结论（spec §3.6，provider 必须显式传且只有两个合法值）。错了整条 GPT 检测链路会静默走错流程——cctest 不报错，只是按 claude 流程测 GPT 模型，结果全部失真。值得独立的测试闸门。

- [ ] **Step 1: 写失败测试**

```go
func TestResolveProvider(t *testing.T) {
	cases := []struct {
		in           string
		wantProvider string
		wantModel    string
		wantErr      bool
	}{
		{"claude-opus-5-5", "claude", "claude-opus-5-5", false},
		{"claude-sonnet-5-5", "claude", "claude-sonnet-5-5", false},
		{"gpt-6.1-sol", "codex", "gpt-6.1-sol", false},
		{"gpt-6-astra", "codex", "gpt-6-astra", false},
		{"codex-auto-review", "codex", "codex-auto-review", false},
		{"my-alias@codex", "codex", "my-alias", false},
		{"weird-name@claude", "claude", "weird-name", false},
		{"gemini-2-pro", "", "", true},
		{"my-alias", "", "", true},
		{"my-alias@openai", "", "", true},
		{"my-alias@", "", "", true},
		{"", "", "", true},
	}
	// 逐条断言 provider / cleanModel / err
}
```

`my-alias@openai` 必须报错：实测 cctest 对 `provider: openai` 返回 `400 {"error":"provider must be \"claude\" or \"codex\""}`，在本地拦住比等上游 400 更早暴露配置错误。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/config/ -run TestResolveProvider -v`
Expected: FAIL，`undefined: ResolveProvider`

- [ ] **Step 3: 实现 `provider.go`**

`@` 后的显式覆盖优先于前缀推断；覆盖值只接受两个合法常量，其余一律 error。前缀推断规则：`claude-` → claude，`gpt-` 或 `codex-` → codex，其余 error。error 消息要提示"可用 `模型名@claude` 或 `模型名@codex` 显式指定"，否则用户面对 alias 模型名时不知道出路。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/config/ -v`
Expected: PASS

- [ ] **Step 5: 接进配置校验**

在 `Load` 的校验阶段对每个 tier 的生效模型逐个调 `ResolveProvider`，不可归类即启动失败。补测试：配置里含 `gemini-2-pro` → `Load` 返回 error 且消息含该模型名与所属 tier id。

- [ ] **Step 6: Commit**

提交 `cctest-probe/internal/config/`，消息 `feat(cctest-probe): 模型名 provider 归类与配置校验集成`。

---

### Task 4: cctest.ai API client

**Files:**
- Create: `cctest-probe/internal/cctest/types.go`, `cctest-probe/internal/cctest/client.go`, `cctest-probe/internal/cctest/client_test.go`

**Interfaces:**
- Consumes: Task 3 的 `ProviderClaude` / `ProviderCodex`
- Produces:
  - `type CheckRequest struct { URL, APIKey, Model, Provider string; CheckTokenUsage, AttributionOnly bool; Concurrency int }` — 可选字段用 `omitempty`
  - `type CheckResult struct` 含 `Status, Mode, Provider, StepName, VerdictKey, ResponseModel string`、`Progress float64`、`Total int`、`Scores map[string]int`、`Attribution *Attribution`、`TokenAudit json.RawMessage`、`StreamChannel, NonStreamChannel string`、`LatencyMs int`、`Error string`、`Raw json.RawMessage`
  - `type Attribution struct { Prediction string; Probability int; Family string; FamilyProbability int; ClaimedInBank, SwapSuspected bool; UsedOutputs int; Top []AttributionCandidate; Reason string }`
  - `type APIError struct { StatusCode int; Message string }` + `func (e *APIError) Error() string`
  - `func New(baseURL, apiKey string, hc *http.Client) *Client`
  - `func (c *Client) StartCheck(ctx context.Context, req CheckRequest) (taskID string, err error)`
  - `func (c *Client) GetResult(ctx context.Context, taskID string) (*CheckResult, error)`
  - `func (r *CheckResult) IsTerminal() bool` — `status` 为 `done` 或 `error`
  - `func (r *CheckResult) IsDeep() bool` — `mode` 不是 `attribution`

`CheckResult.Raw` 保留完整响应原文：spec §12 已知字段集可能变（cctest 加维度不该要我们改代码），且管理员要看原始 JSON。

- [ ] **Step 1: 写失败测试**

```go
func TestStartCheck_SendsProviderExplicitly(t *testing.T) {
	// httptest.Server 捕获请求体，断言 JSON 里 provider == "codex"
	// 这条守 spec §3.6：不传 provider 时 cctest 默认按 claude 处理，
	// GPT 模型会静默走错流程
}

func TestStartCheck_OmitsUnsetOptionalFields(t *testing.T) {
	// AttributionOnly=false 且 Concurrency=0 时，请求 JSON 不含这两个键
}

func TestStartCheck_APIErrors(t *testing.T) {
	// 表驱动，用实测过的真实响应：
	// 401 {"error":"Invalid API key"}
	// 400 {"error":"Missing required fields: url, apiKey, model"}
	// 400 {"error":"provider must be \"claude\" or \"codex\""}
	// 各断言返回 *APIError 且 StatusCode / Message 正确
}

func TestGetResult_ParsesShallowAttribution(t *testing.T) {
	// fixture 用实测拿到的真实浅测响应（见 spec §3.7 的 JSON）
	// 断言：Mode=="attribution", VerdictKey=="attr_match", Total==100,
	//      Scores["model_attribution"]==10, Attribution.Prediction=="gpt-6.1-sol",
	//      Attribution.Probability==77, Attribution.SwapSuspected==false,
	//      len(Attribution.Top)==2, TokenAudit 为 nil, IsDeep()==false
}

func TestGetResult_ParsesAttrUncertain(t *testing.T) {
	// 实测的 claude attr_uncertain 响应：Total==50,
	// Scores["model_attribution"]==5, ResponseModel=="" (源 JSON 里是 null),
	// Attribution.Prediction=="claude-sonnet-4-6"
}

func TestGetResult_ParsesDeepElevenDimensions(t *testing.T) {
	// 按 spec §3.2 构造深测 fixture：11 个维度键齐全、
	// VerdictKey=="official"、Total==100、TokenAudit 非 nil、IsDeep()==true
}

func TestGetResult_TargetErrorStatus(t *testing.T) {
	// 实测的 GPT 失败响应：status=="error",
	// Error 含 "HTTP 503" 与 "model_not_found", IsTerminal()==true
}

func TestGetResult_UnknownVerdictKeyDoesNotFail(t *testing.T) {
	// Review Focus #2：verdictKey 为未见过的值时解析成功、原样保留，不报错
}

func TestGetResult_TaskNotFound(t *testing.T) {
	// 404 {"error":"Task not found"} → *APIError{404}
	// Task 7 的重启恢复靠这个区分"任务失效"
}

func TestGetResult_PreservesRawPayload(t *testing.T) {
	// Raw 可重新 Unmarshal 出原响应的全部键
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/cctest/ -v`
Expected: FAIL，`undefined: New`

- [ ] **Step 3: 实现 `types.go` 与 `client.go`**

只用标准库 `net/http` + `encoding/json`（本服务独立，不受主站 `common/json.go` 铁律约束——那条约束的是主站业务代码）。`Authorization: Bearer <apiKey>` 头。非 2xx 一律转 `*APIError`，解析响应体里的 `error` 字段作为 Message；响应体不是 JSON 时用状态码文本兜底。`Client` 持有注入的 `*http.Client` 以便测试替换 transport 与设置超时。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/cctest/ -v`
Expected: PASS

- [ ] **Step 5: Commit**

提交 `cctest-probe/internal/cctest/`，消息 `feat(cctest-probe): cctest.ai API client 与两套响应结构解析`。

---

### Task 5: cron 解析

**Files:**
- Create: `cctest-probe/internal/scheduler/cron.go`, `cctest-probe/internal/scheduler/cron_test.go`
- Modify: `cctest-probe/internal/config/config.go`（回填 cron 校验）

**Interfaces:**
- Consumes: 无
- Produces:
  - `type Schedule struct` （解析后的 5 字段集合，字段不导出）
  - `func ParseCron(expr string) (*Schedule, error)` — 支持 `*`、数字、`*/n`、逗号列表、`a-b` 区间
  - `func (s *Schedule) Due(t time.Time) bool` — 该分钟是否应触发

自实现而非引库的理由：配置里只用到四种语法，为此拖一个依赖不值。但 cron 是 bug 高发区（Review Focus #4），所以边界测试必须密。

- [ ] **Step 1: 写失败测试**

```go
func TestParseCron_Invalid(t *testing.T) {
	// 表驱动：字段数不是 5 / 分钟超 59 / 小时超 23 / 月 0 或 13 /
	// 周超 7 / "*/0" / "5-1"（反向区间）/ 空串 / 非数字
	// 各断言 error 非 nil
}

func TestDue_EveryFourHoursOnTheHour(t *testing.T) {
	// "0 */4 * * *"：00:00/04:00/08:00/12:00/16:00/20:00 为 true；
	// 00:01、01:00、03:59 为 false
}

func TestDue_DailyAtThree(t *testing.T) {
	// "0 3 * * *"：03:00 true；其余小时的 :00 均 false
}

func TestDue_ListAndRange(t *testing.T) {
	// "0,30 9-17 * * 1-5"：周三 09:00/09:30/17:30 true；
	// 周三 08:30 false；周六 10:00 false
}

func TestDue_MonthEndBoundary(t *testing.T) {
	// Review Focus #4：
	// "0 0 31 * *" 在 1/31 为 true，在 2/28、4/30 为 false（无 31 日的月份不触发）
	// "0 0 1 * *" 在每月 1 日 00:00 为 true
}

func TestDue_DayOfWeekSundayBothForms(t *testing.T) {
	// 周日用 0 和 7 都要能匹配（标准 cron 语义）
}

func TestDue_IgnoresSecondsAndSubMinute(t *testing.T) {
	// 同一分钟内不同秒数的 time 判定结果一致——
	// 调度器按分钟节拍唤醒，Due 不该受秒影响
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/scheduler/ -run 'TestParseCron|TestDue' -v`
Expected: FAIL，`undefined: ParseCron`

- [ ] **Step 3: 实现 `cron.go`**

每个字段解析成一个该字段取值域上的 bool 集合（分钟 60、小时 24、日 1-31、月 1-12、周 0-6，周 7 归一到 0）。`Due` 对五个字段取交集；日与周同时非 `*` 时按标准 cron 取**并集**（这是 POSIX cron 的既定语义，与直觉相反但不该自创行为）。时区用 `t` 自带的。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/scheduler/ -v`
Expected: PASS

- [ ] **Step 5: 回填配置校验**

`config.Load` 的校验阶段调 `scheduler.ParseCron` 验 `schedule.shallow.cron` 与 `schedule.deep.cron`。补测试：配置里 cron 为 `"0 25 * * *"` → `Load` 返回 error。注意这让 `config` 依赖 `scheduler` 包，方向上可接受（校验需要解析器）；若想避免，把 cron 包独立成 `internal/cron`——实施者可自行决定，两种都对。

- [ ] **Step 6: Commit**

提交 `cctest-probe/internal/scheduler/cron.go` 与配置改动，消息 `feat(cctest-probe): 5 字段 cron 解析与触发判定`。

---

### Task 6: SQLite 存储与失败分类

**Files:**
- Create: `cctest-probe/internal/store/migrations.go`, `cctest-probe/internal/store/store.go`, `cctest-probe/internal/store/store_test.go`

**Interfaces:**
- Consumes: Task 4 的 `cctest.CheckResult`
- Produces:
  - `const FailurePlatform = "platform_error"`、`FailureTarget = "target_error"`、`FailureTimeout = "timeout"`
  - `const StatusPending/Running/Done/Failed = "pending"/"running"/"done"/"failed"`
  - `type Run struct` — 列与 spec §6.1 一一对应，含 `ID int64`、`TierID, Model, Depth, Mode, Provider, CCTestTaskID, Status, FailureKind, ErrorMessage, VerdictKey, ResponseModel, StreamChannel, NonStreamChannel string`、`TotalScore, LatencyMs *int`、`SwapSuspected *bool`、`ScoresJSON, TokenAuditJSON, AttributionJSON, RawJSON []byte`、`StartedAt, FinishedAt int64`
  - `func Open(dbPath string) (*Store, error)` — 打开 + 建目录 + 执行迁移
  - `func (s *Store) Close() error`
  - `func (s *Store) CreateRun(ctx context.Context, r *Run) (int64, error)` — 回填 `r.ID`
  - `func (s *Store) MarkRunning(ctx context.Context, id int64, taskID string) error`
  - `func (s *Store) CompleteRun(ctx context.Context, id int64, res *cctest.CheckResult) error` — 按 §5.3 判定 `status` 与 `failure_kind`
  - `func (s *Store) FailRun(ctx context.Context, id int64, kind, msg string) error`
  - `func (s *Store) ListInFlight(ctx context.Context) ([]Run, error)` — `status IN (pending,running)`
  - `func (s *Store) StaleRunningIDs(ctx context.Context, before int64) ([]int64, error)`

- [ ] **Step 1: 写失败测试**

```go
func TestOpen_CreatesSchemaIdempotently(t *testing.T) {
	// 同一路径 Open 两次都成功；表存在
}

func TestCompleteRun_ClassifiesTargetError(t *testing.T) {
	// Review Focus #5：res.Status=="error" 且 res.Error 含目标站报文
	// → status=failed, failure_kind=target_error
	// 用实测的 GPT 503 model_not_found 响应作输入
}

func TestCompleteRun_ClassifiesDone(t *testing.T) {
	// res.Status=="done" → status=done, failure_kind 为空,
	// verdict/total/scores/attribution 全部落库
}

func TestFailRun_PlatformError(t *testing.T) {
	// cctest 自身不可达（网络错/401/5xx）→ failure_kind=platform_error
	// 与上一条形成对照：这两类在 UI 上含义完全不同
}

func TestCompleteRun_PersistsShallowAttribution(t *testing.T) {
	// 浅测结果写入后读回：mode=="attribution",
	// attribution_json 可解析出 prediction/probability/top,
	// swap_suspected 提取为独立列, token_audit_json 为空
}

func TestCompleteRun_PersistsDeepTokenAudit(t *testing.T) {
	// 深测结果：scores_json 含 11 维, token_audit_json 非空
}

func TestCompleteRun_AcceptsUnknownVerdictKey(t *testing.T) {
	// Review Focus #2：verdict_key 为未知值时正常写入，不报错
	// （表上不得有 CHECK 约束或枚举）
}

func TestListInFlight_ReturnsOnlyPendingAndRunning(t *testing.T) {
	// done / failed 的记录不返回
}

func TestStaleRunningIDs_RespectsCutoff(t *testing.T) {
	// started_at 早于 cutoff 且仍 running 的才返回
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/store/ -v`
Expected: FAIL，`undefined: Open`

- [ ] **Step 3: 实现 `migrations.go`**

仿 `ops-site/internal/feature/latmon/migrations.go` 的形式：返回 `[]string` 幂等 DDL，注释写**为什么**这样建而不只是建了什么。建 `probe_runs` 表（列按 spec §6.1）+ 三个索引（`(tier_id, model, started_at DESC)`、`(status)`、`(started_at)`）。

关键约束：`verdict_key` 用 `TEXT` 且**不加 CHECK 约束**——spec §3.7/§12 说明两套取值域共存且可能出现未观测值，加约束会让未知判定直接写入失败、丢数据。JSON 列用 `TEXT`。不建 `status_snapshots`（spec §6.2 已说明 v1 不实现）。

- [ ] **Step 4: 实现 `store.go`**

driver 用 `github.com/glebarez/go-sqlite`（匿名 import，driver 名 `"sqlite"`），和 ops-site 一致。`Open` 要 `os.MkdirAll` 父目录——纯 Go sqlite 不自建目录，首次部署会失败。

`CompleteRun` 的分类逻辑是本任务的核心（spec §5.3）：`res.Status == "done"` → `status=done`；`res.Status == "error"` → `status=failed, failure_kind=target_error`（cctest 跑完了并如实报告目标站问题）。平台侧失败不走这里，由 `FailRun` 以 `platform_error` 记录。

- [ ] **Step 5: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/store/ -v`
Expected: PASS

- [ ] **Step 6: Commit**

提交 `cctest-probe/internal/store/`，消息 `feat(cctest-probe): SQLite 存储、迁移与失败三分类`。

---

### Task 7: 单任务状态机与重启恢复

**Files:**
- Create: `cctest-probe/internal/scheduler/runner.go`, `cctest-probe/internal/scheduler/runner_test.go`

**Interfaces:**
- Consumes: Task 4 的 `cctest.Client`、Task 6 的 `store.Store`、Task 2/3 的 `config`
- Produces:
  - `type Runner struct` — 持有 client、store、logger、`now func() time.Time`（测试可注入）
  - `func NewRunner(c *cctest.Client, s *store.Store, cfg *config.Config, logger *slog.Logger) *Runner`
  - `func (r *Runner) RunOnce(ctx context.Context, tierID, model, depth string) error` — 全流程：建记录 → POST → 轮询 → 落库
  - `func (r *Runner) Resume(ctx context.Context) error` — 重启恢复：捞 in-flight 继续轮询
  - `func (r *Runner) pollUntilTerminal(ctx context.Context, runID int64, taskID string) error`

这是深模块：接口三个方法，内部承担"异步两段式 + 退避重试 + 超时 + 失败分类 + 不重发已付费任务"的全部复杂度。

- [ ] **Step 1: 写失败测试**

```go
func TestRunOnce_HappyPath(t *testing.T) {
	// httptest 桩：POST 返 taskId，首次 GET 返 running，次次返 done
	// 断言库里最终 status=done、cctest_task_id 已记录、provider 正确传了
}

func TestRunOnce_PlatformErrorOnPostFailure(t *testing.T) {
	// POST 返 500 → 重试 max_retries 次后记 platform_error
	// 断言请求次数 == 1 + max_retries
}

func TestRunOnce_TargetErrorFromCCTest(t *testing.T) {
	// GET 返 status=error + 目标站 503 报文 → 记 target_error
	// 这条和上一条配对，守 Review Focus #5 的分类边界
}

func TestRunOnce_TimeoutMarksFailed(t *testing.T) {
	// 桩永远返 running，task_timeout 设得很短
	// → status=failed, failure_kind=timeout；不无限轮询
}

func TestResume_PollsWithoutReposting(t *testing.T) {
	// Review Focus #3：库里预置一条 running + taskID 的记录
	// 桩记录收到的请求；断言只有 GET，POST 次数为 0
	// credit 已扣，重发等于白烧钱
}

func TestResume_ExpiredTaskIDFinalizesAsPlatformError(t *testing.T) {
	// GET 返 404 Task not found → status=failed, failure_kind=platform_error
	// 不留永久 running 的僵尸记录
}

func TestResume_CleansStaleRunning(t *testing.T) {
	// 预置一条 started_at 远早于 task_timeout 的 running 记录（上次进程被 kill）
	// Resume 后该记录为 failed/timeout
}

func TestRunOnce_PassesDepthFlags(t *testing.T) {
	// depth="shallow" → 请求含 attribution_only=true、不含 check_token_usage
	// depth="deep"    → 请求含 check_token_usage=true、不含 attribution_only
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/scheduler/ -run 'TestRunOnce|TestResume' -v`
Expected: FAIL，`undefined: NewRunner`

- [ ] **Step 3: 实现 `runner.go`**

`RunOnce` 流程：`ResolveProvider(model)` 取 provider 与净模型名 → `CreateRun`（status=pending）→ `StartCheck`（失败则退避重试，用尽后 `FailRun(platform_error)`）→ `MarkRunning(taskID)` → `pollUntilTerminal`。

`pollUntilTerminal` 按 `cctest.poll_interval` 轮询至 `IsTerminal()`，`CompleteRun` 落库。超时上限 `cctest.task_timeout`，超时记 `FailureTimeout`。轮询中的瞬时网络错不立即判死，按退避重试；连续失败达 `max_retries` 才记 `platform_error`。

`Resume` 流程：`StaleRunningIDs(now - task_timeout)` 先清僵尸 → `ListInFlight` 对每条**只调 `GetResult`**，绝不 `StartCheck`；404 判为 taskID 失效并以 `platform_error` 收尾。

退避时间序列实施者自定（建议 1s/2s/4s 量级），但必须有上限，不得无限重试——spec §2.4 明确不做预算熔断，无限重试会放大成烧钱。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/scheduler/ -v`
Expected: PASS

- [ ] **Step 5: Commit**

提交 `cctest-probe/internal/scheduler/runner.go` 与测试，消息 `feat(cctest-probe): 检测任务状态机与重启恢复`。

---

### Task 8: 两档节奏调度器

**Files:**
- Create: `cctest-probe/internal/scheduler/scheduler.go`, `cctest-probe/internal/scheduler/scheduler_test.go`

**Interfaces:**
- Consumes: Task 5 的 `ParseCron`/`Due`、Task 7 的 `Runner`
- Produces:
  - `func NewScheduler(r *Runner, cfg *config.Config, logger *slog.Logger) *Scheduler`
  - `func (s *Scheduler) Start(ctx context.Context)` — 启动前先 `Resume`，之后每分钟节拍
  - `func (s *Scheduler) Wait()`
  - `func (s *Scheduler) TriggerManual(ctx context.Context, tierID, model, depth string) error` — 供 HTTP 手工触发，受同一并发闸门与去重约束
  - `func (s *Scheduler) tick(ctx context.Context, now time.Time)` — 可测入口

- [ ] **Step 1: 写失败测试**

```go
func TestTick_FansOutAllTierModelCombos(t *testing.T) {
	// 两档 × 四模型、cron 到点 → 恰好 8 个任务，tier/model 组合齐全无重复
}

func TestTick_SkipsWhenNotDue(t *testing.T) {
	// cron 未到点 → 零任务
}

func TestTick_RespectsDisabledRhythm(t *testing.T) {
	// shallow.enabled=false 且到点 → 不触发浅测；deep 仍照常
}

func TestTick_ConcurrencyGate(t *testing.T) {
	// concurrency=1 时，同一时刻只有一个 RunOnce 在执行
	// 用带阻塞的假 runner 计数并发峰值，断言峰值 == 1
}

func TestTriggerManual_DedupesWithinWindow(t *testing.T) {
	// 同一 tier+model 在去重窗口内连续触发两次 → 第二次返回 error（防手抖连点）
	// 不同 model 不互相影响
}

func TestStart_ResumesBeforeFirstTick(t *testing.T) {
	// Resume 在任何 cron 触发之前被调用——
	// 否则重启后可能先发新任务再恢复旧任务，加剧并发与花费
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/scheduler/ -run 'TestTick|TestTrigger|TestStart' -v`
Expected: FAIL，`undefined: NewScheduler`

- [ ] **Step 3: 实现 `scheduler.go`**

`Start` 先跑 `Resume`，再起每分钟 ticker（对齐分钟边界，仿 `ops-site/internal/shell/jobs` 的 Scheduler 形态）。每次 tick 对 shallow / deep 各判一次 `Due`，到点则为该档的全部 tier×model 组合派任务。

并发闸门用带缓冲 channel 作信号量，容量 `schedule.concurrency`，手工触发与定时触发共用同一个——否则运维连点能绕过闸门把站打满。

去重用内存 map 记 `tier|model|depth` 的上次触发时刻，窗口 1 分钟（spec §7.4）。进程内即可，不必持久化。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/scheduler/ -v`
Expected: PASS

- [ ] **Step 5: Commit**

提交 `cctest-probe/internal/scheduler/scheduler.go` 与测试，消息 `feat(cctest-probe): 两档节奏调度器与并发闸门`。

---

### Task 9: 查询、脱敏出口与鉴权

**Files:**
- Create: `cctest-probe/internal/store/query.go`, `cctest-probe/internal/store/query_test.go`
- Create: `cctest-probe/internal/httpapi/sanitize.go`, `cctest-probe/internal/httpapi/sanitize_test.go`
- Create: `cctest-probe/internal/httpapi/auth.go`, `cctest-probe/internal/httpapi/auth_test.go`

**Interfaces:**
- Consumes: Task 6 的 `store.Run`
- Produces:
  - `func (s *Store) LatestPerCombo(ctx context.Context) ([]Run, error)` — 每个 tier×model 的最新一条
  - `func (s *Store) TrendPoints(ctx context.Context, tierID, model, depth string, limit int) ([]Run, error)` — 按 depth 分别取，**浅深不混**
  - `func (s *Store) RunsByCombo(ctx context.Context, tierID, model string, limit int, before, notBefore int64) ([]Run, error)` — `notBefore` 为 0 表示不限（管理员），非 0 时过滤掉更早的记录（公开页按 `public.retention_days` 传入）
  - `func (s *Store) AllRuns(ctx context.Context, limit int, before int64) ([]Run, error)` — 管理员历史页
  - `func (s *Store) RunByID(ctx context.Context, id int64) (*Run, error)`
  - `type RunView struct` — 对外 DTO，敏感字段用指针/omitempty 以便"不存在"而非"为空"
  - `func SanitizeRun(r store.Run, isAdmin bool) RunView` — **唯一允许产出对外 run 数据的函数**
  - `func NewAuth(password string, logger *slog.Logger) *Auth`
  - `func (a *Auth) Login(w http.ResponseWriter, r *http.Request)`、`Logout`、`func (a *Auth) IsAdmin(r *http.Request) bool`、`func (a *Auth) RequireAdmin(next http.Handler) http.Handler`

- [ ] **Step 1: 写失败测试（查询）**

```go
func TestLatestPerCombo_OnePerTierModel(t *testing.T) {
	// 同一 tier+model 插多条 → 只返回 started_at 最大的那条
	// 覆盖全部 tier×model 组合
}

func TestTrendPoints_SeparatesDepths(t *testing.T) {
	// 守 spec §3.7 与 Global Constraints：
	// 浅深记录混插，depth="shallow" 只返回浅测、depth="deep" 只返回深测
	// 两者 total 不可比，查询层就必须隔开
}

func TestRunsByCombo_PaginatesDescending(t *testing.T) {
	// before 游标生效、按 started_at 倒序、limit 受限
}

func TestRunsByCombo_NonAdminRespectsRetentionWindow(t *testing.T) {
	// spec §6.4：public.retention_days 约束公开页回溯范围。
	// 插入一条早于保留窗口的记录，未登录查询不返回它，管理员查询返回。
	// 数据本身不删——只是公开面不回溯那么远。
}

- [ ] **Step 2: 写失败测试（脱敏与鉴权）**

```go
func TestSanitizeRun_NonAdminOmitsSensitiveKeys(t *testing.T) {
	// Review Focus #1：序列化成 JSON 后用键存在性断言（不是比较零值）
	// 不得出现：scores / token_audit / error_message /
	//          response_model / stream_channel / non_stream_channel
	// 必须出现：tier_id / model / depth / mode / verdict_key /
	//          total_score / latency_ms / started_at / attribution
	raw, err := json.Marshal(SanitizeRun(fullRun, false))
	require.NoError(t, err)
	var m map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &m))
	for _, k := range []string{"scores", "token_audit", "error_message",
		"response_model", "stream_channel", "non_stream_channel"} {
		_, exists := m[k]
		assert.False(t, exists, "敏感字段 %s 不应出现在未登录响应中", k)
	}
}

func TestSanitizeRun_AdminKeepsEverything(t *testing.T)

func TestSanitizeRun_CollapsesFailureKind(t *testing.T) {
	// 未登录：platform_error/timeout → "未测到"；target_error → "异常"
	// 不泄漏具体错因
	// 管理员：原值保留
}

func TestSanitizeRun_NeverLeaksCredentials(t *testing.T) {
	// raw_json 里塞入含 sk-xxx 和 cct-xxx 的内容，
	// 两种角色序列化结果都不含这两个前缀字符串
	// （raw 只经专用端点下发，不随 RunView 走）
}

func TestAuth_LoginRejectsWrongPassword(t *testing.T)
func TestAuth_LoginSetsHttpOnlyCookie(t *testing.T)
	// 断言 HttpOnly、SameSite=Lax
func TestAuth_IsAdminFalseWithoutCookie(t *testing.T)
func TestAuth_IsAdminFalseWithForgedCookie(t *testing.T)
func TestAuth_RateLimitsFailedLogins(t *testing.T)
	// 同 IP 连续失败达阈值后进入退避，即使密码正确也先拒
	// 单密码接口不限速等于敞开暴力枚举
func TestRequireAdmin_Returns401WithoutSession(t *testing.T)
```

- [ ] **Step 3: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/store/ ./internal/httpapi/ -v`
Expected: FAIL，`undefined: SanitizeRun` 等

- [ ] **Step 4: 实现三个文件**

`query.go`：`database/sql` 手写 SQL。`TrendPoints` 必须带 `depth` 条件。

`sanitize.go`：`RunView` 的敏感字段全用指针 + `omitempty`，`isAdmin=false` 时置 nil 从而 JSON 里键不存在。这是比"置空值"更强的保证——前端拿不到键，也就不可能误渲染。

`auth.go`：密码比对用 `crypto/subtle.ConstantTimeCompare`。session token 用 `crypto/rand` 32 字节，存进程内 map（重启失效可接受，spec §7.3）。cookie `HttpOnly` + `SameSite=Lax`，检测到 TLS 时加 `Secure`。失败限速按 IP 计数 + 时间窗退避。

- [ ] **Step 5: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/store/ ./internal/httpapi/ -v`
Expected: PASS

- [ ] **Step 6: Commit**

提交查询、脱敏、鉴权三组文件，消息 `feat(cctest-probe): 查询层、统一脱敏出口与管理员鉴权`。

---

### Task 10: HTTP 端点与装配

**Files:**
- Create: `cctest-probe/internal/httpapi/handlers.go`, `cctest-probe/internal/httpapi/server.go`, `cctest-probe/internal/httpapi/server_test.go`
- Create: `cctest-probe/internal/web/embed.go`
- Create: `cctest-probe/cmd/cctest-probe/main.go`

**Interfaces:**
- Consumes: Task 8 的 `Scheduler`、Task 9 的 `Auth`/`SanitizeRun`/查询方法
- Produces:
  - `func NewServer(cfg *config.Config, s *store.Store, sch *scheduler.Scheduler, auth *Auth, logger *slog.Logger) http.Handler`
  - 端点按 spec §7.1：`POST /api/login`、`POST /api/logout`、`GET /api/session`、`GET /api/overview`、`GET /api/detail`、`GET /api/runs`、`GET /api/history`（管理员）、`GET /api/runs/:id/raw`（管理员）、`POST /api/probe`（管理员）、`GET /api/config`

- [ ] **Step 1: 写失败测试**

```go
func TestAdminOnlyEndpointsReturn401(t *testing.T) {
	// 表驱动遍历 /api/history、/api/runs/1/raw、/api/probe
	// 未登录 → 401 且响应体不含任何 run 数据
}

func TestAllRunReturningEndpointsSanitize(t *testing.T) {
	// Review Focus #1 的端点级守卫：
	// 遍历 /api/overview、/api/detail、/api/runs，未登录各打一次，
	// 断言响应 JSON 全文不含 "scores"、"token_audit"、"error_message" 这些键名，
	// 也不含 "sk-" / "cct-" 子串。
	// 这条测试的价值在于：将来新增端点时若忘记过 sanitize，这里会红。
}

func TestOverview_GroupsByTierPreservingConfigOrder(t *testing.T) {
	// 返回结构按 probe.yaml 的 tiers 顺序，不是按字典序或插入序
}

func TestOverview_IncludesCombosWithoutData(t *testing.T) {
	// 某 tier×model 从未检测过 → 仍出现在结果里，标记为无数据
	// 否则页面会"少一行"，看不出是没测还是没配
}

func TestDetail_SeparatesShallowAndDeepTrends(t *testing.T) {
	// 响应里浅测与深测趋势是两个独立数组
}

func TestProbe_ManualTriggerRequiresAdmin(t *testing.T)
func TestProbe_RejectsUnknownTierOrModel(t *testing.T)
	// 不在配置里的 tier/model → 400，不得凭请求体任意发起检测
	// （否则等于把我们的 credit 和 sk 暴露成公开检测服务）
func TestConfig_NeverExposesSK(t *testing.T) {
	// /api/config 响应不含 sk 字段、不含 "sk-" 子串
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/httpapi/ -run 'TestAdminOnly|TestAllRun|TestOverview|TestDetail|TestProbe|TestConfig' -v`
Expected: FAIL，`undefined: NewServer`

- [ ] **Step 3: 实现 handlers 与 server**

路由用标准库 `http.ServeMux`（Go 1.22+ 支持方法与路径参数，不需要第三方 router）。`/api/probe` 必须校验 tier 与 model 都在配置中——这是防滥用的要点，不是形式校验。

静态资源：`internal/web/embed.go` 用 `//go:embed all:dist` 嵌入前端产物，SPA fallback 到 `index.html`（否则前端路由直接访问 `/detail/...` 会 404）。

- [ ] **Step 4: 实现 `main.go`**

装配顺序：`godotenv.Load`（允许 .env 不存在）→ `config.Load` → 打印已加载的 tier（只打 id/name 与 sk 长度，**绝不打印 sk 值**）→ `store.Open` → `cctest.New` → `NewRunner` → `NewScheduler` → `Start` → `http.ListenAndServe`。监听 `CCP_PORT`。优雅关闭：收到 SIGINT/SIGTERM 时 cancel context 并等调度器收尾（仿 token-portal 的 main.go）。

- [ ] **Step 5: 运行全部后端测试**

Run: `cd cctest-probe && go build ./... && go test ./... -v`
Expected: 全部 PASS

- [ ] **Step 6: Commit**

提交 httpapi、web、cmd 三组文件，消息 `feat(cctest-probe): HTTP 端点、静态资源与服务装配`。

---

### Task 11: 前端主看板与详情页

**Files:**
- Create: `cctest-probe/web/package.json`, `vite.config.ts`, `tsconfig.json`, `index.html`
- Create: `cctest-probe/web/src/main.tsx`, `App.tsx`, `styles/theme.css`
- Create: `cctest-probe/web/src/lib/api.ts`, `types.ts`, `session-context.tsx`, `format.ts`
- Create: `cctest-probe/web/src/shell/AppLayout.tsx`, `RequireAdmin.tsx`
- Create: `cctest-probe/web/src/pages/Overview.tsx`, `Detail.tsx`, `History.tsx`, `Login.tsx`
- Create: `cctest-probe/web/src/components/VerdictTag.tsx`, `Sparkline.tsx`, `ScoreTooltip.tsx`, `DimensionBars.tsx`, `TokenAuditTable.tsx`

**Interfaces:**
- Consumes: Task 10 的端点与 `RunView` 字段名
- Produces: `web/dist/` 构建产物供 Task 10 的 `go:embed` 使用

- [ ] **Step 1: 建前端工程**

依赖版本对齐 `token-portal/web/package.json`：react 19.0.0、antd 5.22.5、@ant-design/icons 5.5.2、react-router-dom 6.28.0、dayjs 1.11.13、vite 6.0.5、typescript 5.7.2。`vite.config.ts` 配 `build.outDir: 'dist'` 与 dev 时 `/api` 代理到后端端口。

Run: `cd cctest-probe/web && bun install && bun run build`
Expected: 产出 `dist/`

- [ ] **Step 2: 移植视觉规范**

`styles/theme.css` 取自 `token-portal/web/src/styles/prototype.css` 的变量体系与卡片/标签/行样式：`--brand: #6d3bef`、`--bg: #f6f7fb`、`--bg-elev: #fff`、`--border: #e8eaf2`、`--text`/`--text-sub`/`--text-dim`、状态色 `--st-up: #21c25b` / `--st-mid: #f2870d` / `--st-down: #e5484d` / `--st-none: #d3d6e0`、`--radius: 12px`。只取本项目用得到的段落，不整文件照搬。

- [ ] **Step 3: 实现布局与权限分流**

`AppLayout`：侧栏 + 顶栏，仿 token-portal 的 `shell/AppLayout.tsx`。侧栏菜单按 `/api/session` 的 isAdmin 渲染——普通用户**只有**「总览看板」一项，「检测历史」整项不出现（不是置灰）。

`RequireAdmin`：包住 `/history`，非管理员 `<Navigate to="/" replace />`。路由层拦截，不靠"菜单没入口"当权限。

路由：`/` → Overview，`/detail/:tier/:model` → Detail，`/history` → History（管理员），`/login` → Login。

- [ ] **Step 4: 实现主看板**

4 个 KPI 卡（官方认定率、平均总分、异常组合数、今日检测次数）+ 按档位分组的卡片，每行：模型名（等宽）、`VerdictTag`、总分、`Sparkline`、延迟、最近检测时间、详情入口。异常行整行浅色底。

`VerdictTag` 必须对**未知 verdictKey 优雅降级**（Review Focus #2）：已知值映射到对应颜色与文案，未知值显示原始字符串 + 中性灰，不崩不空白。

管理员在卡头额外看到「立即检测」按钮（浅测/深测两档，按钮上标注成本）；普通用户该按钮**不渲染**。

- [ ] **Step 5: 实现气泡与详情页**

`ScoreTooltip`（antd Tooltip 承载自绘内容），按 spec §8.2 的四格矩阵：浅测对两种角色都显示归因结论（prediction + top[] 概率分布 + swapSuspected + reason）；深测对管理员额外显示扣分维度条 + 实际倍率 + 缓存命中率。

`Detail` 页：面包屑 + 4 KPI + 趋势图 + 历史记录表。趋势图**浅深分离**（Global Constraints）：两条独立序列或分成两张图，绝不画在一条线上。`DimensionBars`（11 维）与 `TokenAuditTable` 两个组件仅在 `isAdmin` 且字段存在时渲染——后端未登录时根本不下发这些键，前端按"键不存在就不渲染"处理，不做默认值兜底。

- [ ] **Step 6: 实现趋势图与进度条（不引图表库）**

`Sparkline` 与 `DimensionBars` 用 flex + 百分比高度/宽度自绘，按 verdict 着色。原型已验证这种画法足够。

- [ ] **Step 7: 类型检查与构建**

Run: `cd cctest-probe/web && bun run typecheck && bun run build`
Expected: 无 TS 错误，产出 `dist/`

- [ ] **Step 8: 验证端到端**

Run: `cd cctest-probe && go build ./... && ./cctest-probe`（用一份 probe.yaml + .env 本地跑）
Expected: 访问首页能渲染（无数据时显示空态而非报错）；未登录看不到「检测历史」菜单；直接访问 `/history` 被弹回首页

- [ ] **Step 9: Commit**

提交 `cctest-probe/web/`，消息 `feat(cctest-probe): 前端主看板、详情页与双角色渲染`。

---

### Task 12: 容器化与开发脚本

**Files:**
- Create: `cctest-probe/Dockerfile`, `cctest-probe/ccp-dev.sh`, `cctest-probe/README.md`

**Interfaces:**
- Consumes: 全部前序任务
- Produces: 可部署镜像与本地开发入口

- [ ] **Step 1: 写 Dockerfile**

三阶段，仿 `token-portal/Dockerfile`：① bun 构建前端 → ② go build（前端产物已就位可 embed）→ ③ 运行时镜像。暴露 `CCP_PORT`，`data/` 声明为卷。

- [ ] **Step 2: 写 `ccp-dev.sh`**

一条命令起全栈：加载 `.env` → 确保 `data/` 存在 → 起后端 → 起前端 dev server（代理 `/api`）。

这里要吸取记忆里 ops-site 的教训（必须用 `./ops-dev.sh up`，别手工 go build + 拼 env）：脚本要把 .env 加载、目录创建、前后端启动全包好，不要留"还得自己 export 几个变量"的半成品状态。支持 `up` / `down` / `logs` 子命令。

- [ ] **Step 3: 写 README.md**

中文。覆盖：这个服务是什么、`probe.yaml` 与 `.env` 怎么配（含四个模型与两档位的说明）、本地怎么起、两档节奏与成本量级（2 档 × 4 模型 ≈ 56 credit/天）、双角色权限边界、以及 spec §3 那三条实测结论的指针（provider 必传、浅深不可比、status 端点不可用）。

**安全提示**必须写进 README：公开页默认对公网可见，部署前务必实测未登录访问各端点确认脱敏生效。

- [ ] **Step 4: 验证镜像可构建**

Run: `cd cctest-probe && docker build -t cctest-probe:dev .`
Expected: 构建成功

- [ ] **Step 5: 验证容器可运行**

Run: 用最小 `.env` + `probe.yaml` 起容器，curl `/api/session`
Expected: 返回 `{"isAdmin":false}` 之类的 200 响应

- [ ] **Step 6: 跑一遍部署前安全核查（spec §9.3）**

对运行中的容器，**不带任何 cookie** 逐个打这些端点，把响应全文存下来核：

```
GET  /api/overview
GET  /api/detail?tier=tier1&model=claude-opus-5-5
GET  /api/runs?tier=tier1&model=claude-opus-5-5
GET  /api/config
GET  /api/history          → 必须 401
GET  /api/runs/1/raw       → 必须 401
POST /api/probe            → 必须 401
```

Expected: 前四个 200 且响应全文**不含** `sk-`、`cct-`、`scores`、`token_audit`、`error_message`；后三个 401 且响应体无业务数据。

这一步是 Task 9/10 单测的部署态复核。单测验的是函数与 handler，这里验的是"真实镜像、真实配置下确实如此"——两者都要，因为装配环节（中间件顺序、路由注册）正是单测照不到而最容易出错的地方。

- [ ] **Step 7: Commit**

提交 Dockerfile、dev 脚本、README，消息 `feat(cctest-probe): 容器化、开发脚本与文档`。

---

## 执行提示

每个 Task 结束时跑 `cd cctest-probe && go build ./... && go test ./...`，不只跑本任务的包——跨包接口对不上要尽早暴露。

Task 4 的测试 fixture 请用 spec §3.7 里记录的真实响应原文，不要自己编造 JSON：那几段是实测抓的，编造的结构会让解析测试失去意义。
