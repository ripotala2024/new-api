# P18 历史差异完成复核

本轮从 `db423373bea6f6a545244c088a21dff3a6f2d6db` 继续，对照固定历史基线 `640e3313ee9393ef37eea7d484a0c2408f56bee6`、固定历史主干 `536e4a615bbadcc23035f46c43b306b4a81fd45a` 和当前主干 `f95abcb3743dcf13b6eb5cfa65e44a5a140b1448`。P15 的 154 条剩余历史路径，扣除 P16 的 28 条与 P17 的 29 条后剩 97 条。本轮完成 97 条源码处置。历史 934 条与较新主干 221 条分别保留独立统计，两组重叠 129 条。

[Classic 的 27 条](2026-12-06-upstream-p18-classic-audit.md)和[构建部署的 7 条](2026-12-06-upstream-p18-build-deploy-audit.md)分别有逐项记录。本页涵盖其余 63 条。下方鉴权与计费由不同调用链复核，两个记录均包含 Relay 控制器与其日志测试，路径统计只计一次。

## 数据迁移、日志和三站契约

| 历史路径 | 语义处置 |
| --- | --- |
| `analytics-site/docs/customer-api.md` | 客户 API 记录固定源权威、身份和 `usage:read`，与早期无 PAT 契约并行。 |
| `analytics-site/docs/embed-configuration.md` | 延续 P15 处置，增加跨站回执、认证站点映射、退役时间和隔离配置。 |
| `analytics-site/docs/self-ranking.md` | 保留个人排行的固定站点、范围和过滤。兼容主站个人排行隔离缓存，分析站独立来源与授权保持原链路。 |
| `analytics-site/internal/mirror/embed.go` | 延续 P15 回执方案，按站点和用途校验，保留仅一次兑换、scope 与旧凭据退役。 |
| `analytics-site/internal/mirror/embed_config.go` | 以服务端授权绑定配置的站点来源和固定地址，错误或未知凭据类型关闭访问。 |
| `analytics-site/internal/mirror/log_compat.go` | 先校验日志或轨迹用途及来源，再读取数据。沿用脱敏、历史字段和固定来源的授权回执。 |
| `analytics-site/internal/mirror/self_ranking_http.go` | 保留后一代 PAT、用户角色和站点判断。来源不可用、禁用用户和身份不匹配均失败关闭。 |
| `analytics-site/internal/mirror/self_ranking_test.go` | 保留凭据前缀、能力探测、范围与角色回归，来源使用隔离 fixture。 |
| `common/redis.go` | 保留原子 `PTTL` 加字段更新，防止旧 TTL 检查与写入分离。缺少必需字段视为缓存未命中，自定义写入只允许显式可选字段。 |
| `controller/log.go` | 保留管理员流式导出、CSV、归档、筛选和角色边界。个人统计和错误下钻增加本地来源及所有权约束。管理员流式导出补齐共享连接池情形。 |
| `controller/log_export_test.go` | 保留旧筛选、分页范围、字段和共享池测试，覆盖跨站数字身份碰撞、单连接池和数值公式。 |
| `model/log.go` | 保留错误日志、历史兼容、历史删除和管理语义。个人 / 令牌读取走本地站点，继续识别旧空站点记录。流式输出在有界批次内释放数据行才补充渠道名。 |
| `model/main.go` | 延续 P8/P9 钱包宽列门禁和 PostgreSQL 仅真实结构差异自动迁移。主库和独立日志库分流，保留合法的缓存及迁移顺序。 |
| `model/postgres_migrator_test.go` | 保留真实 fixture 的 varchar 扩宽、索引、统计保持及重复启动检查。G3 仍需在旧库副本核对。 |
| `model/system_task.go` | 保留账单相关任务及调度保留策略。支持 MySQL 同一秒已持有效租约的幂等结果。 |
| `ops-site/internal/shell/server/analytics_embed.go` | 沿用 P15 的站点 PAT 授权回执分支，拒绝降级或反射凭据，旧 SK 路径保留退役边界。 |
| `ops-site/internal/shell/upstream/trace_factory.go` | 轨迹请求使用对应站点和用途的短期回执。请求不转发原始 PAT，限制来源和重定向。 |
| `ops-site/qa/analytics-ui/embed-cache-browser.mjs` | 延续 P15 移动端定位。隐藏 iframe 的停用状态用定时轮询，保留原断言。Chromium 在本地复跑通过。 |
| `router/log_export_test.go` | 保留管理员角色限制及旧 CSV 全匹配导出，覆盖检索参数和内容契约。 |
| `service/log_export_format.go` | 统一长短效缓存创建汇总，反映归一化字段与旧日志布局。部分费用或人工调账明确显示实际记录。 |
| `service/system_task.go` | 沿用官版单主调度及私有已提交缓存投影重试，重复执行不会再次扣除资金。 |

## Git 历史和已知边界

- 固定 P17 候选与当前 main 的普通预演复现 1,234 个未合并路径和 1,360 条冲突记录。普通合并的暂存结果另有 63 条差异，包含本地凭据文件、旧 UI 和任务实现的重复历史回填、八个兼容脚本入口的删除，以及旧设计备份的重新出现。均按当前经过源码审计的职责处置。加入本轮修复后，实际收敛预演为 1,250 个冲突路径、1,376 条冲突记录及 62 条自动暂存差异。16 个新增冲突路径均可追溯到本轮修复和候选 CI 配置。
- 已核查合并索引路径和自动产生的变化，实际合并验证父节点及最终树。复核命令为 `git show -s --format='%H %P %T' <候选SHA>`、`git merge-base --is-ancestor f95abcb3 <候选SHA>` 与 `git merge-tree --write-tree <候选SHA> f95abcb3`。合并树以逐路径处置及最终验收证据为准。
- [旧七牛类型 59 预检](2026-12-06-upstream-channel-type-59-preflight.md)适用于确认来自私有旧主干的独立副本。有存量渠道或未结任务时，该数据集仍受 G3/G5 门禁约束。云雾 Grok Lite 别名和独立计费已补回，新旧在途任务仍需在 G5 实测。
- `SITE_NAME` 需稳定且来源站标签唯一。已有 `source_id=0` 且同名的历史跨站归档行无法仅凭这两个字段识别，需在独立验收校对归档来源。
- [独立环境验收](2026-12-06-upstream-independent-acceptance.md)继续执行 G1–G9。仅以 PR 上固定候选所对应的 CI 和三站制品作为交付证据。

## 鉴权和路由

| 历史路径 | 语义处置 |
| --- | --- |
| `constant/context_key.go` | 保留拒绝去重、渠道错误已记录、令牌指纹、轨迹禁用和渠道估算开关。官版新加任务、渠道约束及响应流状态协同保留。 |
| `controller/channel_authz.go` | 渠道估算开关继续受 `channel:write`。密钥、地址、覆盖配置及未知字段继续受敏感写权限，启禁用使用独立操作权限。 |
| `controller/channel_authz_test.go` | 保留 `estimate_token_billing` 分类断言与未知字段、只读字段等检查。 |
| `controller/relay.go` | 迁移至 RelayKit 的错误契约、SSE/WebSocket 输出保留。尚未写出 HTTP 响应时，最终 401/403 诊断仍分 relay/billing，渠道错误落库由 `service/relay_error.go` 承接。已开始的 SSE 在帧内报错，实际返回的 HTTP 200 无需伪装成 HTTP 401/403。 |
| `controller/relay_error_log_test.go` | 保留开关关闭、已记上游错误去重、预扣 403 仍落库、关联 Request ID 和分组的断言。 |
| `controller/token.go` | 自助新建和自助/管理编辑继续透传轨迹禁用，更新区分省略、显式 true 和 false。保留官版自助 `auto_groups` 等接口和私有部门、余额增量、管理员字段权限与脱敏返回。 |
| `controller/token_test.go` | 保留新增、更新、请求省略与恢复轨迹采集的回归。管理员独立覆盖在 `controller/token_admin_groups_test.go`。 |
| `docs/api-rejection-logs.md` | 历史验证标明私有主干来源，注明新版只读令牌状态和 IP 白名单规则。 |
| `middleware/auth.go` | Relay SK 和仪表板 JWT/PAT/旧管理 SK 分流。仪表板 JWT 走活动会话校验，PAT 从当前账户角色和 scope 校验，新旧管理凭据显式 UID 绑定。断流回查保留只读 Relay SK，允许已过期/耗尽的令牌查看既有用量，显式禁用、IP 不匹配、禁用账户拒绝。 |
| `middleware/auth_rejection_log_test.go` | 成功请求与关闭落库开关不产生错误行，失败事件记录可信身份或指纹，测试排除查询值和凭据。 |
| `middleware/distributor.go` | 选定渠道时恢复 `channel_estimate_token_billing`，保留新版渠道约束和分发策略。 |
| `middleware/utils.go` | OpenAI 兼容拒绝出口继续终止请求并记录 401/403，沿用官版 Task Plugin 错误适配。 |
| `model/auth_cache_integrity_test.go` | 不完整 Hash 保留数据库回退测试，增加缺字段修复仍保留 Redis 热余额以及部门状态、轨迹和多组字段的回归。 |
| `model/request_rejection_log.go` | 保留结构化拒绝、无请求正文或 query、指纹和状态诊断。用 RelayKit 掩码和 `LogOther` 审计元数据角色隔离。优先使用实际被分发的 auto group。 |
| `model/token.go` | 保留轨迹禁用数据库字段、数据更新白名单和私有部门逻辑。令牌缓存使用官版 mutation fence，私有元数据按需补齐。余额仍经原子增量接口处理。 |
| `router/api-router.go` | 私有回查/补偿、归档、令牌全站管理、直删和账单路由保留。CSV 已迁至 `/api/log/export/csv`，官版 NDJSON 保留 `/api/log/export`。PAT 矩阵明确 `usage:read`、`log:read`、`billing:write`、`ops:write`。主站账单下载须认证会话或 `log:read` PAT，主站写操作须会话。 |

追加实现检查：私有断流回查原按本地 token_id 点查却可能选择跨站归档行，归档保留源站数字令牌 ID。只读 Relay SK 的回查现在跳过正/负非零 source_id 的归档行以及显式属于其他站点的 source_id=0 行，保留本地空 site 历史行。仍用 request_id 单列精准点查，避免破坏 PG 索引计划。测试实际调用归档写入路径，核对同 request_id 最近归档行不能挤掉本地原始用量，兼容 ClickHouse 归档 source_id=0。私有路由注册验收补齐该回查路由和 Ops 依赖的 option GET/PUT。

独立环境要求保持 `SITE_NAME` 稳定且来源站标签唯一。若存在外站 `source_id=0` 历史记录与当前站标签相同，凭已有字段无法区分，需验收时检查归档数据与站名配置。JWT/PAT 撤权、旧管理 SK 退役前后、跨站回查和日志隐私的实环境组合仍由 G4/G5 验收。

## Relay、计费和对账

| 路径 | 承接行为与保留理由 |
| --- | --- |
| `controller/bill_export.go` | 保留导出状态、覆盖确认和历史列表；下载票据由 AdminAuth 的当前身份绑定，逐次检验签名、归属、到期及文件元数据。 |
| `controller/bill_export_test.go` | 保留覆盖确认与后台忙两种响应的区分，新增越权身份/角色/用户名拒绝断言。 |
| `controller/log_usage_reconciliation.go` | 保留回查冲正和手动调整。失败游标拆到 `controller/log_usage_backfill_failures.go`，保留 300 秒窗口、limit、after_id 与 SQL 日志库限制。 |
| `controller/log_usage_reconciliation_test.go` | 保留填写及清理缓存创建 TTL 的手动调账用例，SQLite fixture 中同一收据数据库记录。 |
| `controller/relay.go` | 终止拒绝日志、401/403 去重和余额阶段识别保留；请求计费转至 `relay/request_billing.go`，上游流式错误和重试策略并存。 |
| `controller/relay_error_log_test.go` | 保留分组、终止记录去重、显式关闭日志等历史场景，另验证快照路由及用户不可见渠道诊断。 |
| `model/channel.go` | `EstimateTokenBilling` 仍可三态配置，空值按旧默认启用；官版试探、分组及缓存安全路径继续使用。 |
| `model/channel_estimate_token_billing_test.go` | 覆盖 nil channel、旧行未设置、显式 true/false 四种情况。 |
| `model/log_usage_reconciliation.go` | 保留 SQL 事务和 request_id 持久化幂等收据，以及订阅时间窗、部门与令牌一致性、日志投影。增加上限、缓存状态与重试，不重放资金。 |
| `model/log_usage_reconciliation_test.go` | 保留回滚、幂等、并发、部门、订阅/钱包、多时间窗、零差额，扩展投影重试和三库 DSN fixture。 |
| `relay/channel/gemini/relay-gemini.go` | RelayKit 使用 Gemini 原生用量及模态维度，关闭估算时不为缺失输出文本、图像回补本地 token；输入等已返回维度保留。 |
| `relay/channel/openai/estimate_token_billing_test.go` | 保留三种禁用估算场景。补充 JSON 和最终/倒数第二 SSE 帧的原生 input/output 别名计费与缓存维度。 |
| `relay/channel/openai/relay-openai.go` | 以 RelayKit/TokenKit 处理 native/fallback，按当前尝试的渠道开关保留估算来源。修复 JSON/SSE 中原生 input/output 别名在结算前被当成缺失。 |
| `relay/channel/openai/relay_responses.go` | SSE 与 WebSocket 共同使用 `service/responses_usage.go`，保留成功/中断完成事件、部分用量、工具账单和估算开关的来源。 |
| `relay/common/relay_info.go` | 渠道指针保留未设置、显式 false 的区分；对每次尝试重置 usage provenance，初始策略用于 ChannelMeta 尚未完成的阶段。 |
| `router/log_usage_reconciliation_test.go` | PAT 按读取/写入 scope 与实际管理员角色检查，覆盖错误 UID、匿名、缺 scope、显式零输出、失败游标与幂等，兼容凭据另见 PAT 台账。 |
| `service/bill_export_summary.go` | 保留钱包/订阅金额、退款、分组及令牌汇总；缓存创建聚合与 5m/1h/12h 明细不重复计数。 |
| `service/bill_export_summary_test.go` | 保留原账单布局，增加重叠聚合、TTL 分项和 OpenAI 包含式输入扣除断言。 |
| `service/billing.go` | 保留官版 BillingSession 的预扣、补扣及通知，历史关闭估算文本可后扣且遵循钱包/订阅偏好，已知固定价及任务仍预扣。 |
| `service/estimate_token_billing_test.go` | 保留回查成败、已返回真实用量、部门计数一次，另有额度及固定价预扣边界。 |
| `service/log_info_generate.go` | 官版 typed LogOther 继续隔离角色，保留请求链路、用量回查和订阅字段；冻结的历史计价数据放在 `service/text_quota.go` 的管理审计元数据中。 |
| `service/quota.go` | 保留官版额度上下限和 funding/token 写入日志；文本部门全额已在公用文本入口更新一次，旧非文本 PostConsumeQuota 调用仍保持其部门行为。 |
| `service/text_quota.go` | 保留真实用量优先、先回查再结算，价格和附加费用冻结；记录失败结算及不可安全重放的用量维度。保留官版动态、按次、12h 缓存、工具和饱和审计。 |
| `service/upstream_usage_backfill.go` | 继承限时重试、代理、上游流式状态诊断。换入新快照时整体更新 RelayKit 用量，使旧估算快照无法覆盖真实回查；更深入的回查在 `service/upstream_usage_lookup_recovery.go`。 |
| `service/upstream_usage_backfill_test.go` | 保留中断、延迟落库、缓存单独使用、代理、异常上游与错误分类。增加覆盖旧快照及拒绝丢失维度。 |
| `service/usage_helpr.go` | TokenKit 产生文本 fallback，关闭渠道估算时输出零值但保留回查信号。 |
| `service/usage_reconciliation.go` | 历史金额按冻结快照与 RelayKit 语义复算，保留显式人工金额及收据。拒绝不可安全恢复的表达式上下文与模态，校验已有实际结算及额度范围。 |
| `service/usage_reconciliation_test.go` | 保留真实历史 USD/quota 数值、上游回查失败后重试、零值、部门统计和订阅，扩展冻结倍率、工具费用与钥匙轮换边界。 |

修复跨服务费用明细。分析站现在同步 12 小时缓存的两个标量，并分别显示短效和长效创建定价。简单表达式预览覆盖显式 12 小时单价、沿用两倍短效价、沿用两倍输入价三种规则。CSV 汇总沿用同一后端数据。人工调账直接展示记录额度，工具追加费用仅同步存在标记，可计算的基础费用标为部分结果。原有 DuckDB 行若未同步 12 小时明细，需用仍保留原始明细的源数据重新同步后才能恢复该信息。

#87 仍影响 G5。Redis 驱逐、TTL、进程重启及其他 Pod 尚未持久化的批量余额可能令数据库快照滞后；进程内队列丢失和不确定提交仍可能导致差额。已有原子预扣与同步余额下限不能代替跨 Pod 日志和持久化余额对账。独立验收须单列同步与批量两种配置、失败注入和多 Pod 对账，批量模式不得获得通过结论，直至有实测及对遗留风险的明确处置。没有修改生产批量参数。

已知历史边界。运管站/分析站及真实 PG/MySQL/Redis 的此次候选证据由对应 CI 与 G 门禁记录。既有主站 Web 的历史人工调账详情仍可能显示原定价方案，分析站已按调账审计显示实际金额。自动额外回查持久化的用量证据与资金收据分开，若已保存证据但第一次资金事务失败，可能需要人工回查重算或调账。两项不视为 G5 通过。
