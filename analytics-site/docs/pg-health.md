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

## 第二阶段：独立临时维护执行通道

功能默认可用（mirror 模式），不需要额外启用开关；查看诊断无需维护凭据。执行仍必须独立授权、核验目标及安全入口。部署侧可用 ANALYTICS_PG_MAINTENANCE_ENABLED=0 紧急关闭执行。先在独立可丢弃 PG 中验证写入路径；正式使用时配置实际 HTTPS 管理来源：

### 交接给同事时的最短配置路径

先区分两件事：**普通诊断**只需要 mirror 模式已经连上当前只读 Source；**在线执行**才需要部署侧的四个开关。四项都在部署配置中改（Compose 的 `.env`、K8s ConfigMap/Secret 或等价的发布系统），在页面的“系统设置”里只能查看“部署锁定”状态，不能在线改写：

| 部署项 | 推荐值 / 规则 | 修改后 |
| --- | --- | --- |
| `ANALYTICS_PG_MAINTENANCE_ENABLED` | `1`；紧急停用执行改为 `0` | 重启 analytics-site |
| `ANALYTICS_PG_MAINTENANCE_ORIGIN` | 与同事实际访问页面的 `https://域名:端口` 完全一致，不带路径和结尾 `/` | 重启 analytics-site |
| `ANALYTICS_PG_MAINTENANCE_TRANSPORT` | 默认 `verify-full`；只有已审批的可信隔离私网才用 `trusted-private-network` | 重启 analytics-site |
| `ANALYTICS_INSECURE_HTTP` | 在线维护必须为 `0`，并由受信 HTTPS 入口转发 `X-Forwarded-Proto=https` | 重启 analytics-site |

同时确认启动前提 `ANALYTICS_MODE=mirror`、`ANALYTICS_MIRROR_ACK=isolated-readonly` 和当前只读 PG DSN 已配置。四项部署变量不会保存本次维护的目标或密码。每次执行时，维护页面单独输入实际的目标环境、主机、端口、数据库、独立核对的 `system_identifier`、一次性维护账号和密码；这些值不应写入 `.env`、ConfigMap、Secret 或维护审计文件。

如果页面显示“可查看诊断，但不能提交维护凭据”，通常表示 Origin 未配置、Origin 与当前浏览器地址不一致、仍在 HTTP，或 `ANALYTICS_INSECURE_HTTP=1`。按上表修改并重启后，再从完全相同的 HTTPS Origin 打开页面。配置和服务重启期间不要删除旧的维护锁；未核验任务会继续保持暂停。

```dotenv
ANALYTICS_PG_MAINTENANCE_ORIGIN=https://analytics.example.invalid
ANALYTICS_PG_MAINTENANCE_TRANSPORT=verify-full
ANALYTICS_INSECURE_HTTP=0
```

实际域名必须替换。未配置安全入口或现有 HTTP 3004 测试入口仍可启动和查看诊断/脚本，不能提交维护凭据。HTTPS 由受信 Nginx/Kuboard 入口终止时，入口必须覆盖 X-Forwarded-Proto=https，限制内部 Service 的直接访问，不允许非可信客户端伪造代理头。服务端要求 Secure cookie 管理员会话、原有 Action header、精确 Origin 及 TLS/代理 HTTPS 指示。该检查不是替代真实 TLS 或网络隔离。

默认 PG DSN 必须启用 verify-full 并验证服务器证书、主机名。对于运维明确核实的可信隔离私网 PG（如已隔离 K3s 内部服务且暂未配置 PG TLS），可在部署层显式使用 trusted-private-network，页面醒目提示风险；不能从网页切换，且不会自动回退连接。多主机 DSN 拒绝执行；不同 TLS/明文候选也不会自动回退。维护必须直连 PG，不支持事务级连接池代理；检查真实 backend PID 与协议 backend PID 是否一致。可信私网例外且 PG 未配置 TLS 时，当前只读 DSN 需明确采用 sslmode=disable，不能靠自动降级。若条件不满足，使用原专项脚本。

维护账号由管理员在外部授权并在结束后撤销/轮换，默认必须不同于常规来源账号；PG 15 需要相应表/数据库所有者权限，PG 17+ 可使用 MAINTAIN，且需 pg_read_all_stats 活动可见性、request_id 列 SELECT、非 RLS 受限统计视图可见性及 pg_catalog.pg_control_system() 的 EXECUTE 权限（由 PG 管理员核实）。只有准备启用实际执行时，常规只读账号也需要在目标数据库具备该函数的 EXECUTE 权限，以便预检及解除锁时独立读取实例标识；不需授予表写权限、维护权限或超级用户。日常诊断不依赖此权限。页面不创建角色、不授予超级用户、不持久化维护账号/密码，仅使用本次提交的账号密码与已绑定的当前 Source 地址/数据库建立独立连接。临时凭据在任务期间可能存在于连接内存中，不能宣称安全擦除。禁止在代理/WAF/HTTP 日志记录请求体。Portal 共享管理员会话不能区分个人操作身份。

仅在已核实的测试镜像维护窗口，可在部署层显式设置 `ANALYTICS_PG_MAINTENANCE_ENABLED=1` 和 `ANALYTICS_PG_MAINTENANCE_ALLOW_SOURCE_ROLE=1`，并配置 HTTPS 入口后重启。该例外仅允许页面声明为 `test` 的操作使用来源账号，不会放宽目标实例核验、每次输入密码、管理员鉴权、表单确认、二次弹窗或操作白名单。页面声明不是非生产证明，仍须独立核实目标。完成并核验维护结果后，设置 `ANALYTICS_PG_MAINTENANCE_ENABLED=0` 并重启以禁止新的写入维护；不要通过重启中断在跑的维护。

流程：
1. 停 New API 流量及写库、定时任务和竞争查询；暂停分析站同步并等待当前任务结束，无导入断点或恢复待启用状态；确认可恢复的 PG 备份、磁盘/WAL 余量；独立核对实际目标环境、主机、端口、数据库，并从已确认的目标管理终端执行 SELECT system_identifier::text FROM pg_catalog.pg_control_system() 获取实例标识。将这些目标参数及独立维护账号输入页面，再输入 MAINTAIN <来源站点>。系统先比较当前 Source 的连接参数，再核验维护连接的实际 system_identifier；不接受任意目标 DSN。测试/生产环境声明、停服、备份和空间仍是人工确认，不把 mirror 或瞬时无活动连接当成非生产或停服证明。
2. 在创建维护锁之前，用当前只读连接读取实际 system_identifier 并与人工独立核验的值匹配；同时验证数据库/表指纹。不匹配、缺权限、连接失败都在写维护锁前拒绝。随后原子持久化维护锁、任务 ID、来源、已核验实例标识与指纹，预留分析站写任务及备份/恢复、配置变更门禁。后台执行重新核对，不允许以新目标覆盖原记录。对照只读连接与独立维护连接的实际数据库、服务器地址端口、数据库及 logs OID、PG 启动代际；只接受 PG 15+ 主库普通 public.logs 表及 request_id 列。使用 session advisory lock 协调其他本实现的维护连接。必须看得见其他 PG 活动；每次操作前检查活动客户端、事务、autovacuum 和 logs 冲突锁。advisory lock 不是阻止外部业务写入的强制锁。
3. 白名单动作 vacuum-analyze / vacuum / analyze。VACUUM 固定 PARALLEL 0、TRUNCATE FALSE、30 分钟 statement_timeout、750ms lock_timeout、10ms/100 成本节流、64MB maintenance_work_mem；ANALYZE 固定 request_id、90 秒上限。单独执行语句、无任意 SQL、无重连重试、前一步未确认完成则不继续。单任务总时限 33 分钟。成本节流不等于物理 I/O 硬限速。
4. 本地进度轮询展示阶段/耗时/各动作完成标记；前后采样可见页、死元组、last_vacuum/last_analyze、request_id 统计。失败或取消保留部分进展并停止；pgx 尝试发送 PG cancel request，并设置连接截止时间。客户端中断或成功发送取消请求均不证明服务器已取消。无全表额外 COUNT 或实时 PG 扫描进度轮询。
5. 稳定配置目录 pg-maintenance.json（0600）保留最近 30 次记录和未核验锁，不含密码、原始 SQL 错误、日志内容或业务凭据；与数据归档分离。服务重启将未完成任务标记 interrupted 并维持暂停。分析站普通同步、历史导入、快照回退、恢复启用及源配置修改在持锁时拒绝。
6. 成功/失败/取消/中断后都要人工检查实际维护结果及 PG 残留会话，输入 REVIEW <站点>。服务端在同一只读连接重新核对来源绑定、已记录的 system_identifier 与数据库/表指纹，全部匹配后再检查不存在本维护应用名的其他 PG 后端及同一协作 advisory lock。任何缺失、权限不足、实例不匹配或查询失败均保留锁。旧版本没有记录原实例标识或指纹的未核验任务不允许在线释放；不能从当前连接反填历史证据。只有核验记录落盘成功才释放锁，分析站继续暂停；手工恢复普通同步、最后恢复 New API。若源地址、数据库或表身份变化，拒绝解除；需恢复可核对的原目标并人工排查，勿删除审计或强制重启绕过。PG 在同地址、同数据库及表身份下正常重启可重新核验。保留 HTTPS origin 至全部维护任务核验完成，即使暂时关闭新执行入口。

接口：GET /admin/pg-maintenance 查询本地状态；POST /start、/cancel、/review 均在此前缀下，正式管理员 + action header + HTTPS origin 限制。无通用 SQL 执行器、ALTER SYSTEM、ALTER TABLE、建索引或 K3s 权限。候选参数继续仅生成 SQL/YAML。

### 只读复核权限

如准备启用在线执行，请由 PG 管理员在**已独立确认的目标数据库**检查两种账号的函数权限。以下仅示例，替换角色名；不由 Portal 自动执行：

```sql
GRANT EXECUTE ON FUNCTION pg_catalog.pg_control_system() TO analytics_readonly;
```

该函数权限允许读取控制文件中的实例元信息，并非业务数据写权限。若有未核验维护锁，不要提前撤销复核所需权限。若原实例已不可达、旧审计缺少身份信息或发生其他无法核实的情况，应保持暂停，由数据库管理员结合原始维护证据处理；不得删除锁文件或重新填写实例标识绕过。物理克隆和备库可能共享 system_identifier，仍需独立确认环境与目标，不能单凭此标识证明不是生产。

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

真实维护写入验证独立于默认测试。只允许专门创建的可丢弃 PG 实例，数据库名必须为 `analytics_maintenance_fixture`，具有普通 public.logs 表和至少几条 request_id 数据，且使用独立只读与维护身份（两者均须具备 pg_control_system() 读取权限）。不得使用现有镜像库或生产库。通过受保护的本地环境注入 ANALYTICS_TEST_PG_MAINTENANCE_DSN、ANALYTICS_TEST_PG_MAINTENANCE_USER、ANALYTICS_TEST_PG_MAINTENANCE_PASSWORD、ANALYTICS_TEST_PG_MAINTENANCE_SYSTEM_ID（独立核对的 fixture 实例标识）；不要将真实凭据写进命令历史、文档或 Git。配置完成后从仓库根目录执行：

```bash
cd analytics-site
ANALYTICS_TEST_PG_MAINTENANCE_ACK=disposable-fixture \
  go test -mod=readonly ./internal/mirror -run '^TestPGMaintenanceDisposableFixture$' -v
```

该用例实际执行白名单 VACUUM 与 ANALYZE，检查结果、审计脱敏、独立维护后端退出。不具备专用数据库及显式 ACK 时自动跳过。现有 HTTP 3004 镜像站仅用于只读诊断；未通过独立 fixture 验收之前不要提交维护授权。当前绑定来源及 mirror 配置不能独立证明目标不是生产；停服、备份可恢复和磁盘/WAL 余量依赖人工核对。

浏览器用例见 qa/pg-health-browser.mjs。取消检测（离开页面）不会将浏览器取消产生的结果写入30秒缓存。PG 参数检测事务固定 search_path 为 pg_catalog, public；不读取 pg_stat_activity 的 SQL 文本。
