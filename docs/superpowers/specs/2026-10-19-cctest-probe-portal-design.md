# cctest-probe — 模型探测监控 Portal 设计文档

- 日期：2026-10-19
- 目录：`cctest-probe/`（独立子目录、独立 Go 模块、独立容器）
- 状态：设计待实施

---

## 1. 意图与为什么要做

我们的中转站按档位对外提供模型。上游是否偷换模型、是否降智、是否在 token 计量上掺水，仅靠自己的日志看不出来——日志只能证明"请求成功了"，证明不了"返回的真是 Opus"。

`cctest.ai` 提供黑盒检测：用一个 sk 打目标站，通过数字指纹归因、签名校验、流/非流结构、知识库探测等 11 个维度判定响应到底来自哪里，并可审计 token 用量倍率。本服务把这件事变成**持续的、留痕的、可对外展示的证据链**：

- **对内**：各档位各模型的交付质量预警，掉分能定位到"什么时候开始、哪一维扣分、哪一轮倍率异常"。
- **对外**：客户能自己看到我们各档位的检测历史，而不是只听我们口头承诺。

关键认知：这不是一次性测试工具，**历史趋势是核心价值**。单次检测结果 cctest 官网就能跑，我们要的是时间序列。

### 1.1 目标

1. 按档位配置各自的 sk 与待检模型（一个或多个），定时探测并留痕。
2. 两档节奏：高频浅测（模型有没有被换）+ 低频深测（完整评分 + 倍率审计）。
3. 结果落 SQLite，可查历史趋势。
4. Portal 页面两层权限：登录看全量明细，未登录看脱敏汇总。
5. 异常判定（`unofficial` / `reversed` / `official_flawed`）对外**全量照实**展示，不筛不美化。

### 1.2 非目标

- 不做我们自己的检测算法。判定逻辑完全依赖 cctest.ai，本服务只是调度 + 存储 + 展示。
- 不做告警通道（邮件/webhook/IM 推送）。页面上标出异常即可，推送留给后续。
- 不统计/不管控检测本身在主站产生的计费消耗（见 §2.4）。
- 不做配置的页面化增删改。档位与模型在配置文件里，改完重启。
- 不碰主站代码。本服务与主站的唯一接触面是"拿 sk 调它的对外 API"，和任何普通客户端一样。

### 1.3 反目标（做成这样就算失败）

- **只公开好结果**。公开页若隐藏异常，客户一对比 cctest 公共数据就发现不一致，信任反而崩塌。这条是产品底线，不是技术选择。
- **把"没测到"显示成"站挂了"**。cctest 平台 503 或 credit 耗尽属于我们的监控系统失效，不是我们的服务质量问题。两者在 UI 上必须分得开。
- **重启后重发已付费的检测**。credit 已扣就必须把结果捞回来。
- **把 sk 提交进仓库**。

---

## 2. 关键决策（用户已定）

### 2.1 驱动方式：混合

两条数据源并存：

1. **自建调度**（主）：定时调 `POST /api/v1/check` 发起真实检测，轮询拿结果，入库。消耗 credit + 我们自己的 token。
2. **镜像 cctest 监控**（辅）：定时拉免费的 `GET /api/v1/status`，把它的聚合值入库留档。不消耗 credit。

为什么要两条：cctest 控制台自己也能配定时监控，那套数据免费且是他们视角的权威聚合；但它按"monitor"组织，档位/模型的配置权在他们那边，我们只能被动读。自建调度才能完全掌握"检哪些档位、哪些模型、多久一次、多深"。两者互为校验。

### 2.2 频率与深度：两档节奏，全配置化

| 节奏 | cctest 参数 | 轮次 | 默认 cron | 得到什么 |
|------|-------------|------|-----------|----------|
| 浅测 | `attributionOnly: true` | 3 | `0 */4 * * *`（每天 6 次） | 判定 + 指纹归因 + 响应模型名 |
| 深测 | `checkTokenUsage: true` | 11 | `0 3 * * *`（每天 1 次） | 11 维完整评分 + tokenAudit 倍率 |

cron 表达式与深度参数全部在配置文件里，默认值可改。浅测拿不到 tokenAudit——这是 cctest 的硬约束，UI 上倍率列对浅测记录显示为空，不是 bug。

### 2.3 配置形状：yaml 管结构，env 管密钥

`probe.yaml`（进仓，不含密钥）管档位名、每档模型列表、每档 sk 的 env 引用、cron、深度、目标站 URL。
`.env`（不进仓）只放密钥值：cctest 的 `cct-*` key、各档 sk、管理密码。

`sk` 字段支持两种写法：直接内联（本地调试方便），或 `${CCP_SK_GOLD}` 从 env 取（生产用）。实现上统一走一个 env 占位符展开函数。

理由：模型列表、cron 这类多行结构塞进环境变量会退化成逗号分隔串，难读难 review；密钥进仓是硬伤。拆开各管一段。新增档位 = yaml 加一段 + env 加一行。

### 2.4 检测成本：不管

检测用的是普通令牌，在主站正常计费。本服务不汇总成本、不做预算熔断。深测约 $0.3/次、浅测约 $0.08/次，按 4 档 × 3 模型 × 默认节奏估算每月 credit 约 1440 次、自有 token 成本约 $400 量级——这个量用户已知悉并接受。

注意这意味着**没有防失控机制**：若某档位 sk 失效导致检测持续失败重试，会白烧 credit。缓解措施见 §5.3 的失败退避，但不设硬上限。

### 2.5 权限：两层

- **未登录**：档位 × 模型的当前判定、总分、趋势、历史判定记录。verdict 全量照实。
- **登录**：额外可见 11 维评分明细、tokenAudit 逐轮费用与倍率、原始 JSON、失败错误详情。

登录方式：**独立管理密码**（env 配），输对了发 session cookie。不复用主站令牌——记忆中主站令牌轮换会打碎缓存凭据，且本服务不需要主站身份。

脱敏边界的理由：11 维明细和 tokenAudit 暴露的是我们的成本结构和上游特征，属内部运营数据；而 verdict 和总分是"交付质量承诺"，该公开。

### 2.6 页面：A 布局 + 两级详情

主看板按档位分组成卡片，一档一卡，组内每行一个模型（判定标签、总分、7 点趋势条、延迟、最近检测时间、详情入口）。

得分来源两级展开：

- **悬停气泡**：只列扣分的维度 + 实际倍率 + 缓存命中率，满分维度折成一行。不跳页就知道问题在哪。
- **二级详情页**：完整证据链——总分趋势（标出何时开始掉分）、11 维明细带文字解释、Token 用量逐轮审计、历史检测记录可翻原始 JSON。

未登录时二级页隐去 11 维与 Token 审计两张卡，趋势和历史判定照常。

视觉规范沿用 `token-portal`：品牌紫 `#6d3bef`、浅灰底 `#f6f7fb`、12px 圆角卡片、自绘块 + antd 控件分工。状态色沿用其 `--st-*` 变量。

原型见 `.superpowers/brainstorm/96668-1792388100/content/`（`layout.html`、`detail.html`），仅作视觉参考，不作为实现产物。

---

## 3. cctest.ai API 契约（已实测文档，非推测）

来源：https://cctest.ai/zh/docs 。Base URL `https://cctest.ai`，认证 `Authorization: Bearer cct-YOUR_KEY`。

### 3.1 发起检测

```
POST /api/v1/check        消耗 1 credit
```

请求体：

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `url` | string | 是 | 目标中转站 API 地址（cctest 会自动追加 `/v1/messages`） |
| `apiKey` | string | 是 | 上游 API key，即我们某档位的 sk |
| `model` | string | 是 | 待测模型，如 `claude-opus-4-8` |
| `provider` | string | 否 | 不传则自动探测 |
| `checkTokenUsage` | boolean | 否 | 开启 token 用量审计，额外约 7 轮 |
| `attributionOnly` | boolean | 否 | 仅做指纹归因，3 轮 |
| `concurrency` | number | 否 | 并发数（官网 UI 给 1x/3x/5x） |

响应：`{ "taskId": "a1b2c3d4-..." }`

### 3.2 轮询结果

```
GET /api/v1/check/:taskId        免费，官方建议 2-3 秒间隔
```

响应关键字段：

- `status`：`pending` / `running` / `done` / `error`
- `progress`：0–1
- `step` / `stepName`：当前步骤
- `expectedModel` / `responseModel`：请求的模型 vs 实际检测到的模型
- `verdictKey`：判定（见 §3.4）
- `total`：总分 0–100
- `scores`：11 个维度各 0–10
  `tag_check`（标签检测）、`stream_structure`（流结构校验）、`non_stream`（非流结构校验）、`websearch`、`signature_proto`（签名校验）、`output_config`（结构化输出）、`server_tool`（工具调用）、`knowledge`（知识库检测）、`model_attribution`（数字指纹模型归因）、`doc_recognition`（文档识别）、`image_recognition`（图片识别）
- `streamChannel` / `nonStreamChannel`：流式与非流式请求检测到的渠道
- `metrics.latencyMs` 等指标
- `tokenAudit`（仅 `checkTokenUsage` 时存在）：`rows[]` 逐轮用量、`totalCost`、`baselineTotalCost`、`overallRatio`、`cacheHitRate`、`anomalies[]`
- `error`：失败原因

### 3.3 监控查询（文档与实际不符，已实测）

文档声称：

```
GET /api/v1/status           账号级聚合（totalChecks/avgScore/successRate/daily/hourly…）
GET /api/v1/status/:id       单个 monitor 明细（monitor/stats/history[]）
```

**实测结果（2026-10-19）与文档不一致**：`GET /api/v1/status` 返回的是**上游官方厂商的服务状态镜像**，不是我们账号的检测聚合：

```json
[{"key":"openai","name":"OpenAI","url":"https://status.openai.com","indicator":"none","description":"All Systems Operational","incident":null},
 {"key":"claude","name":"Claude",...},{"key":"gemini","name":"Gemini",...}]
```

而且它**不需要鉴权**——不带 key、带错误 key 都返回 200 同样内容。推测的 `/api/v1/credits`、`/me`、`/account`、`/monitors`、`/checks` 全部 404。

**影响**：§2.1 的"镜像 cctest 监控"这条辅数据源**不可用**。文档描述的账号级聚合接口在当前实现里不存在（或路径不同、未公开）。因此：

- `mirror_status` 配置项与 `status_snapshots` 表**从 v1 范围中移除**，不实现。
- 若将来确认了真正的聚合端点，再按原设计补回（表结构已在 §6.2 留档）。
- 这条端点唯一还有点用的地方：它能告诉我们"上游厂商自己是否正在故障"，可用于把我们的检测失败与上游故障区分开。这是个**可选的加分项**，不是 v1 必需。

### 3.3.1 已实测的错误语义

| 场景 | HTTP | 响应 |
|------|------|------|
| 错误 key + 任意 body | 401 | `{"error":"Invalid API key"}` |
| 正确 key + 空 body | 400 | `{"error":"Missing required fields: url, apiKey, model"}` |
| 正确 key + 不存在的 taskId | 404 | `{"error":"Task not found"}` |

鉴权先于参数校验（401 优先于 400）。错误响应统一是 `{"error": "..."}` 单字段结构，client 按此解析。

### 3.4 判定取值

| verdictKey | 分数区间 | 含义 |
|------------|----------|------|
| `official` | 100 | 确认 Anthropic 官方 API |
| `official_flawed` | 70–99 | 核心通过，部分维度异常 |
| `unofficial` | 70+ | 来自 Claude 但经非官方中转 |
| `reversed` | <70 | 疑似逆向接入 |
| `not_claude` | 0 | 响应并非来自 Claude |

### 3.5 没有 SDK

cctest.ai 只提供 REST API，不提供任何语言的 SDK。用户原始需求里的"调用 cctest.ai 的 sdk"实际应理解为"调用其 API"——本服务自己写一个 Go client（`internal/cctest`），仅用标准库 `net/http`。

### 3.6 检测类型：Claude 与 Codex(GPT) 两类都要覆盖

官网「检测类型」有 **Claude** 和 **ChatGPT** 两个档。首页 RSC payload 里的模型清单按两个键分组（实测 2026-10-19）——注意内部键名是 `codex` 而非 `chatgpt`：

| 分组键 | 默认模型 | 可选模型 |
|--------|----------|----------|
| `claude` | `claude-opus-5-5` | claude-opus-5-5, claude-opus-5, claude-sonnet-5-5, claude-sonnet-5, claude-fable-5, claude-opus-4-8, claude-opus-4-7, claude-opus-4-6, claude-sonnet-4-6 |
| `codex` | `gpt-6-astra` | gpt-6-astra, gpt-6.1-sol, gpt-6-sol, gpt-5.6-sol, gpt-5.6-terra, gpt-5.6-luna, gpt-5.5 |

**两类都在本服务范围内**，配置示例必须同时包含 claude-* 和 gpt-* 模型。Gemini 不支持（cctest 无此检测类型），配进来会失败。

**`provider` 必须显式传（已实测确认，2026-10-19）**：

- 合法取值**只有** `claude` 和 `codex`。传 `openai` 被拒：`400 {"error":"provider must be \"claude\" or \"codex\""}`。
- **不传时默认按 `claude` 处理，不会根据模型名自动识别**。实测对 `gpt-6-astra` 不传 `provider`，响应里 `"provider": "claude"` —— 会走错检测流程。
- 因此配置里每个模型都必须能推出 `provider`。实现方式：按模型名前缀归类（`claude-*` → `claude`，`gpt-*` / `codex-*` → `codex`），并允许在配置中对单个模型显式覆盖，以应对命名不规则的情况。

实测验证记录：

| 模型 | provider | 结果 |
|------|----------|------|
| `claude-opus-5-5` | 未传（默认 claude） | `done` · `attr_uncertain` · total 50 |
| `gpt-6-astra` | 未传（默认 claude） | `error` · 目标站 503 `model_not_found`（该 sk 分组无此渠道） |
| `gpt-6.1-sol` | `codex` | `done` · `attr_match` · total 100 |
| `gpt-6.1-sol` | `openai` | `400` 拒绝，provider 取值非法 |

配置校验：启动时按模型名前缀归类到 `claude` / `codex`，无法归类的模型名直接拒绝并提示不支持，而不是等运行时检测失败才发现。

### 3.7 浅测（attributionOnly）的响应是另一套结构（已实测）

文档未说明这点：`attributionOnly: true` 返回的**不是** 11 维评分的子集，而是一套独立的归因结构。

```json
{
  "status": "done",
  "mode": "attribution",
  "provider": "codex",
  "checkTokenUsage": false,
  "expectedModel": "gpt-6.1-sol",
  "responseModel": "gpt-6.1-sol",
  "scores": { "model_attribution": 10 },
  "stepStatus": { "model_attribution": "done" },
  "total": 100,
  "verdictKey": "attr_match",
  "attribution": {
    "prediction": "gpt-6.1-sol",
    "probability": 77,
    "family": "gpt",
    "familyProbability": 100,
    "claimedInBank": true,
    "usedOutputs": 3,
    "swapSuspected": false,
    "top": [ {"model":"gpt-6.1-sol","probability":77}, {"model":"gpt-6-astra","probability":23} ],
    "reason": "指纹归因为 gpt-6.1-sol(77%),与声称一致"
  }
}
```

要点：

- `mode` 字段区分两套体系：`attribution`（浅测）vs 完整检测。
- **浅测的 `verdictKey` 不在 §3.4 的五值域内**。已观测到 `attr_match`（归因一致，score 10 / total 100）与 `attr_uncertain`（置信不足，score 5 / total 50）。可能还有表示"确认被换"的第三种取值，未观测到。
- `scores` 只含 `model_attribution` 一维，`total` = 该维 × 10。**浅测与深测的 total 不可直接同图比较**——深测的 100 是 11 维满分，浅测的 100 只代表归因一维。
- `attribution.swapSuspected` 是明确的布尔结论，比分数更适合驱动"是否被换"的告警。
- `responseModel` 在 `attr_uncertain` 时为 `null`，在 `attr_match` 时等于预测模型。

**对数据模型与 UI 的影响**：

1. `probe_runs` 增加 `mode` 列（`attribution` / `full`）与 `attribution_json` 列。
2. `verdict_key` 的取值域要同时容纳两套体系，**不要用数据库枚举约束**，按 TEXT 存，Go 侧做展示映射。
3. 主看板的趋势图**不能把浅测与深测的 total 混在一条线上**。原型里"深测/浅测区分标记"的设计必须落实为：两条独立序列，或只用深测画分数趋势、浅测只画判定色块。这是原型里没考虑到的真实约束。
4. 浅测行要展示 `attribution.prediction` + `probability` + `swapSuspected`，这比单一分数信息量大得多。气泡在浅测时应显示 `top[]` 概率分布与 `reason`，而非"扣分维度"。


---

## 4. 架构

### 4.1 定位与边界

独立子目录 `cctest-probe/`，独立 Go 模块 `github.com/QuantumNous/new-api/cctest-probe`，独立容器，自己的端口和 SQLite 文件。

与其他项目的关系：

- **不 import 主站包**，不读主站数据库，不走 `/api/sql/*`。只以普通客户端身份用 sk 调主站对外 API（实际上连这个都是 cctest 代我们打的，本服务自己甚至不直接调主站）。
- **不读 ops-site 的 `datasource.db`**，不 import 任何跨项目包。
- 依赖策略**参照 ops-site，不照抄 token-portal**。token-portal 有"Go 侧零第三方依赖"和"无状态不落盘"两条铁律，本服务两条都必然破——需求本身就是持久化。所以参照有 `go.sum` 和 `data/` 卷的 ops-site。

### 4.2 依赖（对齐 ops-site 已有版本，不引新东西）

```
go 1.25.1

github.com/glebarez/go-sqlite  v1.21.2   纯 Go 免 CGO，driver 名 "sqlite"（与 ops-site 一致）
gopkg.in/yaml.v3           v3.0.1    配置解析
github.com/joho/godotenv   v1.5.1    .env 加载
github.com/stretchr/testify v1.11.1  测试
```

HTTP 服务、cctest client、JSON 全部标准库。cron 调度自己写（见 §5.1），不引 cron 库。

前端与 token-portal 同栈：React 19 + antd 5 + Vite + TypeScript，产物 `go:embed` 进二进制，单容器单进程单端口。不引 Nginx。

### 4.3 包结构

```
cctest-probe/
  cmd/cctest-probe/        main：加载 .env → 解析 probe.yaml → 开库 → 起调度器 → 起 HTTP
  internal/config/         probe.yaml 解析、env 占位符展开、启动校验
  internal/cctest/         cctest.ai API client（标准库 net/http）
  internal/store/          SQLite schema、迁移、查询
  internal/scheduler/      cron 解析、两档节奏触发、任务状态机、轮询、重启恢复
  internal/httpapi/        REST 端点、session 鉴权、脱敏
  internal/web/            go:embed 前端产物
  web/                     React 前端源码（结构仿 token-portal/web）
  data/                    SQLite 文件（挂卷）
  probe.yaml               配置（进仓，无密钥）
  .env.example             密钥模板（进仓）
```

### 4.4 配置文件

`probe.yaml`：

```yaml
# 被检测的目标站（cctest 会自动追加 /v1/messages）
target_url: https://api.example.com

# cctest.ai 接入
cctest:
  api_key: ${CCP_CCTEST_KEY}
  base_url: https://cctest.ai        # 可覆盖，便于联调
  poll_interval: 3s                  # 官方建议 2-3s
  task_timeout: 15m                  # 单任务上限，深测 11 轮可能数分钟
  max_retries: 2                      # 平台侧失败（5xx/网络）的重试次数

# 两档节奏
schedule:
  shallow:
    cron: "0 */4 * * *"              # 每天 6 次
    attribution_only: true
    enabled: true
  deep:
    cron: "0 3 * * *"                # 每天 1 次
    check_token_usage: true
    enabled: true
  concurrency: 1                      # 同时在跑的检测任务数上限

# 档位。顺序即页面展示顺序。
# 当前固定两档、四个模型（用户 2026-10-19 确认），后续按需增减。
# provider 由模型名前缀自动归类（claude-* → claude，gpt-*/codex-* → codex），
# 命名不规则时可写成 "模型名@provider" 显式覆盖，例如 my-alias@codex
#
# 四个模型两档都测，所以 models 可提到 defaults 里避免重复；
# 某档要测不同集合时在该档用 models 覆盖。
default_models:
  - claude-opus-5-5
  - claude-sonnet-5-5
  - gpt-6.1-sol
  - gpt-6-astra

tiers:
  - id: tier1
    name: 1 档
    sk: ${CCP_SK_TIER1}
  - id: tier2
    name: 2 档
    sk: ${CCP_SK_TIER2}

# 对外公开页
public:
  enabled: true
  retention_days: 90                  # 公开页最多回溯天数
```

`.env`：

```
CCP_PORT=3100
CCP_ADMIN_PASSWORD=...
CCP_CCTEST_KEY=cct-...
CCP_SK_TIER1=sk-...
CCP_SK_TIER2=sk-...
CCP_DB_PATH=./data/probe.db
```

环境变量前缀统一 `CCP_`。`${VAR}` 占位符在 `sk` 和 `cctest.api_key` 上支持；缺失即启动失败（fail fast，不要跑起来才发现某档没 key）。

### 4.5 启动校验（fail fast）

启动时必须全部通过，任一不过就退出并打印清楚原因：

1. `target_url` 非空且是合法 URL。
2. `cctest.api_key` 展开后非空、以 `cct-` 开头。
3. 每个 tier 的 `id` 唯一、`sk` 展开后非空、生效的模型集合（`models` 或 `default_models`）非空。
4. 同一 tier 内 model 不重复。
5. cron 表达式可解析。
6. `CCP_ADMIN_PASSWORD` 非空（否则登录层形同虚设）。
7. SQLite 文件所在目录可写。

日志里**绝不打印 sk 和 cct- key 的值**，只打印"tier gold sk 已加载（长度 48）"这类不可反推的信息。

---

## 5. 调度与任务状态机

### 5.1 cron

自己实现标准 5 字段 cron（分 时 日 月 周），只需支持 `*`、数字、`*/n`、逗号列表、区间——配置里的用法不超出这个范围。不引第三方 cron 库，避免为了三种语法拖进一个依赖。时区用本机时区。

进程内一个 ticker 每分钟对齐检查一次，到点就把该跑的组合推入任务队列。

### 5.2 任务生命周期

一轮触发会为"每个 tier × 该 tier 的每个 model"生成一个任务。任务是异步两段式：

```
生成 → POST /api/v1/check 拿 taskId → 落库 (status=running, cctest_task_id)
     → 每 poll_interval 轮询 GET /api/v1/check/:taskId
     → done: 解析 scores/verdict/tokenAudit 入库 (status=done)
     → error: 记录 error 字段 (status=failed, failure_kind=target_error)
     → 超过 task_timeout: (status=failed, failure_kind=timeout)
```

`schedule.concurrency` 限制同时在跑的任务数，默认 1——串行最省心，也避免并发打自己的站造成互相干扰的延迟读数。

### 5.3 失败分类（这是 UI 正确性的基础）

必须区分三种，因为它们在页面上的含义完全不同：

| failure_kind | 触发条件 | 含义 | UI 呈现 |
|--------------|----------|------|---------|
| `platform_error` | cctest 返回 5xx、网络不通、401、credit 耗尽 | **我们的监控失效**，与服务质量无关 | "未测到"，灰色，不计入可用率 |
| `target_error` | cctest 成功跑完但报告目标站错误（`error` 字段非空） | 我们的站对该模型返回了错误 | 异常，红色，计入 |
| 无（status=done） | 跑完且有判定 | 测到了结果，好坏看 verdictKey | 按 verdict 着色 |

`platform_error` 走指数退避重试（`max_retries` 次），仍失败就记录并等下一个 cron 周期。**退避不能无限重试**，否则 §2.4 提到的无预算上限会放大成烧钱。

### 5.4 重启恢复

进程启动时扫 `status IN ('pending','running')` 且有 `cctest_task_id` 的记录，继续轮询，**不重新 POST**——credit 已经扣过了，重发等于白烧一次。

若该 taskId 在 cctest 侧已过期/查不到，记 `failure_kind=platform_error` 收尾，不留永久 running 的僵尸记录。

启动时还要把超过 `task_timeout` 仍在 running 的陈旧记录清理成 failed（防止上次进程被 kill 留下的悬挂状态）。

---

## 6. 数据模型（SQLite）

档位与模型配置**不入库**（在 yaml 里），所以没有配置表。代价是改档位要重启服务——对这个场景可接受，换来的是配置单一来源、无需做配置的 CRUD 与一致性维护。

### 6.1 `probe_runs` — 一次检测任务一行

| 列 | 类型 | 说明 |
|----|------|------|
| `id` | INTEGER PK | 自增 |
| `tier_id` | TEXT | 档位 id，对应 yaml |
| `model` | TEXT | 请求的模型名 |
| `depth` | TEXT | `shallow` / `deep` |
| `mode` | TEXT | cctest 返回的 `mode`：`attribution`（浅测）/ 完整检测。与 `depth` 冗余但按响应原样存，便于校验 |
| `provider` | TEXT | `claude` / `codex`，请求时显式传的值 |
| `cctest_task_id` | TEXT | cctest 侧任务 id，重启恢复靠它 |
| `status` | TEXT | `pending` / `running` / `done` / `failed` |
| `failure_kind` | TEXT NULL | `platform_error` / `target_error` / `timeout` |
| `error_message` | TEXT NULL | 失败详情（仅登录可见） |
| `verdict_key` | TEXT NULL | 两套取值域共存：深测 `official`/`official_flawed`/`unofficial`/`reversed`/`not_claude`；浅测 `attr_match`/`attr_uncertain`。按 TEXT 存，**不加枚举约束**（见 §3.7） |
| `total_score` | INTEGER NULL | 0–100 |
| `response_model` | TEXT NULL | 实际检测到的模型名，与 `model` 不符即为被换 |
| `stream_channel` | TEXT NULL | |
| `non_stream_channel` | TEXT NULL | |
| `latency_ms` | INTEGER NULL | |
| `scores_json` | TEXT NULL | 11 维评分原样存 JSON |
| `token_audit_json` | TEXT NULL | tokenAudit 原样存 JSON（仅深测有） |
| `attribution_json` | TEXT NULL | 浅测的 `attribution` 对象原样存（prediction/probability/top[]/swapSuspected/reason） |
| `swap_suspected` | INTEGER NULL | 从 attribution 提取的布尔，单列存便于索引与告警查询 |
| `raw_json` | TEXT NULL | cctest 完整响应，留作证据与排查 |
| `started_at` | INTEGER | Unix 秒 |
| `finished_at` | INTEGER NULL | |

索引：`(tier_id, model, started_at DESC)` 支撑主看板"取每个组合最新一条"与详情页趋势；`(status)` 支撑重启恢复扫描；`(started_at)` 支撑按时间范围清理。

`scores_json` / `token_audit_json` / `raw_json` 用 TEXT 存 JSON 而非拆成列：维度数量由 cctest 决定，他们加一维我们不该改 schema。查询时在 Go 侧解析。

### 6.2 `status_snapshots` — 镜像 cctest 自己的聚合

| 列 | 类型 | 说明 |
|----|------|------|
| `id` | INTEGER PK | |
| `monitor_id` | TEXT NULL | 空表示账号级 `/status` |
| `payload_json` | TEXT | 原样存 |
| `captured_at` | INTEGER | |

**v1 不实现这张表**。原设计用于镜像 cctest 账号级聚合，但 §3.3 实测证明该端点不存在（`/api/v1/status` 返回的是厂商状态镜像且无需鉴权）。表结构在此留档，待确认真正的聚合端点后再启用。

### 6.3 迁移

SQLite 单库，自己写顺序迁移（`internal/store/migrations.go` 里一个 `[]migration{}`，记录版本号到 `schema_version` 表）。不引迁移框架。

注意：主站的三库兼容铁律（SQLite/MySQL/PG）**不适用于本服务**——这是本服务私有的 SQLite，不是主站数据库。可以放心用 SQLite 特性。但不要用 GORM，标准库 `database/sql` 足够。

### 6.4 保留策略

`public.retention_days` 只约束公开页回溯范围，不删数据。数据库本身不自动清理——探测记录量很小（默认节奏下每天 7 次 × 组合数，一年约几万行），留全量。若将来需要清理，加一条按 `started_at` 的定时删除即可。

---

## 7. HTTP API

### 7.1 端点

| 方法 | 路径 | 鉴权 | 说明 |
|------|------|------|------|
| POST | `/api/login` | 无 | 提交管理密码，成功发 session cookie |
| POST | `/api/logout` | 可选 | 清 cookie |
| GET | `/api/session` | 无 | 返回当前是否已登录（前端判断渲染哪层） |
| GET | `/api/overview` | 无（内容按登录态脱敏） | 主看板数据：按档位分组，每组每模型的最新判定 + 趋势点 |
| GET | `/api/detail?tier=&model=` | 无（脱敏） | 二级详情页数据 |
| GET | `/api/runs?tier=&model=&limit=&before=` | 无（脱敏） | 某个 tier+model 的历史记录分页。**详情页内嵌用**，普通用户可读（脱敏后） |
| GET | `/api/history` | **需管理员** | 全局检测历史页（跨档位记录流、筛选、导出）。普通用户整页不可见 |
| GET | `/api/runs/:id/raw` | **需管理员** | 原始 JSON |
| POST | `/api/probe` | **需管理员** | 手工触发一次检测（指定 tier/model/depth） |
| GET | `/api/config` | 无 | 档位与模型清单（不含 sk），供前端渲染骨架 |

### 7.2 两种角色

只有两种角色，没有中间态：

| | 普通用户（未登录） | 管理员（登录） |
|---|---|---|
| 可见页面 | 主看板 + 二级详情页，**仅此两页** | 全部页面 |
| 检测历史页 | ❌ 整页不可见，路由直接跳回主看板 | ✅ |
| 手工触发检测 | ❌ 按钮不渲染，端点 401 | ✅ |
| 原始 JSON | ❌ 端点 401 | ✅ |
| 判定 / 总分 / 趋势 | ✅ 全量照实 | ✅ |
| 归因结论（prediction / probability / swapSuspected / reason） | ✅ | ✅ |
| 11 维评分明细 | ❌ | ✅ |
| tokenAudit（逐轮费用、倍率、基线、cacheHitRate） | ❌ | ✅ |
| 错误详情 | ❌ 只给"未测到 / 异常"两类 | ✅ 完整错因 |
| response_model / stream_channel / non_stream_channel | ❌ | ✅ |

### 7.2.1 脱敏在服务端执行

未登录时，响应中**不包含**敏感字段（而不是置空后传给前端再隐藏，更不是靠前端 CSS 隐藏）：

不下发：`scores`、`token_audit`、`error_message`、`response_model`、`stream_channel`、`non_stream_channel`。
保留：`tier_id`、`tier_name`、`model`、`depth`、`mode`、`verdict_key`、`total_score`、`latency_ms`、`started_at`、`attribution`（归因结论，这是"得分怎么来的"的核心，对普通用户开放）、`failure_kind`（但归并成"未测到 / 异常"两类，不给具体错因）。

`sk` 和 `cct-` key **任何时候都不出现在任何响应里**，包括管理员登录后。

**实现要求**：脱敏必须在一个统一的出口函数里做（例如 `httpapi.sanitize(run, isAdmin)`），不要在每个 handler 里各写一遍——漏一处就是数据泄漏。测试里要有一条针对"未登录响应不含敏感字段"的断言（见 §10.4）。

### 7.3 会话

管理密码比对用 `crypto/subtle.ConstantTimeCompare`。session 用随机 32 字节 token，存进程内 map（重启即失效，可接受——这是单管理员的运维工具）。cookie 设 `HttpOnly`、`SameSite=Lax`，HTTPS 环境下加 `Secure`。

登录接口要有失败限速（同 IP 连续失败后退避），否则单密码接口会被暴力枚举。

### 7.4 手工触发

`POST /api/probe` 让运维在怀疑出问题时立刻测一次，不等 cron。要点：

- **仅管理员**。未登录请求返回 401，前端对普通用户**不渲染该按钮**（不是渲染后 disabled——按钮存在就会引发"为什么点不了"的疑问，且给了攻击者端点线索）。
- 受 `schedule.concurrency` 同一个闸门约束，不能并发刷爆。
- 会真实消耗 credit 和 token，前端要在按钮上写明"深测约 $0.3"。
- 对同一 tier+model 做短时间内去重（例如 1 分钟内不重复触发），防手抖连点。

---

## 8. 前端

### 8.1 技术栈与风格

仿 `token-portal/web`：React 19 + antd 5 + Vite 6 + TypeScript，`react-router-dom` 路由。自绘卡片/指标块用自己的 CSS（仿 `token-portal/web/src/styles/prototype.css` 的变量体系），antd 只用于 Segmented、Tooltip、Table、DatePicker 这类交互控件——与 token-portal 同样的分工。

色值直接沿用：`--brand: #6d3bef`、`--bg: #f6f7fb`、`--border: #e8eaf2`、状态色 `--st-up: #21c25b` / `--st-mid: #f2870d` / `--st-down: #e5484d` / `--st-none: #d3d6e0`。

### 8.2 页面

```
/                      主看板          普通用户可见
/detail/:tier/:model   二级详情页      普通用户可见（内容脱敏）
/history               检测历史        仅管理员，普通用户访问直接重定向回 /
/login                 登录
```

**普通用户只有主看板和详情页两个页面**。侧边栏对普通用户只渲染「总览看板」一项——「检测历史」和任何管理入口都不显示，不是置灰。路由层也要挡：未登录直接访问 `/history` 重定向回 `/`，不能靠"菜单里没入口"当权限。

**主看板**：顶部 4 个 KPI（官方认定率、平均总分、异常组合数、今日检测次数）+ 按档位分组的卡片。每行：模型名（等宽字体）、判定标签、总分、7 点趋势条、延迟、最近检测时间、详情入口。异常行整行加浅色底突出。

管理员额外在卡头看到「立即检测」按钮（可选深浅两档，按钮上标注成本）。**普通用户看不到该按钮**——不渲染，而非 disabled。

**悬停气泡**（antd Tooltip 承载自绘内容），内容随记录类型与角色变化：

| | 浅测记录 | 深测记录 |
|---|---|---|
| 普通用户 | 归因结论：预测模型 + `top[]` 概率分布 + `swapSuspected` + `reason` | 判定 + 总分 + 归因结论 |
| 管理员 | 同上 | 额外：扣分维度条形列表 + 满分维度折一行 + 实际倍率 + 缓存命中率 |

两类都带"已连续 N 轮偏低"提示和详情入口。浅测没有 11 维也没有 tokenAudit（§3.7），所以浅测气泡对两种角色内容相同。

**二级详情页**：面包屑 + 4 KPI（当前总分、实际倍率、缓存命中率、首字延迟，每个带对比值）+ 总分趋势图（深测/浅测区分标记，x 轴标出掉分起点）+ 11 维明细卡（带文字解释扣分原因）+ Token 用量审计表（逐轮 + 合计/基线对比 + 异常说明）+ 历史检测记录表。

**普通用户的详情页**仍然回答"这个得分怎么来的"——保留趋势图、归因结论（预测模型 + 概率分布 + `swapSuspected` + `reason`）、历史判定记录。隐去的是 11 维明细卡、Token 审计卡、原始 JSON 入口、错误详情（服务端也不下发这些数据，见 §7.2.1）。

这个分界的理由：归因结论是"我们交付的是不是真模型"的直接证据，该给客户看；11 维明细和 tokenAudit 暴露的是成本结构与上游特征，属内部运营数据。

### 8.3 趋势图

不引图表库。总分趋势是等宽柱状，用 flex + 百分比高度即可（原型已验证这种画法够用），按 verdict 着色。11 维是水平条，同理。引 echarts/recharts 为了两个简单图表不值得。

### 8.4 i18n

本服务是内部运维工具 + 对外展示页，**只做中文**，不引 i18next。主站的前端 i18n 规则不适用于这个独立服务。

> 如果将来公开页要给海外客户看，再补 i18n。现在做是过度设计。

---

## 9. 部署

### 9.1 容器

单阶段前端构建 + Go 编译 + 单进程运行，与 token-portal 的 Dockerfile 结构一致：

```
stage1: bun install && bun run build   (web/)
stage2: go build (前端产物已 embed)
stage3: 运行时镜像，暴露 CCP_PORT，挂 data/ 卷
```

SQLite 文件在挂卷里，容器重建不丢数据。

### 9.2 本地开发

参照 ops-site 的 `ops-dev.sh` 提供 `ccp-dev.sh`：起后端（读 `.env` + `probe.yaml`）+ 前端 dev server，前端代理 `/api` 到后端。

记忆中记着 ops-site 的教训："必须用 `./ops-dev.sh up`，别手工 go build + 拼 env"——本服务的 dev 脚本要一次把 .env 加载、DB 初始化、前后端启动都做好，避免同类坑。

### 9.3 对外暴露

公开页要上公网，所以：

- 反代层加 HTTPS。
- 公开端点要有限速（防爬），建议在反代层做。
- `/api/runs/:id/raw` 和 `/api/probe` 必须确认鉴权生效后才能暴露到公网。

**安全提示**：这个服务默认把一部分数据公开到公网（`public.enabled: true`）。部署前务必确认 §7.2 的脱敏在服务端真正生效——测一遍未登录访问所有端点，确认 sk、11 维、倍率、错误详情都拿不到。

---

## 10. 测试

遵循项目 AGENTS.md 的后端测试质量约定：用 `stretchr/testify`（`require` 做 setup/致命断言，`assert` 做值检查），确定性表驱动测试，不写随机/压力/只验证"能跑"的测试。

必须覆盖的真实契约：

1. **配置解析与 env 占位符展开**：`${VAR}` 展开、缺失变量报错、内联 sk 可用、启动校验每条规则各一个失败用例。
2. **cron 解析**：`*`、`*/n`、逗号列表、区间，以及"给定时刻该不该触发"的边界（整点、月末、跨日）。
3. **失败分类**：给定 cctest 的各种响应（5xx、401、credit 耗尽、`error` 字段非空、超时），断言落库的 `failure_kind` 正确。这条直接决定 UI 正确性，是核心。
4. **脱敏与权限**：这是安全契约，必须覆盖：
   - 同一条 run 记录过 `sanitize(run, isAdmin)`，断言未登录结果里**不存在**敏感字段键（而非值为空）——用 map/JSON 键存在性断言，不是比较零值。
   - `POST /api/probe`、`GET /api/history`、`GET /api/runs/:id/raw` 未登录时返回 401，不返回数据。
   - 遍历所有返回 run 数据的端点，断言未登录响应中不含 `sk`、`cct-` 前缀字符串（防某个 handler 绕过统一出口）。
5. **重启恢复**：库里有 running 记录时，启动后继续轮询而非重发 POST；taskId 失效时正确收尾；陈旧 running 被清理成 failed。
6. **cctest client 响应解析**：用真实响应结构的 fixture，断言 11 维、tokenAudit、verdict 都正确映射；缺失字段（浅测无 tokenAudit）不报错。

cctest client 的测试用 `httptest.Server` 打桩，不打真实 API。

---

## 11. 留给实施者的决定

以下由实施者自行判断，不需要回头确认：

- 包内文件如何切分、函数命名、日志格式。
- session 存储的具体数据结构、清理策略。
- 趋势图取多少个点（原型用 7 点，按实际数据密度调）。
- 前端组件拆分粒度、CSS 文件组织。
- cron 实现的具体解析方式。
- 迁移文件的组织形式。
- `ccp-dev.sh` 的具体参数设计。
- 退避重试的具体时间序列。
- 气泡用 antd Tooltip 还是 Popover。

## 12. 已知待实测项

这些在实现时需要用真实 cct- key 验证，文档无法确定：

1. ~~`provider` 字段的合法取值集合~~ — **已实测解决**：只有 `claude` / `codex`，且必须显式传（见 §3.6）。
2. `concurrency` 参数对 credit 消耗的影响（是否按并发倍数扣）。
3. ~~`GET /api/v1/status` 的返回形态~~ — **已实测解决**：返回厂商状态镜像、无需鉴权，与文档描述不符（见 §3.3）。该数据源已从 v1 移除。
4. cctest 侧 taskId 的有效期（影响重启恢复的兜底逻辑）。
5. credit 余额接口 — **已探测未找到**：`/api/v1/credits`、`/credit`、`/me`、`/account`、`/monitors`、`/checks` 全部 404。官网「Check Credits」按钮走的应是内部端点。余额只能在控制台人工看，页面上无法展示。鉴于 §2.4 不做预算控制，这意味着**额度耗尽只能通过检测开始持续失败（`platform_error`）被动发现**，实现时应把这种失败在 UI 上明确标为"监控系统失效"而非服务质量问题。
6. 浅测是否存在表示"确认被换"的第三种 `verdictKey`（已观测 `attr_match` / `attr_uncertain`）。遇到未知取值时 UI 要能优雅降级，不要崩在未知枚举上。
7. 深测（`checkTokenUsage: true`）的完整 11 维响应未实测（本轮只打了浅测，深测每次 ~$0.3）。§3.2 的字段清单来自官方文档，实现时需用一次真实深测校验。
