# Analytics 11-28 九项优化实施记录

基线 PR #15 / 2c6cbb7d；不修改 New API 主干，不自动切流。需求：对客 API 资源隔离、历史日级预热、历史缓存失效、协议缓存命中率、排行下钻及展示、三页筛选、运管嵌入、K8s 部署、Request ID 详情兼容。

## 第一阶段：客户查询通道

对客 self-ranking 独立 QueryJobs 单槽、独立只读 DuckDB Store（固定调用方快照、共享 immutable 文件、独立 self-query-work 临时目录）；管理端后台任务不能获取该队列的客户结果。仍经过 New API 原有用户鉴权。Redis 命中不进入计算通道；冷查询在独占维护期间拒绝，常规同步不阻断，管理员长查询不占客户队列和引擎槽。现有并发/超时保护保留。

默认对客 DuckDB 128 MB、1 线程、256 MB spill，可通过 ANALYTICS_SELF_RANKING_MEMORY_MB / ANALYTICS_SELF_RANKING_SPILL_MB 配置；从容器可用 DuckDB 内存总上限预留，管理端实际预算相应裁剪，显式保存或批量维护配置必须遵守剩余额度。最低各 128 MB，过小容器拒绝启用。CPU、磁盘仍共享 cgroup，不能保证任意大查询无等待或超时；1C/1GiB 真实并发、RSS 与 spill 压测未验收。Redis 独立预算不变。关闭 self-ranking 时不预留资源。


## 第一阶段：窗口缓存与每日预热

管理员查询结果的内部键改为 admin-window-v2：固定时间窗口、规范化过滤条件、操作与分页、规则/schema/timezone，以及相关类别的明细和对应日级状态文件路径/摘要/行数。未修改日期的结果可跨快照复用；业务响应和后台任务仍绑定实际 Manifest ID。历史窗口结果 TTL 7 天，滚动窗口 10 分钟，Redis 内存淘汰仍可能导致冷计算。总览历史指标与当前快照最后60秒 RPM/TPM 分开缓存；不改变原统计语义，读取时合并。

发布完成或每20秒唤醒低优先级预热器；最近60个完整已覆盖自然日分别预热无筛选总览和五维首页，每轮最多一个日级缺失目标及一个滚动热点目标，轮转避免失败日期长期阻塞其他日期；已有缓存跳过。交互查询和维护仍可中断预热；真实耗时超过45秒的单项保持冷状态，下一轮可重试。不做跨日去重结果的直接求和，不生成任意区间的组合缓存。Portal 展示逐日 Redis Key 存在状态；不是对历史准确性或缓存命中率的验收。


## 协议缓存命中率

保留原始费用、Token、重试和请求去重口径；新增按成功消费记录聚合的 OpenAI / Anthropic 已确认实际输入与缓存读取、无法确认用量行数。优先使用记录的 usage_semantic，兼容旧 claude=true 标记及 New API GenerateTextOtherInfo 的 cache_tokens 约定，不根据模型名推断。Anthropic 总输入为 prompt + cache_read + max(记录的 cache_creation、cache_write、5m+1h)，OpenAI 总输入为 prompt；有显式总输入不一致、负值或缺少可靠读取量则不纳入已确认分母。综合命中率存在未知行时显示不可用，各协议显示已确认子集；零分母显示不可用。费率计算加权汇总而不是平均百分比。

rank-state 升级 state-v3，overview-state 升级 state-v2。老文件可共存；管理端在旧状态日期回退原始事实计算，通过预聚合补建可以仅从已有 Parquet 更新这些日期，无需重新读 PG；个人排行仍接受旧 v2 与新 v3，接口不添加管理员字段。管理缓存指纹版本升级 v3，避免误用旧结果。


## 分组及渠道模型下钻

新增 group-model 与 channel-model 的分页查询，前者选择原分组名，后者选择渠道 ID + 渠道名称（对应现有排行分组键），不在聚合前缩小全窗口的成功/重试状态。旧 token-model 及五维首页契约保持。范围参数经过类型/长度验证、SQL 字符串使用已有转义；新 scope 进入缓存键。管理端模型明细弹窗最大宽度 1500px，支持分页；渠道名称完整换行、保留复制。CSV 不允许无范围的下钻维度。

## 三个运营页面筛选体验

统一 QueryBar，默认折叠高级筛选并显示条件数，新增近60天。分组、模型和令牌通过分析仓库当前日期窗口模糊搜索建议（最多30项、最近60个有文件日期、4秒预算），选择精确原始名称，手工输入沿用原筛选协议。建议不是全集；超时可继续手工输入，不访问PG。


## SKey 免登及嵌入
双方配置专用签名密钥（至少32字节），运管站 OPS_ANALYTICS_EMBED_URL 指向分析站 HTTPS origin，分析站 ANALYTICS_EMBED_PARENT_ORIGIN 指向运管站 HTTPS origin，分别设置 OPS_ANALYTICS_EMBED_SKEY_SECRET 与 ANALYTICS_EMBED_SKEY_SECRET 为同一专用密钥。运管站登录后配置 iframe/相关系统入口为 /analytics/embed?page=overview|logs|rank；现有超管鉴权签发90秒有效一次性 SKey，通过 URL fragment 传给 Portal，不发送长期密钥。分析站签名验证、Redis 防重放、独立只读 HttpOnly 会话、精确 frame-ancestors 白名单，页面只展示主体。普通 RBAC 用户暂不自动获得全仓权限；禁止嵌入会话修改配置、同步、备份、回退和全局取消任务。需同站 HTTPS 或允许嵌入 Cookie 的浏览器；第三方 Cookie 被阻止时使用受控同站部署。部署代理不可再额外覆盖为 DENY。

## K8s
`deploy/k3s/` 提供 Kuboard 可直接编辑的独立 StatefulSet、Service 和 Secret 示例。scripts/maintenance/deploy-analytics-site.sh 读取前两份清单，默认只输出 YAML，指定现有 New API namespace、镜像、节点、独立 hostPath、Secret、端口；显式 --apply 才执行 server dry-run 和 apply。单副本、节点固定、非 root、1C/1GiB、ClusterIP、现有独立 Redis 与只读 PG 配置。Secret 由运维另行提供，不写入脚本；拒绝隐式迁移现有 PVC 或节点。真实部署与浏览器嵌入仍待镜像环境验收。


## Request ID 日志详情兼容（切流前必须验收）

实际调用方 ops-site/internal/shell/upstream/client.go LogList 使用 GET /api/log/，trace handler 以 request_id 查全类型，分页 p/page_size，外层 success/message/data.page/page_size/total/items。分析站新增同路由、请求ID或上游ID精确查找、既有过滤参数、分页/时间倒序；以固定 New API /api/user/self 校验同一 Authorization/session、New-Api-User 和管理员身份，不接受普通用户或 Portal 会话代替。只查询已发布 Parquet，无 PG 日志查询回退。由 ANALYTICS_LOG_COMPAT_ENABLED=1、ANALYTICS_LOG_COMPAT_ACK=isolated-redacted-compatibility-test、ANALYTICS_LOG_COMPAT_AUTH_ORIGIN、ANALYTICS_LOG_COMPAT_SOURCE_FROM 配置隔离测试；无日期查询按明确认证的 PG 保留起点查询，覆盖不足、未知原始 ID、超时或过大结果明确拒绝。同步以后新行记录原始 site/source_id 及全部 common 类型原始 request ID；旧事实的缺失来源不可猜测。

**尚非无损替换**：原仓库有意裁剪/脱敏 content、other 并归一化 site/source_id，旧备份无法还原任意 JSON、原始内容及未保留的身份。接口保持字段名称/类型，但明确 X-Analytics-Log-Detail: redacted，仅提供已有安全字段；不擅自解除脱敏、暴露任意上游私密字段。旧行必要时回放，必须拿真实调用结果验证字段和链路，确认业务接受脱敏细节，才可批准运管站将精确 request-id 请求路由到分析站；不代理无 request_id 的一般日志列表。当前不修改运管站日志调用地址或生产 Nginx。


## 第十项：统一在线配置中心

新增稳定目录上的版本配置注册表、脱敏差异预览、连接校验、热更新及待重启配置、保留历史与回退。所有在线配置须经过同一 allowlist 及现有约束。部署层仍控制硬限制、安全确认和数据目录。参见 [runtime-config.md](runtime-config.md)。
