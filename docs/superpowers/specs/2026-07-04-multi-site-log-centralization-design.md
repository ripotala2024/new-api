# 多区域站消费日志中心化 设计文档

- 日期：2026-07-04
- 状态：待评审（Design Approved，待写实施计划）
- 范围：new-api 多区域业务站的逐条消费明细汇总到一个中心库，用于统一出账单与用量分析

---

## 1. 背景与目标

未来将部署多个 new-api 区域业务站，需要一个统一的地方汇总所有站的消费日志，便于统一分析与出账单。

初期业务站规划：

| 站点标识 | 业务站 | 位置 |
|---|---|---|
| `zy-cn` | 智源国内站 | 北京 |
| `zy-intl` | 智源国际站 | 新加坡 |
| `lm` | 灵妙业务站 | 北京 |

日志中心：**新加坡**。

### 核心诉求

1. **写入延迟**：各区域本地日志必须写入；跨区域到中心采用**异步**同步，绝不阻塞请求主链路。
2. **总分关系**：区域站（分）与中心库（总）数据不要求强一致，是汇总关系，因此 PG 原生流复制（要求主从一致）不适用。
3. **统一管理与分析**：中心库主要用于分析和出账单，优先复用现成 BI 分析页面。

### 已确认的关键决策

- 中心库出账单需要**逐条消费明细**（非仅聚合用量）。
- 数据规模：现小未来大，方案须能平滑扩容、不中途换存储。
- 同步管道：**管道 A**（外部采集器 Vector + 中心 ClickHouse），new-api 侧接近零改。
- 分析页面：**Metabase**（对非技术人员出账单/报表友好）。
- 站点区分：业务站 `Log` 表新增 **`Site` 字段**。
- 中心库明细保留：**180 天 TTL**；月度聚合物化视图**永久留存**。
- 部署：**k3s**；ClickHouse 用 StatefulSet+PVC；schema 初始化用 **init Job + ConfigMap SQL（幂等）**。

---

## 2. 总体架构与数据流

```
┌── 北京 ─────────────────────┐        ┌── 新加坡 ──────────────────────────┐
│ 智源国内站  site=zy-cn        │        │ 智源国际站  site=zy-intl            │
│  new-api + LOG_DB(本地PG)    │        │  new-api + LOG_DB(本地PG)          │
│  + Vector                    │        │  + Vector                         │
│                              │        │                                   │
│ 灵妙业务站  site=lm          │        │      ┌──────────────────────┐     │
│  new-api + LOG_DB(本地PG)    │        │      │ 中心 ClickHouse         │     │
│  + Vector                    │        │      │  consume_log(明细,180d) │     │
└──────────┬───────────────────┘        │      │  consume_log_monthly(永久)│    │
           │ 跨境(京→新)                  │      └───────────┬────────────┘     │
           │ Vector 磁盘缓冲+续传+批量+TLS  │                  ▼                 │
           └──────────────────────────────┼──► ┌──────────────────────┐       │
                                           │    │ Metabase(出账单/分析)  │       │
   zy-intl 与中心同区,基本无跨境            │    └──────────────────────┘       │
                                           └───────────────────────────────────┘
```

### 数据流

1. 每个业务站的 new-api 照常**同步写本地 `LOG_DB`（PG）**，延迟为本地网络级别（亚毫秒~数毫秒）。
2. 每站旁的 Vector 进程**增量读本地 `log` 表**（按 `id` 游标），批量写中心 ClickHouse。
3. 跨境（京→新）链路由 Vector 磁盘缓冲 + 重试兜底，断网暂存、恢复补发，**不影响请求主链路、不丢账单**。
4. 中心 ClickHouse 明细表触发物化视图，自动增量维护月度聚合表。
5. Metabase 直连 ClickHouse，出分站/汇总账单与用量分析。

### 关键性质

- **写入延迟**：区域站只写本地库，彻底规避跨境同步写风险。
- **总分关系**：中心 CH 是只增明细汇总（总），各区域 PG 是本地权威且可查（分）。非主从复制，不要求两边一致，绕开 PG 流复制的一致性约束。
- **权威源**：本地 PG 始终是权威源；中心丢失/损坏/重建都可从本地 `log` 表按 `id` 重扫回填。
- **new-api 改动**：仅 `Log` 表新增 `Site` 字段（约 30 行），其余零改。

### 中心位置权衡（记录备查）

中心放新加坡意味着两个北京站数据跨境出境。若出账单/分析主要在国内、或合规要求数据留境内，中心也可放北京（届时变为 zy-intl 单条跨境入境）。当前决策：**中心在新加坡**。需确认数据出境合规口径；技术上 Vector 传输启用 TLS。

---

## 3. 中心 ClickHouse 表设计

### 3.1 明细表 consume_log

字段镜像 new-api `Log` 结构（`model/log.go`）+ `site` 列。`Log.Id` 为各站本地自增，跨站会撞号，故中心主键用 `(site, ..., request_id)`，`id` 仅作溯源保留。

```sql
CREATE TABLE IF NOT EXISTS consume_log
(
    site               LowCardinality(String),   -- 来源站: zy-cn/zy-intl/lm
    request_id         String,
    id                 Int64,                     -- 各站本地 id(溯源,非主键)
    user_id            Int32,
    created_at         DateTime,                  -- 由 log.created_at(unix秒)转换
    type               Int8,                      -- 2=consume 6=refund 等
    content            String,
    username           LowCardinality(String),
    token_name         String,
    model_name         LowCardinality(String),
    quota              Int64,
    prompt_tokens      Int32,
    completion_tokens  Int32,
    use_time           Int32,
    is_stream          UInt8,
    channel_id         Int32,
    token_id           Int32,
    `group`            LowCardinality(String),
    ip                 String,
    upstream_request_id String,
    other              String                     -- 原样存 JSON,按需解析
)
ENGINE = ReplacingMergeTree                        -- 相同 request_id 去重(幂等)
PARTITION BY toYYYYMM(created_at)                   -- 按月分区,便于出账单/清理
ORDER BY (site, created_at, request_id)             -- 分站+时间序
TTL created_at + INTERVAL 180 DAY                   -- 明细 180 天自动过期
SETTINGS index_granularity = 8192;
```

设计要点：

- `site`/`username`/`model_name`/`group` 用 `LowCardinality`，压缩近零成本、`GROUP BY` 高效。
- 排序键 `(site, created_at, request_id)` 命中"某站某时间段汇总"的账单主查询。
- `ReplacingMergeTree` 按排序键去重：Vector 重试重投时相同 `request_id` 自动保留一份。
- `quota` 为整数额度（new-api 内部即整数），无浮点精度问题，对账安全。
- 存储量级参考：单条明细 CH 压缩后约 100–200 字节；180 天现小阶段（日增约 15 万）≈ 2700 万行 ≈ 3–6GB，压力极小。

### 3.2 月度聚合物化视图（部署在中心，非业务站）

明细 180 天过期，但月度账单汇总永久保留。物化视图在中心 ClickHouse 内建一次，之后 CH 自动增量维护，业务站无感、无定时任务。

```sql
CREATE TABLE IF NOT EXISTS consume_log_monthly
(
    month       Date,                        -- 每月1号
    site        LowCardinality(String),
    user_id     Int32,
    model_name  LowCardinality(String),
    `group`     LowCardinality(String),
    total_quota             Int64,
    total_count             Int64,
    total_prompt_tokens     Int64,
    total_completion_tokens Int64
)
ENGINE = SummingMergeTree                     -- 相同维度自动累加
ORDER BY (month, site, user_id, model_name, `group`);

CREATE MATERIALIZED VIEW IF NOT EXISTS consume_log_mv TO consume_log_monthly AS
SELECT
    toStartOfMonth(created_at) AS month,
    site, user_id, model_name, `group`,
    sum(quota)              AS total_quota,
    count()                 AS total_count,
    sum(prompt_tokens)      AS total_prompt_tokens,
    sum(completion_tokens)  AS total_completion_tokens
FROM consume_log
WHERE type IN (2, 6)                          -- 消费+退款计入账单
GROUP BY month, site, user_id, model_name, `group`;
```

注意：物化视图只对**创建之后新写入**的数据生效（插入触发器）。正确顺序是**先建明细表和物化视图，再让 Vector 灌数据**。视图创建前的历史明细需 `INSERT INTO consume_log_monthly SELECT ... FROM consume_log GROUP BY ...` 回填。

---

## 4. 业务站改动：Log 表 Site 字段（唯一的 new-api 代码改动）

`Site`（跨区域站标识）与现有 `common.NodeName`（站内节点/实例标识）语义不同：一个站内 k3s 多 pod 的 `NodeName` 各异，但 `Site` 应相同。因此必须新增独立 `Site` 字段，不可复用 `NodeName`。

### 4.1 新增环境变量 SITE_NAME → common.SiteName

仿 `common/node_identity.go` 的 `NODE_NAME` 模式。

```go
// common/site_identity.go (新增)
var SiteName = ""

func InitSiteIdentity() {
    if v := os.Getenv("SITE_NAME"); v != "" {
        SiteName = v
    }
    // 留空则中心侧视为 unknown,不阻断
}
```

部署注入：`zy-cn` / `zy-intl` / `lm`。main 启动时调用一次 `InitSiteIdentity()`。

### 4.2 Log 结构新增 Site 列

```go
// model/log.go, Log struct 末尾
Site string `json:"site" gorm:"index;size:64;default:''"`
```

- `default:''` + AutoMigrate：SQLite/MySQL/PG 三库兼容，老数据自动填空串，不破坏现有。
- 遵循项目规范：字符串默认空串安全，不引发重复 ALTER。

### 4.3 统一出口 createLog 注入

```go
func createLog(log *Log) error {
    ensureLogRequestId(log)
    if log.Site == "" {
        log.Site = common.SiteName
    }
    return LOG_DB.Create(log).Error
}
```

在唯一出口 `createLog` 注入，覆盖 `RecordConsumeLog`/`RecordTaskBillingLog`/`RecordTopupLog` 等所有构造点，不漏不重复。

### 4.4 改动量与守卫

- 合计约 30 行：新增小文件（~20 行）+ Log 加 1 字段 + createLog 加 3 行 + main 调用一次。
- 不碰 Log 现有字段、不碰写入时序、不碰主链路性能；本地 `LOG_DB` 照旧同步写，`Site` 仅多带一列。
- AutoMigrate 自动加列，零破坏性。

---

## 5. Vector 采集配置（本地 PG → 中心 CH）

每业务站旁运行一个 Vector（k3s 独立 Deployment，1 副本 + PVC）。

### 5.1 增量游标

- 用 `id`（本地自增、单调、有索引）做游标，不用 `created_at`（秒级会漏读/重读）。
- `WHERE id > :cursor AND type IN (2,6) ORDER BY id LIMIT N`。
- `last_id` checkpoint 持久化到 PVC，重启续读，不重头扫。

### 5.2 配置骨架（示意，完整版在实现阶段交付）

```toml
[sources.local_log]
type = "postgres"
endpoint = "postgres://...@localhost:5432/newapi"
query = "SELECT * FROM logs WHERE id > :cursor AND type IN (2,6) ORDER BY id LIMIT 5000"
cursor_column = "id"
scan_interval_secs = 5

[transforms.tag_site]
type = "remap"
inputs = ["local_log"]
source = '.site = if is_null(.site) || .site == "" { "${SITE_NAME}" } else { .site }'

[sinks.central_ch]
type = "clickhouse"
inputs = ["tag_site"]
endpoint = "https://ch.central-sg:8123"
database = "logs"
table = "consume_log"
skip_unknown_fields = true
[sinks.central_ch.batch]
max_events = 5000
timeout_secs = 10
[sinks.central_ch.buffer]
type = "disk"
max_size = 268435488   # ~256MB 跨境断网兜底
when_full = "block"
[sinks.central_ch.request]
retry_attempts = 10
[sinks.central_ch.tls]
enabled = true         # 跨境数据出境加密
```

### 5.3 可靠性

- 磁盘缓冲 + 重试：跨境抖动/短时断网数据暂存本地，恢复补发；Vector 独立进程，请求主链路不受影响。
- 去重：中心 ReplacingMergeTree 按 `request_id` 幂等，Vector 重投双保险。
- checkpoint：`last_id` 持久化 PVC，pod 重启不丢进度。

### 5.4 部署约束

- Vector 副本**只能 1 个**：多副本各自维护游标会重复读。高可用靠 k3s 重启 + PVC 保状态。
- CH 单实例（StatefulSet 1 副本 + PVC）满足现阶段；集群化（分片/副本）是未来大阶段的事，现在不上。
- 权衡：Vector postgres source 是轮询增量（非 CDC 读 WAL），有 `scan_interval`（默认 5 秒）到账延迟；异步汇总出账单场景可接受。将来需秒内实时再换 Debezium CDC。

---

## 6. 部署（k3s）

### 6.1 中心（新加坡）

- ClickHouse：**StatefulSet + PVC**（有状态，数据必须持久化）+ Service（:9000 原生给 Vector，:8123 HTTP 给 BI）。
- schema 初始化：**init Job + ConfigMap SQL**，幂等（`CREATE ... IF NOT EXISTS`），重跑无副作用。ConfigMap 含 3 段 DDL：明细表、月度聚合表、物化视图。
- Metabase：Deployment，元数据库复用一个小 PostgreSQL（勿用自带 H2）。资源起点 `requests: 512Mi / limits: 2Gi`。
- 起步用 init Job；schema 频繁演进后再升级到 ClickHouse Operator（Altinity）。

### 6.2 业务站侧

- 每站 Vector：Deployment（1 副本）+ PVC（磁盘缓冲 + checkpoint）+ 配置 ConfigMap。
- new-api 注入 `SITE_NAME` 环境变量。

---

## 7. 错误处理与失败边界

| 故障点 | 行为 | 后果 | 兜底 |
|---|---|---|---|
| 本地 PG 写失败 | new-api 现有 LogError,不阻断请求 | 该条本地日志丢 | 已有行为不改;扣费在主库独立完成不受影响 |
| 京→新 跨境断网 | Vector 磁盘缓冲暂存,恢复补发 | 中心到账延迟,不丢 | disk buffer 256MB + retry 10 |
| Vector 崩溃/重启 | 从 PVC checkpoint 续读 | 短暂停顿,不丢不重头 | checkpoint 持久化 |
| 重复投递 | ReplacingMergeTree 按 request_id 去重 | 无 | 幂等 |
| 中心 CH 宕机 | Vector 缓冲堆积,超上限 block 暂停拉取 | 恢复后补齐 | 缓冲 + 本地 PG 权威源可重扫 |

关键保证：**本地 PG 始终是权威源**，中心可随时从本地 `log` 表按 `id` 重建。

---

## 8. 监控

- **对账探针**：每站每日 `本地 PG count(type in 2,6)` vs `中心 CH count(where site=X)`，差值趋零（允许 scan_interval 在途）。持续 >0 告警——直接反映账单完整性。
- Vector 指标：buffer 使用率、投递失败率、checkpoint 滞后（`本地 max(id) - last_id`），暴露 Prometheus。
- Metabase 建"三站每日日志量"看板，肉眼发现断流。

---

## 9. 历史数据回填

- 首次上线：Vector 从 `id > 0` 全量扫本地历史 `log` 灌入明细表，自动触发物化视图聚合。
- 若视图晚于明细建立：`INSERT INTO consume_log_monthly SELECT ... FROM consume_log GROUP BY ...` 回填。

---

## 10. 测试与验证

1. **Go 单测**（业务站）：`Site` 随 `createLog` 注入——`SITE_NAME` 设值时写入该值；未设为空串；不覆盖已显式设置的 `log.Site`。AutoMigrate 后老数据 `site` 空串不报错（三库）。testify + 表驱动 + 确切值断言。
2. **本地集成**：docker PG 起一站，`SITE_NAME=test-a`，发消费请求，验证 `log.site='test-a'`。
3. **管道端到端**：最小 CH + Vector，灌 N 条 → 中心 `count==N`；重投验证去重不翻倍；断网模拟（停 CH → 发数据 → 缓冲 → 起 CH → 补齐）。
4. **账单聚合正确性**：明细求和 vs 月度聚合表求和，同维度金额相等（对账不变量）。

---

## 11. 交付物清单（实现阶段产出）

- **业务站代码**：`common/site_identity.go` + `Log.Site` 字段 + `createLog` 注入 + main 初始化 + Go 单测。
- **中心 k3s manifest**：CH StatefulSet+PVC+Service、init Job、ConfigMap（3 段 DDL）、Metabase Deployment（+小 PG 元数据库）。
- **每站 Vector**：Deployment+PVC、配置（增量读 + 缓冲 + TLS + 去重）。
- **运维**：对账/监控脚本 + 文档（部署顺序、回填、常见故障处置）。

---

## 12. 未决/需确认

- 数据出境合规口径（北京站日志出境新加坡）。
- 明细 TTL 180 天为初值，可随存储观察调整。
- 未来规模上升后：Vector→CDC、CH 单实例→集群、init Job→Operator 的升级路径已预留。
