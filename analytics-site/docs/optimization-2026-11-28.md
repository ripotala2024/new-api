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
