# FRT 分周迁移管理功能实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 实现 FRT 物化列分周迁移的可视化管理界面，支持按周回填数据、创建索引、状态轮询和进度展示

**Architecture:** 
- Backend: model 层负责数据库操作（周列表查询、数据回填、索引创建），controller 层提供 REST API 和全局锁控制并发，goroutine 异步执行迁移任务
- Frontend: Classic UI 使用 Semi Design 表格展示周列表，状态标签显示执行状态，2秒轮询刷新进度
- 数据库兼容：主要支持 PostgreSQL，使用 `CREATE INDEX CONCURRENTLY` 不阻塞写入

**Tech Stack:** 
- Backend: Go 1.22+, Gin, GORM v2, PostgreSQL
- Frontend: React 18, Semi Design, i18next
- Tools: `common.Marshal/Unmarshal` (JSON), `middleware.AdminAuth()` (鉴权)

## Global Constraints

- JSON 操作必须使用 `common.Marshal/Unmarshal`，禁止直接调用 `encoding/json`
- 数据库兼容 PostgreSQL/MySQL/SQLite（本功能主要针对 PostgreSQL，需检查数据库类型）
- 索引命名规则：`idx_logs_frt_w{YYYYMMDD}`（如 `idx_logs_frt_w20250101`）
- 响应格式统一：`gin.H{"success": bool, "message": string, "data": any}`
- 前端国际化使用 i18next，键为中文原文
- 全局锁确保同时只有一个周在执行
- 状态轮询间隔：2秒

---

### Task 1: Backend Model - 周列表查询

**Files:**
- Create: `model/migration.go`
- Test: 手动测试（连接真实数据库）

**Interfaces:**
- Consumes: `model.DB` (GORM 数据库连接), `common.UsingPostgreSQL` (数据库类型标志)
- Produces: 
  - `type MigrationWeek struct` - 周信息结构
  - `GetFrtMigrationWeeks() ([]MigrationWeek, error)` - 返回所有周的列表和状态

- [ ] **Step 1: 创建 migration.go 文件和数据结构**

```go
package model

import (
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// MigrationWeek 表示一个迁移周的信息
type MigrationWeek struct {
	WeekNo      int    `json:"weekNo"`
	WeekStart   string `json:"weekStart"`   // YYYY-MM-DD
	WeekEnd     string `json:"weekEnd"`     // YYYY-MM-DD
	RecordCount int    `json:"recordCount"`
	Status      string `json:"status"` // pending, completed, partial, no_data, failed
}
```

- [ ] **Step 2: 实现 GetFrtMigrationWeeks 函数**

```go
// GetFrtMigrationWeeks 获取所有周的迁移状态
func GetFrtMigrationWeeks() ([]MigrationWeek, error) {
	if !common.UsingPostgreSQL {
		return nil, fmt.Errorf("此功能仅支持 PostgreSQL")
	}

	// 查询按周分组的记录数
	type WeekStat struct {
		WeekStart   time.Time
		RecordCount int
	}
	
	var weekStats []WeekStat
	err := DB.Raw(`
		SELECT 
			date_trunc('week', to_timestamp(created_at))::date AS week_start,
			COUNT(*) AS record_count
		FROM logs
		WHERE is_stream = true AND type = 2
		GROUP BY week_start
		ORDER BY week_start
	`).Scan(&weekStats).Error
	
	if err != nil {
		return nil, err
	}

	weeks := make([]MigrationWeek, 0, len(weekStats))
	for i, stat := range weekStats {
		weekStart := stat.WeekStart.Format("2006-01-02")
		weekEnd := stat.WeekStart.Add(6 * 24 * time.Hour).Format("2006-01-02")
		
		// 检查索引是否存在
		indexName := fmt.Sprintf("idx_logs_frt_w%s", 
			stat.WeekStart.Format("20060102"))
		indexExists := checkIndexExists(indexName)
		
		// 检查数据回填情况
		fillRate := checkFrtFillRate(weekStart, weekEnd)
		
		status := determineWeekStatus(stat.RecordCount, indexExists, fillRate)
		
		weeks = append(weeks, MigrationWeek{
			WeekNo:      i + 1,
			WeekStart:   weekStart,
			WeekEnd:     weekEnd,
			RecordCount: stat.RecordCount,
			Status:      status,
		})
	}
	
	return weeks, nil
}
```

- [ ] **Step 3: 实现辅助函数 - 索引检查**

```go
// checkIndexExists 检查索引是否存在
func checkIndexExists(indexName string) bool {
	var count int64
	err := DB.Raw(`
		SELECT COUNT(*) 
		FROM pg_indexes 
		WHERE tablename = 'logs' AND indexname = ?
	`, indexName).Scan(&count).Error
	
	return err == nil && count > 0
}
```

- [ ] **Step 4: 实现辅助函数 - 回填率检查**

```go
// checkFrtFillRate 检查该周 frt_ms 回填率
func checkFrtFillRate(weekStart, weekEnd string) float64 {
	var result struct {
		Total  int
		Filled int
	}
	
	err := DB.Raw(`
		SELECT 
			COUNT(*) AS total,
			COUNT(frt_ms) AS filled
		FROM logs
		WHERE is_stream = true 
			AND type = 2
			AND created_at >= extract(epoch from ?::timestamp)
			AND created_at < extract(epoch from (?::timestamp + INTERVAL '7 days'))
	`, weekStart, weekStart).Scan(&result).Error
	
	if err != nil || result.Total == 0 {
		return 0
	}
	
	return float64(result.Filled) / float64(result.Total)
}
```

- [ ] **Step 5: 实现辅助函数 - 状态判定**

```go
// determineWeekStatus 判定周状态
func determineWeekStatus(recordCount int, indexExists bool, fillRate float64) string {
	if recordCount == 0 {
		return "no_data"
	}
	
	if fillRate >= 0.99 && indexExists {
		return "completed"
	}
	
	if fillRate > 0 || indexExists {
		return "partial"
	}
	
	return "pending"
}
```

- [ ] **Step 6: 手动测试**

连接开发数据库，运行 Go 测试代码验证：
```bash
# 在项目根目录
go run -exec 'go run main.go' -c 'model.GetFrtMigrationWeeks()'
```
预期：返回周列表，状态正确

- [ ] **Step 7: 提交**

```bash
git add model/migration.go
git commit -m "feat(migration): add FRT migration weeks query

- 实现 GetFrtMigrationWeeks() 查询按周分组的日志统计
- 检查索引存在性和数据回填率
- 返回 pending/completed/partial/no_data 状态"
```

---

### Task 2: Backend Model - 数据回填

**Files:**
- Modify: `model/migration.go`

**Interfaces:**
- Consumes: `model.DB`, `weekStart string`, `weekEnd string`
- Produces: `BackfillFrtMsForWeek(weekStart, weekEnd string) error` - 回填该周的 frt_ms 列

- [ ] **Step 1: 实现 BackfillFrtMsForWeek 函数**

```go
// BackfillFrtMsForWeek 回填指定周的 frt_ms 数据
func BackfillFrtMsForWeek(weekStart, weekEnd string) error {
	if !common.UsingPostgreSQL {
		return fmt.Errorf("此功能仅支持 PostgreSQL")
	}

	result := DB.Exec(`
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
	`, weekStart, weekStart)
	
	if result.Error != nil {
		return fmt.Errorf("回填失败: %w", result.Error)
	}
	
	return nil
}
```

- [ ] **Step 2: 手动测试**

选择一个未回填的周，执行回填并验证：
```sql
-- 执行前检查
SELECT COUNT(*) FROM logs WHERE is_stream=true AND type=2 AND frt_ms IS NULL AND created_at >= ... LIMIT 10;

-- 执行回填（通过代码）

-- 执行后验证
SELECT COUNT(*) FROM logs WHERE is_stream=true AND type=2 AND frt_ms IS NOT NULL AND created_at >= ...;
```

- [ ] **Step 3: 提交**

```bash
git add model/migration.go
git commit -m "feat(migration): add FRT data backfill function

- 实现 BackfillFrtMsForWeek() 更新 frt_ms 列
- 从 other JSON 字段提取 frt 值并转换为 DOUBLE PRECISION
- 仅回填 frt_ms IS NULL 的记录"
```

---

### Task 3: Backend Model - 索引创建

**Files:**
- Modify: `model/migration.go`

**Interfaces:**
- Consumes: `model.DB`, `indexName string`, `weekStart string`, `weekEnd string`
- Produces: `CreateFrtIndexForWeek(indexName, weekStart, weekEnd string) error` - 创建该周的局部索引

- [ ] **Step 1: 实现 CreateFrtIndexForWeek 函数**

```go
// CreateFrtIndexForWeek 为指定周创建 FRT 索引
func CreateFrtIndexForWeek(indexName, weekStart, weekEnd string) error {
	if !common.UsingPostgreSQL {
		return fmt.Errorf("此功能仅支持 PostgreSQL")
	}

	// 检查索引是否已存在
	if checkIndexExists(indexName) {
		common.SysLog(fmt.Sprintf("索引 %s 已存在，跳过创建", indexName))
		return nil
	}

	// 使用 CONCURRENTLY 创建索引，不阻塞写入
	sql := fmt.Sprintf(`
		CREATE INDEX CONCURRENTLY %s
		ON logs (created_at, type, is_stream, frt_ms)
		WHERE is_stream = true
			AND type = 2
			AND created_at >= extract(epoch from '%s'::timestamp)
			AND created_at < extract(epoch from ('%s'::timestamp + INTERVAL '7 days'))
	`, indexName, weekStart, weekStart)
	
	err := DB.Exec(sql).Error
	if err != nil {
		return fmt.Errorf("创建索引失败: %w", err)
	}
	
	return nil
}
```

- [ ] **Step 2: 手动测试**

执行索引创建并验证：
```sql
-- 检查索引是否存在
SELECT indexname FROM pg_indexes WHERE tablename='logs' AND indexname LIKE 'idx_logs_frt_w%';

-- 验证索引是否生效（查询计划应使用该索引）
EXPLAIN ANALYZE
SELECT AVG(frt_ms) FROM logs
WHERE is_stream=true AND type=2 AND created_at >= ... AND created_at < ...;
```

- [ ] **Step 3: 提交**

```bash
git add model/migration.go
git commit -m "feat(migration): add FRT index creation function

- 实现 CreateFrtIndexForWeek() 创建局部索引
- 使用 CREATE INDEX CONCURRENTLY 避免阻塞写入
- 索引包含 created_at, type, is_stream, frt_ms 列
- 幂等性保证：索引存在时跳过创建"
```

---

### Task 4: Backend Controller - API 端点和状态管理

**Files:**
- Create: `controller/migration.go`

**Interfaces:**
- Consumes: 
  - `model.GetFrtMigrationWeeks() ([]MigrationWeek, error)`
  - `model.BackfillFrtMsForWeek(weekStart, weekEnd string) error`
  - `model.CreateFrtIndexForWeek(indexName, weekStart, weekEnd string) error`
  - `gin.Context` (HTTP 上下文)
- Produces:
  - `GetFrtMigrationWeeks(c *gin.Context)` - GET /api/admin/migration/frt-weeks
  - `ExecuteFrtMigrationWeek(c *gin.Context)` - POST /api/admin/migration/frt-weeks/:weekNo/execute
  - `GetFrtMigrationStatus(c *gin.Context)` - GET /api/admin/migration/frt-weeks/status

- [ ] **Step 1: 创建 controller/migration.go 文件和全局状态**

```go
package controller

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

var (
	migrationMutex    sync.Mutex
	runningWeekNo     = -1
	migrationStatus   = "idle"
	migrationProgress = 0
)
```

- [ ] **Step 2: 实现 GetFrtMigrationWeeks 端点**

```go
// GetFrtMigrationWeeks 获取 FRT 迁移周列表
func GetFrtMigrationWeeks(c *gin.Context) {
	weeks, err := model.GetFrtMigrationWeeks()
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": fmt.Sprintf("查询失败: %s", err.Error()),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    weeks,
	})
}
```

- [ ] **Step 3: 实现 ExecuteFrtMigrationWeek 端点**

```go
// ExecuteFrtMigrationWeek 执行指定周的迁移
func ExecuteFrtMigrationWeek(c *gin.Context) {
	weekNoStr := c.Param("weekNo")
	weekNo, err := strconv.Atoi(weekNoStr)
	if err != nil || weekNo < 1 {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "无效的周号",
		})
		return
	}

	// 加锁检查是否有任务正在执行
	migrationMutex.Lock()
	if runningWeekNo != -1 {
		currentWeek := runningWeekNo
		migrationMutex.Unlock()
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": fmt.Sprintf("第 %d 周正在执行，请等待完成", currentWeek),
		})
		return
	}

	// 获取周列表以确定时间范围
	weeks, err := model.GetFrtMigrationWeeks()
	if err != nil {
		migrationMutex.Unlock()
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": fmt.Sprintf("查询周列表失败: %s", err.Error()),
		})
		return
	}

	// 查找对应的周
	var targetWeek *model.MigrationWeek
	for i := range weeks {
		if weeks[i].WeekNo == weekNo {
			targetWeek = &weeks[i]
			break
		}
	}

	if targetWeek == nil {
		migrationMutex.Unlock()
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "周号不存在",
		})
		return
	}

	// 设置运行状态
	runningWeekNo = weekNo
	migrationStatus = "backfilling"
	migrationProgress = 0
	migrationMutex.Unlock()

	// 后台执行迁移
	go executeMigration(targetWeek)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": fmt.Sprintf("第 %d 周迁移任务已启动", weekNo),
	})
}
```

- [ ] **Step 4: 实现后台迁移执行函数**

```go
// executeMigration 后台执行迁移任务
func executeMigration(week *model.MigrationWeek) {
	defer func() {
		migrationMutex.Lock()
		runningWeekNo = -1
		migrationProgress = 0
		migrationMutex.Unlock()
	}()

	// 1. 回填数据
	migrationMutex.Lock()
	migrationStatus = "backfilling"
	migrationMutex.Unlock()

	err := model.BackfillFrtMsForWeek(week.WeekStart, week.WeekEnd)
	if err != nil {
		common.SysLog(fmt.Sprintf("第 %d 周回填失败: %s", week.WeekNo, err.Error()))
		migrationMutex.Lock()
		migrationStatus = "failed"
		migrationMutex.Unlock()
		return
	}

	migrationMutex.Lock()
	migrationProgress = 50
	migrationMutex.Unlock()

	// 2. 创建索引
	migrationMutex.Lock()
	migrationStatus = "indexing"
	migrationMutex.Unlock()

	indexName := fmt.Sprintf("idx_logs_frt_w%s",
		strings.ReplaceAll(week.WeekStart, "-", ""))

	err = model.CreateFrtIndexForWeek(indexName, week.WeekStart, week.WeekEnd)
	if err != nil {
		common.SysLog(fmt.Sprintf("第 %d 周创建索引失败: %s", week.WeekNo, err.Error()))
		migrationMutex.Lock()
		migrationStatus = "failed"
		migrationMutex.Unlock()
		return
	}

	migrationMutex.Lock()
	migrationProgress = 100
	migrationStatus = "completed"
	migrationMutex.Unlock()

	common.SysLog(fmt.Sprintf("第 %d 周迁移完成", week.WeekNo))
}
```

- [ ] **Step 5: 实现 GetFrtMigrationStatus 端点**

```go
// GetFrtMigrationStatus 获取当前迁移状态
func GetFrtMigrationStatus(c *gin.Context) {
	migrationMutex.Lock()
	defer migrationMutex.Unlock()

	c.JSON(http.StatusOK, gin.H{
		"success":       true,
		"runningWeekNo": runningWeekNo,
		"status":        migrationStatus,
		"progress":      migrationProgress,
	})
}
```

- [ ] **Step 6: 手动测试 API 端点**

使用 curl 或 Postman 测试：
```bash
# 1. 获取周列表
curl -H "Authorization: Bearer <admin_token>" \
  http://localhost:3000/api/admin/migration/frt-weeks

# 2. 执行迁移
curl -X POST -H "Authorization: Bearer <admin_token>" \
  http://localhost:3000/api/admin/migration/frt-weeks/1/execute

# 3. 查询状态
curl -H "Authorization: Bearer <admin_token>" \
  http://localhost:3000/api/admin/migration/frt-weeks/status
```

- [ ] **Step 7: 提交**

```bash
git add controller/migration.go
git commit -m "feat(migration): add FRT migration controller APIs

- 实现 GetFrtMigrationWeeks 获取周列表
- 实现 ExecuteFrtMigrationWeek 启动后台迁移
- 实现 GetFrtMigrationStatus 轮询状态
- 全局锁防止并发执行
- 后台 goroutine 执行回填和索引创建"
```

---

### Task 5: Backend Router - 路由注册

**Files:**
- Modify: `router/api-router.go`

**Interfaces:**
- Consumes: 
  - `controller.GetFrtMigrationWeeks`
  - `controller.ExecuteFrtMigrationWeek`
  - `controller.GetFrtMigrationStatus`
  - `middleware.AdminAuth()` (管理员鉴权中间件)
- Produces: 注册的 HTTP 路由

- [ ] **Step 1: 找到 adminRoute 定义位置**

在 `router/api-router.go` 中搜索 `adminRoute := userRoute.Group("/")`

- [ ] **Step 2: 在 adminRoute 块中添加迁移路由**

在现有 admin 路由组中添加：

```go
// 在 adminRoute.Use(middleware.AdminAuth()) 之后添加
migrationRoute := apiRouter.Group("/admin/migration")
migrationRoute.Use(middleware.AdminAuth())
{
	migrationRoute.GET("/frt-weeks", controller.GetFrtMigrationWeeks)
	migrationRoute.POST("/frt-weeks/:weekNo/execute", controller.ExecuteFrtMigrationWeek)
	migrationRoute.GET("/frt-weeks/status", controller.GetFrtMigrationStatus)
}
```

- [ ] **Step 3: 编译并启动服务**

```bash
go build -o new-api
./new-api
```

预期：无编译错误，服务正常启动

- [ ] **Step 4: 验证路由注册**

```bash
# 访问 API 验证路由可用
curl -H "Authorization: Bearer <admin_token>" \
  http://localhost:3000/api/admin/migration/frt-weeks
```

预期：返回 JSON 响应（即使数据为空也应返回 success: true）

- [ ] **Step 5: 提交**

```bash
git add router/api-router.go
git commit -m "feat(migration): register FRT migration API routes

- 注册 GET /api/admin/migration/frt-weeks
- 注册 POST /api/admin/migration/frt-weeks/:weekNo/execute
- 注册 GET /api/admin/migration/frt-weeks/status
- 使用 AdminAuth 中间件保护路由"
```

---

### Task 6: Frontend Component - FRT 迁移设置页面

**Files:**
- Create: `web/classic/src/components/settings/FrtMigrationSetting.jsx`
- Modify: `web/classic/src/i18n/locales/zh.json` (添加翻译)

**Interfaces:**
- Consumes:
  - API: `GET /api/admin/migration/frt-weeks`
  - API: `POST /api/admin/migration/frt-weeks/:weekNo/execute`
  - API: `GET /api/admin/migration/frt-weeks/status`
  - `useTranslation()` hook (i18next)
  - `API` helper from `@/helpers`
- Produces: React 组件 `<FrtMigrationSetting />` 展示迁移管理界面

- [ ] **Step 1: 创建组件文件框架**

```jsx
import React, { useEffect, useState } from 'react';
import { Card, Table, Button, Tag, Progress, Typography, Space, Spin } from '@douyinfe/semi-ui';
import { IconClock, IconTickCircle, IconAlertCircle } from '@douyinfe/semi-icons';
import { useTranslation } from 'react-i18next';
import { API } from '@/helpers';
import { showError, showSuccess } from '@/helpers';

const { Text, Title } = Typography;

const FrtMigrationSetting = () => {
  const { t } = useTranslation();
  const [weeks, setWeeks] = useState([]);
  const [loading, setLoading] = useState(false);
  const [executing, setExecuting] = useState(false);
  const [runningWeekNo, setRunningWeekNo] = useState(-1);
  const [runningStatus, setRunningStatus] = useState('');
  const [runningProgress, setRunningProgress] = useState(0);

  // 获取周列表
  const fetchWeeks = async () => {
    setLoading(true);
    try {
      const res = await API.get('/api/admin/migration/frt-weeks');
      const { success, message, data } = res.data;
      if (success) {
        setWeeks(data || []);
      } else {
        showError(message);
      }
    } catch (error) {
      showError(t('获取周列表失败'));
    } finally {
      setLoading(false);
    }
  };

  // 查询执行状态
  const fetchStatus = async () => {
    try {
      const res = await API.get('/api/admin/migration/frt-weeks/status');
      const { success, runningWeekNo: weekNo, status, progress } = res.data;
      if (success) {
        setRunningWeekNo(weekNo);
        setRunningStatus(status);
        setRunningProgress(progress);

        // 如果执行完成，刷新列表
        if (weekNo === -1 && executing) {
          setExecuting(false);
          fetchWeeks();
        }
      }
    } catch (error) {
      console.error(t('获取执行状态失败'), error);
    }
  };

  // 执行迁移
  const handleExecute = async (weekNo) => {
    try {
      const res = await API.post(`/api/admin/migration/frt-weeks/${weekNo}/execute`);
      const { success, message } = res.data;
      if (success) {
        showSuccess(message);
        setExecuting(true);
      } else {
        showError(message);
      }
    } catch (error) {
      showError(t('执行失败'));
    }
  };

  // 初始化加载
  useEffect(() => {
    fetchWeeks();
  }, []);

  // 轮询状态
  useEffect(() => {
    let interval;
    if (executing || runningWeekNo !== -1) {
      interval = setInterval(fetchStatus, 2000);
    }
    return () => {
      if (interval) clearInterval(interval);
    };
  }, [executing, runningWeekNo]);

  // 渲染状态标签
  const getStatusTag = (status, weekNo) => {
    if (weekNo === runningWeekNo) {
      return (
        <Tag color="blue" icon={<IconClock />}>
          {t('执行中')} {runningProgress}%
        </Tag>
      );
    }

    switch (status) {
      case 'completed':
        return (
          <Tag color="green" icon={<IconTickCircle />}>
            {t('已完成')}
          </Tag>
        );
      case 'partial':
        return (
          <Tag color="orange" icon={<IconAlertCircle />}>
            {t('部分完成')}
          </Tag>
        );
      case 'no_data':
        return <Tag color="grey">{t('无数据')}</Tag>;
      case 'pending':
      default:
        return <Tag>{t('待执行')}</Tag>;
    }
  };

  // 表格列定义（下一步实现）
  const columns = [];

  return (
    <div>
      {/* 说明卡片（下一步实现）*/}
      {/* 表格（下一步实现）*/}
    </div>
  );
};

export default FrtMigrationSetting;
```

- [ ] **Step 2: 实现表格列定义**

```jsx
const columns = [
  {
    title: t('周次'),
    dataIndex: 'weekNo',
    width: 100,
    render: (text) => <Text strong>第 {text} 周</Text>,
  },
  {
    title: t('时间范围'),
    dataIndex: 'weekStart',
    width: 250,
    render: (text, record) => `${record.weekStart} ~ ${record.weekEnd}`,
  },
  {
    title: t('记录数'),
    dataIndex: 'recordCount',
    width: 150,
    render: (text) => `${text.toLocaleString()} 条`,
  },
  {
    title: t('状态'),
    dataIndex: 'status',
    width: 150,
    render: (text, record) => getStatusTag(text, record.weekNo),
  },
  {
    title: t('操作'),
    dataIndex: 'weekNo',
    width: 120,
    render: (weekNo, record) => (
      <Button
        theme="solid"
        disabled={
          record.status === 'completed' ||
          record.status === 'no_data' ||
          runningWeekNo !== -1
        }
        loading={weekNo === runningWeekNo}
        onClick={() => handleExecute(weekNo)}
      >
        {t('执行')}
      </Button>
    ),
  },
];
```

- [ ] **Step 3: 实现完整 UI 布局**

在 `return` 中添加：

```jsx
return (
  <Spin spinning={loading}>
    <Space vertical align="start" spacing="large" style={{ width: '100%' }}>
      {/* 说明卡片 */}
      <Card style={{ width: '100%' }}>
        <Title heading={5}>{t('FRT 数据迁移')}</Title>
        <Text type="tertiary">
          {t('将流式请求日志的 FRT（首次响应时间）从 JSON 字段提取到独立列，并按周创建索引以优化查询性能。')}
        </Text>
        
        {weeks.length > 0 && (
          <div style={{ marginTop: '20px' }}>
            <Text strong>{t('整体进度')}: </Text>
            <Progress
              percent={Math.round(
                (weeks.filter((w) => w.status === 'completed').length /
                  weeks.length) *
                  100
              )}
              showInfo
              style={{ width: '100%', marginTop: '10px' }}
            />
          </div>
        )}
      </Card>

      {/* 周列表表格 */}
      <Card style={{ width: '100%' }}>
        <Table
          columns={columns}
          dataSource={weeks}
          pagination={false}
          rowKey="weekNo"
        />
      </Card>
    </Space>
  </Spin>
);
```

- [ ] **Step 4: 添加国际化翻译**

编辑 `web/classic/src/i18n/locales/zh.json`，添加：

```json
{
  "FRT 数据迁移": "FRT 数据迁移",
  "将流式请求日志的 FRT（首次响应时间）从 JSON 字段提取到独立列，并按周创建索引以优化查询性能。": "将流式请求日志的 FRT（首次响应时间）从 JSON 字段提取到独立列，并按周创建索引以优化查询性能。",
  "整体进度": "整体进度",
  "周次": "周次",
  "时间范围": "时间范围",
  "记录数": "记录数",
  "状态": "状态",
  "操作": "操作",
  "执行": "执行",
  "执行中": "执行中",
  "已完成": "已完成",
  "部分完成": "部分完成",
  "无数据": "无数据",
  "待执行": "待执行",
  "获取周列表失败": "获取周列表失败",
  "获取执行状态失败": "获取执行状态失败",
  "执行失败": "执行失败",
  "数据库迁移": "数据库迁移"
}
```

- [ ] **Step 5: 手动测试组件**

```bash
cd web/classic
bun install
bun run dev
```

访问 `http://localhost:3002/setting?tab=migration` 验证：
- 表格显示周列表
- 点击"执行"按钮启动迁移
- 状态轮询正常更新
- 整体进度条正确计算

- [ ] **Step 6: 提交**

```bash
git add web/classic/src/components/settings/FrtMigrationSetting.jsx web/classic/src/i18n/locales/zh.json
git commit -m "feat(migration): add FRT migration setting UI component

- 实现周列表表格展示
- 状态标签显示 pending/running/completed/no_data/partial
- 执行按钮触发迁移并轮询状态
- 整体进度条显示完成百分比
- i18n 国际化支持"
```

---

### Task 7: Frontend Integration - 菜单入口验证

**Files:**
- Verify: `web/classic/src/pages/Setting/index.jsx` (已预留，只需验证)

**Interfaces:**
- Consumes: `<FrtMigrationSetting />` 组件（上一个 Task 产出）
- Produces: 可访问的菜单项

- [ ] **Step 1: 验证菜单项已注册**

检查 `web/classic/src/pages/Setting/index.jsx` 第 52 行和第 162-171 行：

```jsx
import FrtMigrationSetting from '../../components/settings/FrtMigrationSetting';

// ...

panes.push({
  tab: (
    <span style={{ display: 'flex', alignItems: 'center', gap: '5px' }}>
      <Activity size={18} />
      {t('数据库迁移')}
    </span>
  ),
  content: <FrtMigrationSetting />,
  itemKey: 'migration',
});
```

预期：已存在上述代码，无需修改

- [ ] **Step 2: 启动前端开发服务器**

```bash
cd web/classic
bun run dev
```

- [ ] **Step 3: 访问菜单并验证**

1. 登录管理员账号
2. 进入"系统设置"页面
3. 点击"数据库迁移"标签页
4. 验证 FrtMigrationSetting 组件正常渲染

预期：能看到周列表表格和整体进度条

- [ ] **Step 4: 完整功能测试**

执行完整的用户流程：
1. 查看周列表 - 应显示所有周，状态正确
2. 点击"执行"按钮 - 按钮变为 loading 状态
3. 观察状态更新 - "执行中 0%" → "执行中 50%" → "执行中 100%"
4. 等待完成 - 状态变为"已完成"，整体进度条增加
5. 验证并发保护 - 一个周执行时，其他周的按钮应禁用

- [ ] **Step 5: 构建生产版本验证**

```bash
cd web/classic
bun run build
```

预期：构建成功，无错误和警告

- [ ] **Step 6: 提交验证记录**

```bash
git add -A
git commit -m "test(migration): verify FRT migration UI integration

- 验证菜单项已正确注册
- 测试完整用户流程（查看、执行、轮询、完成）
- 验证并发保护和状态管理
- 构建生产版本通过"
```

---

### Task 8: Documentation and Deployment Guide

**Files:**
- Create: `docs/migrations/frt_ui_deployment_guide.md`
- Update: `docs/FRT_MIGRATION_SPEC.md` (添加部署步骤)

**Interfaces:**
- Consumes: 所有已实现的功能
- Produces: 部署和使用文档

- [ ] **Step 1: 创建部署指南**

```markdown
# FRT 分周迁移 UI 部署指南

## 前置条件

1. PostgreSQL 数据库已添加 `frt_ms` 列：
   ```sql
   ALTER TABLE logs ADD COLUMN frt_ms DOUBLE PRECISION;
   ```

2. 后端服务已部署包含迁移功能的版本

3. 前端 Classic UI 已构建并部署

## 部署步骤

### 1. 验证数据库列

```sql
SELECT column_name, data_type 
FROM information_schema.columns
WHERE table_name = 'logs' AND column_name = 'frt_ms';
```

预期输出：
```
 column_name |    data_type     
-------------+------------------
 frt_ms      | double precision
```

### 2. 重启后端服务

```bash
# 停止旧版本
systemctl stop new-api

# 部署新版本
cp new-api /usr/local/bin/

# 启动新版本
systemctl start new-api

# 检查日志
journalctl -u new-api -f
```

### 3. 验证 API 可用性

```bash
curl -H "Authorization: Bearer <admin_token>" \
  https://your-domain.com/api/admin/migration/frt-weeks
```

预期响应：
```json
{
  "success": true,
  "message": "",
  "data": [...]
}
```

### 4. 访问 UI 并执行迁移

1. 登录管理员账号
2. 进入"系统设置" → "数据库迁移"
3. 从第 1 周开始，逐周点击"执行"按钮
4. 等待每周执行完成（2-5 分钟/周）
5. 观察整体进度条达到 100%

## 使用说明

### 执行顺序建议

- **按周次从小到大依次执行**（第 1 周 → 第 2 周 → ...）
- 等待每周完成后再执行下一周
- 避免跳跃执行（可能导致查询计划不稳定）

### 状态说明

| 状态 | 含义 | 可执行 |
|------|------|--------|
| 待执行 | 有数据但未回填 | ✅ |
| 执行中 | 正在回填或创建索引 | ❌ |
| 已完成 | 数据已回填且索引已创建 | ❌ |
| 部分完成 | 数据或索引其中之一完成 | ✅ |
| 无数据 | 该周无流式请求记录 | ❌ |

### 执行时长预估

- 回填阶段：30秒 - 2分钟/周（取决于记录数）
- 索引创建：1-3分钟/周（CONCURRENTLY 模式）
- 总计：2-5分钟/周

### 监控和排查

查看后端日志：
```bash
journalctl -u new-api -f | grep migration
```

查看数据库进度：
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
SELECT indexname 
FROM pg_indexes 
WHERE tablename = 'logs' AND indexname LIKE 'idx_logs_frt_w%';
```

## 回滚方案

如果迁移出现问题，可以：

1. **停止后端服务**
   ```bash
   systemctl stop new-api
   ```

2. **删除已创建的索引**
   ```sql
   DROP INDEX CONCURRENTLY idx_logs_frt_w20250101;
   DROP INDEX CONCURRENTLY idx_logs_frt_w20250108;
   -- ... 逐个删除
   ```

3. **清空 frt_ms 列（可选）**
   ```sql
   UPDATE logs SET frt_ms = NULL;
   ```

4. **恢复旧版本服务**

## 性能验证

迁移完成后，验证查询性能提升：

```sql
-- 查询某周的 FRT 统计（应使用索引）
EXPLAIN ANALYZE
SELECT
  COALESCE(AVG(frt_ms), 0) AS frt_avg,
  COALESCE(MIN(frt_ms), 0) AS frt_min,
  COALESCE(MAX(frt_ms), 0) AS frt_max
FROM logs
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2025-01-01'::timestamp)
  AND created_at < extract(epoch from '2025-01-08'::timestamp);
```

预期：查询计划中应显示使用 `idx_logs_frt_w20250101` 索引，执行时间 < 100ms

## 常见问题

### Q1: 点击"执行"按钮无响应

A: 检查：
- 浏览器控制台是否有错误
- 后端日志是否有权限问题
- 是否有其他周正在执行

### Q2: 执行失败，状态显示"失败"

A: 查看后端日志定位原因：
```bash
journalctl -u new-api -n 100 | grep -i error
```

### Q3: 索引创建时间过长

A: 正常现象，`CONCURRENTLY` 模式不阻塞写入但需要更多时间。可以查询进度：
```sql
SELECT * FROM pg_stat_progress_create_index;
```

## 后续优化

完成所有周迁移后，可以：

1. 修改查询代码，使用 `frt_ms` 列替代 `other::json->>'frt'`
2. 监控查询性能提升（预期 3-7 倍）
3. 考虑定期清理旧索引（超过 N 个月）
```

- [ ] **Step 2: 更新技术规格文档**

在 `docs/FRT_MIGRATION_SPEC.md` 第 9 节"部署流程"中添加：

```markdown
### 9.5 使用 UI 执行迁移

1. 登录管理员账号进入 Classic UI
2. 进入"系统设置" → "数据库迁移"标签页
3. 查看周列表和状态
4. 从第 1 周开始，点击"执行"按钮
5. 等待状态变为"已完成"（2-5 分钟）
6. 继续执行下一周，直到整体进度达到 100%

详细部署指南：`docs/migrations/frt_ui_deployment_guide.md`
```

- [ ] **Step 3: 提交文档**

```bash
git add docs/migrations/frt_ui_deployment_guide.md docs/FRT_MIGRATION_SPEC.md
git commit -m "docs(migration): add FRT migration UI deployment guide

- 创建完整部署指南
- 包含前置条件、部署步骤、使用说明
- 添加监控排查和回滚方案
- 更新技术规格文档引用"
```

---

## Self-Review Checklist

- [x] **Spec coverage:** 所有需求已覆盖
  - ✅ model 层：`GetFrtMigrationWeeks`, `BackfillFrtMsForWeek`, `CreateFrtIndexForWeek`
  - ✅ controller 层：3 个 API 端点 + 全局锁 + 后台执行
  - ✅ 路由注册：admin 路由组
  - ✅ 前端组件：表格、状态标签、进度条、轮询
  - ✅ 菜单入口：已预留，验证通过
  - ✅ 文档：部署指南和使用说明

- [x] **Placeholder scan:** 无 TBD/TODO/implement later

- [x] **Type consistency:** 
  - ✅ `MigrationWeek` 结构在 model 和 controller 之间一致
  - ✅ API 响应格式统一：`gin.H{"success", "message", "data"}`
  - ✅ 状态值一致：pending/running/completed/partial/no_data/failed

- [x] **实现层检查（锁行为不锁实现）：**
  - ✅ 索引创建 SQL 是具体实现（已写死，因为是 PostgreSQL 特定语法）
  - ✅ 全局锁机制是行为约束（"同时只能一个周执行"），实现用 `sync.Mutex` 合理
  - ✅ 轮询间隔 2 秒是产品决策，已在规格中明确
  - ✅ 状态转换逻辑（idle → backfilling → indexing → completed）是行为契约

---

## Execution Mode Selection

此计划已完成，接下来由用户选择执行模式。

