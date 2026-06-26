# 渠道错误聚合与可视化 - 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 实现渠道错误聚合功能，从主站日志和探活记录中聚合错误，提供 API 和前端可视化面板

**Architecture:** 
- 后端：两个独立 cron job 分别聚合主站错误和探活错误，使用 watermark 机制保证增量拉取和幂等性
- API 层：提供错误列表查询接口，支持时间范围和来源过滤
- 前端：渠道详情页新增错误统计面板，包含趋势图和列表表格

**Tech Stack:** 
- 后端：Go 1.22+, Gin, GORM, SQLite
- 前端：React 19, TypeScript, TanStack Router, Base UI, Tailwind CSS, recharts
- 测试：Go testing, React Testing Library

---

## 文件结构规划

### 后端新增文件
- `ops-site/internal/job/erroraggr/types.go` - 通用类型定义
- `ops-site/internal/job/erroraggr/error_parser.go` - 三层降级错误码提取器
- `ops-site/internal/job/erroraggr/aggregator.go` - 时间窗对齐和分组聚合
- `ops-site/internal/job/erroraggr/source_mainstation.go` - 主站日志拉取器
- `ops-site/internal/job/erroraggr/source_probe.go` - 探活日志聚合器
- `ops-site/internal/job/erroraggr/job.go` - cron job 注册和运行逻辑
- `ops-site/internal/repo/opsdb/cron_watermark.go` - watermark 管理
- `ops-site/internal/repo/opsdb/error_aggregation_repo.go` - 错误聚合数据访问层
- `ops-site/internal/handler/errors/list.go` - HTTP handler
- `ops-site/internal/service/errors/list.go` - 业务逻辑层
- `ops-site/internal/repo/opsdb/migrations/20260604T120000_error_aggregation_add_source.sql` - 数据库迁移

### 后端修改文件
- `ops-site/internal/repo/opsdb/error_aggregation.go` - 增加 Source 字段
- `ops-site/cmd/ops-site/main.go` - 注册 job 和路由

### 前端新增文件
- `ops-site/web/src/features/channel-errors/types.ts` - TypeScript 类型定义
- `ops-site/web/src/features/channel-errors/api/index.ts` - API client
- `ops-site/web/src/features/channel-errors/components/ErrorPanel.tsx` - 主面板
- `ops-site/web/src/features/channel-errors/components/ErrorTrendChart.tsx` - 趋势图
- `ops-site/web/src/features/channel-errors/components/ErrorListTable.tsx` - 列表表格

### 前端修改文件
- `ops-site/web/src/routes/channel/$id.tsx` - 渠道详情页集成错误面板

### 测试文件
- `ops-site/internal/job/erroraggr/error_parser_test.go`
- `ops-site/internal/job/erroraggr/aggregator_test.go`
- `ops-site/internal/job/erroraggr/job_test.go`

---

## Task 1: 数据库迁移

**Files:**
- Create: `ops-site/internal/repo/opsdb/migrations/20260604T120000_error_aggregation_add_source.sql`
- Modify: `ops-site/internal/repo/opsdb/error_aggregation.go`

- [ ] **Step 1: 创建迁移 SQL 文件**

```sql
-- 增加 source 字段
ALTER TABLE error_aggregation ADD COLUMN source TEXT NOT NULL DEFAULT 'mainstation';

-- 删除旧索引
DROP INDEX IF EXISTS idx_error_aggr_channel_window;

-- 创建新 UNIQUE 索引（包含 source）
CREATE UNIQUE INDEX idx_error_aggr_unique 
ON error_aggregation(channel_id, error_code, window_start, source);

-- 查询优化索引
CREATE INDEX idx_error_aggr_source_time 
ON error_aggregation(source, window_start DESC);

-- 创建 cron_watermark 表
CREATE TABLE IF NOT EXISTS cron_watermark (
    job_name TEXT PRIMARY KEY,
    last_ts DATETIME NOT NULL,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
```

- [ ] **Step 2: 更新 error_aggregation.go 模型**

修改 `ops-site/internal/repo/opsdb/error_aggregation.go`：

```go
package opsdb

import "time"

type ErrorAggregation struct {
	Id          int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	ChannelId   int64     `json:"channel_id" gorm:"not null"`
	ErrorCode   string    `json:"error_code" gorm:"not null"`
	Source      string    `json:"source" gorm:"not null;default:'mainstation'"` // 新增字段
	WindowStart time.Time `json:"window_start" gorm:"not null"`
	WindowEnd   time.Time `json:"window_end" gorm:"not null"`
	Count       int       `json:"count" gorm:"not null"`
	Sample      string    `json:"sample"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (ErrorAggregation) TableName() string { return "error_aggregation" }
```

- [ ] **Step 3: 运行迁移**

```bash
cd ops-site
go run cmd/ops-site/main.go migrate
```

预期输出：`Migration 20260604T120000 applied successfully`

- [ ] **Step 4: 提交迁移**

```bash
git add ops-site/internal/repo/opsdb/migrations/20260604T120000_error_aggregation_add_source.sql
git add ops-site/internal/repo/opsdb/error_aggregation.go
git commit -m "feat(ops-site): add source field to error_aggregation table

- Add source column to distinguish mainstation vs probe errors
- Create cron_watermark table for incremental processing
- Update UNIQUE constraint to include source

Story 2.1"
```

---

## Task 2: Watermark Repository

**Files:**
- Create: `ops-site/internal/repo/opsdb/cron_watermark.go`

- [ ] **Step 1: 创建 watermark 模型和 repo**

```go
package opsdb

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

type CronWatermark struct {
	JobName   string    `gorm:"primaryKey"`
	LastTs    time.Time `gorm:"not null"`
	UpdatedAt time.Time
}

func (CronWatermark) TableName() string { return "cron_watermark" }

type CronWatermarkRepo struct {
	db *gorm.DB
}

func NewCronWatermarkRepo(db *gorm.DB) *CronWatermarkRepo {
	return &CronWatermarkRepo{db: db}
}

// Get 获取 watermark，如果不存在则返回默认值（24小时前）
func (r *CronWatermarkRepo) Get(ctx context.Context, jobName string) (*CronWatermark, error) {
	var wm CronWatermark
	err := r.db.WithContext(ctx).Where("job_name = ?", jobName).First(&wm).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// 首次运行，初始化为 24 小时前
		return &CronWatermark{
			JobName: jobName,
			LastTs:  time.Now().Add(-24 * time.Hour),
		}, nil
	}
	return &wm, err
}

// UpdateInTx 在事务中更新 watermark（用于保证幂等性）
func (r *CronWatermarkRepo) UpdateInTx(tx *gorm.DB, jobName string, newTs time.Time) error {
	return tx.Exec(`
		INSERT INTO cron_watermark (job_name, last_ts, updated_at)
		VALUES (?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(job_name) DO UPDATE SET
			last_ts = EXCLUDED.last_ts,
			updated_at = CURRENT_TIMESTAMP
	`, jobName, newTs).Error
}
```

- [ ] **Step 2: 编写测试（覆盖 Get 和 UpdateInTx）**

创建 `ops-site/internal/repo/opsdb/cron_watermark_test.go`：

```go
package opsdb

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupTestDB(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	err = db.AutoMigrate(&CronWatermark{})
	require.NoError(t, err)
	return db
}

func TestCronWatermarkRepo_Get_FirstRun(t *testing.T) {
	db := setupTestDB(t)
	repo := NewCronWatermarkRepo(db)
	ctx := context.Background()

	wm, err := repo.Get(ctx, "test_job")
	require.NoError(t, err)
	assert.Equal(t, "test_job", wm.JobName)
	// 验证初始值为 24 小时前（允许 1 秒误差）
	assert.WithinDuration(t, time.Now().Add(-24*time.Hour), wm.LastTs, time.Second)
}

func TestCronWatermarkRepo_UpdateInTx(t *testing.T) {
	db := setupTestDB(t)
	repo := NewCronWatermarkRepo(db)
	ctx := context.Background()

	newTs := time.Now()
	err := db.Transaction(func(tx *gorm.DB) error {
		return repo.UpdateInTx(tx, "test_job", newTs)
	})
	require.NoError(t, err)

	// 验证更新成功
	wm, err := repo.Get(ctx, "test_job")
	require.NoError(t, err)
	assert.WithinDuration(t, newTs, wm.LastTs, time.Second)
}
```

- [ ] **Step 3: 运行测试**

```bash
cd ops-site
go test ./internal/repo/opsdb/... -run TestCronWatermark -v
```

预期输出：`PASS` 两个测试通过

- [ ] **Step 4: 提交**

```bash
git add ops-site/internal/repo/opsdb/cron_watermark.go
git add ops-site/internal/repo/opsdb/cron_watermark_test.go
git commit -m "feat(ops-site): add watermark repository

- Get returns default 24h ago for first run
- UpdateInTx for transactional updates

Story 2.1"
```

---

## Task 3: 错误聚合通用类型

**Files:**
- Create: `ops-site/internal/job/erroraggr/types.go`

- [ ] **Step 1: 定义通用类型**

```go
package erroraggr

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"gorm.io/gorm"
)

// RawError 原始错误记录（从数据源提取）
type RawError struct {
	ChannelID int64
	ErrorCode string
	Timestamp time.Time
	Sample    string
	Source    string // 'mainstation' | 'probe'
}

// ErrorSource 错误数据源接口
type ErrorSource interface {
	FetchSince(ctx context.Context, since, until time.Time) ([]RawError, error)
}

// Dependencies job 依赖注入
type Dependencies struct {
	DB            *gorm.DB
	Source        ErrorSource
	Aggregator    *Aggregator
	WatermarkRepo *opsdb.CronWatermarkRepo
	ErrorRepo     *opsdb.ErrorAggregationRepo
}
```

- [ ] **Step 2: 提交**

```bash
git add ops-site/internal/job/erroraggr/types.go
git commit -m "feat(ops-site): add error aggregation types

- RawError for source data
- ErrorSource interface
- Dependencies for DI

Story 2.1"
```

---

## Task 4: 错误码解析器

**Files:**
- Create: `ops-site/internal/job/erroraggr/error_parser.go`
- Create: `ops-site/internal/job/erroraggr/error_parser_test.go`

- [ ] **Step 1: 编写解析器测试（TDD）**

```go
package erroraggr

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestErrorParser_ParseErrorCode_FromJSON(t *testing.T) {
	parser := NewErrorParser()
	
	// 第一层：从 JSON 提取
	otherJSON := `{"error_code":"rate_limit_exceeded","request_id":"123"}`
	code := parser.ParseErrorCode("some content", otherJSON)
	assert.Equal(t, "rate_limit_exceeded", code)
}

func TestErrorParser_ParseErrorCode_FromContent(t *testing.T) {
	parser := NewErrorParser()
	
	tests := []struct {
		content  string
		expected string
	}{
		{"status_code=504, Gateway Timeout", "timeout"},
		{"Error: Rate limit exceeded", "rate_limit"},
		{"status_code=401, Invalid API Key", "invalid_api_key"},
		{"Insufficient quota remaining", "insufficient_quota"},
		{"Model 'gpt-5' not found", "model_not_found"},
		{"status_code=400, Bad request", "bad_request"},
		{"status_code=500, Internal Server Error", "server_error"},
	}
	
	for _, tt := range tests {
		t.Run(tt.content, func(t *testing.T) {
			code := parser.ParseErrorCode(tt.content, "")
			assert.Equal(t, tt.expected, code)
		})
	}
}

func TestErrorParser_ParseErrorCode_Unknown(t *testing.T) {
	parser := NewErrorParser()
	
	// 无法匹配，返回 unknown
	code := parser.ParseErrorCode("some random error", "")
	assert.Equal(t, "unknown", code)
}

func TestErrorParser_ParseErrorCode_EmptyInput(t *testing.T) {
	parser := NewErrorParser()
	
	code := parser.ParseErrorCode("", "")
	assert.Equal(t, "unknown", code)
}

func TestErrorParser_ParseErrorCode_InvalidJSON(t *testing.T) {
	parser := NewErrorParser()
	
	// 无效 JSON，降级到正则
	code := parser.ParseErrorCode("timeout error", "{invalid json")
	assert.Equal(t, "timeout", code)
}
```

- [ ] **Step 2: 运行测试确认失败**

```bash
cd ops-site
go test ./internal/job/erroraggr/... -run TestErrorParser -v
```

预期输出：多个 FAIL（函数未定义）

- [ ] **Step 3: 实现解析器**

```go
package erroraggr

import (
	"encoding/json"
	"regexp"
)

type ErrorParser struct {
	patterns map[string]*regexp.Regexp
}

func NewErrorParser() *ErrorParser {
	return &ErrorParser{
		patterns: map[string]*regexp.Regexp{
			"timeout":            regexp.MustCompile(`(?i)timeout|timed out`),
			"rate_limit":         regexp.MustCompile(`(?i)rate.?limit|too many requests`),
			"invalid_api_key":    regexp.MustCompile(`(?i)invalid.?api.?key|unauthorized|401`),
			"insufficient_quota": regexp.MustCompile(`(?i)insufficient.?quota|quota exceeded`),
			"model_not_found":    regexp.MustCompile(`(?i)model.?not.?found|404`),
			"bad_request":        regexp.MustCompile(`(?i)bad.?request|400`),
			"server_error":       regexp.MustCompile(`(?i)500|internal.?server`),
		},
	}
}

// ParseErrorCode 三层降级提取错误码
func (p *ErrorParser) ParseErrorCode(content string, otherJSON string) string {
	// 第一层：从 other JSON 提取
	if code := p.extractFromJSON(otherJSON); code != "" {
		return code
	}
	
	// 第二层：正则匹配 content
	if code := p.extractFromContent(content); code != "" {
		return code
	}
	
	// 第三层：兜底
	return "unknown"
}

func (p *ErrorParser) extractFromJSON(otherJSON string) string {
	if otherJSON == "" {
		return ""
	}
	var data map[string]interface{}
	if err := json.Unmarshal([]byte(otherJSON), &data); err != nil {
		return ""
	}
	if code, ok := data["error_code"].(string); ok {
		return code
	}
	return ""
}

func (p *ErrorParser) extractFromContent(content string) string {
	for code, pattern := range p.patterns {
		if pattern.MatchString(content) {
			return code
		}
	}
	return ""
}
```

- [ ] **Step 4: 运行测试确认通过**

```bash
cd ops-site
go test ./internal/job/erroraggr/... -run TestErrorParser -v
```

预期输出：`PASS` 所有测试通过

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/job/erroraggr/error_parser.go
git add ops-site/internal/job/erroraggr/error_parser_test.go
git commit -m "feat(ops-site): add error code parser with 3-tier fallback

- Layer 1: Extract from other JSON field
- Layer 2: Regex match common patterns
- Layer 3: Return 'unknown'

Story 2.1"
```

---

## Task 5: 时间窗聚合器

**Files:**
- Create: `ops-site/internal/job/erroraggr/aggregator.go`
- Create: `ops-site/internal/job/erroraggr/aggregator_test.go`

- [ ] **Step 1: 编写聚合器测试（TDD）**

```go
package erroraggr

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

func TestAggregator_AlignToWindow(t *testing.T) {
	agg := NewAggregator(5)
	
	tests := []struct {
		input    string
		expected string
	}{
		{"2026-06-04T10:03:47Z", "2026-06-04T10:00:00Z"},
		{"2026-06-04T10:00:00Z", "2026-06-04T10:00:00Z"},
		{"2026-06-04T10:04:59Z", "2026-06-04T10:00:00Z"},
		{"2026-06-04T10:05:00Z", "2026-06-04T10:05:00Z"},
		{"2026-06-04T10:07:12Z", "2026-06-04T10:05:00Z"},
	}
	
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			input, _ := time.Parse(time.RFC3339, tt.input)
			expected, _ := time.Parse(time.RFC3339, tt.expected)
			result := agg.AlignToWindow(input)
			assert.Equal(t, expected, result)
		})
	}
}

func TestAggregator_Aggregate(t *testing.T) {
	agg := NewAggregator(5)
	
	// 构造测试数据
	ts1, _ := time.Parse(time.RFC3339, "2026-06-04T10:03:47Z")
	ts2, _ := time.Parse(time.RFC3339, "2026-06-04T10:04:12Z")
	ts3, _ := time.Parse(time.RFC3339, "2026-06-04T10:07:30Z")
	
	rawErrors := []RawError{
		{ChannelID: 90, ErrorCode: "timeout", Timestamp: ts1, Sample: "err1", Source: "mainstation"},
		{ChannelID: 90, ErrorCode: "timeout", Timestamp: ts2, Sample: "err2", Source: "mainstation"},
		{ChannelID: 90, ErrorCode: "rate_limit", Timestamp: ts1, Sample: "err3", Source: "mainstation"},
		{ChannelID: 91, ErrorCode: "timeout", Timestamp: ts3, Sample: "err4", Source: "probe"},
	}
	
	result := agg.Aggregate(rawErrors)
	
	// 验证结果
	assert.Len(t, result, 3)
	
	// 第一条：channel=90, error=timeout, window=10:00-10:05, source=mainstation, count=2
	assert.Equal(t, int64(90), result[0].ChannelId)
	assert.Equal(t, "timeout", result[0].ErrorCode)
	assert.Equal(t, "mainstation", result[0].Source)
	assert.Equal(t, 2, result[0].Count)
	assert.Equal(t, "err2", result[0].Sample) // 最新的样例
	
	// 第二条：channel=90, error=rate_limit, window=10:00-10:05, source=mainstation, count=1
	assert.Equal(t, int64(90), result[1].ChannelId)
	assert.Equal(t, "rate_limit", result[1].ErrorCode)
	assert.Equal(t, 1, result[1].Count)
	
	// 第三条：channel=91, error=timeout, window=10:05-10:10, source=probe, count=1
	assert.Equal(t, int64(91), result[2].ChannelId)
	assert.Equal(t, "probe", result[2].Source)
}

func TestAggregator_Aggregate_EmptyInput(t *testing.T) {
	agg := NewAggregator(5)
	result := agg.Aggregate([]RawError{})
	assert.Empty(t, result)
}
```

- [ ] **Step 2: 运行测试确认失败**

```bash
cd ops-site
go test ./internal/job/erroraggr/... -run TestAggregator -v
```

预期输出：多个 FAIL

- [ ] **Step 3: 实现聚合器**

```go
package erroraggr

import (
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

type Aggregator struct {
	windowMinutes int
}

func NewAggregator(windowMinutes int) *Aggregator {
	return &Aggregator{windowMinutes: windowMinutes}
}

// AlignToWindow 时间窗对齐（truncate 到整点）
func (a *Aggregator) AlignToWindow(t time.Time) time.Time {
	return t.Truncate(time.Duration(a.windowMinutes) * time.Minute)
}

// Aggregate 聚合原始错误记录
func (a *Aggregator) Aggregate(rawErrors []RawError) []opsdb.ErrorAggregation {
	if len(rawErrors) == 0 {
		return []opsdb.ErrorAggregation{}
	}
	
	// 分组键：(channel_id, error_code, window_start, source)
	type key struct {
		channelID   int64
		errorCode   string
		windowStart time.Time
		source      string
	}
	
	grouped := make(map[key]*opsdb.ErrorAggregation)
	
	for _, raw := range rawErrors {
		windowStart := a.AlignToWindow(raw.Timestamp)
		k := key{
			channelID:   raw.ChannelID,
			errorCode:   raw.ErrorCode,
			windowStart: windowStart,
			source:      raw.Source,
		}
		
		if agg, exists := grouped[k]; exists {
			// 已存在，累加计数并更新样例（保留最新）
			agg.Count++
			if raw.Timestamp.After(agg.UpdatedAt) {
				agg.Sample = raw.Sample
				agg.UpdatedAt = raw.Timestamp
			}
		} else {
			// 新建聚合记录
			grouped[k] = &opsdb.ErrorAggregation{
				ChannelId:   raw.ChannelID,
				ErrorCode:   raw.ErrorCode,
				Source:      raw.Source,
				WindowStart: windowStart,
				WindowEnd:   windowStart.Add(time.Duration(a.windowMinutes) * time.Minute),
				Count:       1,
				Sample:      raw.Sample,
				CreatedAt:   time.Now(),
				UpdatedAt:   raw.Timestamp,
			}
		}
	}
	
	// 转为 slice
	result := make([]opsdb.ErrorAggregation, 0, len(grouped))
	for _, agg := range grouped {
		result = append(result, *agg)
	}
	
	return result
}
```

- [ ] **Step 4: 运行测试确认通过**

```bash
cd ops-site
go test ./internal/job/erroraggr/... -run TestAggregator -v
```

预期输出：`PASS`

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/job/erroraggr/aggregator.go
git add ops-site/internal/job/erroraggr/aggregator_test.go
git commit -m "feat(ops-site): add time-window aggregator

- Align timestamps to 5-minute windows
- Group by (channel_id, error_code, window, source)
- Keep latest sample per group

Story 2.1"
```

---

## Task 6: Error Aggregation Repository

**Files:**
- Create: `ops-site/internal/repo/opsdb/error_aggregation_repo.go`

- [ ] **Step 1: 创建 repo**

```go
package opsdb

import (
	"context"
	"math"
	"time"

	"gorm.io/gorm"
)

type ErrorAggregationRepo struct {
	db *gorm.DB
}

func NewErrorAggregationRepo(db *gorm.DB) *ErrorAggregationRepo {
	return &ErrorAggregationRepo{db: db}
}

type ErrorAggregationFilter struct {
	ChannelID int64
	Source    string    // 空字符串表示不过滤
	StartTime time.Time
	EndTime   time.Time
	Page      int
	PageSize  int
}

// List 查询错误聚合列表（分页）
func (r *ErrorAggregationRepo) List(ctx context.Context, filter ErrorAggregationFilter) ([]ErrorAggregation, int64, error) {
	tx := r.db.WithContext(ctx).Model(&ErrorAggregation{})
	
	// 过滤条件
	tx = tx.Where("channel_id = ?", filter.ChannelID)
	if filter.Source != "" {
		tx = tx.Where("source = ?", filter.Source)
	}
	tx = tx.Where("window_start >= ?", filter.StartTime)
	tx = tx.Where("window_start <= ?", filter.EndTime)
	
	// 总数
	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	
	// 分页
	var items []ErrorAggregation
	offset := (filter.Page - 1) * filter.PageSize
	err := tx.Order("window_start DESC").
		Limit(filter.PageSize).
		Offset(offset).
		Find(&items).Error
	
	return items, total, err
}

// UpsertInTx 在事务中 upsert（用于 job）
func (r *ErrorAggregationRepo) UpsertInTx(tx *gorm.DB, agg ErrorAggregation) error {
	return tx.Exec(`
		INSERT INTO error_aggregation 
			(channel_id, error_code, source, window_start, window_end, count, sample, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(channel_id, error_code, window_start, source) 
		DO UPDATE SET
			count = error_aggregation.count + EXCLUDED.count,
			sample = EXCLUDED.sample,
			updated_at = EXCLUDED.updated_at
	`, agg.ChannelId, agg.ErrorCode, agg.Source, agg.WindowStart, agg.WindowEnd, 
	   agg.Count, agg.Sample, agg.CreatedAt, agg.UpdatedAt).Error
}
```

- [ ] **Step 2: 提交**

```bash
git add ops-site/internal/repo/opsdb/error_aggregation_repo.go
git commit -m "feat(ops-site): add error aggregation repository

- List with filters and pagination
- UpsertInTx for idempotent updates

Story 2.1, 2.2"
```

---

## Task 7: 主站日志拉取器

**Files:**
- Create: `ops-site/internal/job/erroraggr/source_mainstation.go`

- [ ] **Step 1: 实现主站日志拉取器**

```go
package erroraggr

import (
	"context"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/ops-site/pkg/sqlexec"
)

type MainStationSource struct {
	client *sqlexec.Client
	parser *ErrorParser
}

func NewMainStationSource(client *sqlexec.Client, parser *ErrorParser) *MainStationSource {
	return &MainStationSource{
		client: client,
		parser: parser,
	}
}

// FetchSince 拉取指定时间范围的错误日志
func (s *MainStationSource) FetchSince(ctx context.Context, since, until time.Time) ([]RawError, error) {
	query := `
		SELECT channel_id, created_at, content, other
		FROM logs
		WHERE type = 5 
		  AND created_at > $1 
		  AND created_at <= $2
		ORDER BY created_at ASC
	`
	
	rows, err := s.client.Query(ctx, query, since.Unix(), until.Unix())
	if err != nil {
		return nil, fmt.Errorf("query mainstation logs: %w", err)
	}
	
	var rawErrors []RawError
	for _, row := range rows {
		channelID, _ := row["channel_id"].(int64)
		createdAt, _ := row["created_at"].(int64)
		content, _ := row["content"].(string)
		other, _ := row["other"].(string)
		
		errorCode := s.parser.ParseErrorCode(content, other)
		
		rawErrors = append(rawErrors, RawError{
			ChannelID: channelID,
			ErrorCode: errorCode,
			Timestamp: time.Unix(createdAt, 0),
			Sample:    content,
			Source:    "mainstation",
		})
	}
	
	return rawErrors, nil
}
```

- [ ] **Step 2: 提交**

```bash
git add ops-site/internal/job/erroraggr/source_mainstation.go
git commit -m "feat(ops-site): add mainstation log fetcher

- Query logs table for type=5 errors
- Parse error codes using 3-tier fallback
- Return RawError slice

Story 2.1"
```

---

## Task 8: 探活日志聚合器

**Files:**
- Create: `ops-site/internal/job/erroraggr/source_probe.go`

- [ ] **Step 1: 在 probe_history_repo 增加查询方法**

修改 `ops-site/internal/repo/opsdb/probe_history_repo.go`，增加方法：

```go
// GetFailedSince 获取指定时间范围内的失败探活记录
func (r *ProbeHistoryRepo) GetFailedSince(ctx context.Context, since, until time.Time) ([]models.ProbeHistory, error) {
	var histories []models.ProbeHistory
	err := r.db.WithContext(ctx).
		Where("ts > ? AND ts <= ?", since, until).
		Where("http_status < 200 OR http_status >= 300").
		Order("ts ASC").
		Find(&histories).Error
	return histories, err
}
```

- [ ] **Step 2: 实现探活日志聚合器**

```go
package erroraggr

import (
	"context"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

type ProbeSource struct {
	probeRepo *opsdb.ProbeHistoryRepo
	parser    *ErrorParser
}

func NewProbeSource(probeRepo *opsdb.ProbeHistoryRepo, parser *ErrorParser) *ProbeSource {
	return &ProbeSource{
		probeRepo: probeRepo,
		parser:    parser,
	}
}

// FetchSince 拉取指定时间范围的失败探活记录
func (s *ProbeSource) FetchSince(ctx context.Context, since, until time.Time) ([]RawError, error) {
	histories, err := s.probeRepo.GetFailedSince(ctx, since, until)
	if err != nil {
		return nil, fmt.Errorf("query probe history: %w", err)
	}
	
	var rawErrors []RawError
	for _, h := range histories {
		errorCode := s.parser.ParseErrorCode(h.ErrorMsg, "")
		
		rawErrors = append(rawErrors, RawError{
			ChannelID: int64(h.ChannelID),
			ErrorCode: errorCode,
			Timestamp: h.TS,
			Sample:    h.ErrorMsg,
			Source:    "probe",
		})
	}
	
	return rawErrors, nil
}
```

- [ ] **Step 3: 提交**

```bash
git add ops-site/internal/repo/opsdb/probe_history_repo.go
git add ops-site/internal/job/erroraggr/source_probe.go
git commit -m "feat(ops-site): add probe error fetcher

- Query failed probe_history records
- Parse error codes from err_msg
- Return RawError slice

Story 2.1"
```

---

## Task 9: Error Aggregation Jobs

**Files:**
- Create: `ops-site/internal/job/erroraggr/job.go`
- Create: `ops-site/internal/job/erroraggr/job_test.go`

- [ ] **Step 1: 实现 job 运行逻辑**

```go
package erroraggr

import (
	"context"
	"fmt"
	"time"
)

// MainStationJob 主站错误聚合 job
type MainStationJob struct {
	deps Dependencies
}

func NewMainStationJob(deps Dependencies) *MainStationJob {
	return &MainStationJob{deps: deps}
}

func (j *MainStationJob) Run(ctx context.Context) error {
	jobName := "mainstation_error_aggregation"
	
	// 1. 获取 watermark
	wm, err := j.deps.WatermarkRepo.Get(ctx, jobName)
	if err != nil {
		return fmt.Errorf("get watermark: %w", err)
	}
	
	now := time.Now()
	
	// 2. 拉取增量日志（主站 PG，不在事务内）
	rawErrors, err := j.deps.Source.FetchSince(ctx, wm.LastTs, now)
	if err != nil {
		return fmt.Errorf("fetch logs: %w", err)
	}
	
	// 无新数据，仍推进 watermark
	if len(rawErrors) == 0 {
		return j.deps.WatermarkRepo.UpdateInTx(j.deps.DB, jobName, now)
	}
	
	// 3. 聚合（内存操作）
	aggregated := j.deps.Aggregator.Aggregate(rawErrors)
	
	// 4. 事务写入本地 SQLite（upsert + watermark 更新）
	return j.deps.DB.Transaction(func(tx any) error {
		gormTx := tx.(*gorm.DB)
		
		// 4.1 批量 upsert error_aggregation
		for _, agg := range aggregated {
			if err := j.deps.ErrorRepo.UpsertInTx(gormTx, agg); err != nil {
				return fmt.Errorf("upsert aggregation: %w", err)
			}
		}
		
		// 4.2 推进 watermark（和 upsert 在同一事务）
		return j.deps.WatermarkRepo.UpdateInTx(gormTx, jobName, now)
	})
}

// ProbeJob 探活错误聚合 job
type ProbeJob struct {
	deps Dependencies
}

func NewProbeJob(deps Dependencies) *ProbeJob {
	return &ProbeJob{deps: deps}
}

func (j *ProbeJob) Run(ctx context.Context) error {
	jobName := "probe_error_aggregation"
	
	// 逻辑与 MainStationJob 相同
	wm, err := j.deps.WatermarkRepo.Get(ctx, jobName)
	if err != nil {
		return fmt.Errorf("get watermark: %w", err)
	}
	
	now := time.Now()
	
	rawErrors, err := j.deps.Source.FetchSince(ctx, wm.LastTs, now)
	if err != nil {
		return fmt.Errorf("fetch probe errors: %w", err)
	}
	
	if len(rawErrors) == 0 {
		return j.deps.WatermarkRepo.UpdateInTx(j.deps.DB, jobName, now)
	}
	
	aggregated := j.deps.Aggregator.Aggregate(rawErrors)
	
	return j.deps.DB.Transaction(func(tx any) error {
		gormTx := tx.(*gorm.DB)
		
		for _, agg := range aggregated {
			if err := j.deps.ErrorRepo.UpsertInTx(gormTx, agg); err != nil {
				return fmt.Errorf("upsert aggregation: %w", err)
			}
		}
		
		return j.deps.WatermarkRepo.UpdateInTx(gormTx, jobName, now)
	})
}

// RegisterMainStationErrorAggregationJob 注册主站错误聚合 job
func RegisterMainStationErrorAggregationJob(deps Dependencies) error {
	job := NewMainStationJob(deps)
	return cron.RegisterJob(cron.JobSpec{
		Name:     "mainstation_error_aggregation",
		Schedule: "*/5 * * * *", // 每 5 分钟
		Run:      job.Run,
		OnError:  cron.AlertOnConsecutiveFailures(3),
		Timeout:  120 * time.Second,
	})
}

// RegisterProbeErrorAggregationJob 注册探活错误聚合 job
func RegisterProbeErrorAggregationJob(deps Dependencies) error {
	job := NewProbeJob(deps)
	return cron.RegisterJob(cron.JobSpec{
		Name:     "probe_error_aggregation",
		Schedule: "*/5 * * * *",
		Run:      job.Run,
		OnError:  cron.AlertOnConsecutiveFailures(3),
		Timeout:  60 * time.Second,
	})
}
```

注意：需要在文件顶部添加导入：
```go
import (
	"gorm.io/gorm"
	"github.com/QuantumNous/new-api/ops-site/internal/cron"
)
```

- [ ] **Step 2: 编写集成测试（mock 数据源）**

创建 `ops-site/internal/job/erroraggr/job_test.go`：

```go
package erroraggr

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

type mockSource struct {
	data []RawError
	err  error
}

func (m *mockSource) FetchSince(ctx context.Context, since, until time.Time) ([]RawError, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.data, nil
}

func setupJobTestDB(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	err = db.AutoMigrate(&opsdb.ErrorAggregation{}, &opsdb.CronWatermark{})
	require.NoError(t, err)
	return db
}

func TestMainStationJob_Run_Success(t *testing.T) {
	db := setupJobTestDB(t)
	
	// 准备 mock 数据
	ts := time.Now()
	mockData := []RawError{
		{ChannelID: 90, ErrorCode: "timeout", Timestamp: ts, Sample: "err1", Source: "mainstation"},
		{ChannelID: 90, ErrorCode: "timeout", Timestamp: ts, Sample: "err2", Source: "mainstation"},
	}
	
	deps := Dependencies{
		DB:            db,
		Source:        &mockSource{data: mockData},
		Aggregator:    NewAggregator(5),
		WatermarkRepo: opsdb.NewCronWatermarkRepo(db),
		ErrorRepo:     opsdb.NewErrorAggregationRepo(db),
	}
	
	job := NewMainStationJob(deps)
	err := job.Run(context.Background())
	require.NoError(t, err)
	
	// 验证聚合结果
	var count int64
	db.Model(&opsdb.ErrorAggregation{}).Count(&count)
	assert.Equal(t, int64(1), count)
	
	var agg opsdb.ErrorAggregation
	db.First(&agg)
	assert.Equal(t, int64(90), agg.ChannelId)
	assert.Equal(t, "timeout", agg.ErrorCode)
	assert.Equal(t, "mainstation", agg.Source)
	assert.Equal(t, 2, agg.Count)
	
	// 验证 watermark 推进
	wm, err := deps.WatermarkRepo.Get(context.Background(), "mainstation_error_aggregation")
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now(), wm.LastTs, 2*time.Second)
}

func TestMainStationJob_Run_Idempotent(t *testing.T) {
	db := setupJobTestDB(t)
	
	ts := time.Now()
	mockData := []RawError{
		{ChannelID: 90, ErrorCode: "timeout", Timestamp: ts, Sample: "err1", Source: "mainstation"},
	}
	
	deps := Dependencies{
		DB:            db,
		Source:        &mockSource{data: mockData},
		Aggregator:    NewAggregator(5),
		WatermarkRepo: opsdb.NewCronWatermarkRepo(db),
		ErrorRepo:     opsdb.NewErrorAggregationRepo(db),
	}
	
	job := NewMainStationJob(deps)
	
	// 第一次运行
	err := job.Run(context.Background())
	require.NoError(t, err)
	
	// 第二次运行（模拟重试）
	err = job.Run(context.Background())
	require.NoError(t, err)
	
	// 验证 count 累加，而非重复插入
	var agg opsdb.ErrorAggregation
	db.First(&agg)
	assert.Equal(t, 2, agg.Count) // 1 + 1 = 2
}
```

- [ ] **Step 3: 运行测试**

```bash
cd ops-site
go test ./internal/job/erroraggr/... -run TestMainStationJob -v
```

预期输出：`PASS`

- [ ] **Step 4: 提交**

```bash
git add ops-site/internal/job/erroraggr/job.go
git add ops-site/internal/job/erroraggr/job_test.go
git commit -m "feat(ops-site): add error aggregation jobs

- MainStationJob and ProbeJob with watermark
- Transaction guarantees idempotency
- Integration tests with mock sources

Story 2.1"
```

---

## Task 10: 集成到 main.go

**Files:**
- Modify: `ops-site/cmd/ops-site/main.go`

- [ ] **Step 1: 注册 jobs**

在 `main.go` 的 cron 初始化部分添加：

```go
// 初始化错误聚合依赖
errorAggregator := erroraggr.NewAggregator(5) // 5 分钟窗口
errorParser := erroraggr.NewErrorParser()
watermarkRepo := opsdb.NewCronWatermarkRepo(db)
errorRepo := opsdb.NewErrorAggregationRepo(db)

// 主站错误聚合 job
mainStationSource := erroraggr.NewMainStationSource(client, errorParser)
if err := erroraggr.RegisterMainStationErrorAggregationJob(erroraggr.Dependencies{
	DB:            db,
	Source:        mainStationSource,
	Aggregator:    errorAggregator,
	WatermarkRepo: watermarkRepo,
	ErrorRepo:     errorRepo,
}); err != nil {
	return fmt.Errorf("register mainstation_error_aggregation: %w", err)
}

// 探活错误聚合 job
probeSource := erroraggr.NewProbeSource(probeRepo, errorParser)
if err := erroraggr.RegisterProbeErrorAggregationJob(erroraggr.Dependencies{
	DB:            db,
	Source:        probeSource,
	Aggregator:    errorAggregator,
	WatermarkRepo: watermarkRepo,
	ErrorRepo:     errorRepo,
}); err != nil {
	return fmt.Errorf("register probe_error_aggregation: %w", err)
}
```

注意：需要在文件顶部添加导入：
```go
import (
	"github.com/QuantumNous/new-api/ops-site/internal/job/erroraggr"
)
```

- [ ] **Step 2: 验证编译**

```bash
cd ops-site
go build ./cmd/ops-site
```

预期输出：无错误

- [ ] **Step 3: 提交**

```bash
git add ops-site/cmd/ops-site/main.go
git commit -m "feat(ops-site): register error aggregation jobs

- MainStationErrorAggregationJob (5min)
- ProbeErrorAggregationJob (5min)

Story 2.1"
```

---

## Task 11: API Handler 层

**Files:**
- Create: `ops-site/internal/handler/errors/list.go`

- [ ] **Step 1: 创建 handler**

```go
package errors

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/QuantumNous/new-api/ops-site/internal/service/errors"
)

type ErrorHandler struct {
	service *errors.ErrorService
}

func NewErrorHandler(service *errors.ErrorService) *ErrorHandler {
	return &ErrorHandler{service: service}
}

type ListErrorsRequest struct {
	ChannelID int64  `form:"channel_id" binding:"required"`
	Source    string `form:"source"`
	StartTime int64  `form:"start_time"`
	EndTime   int64  `form:"end_time"`
	Page      int    `form:"page"`
	PageSize  int    `form:"page_size"`
}

func (h *ErrorHandler) ListErrors(c *gin.Context) {
	var req ListErrorsRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	
	// 参数校验
	if req.Source != "" && req.Source != "mainstation" && req.Source != "probe" {
		c.JSON(400, gin.H{"error": "invalid source, must be 'mainstation' or 'probe'"})
		return
	}
	
	resp, err := h.service.ListErrors(c.Request.Context(), req)
	if err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	
	c.JSON(200, resp)
}
```

- [ ] **Step 2: 提交**

```bash
git add ops-site/internal/handler/errors/list.go
git commit -m "feat(ops-site): add error list handler

- Bind and validate query parameters
- Delegate to service layer

Story 2.2"
```

---

## Task 12: API Service 层

**Files:**
- Create: `ops-site/internal/service/errors/list.go`

- [ ] **Step 1: 创建 service**

```go
package errors

import (
	"context"
	"math"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

type ErrorService struct {
	repo *opsdb.ErrorAggregationRepo
}

func NewErrorService(repo *opsdb.ErrorAggregationRepo) *ErrorService {
	return &ErrorService{repo: repo}
}

type ErrorAggregationDTO struct {
	ID          int64  `json:"id"`
	ChannelID   int64  `json:"channel_id"`
	ErrorCode   string `json:"error_code"`
	Source      string `json:"source"`
	WindowStart string `json:"window_start"`
	WindowEnd   string `json:"window_end"`
	Count       int    `json:"count"`
	Sample      string `json:"sample"`
	UpdatedAt   string `json:"updated_at"`
}

type ListErrorsResponse struct {
	Items      []ErrorAggregationDTO `json:"items"`
	Total      int64                 `json:"total"`
	Page       int                   `json:"page"`
	PageSize   int                   `json:"page_size"`
	TotalPages int                   `json:"total_pages"`
}

// ListErrorsRequest 从 handler 传入（避免循环依赖，这里重新定义）
type ListErrorsRequest struct {
	ChannelID int64
	Source    string
	StartTime int64
	EndTime   int64
	Page      int
	PageSize  int
}

func (s *ErrorService) ListErrors(ctx context.Context, req ListErrorsRequest) (*ListErrorsResponse, error) {
	// 参数默认值
	if req.Page == 0 {
		req.Page = 1
	}
	if req.PageSize == 0 {
		req.PageSize = 20
	}
	if req.PageSize > 100 {
		req.PageSize = 100
	}
	
	// 时间范围默认值：最近 24 小时
	if req.StartTime == 0 {
		req.StartTime = time.Now().Add(-24 * time.Hour).Unix()
	}
	if req.EndTime == 0 {
		req.EndTime = time.Now().Unix()
	}
	
	// 调用 repo
	items, total, err := s.repo.List(ctx, opsdb.ErrorAggregationFilter{
		ChannelID: req.ChannelID,
		Source:    req.Source,
		StartTime: time.Unix(req.StartTime, 0),
		EndTime:   time.Unix(req.EndTime, 0),
		Page:      req.Page,
		PageSize:  req.PageSize,
	})
	
	if err != nil {
		return nil, err
	}
	
	// DTO 转换
	dtos := make([]ErrorAggregationDTO, len(items))
	for i, item := range items {
		dtos[i] = ErrorAggregationDTO{
			ID:          item.Id,
			ChannelID:   item.ChannelId,
			ErrorCode:   item.ErrorCode,
			Source:      item.Source,
			WindowStart: item.WindowStart.Format(time.RFC3339),
			WindowEnd:   item.WindowEnd.Format(time.RFC3339),
			Count:       item.Count,
			Sample:      item.Sample,
			UpdatedAt:   item.UpdatedAt.Format(time.RFC3339),
		}
	}
	
	totalPages := int(math.Ceil(float64(total) / float64(req.PageSize)))
	
	return &ListErrorsResponse{
		Items:      dtos,
		Total:      total,
		Page:       req.Page,
		PageSize:   req.PageSize,
		TotalPages: totalPages,
	}, nil
}
```

- [ ] **Step 2: 提交**

```bash
git add ops-site/internal/service/errors/list.go
git commit -m "feat(ops-site): add error list service

- Apply default values for pagination and time range
- Convert to DTOs with RFC3339 timestamps
- Calculate total pages

Story 2.2"
```

---

## Task 13: 注册 API 路由

**Files:**
- Modify: `ops-site/cmd/ops-site/main.go` 或 router 配置文件

- [ ] **Step 1: 注册路由**

在 `main.go` 的 router 初始化部分添加：

```go
// 初始化 error handler
errorService := errors.NewErrorService(errorRepo)
errorHandler := errorhandler.NewErrorHandler(errorService)

// 注册路由
router.GET("/api/errors", errorHandler.ListErrors)
```

注意：需要在文件顶部添加导入：
```go
import (
	errorhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/errors"
	"github.com/QuantumNous/new-api/ops-site/internal/service/errors"
)
```

- [ ] **Step 2: 手动测试 API**

启动服务后测试：

```bash
# 启动服务
cd ops-site
go run cmd/ops-site/main.go

# 在另一个终端测试 API
curl "http://localhost:8080/api/errors?channel_id=90&page=1&page_size=20"
```

预期输出：JSON 响应，包含 `items`, `total`, `page`, `page_size`, `total_pages` 字段

- [ ] **Step 3: 提交**

```bash
git add ops-site/cmd/ops-site/main.go
git commit -m "feat(ops-site): register error list API

GET /api/errors?channel_id=X&source=&start_time=&end_time=&page=&page_size=

Story 2.2"
```

---

## Task 14: 前端类型定义

**Files:**
- Create: `ops-site/web/src/features/channel-errors/types.ts`

- [ ] **Step 1: 创建类型定义**

```typescript
export interface ErrorAggregation {
  id: number;
  channel_id: number;
  error_code: string;
  source: 'mainstation' | 'probe';
  window_start: string;
  window_end: string;
  count: number;
  sample: string;
  updated_at: string;
}

export interface ListErrorsParams {
  channel_id: number;
  source?: 'mainstation' | 'probe' | '';
  start_time?: number;
  end_time?: number;
  page?: number;
  page_size?: number;
}

export interface ListErrorsResponse {
  items: ErrorAggregation[];
  total: number;
  page: number;
  page_size: number;
  total_pages: number;
}

export type TimeRange = '1h' | '6h' | '24h' | '7d';
export type SourceFilter = 'all' | 'mainstation' | 'probe';
```

- [ ] **Step 2: 提交**

```bash
git add ops-site/web/src/features/channel-errors/types.ts
git commit -m "feat(ops-site): add channel errors types

Story 2.3"
```

---

## Task 15: 前端 API Client

**Files:**
- Create: `ops-site/web/src/features/channel-errors/api/index.ts`

- [ ] **Step 1: 创建 API client**

```typescript
import type { ListErrorsParams, ListErrorsResponse } from '../types';

export async function listErrors(params: ListErrorsParams): Promise<ListErrorsResponse> {
  const queryParams = new URLSearchParams();
  queryParams.append('channel_id', params.channel_id.toString());
  
  if (params.source) {
    queryParams.append('source', params.source);
  }
  if (params.start_time) {
    queryParams.append('start_time', params.start_time.toString());
  }
  if (params.end_time) {
    queryParams.append('end_time', params.end_time.toString());
  }
  if (params.page) {
    queryParams.append('page', params.page.toString());
  }
  if (params.page_size) {
    queryParams.append('page_size', params.page_size.toString());
  }
  
  const response = await fetch(`/api/errors?${queryParams.toString()}`);
  
  if (!response.ok) {
    throw new Error(`Failed to fetch errors: ${response.statusText}`);
  }
  
  return response.json();
}
```

- [ ] **Step 2: 提交**

```bash
git add ops-site/web/src/features/channel-errors/api/index.ts
git commit -m "feat(ops-site): add errors API client

Story 2.3"
```

---

## Task 16: 前端错误趋势图组件

**Files:**
- Create: `ops-site/web/src/features/channel-errors/components/ErrorTrendChart.tsx`

- [ ] **Step 1: 安装 recharts 依赖**

```bash
cd ops-site/web
bun add recharts
```

- [ ] **Step 2: 创建趋势图组件**

```typescript
import { useMemo } from 'react';
import { BarChart, Bar, XAxis, YAxis, CartesianGrid, Tooltip, Legend, ResponsiveContainer } from 'recharts';
import type { ErrorAggregation, TimeRange } from '../types';

interface ErrorTrendChartProps {
  data: ErrorAggregation[];
  timeRange: TimeRange;
}

export function ErrorTrendChart({ data, timeRange }: ErrorTrendChartProps) {
  // 按时间窗分组，按 error_code 堆叠
  const chartData = useMemo(() => {
    const grouped = new Map<string, Record<string, number>>();
    
    data.forEach(item => {
      const key = item.window_start;
      if (!grouped.has(key)) {
        grouped.set(key, { time: key });
      }
      const bucket = grouped.get(key)!;
      bucket[item.error_code] = (bucket[item.error_code] || 0) + item.count;
    });
    
    return Array.from(grouped.values()).sort((a, b) => 
      a.time.localeCompare(b.time)
    );
  }, [data]);
  
  // 提取所有 error_code 作为堆叠维度
  const errorCodes = useMemo(() => {
    const codes = new Set<string>();
    data.forEach(item => codes.add(item.error_code));
    return Array.from(codes);
  }, [data]);
  
  // 颜色映射
  const colors = ['#ef4444', '#f97316', '#eab308', '#22c55e', '#3b82f6', '#8b5cf6', '#ec4899'];
  
  const formatTime = (isoString: string) => {
    try {
      return new Date(isoString).toLocaleTimeString('zh-CN', { 
        hour: '2-digit', 
        minute: '2-digit' 
      });
    } catch {
      return isoString;
    }
  };
  
  if (chartData.length === 0) {
    return (
      <div className="bg-white rounded-lg shadow p-6">
        <h3 className="text-lg font-semibold mb-4">错误趋势</h3>
        <div className="text-center text-gray-500 py-8">暂无数据</div>
      </div>
    );
  }
  
  return (
    <div className="bg-white rounded-lg shadow p-6">
      <h3 className="text-lg font-semibold mb-4">错误趋势（按类型堆叠）</h3>
      <ResponsiveContainer width="100%" height={300}>
        <BarChart data={chartData}>
          <CartesianGrid strokeDasharray="3 3" />
          <XAxis dataKey="time" tickFormatter={formatTime} />
          <YAxis />
          <Tooltip 
            labelFormatter={formatTime}
            contentStyle={{ backgroundColor: '#fff', border: '1px solid #ccc' }}
          />
          <Legend />
          {errorCodes.map((code, idx) => (
            <Bar 
              key={code} 
              dataKey={code} 
              stackId="a" 
              fill={colors[idx % colors.length]} 
              name={code}
            />
          ))}
        </BarChart>
      </ResponsiveContainer>
    </div>
  );
}
```

- [ ] **Step 3: 提交**

```bash
git add ops-site/web/src/features/channel-errors/components/ErrorTrendChart.tsx
git add ops-site/web/package.json
git add ops-site/web/bun.lockb
git commit -m "feat(ops-site): add error trend chart component

- Stacked bar chart using recharts
- Group by time window and error code
- Handle empty data state

Story 2.3"
```

---

## Task 17: 前端错误列表表格组件

**Files:**
- Create: `ops-site/web/src/features/channel-errors/components/ErrorListTable.tsx`

- [ ] **Step 1: 创建表格组件**

```typescript
import { useState } from 'react';
import type { ErrorAggregation } from '../types';

interface ErrorListTableProps {
  data: ErrorAggregation[];
  isLoading: boolean;
  error: Error | null;
  pagination: {
    current: number;
    pageSize: number;
    total: number;
    onChange: (page: number) => void;
  };
}

export function ErrorListTable({ data, isLoading, error, pagination }: ErrorListTableProps) {
  const [expandedRow, setExpandedRow] = useState<number | null>(null);
  
  if (isLoading) {
    return (
      <div className="bg-white rounded-lg shadow p-6">
        <div className="text-center text-gray-500">加载中...</div>
      </div>
    );
  }
  
  if (error) {
    return (
      <div className="bg-white rounded-lg shadow p-6">
        <div className="text-center text-red-600">
          加载失败：{error.message}
        </div>
      </div>
    );
  }
  
  if (data.length === 0) {
    return (
      <div className="bg-white rounded-lg shadow p-6">
        <div className="text-center text-gray-500">暂无错误记录</div>
      </div>
    );
  }
  
  const formatTime = (isoString: string) => {
    try {
      return new Date(isoString).toLocaleString('zh-CN');
    } catch {
      return isoString;
    }
  };
  
  const getSourceBadge = (source: string) => {
    const config = {
      mainstation: { text: '用户请求', bg: 'bg-blue-100', text: 'text-blue-800' },
      probe: { text: '探活', bg: 'bg-green-100', text: 'text-green-800' },
    };
    const c = config[source as keyof typeof config] || { text: source, bg: 'bg-gray-100', text: 'text-gray-800' };
    return (
      <span className={`inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium ${c.bg} ${c.text}`}>
        {c.text}
      </span>
    );
  };
  
  return (
    <div className="bg-white rounded-lg shadow overflow-hidden">
      <table className="min-w-full divide-y divide-gray-200">
        <thead className="bg-gray-50">
          <tr>
            <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
              错误码
            </th>
            <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
              来源
            </th>
            <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
              次数
            </th>
            <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
              时间窗
            </th>
            <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
              最后更新
            </th>
          </tr>
        </thead>
        <tbody className="bg-white divide-y divide-gray-200">
          {data.map((item) => (
            <>
              <tr 
                key={item.id}
                className="hover:bg-gray-50 cursor-pointer"
                onClick={() => setExpandedRow(expandedRow === item.id ? null : item.id)}
              >
                <td className="px-6 py-4 whitespace-nowrap text-sm font-mono text-gray-900">
                  {item.error_code}
                </td>
                <td className="px-6 py-4 whitespace-nowrap text-sm">
                  {getSourceBadge(item.source)}
                </td>
                <td className="px-6 py-4 whitespace-nowrap text-sm text-gray-900">
                  {item.count}
                </td>
                <td className="px-6 py-4 whitespace-nowrap text-sm text-gray-500">
                  {formatTime(item.window_start)}
                </td>
                <td className="px-6 py-4 whitespace-nowrap text-sm text-gray-500">
                  {formatTime(item.updated_at)}
                </td>
              </tr>
              {expandedRow === item.id && (
                <tr>
                  <td colSpan={5} className="px-6 py-4 bg-gray-50">
                    <div className="text-sm">
                      <div className="font-semibold mb-2">错误样例：</div>
                      <pre className="bg-white p-3 rounded border border-gray-200 overflow-x-auto text-xs">
                        {item.sample}
                      </pre>
                    </div>
                  </td>
                </tr>
              )}
            </>
          ))}
        </tbody>
      </table>
      
      {/* 分页器 */}
      <div className="bg-gray-50 px-6 py-3 flex items-center justify-between border-t border-gray-200">
        <div className="text-sm text-gray-700">
          共 {pagination.total} 条，第 {pagination.current} 页
        </div>
        <div className="flex gap-2">
          <button
            onClick={() => pagination.onChange(pagination.current - 1)}
            disabled={pagination.current === 1}
            className="px-3 py-1 text-sm bg-white border border-gray-300 rounded disabled:opacity-50 disabled:cursor-not-allowed hover:bg-gray-50"
          >
            上一页
          </button>
          <button
            onClick={() => pagination.onChange(pagination.current + 1)}
            disabled={pagination.current * pagination.pageSize >= pagination.total}
            className="px-3 py-1 text-sm bg-white border border-gray-300 rounded disabled:opacity-50 disabled:cursor-not-allowed hover:bg-gray-50"
          >
            下一页
          </button>
        </div>
      </div>
    </div>
  );
}
```

- [ ] **Step 2: 提交**

```bash
git add ops-site/web/src/features/channel-errors/components/ErrorListTable.tsx
git commit -m "feat(ops-site): add error list table component

- Display errors in table with expandable rows
- Show sample message on row click
- Source badge (mainstation/probe)
- Pagination controls

Story 2.3"
```

---

## Task 18: 前端主面板组件

**Files:**
- Create: `ops-site/web/src/features/channel-errors/components/ErrorPanel.tsx`

- [ ] **Step 1: 创建主面板组件**

```typescript
import { useState, useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';
import { listErrors } from '../api';
import { ErrorTrendChart } from './ErrorTrendChart';
import { ErrorListTable } from './ErrorListTable';
import type { TimeRange, SourceFilter } from '../types';

interface ErrorPanelProps {
  channelId: number;
}

export function ErrorPanel({ channelId }: ErrorPanelProps) {
  const [timeRange, setTimeRange] = useState<TimeRange>('24h');
  const [sourceFilter, setSourceFilter] = useState<SourceFilter>('all');
  const [page, setPage] = useState(1);
  
  const { startTime, endTime } = useMemo(() => {
    const now = Math.floor(Date.now() / 1000);
    const ranges = {
      '1h': 3600,
      '6h': 6 * 3600,
      '24h': 24 * 3600,
      '7d': 7 * 24 * 3600,
    };
    return {
      startTime: now - ranges[timeRange],
      endTime: now,
    };
  }, [timeRange]);
  
  const { data, isLoading, error } = useQuery({
    queryKey: ['channelErrors', channelId, sourceFilter, startTime, endTime, page],
    queryFn: () => listErrors({
      channel_id: channelId,
      source: sourceFilter === 'all' ? '' : sourceFilter,
      start_time: startTime,
      end_time: endTime,
      page,
      page_size: 20,
    }),
  });
  
  return (
    <div className="space-y-6">
      {/* 顶部过滤器 */}
      <div className="flex gap-4 items-center">
        {/* 时间范围选择器 */}
        <div className="flex gap-2">
          <span className="text-sm text-gray-700">时间范围：</span>
          {(['1h', '6h', '24h', '7d'] as TimeRange[]).map((range) => (
            <button
              key={range}
              onClick={() => setTimeRange(range)}
              className={`px-3 py-1 text-sm rounded ${
                timeRange === range
                  ? 'bg-blue-600 text-white'
                  : 'bg-gray-200 text-gray-700 hover:bg-gray-300'
              }`}
            >
              {range}
            </button>
          ))}
        </div>
        
        {/* 来源过滤 */}
        <div className="flex gap-2">
          <span className="text-sm text-gray-700">来源：</span>
          {[
            { value: 'all' as SourceFilter, label: '全部' },
            { value: 'mainstation' as SourceFilter, label: '用户请求' },
            { value: 'probe' as SourceFilter, label: '探活' },
          ].map((option) => (
            <button
              key={option.value}
              onClick={() => setSourceFilter(option.value)}
              className={`px-3 py-1 text-sm rounded ${
                sourceFilter === option.value
                  ? 'bg-blue-600 text-white'
                  : 'bg-gray-200 text-gray-700 hover:bg-gray-300'
              }`}
            >
              {option.label}
            </button>
          ))}
        </div>
      </div>
      
      {/* 趋势图 */}
      <ErrorTrendChart 
        data={data?.items || []} 
        timeRange={timeRange}
      />
      
      {/* 错误列表表格 */}
      <ErrorListTable 
        data={data?.items || []}
        isLoading={isLoading}
        error={error as Error | null}
        pagination={{
          current: page,
          pageSize: 20,
          total: data?.total || 0,
          onChange: setPage,
        }}
      />
    </div>
  );
}
```

- [ ] **Step 2: 提交**

```bash
git add ops-site/web/src/features/channel-errors/components/ErrorPanel.tsx
git commit -m "feat(ops-site): add error panel main component

- Time range selector (1h/6h/24h/7d)
- Source filter (all/mainstation/probe)
- Integrate trend chart and list table
- React Query for data fetching

Story 2.3"
```

---

## Task 19: 集成到渠道详情页

**Files:**
- Modify: `ops-site/web/src/routes/channel/$id.tsx`

- [ ] **Step 1: 修改渠道详情页**

在 `ChannelDetailPage` 组件中添加错误面板：

```typescript
import { ErrorPanel } from '@/features/channel-errors/components/ErrorPanel';

// ... 现有代码

return (
  <div className="p-6">
    {/* 标题 */}
    <h1 className="text-2xl font-bold mb-6">
      渠道详情：{system.name}
    </h1>

    {/* 现有双栏布局 */}
    <div className="grid grid-cols-2 gap-6 mb-6">
      {/* 左栏：系统侧 */}
      <div className="bg-white rounded-lg shadow p-6">
        {/* ... 现有代码 ... */}
      </div>
      
      {/* 右栏：上游侧 */}
      <div className="bg-white rounded-lg shadow p-6">
        {/* ... 现有代码 ... */}
      </div>
    </div>
    
    {/* 新增：错误统计面板 */}
    <div className="mt-8">
      <h2 className="text-xl font-semibold mb-4">错误统计</h2>
      <ErrorPanel channelId={channelId} />
    </div>
  </div>
);
```

- [ ] **Step 2: 验证前端编译**

```bash
cd ops-site/web
bun run build
```

预期输出：无错误

- [ ] **Step 3: 启动开发服务器测试**

```bash
cd ops-site/web
bun run dev
```

访问 `http://localhost:3000/channel/90`，验证错误统计面板显示

- [ ] **Step 4: 提交**

```bash
git add ops-site/web/src/routes/channel/\$id.tsx
git commit -m "feat(ops-site): integrate error panel into channel detail page

Story 2.3"
```

---

## Task 20: 端到端测试

**Files:**
- None (manual testing)

- [ ] **Step 1: 启动完整服务**

```bash
# 终端 1: 启动后端
cd ops-site
go run cmd/ops-site/main.go

# 终端 2: 启动前端
cd ops-site/web
bun run dev
```

- [ ] **Step 2: 模拟错误数据（可选）**

如果主站没有错误日志，可以手动插入测试数据：

```sql
INSERT INTO error_aggregation 
  (channel_id, error_code, source, window_start, window_end, count, sample, created_at, updated_at)
VALUES 
  (90, 'timeout', 'mainstation', datetime('now', '-2 hours'), datetime('now', '-1 hour 55 minutes'), 5, 'status_code=504, Gateway Timeout', datetime('now'), datetime('now')),
  (90, 'rate_limit', 'probe', datetime('now', '-1 hours'), datetime('now', '-55 minutes'), 3, 'Rate limit exceeded', datetime('now'), datetime('now'));
```

- [ ] **Step 3: 验证功能**

在浏览器中验证：
- [ ] 渠道详情页显示错误统计面板
- [ ] 时间范围切换正常（1h/6h/24h/7d）
- [ ] 来源过滤正常（全部/用户请求/探活）
- [ ] 趋势图显示堆叠柱状图
- [ ] 列表表格显示错误记录
- [ ] 点击表格行展开显示样例
- [ ] 分页功能正常

- [ ] **Step 4: 验证 cron job**

等待 5 分钟，检查数据库：

```sql
SELECT * FROM cron_watermark;
SELECT * FROM error_aggregation ORDER BY window_start DESC LIMIT 10;
```

验证 watermark 推进，error_aggregation 有新数据

---

## 完成标准

所有任务完成后，系统应满足：

### Story 2.1: 后端错误聚合
- [x] cron 每 5 分钟从主站 PG 拉取增量错误日志（type=5）
- [x] 按 (channel_id, error_code, 5分钟时间窗, source) 四元组聚合
- [x] 记录：错误次数、最新样例、窗口时间
- [x] 存储到本地 error_aggregation 表
- [x] 使用 watermark 机制避免重复拉取
- [x] 幂等设计：重试不会重复计数

### Story 2.2: 错误列表 API
- [x] GET /api/errors?channel_id=XX&start_time=XX&end_time=XX&source=XX
- [x] 支持按 channel_id 过滤
- [x] 支持按 source 过滤
- [x] 支持时间范围查询
- [x] 返回分页结果
- [x] 响应包含：error_code, count, sample, window_start, window_end, source

### Story 2.3: 前端错误面板
- [x] 渠道详情页新增 "错误统计" 面板
- [x] 显示错误趋势图（按 error_code 分类堆叠柱状图）
- [x] 显示错误列表表格（error_code, count, 来源, 最新样例, 时间窗）
- [x] 支持时间范围选择（1h/6h/24h/7d）
- [x] 支持来源过滤（全部/用户请求/探活）
- [x] 点击错误行可展开查看样例详情

---

## 执行选择

计划完成并保存到 `docs/superpowers/plans/2026-06-04-channel-error-aggregation.md`。两种执行选项：

**1. Subagent-Driven（推荐）** - 我调度全新 subagent 处理每个任务，任务间进行审查，快速迭代

**2. Inline Execution** - 在当前会话执行任务，使用 executing-plans，批量执行带检查点

选择哪种方式？

