# PG 健康检查与维护（诊断及受控执行）

## 定位
在 analytics-site 的系统设置下新增 PG 健康与维护 TAB。基于原维护脚本和 [镜像报告](../../docs/maintenance/2026-11-27-PG维护测试报告与检修手册.md)，保留“已验证措施”与“候选参数”区别。不是新的 PG 管理员服务，不改变现有只读同步身份，不自动停服、提权、执行任意 SQL、修改 New API/Nginx/K3s。

## 检测内容

- 目标与权限：当前生效的 Source、来源绑定指纹、数据库/版本、恢复模式、只读事务、完整活动统计可见性。
- 参数：限定名单的 pg_settings 当前会话值、来源、单位、合法范围、context、pending_restart。客户端/角色/数据库覆盖可能与实际业务连接不同。
- logs：pg_class 的估算行数、可见页估计、表/索引大小、维护统计、request_id 列统计可见性、限定的表级 autovacuum 选项。权限不明、RLS 或缺失字段显示未知。
- 索引：logs、tasks 的有效性、B-tree 前导键、部分索引、扫描次数和大小；最多 200，截断时不宣称缺失。不查询实际业务数据、SQL 文本或索引表达式内容。
- 活动：集群客户端活动、打开事务、活跃 autovacuum、logs 冲突锁和 VACUUM 进度的观测值。没有 pg_read_all_stats 可见性则相关统计为未知，不能据此判定停服。权限充足也只是瞬时观测。
- New API 连接池、PG /dev/shm、PG 容器资源：现有 SQL 通道不能可靠判断，明确标记未检测，提供只读核验命令与 Kuboard 候选片段。不读取 K8s Secret。

`GET /api/analytics/v1/admin/pg-health` 仅正式管理员可访问、仅 mirror 模式可使用；不接受任意 DSN 或 SQL。复用当前已配置的只读 Source，固定系统目录查询分别在 READ ONLY 事务执行，每段 SQL 1.5s statement_timeout / 2s context，总请求 12s，连接关闭与 rollback 另有短清理上限。无业务 COUNT、EXPLAIN ANALYZE、轮询或自动维护。单进程一次检查并缓存约30秒；执行维护或已有检测期间，返回带 refresh_deferred 标记的上次检测结果（没有缓存则显示未知），不占用维护 PG 会话。超时、无权限或连接失败不能误显示健康。无外部执行代理及新增依赖。

## 维护方案

镜像已验证：限速（成本节流而非物理 IO）普通 VACUUM public.logs 与定向 ANALYZE public.logs(request_id)。页面提供原有 verified-maintenance.sh 预检命令、单独 SQL、证据边界及人工停服确认指引。未启用独立执行通道时，真实执行使用已验证脚本；Portal 诊断页始终只读。
候选：logs 表 autovacuum_vacuum_scale_factor=0.02 / autovacuum_analyze_scale_factor=0.01、New API 池 30/10、PG /dev/shm 1Gi。差异不代表必须调整；保存原设置、审批并通过负载测试后再改。未提供未验证全局固定值、索引 DDL、VACUUM FULL 或 reset 统计按钮。90% 可见页关注提示仅用于界面提醒，不是性能门禁或已验证优化阈值。

## 第二阶段：停服维护执行

仅在 mirror 模式可用；部署可以持续开启，任务结束不改变开关。只读诊断不受影响。

### 开启与收口

| 步骤 | 操作 |
| --- | --- |
| 开启 | 在部署配置（Compose `.env`、K8s Secret/ConfigMap）设置 `ANALYTICS_PG_MAINTENANCE_ENABLED=1`，重启 analytics-site |
| 执行 | 系统设置 → PG 健康与维护 → 停服维护执行：完成检查后点击执行，在确认框核对目标；来源配置未共用 `root` 时临时输入密码 |
| 下次执行 | 成功后入口保持开启，不必重启。确认时重新评估当前 PG 统计；所选项目无必要或证据不足时不启动 |

不需要 HTTPS 管理入口、Origin 或单独的 PG TLS 设置，管理员登录后即可操作。请通过内网地址或 `kubectl port-forward` 访问分析站，不要把管理页暴露到公网：用 HTTP 访问时，密码从浏览器到分析站这一段是明文。

### 目标与账号

- 目标 PG 固定为当前数据源 `ANALYTICS_MIRROR_PG_DSN` 的主机、端口和数据库，页面只读展示，请求不能指定其他目标。多主机 DSN 拒绝执行。
- 维护账号固定为 PG 的 `root`（各部署清单中的 `POSTGRES_USER`）。连接沿用数据源 DSN 的地址和 TLS 设置，只替换账号和密码。root 需要 logs 表所有者或 PG 17+ 的 MAINTAIN 权限、pg_read_all_stats 活动可见性和 request_id 列 SELECT，超级用户都满足。
- 如果数据源使用已配置的 `root` DSN，维护复用该凭据；否则密码仅在确认框临时输入，不保存。两种模式均不把密码写入审计。任务期间凭据可能留在连接内存中，不能宣称安全擦除。禁止在代理/WAF/HTTP 日志记录请求体。Portal 共享管理员会话不能区分个人操作身份。

### 流程

1. 停 New API 流量及写库、定时任务和竞争查询；在页面暂停分析站同步并等待当前任务结束（无导入断点、无待启用的恢复）；勾选停服、备份和磁盘/WAL 余量三项确认。这三项是人工确认，不把 mirror 或瞬时无活动连接当成停服证明。
2. 提交后，服务端先用当前只读连接核对来源绑定、PG 15+ 主库、普通 public.logs 表及 request_id 列，再重新读取表级统计和配置。死元组超过常规阈值才建议 VACUUM；列统计缺失或新修改量超过阈值才建议定向 ANALYZE。阈值受表级配置影响，不证明执行计划或自动维护故障。所选动作通过评估后才持久化维护锁和任务记录，然后用 root 登录。root 会话必须落在只读连接核对过的同一 PG 启动代际、数据库及 logs 表上，否则停止。只支持直连，不支持事务级连接池代理。session advisory lock 协调其他本实现的维护连接；每次操作前检查活动客户端、事务、autovacuum 和 logs 冲突锁。advisory lock 不是阻止外部业务写入的强制锁。
3. 白名单动作 vacuum-analyze / vacuum / analyze。VACUUM 固定 PARALLEL 0、TRUNCATE FALSE、30 分钟 statement_timeout、750ms lock_timeout、10ms/100 成本节流、64MB maintenance_work_mem；ANALYZE 固定 request_id、90 秒上限。单独执行语句、无任意 SQL、无重连重试、前一步未确认完成则不继续。单任务总时限 33 分钟。成本节流不等于物理 I/O 硬限速。
4. 本地进度轮询展示阶段/耗时/各动作完成标记；前后采样可见页、死元组、last_vacuum/last_analyze、request_id 统计。失败或取消保留部分进展并停止；pgx 尝试发送 PG cancel request，并设置连接截止时间。客户端中断或成功发送取消请求均不证明服务器已取消。无全表额外 COUNT 或实时 PG 扫描进度轮询。
5. 任务结束（成功、失败或取消）后维护锁自动释放，分析站同步保持暂停，手动恢复普通同步，最后恢复 New API。失败或取消后可以修正原因重试；重试前在 PG 上确认没有残留维护会话，下一次执行的空闲检查和协作锁也会拦住仍在运行的旧会话。
6. 执行中服务重启时，任务记为 interrupted，维护锁释放，同步保持暂停；PG 上可能仍有残留后端，先确认再重试。旧版本留下的待人工核验记录在升级后直接释放，记录内容保留。
7. 稳定配置目录 pg-maintenance.json（0600）保留最近 30 次记录，不含密码、原始 SQL 错误、日志内容或业务凭据；与数据归档分离。执行期间分析站普通同步、历史导入、快照回退、恢复启用及源配置修改都会被拒绝。

接口：GET /admin/pg-maintenance 查询本地状态；POST /start、/cancel 在此前缀下，需要正式管理员会话和 action header。无通用 SQL 执行器、ALTER SYSTEM、ALTER TABLE、建索引或 K3s 权限。候选参数继续仅生成 SQL/YAML。

## 验收

常规构建及只读检查：

```bash
cd analytics-site
go test -mod=readonly ./...
go test -mod=readonly ./internal/mirror -run '^TestPGHealth' -v
(cd web && npm ci && npm run build)
```

独立纯策略测试（从仓库根目录执行）：

```bash
(cd analytics-site/internal/mirror && go test pg_maintenance_policy.go pg_maintenance_policy_test.go)
```

可选只读 PG 健康检查：使用明确授权的隔离 PG fixture（含 public.logs、public.tasks），从仓库根目录执行：

```bash
cd analytics-site
ANALYTICS_TEST_PG_HEALTH_DSN='<隔离只读 DSN>' \
  go test -mod=readonly ./internal/mirror -run '^TestPGHealthIsolatedPostgres$' -v
```

真实维护写入验证独立于默认测试。只允许专门创建的可丢弃 PG 实例：数据库名必须为 `analytics_maintenance_fixture`，具有普通 public.logs 表和至少几条 request_id 数据，并有 root 超级用户。不得使用现有镜像库或生产库。通过受保护的本地环境注入 ANALYTICS_TEST_PG_MAINTENANCE_DSN（只读身份）和 ANALYTICS_TEST_PG_MAINTENANCE_PASSWORD（fixture 的 root 密码，至少 16 个字符）；不要将真实凭据写进命令历史、文档或 Git。配置完成后从仓库根目录执行：

```bash
cd analytics-site
ANALYTICS_TEST_PG_MAINTENANCE_ACK=disposable-fixture \
  go test -mod=readonly ./internal/mirror -run '^TestPGMaintenanceDisposableFixture$' -v
```

该用例先确认错误密码登录失败且不执行任何维护语句，再实际执行白名单 VACUUM 与 ANALYZE，检查结果和审计脱敏。不具备专用数据库及显式 ACK 时自动跳过。未通过独立 fixture 验收之前，不要在镜像站开启维护开关。当前绑定来源及 mirror 配置不能独立证明目标不是生产；停服、备份可恢复和磁盘/WAL 余量依赖人工核对。

浏览器用例见 qa/pg-health-browser.mjs。取消检测（离开页面）不会将浏览器取消产生的结果写入30秒缓存。PG 参数检测事务固定 search_path 为 pg_catalog, public；不读取 pg_stat_activity 的 SQL 文本。

### 历史导入源 PG 超时与分页索引
普通同步及常规检查维持 5 秒 statement_timeout；历史导入、快速追平按任务指定 5–120 秒（默认 60），使用只读短事务，单页客户端总预算为语句预算 +10 秒。该参数随断点保存，旧断点缺省使用 60 秒，可在恢复时覆盖。已提交批次不回滚。PG statement_timeout（57014）、锁不可用（55P03）、客户端读超时及无详细原因的只读事务回滚可在同一游标/截止时间最多重试四次，行数上限逐次减半，1/2/4/8 秒退避；管理员取消和其他 SQL 错误不自动重试。错误只公开安全分类及 SQLSTATE，不公开原始服务器消息、DSN 或行内容。

`logs(created_at,id)` 为历史导入 keyset 查询的匹配索引前缀，反向 `(id,created_at)` 不等价。诊断页检查有效完整 B-tree 前缀，部分索引需 DBA 确认查询谓词与索引谓词相容。先用 `EXPLAIN (COSTS, VERBOSE)` 对实际断点附近的完整投影 SQL 观察计划；测试镜像可进一步用 `EXPLAIN (ANALYZE, BUFFERS)`（会真正执行 SQL），比较 Index Scan、Sort、实际行数和读块。生产需授权并评估负载、磁盘及已有同名索引；候选为 `CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_created_at_id ON public.logs (created_at,id);`，事务块外执行。可选部分索引 `WHERE type <> 7` 需单独评估，不能仅凭名称判断适用性。分析站不自动执行 DDL。

### Portal 在线低负载维护（新版本）
普通 VACUUM 与 request_id 定向 ANALYZE 可在 New API 正常营业期间串行执行；不再要求业务静默。原外部停服专项脚本不变。仍需部署开关、管理员确认低峰窗口、备份/空间、来源身份及最新统计。仅本表不兼容锁或其他维护阻止准入。分析站自动暂停普通同步；已有导入断点、活动同步轮次/维护任务拒绝启动，稍后重试。维护连接 1 个，另 1 个同目标只读监测连接，3 秒采样进度视图、锁等待与活动连接；连续两次维护阻塞/同表 DDL 等待或三次监测失败自动请求取消。PG 宿主 CPU、I/O 延迟和业务响应时间未接入外部监控，不以分析站指标替代，需现场观察。保守参数和时限不变；禁止 VACUUM FULL。成功或确认维护后端退出且非关停时恢复原同步意图，原暂停或期间人工暂停优先；未知退出、审计落盘失败或重启中断仍保持暂停。扫描页百分比不是全任务进度。首次生产应低峰验证。
