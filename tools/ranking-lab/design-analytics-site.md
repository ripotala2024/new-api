# Analytics Site 旁路日志与分析服务设计（V1.1 · 架构已确认，隔离测试版 P1–P4 实施获批）

- 日期：2026-11-27
- 决策状态：用户已确认九项架构决策及完整日志迁移、可配置同步周期，并正式确认 4 MB/s、analytics-site 1 CPU/1GiB（Redis 独立核算）、应用层可调限速 + 宿主支持时启用硬限速；P1A/P1B 已批准；P2 及后续实施、上线或旧接口下线仍未批准。
- V1.1 修订：2026-11-27，基于 V1.0 提交 4414ce8a3e3a71134b82643c24870fbc223c7a1d，仅落实三项补充决策及关联参数、验收口径。
- 实施授权：2026-11-27，用户批准先记录决策再启动 P1A（离线实验增强）和 P1B（Go 工程基础）。保持 PR #15 Draft、同一分支，不修改 main、不合并、不连接生产、不实现在线 API/Portal。实际规模、低资源与 Redis 验收不得用合成结果替代。P2+ 单独审批。未定 IOPS、Redis 配额及认证等参数保持候选状态。
- 实施授权扩展：2026-11-27，用户明确要求继续开发完整 Portal 和功能，形成独立可部署的隔离镜像站测试版；批准 P2/P3/P4 实施及隔离集成验证，不再等待逐阶段审批。仍禁止修改 main、合并 PR、连接生产、关闭旧路由或发布生产镜像。P1 真实规模/性能及安全、统计/功能 parity 仍是生产切换门禁；缺少镜像数据时先实现可验证功能并列明未验收项。测试版 PG 连接必须显式启用且只读，管理员鉴权必需；不假定生产可用。
- 基线：PR #15（原 #12），feat/ranking-duckdb-lab，审查 HEAD cdf1d244b3bd04093be59aaff1de27edee1e5b85。
- 本次仅文档；不修改 main、不合并 PR、不实现在线 API/Portal、不连接生产 PG。
- 本文覆盖 Phase 3 后的正式服务设计；历史实验及原设计 §13 保留为验证基线。与原讨论不同的 Redis、Parquet、单 PG、时区和资源约束，以本文为准。

## 1. 正式决策记录（ADR）

| ID | 决策 | 理由与影响 |
|---|---|---|
| A01 | analytics-site，仓内独立 Go 服务 | 通用日志与分析中心，与 ops-site 平级 |
| A02 | Parquet 为主要持久化格式，DuckDB 嵌入式计算 | 不可变分区、快照复用、归档；DuckDB 工作库/索引只作可重建辅助，不是唯一事实来源 |
| A03 | Pull、300 秒修正、历史回扫，预留 CDC | 低耦合；必须披露有限回扫不能保证任意历史修正 |
| A04 | Redis 第一版必须部署/配置 | 结果/共享窗口缓存、预热、查询上下文与并发合并；不可作为唯一事实或发布指针 |
| A05 | 管理端统计卡片、五维排行、同步运维，加完整日志页迁移 | 以现有 classic/default 的实际功能为验收基线；自助日志及其他客户端为最终旧接口退役门禁 |
| A06 | 仅一个 PostgreSQL 数据源 | 不引入多数据源配置/分布式同步；仍保留原日志的 site/source_id 语义 |
| A07 | Asia/Shanghai 自然日 | epoch 秒持久化，窗口左闭右开，旧闭区间适配；UTC 实验需重验 |
| A08 | 独立可配置保留及历史分区归档 | 与 PG 生命周期解耦，但尊重授权删除及保留政策 |
| A09 | 离线实验和 Go 基础并行，分阶段门禁 | 规模、正确性、资源验证先于在线实现/切换 |
| A10 | 日志查询全面迁移，最终关闭旧重型查询路径 | 不仅隐藏菜单；写日志、业务扣费、用量修正、归档接收不迁移 |
| A11 | 后台可调同步间隔，默认 120 秒，可设 180 秒 | 修正窗口仍默认 300 秒；上轮未结束不堆积，不漏游标 |
| A12 | analytics-site 容器以 1 vCPU / 1 GiB 为硬部署预算和验收条件，Redis 独立核算 | 资源不足优先延迟任务和显式降级，不静默增配、近似或回退 PG；Redis 仍为必需依赖 |
| A13 | 同步磁盘读写合计默认 4 MB/s（4,000,000 B/s），后台可调吞吐/IOPS | 以字节为单位存储，明确 MB/s 与 Mbps 区别；应用层软预算须经实测 |
| A14 | 应用层可调限速必需，宿主支持时启用硬限速 | 硬限制不可用不单独构成上线阻塞；必须明确标记仅软限速、告警并纳入验收风险评估；不豁免其他生产门禁 |

**补充决策已确认**：4 MB/s = 4,000,000 B/s（32 Mbit/s，十进制 MB），是后台同步读写合计的默认应用层软预算，而非每方向各 4 MB/s；analytics-site 的 1C1GiB 不包含独立 Redis 资源；应用层可调限速必需，支持的宿主同时启用硬限速。以上三项不再列为待决策。

**尚待确认/实测**：应用层 I/O 操作预算暂建议合计 100 ops/s（非已批准数值，非物理 IOPS 保证）；物理 IOPS 限额、读写分配及宿主/存储实际支持能力待验证。Redis 独立配额、保留天数、权限接入方式、历史回扫 SLA、冷查询目标/分页上限仍待测试/确认；不得假定为最终生产参数。

## 2. 证据与边界

[Phase 2 §13](design-phase2.md#13-phase-3-决策增量刷新热数据和-portal-前置验证) 与 [README](README.md) 记载 G1/G2/H1/H2/H3 语义 PASS，30 项测试通过。真实分享包仅 44,299 事件/44,296 请求事实，约一天；G1 510/1186 ms，G2 346.8/570.6 ms，DuckDB native 109/133 ms 与 day Parquet 119/121 ms（hot/connection-cold，各一次、单线程、未清 OS page cache）。正式业务字段差异 0，5 个诊断字段差异单列 225 项。H1 真实仅一轮，H2/H3 模拟。以上是仓库记录，未在本轮重跑或重新获取原始结果包；不能据此承诺 7d/30d/8M、120 秒刷新或 1GiB。

代码基线：phase3_incremental.py 在内存中每轮全量构造 DailyRollup；完整 UTC 日查询未实现真实权限/交叉过滤；phase3_real.py 的 events.jsonl/state.json 分别 replace，进程崩溃可能不一致；phase3_h3.py 是简化缓存/卡片模拟；ranking_lab.py 的 SQL 参考有正式缓存 Token、original_quota、窗口 first_success_at/error_attempts 语义，不能用简化模拟替代。model/log.go 的 Log 没有通用 updated_at，本站 source_id=0；model/log_usage_reconciliation.go 对旧记录原位更新。以上是下一阶段强制补齐项。

## 3. 架构及工程边界

```mermaid
flowchart TD
    B[New API 交易/计费/日志写入] --> PG[(单 PostgreSQL)]
    PG -->|只读短事务/限速| S[Sync Engine]
    subgraph AS[analytics-site 单 Go 进程]
      S --> F[规范化/去重/请求身份/变更集]
      F --> D[Parquet 日志明细/详情]
      F --> R[Parquet 窄事实/热状态/日汇总]
      F --> M[维表与权限所需元数据]
      D --> V[Staging 校验/Manifest 发布]
      R --> V
      M --> V
      V --> Q[DuckDB Query Engine]
      Q <--> C[Cache/Single-flight/预热]
      Q --> A[Analytics API + Auth]
      C --> A
      A --> P[React + TS + Tailwind CSS Portal]
    end
    C <--> REDIS[(必需 Redis 独立服务)]
    V --> DISK[(独立 PVC/SSD)]
    V -.-> OBJ[(归档/备份对象存储)]
    P --> WEB[浏览器/未来 New API 与 Ops-site 入口]
```

PG 保持业务事实权威；Redis 不是数据权威。没有生产查询回退 PG 的隐式路径。服务故障不影响 New API 交易。仓库已有 log-site 为 ClickHouse/Metabase/Vector 多区域消费日志中心（见 log-site/README.md），不是本服务；本轮不替换、迁移或关闭它。

目录建议 analytics-site/{cmd/analytics-site,internal/{source,sync,fact,rollup,snapshot,query,cache,auth,api,server,observability,limits,export},web,deploy,docs,scripts,go.mod,Dockerfile,.env.example}。参考 ops-site 的 React/TS/Vite/Tailwind4、go:embed、多阶段镜像与独立 Go Module；DuckDB Go 原生驱动需验证 CGO/平台构建、ABI 和 amd64/arm64，不照搬 CGO_ENABLED=0。最终一个 Go 进程加必要原生运行库，无 Node/Python/DuckDB Server。Redis 单独部署。Lab Python 保持独立验证工具，Go 不调用它处理在线请求。

## 4. 完整日志页迁移与兼容验收

核对 router/api-router.go、controller/log.go、model/log.go、web/classic/src/hooks/usage-logs/useUsageLogsData.jsx、UsageLogsFilters.jsx/UsageLogsColumnDefs.jsx，以及 web/default/src/features/usage-logs/{api.ts,section-registry.tsx,types.ts}。default 注册 common/drawing/task/login；classic 有独立 usage-logs/mj-logs/task-logs/login-logs 组件。以下清单按现有能力取并集，细节以实施前锁定的源码、接口样本、截图和 golden tests 为准。

| 能力 | 当前路由/来源 | 目标与门禁 |
|---|---|---|
| 通用日志列表 | GET /api/log/、/self、/search、/self/search | 类型 0/all、1 充值、2 消费、3 管理、4 系统、5 错误、6 退款；独立 login，不把 type=7 重复计入；保留 admin/self 语义 |
| 查询条件 | GetAllLogs/GetUserLogs、两套 UI | 起止时间、类型、用户名、模型、令牌名、分组、渠道 ID、request_id、upstream_request_id、IP、流异常；用户名/模型精确或现有合法 LIKE 规则，其余按现有语义；self 强制 user_id |
| 列表/详情 | UsageLogsColumnDefs、useUsageLogsData、default usage-logs types | 时间、渠道/名称、用户、令牌、分组、类型、请求/实际模型、用时/首字、输入输出、缓存读取/创建及 5m/1h、费用、IP、重试、内容；展开/复制/列选择、费用显示模式、流式状态、请求转换、上游 ID、倍率/按次/分层/订阅计费、参数覆盖、客户端信息、支付/操作审计及关联详情；原有敏感字段权限不得放宽 |
| 卡片 | GET /api/log/stat、/self/stat | 消耗、RPM/TPM、访问成功/失败/未知、流异常、耗时/首字均值/最小/最大、P50/P95/P99、直方图、错误码 TopN；保持各指标独立过滤规则 |
| 下钻 | /stat/error_detail、/stat/error_detail/logs 及 self 对应 | 错误码/stream_error -> IP -> 逐条错误日志，绑定同一 snapshot/原筛选 |
| 关联信息 | /api/user/:id、/api/log/channel_affinity_usage_cache | 用户详情按权限展示；实时亲和缓存统计等非日志数据经授权业务接口或同步维表，不触发重型日志 PG 查询，不伪装为快照值 |
| 导出 | /api/log/export | 现有 24 列 CSV 及顺序、金额/币种/实际模型/缓存/分项费用/倍率、Anthropic token 语义、按次/分层计费留空、时间格式；UTF-8/BOM 等 golden 对照；统一完整筛选（原接口不支持的 upstream_request_id 标明新增兼容差异）；防 CSV 注入 |
| 排行 | /api/log/ranking、/ranking/export、/self/ranking | user/token/group/model/channel 五维、Token 模型明细、原排序/计算字段及导出 |
| 绘图日志 | /api/mj/、/self | 现有列表筛选、状态/失败原因、prompt/image/详情及权限 |
| 任务日志 | /api/task/、/self | 现有列表筛选、任务状态/详情、音频预览等现有交互及权限 |
| 登录日志 | /api/log/login、/login/self | 独立 login_logs；用户、登录方式、IP、时间、结果及详情；安全审计和字段权限 |
| 管理功能 | /usage_backfill/failed、/usage_backfill/reconcile、/usage_adjustment、DELETE /api/log/、/system-task/log-cleanup、POST /api/log/batch | 查询型诊断列入迁移清单；扣费、回填调账、业务源日志删除/归档接收留在 New API；若 Portal 需入口，单独审批并走授权业务 API，不直接写 PG |
| 程序调用方 | /usage_by_request_id、/token、Token Portal、Ops-site 等 | 审查实时计费/机器客户端与页面读 API 的区别。交易/即时查询不能擅自改为 120 秒陈旧分析；逐一确认契约与迁移/保留理由 |

普通用户的 self 数据权限、Token API 鉴权、脱敏与历史查询总数上限需核对 formatUserLogs 等现有逻辑。admin 首期实现，self/机器调用方完成兼容验证后才允许整体关闭旧页面和对应重型读取。现有绘图/任务、登录和日志/主库可能不同物理连接：实施前确认所需表/字段位于同一目标 PG 或同一 DB 可授权访问；如实际分库超出单源约束，记录阻塞，不偷偷增加第二数据源。逐表探明主键、更新方式（任务状态变化可能没有 created_at 变化）、外键和保留周期。不得承诺尚未复核的任务状态字段已实现。

**迁移步骤（以后单独审批）**：冻结兼容矩阵 -> 隔离环境逐字段/逐交互对照 -> 独立 Portal 灰度 -> 替换管理端入口 -> 替换 self/外部读客户端 -> 审计旧路由流量和 PG 查询 -> 禁用旧重型读路由/菜单（鉴权及兼容代理，禁止代理去 PG）-> 保留限时、明确人工审批的回滚开关。不能仅隐藏 UI，也不能强制迁移交易读路径。无默认回退生产 PG；回滚是否恢复旧读接口需独立授权和限流。日志源清理、保留和法定删除与旁路保留独立管理。

## 5. 增量同步

单 source 配置和每表 checkpoint；logs 用 (created_at,id) keyset，业务 epoch 秒；其他表用经验证的复合游标/更新时间，不能硬套 logs。连接只读账号、单 PG 连接/短 REPEATABLE READ READ ONLY 批事务、statement/lock timeout、批量上限、明确源截止/迟到保护。初始全量按日/页流式分批写 staging，再追赶变更；不用长期生产快照持有 xmin，不使用 OFFSET 或 SELECT *。首次导入一致性边界及历史补偿需实测；源库只能读，索引/CDC/变更表必须另行审批。

每轮：捕获源截止 -> 读取 > 已发布复合水位 的新增和 >= 水位时间-300s 的修正 -> 规范化 -> 内容 hash 比较 -> 仅真实变化生成 before/after -> 写候选 -> 计算脏桶 -> 校验 -> 提交 checkpoint+manifest -> 发布后预热。复合游标针对源 PG 物理行，事件身份针对源站，不能互替。规范化 origin_site：本站空 site 映射配置稳定 ID，source_id=0 使用原 log_id；归档 source_id>0 使用源站 site+source_id。正常请求以 (origin_site,request_id) 隔离，空 ID 用事件唯一键，含类型区分防字符串冲突。多个来源别名冲突需对账/隔离；单 PG 仍可能含归档多站数据。其他表用表类型+稳定主键避免碰撞。

修正窗口是 300 秒，不是同步周期。当前 Log 无通用 updated_at；以真实 payload hash 检测变化，不能凭合成 updated_at 认为可获取历史更新。日志用量回填：近期重读 + usage_backfill_status/已知修正回执候选 + 可配置低峰历史回扫/分区核对；原位修正/迟交事务/旧 created_at 新插入均需专门验证，可附加单调插入 ID 游标捕获迟到（须验证序列/提交顺序并留重读）；任务状态变更按其更新时间/状态回扫策略。旧事件移出修正窗后不保证即时发现；超过历史回扫范围的变更标记 coverage risk，完整 CDC/可靠变更记录另行决策。PG 例行清理不自动删除归档历史，合规删除需显式 tombstone 及缓存/备份处理；区分缺失、源清理和真正删除。

新增、修改（含归属、时间、request_id）、合法删除：撤销旧可加贡献，重算旧/新请求涉及日期与维度。状态布尔 OR 不可直接撤销，须从受影响请求事实重建。迟到的跨日成功可修正跨日窗口，但不得把报告结束之后的成功计入。每轮记录 scanned/inserted/changed/duplicate/late/deleted/affected_requests、checkpoint、耗时、源负载/限速和重读覆盖。无变化可沿用内容版本，但 freshness 水位/截止另有可持久化的单调发布记录，不能假称有新事件。

## 6. Parquet 物理模型和查询路径

| 逻辑关系 | 粒度/字段 |
|---|---|
| log_header | 事件键、源物理 id、created_at、day、type、user_id/name、token_id/name、group、model、channel、request/upstream ID、ip（授权列）、quota、token/缓存/耗时、stream/error/backfill、详情引用 |
| log_detail | 事件键+版本、content、经过字段白名单/脱敏的 other、计费/审计/重试详情；按权限读取，不盲目复制 API Key、Authorization、cookie、完整请求响应正文或 client_headers 等秘密 |
| drawing_fact/task_fact/login_fact | 独立表源键、时间、查询筛选和展示字段；宽详情独立，认证与数据生命周期一致 |
| event_fact | 分析窄事实，正式业务字段、原价/费用规则输入、cache read/create、frt_ms、stream_error、type/error code、请求身份 |
| request_fact / request_state | (site,request)；成功时间/必要有序状态、错误尝试、显式重试标记、维度关联与窗口边界信息 |
| daily_additive | 业务日、权限/筛选粒度、五维和统计卡片的可加指标，sum/count/min/max、固定桶 |
| daily_request_state | 业务日+请求身份+授权/筛选粒度+维度稳定键，精确合并；保留关联状态 |
| dimension_snapshot | 用户/渠道等必要非秘密维表、计费展示配置版本；名称历史/当前展示按现有规则 |
| source_checkpoint/manifest | 各表水位、版本、覆盖区间、校验、文件引用与 hash |

分区按 Asia/Shanghai 自然日（epoch 仍统一）；按时间有序行组、明细/窄事实分别列裁剪，热日用不可变微批文件+受限后台 compaction，历史已发布日文件不可变但可生成新版本。必要时针对 Request ID/IP 点查验证低内存 locator/bloom/分区统计，辅助索引可重建；不默认建大量常驻 ART 索引。不能每 120 秒复制完整 DuckDB/整个当天历史；修正采用小粒度分区重写或有版本的 delta/tombstone，读者必须精确消重；行组大小/压缩/合并阈值由 1GiB 测试选定。禁止直接 glob 读取正在写入的文件，Manifest 明确有效文件集合。

今天查询用 hot rollup+边界明细；完整自然日用 daily rollup；跨日用两端边界窄事实+中间完整日汇总；固定 1/7/30 天物化结果。按筛选/权限先过滤后聚合，普通五维单独 rollup 不能回答任意交叉条件；对不支持的组合使用精确细粒度汇总/边界事实及查询预算，无法满足时明确慢查询任务/范围限制，不静默扫 30 天原始宽日志或 PG。日志列表按时间、id 稳定 keyset，精确 count 可独立缓存/分段任务；复杂查询和深翻页不可无限占内存。

RequestState 精确合并，不相加 daily distinct；first_success_at 与报告窗口、全局错误尝试与维度局部统计按 ranking_lab.py/当前生产 SQL 对照；跨模型渠道重试需一致。NULL 忽略，AVG 分母与展示 COALESCE 区分；五维行请求数之和不必等于全局。统计卡片的 type、时间、用户/模型匹配规则不全等于排行过滤；如有意保留旧页面中卡片不受 request_id/IP 等条件影响，UI 明示并测试，不偷偷改变语义。P50/P95/P99 不能平均每日百分位；验证精确可合并分布/有界 spill；未支持字段标记 unavailable，不以 0 或近似代替。RPM/TPM 定锚 snapshot 的最近 60 秒，并明确非实时。

## 7. Snapshot / 校验 / 恢复

```mermaid
sequenceDiagram
  participant PG
  participant S as Sync
  participant M as Snapshot Manager
  participant Q as Query
  participant R as Redis
  S->>PG: 只读新增+修正分页
  PG-->>S: 固定边界事件
  S->>M: 构建 staging (N+1)
  Q->>M: pin N
  M-->>Q: 不可变 N 文件
  S->>M: 增量逐字段校验
  alt 校验成功
    M->>M: fsync files+manifest, atomic CURRENT
    M-->>S: N+1 active
    S->>R: 预热 N+1 固定窗口
    Q->>M: 新查询 pin N+1
  else 失败
    M-->>S: 保留 N 与已发布水位
  end
```

状态 BUILDING -> VALIDATING -> READY -> ACTIVE -> RETIRED -> GC；候选与现有文件完全隔离。manifest 示例（非真实值）：
```json
{"snapshot_id":"snp-18","parent_snapshot_id":"snp-17","schema_version":1,"statistics_rule_version":"ranking-v1","timezone":"Asia/Shanghai","source_checkpoints":{"logs":{"created_at":1795748400,"log_id":8000128}},"data_as_of":"2026-11-27T11:00:00+08:00","generated_at":"2026-11-27T11:00:12+08:00","coverage":{"start":"2026-10-28T00:00:00+08:00","history_reconciliation":"pending"},"partitions":[{"relation":"log_header","day":"2026-11-27","files":[{"path":"immutable/log_header/2026-11-27/v18.parquet","sha256":"<digest>","rows":100}]}],"validation_status":"PASS"}
```
持久化 Manifest 包含全部关系/文件/维表版本、校验和、行数、规则/配置、每表 checkpoint、coverage/status；CURRENT 是唯一 durable commit point，不由 Redis 发布。先写完整文件和校验、fsync 文件/目录，原子 rename 同一支持语义的文件系统，再更新进程视图；已发布水位与 manifest 同提交。单写者、进程锁、读者 pin/reference；跨 HTTP 页/导出有租约及最大期限，旧 manifest 和引用文件保留，GC 不能删除仍在读的分区。启动校验 CURRENT 与文件，不一致回退最近有效版本；未发布 staging 可重放/清理，绝不使用先前未提交游标。工作库可由 Parquet+manifest 重建。全量重建用独立 staging、限速、追赶后切换；不删 active。

Lab 每轮同时间全量重建/PG 对账；运行时每轮受影响分区/请求独立逐字段及不变量门禁（不使用同一错误算法自证），低峰 1/7/30 天对照、定期全量；发现差异拒绝候选并告警。规则更新单独重建/校验。旧版本继续服务；单 Pod 重启本身不保证零停机。

## 8. Redis 与 API/Portal 契约

Redis 是必需部署项，可用独立实例/现有 Redis 隔离命名空间、ACL、认证和 TLS；独立内存/连接配额、TTL、maxmemory 策略；缓存不能淘汰 durable metadata。Redis 仅存可重建结果、查询上下文/短租约及协同锁，持久化需求不作为正确性前提。Redis 失效时同步/本地快照不依赖它，查询路径进入显式 degraded：有限并发的当前已发布快照查询（如安全上下文可独立重建），否则 503；绝不默认缓存击穿或绕过权限；恢复后重建预热。授权校验始终独立于 Redis。可选很小的 L1，不取代 Redis。Redis 资源独立核算。

统一 Query Context = snapshot_id + 解析后的绝对 window + canonical filters + 服务端权限范围 hash + authz_version + rule_version + query/schema_version；缓存键再加入 bundle_type/sort/page/result shape。固定 today/7d/30d 的 Statistics Bundle 与 Ranking Bundle 预热（高频合法授权范围，不枚举全部用户）；刷新后新版本命名空间，保留仍被 pin 的旧版本缓存，TTL/预算回收。并发同键 single-flight（单 Go 进程内，Redis 锁若使用需带 owner token/租期/校验，不能替代发布锁）；失败释放，等待者取消不取消其他请求。超时限制/返回状态而非错误数据。预热必须分优先级，不能饿死同步和交互请求；可复用已验证未变化历史结果，但窗口截至时点变化不能误用旧缓存。回退旧 snapshot 必须显式整体切换，不混用两个版本；固定 query_id 不静默切换。

API 独立 /api/analytics/v1，以下为设计，不实现：
| 方法/路径 | 契约 |
|---|---|
| GET /snapshots/current | snapshot_id、source/coverage、data_as_of、generated_at、lag、status、rule |
| POST /queries | preset/custom [start,end_exclusive)、filters、latest/pinned；返回 query_id/window/snapshot/authz/规则/expiry |
| GET /queries/:id/statistics | 同版本统计字段、单位、可用性 |
| GET /queries/:id/rankings[/:dimension] | 五维 Bundle 或稳定分页；token-models/排行导出 |
| GET /queries/:id/logs/:category | common/drawing/task/login；游标、page_size、total/total_status、固定版本 |
| GET /queries/:id/logs/:category/:event_key | 同版本详情与授权字段 |
| GET /queries/:id/errors/:code[/ips/:ip/logs] | 同版本错误码/IP 下钻 |
| POST /queries/:id/exports | 有界异步/流式导出，任务状态、过期下载与取消，拒绝无授权下载 |
| GET /sources/status、/sync/runs、/snapshots | 运行与校验状态 |
| GET/PUT /admin/settings、POST /admin/sync、/admin/rebuild、/admin/rollback | 高权限、审计、校验参数、并发锁；不操作 PG 写入 |
| GET /healthz、/readyz、/metrics | liveness 与 freshness/依赖状态分开 |

响应统一 snapshot_id、query_id、window、data_as_of、generated_at、freshness、schema/rule/authz 版本；data_as_of 表示已成功覆盖的源截止，不等同最新事件时间；修正回扫覆盖及滞后独立呈现。错误码包括 SNAPSHOT_EXPIRED、AUTH_SCOPE_CHANGED、QUERY_BUDGET_EXCEEDED、CACHE_UNAVAILABLE、DATA_STALE；返回可重试性。排行 quota DESC + 原稳定维度 keys；日志 admin 原 created_at DESC,id DESC，self 原 id DESC/展示 ID 规则需兼容；游标绑定版本、授权、过滤和 sort key，保留原跳页能力时用受预算的 cursor/页锚点，不静默 OFFSET 大扫描；精确 count/分段加载状态明确。导出流式分块或磁盘暂存，不累积全量 rows []，设置文件容量/并发/时间/有效期。导出期间 pin snapshot；授权撤销后不能下载旧结果。

Portal：经营总览、分类排行、日志查询（四个分类）、数据源（单 PG 配置及连通性）、同步管理、Snapshot、系统设置。Tailwind CSS 4 + React/TS/Vite，PC/移动端适配；统一筛选、排序、列选择、详情弹窗、复制、CSV/导出任务、错误码下钻；显示数据截至时间、生成时间、滞后/刷新状态、手动刷新、当前快照。管理端及未来 self 的真实权限由服务端先于聚合/详情施加；请求不接受客户端声明的角色/用户权限。身份认证复用方案待确认，优先评估现有可信 SSO/签名短期身份票据，避免保存用户密码或原始 token；权限变更强制失效 query/context/cache，最小字段/行授权。日志可能含 IP/审计/密钥等敏感内容，TLS、存储/备份加密、输出脱敏、访问审计、下载授权及保留期限必须设计，不把真实明文日志提交 Git。

## 9. 1C1GiB 运行与 I/O 预算

低资源是验收约束，不是已验证结论。DuckDB buffer memory_limit 不是进程 RSS 限制（native 聚合状态、Go heap、页缓存也占 cgroup）。第一版在 analytics-site 专属 1 CPU/1GiB cgroup 下测；Redis 必需、独立限额及监控，不计入 analytics-site 的 1C1GiB（不得将此解释为整个部署只占 1C1GiB）。初始建议 threads=1、GOMAXPROCS=1、DuckDB memory_limit=400MB（按实测在约 300–500MB 调整）、GOMEMLIMIT=160MiB（软目标）、小 L1 <=16MiB、单个共享 DuckDB 实例与有界重任务队列（同步/冷查询/导出/compaction 共同预算），重任务并发 1。热 Redis 查询及状态请求不等待重任务；冷查询按 chunk/短任务让出调度，长查询显式排队/取消。保证旧 snapshot 逻辑可读不等于冷查询在单核下不排队。流式 PG 批次起步 500–2000 行或字节上限先到、禁止无界 Go slice；局部 rollup、增量文件、分区裁剪；必要时 spill 到受限 PVC，不在内存盘溢写。监控 cgroup memory.current/peak/events 与 RSS、Go heap/native、页缓存、CPU throttling，达到预警降并发/批次、停止低优先级任务；OOM 不作为正常控制机制。

### 9.1 后台可调整配置（初始值候选）

| 配置 | 默认/边界 |
|---|---|
| sync.interval_seconds | 120；可配置 180，建议允许 60–3600，修改下轮生效 |
| sync.correction_window_seconds | 300，可配且不能小于已批准最小覆盖 |
| sync.history_scan_schedule/range | 低峰、分区限额；具体范围待验证 |
| sync.io_budget_bytes_per_sec | 4000000（已确认默认值：4 MB/s，同步读写合计；后台可调，UI 明确单位） |
| sync.io_limit_mode | 应用层软限速必需；宿主支持时同时启用硬限速，展示实际生效状态 |
| sync.io_budget_ops_per_sec | 建议 100 合计应用 I/O 操作/s，需用户确认并测；不冒充物理 IOPS |
| sync.pg_read_bytes_per_sec / pg_rows_per_sec | 独立 PG 拉取/行速率可配，与本地磁盘吞吐不混用；默认由压测选定 |
| sync.batch_rows / batch_bytes | 1000 行起步及字节上限；动态缩小 |
| disk.min_free_bytes / spill.max_bytes | 部署时依据 PVC 配置，明确上限；低水位停写并告警 |
| maintenance.backfill/compaction/export budgets | 独立优先级、共用全局 I/O/CPU 预算，低峰运行 |

后台配置需管理员权限、值域校验、版本化/持久化、操作审计、显示 desired/effective、下轮生效与失败回退；不允许通过后台越过宿主硬限制或自动增配。同步限速覆盖导入、重读、staging、rollup、压缩、恢复等实际后台工作，初始回填不能无限速；对外查询/导出可有独立预算，但必须受整体容器资源上限和负载保护。

### 9.2 两级 I/O 限制

1. 应用层 token bucket（bytes/s + ops/s，有限 burst），按批次读取/写入和工作量估计节流，采样进程/cgroup io.stat、延迟/队列与磁盘空间动态收缩；PG 拉取节流、事务间休眠、超时和单并发独立执行，不在 PG 事务内长时间睡眠。Go 对 DuckDB 内部 I/O、page cache、mmap、内核 writeback、spill 的可控性有限，应用层是软预算，不能宣称准确硬物理 IOPS/吞吐。
2. 部署层硬限制（宿主支持时启用）：Linux cgroup v2 io.max 针对块设备 major:minor，rbps/wbps/riops/wiops 分读写设值，允许短暂 burst；Docker/runtime 支持时使用对应设备限额；Kubernetes 标准 resources CPU/memory/ephemeral-storage 并不提供通用 IOPS/BPS 声明，需要节点运行时/CSI/受控宿主配置，实测 PVC 支持情况。硬上限针对设备和整个容器（包括查询），不是精准区分同步线程；默认总预算 4,000,000 B/s；可分配读/写预算使二者合计不超标，或用支持总限额的后端，不能两个方向都设 4,000,000 B/s 再声称总量相同。读写比例由实测选定；宿主硬限制影响全容器（包括查询），与同步任务应用层预算分别记录。后台显示 configured/applied/unsupported；宿主无硬限速能力时采用已确认的应用层软限速并告警，不以硬限速缺失单独阻断上线；必须实测同步 I/O、PG 影响及积压，不能宣称具备物理硬保证，生产切换仍需独立审批。禁止给业务容器 privileged 或任意宿主 cgroup 写权限来实现后台修改；硬限额变更走受控部署/节点管理器与审计。
3. PG 服务器自身磁盘 IOPS 不能由 analytics-site 本地 io.max 保证。通过只读、索引/时间范围、单连接、批量/速率、PG 查询超时、低峰历史扫描、监控 shared read/temp/等待及主站延迟保护 PG；对 PG 节点硬 I/O 限制需 DBA 独立审批，不限制整个生产 PG 容器。

按已确认默认 4 MB/s（4,000,000 B/s），120 秒合计理论 I/O 预算 480 MB，180 秒 720 MB（持续满速的名义预算，未计 burst/协议/CPU/读写放大），不能直接换算有效日志行数或承诺实际刷新吞吐。详细日志比窄投影宽得多，测 bytes/row、写放大、峰值新增、积压斜率与压缩 CPU 后确认是否能按期刷新；若持续追不上，显示 stale/backlog，降低 compaction/预热/冷查询占用，允许错峰初始导入和调整周期/限额（需批准），禁止丢日志或暗中突破预算。1C1GiB 下不保证 30d 任意条件秒级、精准分位和大型导出同时执行。

参考官方文档（核查后仍需部署实测）：
- DuckDB OOM/内存与线程：https://duckdb.org/docs/current/guides/performance/oom
- DuckDB 内存配置：https://duckdb.org/docs/current/configuration/pragmas
- Parquet row groups：https://duckdb.org/docs/stable/data/parquet/tips
- Linux io.max：https://docs.kernel.org/6.6/admin-guide/cgroup-v2.html
- Kubernetes resources：https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/

## 10. 部署、恢复、监控

独立镜像、单写者、单副本 StatefulSet/RWO PVC；Docker compose 本地验证，K8s 独立资源 requests/limits（cpu=1,memory=1Gi，按部署政策设 requests，禁止自动扩容写者）、Recreate/确保旧写者退出、非 root、只读根文件系统、秘密由 Secret/env 注入、网络只许 PG/Redis/授权入口。运行时数据路径独立：data/immutable、manifests、CURRENT、staging、work、spill、exports；PVC/临时文件限额、租约与 GC；日志/监控不记录凭据/详情内容。Redis 单独配置/限额、不得和生产计费缓存无隔离混用。外部对象存储用于不可变归档/备份，未完成可访问性验证前不删除本地有效文件。备份 manifest+所有引用数据+水位+脱敏配置，校验和与恢复演练；历史 PG 清理后旁路可能成为唯一副本。镜像/规则回滚验证 schema 兼容，不写坏新格式；不兼容则回退已验证快照并重放。

| 失败 | 行为 |
|---|---|
| PG 不可达/超时/限速积压 | 保持旧版本、水位不推进，退避、显示 lag/coverage |
| 候选写失败/校验差异/强杀 | 拒绝发布，恢复 CURRENT，隔离 staging、幂等重放 |
| 切换前/后崩溃 | 以 durable CURRENT/manifest 为准，完整校验；不得仅恢复两份独立状态文件 |
| 历史修正窗口外 | 调度历史核对，标记 coverage risk，不假称已同步 |
| Redis 断连/淘汰/锁超时 | 限量精确查询或 503，维持数据正确/不击穿/不回退 PG |
| 资源超限/OOM 风险 | 取消/暂停低优先级任务，短批次，保持旧快照，报警 |
| 磁盘不足/IO 限制不可用 | 停写、暂停压缩/导出，保留仍被引用版本，明确软/硬状态 |
| 查询/导出超时、snapshot 过期 | 返回预算/过期错误，取消并释放引用，禁止混版本 |
| 授权撤销 | 立即拒绝旧查询/缓存/导出 |
| 分区损坏/备份丢失 | 回退完整快照，恢复归档或重新导入；缺失覆盖告警 |

指标：source cursor/coverage/lag、各表 rows/scanned/changed/dedup/late、sync duration/backlog/skip、affected request/dirty partitions、publish failure/reconcile diff、query p50/p95/p99、Redis latency/hit/miss/eviction/flight、queue wait/timeout、RSS/cgroup memory/current/peak/events、cpu throttling、spill/IO bytes/IOPS/节流时长、PG 查询耗时/读取/压力、磁盘空间、快照 age、归档及备份恢复状态。阈值初始候选：lag 连续超过 2 个周期预警、超过 5 个周期严重；任意正式字段差异立即拒绝发布；OOM/磁盘低水位/硬限速失效/连续失败立即告警。状态正常/刷新中/延迟/异常；liveness 不因源断连而杀进程，readiness 分析服务有可用快照且权限安全、Redis 异常明确降级。

## 11. 实施与验收门禁（P1–P4 隔离测试版获批，生产切换待审批）

```mermaid
flowchart TD
    P0[文档确认与待定参数] --> L[Lab 规模/语义/低资源实验]
    P0 --> G[Go 基础/驱动/镜像隔离构建]
    L --> P2[增量同步+Parquet+Manifest]
    G --> P2
    P2 --> P3[明细/统计/排行查询+Redis]
    P3 --> P4[管理 Portal+兼容矩阵]
    P4 --> P5[隔离试运行/压力/恢复/安全]
    P5 --> P6[另行审批自助/客户端迁移与旧读接口退役]
```

- P0：本次正式文档已确认 I/O 单位/默认预算、资源范围和两级限速策略；认证、保留与迁移清单及 IOPS 等未决参数按 §12 确认。P1A Lab 与 P1B Go 基础已获批并行；不得提前接生产。旧 §13 的生产门禁仍有效。
- P1A：7d/30d/接近8M 真实不可变快照；缺失标 NOT_RUN；同机/同窗 PG reference、完整窄/宽字段、native/Parquet、profile、RSS/CPU/IO/spill/row-group/实际裁剪；analytics-site 1C1GiB（Redis 独立）、1 thread、默认 4 MB/s（读写合计）应用层限速及宿主支持时的硬限速、IOPS 实测，冷/热/并发/峰值；低/高限速值仅作为可配置性和敏感性对照；多轮真实增量、晚到旧日期、旧用量原位修正、同秒不同 id、延迟提交、缺失 request_id、跨站 ID、跨模型/日、China midnight、任务状态、权限筛选、删除/源清理；每轮 PG/全量 golden 逐字段比较，包含正式日志/卡片/五维/Token 模型/导出。纠正模拟器全量重算、两文件崩溃窗口、UTC/过滤限制；保留 Python 对账器和合成夹具，不把合成结果充当真实性能。所有真实导出脱敏、不进 Git。
- P1B：独立 Go module/CGO 镜像、驱动版本、Parquet reader/writer、Redis 接口骨架、资源采样与限速能力实验；不实现在线 API/Portal 或业务集成，本阶段已获批。
- P2：隔离镜像 PG/Parquet 增量、每表 checkpoint、staging/manifest、实际进程 kill/restart、恢复/重建/校验、部分日和热分片；证明非每轮全量历史。
- P3：精确共享 Bundle、Redis 实际部署/TTL/ACL/故障/单飞、权限、日志查询/深分页/CSV 流式。Go 与 Python/PG golden 交叉验证。固定窗口预热 vs 在线冷查、后台 I/O 与前台并发，不能无限缓存或近似去重。
- P4：管理 Portal Tailwind、四类日志+统计+排行+详情+导出+运维，逐项 UI/接口 golden 对照、权限/脱敏/移动端测试；自助/调用方迁移计划与未覆盖项。
- P5：隔离环境持续运行建议至少 24h 含峰值/历史回扫/导出/Redis 故障/进程重启；analytics-site 1 CPU/1GiB（Redis 独立核算）无 OOM，默认 4 MB/s 合计同步软预算及宿主支持时硬限速的实际生效、磁盘/PG 压力与限额证据，增量 P95 目标 < 周期且留校验/预热时间（120秒建议<=90秒、180秒建议<=135秒），无持续积压；缓存命中建议 P95<=50ms（实际网络另计），冷查询 1/7/30 天目标按低资源/IO 结果重新确认，不将旧 4C8G 秒级目标当承诺。正式业务字段差异 0、无生产 PG 重型读回退，I/O 实测与批准的 4 MB/s 默认预算、后台调参、已支持的硬限制一致；分别报告应用层预算与物理吞吐/IOPS，宿主不支持硬限速时明确标记和告警，不把软限制当物理硬限制。查询预算失败必须显式返回，不算性能通过。
- P6：生产只读同步、灰度、完整自助/机器消费者审计、切换/下线与回滚独立审批，不在本 PR 设计文档阶段实施。

## 12. 待确认事项和阻塞

1. IOPS 默认值与读写分配、宿主/存储硬限速支持及具体设备映射待实测；同步吞吐默认 4 MB/s（读写合计）、应用层可调 + 宿主支持时硬限速已确认，不再重复审批。
2. Redis 独立配额与复用现有 Redis 的方式；analytics-site 1C1GiB、Redis 独立核算已确认。
3. 实际单 PG 是否包含 logs/login_logs/绘图/任务/维表及回填凭证数据；跨库则需要用户确认范围/来源策略。
4. 认证/SSO、普通用户日志及 API 兼容退役顺序、历史保留天数、归档/敏感字段清理与历史回扫覆盖 SLA。
5. 生产真实规模与低资源数据缺失、旧修改捕获不完备、当前完整日志/卡片语义尚未对账；不能把本文件当作实现或性能验收。

V1.0 已在原实验文档中增加入口；V1.1 仅更新本设计的已确认决策及相关参数，无代码修改或新性能证据，无需运行代码测试。P1A/P1B 已获批启动；P2 及后续阶段执行仍需批准；本 PR 保持 Draft，main 不变。

### 本轮授权说明

上文历史 P1 授权的 P2+ 待审批状态已由本次明确授权更新：P2、P3、P4 可用于隔离测试版实现与验证；P5 实际镜像站验证需明确测试环境与凭据，P6 生产切换仍不得执行。各阶段正确性门禁不因并行开发而放宽。允许先交付标记为测试版的完整功能路径，并以真实镜像补齐验证和性能优化。
