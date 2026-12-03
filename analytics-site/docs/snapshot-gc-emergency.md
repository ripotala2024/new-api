# 快照磁盘增长 P0：停服安全回收与后续在线 GC

## 现状与范围

普通发布路径的 Store 只保留最近 8 个内存查询版本，旧 manifest 与 Parquet 没有磁盘回收。CURRENT 可能引用任意早期目录内的明细，不能按目录日期或快照 ID 递归删除。本 PR 同时提供不依赖新镜像的应急 CLI 和服务内在线 GC；**生产尚未部署，在线模式默认 preview，不删除文件**。同步进度持久化保留，未调整日级预聚合语义。

## 应急操作（Linux 宿主机）

1. 确认这是分析站当前固定数据卷的真实宿主机路径（例如 `/data/analytics-site`），并核对独立恢复控制卷配置。不要选择备份目录、历史恢复目录或暂存目录。如果控制卷不同，必须显式传入 `--control-root`。确认可用的异地备份以及目标源绑定；若恢复或导入未完成，停止并先解决该状态。
2. 下载本分支脚本到数据卷以外的位置。用已认证的私仓 checkout 读取单文件即可，无需在满盘服务器克隆整个仓库。
3. 记录分析站 StatefulSet 原副本数，按生产维护流程缩容至 0，确认所有分析站进程和独立备份/维护进程退出；暂时禁止控制器/GitOps 自动重新拉起。不要停 PG、new-api 或 Redis，不要删除 WRITER.lock。仅暂停同步不够，仍有只读查询与后台任务。
4. 默认只做 dry-run，不写入/删除数据。以下路径必须替换为实际宿主路径：

```sh
python3 /tmp/snapshot_gc_offline.py --root /data/analytics-site
```

如果固定控制卷不同，两次执行都应附带 `--control-root /实际控制卷`。输出 current、retained_manifests、active_file_count、protected_file_count、expired_manifests、unreferenced_parquet、estimated_reclaim_allocated_bytes、plan_sha256。估计值按 st_blocks×512 和 inode 去重，只有所有硬链接都将被删才计入；CoW、外部打开句柄、文件系统保留块等可能使实际 df 变化不同。

5. 审阅输出并核对 CURRENT、保护版本、可回收空间。如与预期不符，停止，禁止手工 rm。如果确认，服务保持停止，使用刚才输出的完整 current 和 plan_sha256：

```sh
python3 /tmp/snapshot_gc_offline.py --root /data/analytics-site \
  --apply --expected-current '刚才输出的 current' \
  --plan-sha256 '刚才输出的 plan_sha256'
```

两次运行会分别获取同一个现有 Linux flock；执行前重新生成计划，任一候选文件指纹或保护集合变化即拒绝。30 分钟保护线移动也可能改变计划，需重新 dry-run。没有 force 选项。脚本仅删除匹配当前镜像格式的过期清单和无有效引用的 Parquet，先持久化清单删除，再删除数据文件；不会递归删除快照目录。保守保留不认识的文件、临时清单以及近期候选，不处理恢复备份、导出、PG、Redis、spill。锁缺失、运行中、无效受保护清单、符号链接、挂载、恢复切换或当前 bulk_checkpoint 时拒绝执行。仅校验受保护文件的存在/路径/清单字段及跨清单摘要一致性，不读取整个 Parquet 校验内容 SHA；完整内容校验由分析站启动执行。

6. 记录 `df -h /data/analytics-site` 和再次 dry-run 的结果。确认 CURRENT 未变化，恢复原副本数，检查启动完整性校验、当前覆盖起点、水位、经营总览、分类排行、日志列表和账单入口。若工具非零退出，不要盲目重试 apply；先重新预览。由于删除顺序，异常中断可能残留可回收垃圾。已回收的旧版本不会恢复，必要时从已验证异地备份恢复。此工具不承诺释放现场全部 24.2 GiB，也不消除之后的持续写入增长。

## 在线 GC（本 PR）

系统设置资源分组新增以下重启生效的配置；快照管理页展示磁盘水位、已保护物理块、可回收估计、预览、执行结果和最近执行记录（进程内状态）。

- ANALYTICS_SNAPSHOT_GC_MODE：off / preview（默认，仅扫描）/ manual（管理员确认后执行）/ auto（定时回收）。
- ANALYTICS_SNAPSHOT_GC_INTERVAL_SECONDS：600。
- ANALYTICS_SNAPSHOT_GC_BATCH：512（条目数）。
- ANALYTICS_SNAPSHOT_GC_WARN_PERCENT：75。
- ANALYTICS_SNAPSHOT_GC_URGENT_PERCENT：85。

回收保护 CURRENT、最近 8 版、30 分钟内文件、内存已知版本、活跃任务最早 generation 之后的全部版本；长任务可能导致额外保留。HTTP 入口、异步查询、客户队列、预热、账单和备份登记任务范围，直到任务真正退出才释放。发布与删除互斥，执行前再次验证引用根、候选指纹和 CURRENT；先删除过期清单并 fsync，再处理无引用 Parquet，不递归清理目录。预览扫描不占 DuckDB 执行槽；删除阶段仅在可获得门禁时限量进行，遇到导入、恢复、维护、资源压力或发布竞争则延后。连续忙碌时不能保证及时释放或磁盘硬上限。未知文件保守保留。当前不改变已有查询快照版本过期语义，也不承诺日级预聚合写放大已消除。

## 验收记录

2026-12-03，提交 34297cad049af1285ef0be1cc64306cca697dee8 的 [GitHub Actions 实际日志](https://github.com/ripotala2024/new-api/actions/runs/47008892650)：
- Go mark-and-sweep 独立包 race 测试 10/10 通过，包括合成 5300 份清单场景（不是生产 22 GiB Parquet 压测）。
- Python 离线脚本 10/10 通过。
- K3s ZIP 一致性及安装器回归通过。
- 全镜像集成构建、Portal 与真实任务生命周期端到端验收尚待结果：[镜像 CI](https://github.com/ripotala2024/new-api/actions/runs/47008892645)。

## 上线门禁

在独立镜像站通过完整构建与集成验证后，先以 preview 核对 CURRENT、保护集合、可回收量；再做 manual 小批回收并逐项对账；确认客户查询、账单、备份、同步、修复、恢复及任务取消安全后才允许切换 auto。生产存量优先按前述停服流程处理。未访问或修改生产数据，实际释放量尚未验证。

仍需独立处理日级预聚合重建写放大、长期繁忙时回收饥饿及实际规模资源验收。在线执行记录当前不跨重启保存。
