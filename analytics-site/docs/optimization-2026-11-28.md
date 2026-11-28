# Analytics 11-28 九项优化实施记录

基线 PR #15 / 2c6cbb7d；不修改 New API 主干，不自动切流。需求：对客 API 资源隔离、历史日级预热、历史缓存失效、协议缓存命中率、排行下钻及展示、三页筛选、运管嵌入、K8s 部署、Request ID 详情兼容。

## 第一阶段：客户查询通道

对客 self-ranking 独立 QueryJobs 单槽、独立只读 DuckDB Store（固定调用方快照、共享 immutable 文件、独立 self-query-work 临时目录）；管理端后台任务不能获取该队列的客户结果。仍经过 New API 原有用户鉴权。Redis 命中不进入计算通道；冷查询在独占维护期间拒绝，常规同步不阻断，管理员长查询不占客户队列和引擎槽。现有并发/超时保护保留。

默认对客 DuckDB 128 MB、1 线程、256 MB spill，可通过 ANALYTICS_SELF_RANKING_MEMORY_MB / ANALYTICS_SELF_RANKING_SPILL_MB 配置；从容器可用 DuckDB 内存总上限预留，管理端实际预算相应裁剪，显式保存或批量维护配置必须遵守剩余额度。最低各 128 MB，过小容器拒绝启用。CPU、磁盘仍共享 cgroup，不能保证任意大查询无等待或超时；1C/1GiB 真实并发、RSS 与 spill 压测未验收。Redis 独立预算不变。关闭 self-ranking 时不预留资源。
