# API 401 / 403 排查日志

## 存储位置

设置 `ERROR_LOG_ENABLED=true` 并重启网关后，API 鉴权拒绝及 Relay 最终返回的 401/403 会写入已有 `logs` 表，类型为 `type=5`（错误日志），额度为零。不需要新增表或列。

- 配置了 `LOG_SQL_DSN`：写入独立日志数据库的 `logs` 表。
- 未配置独立日志数据库：写入主数据库的 `logs` 表。PostgreSQL 默认 schema 下为 `public.logs`。
- 未开启 `ERROR_LOG_ENABLED`：不写数据库，仍输出 `request rejected:` 容器诊断记录。

此前 `TokenAuth` 主要输出容器错误文本；钱包/令牌预扣失败还会带有“不记录错误日志”的标记。本次在鉴权和 Relay 最终错误出口补充 401/403 的记录，不改变返回给客户端的错误格式、鉴权或计费结果。此前上游渠道错误已经产生记录时，不再为同一次最终拒绝重复插入。

## 记录内容

已有列保存 `request_id`、`upstream_request_id`、`user_id`、`token_id`、`token_name`、`channel_id`、`model_name`、`content` 等。`other` 中保存：

- `status_code`：401 或 403。
- `stage`：`access`（TokenAuth/分发等前置拒绝）、`authentication`（只读 Token 鉴权）、`billing`（用户额度或令牌预扣失败）、`relay`（其他最终 Relay 错误）。已经存在的渠道错误日志延续其原有字段。
- `error_type`、`error_code`、`request_method`、不含 query 的 `request_path`。
- `admin_info`：部门 ID、Key 的 HMAC 指纹、节点名和实例名、User Agent，以及当时已获取的用户/Token/部门状态。

无法识别 Key 时，用户和 Token ID 记为 0，用 HMAC 指纹和 Request ID 关联；不把用户提交的 ID 当作可信身份。尚未选择渠道的鉴权拒绝，`channel_id=0`，模型名可能为空，不能将其归到相邻成功请求的渠道。

新增记录不读取请求正文，不保存完整 API Key、Authorization 或 query。IP 沿用现有用户设置决定是否写入数据库。

## 查询

在实际日志数据库执行：

```sql
SELECT created_at, request_id, upstream_request_id,
       user_id, token_id, token_name, channel_id, content, other
FROM logs
WHERE type = 5
  AND request_id = '需要排查的 Request ID';
```

容器日志中检索同一个 Request ID 或 `request rejected:`。默认日志配置输出到 stdout/stderr；配置日志目录时也会同时写入轮转日志文件。

## 验证

以下为私有 main 的历史验证记录；November 上游集成候选适配了 RelayKit、LogOther 权限隔离与新版只读鉴权，新增/迁移的测试仍须在最终候选上重新执行。只读鉴权继续遵守上游对禁用令牌及 IP 白名单的限制。


- Token 禁用、令牌额度耗尽、用户禁用、部门禁用、未知或缺失 Key、只读 Token 鉴权失败均覆盖数据库与容器日志测试。
- 日志开关关闭时不落库，但保留容器诊断；成功请求不产生错误行。
- 钱包预扣/令牌预扣的原有“不记录”标记不再使最终 401/403 丢失；已记录的上游 401/403 不重复插入。
- 真实 Docker + PostgreSQL + Redis 的七个错误场景均验证到 `logs` 中对应 Request ID 的唯一 `type=5` 行。

```powershell
go test ./common ./model ./middleware ./controller -count=1
```

真实 PG 验证报告：`.cache/auth-cache-repro/20261117175022/test-output.txt`（本地实验材料，不随源码发布）。

本次没有修改现有运行容器或线上的配置；需要部署包含本次改动的版本，并显式开启错误日志开关，才能获得新增落库记录。
