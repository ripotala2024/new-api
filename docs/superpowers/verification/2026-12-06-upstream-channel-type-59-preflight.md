# 七牛视频与 Sub2API 的渠道编号冲突

旧私有主干 `f95abcb3743dcf13b6eb5cfa65e44a5a140b1448` 将渠道类型 `59` 用于七牛 Veo 视频。入口为 `/v1/video/generations`，旧轮询器按 `tasks.platform='59'` 处理任务。七牛渠道的启停、查看任务结果、按档位预扣、按实际时长结算及失败退款均涉及既有站点数据。

上游为 Sub2API 使用同一个持久化编号。它的同步 Relay 路由、余额查询和能力校验依赖该编号。两版本的 `constant/channel.go` 中，已命名且显式赋值的持久化数字只重用这一项。新版额外使用 60（New API）、61（Task Plugin）、62（vLLM）和 63（SGLang）。在创建于旧主干的数据库直接启用候选会把遗留七牛渠道解释为 Sub2API。混合来源的数据库里，空 Base URL、厂商域名、模型别名和数值编号都无法识别全部旧渠道。候选继续使用官版编号。

## 独立环境只读预检

从实际使用的旧版本导出一份独立脱敏副本，记录旧版本 SHA、备份来源和时间。在停止旧环境测试写入后，用副本的只读凭据运行 [SQL 清单](../../../scripts/database/upstream-channel-type-59-preflight.sql)。三个查询只返回门禁、渠道 ID、状态和任务计数。检查命令退出码，SQL 错误或缺少表时记为 BLOCKED。

```bash
preflight=scripts/database/upstream-channel-type-59-preflight.sql
# PG 测试副本。PGSERVICE 使用独立只读连接配置。
PGOPTIONS='-c default_transaction_read_only=on' psql -X -v ON_ERROR_STOP=1 "service=$FIXTURE_PGSERVICE" -f "$preflight"
# MySQL 测试副本。login path 使用已配置的只读账户。
mysql --login-path="$FIXTURE_MYSQL_LOGIN" --database="$FIXTURE_DB" --batch < "$preflight"
# SQLite 测试副本。
sqlite3 -batch -bail -readonly "$FIXTURE_SQLITE" < "$preflight"
```

| 结果 | 门禁 |
| --- | --- |
| `CLEAR_LEGACY_TYPE_59` | 此副本没有旧编号渠道或任务。记录证据后继续其他升级验收。 |
| `VERIFY_LEGACY_TASK_ARCHIVE` | 只剩已结束的旧任务。对照旧版验证原任务所属账号可读取历史任务、结果地址与最终账务，验证其他账号不可读，确认回滚后仍可查询。完成前保持待验证。 |
| `BLOCKED_LEGACY_TYPE_59` | 存在旧渠道或未完成的旧任务。包含已禁用渠道、没有对应渠道的待完成任务、缺失或未知状态。保持独立升级阻塞，直至七牛迁移方案验证通过，或业务方明确退役且旧版排空、退款和历史查询均验证通过。 |

这项检查的输入必须是确认来自旧私有主干的副本。对已经运行过上游版本或来源无法确认的库，先用旧版渠道登记和任务快照逐个确认归属。禁止以 URL、别名或 `type = 59` 做自动重写。

本地验证命令为 `python3 scripts/database/test_upstream_channel_type_59_preflight.py -v`。四项用例覆盖无关记录、已禁用旧渠道、孤立或状态异常的旧任务及终态任务归档门禁。数据库 CI 在 SQLite 和两个容器的连接级临时表上运行同一 SQL，仍需对实际 PostgreSQL、MySQL 或 SQLite 副本执行预检并保留结果。

## 有遗留数据时的验收前置条件

- 核对旧渠道 ID、真实上游、分组、模型映射、凭据、预扣回执及未结任务。测试副本之外不得写入数据。
- 七牛需要独立接入新版 Task Plugin 路径并保留旧 API 的公开任务 ID 和错误语义。选定迁移后逐条映射渠道和任务，避免旧编号覆盖官方 Sub2API。迁移脚本、回退方案、已排空任务和保留历史任务各自的处理需要在真实副本验证。
- 用隔离上游 fixture 覆盖异步提交、状态与结果两阶段轮询、过期结果、重复轮询、4/6/8 秒档位、各分辨率及声音组合、实际时长结算和失败退款。保存旧快照，恢复旧镜像和数据卷复测。
- 当前候选没有经验证的七牛适配器迁移。可以在新装或确认无七牛遗留的独立测试副本验证其他门禁。自动化构建和这些独立检查通过后，有七牛遗留的升级仍受此门禁约束。
