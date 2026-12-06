# 七牛视频类型 659 登记与旧库迁移

项目预留 `650–699` 给私有渠道类型，目前在该区间登记七牛视频 `659`。这项预留只约束本项目。后续同步上游时继续比较整个类型表和异步任务的平台映射。

| 项目 | 旧私有主干 `f95abcb3743d` | 集成候选 |
| --- | --- | --- |
| 七牛视频渠道 | `channels.type = 59` | `channels.type = 659` |
| 七牛视频任务 | `tasks.platform = '59'` | `tasks.platform = '659'` |
| 上游 Sub2API 渠道 | 无 | `channels.type = 59` |

`channels.id` 是渠道记录主键，`tasks.channel_id` 和 `abilities.channel_id` 引用它。迁移保留这些关联和对外 `task_id`。渠道配置、模型映射、分组、任务状态、结果和扣费回执继续沿用原记录。渠道编号的归属以来源版本、渠道清单和任务历史为准，域名、空 Base URL 或模型名称不足以证明归属。

## 视频类型复查

对照旧私有主干与更名前候选 `02be389c2e8c` 的全部显式类型值。旧版有 56 个值，候选有 60 个值，均计入 `Unknown=0`。55 个旧值的归属一致，`59` 是唯一同号不同义。上游新增的 `60` 至 `63` 分别是 New API、Task Plugin、vLLM 和 SGLang。本表覆盖仓库定义，独立环境仍需核对自行安装的插件是否声明了 `659`。表中的旧任务平台值由候选路由关联到对应插件，保留原数据库编号。

| 渠道 | 保留类型 | 旧任务平台的候选路由 |
| --- | --- | --- |
| Seedance 和豆包视频 | 火山引擎 `45`、豆包视频 `54` | `doubao` |
| 即梦 | `51` | `jimeng` |
| Grok 视频 | `48` | `xai` |
| Gemini Veo、Vertex AI Veo | `24`、`41` | 分别为 `google`、`vertex-ai` |
| 可灵、Vidu、Sora、MiniMax | `50`、`52`、`55`（通用 OpenAI 渠道也可用 `1`）、`35` | 分别为 `kling`、`vidu`、`sora`、`hailuo` |
| 通义视频 | `17` | `alibaba` |

即梦渠道模型列表保留图像模型及启用插件的视频模型。候选为旧客户端保留 `/jimeng/?Action=CVSync2AsyncSubmitTask` 和 `CVSync2AsyncGetResult` 的提交与查询契约，同时提供 `/jimeng/api/common/v3/submit_task_v2` 和 `/jimeng/api/common/v3/get_result_v2`。候选即梦插件通过 New API 渠道调用对端时仍使用 v3，升级时应核对仍在运行旧网关的对端。Gemini 配置非默认 API 版本时，应在旧任务副本核对轮询版本。Seedance 2.5 的旧倍率计费路径与候选中的部分分辨率档位存在差异，需使用站点实际生效的计费配置做对账。上述验收继续沿用表中的类型号。

旧 Sora 已完成任务若保存的是旧网关 `/v1/videos/{task_id}/content` 地址，候选按原渠道和上游任务 ID 读取文件。回归覆盖 `1` 和 `55` 渠道、`private_data.result_url` 和旧 `fail_reason` 两种存储路径，以及控制台签名播放。该兼容路径要求原渠道仍可定位且凭据有效。OpenAI 官方 Videos API 已于 2026 年 9 月 24 日停止服务，历史视频仍需由可用的兼容上游提供。独立验收抽样检查现网实际渠道和历史文件留存情况。[OpenAI 停用公告](https://help.openai.com/en/articles/20001152-what-to-know-about-the-sora-discontinuation)

### 即梦与 Sora 的隔离云回归

运行实际 New API 网关、一次性 SQLite 数据库和本机模拟上游。基线 `8294025b47e75e1331be913143c81b3baf84a2da` 的两个旧即梦 Action 均返回 307，重定向后收到前端 HTML。两种旧 Sora 历史任务直连均返回 410，控制台签名地址读取均返回 404。

修复后，旧即梦接口提交返回 200 和公开任务 ID，按该 ID 查询能等到 `SUCCESS`，重启网关后仍可查到。旧 Action 和现行 v3 接口各完成一次提交和一次上游查询，分别扣费一次。定向回归还覆盖历史平台 `51` 的在途任务和现有模型映射。Sora 两种旧记录均通过所有者直连、签名 Range 206 和视频内容校验，其他用户收到 404。Chromium 登录实际 New API 控制台，在任务日志中打开两条历史记录，均播放了合成 H.264 MP4。

即梦云回归使用已声明的 `jimeng_vgfm_t2v_l20`。如站点在旧渠道直接配置了自定义 3.0 模型名，独立验收应对照候选插件的模型声明、渠道映射和价格，逐一提交实际使用的型号。回归使用模拟上游与合成记录，真实厂商响应、已退役上游、部署配置及现网视频有效性待在独立环境确认。

## 只读预检

从实际旧版本备份还原独立脱敏副本。记录来源版本完整 SHA、备份标识和时间，停止副本写入后用只读凭据运行 [SQL 清单](../../../scripts/database/upstream-channel-type-59-preflight.sql)。三段查询返回升级门禁、渠道类型和 ID、关联渠道类型及按任务状态汇总的数量。先用它盘点旧快照，再用它复核同一副本迁移后的结果。SQL 执行失败、来源版本不明或发现数据来自混合版本时，G3/G5 记为 BLOCKED。

```bash
preflight=scripts/database/upstream-channel-type-59-preflight.sql
PGOPTIONS='-c default_transaction_read_only=on' psql -X -v ON_ERROR_STOP=1 "service=$FIXTURE_PGSERVICE" -f "$preflight"
mysql --login-path="$FIXTURE_MYSQL_LOGIN" --database="$FIXTURE_DB" --batch < "$preflight"
sqlite3 -batch -bail -readonly "$FIXTURE_SQLITE" < "$preflight"
```

| 输出 | 验收处理 |
| --- | --- |
| `CLEAR_LEGACY_TYPE_59` | 没有待核查的七牛类型记录。保存结果后继续其他升级验收。 |
| `BLOCKED_LEGACY_TYPE_59` | 存在旧类型渠道或旧版未结任务。确认归属并演练迁移后才能启动候选。禁用渠道也需盘点。 |
| `VERIFY_LEGACY_TASK_ARCHIVE` | 只有旧版终态任务。核对归属、用户隔离、结果与账务，并记录迁移的主键范围。 |
| `BLOCKED_MIXED_QINIU_TYPES` | 两种类型同时出现。核对源头、现场版本和既有迁移记录，暂停写入和后续升级。 |
| `VERIFY_MIGRATED_TYPE_659` | 只看到 `659`。仅在有迁移记录的同一副本上接受这一预期结果，并继续核对任务的所属渠道与轮询、结算。在未经迁移的旧快照中出现 `659` 时暂停核对占用情况。 |

第三段查询的 `current_channel_type` 为 `NULL` 表示未找到关联渠道。未结任务若缺少对应的七牛渠道，或显示其他渠道类型，先由旧版本确认是否能排空、退款或恢复关联，G3/G5 在完成前保持 BLOCKED。可核实来源的终态孤立任务单列验收结果读取和对账。该查询面向旧私有主干和迁移演练副本。在启用新版 Sub2API 后，合法的新 `59` 记录须通过版本和渠道清单判定。

## 人工迁移顺序

1. 在隔离副本完整演练。维护窗口开始时停止全部旧实例接单、后台轮询及相关写入。记录数据库、旧镜像、配置和数据卷的可恢复快照。停写确认后取得新鲜的只读清单。确认副本来自尚未运行新版的旧私有库后继续。混合版本的数据库需要另行验收行归属和迁移方案。
2. 从已核实的旧七牛记录生成两个去重列表，分别保存 `channels.id` 和 `tasks.id`，同时记录每个任务的 `channel_id`。`tasks.id` 是库内行主键。对照迁移前的类型、预期行数和状态。确认该批次没有 `659` 占用、不明来源记录及错配的未结任务。列表和验收证据保存内部编号、状态、计数和校验结论，凭据、请求原文、余额及原始金额留在受控系统。
3. 由运维人员在单个事务内复查并更新。PostgreSQL 用 `BEGIN`，MySQL 的 InnoDB 表用 `START TRANSACTION`，SQLite 用 `BEGIN IMMEDIATE`。下面的占位符应替换为经复核的主键列表，同一事务内对照预期行数，列表为空时跳过对应语句。变更范围限于两列。

   ```sql
   UPDATE channels
   SET type = 659
   WHERE type = 59 AND id IN (:verified_channel_ids);

   UPDATE tasks
   SET platform = '659'
   WHERE platform = '59' AND id IN (:verified_task_ids)
     AND channel_id IN (:verified_task_channel_ids);
   ```

   `verified_task_channel_ids` 来自同一份逐行任务清单。终态孤立任务完成独立归属复核后才可加入清单。各更新的影响行数或复核结果不符时执行 `ROLLBACK`。核对所选记录均已改为 `659`、其他渠道与任务未变化，并确认遗留 `59` 记录均有明确处置后才提交。提交后重复运行只读预检并保存两次结果。迁移保留 `quota`、`private_data` 和 `data` 原值，包括提交时的 `PerCallBilling`、用量和价格快照。另核对 `TASK_PRICE_PATCHES` 的模型配置并按原回执验收。
4. 提交后用候选镜像启动隔离环境，让各实例从已迁移的数据重新加载渠道配置。验收管理端能读取、编辑和启停 `659` 七牛渠道，确认 Sub2API 的 `59` 正常识别。用隔离上游完成 `/v1/video/generations` 提交、原 `task_id` 查询、两阶段轮询、成功和失败退款、重复轮询、4/6/8 秒档位及实际时长结算。覆盖终态历史任务结果和权限，并以台账核对已预扣任务的结算语义。

迁移事务提交前用 `ROLLBACK`。提交后如需回退，先停掉所有候选实例和任务写入，再恢复与旧镜像匹配的数据库、配置及数据卷快照。已接单或已结算时，单独核对并处置切换期间产生的任务和账务，再恢复流量。验收留存备份标识、事务影响行数、只读查询结论、功能及账务差额核对结果、回滚恢复结果。

本地预检使用 `python3 scripts/database/test_upstream_channel_type_59_preflight.py -v`。数据库 CI 在 SQLite、PostgreSQL 和 MySQL 的隔离 fixture 上执行同一份只读 SQL。旧库真实数据的迁移、轮询、对账和回滚仍需独立环境证据。
