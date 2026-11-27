# Analytics Site 独立镜像测试版

此分支只供隔离镜像站调试，不可连接生产 PG，不替换 New API 路由，不执行生产迁移。PG 是单一显式数据源，所有 Portal 查询只读 Parquet/DuckDB；Redis 为必需独立组件。当前角色只有独立管理员。镜像测试版完整主要操作路径已实现，尚未完成生产规模、权限及源功能逐字段 parity。

## 1. 先运行演示版（无需 PG）

```bash
git checkout feat/ranking-duckdb-lab
cd analytics-site/deploy
cp .env.example .env
chmod 600 .env
# 编辑 .env，填写强管理员密码；保持 ANALYTICS_MODE=demo。
# 为示例 .env 中的 ./data 创建独立宿主目录；镜像模式须改用另一目录。
sudo install -d -m 0700 -o 65532 -g 65532 ./data
docker compose -p analytics-demo --env-file .env up -d --build
docker compose -p analytics-demo logs -f analytics
```

浏览器访问 http://127.0.0.1:3004；远程镜像站建议 SSH 隧道或 TLS 反向代理。默认只监听宿主 127.0.0.1，不直接暴露公网。HTTP 测试时 ANALYTICS_INSECURE_HTTP=1；正式 TLS 入口改为 0。不要把真实密码/DSN 写到 Git、聊天、诊断输出或镜像层。

## 2. 镜像 PG 验证

先确认实际单 PG 是否包含 public.logs/login_logs/midjourneys/tasks/channels/users，使用 tools/ranking-lab/scripts/analytics-source-schema.sql 只读检查字段。若业务库和日志库分离，停止并确认范围，不新增第二数据源。为镜像创建只读 SELECT 角色（管理员在镜像执行），禁止授予写入权限。所有源查询有只读事务和超时。默认假定 common/login/task 为秒、drawing submit_time 为毫秒（与旧 classic 页面一致）；实际字段不符会报错，不静默推断。任务 private_data 不读取；日志文本默认关闭，结构化详情白名单，图片/视频仅标记可用性，不转发可能含凭证的 URL。

将独立的 .env（如 .env.mirror，chmod 600）设置：
- ANALYTICS_MODE=mirror
- ANALYTICS_HOST_DATA_DIR=./data-mirror（提前创建并授权 65532:65532，不与 demo 共用）
- ANALYTICS_MIRROR_ACK=isolated-readonly
- ANALYTICS_MIRROR_PG_DSN=镜像只读角色 DSN（容器可达）
- ANALYTICS_LOCAL_SITE=稳定的来源站 ID
- ANALYTICS_ADMIN_PASSWORD=强密码
- ANALYTICS_REDIS_NAMESPACE=独立名称
- 初次建议 ANALYTICS_INITIAL_DAYS=1 或 7；30 天和接近 8M 需后续实测。
- 费率/QuotaPerUnit 按镜像实际设置配置，不能把默认 USD 当主站人民币金额。
- ANALYTICS_INSECURE_HTTP 仅私有 SSH 隧道测试开启。

```bash
sudo install -d -m 0700 -o 65532 -g 65532 ./data-mirror
docker compose -p analytics-mirror --env-file .env.mirror up -d --build
docker compose -p analytics-mirror logs -f analytics
curl http://127.0.0.1:3004/healthz
curl http://127.0.0.1:3004/readyz
```

如演示站仍运行，使用另一端口或先停止演示服务；两种模式禁止共用数据卷。服务启动后打开数据源与同步，查看 inventory、各表水位、覆盖截至、最近错误。初始导入按有界页快速追赶；进入稳定状态按默认120秒刷新。后台可调同步间隔、修正窗口、4 MB/s 应用估算预算和应用操作数，保存后持久化。Redis 256MB 容器/128MB cache 仅为候选，可独立调整。首次数据准备未完成时 Portal 可登录查看状态，分析接口明确拒绝未覆盖窗口。

### 离线初始化与不停业务上线

正式流程设计为：在一致性备份的独立恢复库生成历史分析数据，迁移目录并启动分析站，按已发布游标在线追平。此分支仍仅允许在隔离镜像验证；生产连接、规模性能和操作窗口需另行验收。业务主站不因分析站导入而停服，备份机制本身也必须支持不停业务获取一致性备份。

详见 [离线初始化操作手册](bootstrap.md)。容器内固定使用 `/data`；Compose 可通过 `ANALYTICS_HOST_DATA_DIR` 映射宿主路径，未配置时兼容旧命名卷。K8s 使用 PVC，另提供 Local PV/PVC 示例。数据目录仅在服务停止时替换。系统设置中的「存储与初始化」显示挂载容量、剩余空间、活跃快照文件大小、交接修正状态、追平批次大小（活跃大小不是整个目录占用）。

### 停服维护：历史批量导入

仅用于隔离镜像的维护窗口。Portal「数据源与同步」现已提供历史批量导入区域：暂停普通同步并等待结束后，填写日期、批次并确认业务停服即可启动。任务状态含当前类别、已提交行数/批次、最近一批速度和耗时；可以停止并重新执行，刷新页面或切换菜单不影响任务。Portal 使用 POST /api/analytics/v1/admin/bulk-import/start（202）、POST /api/analytics/v1/admin/bulk-import/stop（携带任务 id，202），GET /status 的 sync.bulk_import 提供进度。停止后保留已提交批次，普通同步仍保持暂停。最近任务状态只保留在服务进程内，重启不自动续跑；已写入快照和已结束任务的同步运行记录仍持久化。此前的同步式 curl 接口继续兼容。

先停止业务写入、暂停普通同步（`POST /api/analytics/v1/admin/sync`，`{"action":"pause"}`），并等待状态中的 `sync.running=false`；analytics-site 本身必须保持运行。登录后的管理员请求需携带会话 Cookie 和 `X-Analytics-Action: 1`，例如使用已安全获得的本地 Cookie 文件：

```bash
curl --fail-with-body --max-time 0 -b "$ANALYTICS_COOKIE_FILE" \
  -H 'X-Analytics-Action: 1' -H 'Content-Type: application/json' \
  -X POST http://127.0.0.1:3004/api/analytics/v1/admin/bulk-import \
  -d '{"from_date":"2026-10-01","to_date":"2026-11-27","batch_size":10000}'
```

- 日期为上海时区午夜，区间左闭右开，上例不含 11 月 27 日；最多 365 天。批量默认 5000，允许 1–10000；单页仍有 4 MB 源数据字节上限。common/login/task 使用秒，drawing 使用毫秒，按时间与 ID 翻页。
- 仅批量路径跳过应用层 I/O pacer；普通 500/250/100 页及限速配置不变。PG 只读/语句超时、DuckDB 内存预算、磁盘余量保护、宿主硬限速仍然有效。
- 同步请求持续至结束，专用接口取消 90 秒服务端写超时；客户端断开会取消工作，代理/网关超时须另行调整，建议直连隔离站或 SSH 隧道。运行中可查询状态/已提交行数。成功返回 rows/from/to；rows 是成功应用的源行数（重复扫描的未变化行也计入），不是新增唯一行数。
- 每页独立发布快照；失败返回已完成行数，保留已经落盘的页，重跑同一日期区间会按原有身份/哈希规则去重。全部分类完成才发布新的覆盖范围和连续水位；空白数据卷以本次指定范围作为初始覆盖。现有数据卷不得跨缺口宣称覆盖：离散区间可落盘，但需要补齐与现有覆盖之间的缺口后才可扩展可查询范围。不会提前推进到未来时间。旧快照文件仍保留，须关注大量页导致的磁盘增长和日级 rollup 重建开销。
- 完成后核对 `/status`、快照及实际日志统计，确认后手动恢复普通同步（`{"action":"resume"}`）。不自动恢复暂停状态，不执行生产导入或部署。

### 日志诊断字段完整性与回填

- 上游 Request ID 与本站 Request ID 原本均为物理列，支持精确筛选；现在使用日志默认列表和错误 IP 下钻列表均展示，详情可复制；未收到上游 ID 时保持未记录。
- UA、客户端名称/版本、SDK 版本通过 `other.client_info`、顶层历史字段以及 `other.admin_info.user_agent` 补齐。列表「列设置」可选显示；不复制任意请求头、Session ID 或完整 admin_info。
- 补齐源 `logs.usage_backfill_status` 实体列及 `admin_info.usage_backfill` 的状态、原因、来源、次数、耗时、检查时间、上游流异常状态/原因；保留本地估算标记、多密钥序号、部门 ID、错误类型/代码/阶段、协议转换链、语音/实时用量和倍率、订阅余额信息，以及日志中已有的人工调账/回查重算前后额度、差额、操作时间与操作人 ID。流异常自由文本及拒绝原因仍需日志文本开关。超出源 other 字符读取上限（使用日志 65536，登录日志 16000）导致 JSON 无法解析时标记元数据不完整。
- 使用现有 Parquet detail JSON，不改物理结构；旧快照可读。新增源投影要求镜像 PG 具备主站现有 usage_backfill_status 列。已导入旧数据需通过普通修正/回扫或维护窗口的历史批量导入重新读取源记录，无法恢复 PG 中已删除或源未记录的字段。现有 24 列账单 CSV 保持不变，未将 UA 或上游 Request ID 增加到该固定导出契约。
- 语音、实时、附加项目的基础费用重算标记 partial；并未实现完整特殊计费或调账接口。任意请求头、密钥指纹、原始参数覆盖、请求/响应正文、完整回查凭证及私有数据不新增同步。

### 日志列表交互

使用、登录、绘图、任务及错误下钻日志使用独立紧凑列表组件。渠道显示 ID，鼠标悬停或键盘聚焦显示名称；用户名、令牌、分组、类型、模型采用稳定语义样式。普通点击字段复制完整值（渠道复制 ID），字段点击不打开详情；点击行内非交互区域、详情按钮或聚焦行按 Enter/Space 打开原快照详情。HTTP 镜像环境支持浏览器许可范围内的复制降级。使用日志将用时/首字/流式合并展示，输入 Token 下显示非零缓存用量，原分列仍可在列设置选择；本地与上游请求 ID 默认保留。所有列只影响展示，不影响统计/导出。绘图和任务的渠道名使用同一只读 channels 查找并存入现有列，旧快照需要回扫/批量回填才有名称。

## 3. 验证清单

1. 四类日志与 New API 对照：时间、筛选、分页、空值、详情、CSV 24列、倍率/缓存、状态变更。用户端旧接口暂不切换。
2. 最近 1/7/30 天统计及五维榜、Token模型明细、错误码/IP下钻；核对 snapshot_id 与同窗口数据。
3. 连续3轮以上新增/回填，暂停/恢复、手动同步、修正窗口外的历史回扫；旧 snapshot 查询不应混入新数据。
4. 快照校验、暂停同步后近期版本回退、进程退出再恢复；导入失败不得推进已发布水位。
5. 记录 CPU/cgroup 内存与 OOM、真实 IOPS/吞吐、磁盘写放大、查询耗时、PG I/O/等待，验证 1C1GiB 与 4MB/s。容器 CPU/memory 是硬限制，应用层预算仍是估算，不能宣称 DuckDB 原生 I/O 已硬限速。宿主支持时可复制 compose.io-limit.example.yaml 并设置真实块设备，以读写总计4MB/s为例；不要修改 PG 容器的限速。
6. 失败反馈请提供脱敏的状态、时间、snapshot_id、日志、PG schema 及 resource probe 输出；禁止上传完整敏感日志或凭据。

## 4. 已知边界

测试版先实现独立可操作主要功能，不能宣布生产验收。冷查询当前可能读取窗口内精确窄事实；历史移日/任意久远原位更新、删除、复杂请求状态、精确旧统计语义需真实样本验证。同步预算不是硬物理设备保证；大规模持续刷新、完整明细字段与旧权限、真实媒体预览、源数据重建/归档回收和自动 GC 尚未验收。CSV 5万行/64MB 临时上限，避免1GiB OOM；超限提示缩短范围。完整重建使用独立数据卷并保留旧卷；不自动删除历史数据。K8s 示例仅供镜像环境调整，先创建独立 Redis 和 Secret，勿用于生产 namespace。分支 CI 使用临时合成 PostgreSQL/Redis，并不证明真实镜像性能。

### 日期时间选择器

经营总览、日志查询和分类排行共用统一的北京时间范围选择器。桌面双月日历，移动端单月；开始/结束边界可独立调整，小时、分钟、秒是有限滚动列（00–23、00–59、00–59），不循环。支持键盘 Home/End、直接输入日期时间、今天/昨天/近7天/本周/近30天/本月、单独确认或取消。选择器内部快捷范围与服务端快照水位对齐；确认只更新查询条件，点击查询后生效。API 保持 `[start,end_exclusive)`，结束边界不含，精确到秒。历史批量导入复用日期模式，仍按北京时间自然日及最多365天校验。

### DuckDB / Redis 资源观测

「数据源与同步 → 资源与缓存」区分 Go 进程、DuckDB 嵌入引擎与独立 Redis。DuckDB 仍按任务打开/关闭连接；仅在正常任务结束前、同一连接上最多每10秒执行一次有短超时的 `duckdb_memory()` 采样，不为监控额外打开数据库，不争抢重查询门禁。缓冲内存/临时存储是采样值，最大观测值不是真实运行峰值，也不是进程RSS；任务计数与耗时不含等待门禁的时间。明细物理行包含历史版本，排行状态行单独计数。Redis INFO 最多每10秒请求一次，仅允许输出白名单指标、当前逻辑DB Key数与应用连接池；不暴露连接配置、密码、Key名或其他INFO原文，不执行SCAN/KEYS/CONFIG。INFO被ACL拒绝时仍保留PING和应用缓存计数，缺失字段显示未知，旧采样明确标注。Redis maxmemory 是缓存淘汰配置，不等于容器硬内存限制。所有指标由现有认证 /status 返回，不新增生产服务或依赖。

### 低内存历史导入与维护资源预算

- 日常资源在系统设置保存，新 DuckDB 连接生效；日常内存允许128–512 MB，线程1–4（受观测 cgroup CPU 限额约束），临时磁盘256–65536 MB。旧 settings.json 缺失 spill 字段按256 MB兼容。写任务运行期间拒绝修改日常设置。容器硬限制仍由部署层管理；Compose 可设置 ANALYTICS_CONTAINER_MEMORY / ANALYTICS_CONTAINER_CPUS，K8s 由 resources 配置调整。不授权容器运行时或 K8s 控制权限。
- 历史导入 start 请求可增加 resources: {"memory_mb":512,"threads":1,"spill_mb":8192}，只影响该任务，正常读/写预算不变。建议 1 GiB 容器维持单线程、400–512 MB，引擎预算最多取可见 cgroup 内存硬上限的一半；未知或无限制时保守限制512 MB、1线程。4 GiB容器且实际CPU预算>=2时可选择2048 MB/2线程。DuckDB memory_limit 不限制所有原生内存分配，保留余量不能保证不会触及容器 OOM。磁盘预算默认维护8192 MB，按实际剩余空间减512 MiB余量截断，不代表预留空间；磁盘不足拒绝导入。
- 本批身份过滤后才做已有版本比较；历史导入不强制整日合并，正常同步只在总物理行<=20000时尝试自动压缩。宽表回读使用稳定身份哈希分段、双方向分别 EXCEPT ALL 全字段精确比较，不是哈希值替代对账；只有识别出的 DuckDB 内存/spill 资源错误才二分段，最多1024段。字段差异、普通 I/O、SQL错误、取消均不重试。维护写入资源失败时同一源游标减半分页、每页最多5次退避；保留底层错误及阶段。小行组、及时释放临时表，降低同时持有宽表的内存开销。
- 批量扫描时删除被修改日的旧排行引用（查询仍可从精确事实回退），四类扫描完成后逐日构建、逐日发布分片排行状态；同一事件身份只进入一个分片，原排行窗口继续按请求身份跨分片合并。没有完整重建排行和扫描完毕，不推进最终覆盖水位。批量导入保持暂停普通同步，不再发起新的后台预热；已经运行的预热可结束，DuckDB仍保持单重任务门禁。
- 每一批的原生时间戳+ID、分类、累计行数、批数与数据一起提交到 CURRENT 的扩展清单 bulk_checkpoint。失败或停止时保留，启动时发现有效断点则暂停普通同步，显示待恢复。Portal「从断点继续」或 start 请求携带 resume_id（与当前断点一致）和原日期范围，可改批次/资源，无需重扫已提交批次；最终排行重建阶段也可继续。普通同步成功写入或快照回退清除旧断点；从头重跑仍做 RowHash 去重。旧版本失败任务没有这种断点，首次升级仍需重扫，不可凭日志报告猜测游标。期间源历史数据须稳定；断点前发生的更改依赖正常修正回扫或重新扫描。
- 仍需在真实高峰日、千万级日志、1C1GiB 下验证耗时/峰值、磁盘写放大及碎片数量。分段降低单次内存，但会多次扫描文件；大分区的后续压缩与查询性能是单独验收项。禁止将本轮合成CI结果视为生产规模通过。
