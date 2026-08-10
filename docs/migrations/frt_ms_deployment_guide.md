# FRT 物化列性能优化部署指南

## 问题背景

生产环境 `logs` 表查询 FRT（First Response Time，流式请求首字时间）统计时触发 PostgreSQL 慢查询，导致数据库雪崩：

- **原查询**：`CAST(other::json->>'frt' AS DOUBLE PRECISION)` 实时解析 JSON
- **执行时间**：生产环境 9.5秒+（最近7天36万条流式日志）
- **影响**：使用日志页面统计面板查询时数据库负载激增

## 解决方案

将 `other` JSON 中的 `frt` 字段物化为独立列 `frt_ms`（DOUBLE PRECISION），配合索引消除 JSON 解析开销。

## 性能提升

### 测试环境验证（349万条本地数据）

| 数据量 | 旧方案（JSON解析） | 新方案（物化列） | 性能提升 |
|--------|------------------|----------------|---------|
| 33条 | 63.8 ms | 1.4 ms | **46倍** |
| 103万条 | 37.8 秒 | 5.4 秒 | **7倍** |
| 349万条（全量） | 测试中 | 测试中 | 预计 7倍 |

### 生产环境预期（540万条记录）

- **当前**：最近7天36万条查询耗时 9.5秒
- **优化后**：预计 **1-2秒**
- **提升比例**：**5-7倍**

### IO 优化分析

| 指标 | 旧方案 | 新方案 | 改善 |
|------|--------|--------|------|
| 单行读取宽度 | 530字节（完整JSON） | 8字节（数值列） | **66倍** |
| 103万条IO量 | 546 MB | 8.2 MB | **66倍** |
| JIT编译开销 | 4.4秒 | 1.3秒 | **3.4倍** |

## 部署步骤

### 前置条件检查

```bash
# 1. 确认当前 logs 表大小和数据时间范围
psql -U <user> -d <database> -c "
SELECT 
  pg_size_pretty(pg_total_relation_size('logs')) AS total_size,
  COUNT(*) AS total_rows,
  COUNT(CASE WHEN is_stream = true AND type = 2 THEN 1 END) AS stream_logs,
  to_timestamp(MIN(created_at))::date AS earliest_date,
  to_timestamp(MAX(created_at))::date AS latest_date
FROM logs;
"

# 2. 确认磁盘空间充足（需要额外约 5-10% 的空间用于索引）
df -h /var/lib/postgresql/data
```

### 步骤 1: 数据库迁移（按周分批执行）

#### 📋 执行方案概述

**数据回填**（19 周，每周 1-3 分钟）：
```bash
psql -U <user> -d <database> -f docs/migrations/frt_backfill_weekly.sql
```

**索引创建**（19 个独立索引，每个 0.5-2 分钟）：
```bash
psql -U <user> -d <database> -f docs/migrations/frt_index_weekly.sql
```

---

#### 🎯 执行方式选择

**选项 A：一次性执行（总耗时约 40-60 分钟）**
```bash
# 适合：周末维护窗口
psql -U <user> -d <database> -f docs/migrations/frt_backfill_weekly.sql
psql -U <user> -d <database> -f docs/migrations/frt_index_weekly.sql
```

**选项 B：分多天执行（每天 5-15 分钟）**
```bash
# 第一天：回填第 1-5 周
# 第二天：回填第 6-10 周
# 第三天：回填第 11-15 周
# 第四天：回填第 16-19 周
# 第五天：创建所有索引

# 手动执行：从脚本中复制对应批次的 UPDATE 语句到 psql 执行
```

**选项 C：逐周执行（最灵活，每次 1-3 分钟）**
```bash
# 每天凌晨执行 1-2 周的回填
# 从 frt_backfill_weekly.sql 中复制单周的 UPDATE 语句执行
# 回填完成后，再逐周创建索引
```

---

#### 📊 数据分布（本地测试环境）

| 批次 | 时间范围 | 记录数 | 预计回填 | 预计建索引 |
|------|---------|--------|---------|----------|
| 1 | 2026-03-16 ~ 2026-03-22 | 30,860 | <1分钟 | <1分钟 |
| 2 | 2026-03-23 ~ 2026-03-29 | 197,306 | 1-2分钟 | 1-2分钟 |
| 3 | 2026-03-30 ~ 2026-04-05 | 222,496 | 1-2分钟 | 1-2分钟 |
| 4-15 | 2026-04-06 ~ 2026-06-28 | ~2,500,000 | 各 1-3分钟 | 各 1-2分钟 |
| 16 | 2026-06-29 ~ 2026-07-05 | 289,752 | 2-3分钟 | 1-2分钟 |
| 17 | 2026-07-06 ~ 2026-07-12 | 83,485 | <1分钟 | <1分钟 |
| 18-19 | 2026-07-20 ~ 2026-08-16 | 33 | <1分钟 | <1分钟 |

---

#### ⚙️ 按周分批的优势

**数据回填**：
- 每周独立执行，可中断恢复
- `frt_ms IS NULL` 过滤避免重复回填
- 单次执行时间短，降低数据库负载

**索引创建**：
- 19 个独立的部分索引（按周划分）
- PostgreSQL 查询优化器自动使用 `Bitmap Index Scan` 合并
- 未来可以删除过期周的索引（如只保留最近 3 个月）
- 索引命名格式：`idx_logs_frt_w20260316`（w + 周起始日期）

**查询性能**：
- 查询时 PostgreSQL 自动选择相关周的索引
- 执行计划示例：
  ```
  BitmapOr
    -> Bitmap Index Scan on idx_logs_frt_w20260706  (2026-07-06周)
    -> Bitmap Index Scan on idx_logs_frt_w20260629  (2026-06-29周)
    -> Bitmap Index Scan on idx_logs_frt_w20260622  (2026-06-22周)
  ```

---

### 注意事项

- **CONCURRENTLY 关键字**：索引创建不阻塞正常 INSERT/UPDATE 操作
- **回填过程**：会产生临时负载，建议在低峰期执行
- **备份建议**：执行前建议创建数据库快照
- **监控建议**：执行期间监控 CPU、IO、磁盘空间
- **幂等性**：脚本可以重复执行（`IF NOT EXISTS` + `frt_ms IS NULL` 过滤）

### 步骤 2: 应用代码部署

```bash
# 1. 拉取最新代码
git pull origin main

# 2. 编译（确认包含最新的 model/log.go 和 service/text_quota.go）
go build -o new-api

# 3. 重启服务
systemctl restart new-api  # 或使用你的部署方式
```

**关键修改点**：
- `model/log.go`：`Log` 结构体添加 `FrtMs` 字段，查询改用物化列
- `service/text_quota.go`：新日志写入时自动填充 `frt_ms` 字段

### 步骤 3: 验证部署效果

```bash
# 1. 验证新日志是否正确写入 frt_ms
psql -U <user> -d <database> -c "
SELECT id, created_at, is_stream, frt_ms, other::json->>'frt' AS frt_from_json
FROM logs
WHERE is_stream = true AND type = 2
ORDER BY id DESC
LIMIT 5;
"

# 2. 对比查询性能（应该快 5-7 倍）
psql -U <user> -d <database> <<'EOF'
\timing on

-- 新方案（应该 1-2 秒）
SELECT
  COALESCE(AVG(frt_ms), 0) frt_avg,
  COALESCE(MIN(frt_ms), 0) frt_min,
  COALESCE(MAX(frt_ms), 0) frt_max
FROM logs
WHERE is_stream = true AND type = 2
  AND created_at >= extract(epoch from now() - interval '7 days')::bigint;
EOF

# 3. 检查索引使用情况
psql -U <user> -d <database> -c "
SELECT schemaname, tablename, indexname, idx_scan, idx_tup_read, idx_tup_fetch
FROM pg_stat_user_indexes
WHERE tablename = 'logs' AND indexname LIKE '%frt%';
"
```

### 步骤 4: 监控观察

部署后持续监控 1-2 天：
- 数据库慢查询日志（`log_min_duration_statement`）
- `logs` 表查询响应时间
- 使用日志页面统计面板的用户体验

## 回滚方案

如果部署后发现问题，可以快速回滚：

### 1. 应用层回滚（推荐优先执行）

```bash
# 回滚到上一个版本
git checkout <previous-commit>
go build -o new-api
systemctl restart new-api
```

**说明**：
- 代码回滚后，旧版本会继续使用 JSON 解析方式查询
- `frt_ms` 列保留在数据库中不影响旧版本运行
- 可以稍后再决定是否删除数据库列

### 2. 数据库回滚（可选）

如果确认不再需要 `frt_ms` 列：

```sql
-- 删除索引（可选）
DROP INDEX CONCURRENTLY IF EXISTS idx_logs_frt_ms;
DROP INDEX CONCURRENTLY IF EXISTS idx_logs_stream_created_frt;

-- 删除列（可选）
ALTER TABLE logs DROP COLUMN IF EXISTS frt_ms;
```

## 技术细节

### 数据库 Schema 变更

```sql
-- 新增列
ALTER TABLE logs ADD COLUMN frt_ms DOUBLE PRECISION;

-- 索引 1：按 frt_ms 值索引
CREATE INDEX idx_logs_frt_ms ON logs (frt_ms)
WHERE is_stream = true AND frt_ms IS NOT NULL;

-- 索引 2：复合索引（时间 + frt）
CREATE INDEX idx_logs_stream_created_frt ON logs (created_at, frt_ms)
WHERE is_stream = true AND frt_ms IS NOT NULL;
```

### 代码修改点

**model/log.go**：
```go
type Log struct {
    // ... 其他字段
    FrtMs *float64 `json:"frt_ms,omitempty" gorm:"type:double precision"`
}

// 查询表达式修改
func buildFrtExprs() (avgExpr, minExpr, maxExpr string) {
    // 旧方案：COALESCE(AVG(CASE WHEN ... THEN CAST(other::json->>'frt' AS DOUBLE PRECISION) END), 0)
    // 新方案：
    avgExpr = `COALESCE(AVG(frt_ms), 0)`
    minExpr = `COALESCE(MIN(frt_ms), 0)`
    maxExpr = `COALESCE(MAX(frt_ms), 0)`
    return
}
```

**service/text_quota.go**：
```go
// 从 other map 提取 frt 并填充到 FrtMs 字段
frtMs := 0.0
if frtValue, ok := other["frt"]; ok {
    if frt, ok := frtValue.(float64); ok {
        frtMs = frt
    }
}

logParams := model.RecordConsumeLogParams{
    // ... 其他字段
    FrtMs: frtMs,
}
```

## 常见问题

### Q1: 为什么不用表达式索引？

**A**: 表达式索引 `CREATE INDEX ON logs ((other::json->>'frt'))` 只能加速过滤条件，但无法加速聚合函数（AVG/MIN/MAX）。聚合函数仍需读取完整的 `other` TEXT 字段（平均380字节），IO开销巨大。

### Q2: 物化列会增加多少存储空间？

**A**: 每条流式日志增加 8 字节（DOUBLE PRECISION）。540万条记录约增加 **43 MB** 存储（加上索引约 100-150 MB）。

### Q3: 历史数据回填会阻塞写入吗？

**A**: 
- `UPDATE` 回填操作本身会持有短暂的行锁，但影响较小
- 索引创建使用 `CONCURRENTLY` 不会阻塞 INSERT/UPDATE
- 建议在低峰期执行以减少影响

### Q4: 如果新增日志未填充 frt_ms 会怎样？

**A**: 
- 查询会正常工作（返回 0 或忽略该行）
- `frt_ms IS NULL` 的记录不会被索引覆盖
- 应用层已修改为自动填充，理论上不会出现此情况

### Q5: 迁移失败如何处理？

**A**:
1. 如果在回填阶段失败：删除列重新执行即可
2. 如果在索引创建阶段失败：先删除已创建的部分索引，再重新执行
3. 如果应用部署失败：回滚代码，数据库修改保留不影响旧版本

## 联系方式

如有问题或需要技术支持，请联系：
- 提交 Issue: [项目仓库 Issues](https://github.com/QuantumNous/new-api/issues)
- 参考排查记录：`docs/migrations/logs_frt_performance_issue_report.md`
