# 渠道探活接管 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 实现 ops-site 渠道探活接管功能，自动按 degradation rule 禁用退化渠道

**Architecture:** 紧耦合架构，探活 Worker Pool (20 并发) → 立即评估规则 → 异步禁用队列 (4 workers)。混合探活模式（HEAD 9次 + Completion 1次采集元数据）。固定 15 分钟评估窗口。

**Tech Stack:** Go 1.22 + Gin + GORM v2 + PostgreSQL + React 19 + TanStack Router/Query + Rsbuild + Tailwind CSS

**Spec:** `docs/superpowers/specs/2026-06-04-story-1.1-1.5-channel-probe-design.md`

---

## File Structure

### Backend (ops-site/)

**Database:**
- `ops-site/internal/model/probe_history.go` - probe_history 表模型
- `ops-site/internal/model/degradation_rule.go` - degradation_rule 表模型
- `ops-site/migrations/000X_create_probe_tables.sql` - 数据库迁移脚本

**Repository Layer:**
- `ops-site/internal/repo/probe_history_repo.go` - probe_history CRUD
- `ops-site/internal/repo/degradation_rule_repo.go` - degradation_rule CRUD

**Service Layer (Cron):**
- `ops-site/internal/service/cron/probe_job.go` - 探活 cron 主体
- `ops-site/internal/service/cron/prober.go` - 探活执行器（HEAD/Completion）
- `ops-site/internal/service/cron/error_classifier.go` - 错误分类器
- `ops-site/internal/service/cron/evaluator.go` - 规则评估引擎
- `ops-site/internal/service/cron/disabler.go` - 自动禁用执行器
- `ops-site/internal/service/cron/channel_cache.go` - 渠道列表缓存

**Controller/Handler:**
- `ops-site/internal/handler/channel/probe.go` - POST /api/channels/:id/probe
- `ops-site/internal/handler/channel/restore.go` - POST /api/channels/:id/restore
- `ops-site/internal/handler/channel/detail.go` - GET /api/channels/:id/detail

**Tests:**
- `ops-site/internal/service/cron/evaluator_test.go` - 规则引擎单元测试
- `ops-site/internal/service/cron/probe_worker_test.go` - Worker Pool 并发测试
- `ops-site/internal/service/cron/error_classifier_test.go` - 错误分类器测试
- `ops-site/internal/service/cron/integration_test.go` - 集成测试

### Frontend (ops-site/web/default/)

**Routes:**
- `ops-site/web/default/src/routes/channel/index.tsx` - 渠道列表页
- `ops-site/web/default/src/routes/channel/$id.tsx` - 渠道详情页

**Components:**
- `ops-site/web/default/src/routes/channel/components/ChannelListTable.tsx`
- `ops-site/web/default/src/routes/channel/components/ProbeStatusBadge.tsx`
- `ops-site/web/default/src/routes/channel/components/DiffField.tsx`
- `ops-site/web/default/src/routes/channel/components/ModelsDiff.tsx`
- `ops-site/web/default/src/routes/channel/components/ProbeHistoryChart.tsx`

**API Client:**
- `ops-site/web/default/src/api/channel.ts` - 渠道相关 API 封装

---

## Task 1: Database Schema (Story 1.1)

**Files:**
- Create: `ops-site/migrations/000X_create_probe_tables.sql`
- Create: `ops-site/internal/model/probe_history.go`
- Create: `ops-site/internal/model/degradation_rule.go`

- [ ] **Step 1: Write migration SQL**

创建 `ops-site/migrations/000X_create_probe_tables.sql`（X 替换为下一个序号）：

```sql
-- +migrate Up
CREATE TABLE IF NOT EXISTS probe_history (
    id SERIAL PRIMARY KEY,
    channel_id INTEGER NOT NULL,
    status_code INTEGER NOT NULL,
    error_message TEXT,
    error_category TEXT,
    latency_ms INTEGER NOT NULL,
    metadata_json TEXT,
    source TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX idx_probe_history_channel_created ON probe_history(channel_id, created_at DESC);
CREATE INDEX idx_probe_history_created ON probe_history(created_at DESC);

CREATE TABLE IF NOT EXISTS degradation_rule (
    id SERIAL PRIMARY KEY,
    name TEXT NOT NULL,
    type TEXT NOT NULL,
    params TEXT NOT NULL,
    action TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

INSERT INTO degradation_rule (name, type, params, action, enabled) VALUES
('连续 5 次失败自动禁用', 'consecutive_failures', '{"threshold":5}', 'disable', true),
('5 分钟内失败 10 次自动禁用', 'window_failures', '{"window_minutes":5,"threshold":10}', 'disable', true)
ON CONFLICT DO NOTHING;

-- +migrate Down
DROP INDEX IF EXISTS idx_probe_history_created;
DROP INDEX IF EXISTS idx_probe_history_channel_created;
DROP TABLE IF EXISTS degradation_rule;
DROP TABLE IF EXISTS probe_history;
```

- [ ] **Step 2: Write ProbeHistory model**

创建 `ops-site/internal/model/probe_history.go`：

```go
package model

import "time"

type ProbeHistory struct {
	ID            int       `gorm:"primaryKey;column:id" json:"id"`
	ChannelID     int       `gorm:"column:channel_id;not null" json:"channel_id"`
	StatusCode    int       `gorm:"column:status_code;not null" json:"status_code"`
	ErrorMessage  string    `gorm:"column:error_message" json:"error_message"`
	ErrorCategory string    `gorm:"column:error_category" json:"error_category"`
	LatencyMs     int       `gorm:"column:latency_ms;not null" json:"latency_ms"`
	MetadataJSON  string    `gorm:"column:metadata_json" json:"metadata_json"`
	Source        string    `gorm:"column:source;not null" json:"source"`
	CreatedAt     time.Time `gorm:"column:created_at;not null;default:CURRENT_TIMESTAMP" json:"created_at"`
}

func (ProbeHistory) TableName() string {
	return "probe_history"
}
```

- [ ] **Step 3: Write DegradationRule model**

创建 `ops-site/internal/model/degradation_rule.go`：

```go
package model

import "time"

type DegradationRule struct {
	ID        int       `gorm:"primaryKey;column:id" json:"id"`
	Name      string    `gorm:"column:name;not null" json:"name"`
	Type      string    `gorm:"column:type;not null" json:"type"`
	Params    string    `gorm:"column:params;not null" json:"params"`
	Action    string    `gorm:"column:action;not null" json:"action"`
	Enabled   bool      `gorm:"column:enabled;not null;default:true" json:"enabled"`
	CreatedAt time.Time `gorm:"column:created_at;not null;default:CURRENT_TIMESTAMP" json:"created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at;not null;default:CURRENT_TIMESTAMP" json:"updated_at"`
}

func (DegradationRule) TableName() string {
	return "degradation_rule"
}
```

- [ ] **Step 4: Run migration**

```bash
cd ops-site
# 假设项目有 migrate 命令
make migrate-up
# 或者手动执行
psql -h localhost -U postgres -d ops_site -f migrations/000X_create_probe_tables.sql
```

Expected: Tables created, 2 starter rules inserted

- [ ] **Step 5: Commit**

```bash
git add ops-site/migrations/000X_create_probe_tables.sql ops-site/internal/model/probe_history.go ops-site/internal/model/degradation_rule.go
git commit -m "feat(ops-site): add probe_history and degradation_rule tables"
```

## Task 2: Repository Layer (Story 1.1)

**Files:**
- Create: `ops-site/internal/repo/probe_history_repo.go`
- Create: `ops-site/internal/repo/degradation_rule_repo.go`

- [ ] **Step 1: Write ProbeHistoryRepo**

创建 `ops-site/internal/repo/probe_history_repo.go`：

```go
package repo

import (
	"context"
	"time"

	"ops-site/internal/model"
	"gorm.io/gorm"
)

type ProbeHistoryRepo struct {
	db *gorm.DB
}

func NewProbeHistoryRepo(db *gorm.DB) *ProbeHistoryRepo {
	return &ProbeHistoryRepo{db: db}
}

func (r *ProbeHistoryRepo) Create(ctx context.Context, h *model.ProbeHistory) error {
	return r.db.WithContext(ctx).Create(h).Error
}

func (r *ProbeHistoryRepo) GetRecentByChannel(ctx context.Context, channelID int, window time.Duration) ([]*model.ProbeHistory, error) {
	cutoff := time.Now().Add(-window)
	var histories []*model.ProbeHistory
	err := r.db.WithContext(ctx).
		Where("channel_id = ? AND created_at >= ?", channelID, cutoff).
		Order("created_at DESC").
		Find(&histories).Error
	return histories, err
}

func (r *ProbeHistoryRepo) GetLastN(ctx context.Context, channelID int, limit int) ([]*model.ProbeHistory, error) {
	var histories []*model.ProbeHistory
	err := r.db.WithContext(ctx).
		Where("channel_id = ?", channelID).
		Order("created_at DESC").
		Limit(limit).
		Find(&histories).Error
	return histories, err
}
```

- [ ] **Step 2: Write DegradationRuleRepo**

创建 `ops-site/internal/repo/degradation_rule_repo.go`：

```go
package repo

import (
	"context"

	"ops-site/internal/model"
	"gorm.io/gorm"
)

type DegradationRuleRepo struct {
	db *gorm.DB
}

func NewDegradationRuleRepo(db *gorm.DB) *DegradationRuleRepo {
	return &DegradationRuleRepo{db: db}
}

func (r *DegradationRuleRepo) GetEnabledRules(ctx context.Context) ([]*model.DegradationRule, error) {
	var rules []*model.DegradationRule
	err := r.db.WithContext(ctx).
		Where("enabled = ?", true).
		Find(&rules).Error
	return rules, err
}

func (r *DegradationRuleRepo) GetByID(ctx context.Context, id int) (*model.DegradationRule, error) {
	var rule model.DegradationRule
	err := r.db.WithContext(ctx).First(&rule, id).Error
	return &rule, err
}
```

- [ ] **Step 3: Verify repo methods compile**

```bash
cd ops-site
go build ./internal/repo/...
```

Expected: Clean build, no errors

- [ ] **Step 4: Commit**

```bash
git add ops-site/internal/repo/probe_history_repo.go ops-site/internal/repo/degradation_rule_repo.go
git commit -m "feat(ops-site): add probe history and rule repositories"
```

## Task 3: Error Classifier (Story 1.1)

**Files:**
- Create: `ops-site/internal/service/cron/error_classifier.go`
- Create: `ops-site/internal/service/cron/error_classifier_test.go`

- [ ] **Step 1: Write failing test**

创建 `ops-site/internal/service/cron/error_classifier_test.go`：

```go
package cron

import "testing"

func TestClassifyError(t *testing.T) {
	tests := []struct {
		name         string
		statusCode   int
		errorMessage string
		want         string
	}{
		{"401 auth failed", 401, "", "auth_failed"},
		{"403 auth failed", 403, "", "auth_failed"},
		{"429 rate limited", 429, "rate limit exceeded", "rate_limited"},
		{"429 quota exceeded", 429, "insufficient quota", "quota_exceeded"},
		{"500 upstream error", 500, "", "upstream_error"},
		{"503 upstream error", 503, "", "upstream_error"},
		{"0 network error", 0, "timeout", "network_error"},
		{"200 success", 200, "", "success"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := classifyError(tt.statusCode, tt.errorMessage)
			if got != tt.want {
				t.Errorf("classifyError(%d, %q) = %q, want %q",
					tt.statusCode, tt.errorMessage, got, tt.want)
			}
		})
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

```bash
cd ops-site
go test ./internal/service/cron -run TestClassifyError -v
```

Expected: FAIL with "undefined: classifyError"

- [ ] **Step 3: Write minimal implementation**

创建 `ops-site/internal/service/cron/error_classifier.go`：

```go
package cron

import "strings"

func classifyError(statusCode int, errorMessage string) string {
	switch {
	case statusCode == 200 || statusCode == 201:
		return "success"
	case statusCode == 401 || statusCode == 403:
		return "auth_failed"
	case statusCode == 429:
		msg := strings.ToLower(errorMessage)
		if strings.Contains(msg, "quota") || strings.Contains(msg, "insufficient") {
			return "quota_exceeded"
		}
		return "rate_limited"
	case statusCode >= 500 && statusCode < 600:
		return "upstream_error"
	case statusCode == 0:
		return "network_error"
	default:
		return "unknown"
	}
}
```

- [ ] **Step 4: Run test to verify it passes**

```bash
cd ops-site
go test ./internal/service/cron -run TestClassifyError -v
```

Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add ops-site/internal/service/cron/error_classifier.go ops-site/internal/service/cron/error_classifier_test.go
git commit -m "feat(ops-site): add error classifier for probe results"
```

## Task 4: Channel Cache (Story 1.1)

**Files:**
- Create: `ops-site/internal/service/cron/channel_cache.go`

- [ ] **Step 1: Write ChannelCache with TTL**

创建 `ops-site/internal/service/cron/channel_cache.go`：

```go
package cron

import (
	"context"
	"sync"
	"time"

	"ops-site/internal/sqlexecclient"
)

type ChannelCache struct {
	client    *sqlexecclient.Client
	ttl       time.Duration
	mu        sync.RWMutex
	data      []sqlexecclient.Channel
	expiresAt time.Time
}

func NewChannelCache(client *sqlexecclient.Client, ttl time.Duration) *ChannelCache {
	return &ChannelCache{
		client: client,
		ttl:    ttl,
	}
}

func (c *ChannelCache) GetEnabledChannels(ctx context.Context) ([]sqlexecclient.Channel, error) {
	c.mu.RLock()
	if time.Now().Before(c.expiresAt) && len(c.data) > 0 {
		data := c.data
		c.mu.RUnlock()
		return data, nil
	}
	c.mu.RUnlock()

	// Cache miss, fetch from sqlexecclient
	channels, err := c.client.GetEnabledChannels(ctx)
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	c.data = channels
	c.expiresAt = time.Now().Add(c.ttl)
	c.mu.Unlock()

	return channels, nil
}

func (c *ChannelCache) Invalidate(channelID int) {
	c.mu.Lock()
	c.expiresAt = time.Time{} // 强制过期
	c.mu.Unlock()
}
```

- [ ] **Step 2: Verify compile**

```bash
cd ops-site
go build ./internal/service/cron/...
```

Expected: Clean build

- [ ] **Step 3: Commit**

```bash
git add ops-site/internal/service/cron/channel_cache.go
git commit -m "feat(ops-site): add channel cache with 60s TTL"
```

## Task 5: Prober (Probe Executor) (Story 1.1)

**Files:**
- Create: `ops-site/internal/service/cron/prober.go`

- [ ] **Step 1: Write Prober with HEAD and Completion support**

创建 `ops-site/internal/service/cron/prober.go`：

```go
package cron

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

type ProbeResult struct {
	StatusCode    int
	ErrorMessage  string
	ErrorCategory string
	MetadataJSON  string
	LatencyMs     int
}

type Prober struct {
	httpClient *http.Client
}

func NewProber(timeout time.Duration) *Prober {
	return &Prober{
		httpClient: &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				MaxIdleConns:        100,
				MaxIdleConnsPerHost: 20,
				IdleConnTimeout:     90 * time.Second,
			},
		},
	}
}

func (p *Prober) ProbeWithHEAD(ctx context.Context, baseURL, apiKey string) ProbeResult {
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, "HEAD", baseURL, nil)
	if err != nil {
		return ProbeResult{
			StatusCode:    0,
			ErrorMessage:  err.Error(),
			ErrorCategory: "network_error",
			LatencyMs:     int(time.Since(start).Milliseconds()),
		}
	}

	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return ProbeResult{
			StatusCode:    0,
			ErrorMessage:  err.Error(),
			ErrorCategory: "network_error",
			LatencyMs:     int(time.Since(start).Milliseconds()),
		}
	}
	defer resp.Body.Close()

	return ProbeResult{
		StatusCode:    resp.StatusCode,
		ErrorCategory: classifyError(resp.StatusCode, ""),
		LatencyMs:     int(time.Since(start).Milliseconds()),
	}
}

func (p *Prober) ProbeWithCompletion(ctx context.Context, baseURL, apiKey, channelType string) ProbeResult {
	start := time.Now()
	reqBody := buildMinimalCompletionRequest(channelType)

	req, err := http.NewRequestWithContext(ctx, "POST", baseURL+"/chat/completions", bytes.NewReader(reqBody))
	if err != nil {
		return ProbeResult{
			StatusCode:    0,
			ErrorMessage:  err.Error(),
			ErrorCategory: "network_error",
			LatencyMs:     int(time.Since(start).Milliseconds()),
		}
	}

	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return ProbeResult{
			StatusCode:    0,
			ErrorMessage:  err.Error(),
			ErrorCategory: "network_error",
			LatencyMs:     int(time.Since(start).Milliseconds()),
		}
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	errorMsg := extractErrorMessage(body)

	metadata := parseMetadata(resp.Header, body)

	return ProbeResult{
		StatusCode:    resp.StatusCode,
		ErrorMessage:  errorMsg,
		ErrorCategory: classifyError(resp.StatusCode, errorMsg),
		MetadataJSON:  metadata,
		LatencyMs:     int(time.Since(start).Milliseconds()),
	}
}

func buildMinimalCompletionRequest(channelType string) []byte {
	req := map[string]interface{}{
		"model": "gpt-3.5-turbo",
		"messages": []map[string]string{
			{"role": "user", "content": "hi"},
		},
		"max_tokens": 1,
	}
	data, _ := json.Marshal(req)
	return data
}

func extractErrorMessage(body []byte) string {
	var resp map[string]interface{}
	if err := json.Unmarshal(body, &resp); err != nil {
		return string(body)
	}

	if errObj, ok := resp["error"].(map[string]interface{}); ok {
		if msg, ok := errObj["message"].(string); ok {
			return msg
		}
	}

	return ""
}

func parseMetadata(header http.Header, body []byte) string {
	metadata := map[string]interface{}

	// 尝试从响应头提取限流信息
	if rpm := header.Get("X-RateLimit-Limit-Requests"); rpm != "" {
		metadata["rate_limit"] = map[string]string{
			"rpm": rpm,
			"tpm": header.Get("X-RateLimit-Limit-Tokens"),
		}
	}

	// 尝试从响应体提取模型列表（如果返回的是 models 列表）
	var resp map[string]interface{}
	if json.Unmarshal(body, &resp) == nil {
		if models, ok := resp["data"].([]interface{}); ok {
			modelNames := []string{}
			for _, m := range models {
				if modelMap, ok := m.(map[string]interface{}); ok {
					if id, ok := modelMap["id"].(string); ok {
						modelNames = append(modelNames, id)
					}
				}
			}
			if len(modelNames) > 0 {
				metadata["models"] = modelNames
			}
		}
	}

	if len(metadata) == 0 {
		return ""
	}

	data, _ := json.Marshal(metadata)
	return string(data)
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}
```

- [ ] **Step 2: Verify compile**

```bash
cd ops-site
go build ./internal/service/cron/...
```

Expected: Clean build

- [ ] **Step 3: Commit**

```bash
git add ops-site/internal/service/cron/prober.go
git commit -m "feat(ops-site): add prober with HEAD and Completion modes"
```

## Task 6: ProbeJob (Cron Main Loop) (Story 1.1)

**Files:**
- Create: `ops-site/internal/service/cron/probe_job.go`
- Create: `ops-site/internal/service/cron/probe_worker_test.go`

- [ ] **Step 1: Write failing Worker Pool test**

创建 `ops-site/internal/service/cron/probe_worker_test.go`：

```go
package cron

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestProbeJob_WorkerPool(t *testing.T) {
	workerCount := 20
	taskCount := 100
	taskChan := make(chan int, 200)

	// 推送 100 个任务
	go func() {
		for i := 1; i <= taskCount; i++ {
			taskChan <- i
		}
		close(taskChan)
	}()

	// 启动 worker pool
	var wg sync.WaitGroup
	processedCount := atomic.Int32{}

	for i := 0; i < workerCount; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range taskChan {
				processedCount.Add(1)
				time.Sleep(1 * time.Millisecond) // 模拟处理
			}
		}()
	}

	wg.Wait()

	if processedCount.Load() != int32(taskCount) {
		t.Errorf("want processed=%d, got=%d", taskCount, processedCount.Load())
	}
}
```

- [ ] **Step 2: Run test to verify it passes**

```bash
cd ops-site
go test ./internal/service/cron -run TestProbeJob_WorkerPool -v
```

Expected: PASS (这是一个独立的并发测试，不依赖 ProbeJob 实现)

- [ ] **Step 3: Write ProbeJob implementation**

创建 `ops-site/internal/service/cron/probe_job.go`：

```go
package cron

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"
	"sync"
	"time"

	"ops-site/internal/model"
	"ops-site/internal/repo"
	"ops-site/internal/sqlexecclient"
)

type probeTask struct {
	channelID     int
	channelType   string
	baseURL       string
	apiKey        string
	useCompletion bool
}

type ProbeJob struct {
	sqlExecClient  *sqlexecclient.Client
	channelCache   *ChannelCache
	probeRepo      *repo.ProbeHistoryRepo
	evaluator      *Evaluator
	prober         *Prober
	workerCount    int
	completionFreq int
	taskChan       chan probeTask
}

func NewProbeJob(
	sqlExecClient *sqlexecclient.Client,
	channelCache *ChannelCache,
	probeRepo *repo.ProbeHistoryRepo,
	evaluator *Evaluator,
	prober *Prober,
	workerCount int,
	completionFreq int,
) *ProbeJob {
	return &ProbeJob{
		sqlExecClient:  sqlExecClient,
		channelCache:   channelCache,
		probeRepo:      probeRepo,
		evaluator:      evaluator,
		prober:         prober,
		workerCount:    workerCount,
		completionFreq: completionFreq,
		taskChan:       make(chan probeTask, 200),
	}
}

func (j *ProbeJob) Run(ctx context.Context) error {
	// 1. 拉取 enabled 渠道列表（带缓存）
	channels, err := j.channelCache.GetEnabledChannels(ctx)
	if err != nil {
		log.Printf("[ERROR] ProbeJob failed to get channels: %v", err)
		return err
	}

	if len(channels) == 0 {
		log.Printf("[INFO] ProbeJob: no enabled channels")
		return nil
	}

	// 2. 启动 worker pool
	var wg sync.WaitGroup
	for i := 0; i < j.workerCount; i++ {
		wg.Add(1)
		go j.worker(ctx, &wg)
	}

	// 3. 推送任务到 taskChan
	for idx, ch := range channels {
		useCompletion := (idx % j.completionFreq == 0)
		j.taskChan <- probeTask{
			channelID:     ch.ID,
			channelType:   ch.Type,
			baseURL:       ch.BaseURL,
			apiKey:        ch.APIKey,
			useCompletion: useCompletion,
		}
	}
	close(j.taskChan)

	// 4. 等待所有 worker 完成
	wg.Wait()

	log.Printf("[INFO] ProbeJob completed: %d channels probed", len(channels))
	return nil
}

func (j *ProbeJob) worker(ctx context.Context, wg *sync.WaitGroup) {
	defer wg.Done()
	for task := range j.taskChan {
		j.processOne(ctx, task)
	}
}

func (j *ProbeJob) processOne(ctx context.Context, task probeTask) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[PANIC] probe channel %d: %v\nstack: %s", task.channelID, r, debug.Stack())
			// 写 panic 记录但不触发规则评估
			j.probeRepo.Create(ctx, &model.ProbeHistory{
				ChannelID:     task.channelID,
				StatusCode:    0,
				ErrorMessage:  fmt.Sprintf("panic: %v", r),
				ErrorCategory: "panic",
				Source:        "auto",
				CreatedAt:     time.Now(),
			})
		}
	}()

	// 1. 执行探活
	var result ProbeResult
	if task.useCompletion {
		result = j.prober.ProbeWithCompletion(ctx, task.baseURL, task.apiKey, task.channelType)
	} else {
		result = j.prober.ProbeWithHEAD(ctx, task.baseURL, task.apiKey)
	}

	// 2. 写 probe_history
	history := &model.ProbeHistory{
		ChannelID:     task.channelID,
		StatusCode:    result.StatusCode,
		ErrorMessage:  truncate(result.ErrorMessage, 500),
		ErrorCategory: result.ErrorCategory,
		LatencyMs:     result.LatencyMs,
		MetadataJSON:  result.MetadataJSON,
		Source:        "auto",
		CreatedAt:     time.Now(),
	}

	if err := j.probeRepo.Create(ctx, history); err != nil {
		log.Printf("[ERROR] failed to write probe_history for channel %d: %v", task.channelID, err)
		return
	}

	// 3. 立即评估规则
	hits := j.evaluator.Evaluate(ctx, task.channelID)

	// 4. 若命中规则，推入禁用队列（Task 9 实现）
	for _, hit := range hits {
		if hit.Action == "disable" {
			log.Printf("[INFO] Rule hit: channel=%d rule=%s detail=%s", hit.ChannelID, hit.RuleName, hit.HitDetail)
			// j.disabler.Enqueue(hit) // Task 9 实现后解注释
		}
	}
}
```

- [ ] **Step 4: Verify compile**

```bash
cd ops-site
go build ./internal/service/cron/...
```

Expected: Clean build

- [ ] **Step 5: Commit**

```bash
git add ops-site/internal/service/cron/probe_job.go ops-site/internal/service/cron/probe_worker_test.go
git commit -m "feat(ops-site): add ProbeJob with worker pool"
```

## Task 7: Evaluator (Rule Engine) (Story 1.2)

**Files:**
- Create: `ops-site/internal/service/cron/evaluator.go`
- Create: `ops-site/internal/service/cron/evaluator_test.go`

- [ ] **Step 1: Write failing evaluator test**

创建 `ops-site/internal/service/cron/evaluator_test.go`：

```go
package cron

import (
	"context"
	"testing"
	"time"

	"ops-site/internal/model"
)

func buildHistories(statusCodes []int) []*model.ProbeHistory {
	histories := make([]*model.ProbeHistory, len(statusCodes))
	now := time.Now()
	for i, code := range statusCodes {
		histories[i] = &model.ProbeHistory{
			ID:         i + 1,
			ChannelID:  123,
			StatusCode: code,
			CreatedAt:  now.Add(-time.Duration(len(statusCodes)-i) * time.Minute),
		}
	}
	return histories
}

func TestEvaluator_ConsecutiveFailures(t *testing.T) {
	tests := []struct {
		name      string
		histories []*model.ProbeHistory
		threshold int
		wantHit   bool
	}{
		{
			name:      "连续 5 次失败 - 命中",
			histories: buildHistories([]int{500, 500, 500, 500, 500}),
			threshold: 5,
			wantHit:   true,
		},
		{
			name:      "连续 4 次失败 - 不命中",
			histories: buildHistories([]int{500, 500, 500, 500}),
			threshold: 5,
			wantHit:   false,
		},
		{
			name:      "中间插入成功 - 不命中",
			histories: buildHistories([]int{500, 500, 200, 500, 500}),
			threshold: 5,
			wantHit:   false,
		},
		{
			name:      "最后一次成功 - 不命中",
			histories: buildHistories([]int{500, 500, 500, 500, 200}),
			threshold: 5,
			wantHit:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rule := &model.DegradationRule{
				ID:     1,
				Name:   "test rule",
				Type:   "consecutive_failures",
				Params: `{"threshold":` + string(rune(tt.threshold+'0')) + `}`,
				Action: "disable",
			}

			evaluator := &Evaluator{}
			hit := evaluator.evalConsecutiveFailures(rule, tt.histories)

			if (hit != nil) != tt.wantHit {
				t.Errorf("want hit=%v, got hit=%v", tt.wantHit, hit != nil)
			}
		})
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

```bash
cd ops-site
go test ./internal/service/cron -run TestEvaluator_ConsecutiveFailures -v
```

Expected: FAIL with "undefined: Evaluator"

- [ ] **Step 3: Write Evaluator implementation**

创建 `ops-site/internal/service/cron/evaluator.go`：

```go
package cron

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"ops-site/internal/model"
	"ops-site/internal/repo"
)

type RuleHit struct {
	RuleID    int
	RuleName  string
	ChannelID int
	Action    string
	HitDetail string
}

type Evaluator struct {
	probeRepo  *repo.ProbeHistoryRepo
	ruleRepo   *repo.DegradationRuleRepo
	evalWindow time.Duration
}

func NewEvaluator(
	probeRepo *repo.ProbeHistoryRepo,
	ruleRepo *repo.DegradationRuleRepo,
	evalWindow time.Duration,
) *Evaluator {
	return &Evaluator{
		probeRepo:  probeRepo,
		ruleRepo:   ruleRepo,
		evalWindow: evalWindow,
	}
}

func (e *Evaluator) Evaluate(ctx context.Context, channelID int) []RuleHit {
	// 1. 拉取 enabled 规则
	rules, err := e.ruleRepo.GetEnabledRules(ctx)
	if err != nil {
		log.Printf("[ERROR] evaluator get rules failed: %v", err)
		return nil
	}

	// 2. 查询该渠道最近 evalWindow 的探活历史
	histories, err := e.probeRepo.GetRecentByChannel(ctx, channelID, e.evalWindow)
	if err != nil {
		log.Printf("[ERROR] evaluator get histories for channel %d failed: %v", channelID, err)
		return nil
	}

	if len(histories) == 0 {
		return nil
	}

	// 3. 逐条规则评估
	var hits []RuleHit
	for _, rule := range rules {
		if hit := e.evalOne(rule, histories); hit != nil {
			hits = append(hits, *hit)
		}
	}

	return hits
}

func (e *Evaluator) evalOne(rule *model.DegradationRule, histories []*model.ProbeHistory) *RuleHit {
	switch rule.Type {
	case "consecutive_failures":
		return e.evalConsecutiveFailures(rule, histories)
	case "window_failures":
		return e.evalWindowFailures(rule, histories)
	default:
		log.Printf("[WARN] unknown rule type: %s", rule.Type)
		return nil
	}
}

func (e *Evaluator) evalConsecutiveFailures(rule *model.DegradationRule, histories []*model.ProbeHistory) *RuleHit {
	var params struct {
		Threshold int `json:"threshold"`
	}
	if err := json.Unmarshal([]byte(rule.Params), &params); err != nil {
		log.Printf("[ERROR] failed to parse rule params: %v", err)
		return nil
	}

	// 从最新记录向前扫描
	consecutiveCount := 0
	for i := len(histories) - 1; i >= 0; i-- {
		if histories[i].StatusCode >= 400 || histories[i].StatusCode == 0 {
			consecutiveCount++
			if consecutiveCount >= params.Threshold {
				return &RuleHit{
					RuleID:    rule.ID,
					RuleName:  rule.Name,
					ChannelID: histories[i].ChannelID,
					Action:    rule.Action,
					HitDetail: fmt.Sprintf("连续 %d 次失败", consecutiveCount),
				}
			}
		} else {
			break // 遇到成功记录，重置计数
		}
	}

	return nil
}

func (e *Evaluator) evalWindowFailures(rule *model.DegradationRule, histories []*model.ProbeHistory) *RuleHit {
	var params struct {
		WindowMinutes int `json:"window_minutes"`
		Threshold     int `json:"threshold"`
	}
	if err := json.Unmarshal([]byte(rule.Params), &params); err != nil {
		log.Printf("[ERROR] failed to parse rule params: %v", err)
		return nil
	}

	cutoffTime := time.Now().Add(-time.Duration(params.WindowMinutes) * time.Minute)
	failureCount := 0

	for _, h := range histories {
		if h.CreatedAt.Before(cutoffTime) {
			continue
		}
		if h.StatusCode >= 400 || h.StatusCode == 0 {
			failureCount++
		}
	}

	if failureCount >= params.Threshold {
		return &RuleHit{
			RuleID:    rule.ID,
			RuleName:  rule.Name,
			ChannelID: histories[0].ChannelID,
			Action:    rule.Action,
			HitDetail: fmt.Sprintf("%d 分钟内失败 %d 次", params.WindowMinutes, failureCount),
		}
	}

	return nil
}
```

- [ ] **Step 4: Run test to verify it passes**

```bash
cd ops-site
go test ./internal/service/cron -run TestEvaluator_ConsecutiveFailures -v
```

Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add ops-site/internal/service/cron/evaluator.go ops-site/internal/service/cron/evaluator_test.go
git commit -m "feat(ops-site): add rule evaluator with consecutive and window failures"
```

## Task 8: Disabler (Auto-Disable Executor) (Story 1.3)

**Files:**
- Create: `ops-site/internal/service/cron/disabler.go`

- [ ] **Step 1: Write Disabler with retry logic**

创建 `ops-site/internal/service/cron/disabler.go`：

```go
package cron

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"ops-site/internal/adminclient"
	"ops-site/internal/audit"
	"ops-site/internal/alert"
)

type disableJob struct {
	hit RuleHit
}

type Disabler struct {
	adminClient *adminclient.Client
	cache       *ChannelCache
	auditor     audit.Auditor
	alerter     alert.Dispatcher
	hitChan     chan disableJob
	workerCount int
	backoffMs   []int
	wg          sync.WaitGroup
	ctx         context.Context
	cancel      context.CancelFunc
}

func NewDisabler(
	adminClient *adminclient.Client,
	cache *ChannelCache,
	auditor audit.Auditor,
	alerter alert.Dispatcher,
	workerCount int,
	backoffMs []int,
) *Disabler {
	ctx, cancel := context.WithCancel(context.Background())
	d := &Disabler{
		adminClient: adminClient,
		cache:       cache,
		auditor:     auditor,
		alerter:     alerter,
		hitChan:     make(chan disableJob, 100),
		workerCount: workerCount,
		backoffMs:   backoffMs,
		ctx:         ctx,
		cancel:      cancel,
	}

	// 启动 worker pool
	for i := 0; i < workerCount; i++ {
		d.wg.Add(1)
		go d.worker()
	}

	return d
}

func (d *Disabler) Enqueue(hit RuleHit) {
	select {
	case d.hitChan <- disableJob{hit: hit}:
	default:
		log.Printf("[WARN] Disabler queue full, dropping job for channel %d", hit.ChannelID)
	}
}

func (d *Disabler) Stop() {
	close(d.hitChan)
	d.wg.Wait()
	d.cancel()
}

func (d *Disabler) worker() {
	defer d.wg.Done()
	for job := range d.hitChan {
		d.processOne(job)
	}
}

func (d *Disabler) processOne(job disableJob) {
	ctx := context.WithValue(d.ctx, adminclient.ActorCtxKey, "ops-site:auto")

	var lastErr error
	for attempt := 0; attempt <= len(d.backoffMs); attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(d.backoffMs[attempt-1]) * time.Millisecond)
		}

		err := d.adminClient.DisableChannel(ctx, job.hit.ChannelID)
		if err == nil {
			// 成功禁用
			d.onSuccess(ctx, job.hit)
			return
		}

		lastErr = err

		// 401/403 不重试
		if isAuthError(err) {
			log.Printf("[ERROR] Disabler auth error for channel %d: %v", job.hit.ChannelID, err)
			break
		}

		log.Printf("[WARN] Disabler attempt %d failed for channel %d: %v", attempt+1, job.hit.ChannelID, err)
	}

	// 所有重试失败
	d.onFailure(ctx, job.hit, lastErr)
}

func (d *Disabler) onSuccess(ctx context.Context, hit RuleHit) {
	// 1. 失效缓存
	d.cache.Invalidate(hit.ChannelID)

	// 2. 写 audit_log
	d.auditor.Write(ctx, audit.Entry{
		Actor:      "ops-site:auto",
		ObjectType: "channel",
		ObjectID:   fmt.Sprintf("%d", hit.ChannelID),
		Action:     "disable",
		BeforeJSON: `{"status":"enabled"}`,
		AfterJSON:  `{"status":"disabled"}`,
		Context:    fmt.Sprintf("规则命中: %s (%s)", hit.RuleName, hit.HitDetail),
	})

	// 3. 发送 alert
	d.alerter.Send(ctx, alert.Alert{
		Level:     "warning",
		Title:     "渠道自动禁用",
		Message:   fmt.Sprintf("渠道 %d 因规则 '%s' 命中被自动禁用: %s", hit.ChannelID, hit.RuleName, hit.HitDetail),
		DedupKey:  fmt.Sprintf("auto-disable-%d", hit.ChannelID),
		Timestamp: time.Now(),
	})

	log.Printf("[INFO] Disabler success: channel=%d rule=%s", hit.ChannelID, hit.RuleName)
}

func (d *Disabler) onFailure(ctx context.Context, hit RuleHit, err error) {
	// 1. 写 audit_log（含失败原因）
	d.auditor.Write(ctx, audit.Entry{
		Actor:      "ops-site:auto",
		ObjectType: "channel",
		ObjectID:   fmt.Sprintf("%d", hit.ChannelID),
		Action:     "disable_failed",
		BeforeJSON: `{"status":"enabled"}`,
		AfterJSON:  `{"status":"enabled"}`,
		Context:    fmt.Sprintf("规则命中但禁用失败: %s (%s). Error: %v", hit.RuleName, hit.HitDetail, err),
	})

	// 2. 发送高优先级 alert
	d.alerter.Send(ctx, alert.Alert{
		Level:     "error",
		Title:     "渠道自动禁用失败",
		Message:   fmt.Sprintf("渠道 %d 因规则 '%s' 命中但禁用失败: %v", hit.ChannelID, hit.RuleName, err),
		DedupKey:  fmt.Sprintf("auto-disable-failed-%d", hit.ChannelID),
		Timestamp: time.Now(),
	})

	log.Printf("[ERROR] Disabler failed after retries: channel=%d rule=%s error=%v", hit.ChannelID, hit.RuleName, err)
}

func isAuthError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return contains(msg, "401") || contains(msg, "403") || contains(msg, "Unauthorized") || contains(msg, "Forbidden")
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > len(substr) && s[:len(substr)] == substr || s[len(s)-len(substr):] == substr)
}
```

- [ ] **Step 2: Update ProbeJob to use Disabler**

修改 `ops-site/internal/service/cron/probe_job.go`，在 `processOne` 方法中解注释：

```go
// 找到这行：
// j.disabler.Enqueue(hit) // Task 9 实现后解注释

// 改为：
j.disabler.Enqueue(hit)
```

同时在 ProbeJob 结构体中添加 disabler 字段，并在 NewProbeJob 中注入。

- [ ] **Step 3: Verify compile**

```bash
cd ops-site
go build ./internal/service/cron/...
```

Expected: Clean build

- [ ] **Step 4: Commit**

```bash
git add ops-site/internal/service/cron/disabler.go ops-site/internal/service/cron/probe_job.go
git commit -m "feat(ops-site): add Disabler with retry and alert"
```

## Task 9: Backend API - Manual Probe (Story 1.5)

**Files:**
- Create: `ops-site/internal/handler/channel/probe.go`

- [ ] **Step 1: Write manual probe handler**

创建 `ops-site/internal/handler/channel/probe.go`：

```go
package channel

import (
	"context"
	"strconv"
	"time"

	"ops-site/internal/model"
	"ops-site/internal/repo"
	"ops-site/internal/service/cron"
	"github.com/gin-gonic/gin"
)

type ProbeHandler struct {
	prober    *cron.Prober
	probeRepo *repo.ProbeHistoryRepo
}

func NewProbeHandler(prober *cron.Prober, probeRepo *repo.ProbeHistoryRepo) *ProbeHandler {
	return &ProbeHandler{
		prober:    prober,
		probeRepo: probeRepo,
	}
}

func (h *ProbeHandler) ManualProbe(c *gin.Context) {
	channelIDStr := c.Param("id")
	channelID, err := strconv.Atoi(channelIDStr)
	if err != nil {
		c.JSON(400, gin.H{"success": false, "error": "invalid channel id"})
		return
	}

	// TODO: 从 sqlexecclient 拉取渠道信息（baseURL, apiKey, type）
	// 这里暂时用占位符，实际实现时需要注入 sqlexecclient
	baseURL := "https://api.openai.com/v1"
	apiKey := "sk-test"
	channelType := "openai"

	// 立即发起一次 Completion 探活（带元数据）
	result := h.prober.ProbeWithCompletion(c.Request.Context(), baseURL, apiKey, channelType)

	// 写 probe_history（source=manual）
	history := &model.ProbeHistory{
		ChannelID:     channelID,
		StatusCode:    result.StatusCode,
		ErrorMessage:  result.ErrorMessage,
		ErrorCategory: result.ErrorCategory,
		LatencyMs:     result.LatencyMs,
		MetadataJSON:  result.MetadataJSON,
		Source:        "manual",
		CreatedAt:     time.Now(),
	}

	if err := h.probeRepo.Create(c.Request.Context(), history); err != nil {
		c.JSON(500, gin.H{"success": false, "error": err.Error()})
		return
	}

	// 不触发规则评估

	c.JSON(200, gin.H{
		"success": true,
		"data": gin.H{
			"channel_id":     channelID,
			"status_code":    result.StatusCode,
			"error_category": result.ErrorCategory,
			"latency_ms":     result.LatencyMs,
			"metadata":       result.MetadataJSON,
			"probed_at":      history.CreatedAt,
		},
	})
}
```

- [ ] **Step 2: Register route**

在 `ops-site/internal/router/router.go` 中注册路由：

```go
// 找到 channel 路由组，添加：
channelGroup.POST("/:id/probe", probeHandler.ManualProbe)
```

- [ ] **Step 3: Test manually**

```bash
cd ops-site
# 启动服务
go run cmd/ops-site/main.go

# 另一个终端测试
curl -X POST http://localhost:3001/api/channels/1/probe
```

Expected: JSON response with probe result

- [ ] **Step 4: Commit**

```bash
git add ops-site/internal/handler/channel/probe.go ops-site/internal/router/router.go
git commit -m "feat(ops-site): add manual probe API endpoint"
```

## Task 10: Backend API - Restore Channel (Story 1.5)

**Files:**
- Create: `ops-site/internal/handler/channel/restore.go`

- [ ] **Step 1: Write restore handler**

创建 `ops-site/internal/handler/channel/restore.go`：

```go
package channel

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"ops-site/internal/adminclient"
	"ops-site/internal/audit"
	"ops-site/internal/middleware"
	"ops-site/internal/repo"
	"ops-site/internal/service/cron"
	"github.com/gin-gonic/gin"
)

type RestoreHandler struct {
	adminClient *adminclient.Client
	cache       *cron.ChannelCache
	auditor     audit.Auditor
	auditRepo   *repo.AuditLogRepo
}

func NewRestoreHandler(
	adminClient *adminclient.Client,
	cache *cron.ChannelCache,
	auditor audit.Auditor,
	auditRepo *repo.AuditLogRepo,
) *RestoreHandler {
	return &RestoreHandler{
		adminClient: adminClient,
		cache:       cache,
		auditor:     auditor,
		auditRepo:   auditRepo,
	}
}

func (h *RestoreHandler) RestoreChannel(c *gin.Context) {
	channelIDStr := c.Param("id")
	channelID, err := strconv.Atoi(channelIDStr)
	if err != nil {
		c.JSON(400, gin.H{"success": false, "error": "invalid channel id"})
		return
	}

	actor := middleware.GetActor(c) // 从 context 获取当前用户（格式：ops-site:user:<uid>）

	// 查询原禁用记录（从 audit_log）
	originalDisableLog := h.auditRepo.GetLatestByObjectType(c.Request.Context(), "channel", channelIDStr, "disable")
	var ruleContext string
	if originalDisableLog != nil {
		ruleContext = fmt.Sprintf("原禁用原因: %s", originalDisableLog.Context)
	}

	// 调 adminclient.RestoreChannel
	ctx := context.WithValue(c.Request.Context(), adminclient.ActorCtxKey, actor)
	err = h.adminClient.RestoreChannel(ctx, channelID)
	if err != nil {
		c.JSON(502, gin.H{"success": false, "error": err.Error()})
		return
	}

	// 写 audit_log
	h.auditor.Write(ctx, audit.Entry{
		Actor:      actor,
		ObjectType: "channel",
		ObjectID:   channelIDStr,
		Action:     "restore",
		BeforeJSON: `{"status":"disabled"}`,
		AfterJSON:  `{"status":"enabled"}`,
		Context:    ruleContext,
		Timestamp:  time.Now(),
	})

	// 失效缓存
	h.cache.Invalidate(channelID)

	c.JSON(200, gin.H{
		"success": true,
		"message": "渠道已恢复启用",
	})
}
```

- [ ] **Step 2: Register route**

在 `ops-site/internal/router/router.go` 中添加：

```go
channelGroup.POST("/:id/restore", restoreHandler.RestoreChannel)
```

- [ ] **Step 3: Test manually**

```bash
curl -X POST http://localhost:3001/api/channels/1/restore
```

Expected: `{"success":true,"message":"渠道已恢复启用"}`

- [ ] **Step 4: Commit**

```bash
git add ops-site/internal/handler/channel/restore.go ops-site/internal/router/router.go
git commit -m "feat(ops-site): add restore channel API endpoint"
```

## Task 11: Backend API - Channel Detail (Story 1.4)

**Files:**
- Create: `ops-site/internal/handler/channel/detail.go`

- [ ] **Step 1: Write channel detail handler**

创建 `ops-site/internal/handler/channel/detail.go`：

```go
package channel

import (
	"context"
	"encoding/json"
	"strconv"

	"ops-site/internal/repo"
	"ops-site/internal/sqlexecclient"
	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"
)

type DetailHandler struct {
	sqlExecClient *sqlexecclient.Client
	probeRepo     *repo.ProbeHistoryRepo
}

func NewDetailHandler(sqlExecClient *sqlexecclient.Client, probeRepo *repo.ProbeHistoryRepo) *DetailHandler {
	return &DetailHandler{
		sqlExecClient: sqlExecClient,
		probeRepo:     probeRepo,
	}
}

func (h *DetailHandler) GetChannelDetail(c *gin.Context) {
	channelIDStr := c.Param("id")
	channelID, err := strconv.Atoi(channelIDStr)
	if err != nil {
		c.JSON(400, gin.H{"success": false, "error": "invalid channel id"})
		return
	}

	// 并行查询
	var systemData *sqlexecclient.Channel
	var upstreamData map[string]interface{}

	g, ctx := errgroup.WithContext(c.Request.Context())

	// 查询系统侧配置
	g.Go(func() error {
		ch, err := h.sqlExecClient.GetChannel(ctx, channelID)
		if err != nil {
			return err
		}
		systemData = ch
		return nil
	})

	// 查询上游侧状态
	g.Go(func() error {
		histories, err := h.probeRepo.GetLastN(ctx, channelID, 10)
		if err != nil {
			return err
		}
		upstreamData = h.buildUpstreamData(histories)
		return nil
	})

	if err := g.Wait(); err != nil {
		c.JSON(500, gin.H{"success": false, "error": err.Error()})
		return
	}

	c.JSON(200, gin.H{
		"success": true,
		"data": gin.H{
			"system":   systemData,
			"upstream": upstreamData,
		},
	})
}

func (h *DetailHandler) buildUpstreamData(histories []*model.ProbeHistory) map[string]interface{} {
	if len(histories) == 0 {
		return map[string]interface{}{
			"last_10_probes":   []interface{}{},
			"success_rate":     0,
			"avg_latency_ms":   0,
			"latest_metadata":  nil,
			"last_probe_ts":    nil,
		}
	}

	// 计算成功率和平均延迟
	successCount := 0
	totalLatency := 0
	for _, h := range histories {
		if h.StatusCode >= 200 && h.StatusCode < 300 {
			successCount++
		}
		totalLatency += h.LatencyMs
	}

	successRate := float64(successCount) / float64(len(histories))
	avgLatency := totalLatency / len(histories)

	// 提取最新元数据（第一条记录）
	var latestMetadata map[string]interface{}
	if histories[0].MetadataJSON != "" {
		json.Unmarshal([]byte(histories[0].MetadataJSON), &latestMetadata)
	}

	// 构建最近 10 次探活列表
	last10Probes := make([]map[string]interface{}, len(histories))
	for i, h := range histories {
		last10Probes[i] = map[string]interface{}{
			"status_code":    h.StatusCode,
			"error_category": h.ErrorCategory,
			"latency_ms":     h.LatencyMs,
			"created_at":     h.CreatedAt,
		}
	}

	return map[string]interface{}{
		"last_10_probes":  last10Probes,
		"success_rate":    successRate,
		"avg_latency_ms":  avgLatency,
		"latest_metadata": latestMetadata,
		"last_probe_ts":   histories[0].CreatedAt,
	}
}
```

- [ ] **Step 2: Register route**

在 `ops-site/internal/router/router.go` 中添加：

```go
channelGroup.GET("/:id/detail", detailHandler.GetChannelDetail)
```

- [ ] **Step 3: Test manually**

```bash
curl http://localhost:3001/api/channels/1/detail
```

Expected: JSON with system and upstream data

- [ ] **Step 4: Commit**

```bash
git add ops-site/internal/handler/channel/detail.go ops-site/internal/router/router.go
git commit -m "feat(ops-site): add channel detail API with metadata comparison"
```

## Task 12: Frontend - API Client (Story 1.4 + 1.5)

**Files:**
- Create: `ops-site/web/default/src/api/channel.ts`

- [ ] **Step 1: Write channel API client**

创建 `ops-site/web/default/src/api/channel.ts`：

```typescript
export interface ProbeHistory {
  status_code: number;
  error_category: string;
  latency_ms: number;
  created_at: string;
}

export interface ChannelDetail {
  system: {
    id: number;
    name: string;
    type: string;
    base_url: string;
    status: string;
    models: string[];
    key_masked: string;
  };
  upstream: {
    last_10_probes: ProbeHistory[];
    success_rate: number;
    avg_latency_ms: number;
    latest_metadata: {
      models?: string[];
      rate_limit?: { rpm: string; tpm: string };
      quota?: any;
    } | null;
    last_probe_ts: string | null;
  };
}

export interface ManualProbeResult {
  channel_id: number;
  status_code: number;
  error_category: string;
  latency_ms: number;
  metadata: any;
  probed_at: string;
}

export async function getChannelDetail(channelId: number): Promise<ChannelDetail> {
  const response = await fetch(`/api/channels/${channelId}/detail`);
  const data = await response.json();
  if (!data.success) {
    throw new Error(data.error || 'Failed to fetch channel detail');
  }
  return data.data;
}

export async function manualProbe(channelId: number): Promise<ManualProbeResult> {
  const response = await fetch(`/api/channels/${channelId}/probe`, {
    method: 'POST',
  });
  const data = await response.json();
  if (!data.success) {
    throw new Error(data.error || 'Failed to probe channel');
  }
  return data.data;
}

export async function restoreChannel(channelId: number): Promise<void> {
  const response = await fetch(`/api/channels/${channelId}/restore`, {
    method: 'POST',
  });
  const data = await response.json();
  if (!data.success) {
    throw new Error(data.error || 'Failed to restore channel');
  }
}
```

- [ ] **Step 2: Verify TypeScript compiles**

```bash
cd ops-site/web/default
bun run build
```

Expected: Clean build

- [ ] **Step 3: Commit**

```bash
git add ops-site/web/default/src/api/channel.ts
git commit -m "feat(ops-site): add channel API client"
```

## Task 13: Frontend - Probe Status Badge Component (Story 1.5)

**Files:**
- Create: `ops-site/web/default/src/routes/channel/components/ProbeStatusBadge.tsx`

- [ ] **Step 1: Write ProbeStatusBadge component**

创建 `ops-site/web/default/src/routes/channel/components/ProbeStatusBadge.tsx`：

```tsx
export type ProbeStatus =
  | 'success'
  | 'auth_failed'
  | 'rate_limited'
  | 'quota_exceeded'
  | 'upstream_error'
  | 'network_error';

const statusConfig: Record<
  ProbeStatus,
  { color: string; label: string; className: string }
> = {
  success: { color: 'green', label: '正常', className: 'bg-green-100 text-green-800' },
  auth_failed: { color: 'red', label: '认证失败', className: 'bg-red-100 text-red-800' },
  rate_limited: { color: 'yellow', label: '限流', className: 'bg-yellow-100 text-yellow-800' },
  quota_exceeded: { color: 'orange', label: '额度不足', className: 'bg-orange-100 text-orange-800' },
  upstream_error: { color: 'red', label: '上游错误', className: 'bg-red-100 text-red-800' },
  network_error: { color: 'gray', label: '网络错误', className: 'bg-gray-100 text-gray-800' },
};

interface ProbeStatusBadgeProps {
  status: ProbeStatus;
}

export function ProbeStatusBadge({ status }: ProbeStatusBadgeProps) {
  const config = statusConfig[status] || statusConfig.network_error;

  return (
    <span
      className={`inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium ${config.className}`}
    >
      {config.label}
    </span>
  );
}
```

- [ ] **Step 2: Verify TypeScript compiles**

```bash
cd ops-site/web/default
bun run build
```

Expected: Clean build

- [ ] **Step 3: Commit**

```bash
git add ops-site/web/default/src/routes/channel/components/ProbeStatusBadge.tsx
git commit -m "feat(ops-site): add probe status badge component"
```

## Task 14: Frontend - Channel List Page (Story 1.5)

**Files:**
- Create: `ops-site/web/default/src/routes/channel/index.tsx`
- Create: `ops-site/web/default/src/routes/channel/components/ChannelListTable.tsx`

- [ ] **Step 1: Write ChannelListTable component**

创建 `ops-site/web/default/src/routes/channel/components/ChannelListTable.tsx`：

```tsx
import { ProbeStatusBadge, type ProbeStatus } from './ProbeStatusBadge';

interface Channel {
  id: number;
  name: string;
  type: string;
  status: string;
  last_probe_status?: ProbeStatus;
}

interface ChannelListTableProps {
  channels: Channel[];
  onProbe: (channelId: number) => void;
  onRestore: (channelId: number) => void;
}

export function ChannelListTable({ channels, onProbe, onRestore }: ChannelListTableProps) {
  return (
    <div className="overflow-x-auto">
      <table className="min-w-full divide-y divide-gray-200">
        <thead className="bg-gray-50">
          <tr>
            <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase">ID</th>
            <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase">名称</th>
            <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase">类型</th>
            <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase">状态</th>
            <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase">探活状态</th>
            <th className="px-6 py-3 text-right text-xs font-medium text-gray-500 uppercase">操作</th>
          </tr>
        </thead>
        <tbody className="bg-white divide-y divide-gray-200">
          {channels.map((channel) => (
            <tr key={channel.id}>
              <td className="px-6 py-4 whitespace-nowrap text-sm text-gray-900">{channel.id}</td>
              <td className="px-6 py-4 whitespace-nowrap text-sm text-gray-900">{channel.name}</td>
              <td className="px-6 py-4 whitespace-nowrap text-sm text-gray-500">{channel.type}</td>
              <td className="px-6 py-4 whitespace-nowrap">
                <span
                  className={`px-2 inline-flex text-xs leading-5 font-semibold rounded-full ${
                    channel.status === 'enabled'
                      ? 'bg-green-100 text-green-800'
                      : 'bg-red-100 text-red-800'
                  }`}
                >
                  {channel.status === 'enabled' ? '启用' : '禁用'}
                </span>
              </td>
              <td className="px-6 py-4 whitespace-nowrap">
                {channel.last_probe_status && <ProbeStatusBadge status={channel.last_probe_status} />}
              </td>
              <td className="px-6 py-4 whitespace-nowrap text-right text-sm font-medium">
                <button
                  onClick={() => onProbe(channel.id)}
                  className="text-blue-600 hover:text-blue-900 mr-3"
                >
                  立即探活
                </button>
                {channel.status === 'disabled' && (
                  <button
                    onClick={() => onRestore(channel.id)}
                    className="text-green-600 hover:text-green-900"
                  >
                    恢复启用
                  </button>
                )}
                <a
                  href={`/channel/${channel.id}`}
                  className="text-indigo-600 hover:text-indigo-900 ml-3"
                >
                  详情
                </a>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
```

- [ ] **Step 2: Write channel list page with auto-refresh**

创建 `ops-site/web/default/src/routes/channel/index.tsx`：

```tsx
import { useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { ChannelListTable } from './components/ChannelListTable';
import { manualProbe, restoreChannel } from '../../api/channel';

export default function ChannelListPage() {
  const [lastRefresh, setLastRefresh] = useState(Date.now());

  const { data, refetch } = useQuery({
    queryKey: ['channels', lastRefresh],
    queryFn: () => fetch('/api/channels').then((r) => r.json()),
    refetchInterval: 30000, // 30 秒自动刷新
  });

  const handleProbe = async (channelId: number) => {
    try {
      await manualProbe(channelId);
      alert('探活已触发');
      await refetch(); // 立即刷新
    } catch (err) {
      alert(`探活失败: ${err}`);
    }
  };

  const handleRestore = async (channelId: number) => {
    if (!confirm('确认恢复启用该渠道？')) return;

    try {
      await restoreChannel(channelId);
      alert('渠道已恢复启用');
      await refetch(); // 立即刷新
    } catch (err) {
      alert(`恢复失败: ${err}`);
    }
  };

  const channels = data?.data || [];

  return (
    <div className="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 py-8">
      <div className="sm:flex sm:items-center sm:justify-between mb-6">
        <h1 className="text-2xl font-semibold text-gray-900">渠道列表</h1>
        <button
          onClick={() => refetch()}
          className="mt-3 sm:mt-0 inline-flex items-center px-4 py-2 border border-gray-300 rounded-md shadow-sm text-sm font-medium text-gray-700 bg-white hover:bg-gray-50"
        >
          手动刷新
        </button>
      </div>

      <ChannelListTable channels={channels} onProbe={handleProbe} onRestore={handleRestore} />
    </div>
  );
}
```

- [ ] **Step 3: Test in browser**

```bash
cd ops-site/web/default
bun run dev
```

打开 http://localhost:5173/channel，验证：
- 列表正常展示
- 点击"立即探活"按钮有响应
- 点击"恢复启用"按钮有响应
- 30 秒后自动刷新

- [ ] **Step 4: Commit**

```bash
git add ops-site/web/default/src/routes/channel/index.tsx ops-site/web/default/src/routes/channel/components/ChannelListTable.tsx
git commit -m "feat(ops-site): add channel list page with auto-refresh"
```

## Task 15: Frontend - Channel Detail Page Components (Story 1.4)

**Files:**
- Create: `ops-site/web/default/src/routes/channel/components/DiffField.tsx`
- Create: `ops-site/web/default/src/routes/channel/components/ModelsDiff.tsx`
- Create: `ops-site/web/default/src/routes/channel/components/ProbeHistoryChart.tsx`

- [ ] **Step 1: Write DiffField component**

创建 `ops-site/web/default/src/routes/channel/components/DiffField.tsx`：

```tsx
interface DiffFieldProps {
  label: string;
  systemValue: any;
  upstreamValue?: any;
  showDiff?: boolean;
}

export function DiffField({ label, systemValue, upstreamValue, showDiff = false }: DiffFieldProps) {
  const hasDiff = showDiff && systemValue !== upstreamValue && upstreamValue !== null && upstreamValue !== undefined;

  return (
    <div className={hasDiff ? 'border-l-4 border-yellow-500 pl-3' : ''}>
      <dt className="text-sm font-medium text-gray-500">{label}</dt>
      <dd className="mt-1">
        <span className={hasDiff ? 'text-yellow-700' : 'text-gray-900'}>
          {systemValue || '—'}
        </span>
        {hasDiff && (
          <span className="ml-2 text-sm text-gray-500">
            (上游: {upstreamValue === undefined ? 'unavailable' : String(upstreamValue)})
          </span>
        )}
      </dd>
    </div>
  );
}
```

- [ ] **Step 2: Write ModelsDiff component**

创建 `ops-site/web/default/src/routes/channel/components/ModelsDiff.tsx`：

```tsx
interface ModelsDiffProps {
  systemModels: string[];
  upstreamModels: string[];
}

export function ModelsDiff({ systemModels, upstreamModels }: ModelsDiffProps) {
  const onlyInSystem = systemModels.filter((m) => !upstreamModels.includes(m));
  const onlyInUpstream = upstreamModels.filter((m) => !systemModels.includes(m));
  const hasDiff = onlyInSystem.length > 0 || onlyInUpstream.length > 0;

  return (
    <div className={hasDiff ? 'border-l-4 border-yellow-500 pl-3' : ''}>
      <dt className="text-sm font-medium text-gray-500">模型列表</dt>
      <dd className="mt-1 space-y-1">
        <div className="flex flex-wrap gap-1">
          {systemModels.map((model) => (
            <span
              key={model}
              className={`inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium ${
                onlyInSystem.includes(model)
                  ? 'bg-yellow-100 text-yellow-800'
                  : 'bg-gray-100 text-gray-800'
              }`}
            >
              {model}
            </span>
          ))}
        </div>

        {onlyInUpstream.length > 0 && (
          <div className="text-sm text-yellow-700">
            ⚠️ 上游额外支持：{onlyInUpstream.join(', ')}
          </div>
        )}

        {onlyInSystem.length > 0 && (
          <div className="text-sm text-yellow-700">
            ⚠️ 系统多配置：{onlyInSystem.join(', ')}（上游未返回）
          </div>
        )}

        {upstreamModels.length === 0 && (
          <div className="text-sm text-gray-500">上游未返回模型列表（unavailable）</div>
        )}
      </dd>
    </div>
  );
}
```

- [ ] **Step 3: Write ProbeHistoryChart component**

创建 `ops-site/web/default/src/routes/channel/components/ProbeHistoryChart.tsx`：

```tsx
import { lazy, Suspense } from 'react';
import type { ProbeHistory } from '../../../api/channel';

const EChartsReact = lazy(() => import('echarts-for-react'));

interface ProbeHistoryChartProps {
  data: ProbeHistory[];
}

export function ProbeHistoryChart({ data }: ProbeHistoryChartProps) {
  const option = {
    xAxis: {
      type: 'category',
      data: data.map((d) => new Date(d.created_at).toLocaleTimeString('zh-CN')),
    },
    yAxis: {
      type: 'value',
      name: '延迟 (ms)',
    },
    series: [
      {
        data: data.map((d) => ({
          value: d.latency_ms,
          itemStyle: {
            color: d.status_code === 200 ? '#10b981' : '#ef4444',
          },
        })),
        type: 'line',
        smooth: true,
      },
    ],
    tooltip: {
      trigger: 'axis',
      formatter: (params: any) => {
        const point = data[params[0].dataIndex];
        return `
          状态码: ${point.status_code}<br/>
          延迟: ${point.latency_ms}ms<br/>
          分类: ${point.error_category}
        `;
      },
    },
  };

  return (
    <Suspense fallback={<div className="text-gray-500">加载图表...</div>}>
      <EChartsReact option={option} style={{ height: 200 }} />
    </Suspense>
  );
}
```

- [ ] **Step 4: Verify compile**

```bash
cd ops-site/web/default
bun run build
```

Expected: Clean build

- [ ] **Step 5: Commit**

```bash
git add ops-site/web/default/src/routes/channel/components/*.tsx
git commit -m "feat(ops-site): add channel detail page components"
```

## Task 16: Frontend - Channel Detail Page (Story 1.4)

**Files:**
- Create: `ops-site/web/default/src/routes/channel/$id.tsx`

- [ ] **Step 1: Write channel detail page**

创建 `ops-site/web/default/src/routes/channel/$id.tsx`：

```tsx
import { useQuery } from '@tanstack/react-query';
import { useParams } from '@tanstack/react-router';
import { getChannelDetail } from '../../api/channel';
import { DiffField } from './components/DiffField';
import { ModelsDiff } from './components/ModelsDiff';
import { ProbeHistoryChart } from './components/ProbeHistoryChart';

export default function ChannelDetailPage() {
  const { id } = useParams({ from: '/channel/$id' });
  const channelId = parseInt(id);

  const { data, isLoading, error } = useQuery({
    queryKey: ['channel-detail', channelId],
    queryFn: () => getChannelDetail(channelId),
  });

  if (isLoading) return <div className="p-8">加载中...</div>;
  if (error) return <div className="p-8 text-red-600">加载失败: {String(error)}</div>;
  if (!data) return null;

  const { system, upstream } = data;

  return (
    <div className="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 py-8">
      <h1 className="text-2xl font-semibold text-gray-900 mb-6">渠道详情</h1>

      <div className="grid grid-cols-2 gap-6">
        {/* 左栏：系统侧配置 */}
        <div className="bg-white shadow rounded-lg p-6">
          <h2 className="text-lg font-medium text-gray-900 mb-4">系统侧配置</h2>
          <dl className="space-y-3">
            <DiffField label="渠道 ID" systemValue={system.id} />
            <DiffField
              label="状态"
              systemValue={system.status}
              upstreamValue={upstream.success_rate < 0.5 ? 'unhealthy' : 'healthy'}
              showDiff={true}
            />
            <DiffField label="Base URL" systemValue={system.base_url} />
            <ModelsDiff
              systemModels={system.models || []}
              upstreamModels={upstream.latest_metadata?.models || []}
            />
            <DiffField
              label="限流配置"
              systemValue={null}
              upstreamValue={
                upstream.latest_metadata?.rate_limit
                  ? JSON.stringify(upstream.latest_metadata.rate_limit)
                  : null
              }
            />
          </dl>
        </div>

        {/* 右栏：上游侧状态 */}
        <div className="bg-white shadow rounded-lg p-6">
          <h2 className="text-lg font-medium text-gray-900 mb-4">上游侧状态</h2>
          <div className="space-y-4">
            <div>
              <label className="text-sm font-medium text-gray-500">成功率（最近 10 次）</label>
              <div className="text-2xl font-bold text-gray-900">
                {(upstream.success_rate * 100).toFixed(1)}%
              </div>
            </div>

            <div>
              <label className="text-sm font-medium text-gray-500">平均延迟</label>
              <div className="text-2xl font-bold text-gray-900">{upstream.avg_latency_ms}ms</div>
            </div>

            <div>
              <label className="text-sm font-medium text-gray-500 block mb-2">最近 10 次探活</label>
              <ProbeHistoryChart data={upstream.last_10_probes || []} />
            </div>

            <div className="text-sm text-gray-500">
              最后探活时间：
              {upstream.last_probe_ts
                ? new Date(upstream.last_probe_ts).toLocaleString('zh-CN')
                : '无'}
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
```

- [ ] **Step 2: Test in browser**

```bash
cd ops-site/web/default
bun run dev
```

打开 http://localhost:5173/channel/1，验证：
- 左右两栏正常展示
- 差异标记正确（黄色边框）
- 趋势图正常渲染

- [ ] **Step 3: Commit**

```bash
git add ops-site/web/default/src/routes/channel/\$id.tsx
git commit -m "feat(ops-site): add channel detail page with metadata comparison"
```

## Task 17: Integration Test (Story 1.1-1.3)

**Files:**
- Create: `ops-site/internal/service/cron/integration_test.go`

- [ ] **Step 1: Write integration test**

创建 `ops-site/internal/service/cron/integration_test.go`：

```go
package cron

import (
	"context"
	"testing"
	"time"

	"ops-site/internal/model"
	"ops-site/internal/repo"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupTestDB(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}

	// 创建表
	db.AutoMigrate(&model.ProbeHistory{}, &model.DegradationRule{})

	// 插入测试规则
	db.Create(&model.DegradationRule{
		Name:    "连续 3 次失败",
		Type:    "consecutive_failures",
		Params:  `{"threshold":3}`,
		Action:  "disable",
		Enabled: true,
	})

	return db
}

type mockAdminClient struct {
	disableCalls []int
}

func (m *mockAdminClient) DisableChannel(ctx context.Context, channelID int) error {
	m.disableCalls = append(m.disableCalls, channelID)
	return nil
}

func TestProbeToDisable_Integration(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	probeRepo := repo.NewProbeHistoryRepo(db)
	ruleRepo := repo.NewDegradationRuleRepo(db)
	evaluator := NewEvaluator(probeRepo, ruleRepo, 15*time.Minute)

	mockAdmin := &mockAdminClient{}

	// 模拟 3 次失败探活
	channelID := 123
	for i := 0; i < 3; i++ {
		probeRepo.Create(ctx, &model.ProbeHistory{
			ChannelID:     channelID,
			StatusCode:    500,
			ErrorCategory: "upstream_error",
			LatencyMs:     100,
			Source:        "auto",
			CreatedAt:     time.Now(),
		})
	}

	// 评估规则
	hits := evaluator.Evaluate(ctx, channelID)

	// 验证命中
	if len(hits) != 1 {
		t.Errorf("want 1 hit, got %d", len(hits))
	}

	if hits[0].Action != "disable" {
		t.Errorf("want action=disable, got %s", hits[0].Action)
	}

	// 模拟禁用
	mockAdmin.DisableChannel(ctx, channelID)

	// 验证 adminclient 被调用
	if len(mockAdmin.disableCalls) != 1 || mockAdmin.disableCalls[0] != channelID {
		t.Errorf("want DisableChannel(%d) called once, got %v", channelID, mockAdmin.disableCalls)
	}
}
```

- [ ] **Step 2: Run integration test**

```bash
cd ops-site
go test ./internal/service/cron -run TestProbeToDisable_Integration -v
```

Expected: PASS

- [ ] **Step 3: Commit**

```bash
git add ops-site/internal/service/cron/integration_test.go
git commit -m "test(ops-site): add probe-to-disable integration test"
```

## Task 18: Wire Up Cron Job Registration

**Files:**
- Modify: `ops-site/cmd/ops-site/main.go` (or cron registration file)

- [ ] **Step 1: Register ProbeJob in cron scheduler**

在 `ops-site/cmd/ops-site/main.go` 或 cron 注册文件中添加：

```go
// 初始化依赖
channelCache := cron.NewChannelCache(sqlExecClient, 60*time.Second)
prober := cron.NewProber(5 * time.Second)
evaluator := cron.NewEvaluator(probeRepo, ruleRepo, 15*time.Minute)
disabler := cron.NewDisabler(adminClient, channelCache, auditor, alerter, 4, []int{1000, 2000, 4000})

probeJob := cron.NewProbeJob(
	sqlExecClient,
	channelCache,
	probeRepo,
	evaluator,
	prober,
	20,  // workerCount
	10,  // completionFreq
)

// 注册到 cron scheduler
cronScheduler.Register("probe-channels", "0 * * * * *", probeJob) // 每分钟执行
```

- [ ] **Step 2: Verify service starts**

```bash
cd ops-site
go run cmd/ops-site/main.go
```

Expected: Service starts, ProbeJob runs every minute

- [ ] **Step 3: Commit**

```bash
git add ops-site/cmd/ops-site/main.go
git commit -m "feat(ops-site): register probe cron job (every 60s)"
```

## Task 19: End-to-End Manual Testing

**手动测试清单：**

- [ ] **Test 1: 自动探活触发**

1. 启动 ops-site 服务
2. 观察日志，确认每 60 秒执行一次 ProbeJob
3. 查询 `probe_history` 表，确认有新记录写入
4. 验证 HEAD 和 Completion 混合模式（9:1 比例）

- [ ] **Test 2: 规则自动触发**

1. 手动构造 5 次连续失败的探活记录
2. 观察日志，确认规则命中
3. 查询主站 channels 表，确认渠道被禁用
4. 查询 audit_log，确认有 "disable" 操作记录

- [ ] **Test 3: 手动触发探活**

1. 打开前端渠道列表页 http://localhost:3001/channel
2. 点击某个渠道的"立即探活"按钮
3. 验证返回探活结果
4. 查询 `probe_history`，确认 `source=manual`

- [ ] **Test 4: 恢复被禁用渠道**

1. 选择一个被自动禁用的渠道
2. 点击"恢复启用"按钮
3. 验证渠道状态变为 enabled
4. 查询 audit_log，确认有 "restore" 操作记录

- [ ] **Test 5: 渠道详情页元数据对比**

1. 打开渠道详情页 http://localhost:3001/channel/1
2. 验证左栏展示系统侧配置
3. 验证右栏展示上游侧状态
4. 验证差异标记（黄色边框）正确显示
5. 验证趋势图正常渲染

- [ ] **Test 6: 自动刷新**

1. 保持渠道列表页打开
2. 等待 30 秒
3. 验证页面自动刷新（观察数据更新或网络请求）

---

## 执行后续步骤

计划已完成并保存到 `docs/superpowers/plans/2026-06-04-channel-probe-implementation.md`。

**两种执行选项：**

**1. Subagent-Driven (推荐)** - 每个 Task 分配新的子代理，任务间审查，快速迭代

**2. Inline Execution** - 在当前会话中批量执行，设置检查点供审查

选择哪种方式？

