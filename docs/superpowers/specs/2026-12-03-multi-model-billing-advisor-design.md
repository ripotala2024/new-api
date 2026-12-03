# New API 多模型用量与计费扩展 — Advisor 首期设计

- 日期：2026-12-03
- 状态：D1–D6 已由需求方确认；待实施。本 PR 仅提交设计，不授权实施、合并或生产变更。
- 仓库：ripotala2024/new-api
- 源码核查基线：`536e4a615bbadcc23035f46c43b306b4a81fd45a`（提交设计时 main）
- 关联服务：New API、analytics-site；CCH、Magpie、ops-site 为跨服务契约的后续消费者。
- 缺陷等级建议：P0 资金计费一致性；真实受影响金额尚待审计。

## 1. 背景、目标与非目标

需求方实际测试 Claude Code Advisor 可运行，但 New API 日志未体现 Advisor 模型费用，上游账单与本站扣款不一致。生产存在 New API → CCH → 上游的线路，未来还可能接入 Magpie。Claude 原生 Advisor 是同一 Messages 请求内的服务端子推理；顶层 usage 不等于该请求所有计费用量。仅成功透传工具或收到 HTTP 200 不代表计费正确。

首期保证 Advisor 的独立模型用量、客户售价及额度结算可对账，同时保持主业务数据库与既有请求统计口径。后续可以扩展其他独立推理类型，但不能把其语义未经核实地套用 Advisor 规则。

### 已确认决策（2026-12-03）

| ID | 决策 | 已确认约束 |
|---|---|---|
| D1 | 日志结构 | 一条主日志 + JSON 多模型明细；不为 Advisor 额外插入消费日志 |
| D2 | 按次计费的主模型 | Advisor 额外独立收费，不包含在主模型固定价格中 |
| D3 | 渠道开放策略 | 验证完整用量回传后按渠道开放；未验证渠道不开放 |
| D4 | 首期功能 | 优先 Advisor；预留 Compaction 和 Fallback，不在首期擅自实现其收费 |
| D5 | 历史漏费 | 不自动补扣，后续可独立审计；审计不等于授权追缴 |
| D6 | 上游复用 | 吸收 QuantumNous/new-api #7936、#8488 并完善，不原样合并 |

### 目标

- 原生 Anthropic Messages 流式/非流式：同一请求主模型与每次 Advisor 的用量、定价、权限、最终结算均可追溯；普通请求行为不变。
- 保留既有用户、令牌、部门、订阅、渠道统计与扣费入口；客户一次请求只发生一次初始最终结算。后续经核实的差额冲正是单独的、幂等且可审计的动作。
- New API 自身消费日志、分析站明细、账单和归集结果一致；PG 不增加用量子表或按调用次数增加主日志写入。
- 给 CCH/Magpie 留下可验证的跨网关用量契约；客户收入与供应商采购成本分别核算。

### 非目标

- 不修改 Claude Code 客户端；不在 New API 中自行模拟 Advisor 或调度独立顾问请求。
- 不在首期为 CCH 或 Magpie 写专用计费分支，不承诺第三方中转能回传真实明细；不修改这些仓库。
- 不把 Magpie 跨厂商模拟 Advisor、其他服务端工具、Compaction、Fallback 或失败重试采购成本自动归入首期客户计费。
- 不新增主数据库 schema、JSON 索引或线上 PG 聚合；兼容项目 SQLite/MySQL/PostgreSQL。
- 不自动修改既往账单、不自动追缴历史漏费；不改变既有对外个人排行接口的入参/出参/名称。
- 不在本设计 PR 提交任何业务代码、测试代码、配置或迁移。

## 2. 已核实的源码基线与上游参考

| 位置 | 当前状态与设计影响 |
|---|---|
| `dto/claude.go`（ClaudeUsage） | 已有输入、输出、缓存读写及 TTL、server_tool_use；未建模 iterations |
| `relay/channel/claude/relay-claude.go` | FormatClaudeResponseInfo 合并 message_start / message_delta 用量；HandleClaudeResponseData 读取非流式 usage；原生响应通常以原始 JSON/SSE 转发，但存在 usage 补丁、模型名遮罩及跨协议转换路径 |
| `relay/claude_handler.go` | 模型映射、转换、字段过滤和 ParamOverride 后发请求；原始请求体透传走不同分支，不能只校验转换前的 DTO |
| `relay/helper/model_mapped.go`、`middleware/distributor.go` | 现有映射与 token 权限主要面向顶层模型；Advisor 嵌套模型需复用等价规则 |
| `controller/relay.go` | ModelPriceHelper 与预扣在重试循环前；FreeModel/关闭估算渠道可能跳过预扣；重试时重建尝试级渠道上下文 |
| `relay/helper/price.go`、`types/price_data.go` | 已有普通倍率、按次、动态价格、tiered_expr、OtherRatios 及预扣额度 |
| `service/text_quota.go`、`service/billing.go` | 已有主模型费用、工具附加费、阶梯合成、SettleBilling、用户/渠道/部门统计与消费日志；零主模型 Token 分支可能清零额度，必须避免附加用量被吞掉 |
| `service/log_info_generate.go`、`model/log.go` | other / admin_info、原始价格快照、结算状态、request_id/upstream_request_id、主日志已存在 |
| `model/log_usage_lookup.go`、`service/upstream_usage_backfill.go` | 已有按上游 Request ID 回查、回查补齐及多级异常用量恢复，但 DTO 与判定目前主要为单模型 |
| `service/usage_reconciliation.go` | 已有人工对账、重算、差额调整及对结算失败的保护；必须避免旧的单模型重算覆盖新增费用 |
| `analytics-site/internal/mirror/` | 旁路镜像、快照、排行、账单；需适配版本化明细，不向 PG 增加在线分析负担 |

参考（截至本设计日期）：

- [Anthropic Advisor API](https://platform.claude.com/docs/en/agents-and-tools/tool-use/advisor-tool)：核对原生工具、用量与计费协议。
- [New API #7936](https://github.com/QuantumNous/new-api/pull/7936)：未合并，核心方案为 iterations 收集、Advisor 准入、独立计费与 other 明细；应补齐缺价、模型映射、固定价主模型、预扣、表达式失败、异常和对账等边界。特别是 [审查意见](https://github.com/QuantumNous/new-api/pull/7936#discussion_r4334335225) 指出不能为每次表达式失败重复使用整次请求预估额度。
- [New API #8488](https://github.com/QuantumNous/new-api/pull/8488)、[#8521](https://github.com/QuantumNous/new-api/issues/8521)：未合并的嵌套 tools[].model 映射方案与问题说明。
- [New API #7162](https://github.com/QuantumNous/new-api/pull/7162)：fallback 计费相邻参考，首期不吸收其业务行为。
- [CCH #1513](https://github.com/ding113/claude-code-hub/pull/1513)：未合并，包含 hosted usage 计费；后续需解决竞速失败尝试、长上下文分档、会话/Redis/账本一致性，不属于本 PR。
- [Magpie #6977](https://github.com/yetone/magpie/issues/6977)、[81c666e](https://github.com/yetone/magpie/commit/81c666e1c23ec2ca550bd404a0d7891a862569c6)：已发现源码实现原生 Advisor 独立用量行，但未确认 Docker 发布版本及真实上游测试；[db9a5ec](https://github.com/yetone/magpie/commit/db9a5ec7c42da4aa14730616c6b0146f1582a3ac) 是模拟 Advisor，不能等同于原生回传。
- 仓库 `pkg/billingexpr/expr.md`：表达式、版本、变量归一化、上下文 len、额度换算的既有契约，必须遵守。

上游 PR 的路径（如 relaykit/dto/claude.go）及当前私仓结构存在差异；按本仓契约移植，而不是直接 cherry-pick。上述为只读核查及先前调查结果，未运行真实网关或复现生产扣款。

## 3. 架构与结算边界

```mermaid
flowchart TD
    A[客户端 Messages 请求] --> B[请求级 Advisor 意图 权限 价格规则与预扣预算]
    B --> C[尝试级渠道能力 映射 最终出站请求校验]
    C --> D{已验证线路}
    D --> E[Anthropic]
    D --> F[CCH 原生转发]
    D --> G[Magpie 原生转发]
    E --> H[原始 usage 与 iterations 解析]
    F --> H
    G --> H
    H --> I{用量完整且可定价}
    I -->|否| J[有限回查 保留证据 待对账]
    I -->|是| K[主模型与附加模型逐项计算]
    J --> K
    K --> L[汇总额度 单次初始结算]
    L --> M[一条消费日志与版本化明细]
    M --> N[分析站请求事实与模型用量事实]
```

请求事实与用量事实是不同粒度。一次客户请求的成功消费主日志可包含一项执行模型汇总与多项 Advisor 用量；原有失败、重试、归档日志不受“一条消费主日志”规则删除或替换。不要按 request_id 去重所有日志行，也不要改变已有的跨站 (site, source_id) 幂等规则。

销售端收费以已授权的客户计费模型、请求时冻结的定价规则以及可信上游用量为依据；采购端以供应商实际模型、Key、折扣和真实消耗为依据。两者金额不一定相等，不允许将上游自报售价直接用作客户扣款。

## 4. 请求准入、路由与模型映射

### 4.1 请求级计划（预扣前）

- 从 Anthropic Messages 原始请求识别 Advisor 工具类型及 model；首期只允许已核实协议版本（例如 advisor_20260301），未知 advisor_* 不静默放行。
- 主模型与顾问模型均执行现有 token 模型权限、规范化名称、分组可售模型及相关订阅/额度准入规则。复用现有匹配口径；不能只检查是否在价格表中。
- 要求显式有效的 Advisor 价格规则，不能因为系统允许主模型缺价、默认倍率或免费模型而放过缺失定价。显式免费与缺价是不同状态。
- 冻结每个客户计费模型的规则版本、适用动态分档/表达式及请求级价格输入，预估 Advisor 调用预算；请求级计划不随重试任意被替换。
- 无法验证调用预算、模型权限、价格或安全预扣能力的组合默认拒绝；不要等上游已产生费用后才发现没有价格。

### 4.2 尝试级渠道验证（每次真正发出请求前）

- 在现有渠道高级设置中添加 Advisor 能力策略：disabled（默认）或 validated_native（已验收的原生用量）；命名为设计提案，实施时沿用既有配置模型。必须有可复核的线路版本、验收时间、协议类型及用量回传证据，换版本/协议/关键映射后重新验证。
- 优先选择主模型与 Advisor 配对均可服务的已验收线路；某渠道不具备能力时，允许在现有路由预算内换另一条合格线路；权限/价格配置等请求级失败不触发盲目重试。没有可用渠道时明确报错，禁止静默移除工具或降级为免费 Advisor。
- 吸收 #8488 的嵌套模型映射方向，保留链式解析、循环检测、别名规范与 JSON 字段语义；不误改普通 function 工具参数。
- 分别记录 requested_model、mapped_model、served_model、billing_model；客户权限和售价按授权的客户模型，映射后的实际模型须在该授权对应的允许范围内。返回模型通过确定且无歧义的映射关联价格快照；未知或多义模型不得套用主模型倍率。
- 复用最终出站请求体校验：转换、默认值、字段过滤、参数覆盖之后再检查实际 Advisor 工具和模型；新增、替换、删除工具或模型身份变化不得绕过权限/价格预算。不允许未经过请求级授权的模型借由 ParamOverride 产生费用。
- 请求体透传不等于计费透传：即使启用全局/渠道 passthrough 仍必须校验实际原始请求。透传模式不擅自改写工具或模型；若实际请求需映射才合法，则拒绝该渠道并提示使用已匹配的名称/非透传渠道。
- 首期仅验收原生 Messages → Messages；跨协议转换、Magpie 模拟顾问、不能保留明细的代理线路默认不开放。保留 anthropic-beta 及上游协议要求的 headers、未知内容块、签名、工具结果。
- 流式用量补丁、模型名遮罩等重新序列化路径不应剥离 iterations 或破坏 Advisor 结果；内部实际模型信息仍按现有权限隔离，不因为新增明细泄露线路。

## 5. 用量解析与可信证据

### 5.1 原生语义

顶层 usage 是执行模型的汇总；iterations 中 message 已包含在顶层。按 Anthropic Advisor 语义，advisor_message 是独立计费的附加模型调用。不能将整个 iterations 加到顶层，也不能把不同模型 Token 合计后按主模型价格计算。

| iteration 类型 | 首期规则 |
|---|---|
| message | 保留作为证据；不得在顶层已计费基础上再次收费 |
| advisor_message | 每次独立提取模型及 Token，用自身规则定价 |
| compaction | 保留类型和原始计费用量证据，后续确认语义再实现 |
| fallback_message 等回退类型 | 保留证据；回退专用计费语义不在首期范围 |
| 未知类型 | 保留受限证据、记录异常；不编造价目或宣称完整 |

对于主模型线性价格可复用汇总 usage。若主模型的动态分档、每轮阈值、表达式条件使汇总与逐轮计价不等价，实施阶段必须以官方/供应商账单语义验证。允许必要时以逐轮 message 计算替代顶层主模型计费，但不得同时两次收费；若无法证明既有主模型非线性配置与真实口径兼容，该组合不得开放 Advisor。

### 5.2 流式、非流式、断流

- 统一收集器放在原生上游响应解析边界，先收集、后任何响应转换。非流式读取 usage.iterations，SSE 收集 message_start / message_delta；区分字段缺失、显式空数组和真实零值。单次上游尝试的累计数组采用最后一个有效快照替换，不能按帧追加。
- 多次相同用量的 Advisor 也可能是两个真实调用，不能按 model + tokens 去重；使用尝试身份和数组位置/可信上游 iteration ID（如实际有）标识。旧快照不得覆盖已确认的更完整终态；相互冲突的快照进入待对账。
- 主模型 Usage、附加模型用量、工具调用证据、返回模型身份、结束状态及来源须同属于该上游尝试。重试时不混入上一尝试的用量；失败尝试的采购成本另账。
- 校验数值非负、整数、上限、缓存 TTL 一致、列表长度与报文预算；未知类型或不合法值不得成为负费用、整数溢出或静默零费用。不能通过恶意巨大数组增加无界内存。
- Anthropic 输入、缓存读取、缓存创建按互斥维度记录；5m/1h 细分不能与总缓存写重复计算。若只提供总写入量，依现有明确的 TTL 定价规则处理；不确定的分桶不得猜测。
- 有 Advisor 请求但没有调用，只有在可信终态且无调用/额外用量证据时才标记无附加费用。若内容块显示 Advisor 已调用、回传明细缺失，必须标记部分用量；仅 HTTP 200、工具配置存在或流断开都不是零费用证据。失败顾问调用如已产生可计费用量，按证据结算。
- 保存必要的原始计费用量/类型/来源，不保存完整上下文、工具参数、顾问正文或密钥作为计费证据。

### 5.3 断流回查

沿用 upstream_request_id 与现有 `backfillUpstreamUsageIfEstimated` / usage lookup 链路，并新增触发条件：即使主模型 PromptTokens > 0，只要 Advisor 用量不完整，也进入受控回查。使用现有超时、重试和链路防循环机制，不无界等待或增加普通请求回查负担。

回查仅接受可信上游且与尝试身份、归属、协议及模型匹配的用量；主模型与附加用量一并校验、原子替换，不直接接受上游 quota 或销售价格。旧上游接口没有明细时判定为未知，不能把字段缺失当作 0。直连不支持回查的上游允许结算已确认部分并显式记录待对账。首期仅对已通过正常及异常路径验收的线路开放；回查临时失败不应反复向不合格线路派发新的高风险请求。

## 6. 定价、预扣与最终结算

### 6.1 独立价格规则

每个用量项有自身的模型价格规则，沿用现有分组、计费币种与 QuotaPerUnit。普通倍率的概念公式：

```text
Q_i = (input_i + output_i * completion_ratio_i
       + cache_read_i * cache_ratio_i
       + cache_write_5m_i * cache_creation_5m_ratio_i
       + cache_write_1h_i * cache_creation_1h_ratio_i
       + remaining_cache_write_i * cache_creation_ratio_i)
      * model_ratio_i * effective_group_ratio
```

公式仅针对 Anthropic 非缓存输入口径；动态档位、额外倍率与表达式沿用相应计费规则，不重复乘分组或主模型专用倍率。表达式遵循 pkg/billingexpr/expr.md 的 len、计价变量、版本及额度换算，按 Advisor 真实用量独立求值。请求级折扣/倍率只按已定义的作用域应用一次，主模型特有的 extra ratios 不自动复制给 Advisor；不引入另一套隐藏定价。

| 主模型/Advisor 场景 | 规则 |
|---|---|
| 两者按量 | 主模型既有费用 + 每次 Advisor 自身按量费用 |
| 主模型按次 | 保留固定费用；Advisor 额外结算（D2） |
| Advisor 按次 | 如价格规则明确支持按顾问调用计价，按真实可计费调用次数收取；无明确规则则不开放 |
| 主模型免费 | Advisor 非免费时仍需正常准入、预扣与结算 |
| Advisor 动态分档 | 冻结完整价格规则，在结算按该次真实上下文长度（含缓存）选档；不用主模型预估档位或顾问预估档位代替真实档位 |
| Advisor tiered_expr | 冻结表达式版本、hash、必要的请求规则上下文及生效时间，实际用量求值；不能在对账时按当前时间/价格重算 |
| Advisor 返回实际模型未知/价格异常 | 保留证据、显式待对账；不按主模型、当前默认价或 0 伪装成正常结算 |
| 顾问表达式运行失败 | 不对每次失败叠加整个请求的预扣估算；仅可使用有明确规则及已验证的本项确定性回退，否则待对账 |

请求感知表达式的参数/headers/time 必须与顾问规则的作用域对应，不能把主模型的服务等级等条件无条件传给顾问。需要重放的必要信息使用最小脱敏快照；无法安全、确定地重现的规则组合不得开放。存储金额使用现有精确计算与额度转换规则，统一溢出保护，禁止浮点误差或负值转为退款。

### 6.2 预扣费及风险预算

现有预扣位于 controller/relay.go 的重试循环之前。首期须在该位置之前生成请求级计费计划，防止只在 ClaudeHelper 事后检查导致预扣过低。参考现有 BillingSession，计算主模型与 Advisor 的风险预算，按同一钱包/订阅/令牌账户预扣；尝试级最终请求核对预算仍覆盖映射和参数覆盖结果。需要扩大预算时先验证现有 session 能否安全增量预扣；不能绕开余额、模型准入或多开扣费 session。

调用次数、单次最大输入/输出、服务端配对及协议约束须以真实上游能力确认，不能假设主模型 max_tokens 就是 Advisor 输出上限，也不承诺存在可配置的 Advisor max_tokens。基于实际支持的服务端限制和内部运营预算制定边界；只估算不能保证最坏费用时，不应将其宣称为硬性限额。对无法安全限制的线路、关闭预估的渠道和特殊订阅组合采用拒绝 Advisor 的默认保护，待验证兼容后开放。正常主模型请求继续既有行为。

### 6.3 单次初始结算与费用守恒

- 复用现有主模型计费、工具附加费与 SettleBilling；新增独立模块计算 Advisor 附加用量，避免在多个 handler 中重复结算。
- 分离主模型额度、Advisor 额度、既有其他工具费和可解释舍入差额；不借 ToolCallSurchargeQuota 或 OtherRatios 重复叠加。tiered_expr 与普通倍率/按次合并结果均验证。
- 保持普通请求的取整、最小扣费规则、免费规则及既有零用量行为。对于存在 Advisor 真实计费用量但主模型 Token 为零的请求，不得被旧 summary.TotalTokens==0 清零。真实已计费的零输出、缓存用量、失败顾问亦要有可审计路径。
- 汇总应收额度并按确定性规则分配取整差额（同一输入可重放）；正常日志应满足：executor_quota + advisor_quota + other_quota + rounding_adjustment_quota = total_quota = 日志 quota。items 的分项和相应类型合计必须一致，不把主模型原有工具费同时算入 executor 与 other。
- 一次初始 SettleBilling 汇总全部费用；预扣多退少补。用户、token、部门、渠道使用额度、请求计数与订阅余额必须使用一致的最终口径。结算失败不能标记为已成功扣费或由重试再次扣款；审计现有统计更新与 SettleBilling 的顺序，必要时沿用既有一致性机制和补偿流程，避免部分成功/失败破坏账本。
- 将用量完整性与扣款状态分开：完整用量可能结算失败；已确认部分可以已结算但仍待对账。不能把应收总额误称为已收金额。
- 请求失败/退款、客户端取消及已开始输出后的重试遵循既有客户业务口径。CCH/Magpie 实际付费但未选中的竞速/重试尝试是采购成本，不自动变成客户额外收费。

## 7. 主日志与版本化数据契约

### 7.1 不新增主日志行或表

原有 `logs.id`、`request_id`、`upstream_request_id`、`model_name`、`prompt_tokens`、`completion_tokens`、`quota`、`channel_id`、缓存及原有审计字段继续保留。model_name 与现有 Token 字段维持主执行模型语义，不把顾问用量混入旧字段；quota 改为本请求完整应收结算额（成功结算时等于实际扣费），保留原有失败状态并区分应收/实收。普通请求无扩展对象时结构及行为不变。

新增 other.multi_model_billing 对象，首期 schema version = 1；避免散落多个无法演进的顶级字段。示例仅用于说明契约，不代表真实价格或 API 响应：

```json
{
  "multi_model_billing": {
    "version": 1,
    "status": "complete",
    "settlement_status": "settled",
    "advisor_calls": 2,
    "executor_quota": 100000,
    "advisor_quota": 200000,
    "other_quota": 0,
    "rounding_adjustment_quota": 0,
    "total_quota": 300000,
    "items": [
      {
        "type": "executor",
        "item_id": "executor",
        "model": "claude-sonnet-5-5",
        "input_tokens": 50000,
        "output_tokens": 3000,
        "cache_read_input_tokens": 0,
        "cache_creation_input_tokens": 0,
        "quota": 100000,
        "usage_source": "upstream"
      },
      {
        "type": "advisor",
        "item_id": "iteration:1",
        "iteration_index": 1,
        "model": "claude-opus-5-5",
        "input_tokens": 12000,
        "output_tokens": 800,
        "cache_read_input_tokens": 0,
        "cache_creation_input_tokens": 0,
        "quota": 80000,
        "usage_source": "upstream"
      },
      {
        "type": "advisor",
        "item_id": "iteration:3",
        "iteration_index": 3,
        "model": "claude-opus-5-5",
        "input_tokens": 18000,
        "output_tokens": 600,
        "cache_read_input_tokens": 0,
        "cache_creation_input_tokens": 0,
        "quota": 120000,
        "usage_source": "upstream"
      }
    ]
  }
}
```

### 7.2 字段与权限契约

| 字段 | 语义 |
|---|---|
| version | 版本号；读端遇未知版本不得静默丢明细或产生伪造零成本 |
| status | complete / partial / pending_reconciliation / invalid；没有实际顾问调用且已证实完整可为 complete |
| settlement_status | 对应既有 settled / failed 等权威结算状态，独立于 usage status；额外记录待确认/未扣金额（确知时） |
| advisor_calls | 已确认的顾问实际调用数；若只知道部分调用则结合 status 表示下界，不能误作完整总数 |
| *_quota | 已知费用分类及可解释舍入；整数额度，不用显示货币反推 |
| items | 稳定 item_id、type、iteration_index（适用时）、客户可见计费模型、互斥 Token 维度、TTL 细分、价格展示字段、分项 quota、用量来源及定价状态 |
| admin_info 中的对应扩展 | 请求/映射/实际/计费模型关联，已生效价格快照、表达式 hash/版本、分组、档位、额外倍率、请求时间和安全可重放上下文、原始协议计费用量摘要、尝试身份、回查证据、QuotaPerUnit |
| 未知/不完整项 | 不伪造费用或 Token；无证据维度为未知而非 0，明确原因/可对账状态 |

公共明细只暴露客户可见模型、实际用量和客户计费说明。内部 served_model、真实渠道/供应商、密钥指纹、成本价格、回查上下文沿用 admin_info 及既有日志遮罩；审计所有用户日志 API、导出、跨站归档、分析站接口和错误日志。只保存必要的计费数据，不落完整提示词、顾问内容、认证 headers 或明文密钥。版本化 schema 和尺寸/数值边界需用契约测试锁定；旧日志缺少扩展不能假定历史 Advisor 用量为 0。

## 8. 现有用量查询与对账扩展

不另造一套回查系统。

- 向 `model.UpstreamUsageLookup` 增加可选、版本化的多模型用量与完整性字段（不输出内部价格/成本快照），原有接口路径、字段和 token 归属鉴权不变；保留原始 request_id 及 upstream_request_id 的语义。调用方只用可信用量重算自己的售价。
- `service/upstream_usage_backfill.go` 扩展触发、比较、复制、归属校验与异常多跳恢复；不只比较主模型 Token，还比较附加模型数量、身份、完整性及每项用量。使用现有同步回查预算和防循环；无能力或回查失败记录原因，进入待对账。不能用旧版本上游结果覆盖已经保存的 Advisor 事实。
- `service/usage_reconciliation.go` 对有扩展的日志重放原始价格规则，使用相同计算器得到新总额；原始、纠正快照及差额应可重现。手动旧式单模型调整不得擦除、重算成 0 或重复计入 Advisor；如不支持完整维度，明确拒绝并引导多模型专用对账。
- 使用现有审计与幂等机制，绑定站点、源日志身份、修订版本、已结算金额及对账凭证，防并发重复冲正；已结算总额与本次确定性新总额之差才是调整金额。原始结算失败、快照缺失、归属不符或证据冲突时禁止自动调账，需人工审核。
- D5：不扫描生产历史并自动追缴、不以缺失明细推定欠费。历史漏费审计另开任务；仅对本功能上线后的明确待对账记录走经授权的既有纠正机制。

## 9. 用户日志、运营展示与 analytics-site

### 9.1 用户侧兼容

New API 自身日志列表一条主记录，可加 Advisor × N 标记及总费用；点击详情分主执行模型、顾问模型（按次展开）、其他费用三个部分。显示输入、输出、缓存及对应价格公式、档位/倍率、分项合计、总额与用量完整性。用量待核实时明确说明，结算失败显示为未确认，不能仅以 HTTP 200 表示扣费成功。普通请求界面不增加无意义的占位。用户端不显示采购成本或真实线路模型名称。遵守各前端主题和 i18n 约定。

### 9.2 分析站旁路归集

维持既有 PG Pull、Parquet 原子快照、DuckDB 旁路及 Redis 缓存架构，不增加 PG 在线 JOIN、明细表或大范围扫描。同步时保留 other 及所需审计字段，并校验脱敏过滤器不会丢失可用的多模型明细。用同一快照发布两种逻辑事实：

| 事实 | 粒度与用途 |
|---|---|
| request_fact | 既有客户端请求事实；请求次数、成功/失败、性能、用户/令牌/分组/渠道收入及完整结算额度 |
| model_usage_fact | 源日志稳定身份 + 明细 item_id；每模型/用途独立 Token 和分项额度，执行模型汇总与 N 个 Advisor 项。必要时另记其他工具费/舍入，使金额守恒 |

不预先强制独立物理文件/表数量；实施时以可重复的 DuckDB 资源测量选定展开策略。普通历史日志无扩展按旧主模型事实读取，并标记历史附加用量未知（不追补）。快照、缓存 key 与契约版本须绑定，不能让旧模型排行缓存覆盖新口径。既有日志修订/归档与 updated_at 回扫应能替换同一源事实及其明细，防双算；不能用 request_id 代替跨站行身份。

- 用户、令牌、分组、渠道排行：维持请求事实次数与总收入；模型用量/费用按实际计费模型明细分摊。模型排行可单独展示顾问次数或用量项数，不能把它们混称客户端请求数。单个请求可涉及多个模型，模型参与请求数跨模型不可直接求和。
- 总览与账单：全站 Token 汇总明确区分主模型口径与全模型口径；旧字段和既有对外 API 口径保持兼容，新的全模型指标另行版本化或显式标注。账单金额以已结算主日志/有效冲正为准，不能把主日志 quota 与用量项 quota 再相加。
- 五维排行、日志详情、账单预览/CSV、收入成本差异、时间窗（Asia/Shanghai）与既有个人排行兼容接口逐字段对账。新增口径须先提供对照测试与说明，不能无声更改客户既有账单。
- 保留现有快照原子发布、历史保留、限速和资源预算；以无 Advisor 的真实代表性窗口及有多次 Advisor 的 fixture 测试快照体积、构建时间、内存、PG 查询量。保持原有分析站 1 CPU/1GiB、独立 Redis、可配置 I/O 预算等已设约束，量化实际影响，若超预算再选优化路径。

## 10. CCH、Magpie 跨网关契约

首期仅将 New API 的统一解析/计费契约确定下来。跨服务不交换可任意改变客户费用的外部价格值。

| 线路 | 开放要求 |
|---|---|
| New API → Anthropic | 真实原生 Advisor 协议支持，逐字段核验 usage.iterations、模型配对、实际扣款 |
| New API → CCH → 上游 | CCH 原样保留原生 iterations 及模型关联；端到端复核断流、模型映射、重试；CCH 自身采购账本修复另立任务 |
| New API → New API | 扩展现有归属校验的 usage lookup；旧版本缺明细则未知，禁止默认 0 |
| New API → Magpie → 上游 | 固定验证发布版本，原生透传完整用量才可开放 |
| Magpie 模拟/跨厂商 Advisor | 明确禁止首期开放；Magpie 内部用量行不证明下游响应包含该用量。后续需可信、去重、可回查的多模型适配及单独准入 |

CCH/Magpie 自己可以保留一条主请求加 JSON 或多条用量记录，只要提供确定性关联身份、模型、Token 维度、用途、完整性与真实尝试信息。未来跨网关对账关联原有 Request ID/Upstream Request ID，Magpie Route ID 或 CCH 内部记录 ID 由对应适配器桥接；不假设这些 ID 天然相等。New API 是客户侧唯一初始最终结算主体，CCH/Magpie 用量为采购侧证据，禁止向同一客户双重结算。

## 11. 上线、兼容、灰度及回退

- 先提交本设计，获得实施授权后再建立或延续独立实现分支；任何业务代码都不在本 PR 中。
- 版本化 other 扩展，不新增 PG/SQLite/MySQL schema 或索引；验证旧版读端、异步日志、归档及跨站镜像保留对象。优先上线能读新旧格式的日志/对账/分析端，再启用新写入。
- 所有渠道默认禁止 Advisor；先在隔离环境启用测试渠道，再逐一验证真实生产同版本线路，按小范围客户/模型灰度；未验收线路不开放。配置需有解释、管理员权限、可回退且审计。
- 增加有限维度可观测性：已启用渠道、Advisor 请求及调用量、缺失/未知模型/缺价/回查失败、用量部分完整、额度预扣不足、结算失败、费用守恒异常、客户/采购对账偏差。告警不暴露用户正文；不得把高基数 Request ID 当作指标标签。
- 停用渠道必须先阻断新 Advisor 请求，再让在途请求按冻结规则结算；回退程序前确认没有在途 Advisor、待结算与未处理的多模型冲正。旧版程序若不理解新日志的调账语义，禁止其对相关日志执行单模型冲正；保留新 JSON 与证据，不清洗历史。普通请求不受开关影响。
- 审计时按渠道、发布版本、样本与日期保留证据，未知用量为未知，不能用采购金额与客户金额必须相等的假设判断正确性；应按各自价格规则逐项核对。

## 12. 实施路线与验收门禁（未执行）

实施不要照搬外部 PR，不要求预先生成过细的函数伪代码。先复用既有接口，优先拆出稳定、可测试的多模型领域逻辑。

| 阶段 | 工作 | 阻断验收门禁 |
|---|---|---|
| P0-A 协议与准入 | dto/claude.go、relay/claude_handler.go、relay/helper/model_mapped.go、middleware/distributor.go、relay/channel/claude/relay-claude.go | 请求级/最终出站校验、流式及非流式真实格式、完整透传，未经授权的模型无法发往上游 |
| P0-B 核心结算 | controller/relay.go、relay/helper/price.go、service/text_quota.go、service/billing.go、独立扩展计费模块、service/log_info_generate.go | 各种主模型/顾问定价组合、足额预扣或安全拒绝、一条日志一次结算、费用守恒；普通请求逐项回归 |
| P0-C 回查与冲正 | model/log_usage_lookup.go、service/upstream_usage_backfill.go、service/usage_reconciliation.go | 断流、多跳、归属、价格快照、并发幂等、部分用量与结算失败边界，不重复扣费或抹掉 Advisor |
| P1-D 读端/分析 | New API 两主题相关日志、analytics-site 同步/快照/事实/查询/账单 | 既有接口保持兼容、实际模型费用归集、总账守恒、请求次数不增加、资源预算验证 |
| P0-E 渠道验收/灰度 | 真实 Anthropic、CCH；未来 Magpie 单独验收 | 可复核真实上游用量、逐项定价与真实客户额度结算；不满足即关闭，不把模拟测试当生产通过 |

P0-A/B/C 和必要的客户计费明细可读性、分析/对账正确性均为开放前门禁；P1-D 的完整运营能力按阶段交付，但若旧排行、账单或对账仍会错算，则受影响功能未验收前不得开放对应业务线路。P0-E 在真实链路验证完成后才能执行灰度。

### 最小回归矩阵

| 分类 | 必测场景 |
|---|---|
| 请求 | 无 Advisor、0/1/N 次实际调用、白名单拒绝、缺价/明确免费、映射链/循环/歧义、ParamOverride 注入或替换、透传、未知版本、不合格渠道、跨协议拒绝 |
| 响应 | 非流式、message_start/message_delta、重复累计数组、缺失与显式空数组、相同用量的多次真实顾问、未知类型、异常数字/超大数组、顾问失败有/无用量、模型遮罩/结果多轮回传 |
| 计费 | 固定价主模型 + 按量顾问、免费主模型 + 收费顾问、按量/按次顾问、缓存读写与 5m/1h、动态分档边界、tiered_expr、分组/其他倍率作用域、零主模型 Token、额度溢出及取整 |
| 结算 | 余额不足、预扣多/少、关闭估算、订阅/钱包/token/部门、渠道切换、流式取消、重复结算保护、部分结算失败、请求统计与资金一致性 |
| 回查 | 上游 ID 丢失、旧协议、跨站授权隔离、主模型完整但顾问缺失、上游不支持/超时、异常恢复、相同用量重复回查、冲正幂等、价格变化后重放、历史日志保护 |
| 日志及统计 | 同一请求一条消费主日志；N 次 Advisor 明细；公共与 admin 视图；归档/快照/缓存版本切换；模型排行、五维合计、账单预览与 CSV；PG/SQLite/MySQL 兼容 |
| 真实对账 | 固定价/按量各一类，流式与非流式各一类，至少一次真实顾问调用及多次顾问样本（上游可复现时）；直连、CCH 分别记录原始脱敏 usage、本站明细与扣款、上游账单或可核实计费记录；未来 Magpie 原生与模拟分别验收 |

所有验收使用确定性 fixture 和实际可观察断言，遵守 AGENTS.md 的 JSON 包装、跨 DB、测试规范。单元测试证明计算和协议解析，集成测试证明完整链路及日志一致性；二者都不能代替真实上游采购账单核对。无真实数据、供应商只给汇总账单或无法稳定触发多次调用时，明确标记待验证而非宣称通过。

## 13. 本次提交边界与待验证事项

D1–D6 是已确认决策；文中渠道配置命名、item_id、状态枚举、风险预算实现细节、事实物理组织、验收步骤属于工程设计提案，实施时可在不改变已确认约束的前提下完善。变更计费口径、历史追缴、首期范围或渠道开放条件需要重新确认。

阻断上线的待验证点：Advisor 官方/供应商实际调用限制和价格规则（尤其长上下文、缓存、非线性逐轮收费）；真实线路的明细与异常回查能力；现有 BillingSession 对风险预算的安全支持及计费一致性；跨协议是否保留明细；旧读端及分析站快照资源影响；Magpie Docker 版本与实际 native/emulated 回传差异。

本文件由 AI 协助整理，基于需求方明确确认的六项决策及只读源码核查。尚未实施业务代码，未运行任何生产、构建、集成或真实计费测试，不宣称功能已修复。
