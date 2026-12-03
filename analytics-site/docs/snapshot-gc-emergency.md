# 快照磁盘增长 P0：停服安全回收与后续在线 GC

## 现状与范围

普通发布路径的 Store 只保留最近 8 个内存查询版本，旧 manifest 与 Parquet 没有磁盘回收。CURRENT 可能引用任意早期目录内的明细，不能按目录日期或快照 ID 递归删除。此次先交付不依赖新镜像的应急 CLI；**没有部署在线 GC，也没有调整同步/预聚合语义**。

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

## 验收记录

Linux 隔离环境，使用仓库相同 blob 内容（Git SHA 校验一致）：
- snapshot_gc_offline.py: a6359446c516daf2b41cc0ffadbf6f22982d27c2
- test_snapshot_gc_offline.py: 00e62b9a4a1e5ce1bfd60130201f25eb642906d6
- `python3 -m unittest discover -s analytics-site/scripts -p test_snapshot_gc_offline.py -v`（隔离目录等价运行）：10/10 通过。
- 现场 5300 版本规模尚未执行；未访问生产数据；未验证真实盘释放量。

## 后续正式修复的强制验收（未实现）

- 引入 Store 统一快照引用 lease。获取 manifest 与登记引用必须原子化；从任务入队到最终退出/取消才释放。覆盖普通查询/日志分页、独立客户通道、异步查询、账单预览确认与运行中账单、所有备份格式、回滚、历史导入/追平、修复与恢复。只依赖 8 版本/30 分钟会误删长任务，严禁如此上线在线 GC。
- 发布与回收互斥，使用 CURRENT + 保留版本 + 所有活跃 lease + 候选/维护状态的可达文件集合；异常 fail closed。设计固定根及恢复控制卷锁一致，保证崩溃恢复与重启。保留数量/时间与业务日志保留天数分离。
- 在线 GC 默认开启，初始建议 8 版、30 分钟保护、10 分钟周期、75% 预警、85% 优先触发；阈值可配置，分批限速、不得饿死查询/同步，磁盘极低时避免写入扩大。增加 Portal 检测、预览、执行、回收记录以及有效/保护/活跃/可回收物理空间。危险状态拒绝执行而非强删。
- 单独分析无变化同步仍需持久化源游标的原因，避免错误地跳过进度提交；评估 rank-state 和 overview-state 日级重建写放大及碎片合并，基于实际指标优化。
- 回归必须覆盖长于保护期的查询、排队任务、独立客户通道、导出/备份、GC 与发布并发、重启/恢复、共享文件、硬链接、磁盘低水位、故障注入，及 5300+ 版本的实际资源与吞吐。
