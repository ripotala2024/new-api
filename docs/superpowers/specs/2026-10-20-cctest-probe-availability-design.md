# cctest-probe — 模型可用性检测设计文档

- 状态：待实施
- 日期：2026-10-20
- 分支：`feat/cctest-probe-portal`（在现有 cctest-probe 模块内扩展）
- 上游设计：`docs/superpowers/specs/2026-10-19-cctest-probe-portal-design.md`（下称「质量设计文档」）

本文档只描述新增的可用性检测维度。质量检测（三档位 × cctest.ai 深测）的既有行为一律不动，凡本文档未提及之处，均以质量设计文档为准。

---

## 1. 意图与为什么要做

现有 cctest-probe 回答的是一个问题：**这个档位交付的模型是不是被换成便宜货了**。它靠 cctest.ai 跑 11 轮深测，拿回 11 维评分与指纹归因。这种检测贵（每次 1 credit + 真实 token）、慢（数分钟）、因而稀（最密每 2 小时一轮）。

但运维日常最常问的是另一个问题：**现在还通不通**。

这两个问题的答案不能互相替代：

- 一个模型可以「质量满分但此刻 502」——深测是 2 小时前跑的，那时好着。
- 一个模型也可以「请求秒回但回的是便宜货」——通不通和真不真是两件事。

质量检测的节奏天然无法回答「现在」。把它加密到分钟级在成本上不可能（每次 1 credit），在语义上也不对（11 轮深测测的不是连通性）。

故新增一个独立维度：由 cctest-probe 自己拿档位的 sk 直接向目标站发最小请求，不经 cctest.ai，不花 credit，跑在分钟级。

### 1.1 目标

- 分钟级回答「每个档位的每个模型此刻通不通」
- 给出可用率与延迟趋势，可对外当作服务在线的信任背书
- 故障时能查到每一次失败的错因原文，供复盘定位
- 配置（模型清单、节奏、阈值）与质量检测完全解耦，互不牵连

### 1.2 非目标

- **不做告警外发**。不发 webhook、不发企微/钉钉、不发邮件。状态只体现在页面上。
- **不做 SLA 承诺或工单联动**。可用率是观测值，不是对外承诺的履约凭证。
- **不替代质量检测**。可用性探针不解析响应内容质量，不做指纹归因，不判断是否被换。
- **不做自动处置**。发现不可用不会摘流量、不切渠道、不改配置。
- **不引入新密钥**。sk 复用档位已有的，不新增任何环境变量形式的凭据。
- **不改主站**。cctest-probe 与主站 new-api 保持零代码耦合，探针只是主站的一个普通 API 客户端。

### 1.3 反目标（做成这样就算失败）

- **看板频繁跳色**。上游偶发抖动在所难免，若单次失败即标红，人看几次就不看了，这个页面也就废了。这是设置连败阈值的全部理由。
- **把平台自身故障画成目标站故障**。探针自己网络不通、配置错了、进程刚起来还没探过，这些都不是目标站的问题，不能标红。质量检测里 `platform_error` 与 `target_error` 的区分在这里同样必须成立。
- **公开页泄漏内部信息**。可用率可以对外，但错因原文里带着上游渠道名、内网地址、乃至我们的 sk，一个都不能下发给未登录用户。
- **配置两套入口互相覆盖**。可用性与质量共享同一份 override revision，若各自一个保存按钮而不处理并发，后保存的会静默吃掉前一个。
- **探针把目标站打崩**。分钟级 × 十几个组合，若无并发闸门与超时约束，这个「监控」本身就是一次小规模压测。

---

## 2. 关键决策（用户已定）

以下每一条都是用户在设计会谈中明确选定的，不是推断。实施时如需偏离，必须回到用户确认。

### 2.1 探测手段：自己直连目标站

cctest-probe 用档位的 sk 直接向 `target_url` 发请求，**不经过 cctest.ai**。

被否决的两个备选：

- 走 cctest 的 `attributionOnly` 浅测当探针——每次仍占 1 credit，频率上不去；且浅测是为指纹归因设计的，拿它当「通不通」偏重。
- 直连 + 定期叠加 cctest 浅测做交叉验证——要维护两套探测路径与两套判定口径，收益不抵复杂度。

**后果**：可用性检测完全不复用现有 cctest client 与异步两段式任务状态机（`internal/cctest`、`Runner.pollUntilTerminal`）。它是一条新的、同步的、单次请求即出结果的短路径。这是本设计最大的结构性决定。

### 2.2 探针形状：最小非流式请求

一次探针 = 一个非流式请求，`max_tokens` 取最小值，prompt 是一句极短文本。只要 HTTP 200 且响应体能解析出合法 content，即判定本次成功。

被否决的备选：

- 流式探针（测 TTFB 与流是否正常结束）——能捕到「流开了但不出字」这类上游故障，信息更全，但实现与判定都更复杂。
- 流式 + 非流式各打一次——请求量翻倍。

**后果**：测不到流式通道独有的故障（流开了不出字、中途断流）。这是已知且接受的盲区，写入 §9 残留未知。

### 2.3 模型清单：按档位各配一份

每个档位各配一份可用性模型清单，与该档的质量清单相互独立：可以相同、可以不同、可以为空（为空即该档不做可用性检测）。sk 直接用该档已有的 sk。

被否决的备选：

- 全局一份平铺清单 + 指定某个档位的 sk——分不出「哪个档位的这个模型挂了」。
- 全档位 × 全模型笛卡尔积——请求量 = 模型数 × 档位数，且某档本不供该模型时会报假故障。

**后果**：数据形状仍是 `(tier_id, model)`，与质量检测一致，存储与页面结构可沿用既有骨架。

### 2.4 判定口径：连续失败才置故障

单次探针的结果只是原始事实。对外状态由连续计数决定：

- 连续 `fail_threshold` 次失败 → 状态落为「故障」（默认 2）
- 连续 `recover_threshold` 次成功 → 状态回到「正常」（默认 2，理由见 §7.1.1）
- 两者之间 → 「观察中」

阈值均可配。

被否决的备选：

- 单次失败即判——看板会被偶发抖动打成频闪（见 §1.3 反目标第一条）。
- 只算窗口成功率不分红绿——「现在是不是挂了」这个最常问的问题反而答不上来。

### 2.4.1 探针对主站的真实成本：已知并接受

「不花 credit」只对 cctest.ai 成立。探针用档位的真实主站令牌直打 `target_url`，故在主站侧每次探针都是一次**完整的业务请求**：

- 走 `PreConsumeTokenQuota` / `PostConsumeQuota`，真实扣减该档位令牌的额度
- 由 `model.RecordConsumeLog` 写入一行消费日志
- 计入主站的调用量与成功率统计

按 `*/5` × 8 个组合估算：约 2300 次/天、84 万行消费日志/年，且这些令牌挂在真实用户账号下。

**用户已知情并明确接受**，不做任何规避。被否决的两个方案及其否决理由（避免后续有人重提）：

- 为探针单配一个监控专用令牌 —— 违反 §1.2「不引入新密钥」
- 探针请求带标记、主站侧从日志与统计中排除 —— 违反 §1.2「不改主站」，本服务与主站的零耦合是刻意的

**后果**：若将来档位令牌额度被探针慢性耗尽，或主站运营统计被探针流量污染到影响判断，处置手段是**调低节奏**（改 `availability.cron`，配置页上可改），而不是加白名单或改主站。实施者不要自行引入标记头或新令牌。

### 2.5 告警：不做

状态变化只体现在页面。不发任何外部通知，不建事件表。

**后果（用户已知情接受）**：半夜挂了没人知道，要等有人打开页面。

### 2.6 存储：全量落库 + 到期清理

每条探针都落一行（时间、tier、model、结果、延迟、错因）。按保留天数定期物理删除，天数可配。

可用率与延迟趋势一律从这张明细表现算，**不建聚合表**。

被否决的备选：

- 原始数据短期保留 + 小时级聚合表——库更小、长期趋势更快，但要多写一个聚合任务和一张表，且老数据查不到具体错因。
- 只存状态迁移 + 最新一条——库最小，但算不出可用率，也没有延迟趋势。

**后果**：按 5 分钟一轮、十几个组合估算，约每天 4000 行；保留 30 天约 12 万行。SQLite 轻松承受。这是与质量检测 `probe_runs` 表（只在人工保存或小时级检测时增长）的量级差异所在，故需要清理任务——质量检测没有。

### 2.7 可见范围：双角色 + 独立嵌入页

可用性页面做成双角色，与现有总览一致：

- 未登录可见：状态、可用率、延迟趋势
- 仅管理员可见：失败错因原文、失败来源分类（`failure_kind`）、手工触发按钮

脱敏在**服务端**完成——未登录时相关字段整个键消失，不是前端隐藏。

嵌入模式新增一个独立路由（见 §2.8），不与质量总览混在一页。

**理由**：可用率这个数字比掺假评分更容易被客户理解，适合当信任背书。代价是脱敏出口要扩一套可用性记录的规则。

### 2.8 嵌入路由：各页一条，现有地址不动

- `/embed` —— 继续是质量总览。嵌入方已经在用这个地址，不改。
- `/embed/availability` —— 新增，可用性嵌入页。

两条各自是一棵不带顶栏与菜单的树，彼此**不互相链接**（嵌入页刻意没有导航）。

实施陷阱：现有 `/embed` 下有一条 `path="*"` 通配回收（见 `web/src/App.tsx:44`），新路由必须排在它前面，否则会被吞掉并跳回总览。

### 2.9 配置位置：并入现有配置页

可用性配置与质量配置同在 `/settings`，分成两段（或两个标签页）。

**理由**：底层本来就是同一份 override revision + 同一套乐观锁，拆成两个页面各自保存就要处理互相覆盖，而用户心里「改 cctest-probe 的配置」是一件事、一个入口。

**后果**：现有 `web/src/pages/Settings.tsx` 已 470 行，加完会到 700 行上下，超出单文件 500 行的软约束。故可用性那一段**拆成独立子组件文件**，页面本体仍是一个路由、一个保存动作。

---

## 3. 探针契约

### 3.1 两种协议格式，按 provider 分流

目标站（`target_url`，当前为 `https://api.lingmiaoai.com`）是一个聚合网关，同时提供 Anthropic 与 OpenAI 两套协议。模型的 provider 由现成的 `config.ResolveProvider` 判定（`claude-*` → `claude`，`gpt-*`/`codex-*` → `codex`，支持 `别名@provider` 显式覆盖），探针据此选择端点与请求体。

**必须按 provider 分流，不能统一用一种格式。** 质量设计文档 §3.6 已记录过同类教训：cctest 在 provider 缺失时默认按 claude 处理，对 GPT 模型会静默走错流程、结果全部失真。直连探针若用错协议，拿到的会是 400 而非真实可用性——那是我们自己请求写错了，却会被记成目标站故障。

**provider = claude**

- 端点：`POST {target_url}/v1/messages`
- 认证头：`x-api-key: {tier.sk}` 与 `anthropic-version: 2023-06-01`
- 请求体要点：`model`、`max_tokens` 取最小值、`messages` 一条极短 user 文本、不带 `stream`（或显式 `false`）
- 成功响应形状：`content` 数组非空

**provider = codex**

- 端点：`POST {target_url}/v1/chat/completions`
- 认证头：`Authorization: Bearer {tier.sk}`
- 请求体要点：`model`、`max_tokens`(或 `max_completion_tokens`，见下)、`messages` 一条极短 user 文本、不带 `stream`
- 成功响应形状：`choices` 数组非空

> **实施前必须实测确认的点**：部分新版 GPT 模型只接受 `max_completion_tokens` 而拒绝 `max_tokens`，且可能忽略/拒绝自定义 `temperature`。实施时先用当前配置里的实际模型名（`gpt-6.1-sol`、`gpt-6-astra`、`gpt-5.6-sol`）各打一次真实请求确认请求体形状，再写死。猜错的表现是全档位常红，而原因是我们的请求不合法。

### 3.2 单次探针的判定

一次探针产出四种结果之一。这个分类是整个功能的语义地基，页面与状态机都建立在它上面。

| 结果 | 触发条件 | 归类 |
|------|---------|------|
| `ok` | HTTP 2xx 且响应体能解析出非空 content/choices | 成功 |
| `http_error` | HTTP 非 2xx（4xx/5xx 皆算） | 目标站失败 |
| `bad_response` | HTTP 2xx 但响应体解析不出合法内容（空 content、JSON 不合法、被中间层改写成 HTML） | 目标站失败 |
| `transport_error` | 连接不上、DNS 失败、TLS 失败、超过探针超时 | 目标站失败 |

**为什么 4xx 也算目标站失败**：401（sk 失效）、404（模型下线）、429（限流）都是「客户此刻用不了」的真实表现。这里的请求是我们直接发给自己的站的，没有第三方中间人，所以不存在质量检测那种「cctest 平台自身不可达」的第三方失败类别。

**但探针自身的配置错误不算目标站失败**：provider 解析不出、档位不存在、模型清单为空，这些在发请求之前就能发现。此时**不落库、不计入连败**，只记日志并跳过。理由见 §1.3 反目标第二条：把自己的配置错误画成目标站故障，会让看板失去可信度。

延迟（`latency_ms`）记整个 HTTP 往返耗时，失败时也记（记到失败发生那一刻），`transport_error` 超时时即为超时阈值本身。

### 3.2.1 同轮全失败视为探针侧异常（用户已定）

`transport_error`（连不上、DNS 失败、TLS 失败、超时）是最可能由**探针侧**引起的那一类失败：探针所在主机的出口抖动、DNS 解析挂了、容器网络掉了，都会让它整片出现。若把这类无条件算成目标站故障，看板会在我们自己网络抖一下时全档位标红，而目标站其实好着——这正是 §1.3 反目标第二条要避开的。

故引入一条抑制规则：

> **同一轮派发中，若所有组合的结果都是 `transport_error`，则这一轮判定为探针侧异常。**

探针侧异常的处理：

- **仍然落库**，`outcome` 照实记为 `transport_error`，一条不少。这是真实观测，丢掉它等于在最该留痕的时候没有记录。
- **新增一列 `round_verdict` 标记该轮为 `probe_side`**，正常轮为空串。
- **不计入连败计数**。`ComputeState` 跳过 `round_verdict = 'probe_side'` 的条目——跳过而非算作成功，否则一次网络抖动会把真实的 `down` 洗回绿灯。
- **不计入可用率分母**。这段时间我们没有有效观测，不是目标站没在服务。
- 页面上该组合显示第五态「探针侧异常」（见 §7.1、§8.2），**不是故障色**。

为什么用「同轮全失败」而不是别的判据：

- 它不需要额外的健康检查目标（否则要再引入一个「探针自己能不能上网」的探测点，而那个点本身也会挂）
- 单个组合的 `transport_error` 仍然算目标站失败——只有某个模型连不上，那是真问题
- 判据完全来自本轮已有数据，不依赖历史，不引入时间窗口的歧义

**仅当本轮组合数 >= 2 时适用。** 只配了一个组合时无法区分「探针侧挂了」与「这一个模型连不上」，此时照常算目标站失败。这个边界必须在代码里显式判断并注释，否则单组合配置下会出现「永远不会标红」的静默失效。

**实施后果**：`Scheduler` 必须以「轮」为单位汇总结果后再落库，不能每个组合探完就各自独立写库。这与质量检测的派发模型不同（那里每个组合完全独立）。一键全测（`probe-all`）同样按一轮处理；单组合手工触发不适用此规则（组合数为 1）。

### 3.3 探针超时

单次探针有独立的超时配置（`probe_timeout`，默认建议 30s），与质量检测的 `cctest.task_timeout`（15 分钟）无关。

超时必须显著短于探针周期，否则上一轮还没结束下一轮就来了。实施时在配置校验阶段检查这个关系（见 §5.3）。

---

## 4. 架构

### 4.1 新增与改动的边界

可用性检测不复用 cctest 任务状态机（§2.1 的直接后果）。它是一条独立的短路径：

```
availability.Scheduler(cron 到点)
  └─> availability.Prober.Probe(tier, model)      单次同步 HTTP
        ├─> 按 provider 构造请求 → 直连 target_url
        ├─> 分类结果（§3.2 四态）
        └─> store.CreateProbe(...)                 一行明细
  └─> state.Recompute(tier, model)                 连败计数 → 对外状态
```

与质量检测共用的：`config`（配置加载与覆盖机制）、`settings`（快照与原子换指针）、`store`（同一个 SQLite 句柄）、`cron`（5 字段解析）、`httpapi`（鉴权与脱敏出口）、各档位的 sk。

完全不共用的：`cctest` client、`scheduler.Runner` 的轮询状态机、`probe_runs` 表、质量的 cron 与模型清单。

### 4.2 包结构

新增一个包，与现有包并列：

```
internal/availability/
  prober.go        单次探针：构造请求、发送、分类结果
  prober_test.go
  scheduler.go     按各档 cron 派发、并发闸门、同轮全失败判定（§3.2.1）
  scheduler_test.go
  state.go         连败计数 → 对外五态的纯函数
  state_test.go
  cleanup.go       到期清理任务
  cleanup_test.go
```

现有包的改动点：

| 文件 | 改动 |
|------|------|
| `internal/config/config.go` | 新增 `Availability` 配置块与其校验 |
| `internal/config/override.go` | `Override` 新增可用性字段；`TierOverride` 新增可用性模型清单与 cron |
| `internal/settings/settings.go` | `Snapshot` 预解析可用性 cron；新增 `AvailSchedule`/`AvailNextRun` |
| `internal/store/migrations.go` | 新增 `availability_probes` 表与索引 |
| `internal/store/availability.go` | 新增：写入、查询、清理（新文件，与 `store.go` 平级） |
| `internal/httpapi/sanitize.go` | 新增 `SanitizeProbe`，可用性记录的唯一对外出口 |
| `internal/httpapi/availability.go` | 新增端点（新文件） |
| `internal/httpapi/server.go` | 注册新路由；新增 `public.enabled` 中间件（§7.3.1，**唯一触及质量侧的改动**） |
| `internal/httpapi/settings.go` | 配置视图扩可用性段 |
| `cmd/cctest-probe/main.go` | 装配可用性调度器与清理任务 |
| `web/src/App.tsx` | 新增 `/availability` 与 `/embed/availability` 路由 |
| `web/src/pages/Availability.tsx` | 新增页面 |
| `web/src/components/ProbeTooltip.tsx` | 新增详情气泡 |
| `web/src/pages/settings/AvailabilitySection.tsx` | 新增配置段子组件 |
| `web/src/shell/AppLayout.tsx` | 菜单加一项 |
| `probe.yaml` | 新增 `availability` 配置块 |

### 4.3 为什么 prober 不复用 Runner

`scheduler.Runner` 的全部复杂度（异步两段式、taskID 落库、重启恢复、退避重试、超时止损）都源于一个前提：**credit 在发起时就扣掉了，丢了 taskID 等于白花钱**。

直连探针没有这个前提。一次探针是一个同步 HTTP 往返，失败就是失败，重试的代价只是一次免费请求。强行套用 Runner 的状态机会引入 `pending`/`running` 中间态、重启恢复逻辑、僵尸清理——而这些在同步路径上全是死代码。

**明确决定：探针失败不重试。** 连败阈值（§2.4）已经承担了「抗偶发抖动」的职责，在探针层再加一层重试会让两处语义打架：到底是「探 3 次失败 2 次算一次失败」还是「失败 2 次算故障」？只保留后者。

---

## 5. 配置

### 5.1 probe.yaml 新增块

沿用既有的「yaml 管结构、env 管密钥」分工（质量设计文档 §2.3）。可用性块不含任何密钥——sk 复用档位已有的，这是本功能不新增任何 `${CCP_*}` 变量的原因。

```yaml
# 可用性检测。与上面的质量检测（schedule/tiers[].cron）完全独立：
# 模型清单、节奏、阈值各自一套，只共用档位的 sk。
#
# 为什么不复用 tiers[].cron：质量是小时级（每次 1 credit + 11 轮真实请求），
# 可用性是分钟级（免费、单次往返）。共用一个表达式必须二选一地委屈一方。
availability:
  enabled: true

  # 兜底节奏，只对没写自身 cron 的档位生效。
  cron: "*/5 * * * *"

  # 单次探针超时。必须显著短于探针周期，否则上一轮未结束下一轮已到点。
  probe_timeout: 30s

  # 判定阈值。连败才置故障的理由见设计文档 §2.4：
  # 上游偶发抖动在所难免，单次即判会让看板频闪，频闪几次人就不看了。
  #
  # recover 取 2 而非 1：手工探针计入状态机（§7.1.1），取 1 的话排障时
  # 手点一次碰巧成功就把 down 洗成绿灯。
  fail_threshold: 2    # 连续失败多少次置为故障
  recover_threshold: 2 # 连续成功多少次恢复正常

  # 明细保留天数。与 public.retention_days 不是一回事：
  # 后者只约束公开页回溯范围、不删数据；这个是真删。
  # 分钟级探针按每天约 4000 行增长，不删库会一直长。
  retention_days: 30

  # 并发闸门。独立于 schedule.concurrency：两类检测的并发特征不同
  # （质量是数分钟级的长任务，可用性是秒级短请求），共用一个闸门会让
  # 一轮质量深测把可用性探针全堵住。
  concurrency: 4

# 档位内新增可用性专属字段（与质量的 models/cron 并列）
tiers:
  - id: tier1
    name: 1 档
    sk: ${CCP_SK_TIER1}        # 质量与可用性共用这一个 sk
    cron: "0 3 * * *"          # 质量节奏
    models:                     # 质量模型清单
      - gpt-6.1-sol
      - gpt-6-astra
    # 可用性专属。留空（或不写）表示该档不做可用性检测。
    availability_models:
      - gpt-6.1-sol
      - gpt-6-astra
    availability_cron: "*/5 * * * *"
```

### 5.2 配置结构体

```go
// AvailabilityConfig 是可用性检测的全局参数。
type AvailabilityConfig struct {
    Enabled          bool          `yaml:"enabled"`
    Cron             string        `yaml:"cron"`
    ProbeTimeout     time.Duration `yaml:"probe_timeout"`
    FailThreshold    int           `yaml:"fail_threshold"`
    RecoverThreshold int           `yaml:"recover_threshold"`
    RetentionDays    int           `yaml:"retention_days"`
    Concurrency      int           `yaml:"concurrency"`
}

// Tier 新增两个字段（其余不动）
type Tier struct {
    // ... 现有字段 ...
    AvailabilityModels []string `yaml:"availability_models"`
    AvailabilityCron   string   `yaml:"availability_cron"`
}
```

两个取值方法，与现有 `EffectiveModels`/`EffectiveCron` 对称：

- `EffectiveAvailabilityModels()` —— 返回 `AvailabilityModels` 原样。**刻意不回落到 `models` 或 `default_models`**：回落意味着管理员清空可用性清单后，探针仍在按质量清单跑，而页面显示为空。空就是空，表示该档不做可用性检测。
- `EffectiveAvailabilityCron(global string)` —— 自身非空则用之，否则回落 `availability.cron`。与质量的 `EffectiveCron` 同构。

### 5.3 启动校验

全部在 `config.validate()` 里做完，任一不过即拒绝启动（沿用质量检测的 fail-fast 原则）：

1. `availability.enabled` 为 true 时，`availability.cron` 必须可解析
2. 各档位的 `availability_cron` 非空时必须可解析（空值合法，表示回落兜底）
3. `availability_models` 里的每个模型名必须能定出 provider（`ResolveProvider` 不报错）——留到运行时发现的代价是整档探针静默走错协议
4. `availability_models` 内不得有重复或空模型名
5. `fail_threshold >= 1`、`recover_threshold >= 1`
6. `probe_timeout > 0`
7. **`probe_timeout` 必须小于该档可用性 cron 的最小间隔**。违反时拒绝启动并点名档位——否则表现是探针永远在互相追尾，而日志里只看到大量超时

默认值（省略时取，避免零值导致的退化行为）：

| 字段 | 默认 | 取零值的后果 |
|------|------|-------------|
| `probe_timeout` | 30s | 请求立刻超时，全档常红 |
| `fail_threshold` | 2 | 0 会让状态机永远判故障 |
| `recover_threshold` | 2 | 0 会让状态永远无法恢复 |
| `retention_days` | 30 | 0 视为不清理（与 `public.retention_days` 的「0 = 不限」语义一致） |
| `concurrency` | 4 | 0 会让调度器永远拿不到令牌，静默不检测 |
| `cron` | 无默认 | `enabled` 为 true 时必填，见校验 1 |

### 5.4 运行时覆盖

`Override` 与 `TierOverride` 各扩字段，全部用指针（nil = 未覆盖）：

```go
type Override struct {
    // ... 现有字段 ...
    AvailEnabled          *bool   `json:"avail_enabled,omitempty"`
    AvailCron             *string `json:"avail_cron,omitempty"`
    AvailFailThreshold    *int    `json:"avail_fail_threshold,omitempty"`
    AvailRecoverThreshold *int    `json:"avail_recover_threshold,omitempty"`
    AvailRetentionDays    *int    `json:"avail_retention_days,omitempty"`
    AvailProbeTimeoutSec  *int    `json:"avail_probe_timeout_sec,omitempty"`
}

type TierOverride struct {
    // ... 现有字段 ...
    AvailabilityModels *[]string `json:"availability_models,omitempty"`
    AvailabilityCron   *string   `json:"availability_cron,omitempty"`
}
```

**`AvailabilityModels` 允许覆盖成空切片**，这是与质量 `Models` 的关键差异。质量清单清空会被拒绝（质量设计文档：「清空等于让该档静默停止检测」），因为那是该档的唯一检测手段；可用性清单清空是合法的明确意图——「这个档位不做可用性检测」。页面上要为此留一个显式的空态提示，否则运维看不出是没配还是配空了。

`avail_probe_timeout_sec` 用整数秒而非 duration 字符串：JSON 里没有 duration 类型，存字符串就要在覆盖层再做一次解析与校验，而页面上本来就是一个数字输入框。

**不开放覆盖**的项：`availability.concurrency`（与 `schedule.concurrency` 同理，固定容量 channel 热改要换实现）。

覆盖叠加后同样必经 §5.3 全部校验（`ApplyOverride` 末尾的 `out.validate()` 已覆盖此路径）。

---

## 6. 存储

### 6.1 表设计

```sql
-- availability_probes：一次探针一行。与 probe_runs 刻意分表。
--
-- 为什么不复用 probe_runs：两者的列几乎不重叠（可用性没有评分、归因、
-- tokenAudit、taskID），增长量级差两个数量级（分钟级 vs 小时级），
-- 保留策略相反（这张表要真删，probe_runs 永不删）。挤进一张表会让
-- 大半列常年为空，且清理任务必须小心避开质量记录。
CREATE TABLE IF NOT EXISTS availability_probes (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    tier_id       TEXT    NOT NULL,
    model         TEXT    NOT NULL,
    provider      TEXT    NOT NULL DEFAULT '',
    -- outcome 取 §3.2 四态之一：ok / http_error / bad_response / transport_error。
    -- 不加 CHECK 约束，理由同 probe_runs.verdict_key：新增一种失败分类时，
    -- 约束会让写入失败，等于丢掉一次真实观测。
    outcome       TEXT    NOT NULL,
    -- HTTP 状态码，0 表示没拿到响应（transport_error）。
    http_status   INTEGER NOT NULL DEFAULT 0,
    -- 整个往返耗时，失败时记到失败那一刻。
    latency_ms    INTEGER NOT NULL DEFAULT 0,
    -- 错因原文（已抹凭据，见 §7.2）。成功时为空串。
    error_message TEXT    NOT NULL DEFAULT '',
    -- 手工触发标记。定时探针与手工探针都入库，且都计入状态机与可用率
    -- （见 §7.1.1）。标记仍要留：排障时连点十次会让该时段的样本密度
    -- 远高于平时，看历史时需要知道哪些是人为制造的。
    manual        INTEGER NOT NULL DEFAULT 0,
    -- 该轮的整体判定。空串 = 正常轮；'probe_side' = 同轮全部 transport_error，
    -- 判为探针侧异常（§3.2.1）。标在行上而非另建一张"轮"表：
    -- 状态机与可用率查询都是按组合取序列，轮信息必须跟着行走，
    -- 否则每次都要再 join 一次。
    round_verdict TEXT    NOT NULL DEFAULT '',
    probed_at     INTEGER NOT NULL
);

-- 看板要"每个组合的最新一条"与"每个组合的近期序列"，都走这个复合索引。
CREATE INDEX IF NOT EXISTS idx_avail_combo ON availability_probes(tier_id, model, probed_at DESC);
-- 清理任务按时间批删。
CREATE INDEX IF NOT EXISTS idx_avail_probed ON availability_probes(probed_at);
```

迁移追加到 `store.Migrations()` 返回的切片末尾即可——现有 `applyMigrations` 已处理幂等（`CREATE TABLE IF NOT EXISTS` + 忽略 duplicate column）。

### 6.2 查询

新建 `internal/store/availability.go`：

| 方法 | 用途 | 说明 |
|------|------|------|
| `CreateProbe(ctx, *Probe) error` | 写入一条探针 | 不需要回填 ID（无后续状态更新） |
| `RecentProbes(ctx, tierID, model string, limit int) ([]Probe, error)` | 取某组合近期序列 | 倒序。状态机与气泡都用它 |
| `LatestProbePerCombo(ctx) ([]Probe, error)` | 每组合最新一条 | 看板骨架用，结构同 `LatestPerCombo` |
| `ProbeStats(ctx, tierID, model string, since int64) (ProbeStats, error)` | 窗口聚合 | 返回总数、成功数、P50/P95 延迟 |
| `DeleteProbesBefore(ctx, before int64) (int64, error)` | 清理 | 返回删除行数供日志 |

`ProbeStats` 在 SQL 层用 `COUNT`/`AVG` 聚合而非把行拉到 Go 侧算——窗口可能是 24h（约 290 行/组合）到 30d（约 8600 行/组合），全拉回来只为算一个百分比是浪费。

> P95 在 SQLite 没有原生百分位函数。实施时取 `ORDER BY latency_ms LIMIT 1 OFFSET (n*95/100)` 的子查询，或退化成只给 P50（`AVG` + `MAX` 也可接受）。**这是实施者可自行决定的细节**，前提是页面上标清楚给的是哪个统计量，不要写着 P95 实际给平均值。

### 6.3 清理任务

独立的 goroutine，每小时跑一次（不必更勤——保留期是天级）：

```
cleanup.Run(ctx):
  每小时:
    days := snapshot.Cfg.Availability.RetentionDays
    if days <= 0: continue        // 0 = 不清理
    cutoff := now - days*86400
    n := store.DeleteProbesBefore(ctx, cutoff)
    if n > 0: log.Info("清理过期探针记录", "deleted", n)
```

**只删 `availability_probes`，绝不碰 `probe_runs`。** 质量记录是付费得来的，且其历史是分数断层的唯一解释依据（质量设计文档明确「数据本身不删」）。清理任务里写错一个表名的代价是不可逆的。

启动时立刻跑一次，不等第一个小时——否则重启频繁的环境里清理永远不发生。

---

## 7. 状态机与对外视图

### 7.1 三态判定（纯函数）

`availability.state` 包含一个纯函数，输入近期探针序列（倒序，最新在前），输出当前对外状态。做成纯函数而非带状态的对象，是为了它能被直接表驱动测试，且重启后不需要恢复任何内存状态——状态始终从库里的序列算出来。

```
ComputeState(probes []Probe, failThreshold, recoverThreshold int) State

State ∈ { unknown, normal, watching, down, probe_side }
```

判定规则，**按顺序**短路求值：

| 序 | 状态 | 条件 | 页面语义 |
|----|------|------|---------|
| 1 | `unknown` | 剔除 `probe_side` 轮后序列为空 | 「从未探测」。不是故障，不标红 |
| 2 | `probe_side` | 最新一条属 `probe_side` 轮 | 「探针侧异常」。我们的监控失效，与目标站无关 |
| 3 | `down` | 最新一条失败，且连续失败数 >= `failThreshold` | 故障 |
| 4 | `normal` | 最新一条成功，且连续成功数 >= `recoverThreshold` | 正常 |
| 5 | `watching` | 其余情况 | 「观察中」 |

计数时**跳过** `round_verdict = 'probe_side'` 的条目（§3.2.1）：不是算成功、也不是算失败，是当它不存在。算成功会把真实的 `down` 洗回绿灯；算失败就等于没有抑制。

但「最新一条是 `probe_side`」要单独显示（规则 2）——此时我们对目标站的实际状态**无知**，既不该报故障，也不该报正常。显示上一次有效状态并标注会更友好，但那是前端可选的呈现，状态机本身给 `probe_side`。

两条必须在页面上严格区分的边界：

- **`unknown` ≠ `down`**。前者是我们没数据，后者是目标站真的不通。服务刚部署、某档刚加模型、清理任务刚把老数据删光，都会产生 `unknown`，标红就是凭空抹黑自己。
- **`probe_side` ≠ `down`**。前者是我们的网络挂了，后者是目标站挂了。混为一谈即违反 §1.3 反目标第二条。

### 7.1.1 手工探针计入状态机（用户已定）

`ComputeState` 的输入序列**包含**手工探针，`ProbeStats` 的可用率分母与之口径一致。

理由：不计入的话，手工触发只会让气泡里的序列变化而状态不变，§10 验收第 4 条「页面状态与气泡内的近期序列同步更新」就无法判定；而「点了探针但状态没反应」对使用者是个难以解释的行为。

**代价与对策**：排障时手点一次碰巧成功，会把 `down` 推向恢复。故 `recover_threshold` 的默认值定为 **2**（而非 1）——手工一次成功只能把状态推到 `watching`，要真恢复得有第二次成功。这个默认值与 `fail_threshold` 的 2 对称，含义是「一次成功不足以证明恢复」。

### 7.2 脱敏出口

新增 `SanitizeProbe`，与现有 `SanitizeRun` 同为**唯一**允许产出对外可用性记录的函数。所有返回探针数据的 handler 必须经此出口（现有包注释已立此规矩，可用性照办）。

```go
type ProbeView struct {
    TierID    string `json:"tier_id"`
    Model     string `json:"model"`
    Outcome   string `json:"outcome"`     // 公开面归并，见下
    LatencyMs int    `json:"latency_ms"`
    ProbedAt  int64  `json:"probed_at"`

    // 仅管理员可见。指针 + omitempty：未登录时键整个消失，
    // 前端拿不到键就不可能误渲染。
    HTTPStatus   *int    `json:"http_status,omitempty"`
    ErrorMessage *string `json:"error_message,omitempty"`
    Provider     string  `json:"provider,omitempty"`
    Manual       *bool   `json:"manual,omitempty"`
    RoundVerdict string  `json:"round_verdict,omitempty"`
}
```

**公开面的 outcome 归并**：未登录只看到三类，细分仅管理员可见。

| 内部 | 公开面 |
|------|-------|
| `ok` | `ok` |
| `http_error` / `bad_response` / `transport_error`（正常轮） | `failed` |
| 任意 outcome 且 `round_verdict = 'probe_side'` | `no_data` |

前两类合并的理由：细分类型本身就在泄漏架构信息——`bad_response` 告诉外人我们前面有个会改写响应的中间层，`transport_error` 暴露网络拓扑特征。

第三类必须单列而不能并进 `failed`：探针侧异常期间我们对目标站**无知**，报 `failed` 就是在公开页上凭空指控自己的服务挂了。这与质量检测把 `platform_error` 归成 `no_data`（而非 `abnormal`）是同一条产品底线。`round_verdict` 本身不下发给未登录用户——它是内部判据，`no_data` 已经把结论说完了。

**错因原文即便对管理员也要抹凭据**：复用现有 `redactCredentials`（`sanitize.go:132`）。目标站的错误响应里会带上我们的 sk，没有理由把它渲染到页面上。这条在直连探针下比质量检测更要紧——质量检测的错因是 cctest 转述的，直连探针的错因是目标站原文，带凭据的概率更高。

### 7.3 端点

| 方法 | 路径 | 鉴权 | 说明 |
|------|------|------|------|
| `GET` | `/api/availability` | 无（内容脱敏） | 看板主数据：档位骨架 + 每组合当前状态 + 可用率 + 延迟趋势点 |
| `GET` | `/api/availability/probes` | 无（内容脱敏） | 某组合的近期探针序列，供气泡展示 |
| `POST` | `/api/availability/probe` | 管理员 | 手工探一次单个组合 |
| `POST` | `/api/availability/probe-all` | 管理员 | 探全部组合 |

### 7.3.1 让 `public.enabled` 真正生效（用户已定，含质量侧）

现状：`public.enabled` 在代码里是个**死开关**。它出现在 `settingsView`（`internal/httpapi/settings.go:101`）与可覆盖字段里（`internal/config/override.go:120`），配置页上能改，但**没有任何端点检查它**——grep `internal/httpapi/` 零引用。关掉它什么都不会发生。

用户明确要求补上，且**两边都补**：质量侧与可用性侧的公开端点都受它约束。

**这是本期唯一一处对质量侧既有行为的改动**，故从 §13 不改动清单中明确豁免。改动它的理由：新增两个免鉴权端点加一个公开嵌入页之后，若这个开关仍然不生效，使用者的心智（「关掉就不对外了」）与实际行为就彻底错位，而这种错位在安全相关的开关上是不可接受的。只补可用性侧会更糟——同一个开关在两个页面上行为不一致。

实施方式：在 `NewServer` 里为免鉴权端点套一层中间件，`public.enabled = false` 且请求者非管理员时返回 404（不是 403——403 等于确认了这里有东西）。

受约束的端点：

| 端点 | 侧 |
|------|-----|
| `GET /api/config` | 质量（既有） |
| `GET /api/overview` | 质量（既有） |
| `GET /api/detail` | 质量（既有） |
| `GET /api/runs` | 质量（既有） |
| `GET /api/availability` | 可用性（新增） |
| `GET /api/availability/probes` | 可用性（新增） |

**不受约束**（必须保持可达，否则是运维事故）：

- `GET /api/healthz` —— k8s 探针不带 cookie，被 404 会导致 Pod 被反复重启
- `POST /api/login`、`POST /api/logout`、`GET /api/session` —— 关掉公开页之后管理员还得能登进来
- 全部 `RequireAdmin` 端点 —— 管理员视图与这个开关无关

前端：`public.enabled = false` 时，未登录访问 `/`、`/availability`、`/embed`、`/embed/availability` 会拿到 404 响应。页面要显示一个明确的「公开页已关闭」态，而不是裸露的加载失败或白屏。管理员登录后一切照常。

**回归风险提示**：这条改动会让现有嵌入方在 `public.enabled` 被误关时立刻白屏。实施时在配置页的这个开关旁加一句明确警示（「关闭后所有嵌入页对客户不可见」），并在 §10 验收里单测这条。

`/api/availability` 的响应形状（沿用质量 `/api/overview` 的「以配置为骨架」原则——从未探测过的组合也要出现，否则看不出是没探还是没配）：

```jsonc
{
  "enabled": true,
  "tiers": [{
    "id": "tier1",
    "name": "1 档",
    "models": [{
      "model": "gpt-6.1-sol",
      "state": "normal",              // §7.1 五态
      "latest": { /* ProbeView */ },
      "uptime_24h": 99.7,             // 百分比。null = 窗口内无有效样本
                                      // （全空，或全被 probe_side 剔除）
      "latency_p50": 820,
      "consecutive_failures": 0,       // 当前连败数，气泡要显示
      "next_probe": 1792430000         // 下次探针 Unix 秒，0 = 永不触发
    }]
  }]
}
```

`next_probe` 是必须给的：节奏一旦可在页面上改，就存在「被改成永不触发」或「被关掉」的可能，而公开页挂着一个停止更新的绿灯是最坏的失效模式（质量设计文档对 `NextRun` 有同样论述）。

手工触发沿用质量检测的两条约束：**只允许配置里声明过的组合**（否则这个端点等于一个用我们的 sk 对任意模型发请求的公开服务），以及**短窗去重**（防连点）。去重窗口可比质量的 1 分钟短——探针免费，但仍要有，否则连点能绕过并发闸门。

`probe-all` 不需要质量检测那套「单飞闸门」（`ErrBatchRunning`）：探针免费且秒级，重入一次的代价远低于一轮 8 次付费深测。实施时按并发闸门限流即可。

---

## 8. 前端

### 8.1 路由

```
/                        质量总览（不动）
/detail/:tier/:model     质量详情（不动，管理员）
/history                 检测历史（不动，管理员）
/settings                配置页（扩可用性段，管理员）
/availability            ← 新增：可用性看板（双角色）

/embed                   质量总览嵌入页（不动）
/embed/availability      ← 新增：可用性嵌入页
```

**实施陷阱（必读）**：现有 `/embed` 路由下有一条 `<Route path="*" element={<Navigate to="/embed" replace />} />`（`web/src/App.tsx:44`），它会吞掉 `/embed` 下所有未声明的子路径。新增的 `/embed/availability` 必须声明在这条通配之前，否则嵌入方访问时会被静默跳回质量总览——而这个 bug 在开发时很容易被当成「路由没生效」而去改别的地方。

两个嵌入页各自套 `EmbedLayout`（无顶栏无菜单），各自包一层 `SessionProvider embedded`（强制按普通用户渲染，运维自己打开 iframe 时看到的与客户一致）。**两个嵌入页之间不互相链接**——嵌入页刻意没有导航，宿主页决定嵌哪个。

`/availability` 不加 `RequireAdmin`（双角色页面，见 §2.7）。

### 8.2 看板页面

结构照现有 `pages/Overview.tsx`：按档位分区，每档一个卡片网格。

卡片信息层级自上而下：

```
模型名                           [手工探针按钮 · 仅管理员]
大号状态文本（正常/观察中/故障/从未探测）
可用率 24h · 延迟 P50
上次探测时间 · 下次探测时间
延迟趋势线（Sparkline）
```

状态色沿用现有 `mcard` 的四态类名约定（`good`/`warn`/`bad`/`void`），映射：

| 状态 | 卡片类 | 卡面文案 | 理由 |
|------|-------|---------|------|
| `normal` | `good` | 正常 | — |
| `watching` | `warn` | 观察中 | 已经在失败但未达阈值，值得注意但不是定论 |
| `down` | `bad` | 故障 | — |
| `unknown` | `void` | 从未探测 | **不能用 `bad`**。见 §7.1 两条边界 |
| `probe_side` | `void` | 探针侧异常 | **不能用 `bad`**。我们的监控失效，不是目标站的问题 |

`unknown` 与 `probe_side` 共用 `void` 色（都是「没有有效数据」），但**文案必须不同**：一个是没探过，一个是探了但探针自己有问题，对运维的下一步动作指向完全不同。

延迟趋势复用现有 `components/Sparkline.tsx`。若其实现耦合了 `RunView` 的字段（`total_score`），则为可用性加一个数值数组入参的变体，或新建一个小组件——**不要**为了复用而把探针数据硬塞成 `RunView` 形状。

### 8.3 详情气泡

新增 `components/ProbeTooltip.tsx`，结构与职责照 `ScoreTooltip.tsx`：用 `Popover` 而非 `Tooltip`（要装下多行明细，且鼠标要能移进去读），**气泡内不提供跳转**——详情在这里一次看全，不另开详情页（用户明确要求）。

气泡内容：

- 头部：当前状态 + 可用率 + 当前连败数
- 近期探针列表（最近 10-20 条）：时间、成功/失败、延迟
- 失败条目展开错因：HTTP 状态码 + 错因原文（**仅管理员**，未登录时这两项的键根本不下发）
- 底部：下次探测时间

未登录看到的气泡是「状态 + 可用率 + 近期探针的成功/失败与延迟」，看不到状态码与错因。这与质量气泡的角色差异处理一致（那里是交付渠道与错因管理员专属，维度明细两种角色都给）。

### 8.4 配置段

`web/src/pages/settings/AvailabilitySection.tsx`，作为 `Settings.tsx` 的子组件引入（§2.9：拆文件但不拆路由、不拆保存动作）。

段内可改项：

- 总开关 `enabled`
- 兜底 cron、探针超时
- 连败阈值、恢复阈值
- 明细保留天数
- 每档位：可用性模型清单（可清空）、可用性 cron（空 = 回落兜底）

沿用质量配置段的两条既有约定：

1. **每项并排显示 yaml 初值与当前生效值**。这类「文件给初值、库为准」设计的经典翻车点是：运维改了 yaml、重启、没反应、查不出原因。故后端的 `settingsView` 要为可用性各项补 `*_yaml` 兄弟字段。
2. **`override_error` 显眼提示**。库里的覆盖失效时（通常是 yaml 改动后覆盖变得不合法），当前跑的是 yaml 初值，页面必须说清楚，否则运维以为自己的设置还在生效。

保存仍是整页一次 `POST /api/settings`，带完整 override（质量段 + 可用性段）。**不要为可用性段单开一个保存按钮**——同一份 revision 两个入口会互相覆盖。

空清单的空态文案要明确区分「该档未配置可用性检测」与「加载中/出错」，否则运维看不出是配空了还是没拉到数据。

---

## 9. 测试

遵循项目 `AGENTS.md` 的后端测试质量约定：确定性表驱动测试，`require` 用于 setup 与致命断言、`assert` 用于值检查，不做随机 fuzz / 大循环 / sleep 比时。

必须覆盖的契约（这些是真实回归风险，不是凑覆盖率）：

**状态机 `ComputeState`** —— 本功能的语义核心，表驱动全覆盖：

- 空序列 → `unknown`（而非 `down`，这是反目标第二条的直接防线）
- 单次失败 + `failThreshold=2` → `watching`，不是 `down`
- 连续 2 次失败 + `failThreshold=2` → `down`
- `down` 后 1 次成功 + `recoverThreshold=2` → `watching`，**不是** `normal`
- `down` 后 2 次成功 + `recoverThreshold=2` → `normal`
- 失败-成功-失败交替序列不应判 `down`（阈值按**连续**计数，不是累计）
- 序列全是 `probe_side` → `unknown`（剔除后为空，不是 `down`）
- 最新一条是 `probe_side` → `probe_side`，无论它前面是什么
- `probe_side` 夹在两次失败中间 + `failThreshold=2` → `down`（被跳过，不打断连败计数）
- `probe_side` 夹在失败与成功之间 → 按跳过后的序列算，不因它而改判
- 手工探针计入计数（§7.1.1）：两条手工成功 + `recoverThreshold=2` 能让 `down` 转 `normal`

**同轮全失败的判定**（`Scheduler` 层，与状态机分开测）：

- 一轮 4 个组合全 `transport_error` → 全部标 `probe_side`
- 一轮 4 个组合中 3 个 `transport_error`、1 个 `ok` → 全部标正常轮（不抑制）
- 一轮 4 个组合中 3 个 `transport_error`、1 个 `http_error` → 全部标正常轮（`http_error` 证明网络是通的）
- **一轮只有 1 个组合且为 `transport_error` → 标正常轮**（§3.2.1 的单组合边界，这条必须有，否则单组合配置下永不标红）

**探针结果分类 `Probe`** —— 用 `httptest` 桩服务器，覆盖 §3.2 四态：

- 2xx + 合法 claude 响应体 → `ok`
- 2xx + 合法 codex 响应体 → `ok`
- 2xx + 空 content → `bad_response`
- 2xx + 非 JSON（HTML 错误页）→ `bad_response`
- 401 / 404 / 429 / 500 → `http_error`，且 `http_status` 落对
- 连接被拒 / 超时 → `transport_error`，`http_status` 为 0
- **按 provider 构造的请求形状正确**：claude 走 `/v1/messages` 带 `x-api-key`，codex 走 `/v1/chat/completions` 带 `Authorization: Bearer`。桩服务器断言收到的路径与头
- 错因原文里的 sk 被抹成 `[已脱敏]`

**配置校验** —— 覆盖 §5.3 全部七条，每条一个用例，断言错误信息点名了具体档位或字段（错误信息的定位能力是它的全部价值，泛化的 "invalid config" 等于没有）

**覆盖叠加** —— 重点是与质量的差异点：

- 可用性模型清单覆盖成空切片**被接受**（与质量 `Models` 清空被拒绝相反）
- 可用性 cron 覆盖成空串 → 回落兜底节奏
- 覆盖引用不存在的档位 → 拒绝（沿用现有孤儿覆盖规则）
- 覆盖后配置不合法 → 拒绝且现用配置不受影响

**脱敏出口 `SanitizeProbe`**：

- `isAdmin=false` 时 `http_status`/`error_message`/`provider`/`manual`/`round_verdict` 键**完全消失**（断言 JSON 序列化结果里没有这些键，不是断言值为零）
- `isAdmin=false` 时 outcome 按 §7.2 的表归并成 `ok`/`failed`/`no_data` 三类
- `probe_side` 轮的记录对未登录归成 `no_data` 而**非** `failed`（这是产品底线，不是细节）
- `isAdmin=true` 时错因仍抹凭据

**`public.enabled` 开关**（§7.3.1，含质量侧回归）：

- `public.enabled=false` + 未登录 → 六个受约束端点全部 404
- `public.enabled=false` + 管理员 → 全部正常返回
- `public.enabled=false` + 未登录 → `/api/healthz` 仍 200（**这条必须有**：被 404 会导致 Pod 反复重启）
- `public.enabled=false` + 未登录 → `/api/login` 仍可用（否则管理员锁在门外）
- `public.enabled=true` → 行为与改动前完全一致（质量侧回归）

**清理任务**：

- 只删过期的 `availability_probes` 行
- **`probe_runs` 一行不少**（这条必须有：清理任务写错表名的代价不可逆）
- `retention_days <= 0` 时不删任何东西

**端点**：手工触发未配置的组合 → 400；去重窗口内重复触发 → 409；`enabled=false` 时看板端点仍返回骨架而非 500。

前端按 `web/default/AGENTS.md` 的既有约定；本模块前端当前无测试框架，以 `bun run build` 通过 + 本地人工验收为准（实施时如实说明验证方式，不要声称跑了不存在的测试）。

---

## 10. 验收

实施完成的判定标准：

1. `go build ./...` 与 `go test ./...` 全绿（在 `cctest-probe/` 下）
2. `bun run build` 通过（在 `cctest-probe/web/` 下）
3. 本地起服务，`/availability` 能看到全部档位的可用性模型，状态正确渲染四态
4. 手工触发一次探针，页面状态与气泡内的近期序列同步更新
5. `/embed/availability` 打开后无顶栏无菜单，且按未登录角色渲染（无错因、无状态码、无手工触发按钮）
6. 改一次可用性配置（如某档 cron），保存后 `/settings` 上 yaml 初值与当前值并排显示差异，`next_probe` 随之改变
7. 把某档可用性模型清单清空并保存，该档在看板上显示明确空态而非消失或报错
8. 配置一个必然失败的模型名（如指向不存在的模型），观察状态从 `normal` → `watching` → `down` 的迁移，连败数正确递增
9. 把 `target_url` 临时改成一个不可达地址（或断开容器网络），确认整轮被判为 `probe_side`：卡片显示「探针侧异常」而**不是**故障色，连败数不增长，可用率不被拉低
10. 关掉 `public.enabled`，确认未登录访问 `/` 与 `/availability` 显示明确的「公开页已关闭」态，而管理员登录后一切正常；同时确认 `/api/healthz` 仍返回 200
11. 在 `down` 状态下手工触发一次成功探针，确认状态变为 `watching` 而非直接 `normal`（`recover_threshold=2` 的行为）

---

## 11. 留给实施者的决定

以下是有意不在设计阶段锁死的，实施者按项目既有风格自行决定并在代码注释里说明理由：

- 探针请求体的具体 prompt 文本与 `max_tokens` 取值（只要求「最小」）
- `ProbeStats` 里百分位的具体算法（§6.2 已说明可退化，前提是页面标清楚统计量）
- 可用率的默认窗口（24h 是建议值，若页面上给窗口切换则另说）
- 气泡里近期探针列表的条数（10-20 之间）
- 配置段在 `/settings` 上是两个标签页还是上下两段
- 去重窗口的具体时长（质量是 1 分钟，探针可更短）
- 清理任务的具体间隔（1 小时是建议值）

---

## 12. 残留未知

| 未知 | 影响 | 建议处置 |
|------|------|---------|
| 新版 GPT 模型的请求体形状（`max_tokens` vs `max_completion_tokens`、`temperature` 是否被拒） | 猜错会导致 codex 档位全常红，且原因是我们的请求不合法而非目标站故障 | **实施第一步**就用配置里的真实模型名各打一次请求确认，再写死。见 §3.1 |
| 流式通道独有的故障（流开了不出字、中途断流） | 非流式探针测不到。这类故障在上游网关里并不罕见 | 已知盲区，本期接受。若后续发现漏报，加一个流式探针维度而非改现有的 |
| 目标站是否对高频小请求做限流 | 分钟级探针可能自己触发 429，表现为周期性假故障 | 实施后观察一周。若出现，**调低频率**（§2.4.1 已定：不加白名单、不改主站） |
| 探针对档位令牌额度的慢性消耗速度 | 额度耗尽会让该档全部模型同时 401，表现为真故障但成因是我们自己 | 用户已接受此风险（§2.4.1）。运维侧留意档位令牌余额；若成为问题，降频 |
| `availability_probes` 在 30 天 12 万行规模下的查询表现 | 若 `ProbeStats` 变慢会拖慢看板首屏 | 索引已按查询形状设计（§6.1）。若实测慢，再议聚合表——不要预先优化 |

---

## 13. 不改动清单

以下既有行为**一律不动**，改动它们不属于本期范围：

- 质量检测的任何逻辑：`internal/cctest`、`scheduler.Runner` 的轮询状态机、`probe_runs` 表及其数据
- `/embed` 的现有行为与地址（嵌入方已在使用）
- `target_url`、`cctest.api_key`、各档 `sk` 的来源与不可覆盖性
- `schedule.concurrency` 与质量检测的节奏
- 质量 `Models` 清空被拒绝的规则
- `probe_runs` 永不删除的规则
- 主站 new-api 的任何代码（§1.2：零耦合是刻意的）

**唯一豁免**：§7.3.1 让 `public.enabled` 对质量侧的四个公开端点生效。这是用户明确要求的，理由是同一个开关在两个页面上行为不一致比两边都不生效更糟。除此之外不得改动质量侧。
