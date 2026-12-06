# 原 /api/log/self/ranking 兼容迁移（隔离镜像试点）

> **上游升级鉴权补充（隔离验收）**：个人排行的 scoped PAT（`nap_`）必须经固定源站 `GET /api/analytics/auth/self-ranking`（UserAuth + `usage:read`），而非 `profile:read` 的 `/api/user/self`；返回用途绑定的最小身份，不返回个人资料。无 UID 的现代 bearer 调用也走新接口，提供 UID 时必须匹配。旧非 PAT 且提供 UID 的调用保留旧认证路径；新接口缺失、拒绝或故障绝不回退。链路兼容日志的 PAT 走专用短时 trace-lookup receipt，不直接转发长期 PAT。按源站→分析站→运管站顺序升级独立环境，分别验证最小 scope、退役、禁用、撤销和缓存命中仍校验鉴权。切流与合并仍须人工批准。

本版只修改 analytics-site，New API 路由、Controller、模型、认证及客户端不变。GET 原路径由 Nginx 精确匹配分流；禁止直接将整个 /api/ 转发到旁路。当前不允许生产切换，先完成同源、统计、权限和资源验收。默认关闭。

## 1. 旧契约及已实现内容

依据 New API controller/ranking.go、model/ranking.go、model/ranking_cache.go、middleware/auth.go、controller/user.go（基线 ce2d62d）。

- scope=token/group/model；period=today/week/month/last7/last30/last90/last180/all/custom；日期/秒级时间、非法自定义日期退化、闭区间、传统 limit=0/50/100/200 和分页 page/page_size（最大100，单日、00:00:00 起、次日零点归一为前日23:59:59）。last30 按旧滚动窗口而非 Portal 自然日。显式超大页码乘法溢出拒绝。
- success/data 与分页可选对象，id/name/user_name/group、额度原始整数、原价浮点、四项 token + total_tokens、request/error counts、error_rate 百分数、平均用时、三项重试指标。model_details 仅 token+include_models=true 时非空返回，按 token_id+group 匹配，模型明细不增加 original_quota。无数据返回 null，保持旧 nil slice 语义；排序 quota DESC，相同金额补稳定键（旧 SQL 未定义并列次序）。
- 保持旧整数 JSON number（不沿用 Portal 为 JavaScript 大整数提供字符串的契约）。不会截断或近似统计。
- 身份调用固定内网 origin 的 GET /api/user/self，原 Authorization、session cookie、New-Api-User、语言头。检查 HTTP + success + id 相等 + enabled status/合法角色；无凭证和伪造 ID 不得命中缓存。HTTP 200 success=false 原鉴权错误照常返回；故障失败关闭。禁止跳转、环境代理、客户端指定验证地址、用户 ID/role 查询参数改变权限。不会持久化凭证或返回用户资料。该路径与 Portal 管理员认证完全隔离。

## 2. 计算和缓存

共享已有 pinned manifest、rank-state Parquet 与边界日窄事实；过滤必须在修订版本去重之后。优先选择可信 user_id，保留旧 token/group/model 维度，对目标用户非空失败 request_id 先匹配本用户成功状态；仅剩余失败 ID 才匹配全窗口其他成功记录，兼容旧 SQL 的全站成功 CTE。跨日精确去重，缺失 ID 按事件计数；平均耗时加权。新 rank-state 保存原始 legacy_id；旧 API 合并非空原始 request_id 而非 Portal 的 site+request_id。目标用户任何命中未认证来源站的记录即拒绝整个查询，不静默滤掉；全窗口成功匹配也受可信站点约束，见 §6。模型明细批量计算，不逐令牌请求。

Redis cache key 包含源身份/固定认证 origin/时区/认证范围/保留起点、user_id、固定时间范围内 immutable 文件清单指纹（含路径、SHA256、行数、规则和 schema 版本）、精确时间、scope、include_models 和版本。通常完整分组（<=1000）一次聚合后缓存 5 分钟，分页读缓存切片；发布仅影响其他日期的新快照不使历史固定日期缓存失效，相关日期文件修订或补建则立即产生新缓存键。实际 SQL 仍读取 pinned manifest，响应头仍是真实快照 ID。超过完整结果预算时使用原始完整聚合上的 SQL 分页，并缓存该页；不限条数在安全预算内全量返回，否则 success=false，绝不隐式截断。每次请求仍验证认证。缓存命中不占 DuckDB 或抢占预热；冷查最多2个HTTP调用进入既有 QueryJobs、每次任务25秒/整个HTTP30秒、单 DuckDB 槽，取消单个 waiter 不影响其他请求。历史导入运行中的冷请求返回原忙提示，未覆盖快照拒绝。响应及缓存预算约2 MiB，最多1万主分组、2万模型明细；这些属于轻量资源保护，超限明确失败，不能承诺旧无限结果任意规模均成功。明细 SQL 失败时整次失败而非旧版可能返回缺少明细的 success=true，防止账单漏计。Redis 故障仅有限并发冷查，不回退 PG 日志。

## 3. 配置（仅镜像）

个人排行与 Request ID 日志共用一套 [对客 API 配置](customer-api.md)。统一启用时须完成两个接口各自的隔离验收。

```dotenv
ANALYTICS_CUSTOMER_API_ENABLED=1
ANALYTICS_SELF_RANKING_ACK=isolated-compatibility-test
ANALYTICS_LOG_COMPAT_ACK=isolated-redacted-compatibility-test
# 必须是与只读镜像 PG 对应的 New API 内网实例，而非不受信的外部 URL
ANALYTICS_CUSTOMER_API_AUTH_ORIGIN=http://new-api-mirror:3000
# 示例：需替换为已核实的原日志保留范围下界，不能随便用当前导入起点
ANALYTICS_CUSTOMER_API_SOURCE_FROM=2026-10-01
# 默认等于 ANALYTICS_LOCAL_SITE；真实 site 名称需要核实。
# 仅当多个站点用户 ID 确实共享同一授权身份命名空间时才加入。
ANALYTICS_SELF_RANKING_TRUSTED_SITES=mirror-local
ANALYTICS_SELF_RANKING_TIMEZONE=Asia/Shanghai
ANALYTICS_CUSTOMER_API_MAX_LAG_SECONDS=300
```

确认已覆盖历史；旧事实文件 schema 保持兼容，但原始身份信息不足时必须重放（见 §6）。all 从认证的源保留起点查到快照，非全站管理员的180天回退；显式历史范围未完整导入返回失败，实时窗口允许使用新鲜的已发布水位（默认最多滞后300s），响应附 X-Analytics-Snapshot/X-Analytics-Data-As-Of，JSON 结构不变。原 PG 直接读可能更实时，后者是已明确的旁路时效差异。不要设置过晚的 SOURCE_FROM 以伪装历史覆盖；源 PG 保留策略改变后需复核。普通同步的历史更正回扫延迟、源删除不自动推断、时区及归档一致性必须确认。

## 4. 兼容门禁（不得把现有快照视为已经通过）

旧版本数据格式的限制：历史同步时 trim(request_id)，NULL 与空字符串合并；以 (site,source_id) 去重且没有推断源删除；other 截断/脏 JSON/字符串数字等可能与旧 PG JSON cast 不同；极端历史字段规范化、重复物理行和用户归属修订可能产生差异。旧 SQL 的 NULL request_id 错误数与空串不同，已丢失的区别不能从旧 rank-state 恢复；本版保存原始身份并要求历史重放，详见 §6。必须用隔离 PG 对照确认这些条件；不满足时不能上线，需要另做原始语义字段或专用状态补建。核实所有可信站点共享用户 ID 命名空间；其他站点可能存在相同数值 ID，不能仅为了与旧接口一致就扩大权限。确认历史留存上下界、旧接口时区、请求修正、水位及分页时的快照变更。对于源未来时间异常行，旧 all 无结束条件与当前快照有差异，也需核对。

可在隔离 PG 做只读诊断（须按范围及资源预算分日，避免对生产做无界扫描）：
```sql
SELECT count(*) FILTER (WHERE request_id IS NULL) AS null_ids,
       count(*) FILTER (WHERE request_id ~ '^\\s|\\s$') AS whitespace_ids,
       count(*) FILTER (WHERE length(other)>65536) AS truncated_other
FROM logs WHERE type IN (2,5) AND created_at >= :start AND created_at < :end;
```
正则只是初筛，不覆盖所有 Go Unicode trim 情形；最终以逐字段对账为准。

## 5. 验收与切换

1. 使用原 New API 鉴权测试账号，在镜像站分别请求旧入口与 analytics-site 新入口（保持 New-Api-User、Authorization/session，不把真实凭证写入仓库或诊断日志）。
2. 对固定已结束自然日、滚动跨日、custom 秒边界、all、limit=0、分页、include_models、token_id=0、跨分组、跨站 request_id、重试、历史修订逐字段比对。金额和浮点按原精度容差；整数精确；并列名次以集合比较。还需验证禁用账号、错误身份、伪造用户、跨站授权、缓存隔离、Redis失效、并发、取消、历史导入、1C1GiB和既有IO硬限制。先用少量真实大用户，再扩大样本。鉴权额外 /api/user/self 的状态码/限流行为也需与老接口测试，原 auth 失败的 JSON 语义保留，新增不可用/资源失败使用明确错误。
3. 若所有门禁通过并单独批准上线，在镜像虚拟主机使用 deploy/nginx-self-ranking.example.conf 验证 nginx -t，reload；同一域名的旧路径只进新服务，其他路径不变，不能保留可绕过的公网 New API 直连地址。确保原 session cookie 和访问令牌头不被日志或缓存保存，不允许 Nginx 错误回退或共享响应缓存。
4. 回滚仅在人工授权下恢复旧路由配置；不要自动回 PG。此提交不修改生产 Nginx、不合并、不重新导入。

`TestSelfRankingLegacyParams` 等为 Go 合成回归。P1 CI 的隔离 Redis HTTP 测试验证实际缓存分页、认证先于缓存、跨用户；Go 构建和镜像 CI 需实际通过后才算验收。未承诺真实数据性能。

### 单日真实镜像对照工具

在隔离测试机通过环境变量注入测试账号的 `ANALYTICS_COMPARE_USER_ID`、`ANALYTICS_COMPARE_AUTHORIZATION`（完整 Authorization 值）或 `ANALYTICS_COMPARE_COOKIE`（完整 session Cookie）；不要将真实凭证提交仓库或命令参数。保留旧镜像站的直连私网地址作为对照，使用：

```bash
python3 analytics-site/qa/self-ranking-compare.py --ack isolated-test \\
  --old http://new-api-mirror:3000 --new http://analytics-site:3004 \\
  --date 2026-10-01 --page-size 50 > self-ranking-compare.jsonl
```

工具比较 token（含/不含模型明细）、group、model 的不限条数及全部分页，精确比较整数和字段结构，浮点使用小容差，并列名次按分组集合对账；报告仅输出通过/失败、差异字段类别、行数和耗时，不包含账号 ID、请求凭证或客户日志。固定日期须实际已经完整同步且源数据不变化。该工具不连接生产数据库、不修改源站，也不自动切换流量。

## 6. 原始请求身份与跨站重试安全修订

新同步的 type 2/5 日志在既有 detail 内保存生成的 `_self_rank_id_kind`（exact/null/raw）与仅在 trim 改变时保存的原始 ID。事实文件 schema 不变；新生成的日级排行状态 `state-v2-*` 增加 legacy_known/id/site，兼容旧管理端统计。对外 self 专用计算严格区分 PG NULL、空串、带空白非空 ID；NULL 错误仅计入请求分母，不计直接错误或最终失败（旧 SQL 语义）。缓存命名升级 self-ranking:v2，旧结果不会误命中。旧 state 文件继续供管理员排行；self 回退事实检查原始身份来源，如果窗口内 type 2/5 行缺少 provenance 则拒绝，必须先按日期在镜像执行源历史重放。重放生成新 row hash 和原始身份信息，旧快照文件不覆盖；仅重建预聚合不能恢复丢失的原始值。源已清理的旧记录无法自动补齐，需要原始备份或单独的数据核验决策。回放会重读该范围并增加临时写入及存储占用，先选一个真实账期测试，不能保证既有历史无需重放。

全窗口成功匹配只允许可信来源；其他站点的成功若会改变目标用户的失败分类，拒绝整个结果，不直接当作成功，也不静默改成失败。若同一请求已有可信成功，其他站点匹配不影响分类。只有证实同一用户身份及请求命名空间的来源才能加入可信列表。仍需真实 PG 对照、来源认证、历史留存/删除及其余字段精度验证；不能仅凭本修订宣称可生产上线。旧状态与新状态的管理端合并使用按列名读取；新增状态在构建时读取 detail 提取 provenance，可能增加写入成本，需要原资源约束下的真实压测。


## 7. 旧数据完整性检查与历史修复

在隔离镜像站，暂停普通同步并等待当前任务结束，在「数据源与同步 → 历史批量导入」选择一个完整账期（北京时间，起始日含、截止日不含，最多 365 天），点击「检查原始 ID」。此入口固定快照，经已有 QueryJobs/Store 单计算槽和日常资源预算逐日、分桶扫描最新 common 事实修订，只统计 type 2/5。未知原始 ID 与 PG NULL、空串、带空白 ID 明确区分；不按用户过滤，也不按物理文件行或预聚合组数计数。返回每日和合计有效行数/缺失数、已覆盖标记、快照及 identity_complete。未覆盖日期即使零缺失也不能通过。

可选 PG 核对通过既有只读连接按物理主键每批最多 256 条查询窄身份字段，全窗口最多 10,000 条缺失记录。匹配仅表示同一 id/site/source_id/日期时间/type 当前仍存在，非完整重放承诺；未匹配不等于已经删除（归档、身份或时间更正也可能导致不匹配），超限未核对仍未知。不会打印原始请求 ID、用户或日志内容。PG 错误时任务失败，可关闭 PG 核对后重试。任务最长 10 分钟，可取消；大账期超预算应分日检查，不会伪造通过结果。管理员认证和现有查询等待者租约生效，执行期间维护标记阻止普通同步、历史导入、恢复同步及预聚合重建。此检查不写入快照或源数据库。

修复复用「开始批量导入/从头重新导入」，先确认维护窗口、停止业务写入，保持普通同步暂停、使用现有资源预算和持久化断点。旧行因 provenance 变化形成新的 row hash/revision；当前快照精确选择最新修订，变更日的排行及经营总览随原有导入流程重建，self 缓存因文件指纹变化而失效。旧快照仍保留。不要为使检查通过而删除无法匹配的旧行或伪造 NULL；需要从真实 PG 原始备份恢复后再重放。仅补建预聚合不能恢复旧请求身份。历史批量导入沿用现有行为（应用层 I/O 限速旁路，宿主硬限速与资源预算仍生效），不要在正常营业高峰直接运行。

完成导入后对**同一账期和新快照**再次检查。页面结果随日期/快照变化标记过期。identity_complete 仅表示声明覆盖范围内的原始身份完整，不等于 PG 行数、账单金额、跨站授权或其他字段均正确；接口的 cutover_ready 始终为 false，不自动认证生产切流。继续使用原对照脚本验证整个固定账期：全账期使用 limit=0 精确对照，分页只允许单个自然日，因此默认检查账期第一天的全部分页，也可重复指定 --page-date 选取账期内最多 31 天。新接口快照在全部分页和 scope 之间必须保持不变，变动即失败：

```bash
python3 analytics-site/qa/self-ranking-compare.py --ack isolated-test \
  --old http://new-api-mirror:3000 --new http://analytics-site:3004 \
  --from-date 2026-10-01 --to-date 2026-11-01 --page-size 50 \
  --page-date 2026-10-01 --page-date 2026-10-31
```

旧的 --date 单日参数继续支持。对照使用相同测试账号的环境变量凭证；不要在 Portal 输入或保存客户凭证。真实数据对账、可信站点和留存检查、7/30 天性能压测及 Nginx 人工审批仍是独立门禁。任何失败都不得切流。
