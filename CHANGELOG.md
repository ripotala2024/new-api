# Changelog

## [Unreleased]

### Added (会话轨迹异步化加固)
- 独立 trace Redis 客户端（`TRACE_REDIS_CONN_STRING`）：轨迹写入可与主业务 Redis 隔离，
  避免轨迹量突增挤占连接池、拖慢计费与限流等关键路径。留空回退共享 Redis，
  本地开发无需额外实例。写入超时（`TRACE_REDIS_WRITE_TIMEOUT_MS`，默认 2000ms）
  防止 trace Redis 卡死时长期占用 worker。
- 非阻塞 worker pool（`TRACE_WORKER_POOL_SIZE`，默认 100）：池满时直接丢弃记录并计数，
  不排队、不阻塞请求。轨迹在高负载下是尽力而为——为保住轨迹而拖慢真实请求不划算。
  丢弃日志限频到每 10 秒最多 1 条并附窗口累计数，避免过载时日志自身成为负担。
- 请求/响应捕获上限（`TRACE_REQUEST_MAX_BYTES` / `TRACE_RESPONSE_MAX_BYTES`，各默认 1 MiB）：
  请求体需全量进内存才能入队，无上限时单个大请求就能显著放大主站内存占用。
- Uploader 有界聚合：`TRACE_SESSION_MAX_RECORDS`（50）与 `TRACE_SESSION_MAX_BYTES`（4 MiB）
  给单会话设上限。两个维度都需要——少量长上下文记录可能比大量短记录更占内存。
- Uploader 全局高水位（`TRACE_AGGREGATOR_MAX_BYTES`，默认 192 MiB）：单会话上限管不住进程总量，
  多个会话同时活跃、各自都没超标时总量仍会一直涨。达到高水位后暂停从队列取新记录，
  优先 flush 最大会话，腾出内存再恢复消费；暂停期间记录安全留在 Redis。
- `docs/trace-config.md`：21 个环境变量的完整配置参考，含高水位与容器 memory limit
  的联动约束、三项上限拒绝 0 值的原因，以及现象到配置项的排查对照表。

### Changed (会话轨迹异步化加固)
- `TraceRecord` 新增 `request_truncated` / `response_truncated` / `response_observed_bytes`
  三个字段，用 `omitempty` 保证未截断记录与旧格式逐字节一致，向后兼容。
  截断标记让查询侧能区分「内容本来就短」和「被截断了」。
- Uploader 三项聚合上限与主站三项数值配置均拒绝 0 和负数并回落默认值：
  「上限为 0」等于取消上限，恰好恢复了要防的无界增长；pool size 为 0 还会让
  `ants.NewPool` 直接失败，等于静默禁用轨迹而非限制它。
- `.env.trace.example` 补齐至覆盖代码读取的全部环境变量，并按主站侧 / uploader 侧分段。
  两侧读取的变量不同，配错位置不报错、只是不生效。
- `trace-uploader` 在 docker-compose 与 K8s 中均设 512 MiB memory limit。
  高水位默认 192 MiB 是按此值留足余量估的：无 limit 时容器可无限膨胀，高水位只是个数字。

### Fixed (会话轨迹异步化加固)
- 主站轨迹写入侧硬编码 `trace:queue`，不读 `TRACE_QUEUE_KEY`，而 uploader 侧读取该变量。
  设置后两侧指向不同键：记录堆在写入侧键上无人消费，查询侧永远为空且两端都不报错。
  该键是两侧唯一交汇点，现已统一从配置读取；空值回落默认键——向 `""` 执行 RPUSH
  会成功，落在无人读取的列表上等于静默丢弃全部记录。
- 移除死配置 `TRACE_SESSION_PREFIX`：曾被定义、读取并有测试断言默认值，
  但无任何生产代码使用，留着会让运维以为可调整会话键前缀。
- uploader 心跳原为主循环 `select` 的一个 case，而同一循环内的串行上传单轮最坏
  耗时 N×30s，远超 60s 的心跳 TTL。心跳因此可能长时间发不出去，其他副本将存活实例
  判定为死亡并接管其 processing list，而该实例仍在上传同一批记录，ack 归属错乱。
  心跳已移入独立 goroutine，不再受主循环阻塞影响。
- 单轮 flush 新增 15s 时长预算，超出即中断、下轮续传，未处理会话留在 aggregator
  与 processing list 中不丢数据。此前上传目标数无上限（无 stale 会话时取全部会话），
  主循环可被长时间占用，SIGTERM 响应与周期上传检查均被推迟。
- 轨迹丢弃计数的上报此前只由「下一次丢弃」驱动，无定时兜底：过载在限频窗口内结束后
  不再有丢弃，最后一批计数永不进日志。短促尖峰是过载最常见的形态，而该计数是轨迹
  丢数据的唯一外部信号。现由后台上报器周期排空滞留计数。
- trace Redis 故障或超时不再影响主业务响应。
- OSS 长时间失败不再导致 uploader 内存无界增长直至 OOM。OOM 的后果不止进程重启——
  processing list 中的记录得不到确认，新实例启动后会重复消费并重复上传。

### Added
- 新增门户首页静态页面，覆盖 new-api 默认首页，无需改代码或重建镜像：
  - `docs/prd/portal-lingmiao-prod.html`（灵妙站）与 `docs/prd/portal-zhiyuan-prod.html`（智源站），
    两站仅域名与品牌文案不同，其余结构一致。
  - 定位为「自投运网关的对外门户」：new-api 作为后端基础设施不在页面出现，
    三大入口分别指向用户服务中心（`/console`）、令牌服务中心与文档服务中心。
  - 样式全部收敛在 `.lmg-portal` 作用域内，按钮盒模型写成行内样式，
    避免与宿主站点全局 CSS 互相污染；顶栏与页脚交由 new-api 框架渲染，页面不重复出现。
  - 供应商展示按境内 / 海外分组，两条反向跑马灯并带边缘渐隐遮罩，
    并遵循 `prefers-reduced-motion` 关闭动画。
  - 部署方式：把 HTML 放到可公网访问的静态地址，后台「首页内容」填入该 URL
    （该字段按 Markdown 渲染，直接粘贴 HTML 源码会被转义成纯文本）。
- 新增门户首页原型 `docs/prototypes/portal-home.html` 及配置样例
  （`portal.config.example.json` / `portal.env.example`），全站文案与入口由
  `window.__PORTAL_CONFIG__` 注入，未注入时回落内置默认以便静态直开。

### Changed
- 旧版 UI 令牌管理页「可用分组」弹窗的分组改为必填，不再允许保存空分组：确定按钮在列表为空时置灰、`handleSave` 前置判空、拒绝移除最后一项分组、移除 `Select` 的 `showClear` 一键清空入口，空列表另有红色 Banner 提示。原「未选择时使用账号默认分组」的降级路径与对应文案随之移除。存量空分组令牌与后端校验语义未改动，此弹窗打开时若为空列表需先选一个分组才能保存。

### Fixed
- 修复编辑令牌会清空多分组配置的数据破坏：`EditTokenModal` 的 field 白名单不含 `groups`/`smart_route_enabled`，每次编辑令牌（改名、限额、过期时间等）都会把这两个字段吞成空串/false。现用 `passthroughRef` 在 `loadToken` 时捕获原值，`submit` 时展开进请求体透传。
- 修复管理员编辑令牌会丢失智能路由开关：`UpdateTokenAdmin` 遗漏 `cleanToken.SmartRouteEnabled` 赋值（`UpdateToken` 已有此行），现已补齐。
- 修复令牌 `group` 与 `groups` 字段语义不一致导致的路由缺失：建立不变式 `group == groups[0]`，写侧归一化（`NormalizeGroups()`）+ 启动迁移补齐存量，确保默认分组恒在候选队列首位。修复前 `groups` 不含 `group`，多分组路由只按 `TokenGroups` 构造候选（`channel_select.go:130`），`group` 指向的分组从不被尝试。
- 修复 Task 3 迁移后 playground 分组选择器失效：迁移让全量令牌进入多分组分支（`groups` 全量非空），该分支只看 `TokenGroups` 不看 `usingGroup`，而 playground 选组正是靠改写 `usingGroup`。现在 playground 显式指定分组时清空 `ContextKeyTokenGroups`，令路由退回单组分支。
- 修复管理员升级/降级用户角色（或禁用用户）后，权限需目标用户退出重登才生效的问题
  - 后端：`authHelper` 鉴权时不再只信任 gin session 中登录时写入的 role/status/group，
    改为按 `GetUserCache`（配合 `ManageUser` 已有的缓存失效）校准最新值；缓存读失败时
    严格回退到 session 旧值，绝不误判无权限。`UserBase` 新增 `Role` 字段随缓存重建。
    顺带修复"禁用用户后仍可在 TTL 内发起请求"的同源问题。
  - 前端：`_authenticated` 路由守卫由"整会话只复验一次"改为 30s TTL 复验，角色变更后
    目标用户无需重登，导航即可让"所有令牌"等依赖 role 的 UI 及时刷新。

### Added (Story 7.1)
- 90 天滚动归档 cron `archive_rotate`：每月 1 日 00:00 UTC 触发，把 5 张历史表
  （`probe_history` / `error_aggregation` / `balance_history` / `alert_history` /
  `cron_run_history`）90 天前数据滚到 `ops-site-archive-YYYYMM.db`，主库随之清理。
- `audit_log` / `secret_store` 永不归档（C5 强约束）。
- 幂等保证：`INSERT OR IGNORE` + 5 表 `id` 主键去重，崩溃后下月重跑安全。
- 新增 `OPS_SITE_ARCHIVE_DAYS` 配置（默认 90）。
- 新增 `internal/repo/opsdb/migrations/archive_schema.go` 共享 schema 常量，
  与 baseline.sql 一致性由 archive_schema_test.go 锁定。

### Added (Story 7.2)
- R5 月度自检 cron `selfcheck`：每月 1 日 01:00 UTC 触发（避开 `archive_rotate`），
  验证 4 项关键路径：主站 PG 连通 / admin API 连通 / 告警通道连通 / 归档完整性。
- 三态分级：healthy（全 OK）/ degraded（部分 channel 失败，audit_log 记录）/
  critical（PG/AdminAPI/Archive 任一失败 OR 全 channel 失败，触发兜底邮件）。
- 兜底邮件独立 SMTP 配置（`OPS_SITE_FALLBACK_SMTP_*`），启动期缺失仅告警不阻断；
  月度自检 critical 失败时降级到通用 alert dispatcher（单一例外路径）。
- 新增 `internal/alert/fallbackmail` 包：net/smtp 标准库，自动识别 SSL(465) / STARTTLS(587/25)。
- 新增 `internal/service/selfcheck` 包：4 个独立 Check 函数 + Runner 编排。

### Added
- 新增 `benchmark/` 独立子模块：OpenAI Chat Completions 兼容后端的 token 压测工具
  - 多模型并行 worker pool + 单模型 QPS 限速 + UI 启停
  - 真实大 prompt（内置 article/qa/code/dialog 题库 + 语料填充到目标 token 数）
  - 兼容流式（SSE）与非流式，自动捕获 `usage` 字段（含 cache/reasoning tokens）
  - 实时指标：成功率、p50/p95/p99 延迟（tdigest）、token 累计、错误分类、5 分钟时序
  - SQLite (WAL) 持久化 + 批量入库 + 按天清理
  - 单文件嵌入式 Web UI，`benchmark run --auto-start` 一键开跑
- 提供 `benchmark/benchmark.sh` 启停脚本（start/stop/restart/status/logs/build），自动 build + 后台运行 + 健康检查 + 端口冲突自检
- 配置文件 `benchmark/config.yaml` 跟随仓库提交，`benchmark run --config` 支持指向其他路径覆盖默认
  - 独立 `cobra` CLI（`./benchmark/cmd/benchmark`），与主进程完全解耦
- 新增管理 SQL 模板执行接口（`POST /api/sql/exec`、`/api/sql/templates/*`、`/api/sql/exec_logs`）
  - 命名 SQL 模板 + 命名参数 (`@name`) + GORM `sql.Named()`，三库（SQLite/MySQL/PostgreSQL）兼容
  - 模板存数据库（`sql_templates`），内存缓存，Redis pub/sub 热更新，无 Redis 时 60s 兜底 reload
  - 全局 IP 白名单（system option `SqlExecGlobalAllowedIPs`） + 模板级 IP 白名单
  - 模板级最低角色（默认 admin=10，可设 root=100）
  - SQL 静态校验：首关键字白名单 + DDL/DCL/文件 IO 黑名单 + 多语句 + 注释拒绝
  - 独立审计表 `sql_exec_logs`，敏感参数自动脱敏，默认保留 90 天（`SqlExecLogRetentionDays`）
  - 默认 `SqlExecEnabled=false` fail-closed，新部署需 root 主动开启
  - 首发预置 7 条模板（5 报表 query + 2 维护 exec）
