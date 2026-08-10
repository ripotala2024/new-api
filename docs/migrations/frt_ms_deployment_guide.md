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
# 1. 确认当前 logs 表大小和索引状态
psql -U <user> -d <database> -c "
SELECT 
  pg_size_pretty(pg_total_relation_size('logs')) AS total_size,
  COUNT(*) AS total_rows,
  COUNT(CASE WHEN is_stream = true AND type = 2 THEN 1 END) AS stream_logs
FROM logs;
"

# 2. 确认磁盘空间充足（需要额外约 5-10% 的空间用于索引）
df -h /var/lib/postgresql/data
```

### 步骤 1: 数据库迁移（维护窗口执行）

**预计总耗时**：15-20分钟（540万条记录）

```bash
# 执行迁移脚本
psql -U <user> -d <database> -f docs/migrations/frt_ms_column_migration.sql
```

迁移脚本包含：
1. 添加 `frt_ms` 列（<1秒）
2. 回填历史数据（2-3分钟）
3. 创建索引（10-15分钟，使用 `CONCURRENTLY` 不阻塞写入）
4. 性能验证查询

**注意事项**：
- 索引创建使用 `CONCURRENTLY` 关键字，**不会阻塞正常的INSERT/UPDATE操作**
- 回填过程会产生临时负载，建议在低峰期执行
- 执行前建议创建数据库快照或备份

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
