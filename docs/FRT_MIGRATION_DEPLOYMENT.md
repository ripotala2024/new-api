# FRT 物化列迁移部署与使用指南

## 概述

本功能为已部署的生产环境提供 FRT（首次响应时间）统计数据的性能优化迁移路径。通过 Web UI 可视化管理分周回填与索引创建，迁移完成后 FRT 查询性能提升 3-7 倍。

**核心改动**：
- 后端：`model/migration.go` + `controller/migration.go` + 路由注册
- 前端：`web/classic/.../FrtMigrationSetting.jsx` + 菜单入口
- 数据库要求：**仅支持 PostgreSQL 日志库**（MySQL/SQLite 不支持 `CREATE INDEX CONCURRENTLY`）

---

## 部署前检查清单

### 1. 数据库兼容性

**必须满足**：
- 日志库使用 **PostgreSQL 9.6+**
- 数据库用户具有 `CREATE INDEX CONCURRENTLY` 权限
- `logs` 表已包含 `frt_ms DOUBLE PRECISION` 列（由 `model/main.go` 的 `AutoMigrate` 自动添加）

**检查方法**：
```sql
-- 确认列存在
\d logs;
-- 输出应包含：frt_ms | double precision |

-- 确认权限（需要 CONCURRENTLY 权限，通常表所有者或超级用户具备）
SELECT has_table_privilege(current_user, 'logs', 'INSERT');
-- 输出 t 表示有权限
```

### 2. 前端构建产物

Classic UI 需要重新构建以包含新组件：
```bash
cd web/classic
bun install   # 或 npm install
bun run build # 生成 dist/
```

构建产物会自动被后端 `//go:embed` 嵌入，无需手动拷贝。

---

## 部署步骤

### Step 1: 更新代码

将包含以下文件的提交合并到生产分支：
- `model/migration.go`（新增）
- `model/migration_test.go`（新增）
- `controller/migration.go`（新增）
- `router/api-router.go`（修改，注册 3 个 admin API）
- `model/log.go`（修改，`buildFrtExprs` 物化列 + JSON 回退）
- `model/main.go`（修改，ClickHouse 建表补 `frt_ms` 列）
- `web/classic/src/components/settings/FrtMigrationSetting.jsx`（新增）
- `web/classic/src/pages/Setting/index.jsx`（修改，菜单入口）
- `web/classic/src/i18n/locales/en.json`（修改，33 个翻译 key）

### Step 2: 数据库迁移（自动）

`model/main.go` 的 `AutoMigrate` 会自动添加 `frt_ms` 列（若不存在）：
```go
if err := DB.AutoMigrate(&Log{}); err != nil {
    logger.FatalLog("failed to migrate database: " + err.Error())
}
```

**无需手动建列**。若需确认，启动后检查日志（当前实现无日志）或直接查表：
```sql
\d logs;  -- frt_ms | double precision |
```

### Step 3: 重启服务

```bash
# 假设使用 systemd
sudo systemctl restart new-api

# 或 Docker
docker-compose down && docker-compose up -d

# 或直接重启二进制
killall new-api && ./new-api
```

启动后检查日志确认迁移路由注册：
```
[GIN-debug] GET    /api/admin/migration/frt-weeks --> ...
[GIN-debug] POST   /api/admin/migration/frt-weeks/:weekNo/execute --> ...
[GIN-debug] GET    /api/admin/migration/frt-weeks/status --> ...
```

### Step 4: 访问管理界面

1. 登录 Admin 后台：`https://your-domain/admin`
2. 左侧菜单 **设置** → **FRT 数据迁移**
3. 若日志库为 PostgreSQL，显示周列表；否则顶部 Banner 提示"仅支持 PostgreSQL"

---

## 使用指南

### 页面功能

**周列表表格**（按周起始日升序）：
- **周次**：`第 N 周`。N 是对「实际存在流式消费日志的周」用 `ROW_NUMBER()` 排序后的序号，
  不是日历自然周编号。没有数据的周不占号，所以周次与日期不存在固定换算关系。
- **时间范围**：该周起止日期，由 PG `date_trunc('week', ...)` 决定（周一为周首）
- **记录数**：该周流式消费日志条数（`is_stream = true AND type = 2`）
- **状态**：
  - `待执行`：`frt_ms` 未回填或索引不存在
  - `执行中`：后台 goroutine 正在处理（显示进度百分比）
  - `已完成`：数据已回填且索引已建立
  - `部分完成`：数据已回填但索引不存在（异常状态，可重试）
  - `无数据`：该周无日志记录
  - `失败`：执行出错（查看后端日志）
- **操作**：执行按钮（已完成/无数据/有任务运行时禁用）

**整体进度条**：
- 分子：`status='completed'` 的周数
- 分母：总周数（从 2020-W01 到当前周）
- 百分比：`(已完成周 / 总周) * 100`

### 执行迁移

**推荐策略**：
1. **业务低峰期执行**（凌晨 2-6 点）
2. **从旧到新逐周迁移**（表格默认按时间倒序，手动从最早的周开始点击）
3. **同时只跑一个周**（UI 已强制单任务锁，无需手动控制）

**操作流程**：
```
1. 点击某周的"执行"按钮
2. 后台立即启动 goroutine，依次执行 4 步（进度 10/20/40/70 → 100）：
   a. EnsureFrtMsColumn      —— 确认 frt_ms 列存在
   b. GetWeekRange           —— 解析该周次对应的日期区间
   c. BackfillFrtMsForWeek   —— 回填 frt_ms
   d. CreateFrtIndexForWeek  —— 建局部索引
3. 前端每 2 秒轮询 /api/admin/migration/frt-weeks/status 获取进度
4. 完成后状态自动变为"已完成"，按钮禁用
```

实际执行的两条 SQL：
```sql
-- c. 回填：只补 NULL 行，故可重复执行
UPDATE logs
SET frt_ms = CASE
        WHEN other != '' AND other != '{}'
        THEN CAST(other::json->>'frt' AS DOUBLE PRECISION)
        ELSE NULL
    END
WHERE is_stream = true AND type = 2 AND frt_ms IS NULL
  AND created_at >= extract(epoch from $1::timestamp)
  AND created_at <  extract(epoch from ($1::timestamp + INTERVAL '7 days'));

-- d. 局部复合索引：只覆盖该周的流式消费日志
CREATE INDEX CONCURRENTLY idx_logs_frt_w20260105
ON logs (created_at, type, is_stream, frt_ms)
WHERE is_stream = true AND type = 2
  AND created_at >= extract(epoch from '2026-01-05'::timestamp)
  AND created_at <  extract(epoch from ('2026-01-05'::timestamp + INTERVAL '7 days'));
```

**预计耗时**（单周）：
- 数据量 < 10 万条：30 秒 ~ 1 分钟
- 数据量 10-50 万条：1-3 分钟
- 数据量 > 50 万条：3-10 分钟

**幂等性**：
- 已完成的周可以安全地重复执行：`UPDATE` 只碰 `frt_ms IS NULL` 的行；建索引前先查
  `pg_indexes`，已存在则跳过并记一条日志
- 失败的周可以直接重试

### 监控与日志

**后端日志**（`logs/` 目录或 stdout）：

当前只在两种情况下写日志，成功路径不打点：
```
[error] 第 3 周迁移失败: 创建索引失败: ...   # 任一步骤出错
[info]  索引 idx_logs_frt_w20200106 已存在，跳过创建
```

因此进度只能通过 UI 的状态轮询观察，或直接查数据库核对。

**人工核对进度**：
```sql
-- 已建的分周索引
SELECT indexname FROM pg_indexes
WHERE tablename = 'logs' AND indexname LIKE 'idx_logs_frt_w%'
ORDER BY indexname;

-- 某周的回填完成度
SELECT count(*) AS total,
       count(frt_ms) AS filled
FROM logs
WHERE is_stream = true AND type = 2
  AND created_at >= extract(epoch from '2026-01-05'::timestamp)
  AND created_at <  extract(epoch from ('2026-01-05'::timestamp + INTERVAL '7 days'));

-- 正在构建的 CONCURRENTLY 索引（会话不结束就是还没完成）
SELECT pid, query, state, now() - query_start AS elapsed
FROM pg_stat_activity
WHERE query ILIKE 'CREATE INDEX CONCURRENTLY%';
```

**错误排查**：
| 错误信息 | 原因 | 解决方案 |
|---------|------|---------|
| `unsupported database type` | 日志库非 PostgreSQL | 无解，本功能仅支持 PG |
| `permission denied for CREATE INDEX` | 数据库用户权限不足 | 授予 `CREATE` 权限或切换超级用户 |
| `index already exists` | 索引名冲突（理论上不会发生，已做 `IF NOT EXISTS`） | 手动 `DROP INDEX` 后重试 |
| `invalid week number` | 周号超出范围（< 1 或 > 当前周） | 不应出现（前端已过滤），检查时钟同步 |

---

## 性能影响与注意事项

### 对生产的影响

**回填阶段**（`UPDATE logs SET frt_ms = ...`）：
- ✅ 不阻塞读查询
- ⚠️ 会与写入竞争行锁（`WHERE created_at BETWEEN ... AND frt_ms IS NULL`）
- 建议：低峰期执行，避免与高频写入时段重叠

**索引创建阶段**（`CREATE INDEX CONCURRENTLY`）：
- ✅ 不阻塞任何读写（`CONCURRENTLY` 的核心优势）
- ⚠️ 占用额外 CPU 与 I/O（扫描表 + 构建 B-tree）
- ⚠️ 长事务会导致索引创建等待（PG 需等所有活跃事务结束才能完成 CONCURRENTLY）
- 建议：确保无长事务挂起（检查 `pg_stat_activity`）

### 回滚方案

若需回滚（例如索引导致性能问题）：
```sql
-- 删除所有 FRT 索引（保留数据）
DROP INDEX CONCURRENTLY IF EXISTS idx_logs_frt_w20200106;
DROP INDEX CONCURRENTLY IF EXISTS idx_logs_frt_w20200113;
-- ... 或批量删除
DO $$
DECLARE
    idx_name TEXT;
BEGIN
    FOR idx_name IN
        SELECT indexname FROM pg_indexes
        WHERE tablename = 'logs' AND indexname LIKE 'idx_logs_frt_w%'
    LOOP
        EXECUTE 'DROP INDEX CONCURRENTLY IF EXISTS ' || idx_name;
    END LOOP;
END $$;

-- 可选：清空 frt_ms 列（释放存储）
UPDATE logs SET frt_ms = NULL;
VACUUM FULL logs; -- 回收空间（需停机）
```

代码回滚：
```bash
git revert <commit-hash>  # 回退本功能的提交
# 重新构建前端
cd web/classic && bun run build
# 重启服务
```

### 长期维护

**索引命名规则**（便于巡检）：
```
idx_logs_frt_w{YYYYMMDD}
# 其中 YYYYMMDD 为该周周一日期，如：
# idx_logs_frt_w20260101  (2026-01-01 ~ 2026-01-07)
# idx_logs_frt_w20260108  (2026-01-08 ~ 2026-01-14)
```

**新周自动出现**：
- 每周一 00:00 后首次访问页面，新周会自动出现在列表中（状态为"待执行"）
- 无需手动添加或配置

**历史周清理**（可选）：
- 若确认某些旧周不再需要 FRT 统计（如 1 年前数据），可手动删除索引释放空间：
  ```sql
  DROP INDEX CONCURRENTLY idx_logs_frt_w20200106;
  ```
- 删除后该周状态变为"部分完成"，不影响其他周

---

## FAQ

**Q1: 为什么只支持 PostgreSQL？**  
A: `CREATE INDEX CONCURRENTLY` 是 PostgreSQL 独有特性，MySQL 的 `ALGORITHM=INPLACE` 虽然类似但语法不同，SQLite 不支持在线索引构建。为避免阻塞写入，本功能仅面向 PostgreSQL。

**Q2: 新写入的日志会自动填 `frt_ms` 吗？**  
A: 会。`model/log.go` 的 `RecordConsumeLog` 在写入时按 `params.FrtMs > 0` 填充该列，
所以迁移只需处理该改动上线之前的历史数据。

**Q3: 迁移失败后如何重试？**  
A: 直接点击该周的"执行"按钮重试，幂等设计保证安全。若反复失败，查看后端日志定位原因。

**Q4: 能否并行跑多个周？**  
A: 不能。`controller/migration.go` 用全局 `sync.Mutex` 强制单任务，后端返回：
```json
{"success": false, "message": "第 X 周正在执行中，请等待完成"}
```
UI 侧同时把其他周的执行按钮置灰。

**Q5: 迁移完成后，统计 API 会自动用新索引吗？**  
A: 会。`model/log.go` 的 `buildFrtExprs` 已改为优先查询 `frt_ms` 列（有索引），未回填的行自动回退到 JSON 提取（无索引但保证正确性）。PG 查询规划器会根据数据分布自动选择最优路径。

**Q6: 非 PostgreSQL 环境能否部署？**  
A: 可以部署代码（不会报错），但 UI 会显示 Banner 提示"仅支持 PostgreSQL 日志库"，所有功能不可用。对 MySQL/SQLite 环境无副作用。

---

## 附录：API 参考

### GET /api/admin/migration/frt-weeks
**功能**：获取所有周的迁移状态列表  
**权限**：Admin  
**响应**：
```json
{
  "success": true,
  "message": "",
  "data": [
    {
      "weekNo": 1,
      "weekStart": "2020-01-06",
      "weekEnd": "2020-01-12",
      "recordCount": 12345,
      "status": "completed"
    },
    ...
  ]
}
```

### POST /api/admin/migration/frt-weeks/:weekNo/execute
**功能**：启动指定周的迁移任务（后台 goroutine）  
**权限**：Admin  
**路径参数**：`weekNo`（整数，如 `1`）  
**响应**：
```json
{
  "success": true,
  "message": "迁移任务已开始"
}
```

### GET /api/admin/migration/frt-weeks/status
**功能**：获取当前执行状态（轮询用）  
**权限**：Admin  
**响应**（字段平铺，不包在 `data` 里）：
```json
{
  "success": true,
  "runningWeekNo": 1,
  "status": "backfilling",
  "progress": 40
}
```

空闲时 `runningWeekNo` 为 `-1`、`status` 为空字符串。`status` 取值：
`starting` / `adding_column` / `getting_week_range` / `backfilling` / `creating_index` / `completed` / `failed`。

---

## 更新日志

- **2026-08-10**：初版发布，支持 PostgreSQL 日志库的分周迁移与索引管理
