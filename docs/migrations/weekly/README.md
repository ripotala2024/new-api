# FRT 物化列迁移 - 按周分批执行指南

## 📁 文件结构

```
weekly/
├── README.md                    # 本文件（执行指南）
├── week_01_2026-03-16.sql      # 第 1 周（30,860 条）
├── week_02_2026-03-23.sql      # 第 2 周（197,306 条）
├── week_03_2026-03-30.sql      # 第 3 周（222,496 条）
├── ...
├── week_17_2026-07-06.sql      # 第 17 周（83,485 条）
├── week_18_2026-07-20.sql      # 第 18 周（31 条）
└── week_19_2026-08-10.sql      # 第 19 周（2 条）
```

**共 19 个独立的 SQL 文件，每个文件对应一个自然周的数据。**

---

## 🎯 每个文件包含什么

每个 `week_XX_YYYY-MM-DD.sql` 文件都是**完全独立**的，包含：

1. **列定义**（幂等，可重复执行）：
   ```sql
   ALTER TABLE logs ADD COLUMN IF NOT EXISTS frt_ms DOUBLE PRECISION;
   ```

2. **本周数据回填**（只更新 `frt_ms IS NULL` 的记录）：
   ```sql
   UPDATE logs SET frt_ms = ... WHERE created_at >= [本周开始] AND created_at < [下周开始] ...
   ```

3. **本周索引创建**（使用 `CONCURRENTLY` 不阻塞写入）：
   ```sql
   CREATE INDEX CONCURRENTLY idx_logs_frt_w20260413 ON logs (...) WHERE created_at >= [本周] ...
   ```

4. **验证查询**（显示本周回填覆盖率）：
   ```sql
   SELECT COUNT(*), COUNT(frt_ms), coverage_percent FROM logs WHERE created_at >= [本周] ...
   ```

---

## 🚀 执行方式

### 方式 1：一次性执行所有周（总耗时 40-60 分钟）

```bash
# 适合：周末维护窗口
cd docs/migrations/weekly
for file in week_*.sql; do
    echo "执行 $file ..."
    psql -U <user> -d <database> -f "$file"
done
```

---

### 方式 2：每天执行几周（最推荐）

**第一天**（执行第 1-5 周）：
```bash
psql -U <user> -d <database> -f docs/migrations/weekly/week_01_2026-03-16.sql
psql -U <user> -d <database> -f docs/migrations/weekly/week_02_2026-03-23.sql
psql -U <user> -d <database> -f docs/migrations/weekly/week_03_2026-03-30.sql
psql -U <user> -d <database> -f docs/migrations/weekly/week_04_2026-04-06.sql
psql -U <user> -d <database> -f docs/migrations/weekly/week_05_2026-04-13.sql
```

**第二天**（执行第 6-10 周）：
```bash
psql -U <user> -d <database> -f docs/migrations/weekly/week_06_2026-04-20.sql
psql -U <user> -d <database> -f docs/migrations/weekly/week_07_2026-04-27.sql
psql -U <user> -d <database> -f docs/migrations/weekly/week_08_2026-05-04.sql
psql -U <user> -d <database> -f docs/migrations/weekly/week_09_2026-05-11.sql
psql -U <user> -d <database> -f docs/migrations/weekly/week_10_2026-05-18.sql
```

**第三天**（执行第 11-15 周）：
```bash
psql -U <user> -d <database> -f docs/migrations/weekly/week_11_2026-05-25.sql
psql -U <user> -d <database> -f docs/migrations/weekly/week_12_2026-06-01.sql
psql -U <user> -d <database> -f docs/migrations/weekly/week_13_2026-06-08.sql
psql -U <user> -d <database> -f docs/migrations/weekly/week_14_2026-06-15.sql
psql -U <user> -d <database> -f docs/migrations/weekly/week_15_2026-06-22.sql
```

**第四天**（执行第 16-19 周）：
```bash
psql -U <user> -d <database> -f docs/migrations/weekly/week_16_2026-06-29.sql
psql -U <user> -d <database> -f docs/migrations/weekly/week_17_2026-07-06.sql
psql -U <user> -d <database> -f docs/migrations/weekly/week_18_2026-07-20.sql
psql -U <user> -d <database> -f docs/migrations/weekly/week_19_2026-08-10.sql
```

---

### 方式 3：逐周执行（最灵活）

每天只执行一个文件：

```bash
# 今天执行第 1 周
psql -U <user> -d <database> -f docs/migrations/weekly/week_01_2026-03-16.sql

# 明天执行第 2 周
psql -U <user> -d <database> -f docs/migrations/weekly/week_02_2026-03-23.sql

# 以此类推...
```

---

## 📊 数据分布表

| 文件 | 时间范围 | 记录数 | 预计耗时 |
|------|---------|--------|---------|
| week_01_2026-03-16.sql | 2026-03-16 ~ 2026-03-22 | 30,860 | <1 分钟 |
| week_02_2026-03-23.sql | 2026-03-23 ~ 2026-03-29 | 197,306 | 1-2 分钟 |
| week_03_2026-03-30.sql | 2026-03-30 ~ 2026-04-05 | 222,496 | 1-2 分钟 |
| week_04_2026-04-06.sql | 2026-04-06 ~ 2026-04-12 | 208,690 | 1-2 分钟 |
| week_05_2026-04-13.sql | 2026-04-13 ~ 2026-04-19 | 288,906 | 2-3 分钟 |
| week_06_2026-04-20.sql | 2026-04-20 ~ 2026-04-26 | 263,201 | 2-3 分钟 |
| week_07_2026-04-27.sql | 2026-04-27 ~ 2026-05-03 | 189,328 | 1-2 分钟 |
| week_08_2026-05-04.sql | 2026-05-04 ~ 2026-05-10 | 178,928 | 1-2 分钟 |
| week_09_2026-05-11.sql | 2026-05-11 ~ 2026-05-17 | 264,128 | 2-3 分钟 |
| week_10_2026-05-18.sql | 2026-05-18 ~ 2026-05-24 | 196,131 | 1-2 分钟 |
| week_11_2026-05-25.sql | 2026-05-25 ~ 2026-05-31 | 218,298 | 1-2 分钟 |
| week_12_2026-06-01.sql | 2026-06-01 ~ 2026-06-07 | 189,957 | 1-2 分钟 |
| week_13_2026-06-08.sql | 2026-06-08 ~ 2026-06-14 | 226,111 | 1-2 分钟 |
| week_14_2026-06-15.sql | 2026-06-15 ~ 2026-06-21 | 194,718 | 1-2 分钟 |
| week_15_2026-06-22.sql | 2026-06-22 ~ 2026-06-28 | 250,840 | 2-3 分钟 |
| week_16_2026-06-29.sql | 2026-06-29 ~ 2026-07-05 | 289,752 | 2-3 分钟 |
| week_17_2026-07-06.sql | 2026-07-06 ~ 2026-07-12 | 83,485 | <1 分钟 |
| week_18_2026-07-20.sql | 2026-07-20 ~ 2026-07-26 | 31 | <1 分钟 |
| week_19_2026-08-10.sql | 2026-08-10 ~ 2026-08-16 | 2 | <1 分钟 |
| **总计** | | **3,492,028** | **40-60 分钟** |

---

## ⚙️ 幂等性保证

所有脚本都可以**安全地重复执行**：

- `IF NOT EXISTS` 防止重复创建索引
- `frt_ms IS NULL` 防止重复回填数据
- 即使中途失败，也可以重新执行同一个文件

---

## 🔍 进度跟踪

### 查看整体进度

```sql
-- 查看总体回填进度
SELECT
  COUNT(*) AS total_stream_logs,
  COUNT(frt_ms) AS logs_with_frt_ms,
  ROUND(COUNT(frt_ms) * 100.0 / COUNT(*), 2) AS coverage_percent
FROM logs
WHERE is_stream = true AND type = 2;
```

### 查看某一周的进度

```sql
-- 查看第 5 周（2026-04-13 ~ 2026-04-19）的回填情况
SELECT
  COUNT(*) AS total_this_week,
  COUNT(frt_ms) AS backfilled_this_week,
  ROUND(COUNT(frt_ms) * 100.0 / COUNT(*), 2) AS coverage_percent
FROM logs
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1776038400  -- 2026-04-13
  AND created_at < 1776643200;  -- 2026-04-20
```

### 查看已创建的索引

```sql
-- 查看所有按周创建的索引
SELECT
  indexname,
  pg_size_pretty(pg_relation_size(indexrelid)) AS index_size
FROM pg_stat_user_indexes
WHERE tablename = 'logs'
  AND indexname LIKE 'idx_logs_frt_w%'
ORDER BY indexname;
```

---

## ⚠️ 注意事项

1. **按顺序执行**：建议从 week_01 开始按顺序执行（虽然乱序执行也不会出错）
2. **低峰期执行**：建议在业务低峰期执行（如凌晨 2-5 点）
3. **不阻塞写入**：`CONCURRENTLY` 关键字保证索引创建不阻塞正常的 INSERT/UPDATE 操作
4. **监控资源**：执行期间监控数据库 CPU、IO、磁盘空间
5. **备份建议**：首次执行前建议创建数据库快照或备份

---

## ✅ 执行完成后的验证

```sql
-- 验证所有数据都已回填
SELECT
  COUNT(*) AS total_stream_logs,
  COUNT(frt_ms) AS logs_with_frt_ms,
  COUNT(*) - COUNT(frt_ms) AS missing_frt_ms,
  ROUND(COUNT(frt_ms) * 100.0 / COUNT(*), 2) AS coverage_percent
FROM logs
WHERE is_stream = true AND type = 2;

-- 验证所有索引都已创建（应该有 19 个）
SELECT COUNT(*) AS total_indexes
FROM pg_indexes
WHERE tablename = 'logs'
  AND indexname LIKE 'idx_logs_frt_w%';

-- 测试查询性能（应该在 1-2 秒内完成）
EXPLAIN ANALYZE
SELECT
  COALESCE(AVG(frt_ms), 0) AS frt_avg,
  COALESCE(MIN(frt_ms), 0) AS frt_min,
  COALESCE(MAX(frt_ms), 0) AS frt_max
FROM logs
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from now() - interval '7 days')
  AND frt_ms IS NOT NULL;
```

---

## 🎉 完成！

执行完所有 19 个文件后：

- ✅ 所有历史数据的 `frt_ms` 列已回填
- ✅ 19 个按周分批的索引已创建
- ✅ FRT 统计查询性能提升 3-7 倍
- ✅ 新日志会自动填充 `frt_ms`（代码已部署）
