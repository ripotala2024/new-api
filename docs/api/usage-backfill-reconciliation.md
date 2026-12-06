# 用量回查状态与管理员手动重算 API

这些接口为外部运维系统提供后端能力，不会自动对历史账单执行退款或补扣。

## 1. 回查状态落库

新消费日志新增 `usage_backfill_status` 列，并建立 `(usage_backfill_status, created_at)` 索引。
状态明细仍保存在 `other.admin_info.usage_backfill`。现有日志 API 的 `other` 是 **JSON 字符串**，调用方需要再解析一次。

```json
{
  "status": "failed",
  "source": "automatic",
  "reason": "usage_not_available",
  "attempts": 7,
  "elapsed_ms": 25800,
  "checked_at": 1794890000
}
```

| 状态 | 含义 |
| --- | --- |
| `not_needed` | 已有上游输入用量，未触发回查 |
| `success` | 回查成功，或管理员手动恢复用量并成功结算 |
| `warning` | 回查拿到可用用量并已结算，但上游日志明确记录了流异常，用量可信度受限 |
| `failed` | 查询、重算或手动结算失败；详情在 JSON 中 |
| `skipped` | 需要回查，但缺少上游请求 ID、地址或密钥等参数 |
| 空值 | 旧日志或没有回查状态的其他日志路径；不能解释为成功 |

自动回查成功保留原有 `admin_info.usage_backfilled_from_upstream=true`。
`local_count_tokens=true` 可能仅表示输出经过估算，并不等于输入和缓存丢失。
手动失败会记录 `manual_usage_backfill`，并标明 `lookup_failed`、`pricing_failed` 或 `settlement_failed`。

当业务站回查主站的 `GET /api/log/usage_by_request_id`，主站确认自己的流异常时，会按消费日志的上游请求 ID 和原渠道令牌尝试额外回查一次。例如主站的上游是 CCH 时，该 ID 就是 CCH 自己生成的请求 ID。额外回查限制为一级、最多 3 秒。CCH 接口支持已完成的 Claude Messages 用量，只返回同一令牌产生的记录。

拿到明确正常、可用且计量口径匹配的用量时，主站保留自身的 `stream_status`，另返回 `usage_recovered_from_upstream=true`。业务站按恢复的用量处理并保留异常证据。上游缺少接口或无法确认用量时，维持原来的查找和告警结果。

对于事务型 SQL 日志库，主站把首次确认的上游用量、上游请求 ID 和回查时间记录到 `other.admin_info.usage_lookup_recovery`。主站原结算完成且可以按原价格安全重算时，使用一次性调账凭证同步更正消费日志和账务差额。已有调账凭证继续生效。无法安全动账时，主站保留回查证据，业务站仍可使用这份用量。

新日志还保存管理员可见的价格快照、额度换算单位、原渠道密钥指纹和原结算状态。指纹不是渠道密钥。
旧日志不做全表回填；大表新增索引的耗时应在上线前评估。

## 2. 鉴权

使用 **管理员账号的系统访问令牌**，不是 `/v1/messages` 使用的模型调用令牌：

```http
Authorization: Bearer <ADMIN_ACCESS_TOKEN>
New-Api-User: <ADMIN_USER_ID>
```

沿用现有 `AdminAuth`：普通用户、未登录请求和不匹配的管理员 ID 无法调用。
管理员手动重算通过现有管理审计链路留痕。

## 3. 查询最近一分钟回查失败的消费日志

```http
GET /api/log/usage_backfill/failed
```

默认按日志的 `created_at` 查询服务器当前时间之前 60 秒内的 `failed`、`skipped`、`warning` 消费记录。
不包含跨站归档记录，不包含已修正为 `success` 的记录。`warning` 记录的 `other` 中包含上游流状态和结束原因。

可选参数：

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `start_timestamp` | `end_timestamp - 60` | Unix 秒；不是毫秒 |
| `end_timestamp` | 服务器当前 Unix 秒 | 分页时沿用第一次返回的时间边界 |
| `limit` | 100 | 1—200 |
| `after_id` | 0 | 使用上次返回的 `next_after_id` 继续取下一页 |

时间窗口最多 300 秒，以便外部系统进行少量重叠轮询并自行按 `request_id` 去重。
“最近一分钟”按消费记录创建时间计算，不按后续手动尝试的时间计算。

```json
{
  "success": true,
  "data": {
    "items": [],
    "has_more": false,
    "next_after_id": 0,
    "start_timestamp": 1794890000,
    "end_timestamp": 1794890060
  }
}
```

## 4. 针对一条日志手动回查、修正账单

```http
POST /api/log/usage_backfill/reconcile
Content-Type: application/json

{"request_id":"<业务站自己的 Request ID>"}
```

只接受本站消费日志。调用方不能指定用户、令牌、渠道、上游请求 ID、退款额或新扣费金额；这些都从原日志和服务器配置读取。

处理顺序：

1. 如已存在该请求的结算凭证，直接返回已有结果，必要时补写日志。
2. 根据原日志的渠道及密钥指纹，使用原上游请求 ID 回查用量，沿用渠道代理。
3. 按原日志保存的价格及倍率重新计算本站费用，**不直接使用上游站点的扣费金额，也不套用今天的价格配置**。
4. 以“新费用减旧费用”的差额，在主数据库事务中调整用户资金来源、令牌余额与累计用量、渠道和令牌部门累计用量。存在差额且日志缺少部门快照，或令牌当前部门与快照不一致时，返回冲突并要求先核账。
5. 原消费日志保留 ID、创建时间、请求次数及流异常信息，更新输入、输出、缓存拆分、费用和回查状态。

差额结算与“退回旧费再扣新费”经济效果相同，但中途失败不会留下已退款却未扣新费的状态。
不增加用户请求次数；不新建第二条消费记录。

```json
{
  "success": true,
  "data": {
    "status": "applied",
    "financial_applied": true,
    "already_applied": false,
    "refund_quota": 6307802,
    "additional_quota": 0,
    "receipt": {
      "id": 1,
      "request_id": "example",
      "old_quota": 7164080,
      "new_quota": 856278,
      "delta": -6307802,
      "log_updated": true
    }
  }
}
```

所有金额字段均为 New API 内部 **quota 整数**，不是人民币或美元。
`delta = new_quota - old_quota`；负数退还，正数补扣。
`refund_quota`、`additional_quota` 是本次调用实际调整的金额；重复调用均为 0，原始差额仍可在凭证中查询。

## 5. 管理员按最终美元金额调整

```http
POST /api/log/usage_adjustment
Content-Type: application/json

{
  "request_id": "example",
  "amount_usd": "0.001000",
  "input_tokens": 20,
  "cache_tokens": 3,
  "cache_creation_tokens": 0,
  "output_tokens": 8
}
```

该接口不查询上游，也不按 token 重新计价。`amount_usd` 是该请求最终应收美元金额，使用十进制字符串，必须大于等于 0 且最多 6 位小数。服务端按当前 `QuotaPerUnit` 四舍五入换算为 quota，再按差额调整用户余额与消费、令牌余额与消费、部门消费和渠道消费。

原请求明确标记为结算失败时拒绝调账。存在扣费差额时，部门归属使用与「同步上游」相同的检查。

`input_tokens` 和 `cache_tokens` 分别覆盖输入和缓存读取用量。`output_tokens` 可选，显式传 `0` 会将 `logs.completion_tokens` 清零，省略则沿用原值。`cache_creation_tokens` 可选，填写后覆盖缓存创建总量并移除旧 TTL 拆分。同一 `request_id` 只允许一次财务修正，重复请求返回原凭证且不再动账。

## 6. 回查响应中的上游流状态

`GET /api/log/usage_by_request_id` 的 `data.stream_status` 可选返回：

```json
{"status":"error","end_reason":"client_gone"}
```

旧日志或旧上游没有该对象时，下游不得把它解释为流正常。自动回查只有在该状态明确为 `error` 时才写 `warning`。

### 幂等和独立日志数据库

`usage_reconciliations.request_id` 有唯一约束，结算凭证与账务变更在同一个主库事务提交。
重复、并发调用或客户端没收到上次响应时，不会再次退款或补扣。同一请求成功结算后不会重新取一份用量再二次结算。

若日志与主数据同库，原消费日志也在同一事务更新。
若配置了独立 SQL 日志库，主库提交后才同步日志；日志更新失败返回：

```json
{"status":"applied_log_pending","financial_applied":true}
```

此时额度已经调整，调用方应再次调用同一个 `request_id` 补写日志，不能自行再退款。
重试会读取凭证并补日志，不重复动账。

### 无法安全重算的记录

- 上游查询失败：保留原金额和 token，只记录失败信息；可以稍后重试。
- 新费用更高，但用户或限额令牌余额不足：事务回滚，保留原账单。
- 原结算明确失败、令牌已删除或不属于原用户：拒绝自动修正。
- 历史日志缺失必需的价格，例如新取回的 5m/1h 缓存没有对应旧价格快照：拒绝猜价格。
- 多密钥渠道的旧日志没有密钥指纹，或原密钥已被移除：拒绝选择其他密钥冒充原请求。
- 订阅日志在预扣记录仍可核验、且属于同一订阅结算周期时支持差额调整，不退到钱包；已跨额度重置周期时拒绝修正旧周期。
- 支持普通文本/缓存的倍率计费、按次计费和仅依赖 token 的冻结表达式。图片、音频及依赖原始请求参数、请求头、时间的表达式缺乏完整快照时拒绝重算。
- 手动结算和失败游标接口支持 PostgreSQL、MySQL、SQLite；ClickHouse 日志库暂不支持这些写入及 ID 游标操作，会在动账前拒绝。

结算前后的原始快照保存在主库凭证中；原消费日志的 `other.admin_info.usage_reconciliation` 保存操作者、时间和前后金额，供审计使用。

接口即时修正消费日志和用户、令牌、渠道、部门的用量计数；历史 `quota_data` 柱状图汇总未在此接口中重建，排行榜可能需要等待现有缓存过期。
