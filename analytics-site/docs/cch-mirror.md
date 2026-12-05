# CCH 日志镜像与 DuckDB 分析契约

## 目标

每个业务站的 analytics-site 同时镜像本业务站的 New API 和 CC Hub 日志。CCH PostgreSQL 继续作为在线运行与事实来源，analytics-site 负责历史查询、重试链路分析、fake 200 统计和运维展示。

第一阶段只读 CCH PostgreSQL，不改变 CCH 请求转发路径，不从 analytics-site 直接修改账务。

## 数据边界

| 数据集 | 粒度 | 用途 |
| --- | --- | --- |
| `cch_request_fact` | 一条 CCH 请求 | 最终状态、fake 200、fallback 是否成功 |
| `cch_attempt_fact` | 一个 provider chain attempt | 渠道重试、供应商错误、渠道健康 |
| `cch_usage_fact` | 一条 usage ledger | CCH 用量证据和对账辅助 |

CCH attempt 不能当作客户请求计数。客户请求、计费和退款仍以 New API fact 为准。

## 关联 ID

镜像必须保存以下关联关系：

```
new_api.request_id
  -> new_api.upstream_request_id (当前 CCH 集成中为 cch_request_id)
  -> cch.message_request.cch_request_id
  -> cch.message_request.upstream_request_id (供应商 request id)
```

所有分析主键都要带 `source_site_id`，避免中国主站、国际主站及其他业务站的 ID 冲突。

## fake 200 规则

analytics-site 在本地 DuckDB 处理中解析 `provider_chain`，不在 CCH PostgreSQL 上执行 JSON 展开。

- `FAKE_200_*` 标记出现在顶层错误或 provider chain 错误字段中：`explicit_fake200_marker`
- 只有 `statusCodeInferred=true` 而没有标记：`status_inferred_only`
- fake 200 且最终状态为 2xx：`fallback_success_after_fake200`
- fake 200 且最终状态为非 2xx：`terminal_failure_after_fake200`
- 没有真实用量时只能是 pending/candidate，不能直接退款

当前仓库中的 `ClassifyCCHFake200` 和相关测试覆盖上述分类。历史记录若只保留了状态码而没有 provider chain，应标记为近似候选，不能视为确认退款。

## 同步原则

1. `message_request` 使用 `updated_at,id` 增量游标；如果旧版本没有 `updated_at`，使用最近修正窗口，并尽快补齐字段。
2. `usage_ledger` 不能只使用 `created_at,id`：CCH 会在请求后补时 upsert 同一条 usage 行。当前镜像通过 `message_request.updated_at`（并以 `usage_ledger.created_at` 兜底）推进 usage 游标，并把 `updated_at` 写入 Parquet。
3. 使用 keyset pagination，禁止 `OFFSET` 和大范围 JSONB 展开。
4. 每批有行数、字节数和 PostgreSQL statement timeout 限制。
5. 请求和 usage 记录允许后续更新；当前直接 PG reader 每轮回退 2 分钟重新读取并按更新时间去重。超过这个窗口的迟到修正要靠历史回扫；长期生产源应使用 CCH 的 HTTP archive cursor。
6. CCH PG 只使用独立只读账号，analytics-site 不写入 CCH。
7. CCH 原始响应、密钥、prompt 和不参与分析的敏感字段不进入镜像。
8. Parquet/manifest 原子发布，查询只读已发布快照。

## 原子快照发布

每轮同步先把三个数据集写入 `cch/.staging/<generation>/`。请求、attempt 和 usage 全部完成后，再把整轮目录原子重命名到 `cch/snapshots/<generation>/`，最后原子替换 `cch/manifest.json`。进程中断时，旧 manifest 和旧游标继续有效，未完成的 staging 目录不会进入分析查询。

DuckDB 查询必须先读取 `manifest.json` 中当前 generation 的文件列表，再读取对应的 snapshot 文件。不要直接 glob `cch/requests`、`cch/usage` 或 `.staging`。重复回放会产生新的不可变分片，查询按 `source_site_id + source_row_id` 或对应 usage 主键取最新版本去重。

## 账务边界

analytics-site 可以生成：

- fake 200 统计；
- fallback 成功统计；
- usage pending 列表；
- 退款候选列表；
- New API 与 CCH 的链路详情。

analytics-site 不直接扣款、退款或修改余额。运管平台的处理动作继续调用 New API 的 usage backfill/reconcile 或 usage adjustment；New API 仍然是账务权威。

## 分阶段实施

### Phase 1：契约与本地解析

- 增加 CCH fact 类型；
- 在 DuckDB 侧解析 fake 200 和 provider attempts；
- 用合成数据测试分类；
- 不改变生产 CCH 和账务行为。

### Phase 2：CCH 只读增量源

- 增加 CCH PG source；
- 独立请求、attempt、usage 三个游标；
- 加入修正窗口、断点、校验和失败重试；
- 生产先做只读镜像和回放验证。

### 生产源的进一步演进

当前 Phase 2 的直接 PG reader 是只读验证和过渡方案，仍然会产生受控的 CCH PG 读取。CCH 已有带游标的 `/api/v1/usage-logs/archive/capabilities`、`/changes`、`/snapshot` 管理接口；生产部署应优先让 analytics-site 拉取这个归档协议，或者由 CCH 先写本地 DuckDB/Parquet 再由该接口提供数据。这样 CCH 的分页、时间窗口、敏感字段白名单和更新语义由 CCH 自己控制，analytics-site 不再直连 CCH PG。直接 PG reader 保留为回退和联调工具，不作为长期统计入口。

切换前还有一个跨项目契约门禁：CCH 当前归档投影的 `routingSummary` 只保留供应商 ID、原因、状态码和时间，不包含 `FAKE_200_*` 原因或 `statusCodeInferred`。因此必须在 CCH 的归档白名单中增加脱敏的 `fake200Code`、`statusCodeInferred`、`isSyntheticFake200`（以及需要时的 attempt 级同名字段），否则分析站无法可靠地区分“普通 502”和“假 200 后内部推断为 502”。不得把原始响应体、完整 error message、密钥或 prompt 通过归档接口暴露。

### Phase 3：统一分析视图

- New API request fact 与 CCH request fact 按 `source_site_id,cch_request_id` 关联；
- 日志查询和 fake 200 查询迁移到 DuckDB；
- 运管平台增加 `cch_fake200` 异常类型。

### Phase 4：归档和账务回补

- 先确认镜像完整、可恢复、可回扫；
- 再逐步缩短 CCH PG 热数据保留；
- New API 通过 CCH lookup 获取确认用量并执行幂等结算；
- 不因镜像延迟直接退款。

## 当前 worker 配置

启用独立 worker 时设置 ANALYTICS_CCH_MIRROR_ENABLED=1，并配置 ANALYTICS_CCH_MIRROR_PG_DSN。默认复用 ANALYTICS_LOCAL_SITE，也可用 ANALYTICS_CCH_LOCAL_SITE 覆盖。批大小由 ANALYTICS_CCH_MIRROR_BATCH_SIZE 控制（默认 500），轮询间隔由 ANALYTICS_CCH_MIRROR_INTERVAL_SECONDS 控制（默认 60 秒）。未启用时不会连接 CCH，也不会改变现有 New API 镜像。

worker 将数据写入 analytics 数据目录下的 cch/requests、cch/attempts、cch/usage 三类 Parquet 分片，并在 cch/state.json 保存两个 keyset 游标。服务状态可通过 GET /api/analytics/v1/admin/cch-mirror/status 查看。

## DuckDB 查询示例

完整的 fake 200 统计、usage 对账候选和待核查 SQL 见 [`cch-fake200-queries.md`](cch-fake200-queries.md)。下面保留最小的去重示例：

请求分片可能因为 CCH 的 updated_at 修正而包含同一个 source_row_id 的多个版本，统计前应取最新版本：

    WITH latest AS (
      SELECT *, row_number() OVER (
        PARTITION BY source_site_id, source_row_id
        ORDER BY updated_at DESC
      ) AS rn
      FROM read_parquet('/data/cch/snapshots/<generation>/requests/*.parquet')
    )
    SELECT count(*) AS fake200_terminal_count
    FROM latest
    WHERE rn = 1
      AND fake200_detected
      AND terminal_failure;

用量总账也应按 source_site_id、usage_ledger_id 去重，并按 `COALESCE(updated_at, created_at) DESC` 保留后补后的版本；新旧分片混合读取时使用 DuckDB 的 `union_by_name = true`（进程在写文件后崩溃时可能留下孤儿分片）；attempt 分片用于重试链路分析，不能直接累加成客户请求数。
