# FRT 物化列分周迁移功能技术规格

## 1. 背景与目标

### 1.1 问题描述
- 当前 FRT（First Response Time，首次响应时间）统计查询需要从 `logs.other` JSON 字段实时提取数据
- 540万条流式请求记录导致查询性能严重下降（扫描时间 > 10秒）
- 生产环境出现超大 FRT 值（18分钟 = 1,099,842ms）导致类型转换错误

### 1.2 已修复问题
- `model/log.go` 中 `SumUsedQuota` 函数的 `FrtMin` 和 `FrtMax` 字段类型已从 `int` 修复为 `float64`
- 修复了 PostgreSQL 返回科学计数法（`1.099842e+06`）时的 Scan 错误

### 1.3 优化目标
- 将 `other::json->>'frt'` 提取结果物化到新列 `frt_ms` (DOUBLE PRECISION)
- 按周创建局部索引，避免单一全表索引过大
- 提供可视化管理界面，支持分周回填和索引创建
- 查询性能提升 3-7 倍

---

## 2. 架构设计

### 2.1 整体流程
```
┌──────────────┐
│  用户点击    │
│ "执行第X周"  │
└──────┬───────┘
       │
       ▼
┌──────────────────────────────┐
│ POST /api/admin/migration/   │
│      frt-weeks/:weekNo/      │
│         execute              │
└──────────┬───────────────────┘
           │
           ▼
┌──────────────────────────────┐
│ 1. 检查全局锁                │
│    (同时只能一个周任务)      │
└──────────┬───────────────────┘
           │
           ▼
┌──────────────────────────────┐
│ 2. 查询周时间范围            │
│    GetWeekRange(weekNo)      │
└──────────┬───────────────────┘
           │
           ▼
┌──────────────────────────────┐
│ 3. 后台 goroutine 执行:      │
│    a) BackfillFrtMsForWeek() │
│    b) CreateFrtIndexForWeek()│
└──────────┬───────────────────┘
           │
           ▼
┌──────────────────────────────┐
│ 4. 前端轮询状态              │
│    GET /api/admin/migration/ │
│         frt-weeks/status     │
└──────────────────────────────┘
```

### 2.2 数据库结构

#### 新增列
```sql
ALTER TABLE logs ADD COLUMN frt_ms DOUBLE PRECISION;
```

#### 索引命名规则
```
idx_logs_frt_w{YYYYMMDD}
```
例如：`idx_logs_frt_w20250101` (2025年第1周开始日期)

#### 索引定义
```sql
CREATE INDEX CONCURRENTLY idx_logs_frt_w20250101
ON logs (created_at, type, is_stream, frt_ms)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2025-01-01'::timestamp)
  AND created_at < extract(epoch from ('2025-01-01'::timestamp + INTERVAL '7 days'));
```

---

## 3. API 接口规范

### 3.1 获取迁移周列表
```
GET /api/admin/migration/frt-weeks
```

#### 响应示例
```json
{
  "success": true,
  "message": "",
  "data": [
    {
      "weekNo": 1,
      "weekStart": "2024-01-01",
      "weekEnd": "2024-01-07",
      "recordCount": 125430,
      "status": "completed"
    },
    {
      "weekNo": 2,
      "weekStart": "2024-01-08",
      "weekEnd": "2024-01-14",
      "recordCount": 98765,
      "status": "pending"
    },
    {
      "weekNo": 3,
      "weekStart": "2024-01-15",
      "weekEnd": "2024-01-21",
      "recordCount": 0,
      "status": "no_data"
    }
  ]
}
```

#### 状态说明
- `pending`: 待执行（有数据但未回填）
- `running`: 执行中（前端不直接使用，通过 status 接口判断）
- `completed`: 已完成（frt_ms 已回填且索引已创建）
- `partial`: 部分完成（索引存在但数据未完全回填）
- `failed`: 失败（执行出错）
- `no_data`: 无数据（该周无流式请求记录）

### 3.2 执行周迁移
```
POST /api/admin/migration/frt-weeks/:weekNo/execute
```

#### 请求示例
```
POST /api/admin/migration/frt-weeks/5/execute
```

#### 响应示例（成功）
```json
{
  "success": true,
  "message": "第 5 周迁移任务已启动"
}
```

#### 响应示例（冲突）
```json
{
  "success": false,
  "message": "第 3 周正在执行,请等待完成"
}
```

### 3.3 查询执行状态
```
GET /api/admin/migration/frt-weeks/status
```

#### 响应示例（执行中）
```json
{
  "success": true,
  "runningWeekNo": 5,
  "status": "backfilling",
  "progress": 45
}
```

#### 响应示例（空闲）
```json
{
  "success": true,
  "runningWeekNo": -1,
  "status": "idle",
  "progress": 0
}
```

#### 状态值
- `idle`: 空闲
- `backfilling`: 回填数据中
- `indexing`: 创建索引中
- `completed`: 执行完成
- `failed`: 执行失败

---

## 4. 后端实现

### 4.1 model/migration.go 核心函数

#### GetFrtMigrationWeeks()
```go
func GetFrtMigrationWeeks() ([]MigrationWeek, error)
```
- 查询所有周的数据（按 `date_trunc('week', to_timestamp(created_at))` 分组）
- 为每周分配 `weekNo`（从1开始递增）
- 检查索引是否存在
- 检查数据回填情况（`frt_ms IS NOT NULL` 的比例）
- 返回周列表及状态

#### BackfillFrtMsForWeek()
```go
func BackfillFrtMsForWeek(weekStart, weekEnd string) error
```
- 更新该周所有 `frt_ms IS NULL` 的记录
- SQL: 
  ```sql
  UPDATE logs
  SET frt_ms = CASE
    WHEN other != '' AND other != '{}'
    THEN CAST(other::json->>'frt' AS DOUBLE PRECISION)
    ELSE NULL
  END
  WHERE is_stream = true
    AND type = 2
    AND frt_ms IS NULL
    AND created_at >= extract(epoch from ?::timestamp)
    AND created_at < extract(epoch from (?::timestamp + INTERVAL '7 days'))
  ```

#### CreateFrtIndexForWeek()
```go
func CreateFrtIndexForWeek(indexName, weekStart, weekEnd string) error
```
- 检查索引是否已存在（避免重复创建）
- 使用 `CREATE INDEX CONCURRENTLY` 创建索引（不阻塞写入）
- 索引条件：`is_stream = true AND type = 2 AND created_at IN [weekStart, weekStart+7days)`

### 4.2 controller/migration.go 控制器

#### 全局状态管理
```go
var (
	migrationMutex     sync.Mutex
	runningWeekNo      = -1
	migrationStatus    = "idle"
	migrationProgress  = 0
)
```

#### GetFrtMigrationWeeks
```go
func GetFrtMigrationWeeks(c *gin.Context)
```
- 调用 `model.GetFrtMigrationWeeks()`
- 返回周列表

#### ExecuteFrtMigrationWeek
```go
func ExecuteFrtMigrationWeek(c *gin.Context)
```
- 解析 `:weekNo` 参数
- 加锁检查 `runningWeekNo == -1`
- 启动 goroutine 执行迁移
- 立即返回成功响应

#### 后台执行逻辑
```go
go func() {
	defer func() {
		migrationMutex.Lock()
		runningWeekNo = -1
		migrationProgress = 0
		migrationMutex.Unlock()
	}()

	// 1. 回填数据
	migrationStatus = "backfilling"
	if err := model.BackfillFrtMsForWeek(weekStart, weekEnd); err != nil {
		migrationStatus = "failed"
		return
	}
	migrationProgress = 50

	// 2. 创建索引
	migrationStatus = "indexing"
	indexName := fmt.Sprintf("idx_logs_frt_w%s", strings.ReplaceAll(weekStart, "-", ""))
	if err := model.CreateFrtIndexForWeek(indexName, weekStart, weekEnd); err != nil {
		migrationStatus = "failed"
		return
	}
	migrationProgress = 100
	migrationStatus = "completed"
}()
```

#### GetFrtMigrationStatus
```go
func GetFrtMigrationStatus(c *gin.Context)
```
- 返回当前执行状态（`runningWeekNo`, `status`, `progress`）

---

## 5. 前端实现

### 5.1 组件结构

#### FrtMigrationSetting.jsx
```jsx
const FrtMigrationSetting = () => {
  const [weeks, setWeeks] = useState([]);
  const [loading, setLoading] = useState(false);
  const [executing, setExecuting] = useState(false);
  const [runningWeekNo, setRunningWeekNo] = useState(-1);
  const [runningStatus, setRunningStatus] = useState('');
  const [runningProgress, setRunningProgress] = useState(0);

  useEffect(() => {
    fetchWeeks();
  }, []);

  useEffect(() => {
    let interval;
    if (executing || runningWeekNo !== -1) {
      interval = setInterval(fetchStatus, 2000); // 每2秒轮询
    }
    return () => {
      if (interval) clearInterval(interval);
    };
  }, [executing, runningWeekNo]);

  const fetchWeeks = async () => { /* ... */ };
  const fetchStatus = async () => { /* ... */ };
  const handleExecute = async (weekNo) => { /* ... */ };

  return (
    <div>
      <Card>{/* 说明和整体进度条 */}</Card>
      <Table columns={columns} dataSource={weeks} />
    </div>
  );
};
```

### 5.2 状态标签渲染
```jsx
const getStatusTag = (status, weekNo) => {
  if (weekNo === runningWeekNo) {
    return <Tag color="blue" icon={<IconClock />}>执行中 {runningProgress}%</Tag>;
  }

  switch (status) {
    case 'completed':
      return <Tag color="green" icon={<IconTickCircle />}>已完成</Tag>;
    case 'partial':
      return <Tag color="orange" icon={<IconAlertCircle />}>部分完成</Tag>;
    case 'no_data':
      return <Tag color="grey">无数据</Tag>;
    case 'pending':
    default:
      return <Tag>待执行</Tag>;
  }
};
```

### 5.3 表格列定义
```jsx
const columns = [
  {
    title: '周次',
    dataIndex: 'weekNo',
    render: (text) => <Text strong>第 {text} 周</Text>,
  },
  {
    title: '时间范围',
    dataIndex: 'weekStart',
    render: (text, record) => `${record.weekStart} ~ ${record.weekEnd}`,
  },
  {
    title: '记录数',
    dataIndex: 'recordCount',
    render: (text) => `${text.toLocaleString()} 条`,
  },
  {
    title: '状态',
    dataIndex: 'status',
    render: (text, record) => getStatusTag(text, record.weekNo),
  },
  {
    title: '操作',
    dataIndex: 'weekNo',
    render: (weekNo, record) => (
      <Button
        disabled={record.status === 'completed' || record.status === 'no_data' || runningWeekNo !== -1}
        loading={weekNo === runningWeekNo}
        onClick={() => handleExecute(weekNo)}
      >
        执行
      </Button>
    ),
  },
];
```

### 5.4 整体进度条
```jsx
const completedCount = weeks.filter(w => w.status === 'completed').length;
const totalCount = weeks.length;
const completionRate = totalCount > 0 ? (completedCount / totalCount * 100).toFixed(1) : 0;

<Progress
  percent={completionRate}
  showInfo
  strokeWidth={16}
  aria-label="迁移进度"
/>
```

---

## 6. 数据库兼容性

### 6.1 PostgreSQL (主要支持)
- ✅ `CREATE INDEX CONCURRENTLY` 不阻塞写入
- ✅ `other::json->>'frt'` JSON 提取语法
- ✅ `DOUBLE PRECISION` 类型
- ✅ `date_trunc('week', ...)` 周截断

### 6.2 MySQL (部分支持)
- ⚠️ 不支持 `CONCURRENTLY` 关键字（需要移除）
- ✅ JSON 提取语法不同：`JSON_EXTRACT(other, '$.frt')`
- ✅ 使用 `DOUBLE` 类型
- ⚠️ 周计算逻辑需调整：`DATE_SUB(created_at, INTERVAL WEEKDAY(created_at) DAY)`

### 6.3 SQLite (不推荐生产环境)
- ❌ 不支持 `CONCURRENTLY`
- ⚠️ JSON 提取语法：`json_extract(other, '$.frt')`
- ✅ 使用 `REAL` 类型
- ⚠️ 周计算需自定义函数

---

## 7. 错误处理

### 7.1 后端错误场景
| 错误场景 | 处理方式 |
|---------|---------|
| 周号不存在 | 返回 400 "无效的周号" |
| 另一个周正在执行 | 返回 409 "第 X 周正在执行,请等待完成" |
| 数据库连接失败 | 返回 500 "数据库错误: {err}" |
| 回填失败 | 设置 `migrationStatus = "failed"`, 解锁 |
| 索引创建失败 | 设置 `migrationStatus = "failed"`, 解锁 |
| 索引已存在 | 跳过创建，记录日志（非错误）|

### 7.2 前端错误处理
```jsx
const handleExecute = async (weekNo) => {
  try {
    const res = await API.post(`/api/admin/migration/frt-weeks/${weekNo}/execute`);
    const { success, message } = res.data;
    if (success) {
      Toast.success(message);
      setExecuting(true);
    } else {
      Toast.error(message);
    }
  } catch (error) {
    Toast.error('执行失败: ' + error.message);
  }
};
```

### 7.3 轮询超时处理
```jsx
const fetchStatus = async () => {
  try {
    const res = await API.get('/api/admin/migration/frt-weeks/status');
    const { success, runningWeekNo, status, progress } = res.data;
    if (success) {
      setRunningWeekNo(runningWeekNo);
      setRunningStatus(status);
      setRunningProgress(progress);

      if (runningWeekNo === -1 && executing) {
        // 执行完成，刷新列表
        setExecuting(false);
        fetchWeeks();
      }
    }
  } catch (error) {
    console.error('获取执行状态失败:', error);
    // 不中断轮询，继续尝试
  }
};
```

---

## 8. 测试要点

### 8.1 单元测试
- [ ] `GetFrtMigrationWeeks()` 返回正确周列表
- [ ] `BackfillFrtMsForWeek()` 正确更新 frt_ms
- [ ] `CreateFrtIndexForWeek()` 幂等性（重复调用不报错）
- [ ] 索引名称生成逻辑（日期格式化）

### 8.2 集成测试
- [ ] 并发执行保护（同时点击多个周的"执行"按钮）
- [ ] 状态轮询正确性（执行中 → 完成后自动刷新）
- [ ] 整体进度条计算准确性

### 8.3 性能测试
- [ ] 单周回填耗时（预计 30秒 - 2分钟）
- [ ] 索引创建耗时（预计 1-3分钟，`CONCURRENTLY` 模式）
- [ ] 查询性能对比（回填前 vs 回填后）

### 8.4 边界测试
- [ ] 无数据周（`recordCount = 0`）
- [ ] 部分回填场景（数据库崩溃后恢复）
- [ ] 超大FRT值（18分钟 = 1,099,842ms）
- [ ] 空 `other` 字段或 `other = '{}'`

---

## 9. 部署流程

### 9.1 数据库准备
```sql
-- 1. 添加 frt_ms 列
ALTER TABLE logs ADD COLUMN frt_ms DOUBLE PRECISION;

-- 2. 验证列已创建
SELECT column_name, data_type FROM information_schema.columns
WHERE table_name = 'logs' AND column_name = 'frt_ms';
```

### 9.2 代码部署
1. 后端：`controller/migration.go` + `model/migration.go`
2. 路由注册：`router/api-router.go`
3. 前端：`web/classic/src/components/settings/FrtMigrationSetting.jsx`
4. 前端路由：`web/classic/src/pages/Setting/index.jsx` 添加菜单入口

### 9.3 执行迁移
1. 管理员登录 Classic UI
2. 进入 "系统设置" → "FRT 数据迁移"
3. 按周次从小到大依次点击"执行"
4. 等待每周执行完成（2-5分钟/周）
5. 观察整体进度条达到 100%

### 9.4 验证结果
```sql
-- 检查回填情况
SELECT
  date_trunc('week', to_timestamp(created_at))::date AS week_start,
  COUNT(*) AS total,
  COUNT(frt_ms) AS filled,
  ROUND(COUNT(frt_ms)::numeric / COUNT(*) * 100, 2) AS fill_rate
FROM logs
WHERE is_stream = true AND type = 2
GROUP BY week_start
ORDER BY week_start;

-- 检查索引列表
SELECT indexname FROM pg_indexes WHERE tablename = 'logs' AND indexname LIKE 'idx_logs_frt_w%';

-- 性能对比（回填后应该使用 frt_ms 列）
EXPLAIN ANALYZE
SELECT
  COALESCE(AVG(frt_ms), 0) frt_avg,
  COALESCE(MIN(frt_ms), 0) frt_min,
  COALESCE(MAX(frt_ms), 0) frt_max
FROM logs
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2025-01-01'::timestamp)
  AND created_at < extract(epoch from '2025-01-08'::timestamp);
```

---

## 10. 未来优化

### 10.1 自动化调度
- 添加定时任务，每周一自动为上周创建索引
- 避免手动执行，减少运维负担

### 10.2 旧数据清理
- 超过 N 个月的索引自动删除
- `frt_ms` 列保留，索引清理节省磁盘空间

### 10.3 多数据库完整支持
- 完善 MySQL 和 SQLite 的兼容性代码
- 提供数据库类型自动检测逻辑

### 10.4 批量执行
- 前端添加"批量执行"按钮
- 后端串行执行多个周（队列机制）

---

## 11. 相关文档

- 原始问题分析：`docs/migrations/frt_ms_deployment_guide.md`
- SQL 迁移脚本：`docs/migrations/frt_ms_column_migration_batched.sql`
- 索引创建脚本：`docs/migrations/frt_ms_index_batched.sql`
- 分周脚本生成器：`docs/migrations/generate_batched_migration.sql`
