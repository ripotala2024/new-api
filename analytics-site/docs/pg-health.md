# PG 健康检查与维护（第一阶段）

## 定位
在 analytics-site 的系统设置下新增 PG 健康与维护 TAB。基于原维护脚本和 [镜像报告](../../docs/maintenance/2026-11-27-PG维护测试报告与检修手册.md)，保留“已验证措施”与“候选参数”区别。不是新的 PG 管理员服务，不改变现有只读同步身份，不自动停服、提权、执行任意 SQL、修改 New API/Nginx/K3s。

## 检测内容

- 目标与权限：当前生效的 Source、来源绑定指纹、数据库/版本、恢复模式、只读事务、完整活动统计可见性。
- 参数：限定名单的 pg_settings 当前会话值、来源、单位、合法范围、context、pending_restart。客户端/角色/数据库覆盖可能与实际业务连接不同。
- logs：pg_class 的估算行数、可见页估计、表/索引大小、维护统计、request_id 列统计可见性、限定的表级 autovacuum 选项。权限不明、RLS 或缺失字段显示未知。
- 索引：logs、tasks 的有效性、B-tree 前导键、部分索引、扫描次数和大小；最多 200，截断时不宣称缺失。不查询实际业务数据、SQL 文本或索引表达式内容。
- 活动：集群客户端活动、打开事务、活跃 autovacuum、logs 冲突锁和 VACUUM 进度的观测值。没有 pg_read_all_stats 可见性则相关统计为未知，不能据此判定停服。权限充足也只是瞬时观测。
- New API 连接池、PG /dev/shm、PG 容器资源：现有 SQL 通道不能可靠判断，明确标记未检测，提供只读核验命令与 Kuboard 候选片段。不读取 K8s Secret。

`GET /api/analytics/v1/admin/pg-health` 仅正式管理员可访问、仅 mirror 模式可使用；不接受任意 DSN 或 SQL。复用当前已配置的只读 Source，固定系统目录查询分别在 READ ONLY 事务执行，每段 SQL 1.5s statement_timeout / 2s context，总请求 12s，连接关闭与 rollback 另有短清理上限。无业务 COUNT、EXPLAIN ANALYZE、轮询或自动维护。单进程一次检查并缓存约30秒；超时、无权限或连接失败不能误显示健康。无外部执行代理及新增依赖。

## 维护方案

镜像已验证：限速（成本节流而非物理 IO）普通 VACUUM public.logs 与定向 ANALYZE public.logs(request_id)。页面提供原有 verified-maintenance.sh 预检命令、单独 SQL、证据边界及人工停服确认指引。真实执行建议优先使用已验证脚本；不在 Portal 内运行写 SQL。
候选：logs 表 autovacuum_vacuum_scale_factor=0.02 / autovacuum_analyze_scale_factor=0.01、New API 池 30/10、PG /dev/shm 1Gi。差异不代表必须调整；保存原设置、审批并通过负载测试后再改。未提供未验证全局固定值、索引 DDL、VACUUM FULL 或 reset 统计按钮。90% 可见页关注提示仅用于界面提醒，不是性能门禁或已验证优化阈值。

## 后续维护执行通道（尚未启用）

必须另行批准身份与权限模型；PG 15 的普通 VACUUM/ANALYZE 需要相应维护权限。日常只读凭据不得升级为超级用户。可选临时独立维护通道应限制目标、允许动作、有效期、并发与超时，重新核实 PG 目标身份、真实业务停服、备份、事务、冲突锁、磁盘/WAL 余量。写操作需独立确认、前后检查、审计和取消/异常处理，失败不自动重试、不自动恢复流量。跨组件 K3s 修改继续由 Kuboard/管理员处理。

## 验收

```bash
cd analytics-site
go test -mod=readonly ./internal/mirror -run 'TestPGHealth'
# 可选：只使用明确授权的隔离 PG fixture，含 public.logs、public.tasks。
ANALYTICS_TEST_PG_HEALTH_DSN='<隔离只读 DSN>' go test -mod=readonly ./internal/mirror -run TestPGHealthIsolatedPostgres
cd web && npm ci && npm run build
```
浏览器用例见 qa/pg-health-browser.mjs。完整镜像及权限差异需真实隔离 PG 验收，不连接生产数据库。

取消检测（离开页面）不会将浏览器取消产生的结果写入30秒缓存。PG 参数检测事务还固定 search_path 为 pg_catalog, public；不读取 pg_stat_activity 的 SQL 文本。
