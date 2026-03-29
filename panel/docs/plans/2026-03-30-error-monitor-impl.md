# Panel 错误监控大盘 实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 在 Panel 中新增错误监控大盘，旁路监测 new-api 错误日志，分级告警。

**Architecture:** Panel 后端新增 monitor 模块，定时轮询 new-api PG 的 logs 表（type=5），分级后通过 SSE 推送前端，同时根据值班状态触发通知。Panel 本地用 SQLite 存储告警规则、值班配置和告警历史。

**Tech Stack:** Go 1.25 + Gin + SQLite (modernc.org/sqlite) + PG (pgx) | React 19 + Semi UI + VChart + SSE

---

## Phase 1: 后端基础设施（SQLite + PG 连接）

### Task 1: 添加 Go 依赖

**Files:**
- Modify: `panel/go.mod`

**Step 1: 添加 PG 和 SQLite 依赖**

```bash
cd panel
go get github.com/jackc/pgx/v5
go get modernc.org/sqlite
go get github.com/jmoiron/sqlx
```

> 选择 `modernc.org/sqlite` 而非 `mattn/go-sqlite3`，因为它是纯 Go 实现，无需 CGO，Docker 构建更简单。
> 选择 `pgx/v5` 而非 `lib/pq`，因为 pgx 性能更好且维护更活跃。
> `sqlx` 用于简化 SQL 操作，比原生 database/sql 更方便。

**Step 2: 验证依赖安装**

Run: `cd panel && go mod tidy`
Expected: 无报错，go.sum 更新

**Step 3: Commit**

```bash
git add go.mod go.sum
git commit -m "chore(panel): add pgx, sqlite, sqlx dependencies for monitor module"
```

---

### Task 2: SQLite 存储层

**Files:**
- Create: `panel/internal/store/sqlite.go`
- Create: `panel/internal/store/sqlite_test.go`

**Step 1: 编写 SQLite 测试**

```go
// panel/internal/store/sqlite_test.go
package store

import (
	"os"
	"testing"
)

func TestInitSQLite(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	db, err := InitSQLite(dbPath)
	if err != nil {
		t.Fatalf("InitSQLite failed: %v", err)
	}
	defer db.Close()

	// 验证表已创建
	tables := []string{"alert_rules", "duty_config", "alert_history", "alert_throttle"}
	for _, table := range tables {
		var count int
		err := db.Get(&count, "SELECT COUNT(*) FROM "+table)
		if err != nil {
			t.Errorf("table %s not created: %v", table, err)
		}
	}

	// 验证 duty_config 有默认行
	var dc DutyConfig
	err = db.Get(&dc, "SELECT * FROM duty_config WHERE id = 1")
	if err != nil {
		t.Fatalf("default duty_config not inserted: %v", err)
	}
	if dc.WorkStart != "09:00" || dc.WorkEnd != "18:00" {
		t.Errorf("unexpected defaults: start=%s end=%s", dc.WorkStart, dc.WorkEnd)
	}
}
```

**Step 2: 运行测试确认失败**

Run: `cd panel && go test ./internal/store/ -v -run TestInitSQLite`
Expected: FAIL — package/types not found

**Step 3: 实现 SQLite 初始化**

```go
// panel/internal/store/sqlite.go
package store

import (
	"time"

	"github.com/jmoiron/sqlx"
	_ "modernc.org/sqlite"
)

// ---- 模型定义 ----

type AlertRule struct {
	ID         int64     `db:"id"          json:"id"`
	ErrorCode  string    `db:"error_code"  json:"error_code"`
	ErrorType  string    `db:"error_type"  json:"error_type"`
	StatusCode int       `db:"status_code" json:"status_code"`
	Keyword    string    `db:"keyword"     json:"keyword"`
	Level      int       `db:"level"       json:"level"`
	Enabled    int       `db:"enabled"     json:"enabled"`
	CreatedAt  time.Time `db:"created_at"  json:"created_at"`
	UpdatedAt  time.Time `db:"updated_at"  json:"updated_at"`
}

type DutyConfig struct {
	ID             int64     `db:"id"              json:"id"`
	ManualOverride int       `db:"manual_override" json:"manual_override"`
	WorkStart      string    `db:"work_start"      json:"work_start"`
	WorkEnd        string    `db:"work_end"        json:"work_end"`
	WorkDays       string    `db:"work_days"       json:"work_days"`
	Timezone       string    `db:"timezone"        json:"timezone"`
	UpdatedAt      time.Time `db:"updated_at"      json:"updated_at"`
}

type AlertHistory struct {
	ID         int64     `db:"id"          json:"id"`
	LogID      int       `db:"log_id"      json:"log_id"`
	ChannelID  int       `db:"channel_id"  json:"channel_id"`
	ErrorCode  string    `db:"error_code"  json:"error_code"`
	Level      int       `db:"level"       json:"level"`
	NotifyType string    `db:"notify_type" json:"notify_type"`
	Status     string    `db:"status"      json:"status"`
	CreatedAt  time.Time `db:"created_at"  json:"created_at"`
}

type AlertThrottle struct {
	ID          int64     `db:"id"              json:"id"`
	ThrottleKey string    `db:"throttle_key"    json:"throttle_key"`
	LastAlertAt time.Time `db:"last_alert_at"   json:"last_alert_at"`
	Count       int       `db:"count_in_window" json:"count_in_window"`
	WindowStart time.Time `db:"window_start"    json:"window_start"`
}

// ---- 初始化 ----

const schema = `
CREATE TABLE IF NOT EXISTS alert_rules (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    error_code TEXT NOT NULL DEFAULT '',
    error_type TEXT DEFAULT '',
    status_code INTEGER DEFAULT 0,
    keyword TEXT DEFAULT '',
    level INTEGER NOT NULL DEFAULT 3,
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS duty_config (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    manual_override INTEGER DEFAULT 0,
    work_start TEXT DEFAULT '09:00',
    work_end TEXT DEFAULT '18:00',
    work_days TEXT DEFAULT '1,2,3,4,5',
    timezone TEXT DEFAULT 'Asia/Shanghai',
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS alert_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    log_id INTEGER NOT NULL,
    channel_id INTEGER DEFAULT 0,
    error_code TEXT DEFAULT '',
    level INTEGER NOT NULL,
    notify_type TEXT DEFAULT '',
    status TEXT DEFAULT 'sent',
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS alert_throttle (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    throttle_key TEXT NOT NULL UNIQUE,
    last_alert_at DATETIME NOT NULL,
    count_in_window INTEGER DEFAULT 1,
    window_start DATETIME NOT NULL
);
`

func InitSQLite(dbPath string) (*sqlx.DB, error) {
	db, err := sqlx.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}

	// WAL 模式，提升并发读性能
	db.MustExec("PRAGMA journal_mode=WAL")

	// 建表
	db.MustExec(schema)

	// 确保 duty_config 有默认行
	var count int
	db.Get(&count, "SELECT COUNT(*) FROM duty_config")
	if count == 0 {
		db.MustExec("INSERT INTO duty_config DEFAULT VALUES")
	}

	return db, nil
}
```

**Step 4: 运行测试确认通过**

Run: `cd panel && go test ./internal/store/ -v -run TestInitSQLite`
Expected: PASS

**Step 5: Commit**

```bash
git add internal/store/
git commit -m "feat(panel/monitor): SQLite store layer with schema and models"
```

---

### Task 3: PG 只读连接层

**Files:**
- Create: `panel/internal/store/pg.go`
- Create: `panel/internal/store/pg_test.go`

**Step 1: 编写 PG 连接测试**

```go
// panel/internal/store/pg_test.go
package store

import (
	"os"
	"testing"
)

func TestInitPG(t *testing.T) {
	dsn := os.Getenv("NEWAPI_DB_DSN")
	if dsn == "" {
		t.Skip("NEWAPI_DB_DSN not set, skipping PG test")
	}
	db, err := InitPG(dsn)
	if err != nil {
		t.Fatalf("InitPG failed: %v", err)
	}
	defer db.Close()

	// 验证能查询 logs 表
	var count int
	err = db.Get(&count, "SELECT COUNT(*) FROM logs WHERE type = 5 LIMIT 1")
	if err != nil {
		t.Fatalf("query logs table failed: %v", err)
	}
	t.Logf("error logs count: %d", count)
}
```

**Step 2: 运行测试确认失败**

Run: `cd panel && go test ./internal/store/ -v -run TestInitPG`
Expected: FAIL — InitPG not defined

**Step 3: 实现 PG 连接**

```go
// panel/internal/store/pg.go
package store

import (
	"github.com/jmoiron/sqlx"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// ErrorLog 对应 new-api 的 logs 表（type=5 的错误日志）
type ErrorLog struct {
	ID          int    `db:"id"           json:"id"`
	CreatedAt   int64  `db:"created_at"   json:"created_at"`
	Content     string `db:"content"      json:"content"`
	ChannelID   int    `db:"channel_id"   json:"channel_id"`
	ChannelName string `db:"channel_name" json:"channel_name"`
	ModelName   string `db:"model_name"   json:"model_name"`
	TokenName   string `db:"token_name"   json:"token_name"`
	Username    string `db:"username"     json:"username"`
	GroupName   string `db:"group"        json:"group"`
	RequestID   string `db:"request_id"   json:"request_id"`
	Other       string `db:"other"        json:"other"`
}

func InitPG(dsn string) (*sqlx.DB, error) {
	db, err := sqlx.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(3) // 只读旁路，不需要太多连接
	db.SetMaxIdleConns(1)
	return db, db.Ping()
}

// FetchNewErrors 查询 id > lastSeenID 的错误日志
func FetchNewErrors(db *sqlx.DB, lastSeenID int) ([]ErrorLog, error) {
	var logs []ErrorLog
	err := db.Select(&logs,
		`SELECT id, created_at, content, channel_id, model_name,
		        token_name, username, "group", request_id, other
		 FROM logs
		 WHERE type = 5 AND id > $1
		 ORDER BY id ASC
		 LIMIT 500`, lastSeenID)
	return logs, err
}
```

> 注意：`group` 是 PG 保留字，查询时用双引号包裹。
> `channel_name` 在 logs 表中是计算字段（`gorm:"->"`)，不直接存储，需要从 `other` JSON 中提取。

**Step 4: 运行测试**

Run: `cd panel && NEWAPI_DB_DSN="postgres://readonly:xxx@localhost:5432/newapi" go test ./internal/store/ -v -run TestInitPG`
Expected: PASS（或 SKIP if DSN not set）

**Step 5: Commit**

```bash
git add internal/store/pg.go internal/store/pg_test.go
git commit -m "feat(panel/monitor): PG read-only connection for new-api logs"
```

---

## Phase 2: 错误分级引擎

### Task 4: 分级器实现

**Files:**
- Create: `panel/internal/monitor/classifier.go`
- Create: `panel/internal/monitor/classifier_test.go`

**Step 1: 编写分级器测试**

```go
// panel/internal/monitor/classifier_test.go
package monitor

import (
	"testing"
)

func TestClassifyLevel1_AutoBan(t *testing.T) {
	c := NewClassifier(nil) // nil = 无自定义规则，用默认

	tests := []struct {
		name      string
		errorCode string
		errorType string
		statusCode int
		message   string
	}{
		{"invalid_api_key", "invalid_api_key", "", 401, ""},
		{"billing_not_active", "billing_not_active", "", 403, ""},
		{"Arrearage", "Arrearage", "", 403, ""},
		{"account_deactivated", "account_deactivated", "", 403, ""},
		{"insufficient_quota", "", "insufficient_quota", 429, ""},
		{"authentication_error", "", "authentication_error", 401, ""},
		{"credit_balance_keyword", "", "", 403, "Your credit balance is too low"},
		{"504_no_retry", "", "", 504, ""},
		{"524_no_retry", "", "", 524, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := &ErrorInfo{
				ErrorCode:  tt.errorCode,
				ErrorType:  tt.errorType,
				StatusCode: tt.statusCode,
				Message:    tt.message,
			}
			level := c.Classify(info)
			if level != 1 {
				t.Errorf("expected level 1, got %d", level)
			}
		})
	}
}

func TestClassifyLevel2_Retryable5xx(t *testing.T) {
	c := NewClassifier(nil)

	codes := []int{500, 501, 502, 503, 505, 520, 523, 525, 599}
	for _, code := range codes {
		info := &ErrorInfo{StatusCode: code}
		level := c.Classify(info)
		if level != 2 {
			t.Errorf("status %d: expected level 2, got %d", code, level)
		}
	}

	errorCodes := []string{"do_request_failed", "empty_response", "bad_response", "channel:response_time_exceeded"}
	for _, ec := range errorCodes {
		info := &ErrorInfo{ErrorCode: ec}
		level := c.Classify(info)
		if level != 2 {
			t.Errorf("error_code %s: expected level 2, got %d", ec, level)
		}
	}
}

func TestClassifyLevel3_UserSide(t *testing.T) {
	c := NewClassifier(nil)

	errorCodes := []string{"invalid_request", "sensitive_words_detected", "prompt_blocked", "insufficient_user_quota"}
	for _, ec := range errorCodes {
		info := &ErrorInfo{ErrorCode: ec}
		level := c.Classify(info)
		if level != 3 {
			t.Errorf("error_code %s: expected level 3, got %d", ec, level)
		}
	}
}
```

**Step 2: 运行测试确认失败**

Run: `cd panel && go test ./internal/monitor/ -v -run TestClassify`
Expected: FAIL — package not found

**Step 3: 实现分级器**

```go
// panel/internal/monitor/classifier.go
package monitor

import (
	"strings"

	"github.com/jmoiron/sqlx"
)

// ErrorInfo 从 ErrorLog.Other JSON 中解析出的错误信息
type ErrorInfo struct {
	ErrorCode  string `json:"error_code"`
	ErrorType  string `json:"error_type"`
	StatusCode int    `json:"status_code"`
	ChannelID  int    `json:"channel_id"`
	Message    string `json:"message"` // 来自 content 字段
}

type Classifier struct {
	db *sqlx.DB // Panel SQLite，用于读取自定义规则
}

func NewClassifier(db *sqlx.DB) *Classifier {
	return &Classifier{db: db}
}

// 1 级错误码
var level1ErrorCodes = map[string]bool{
	"invalid_api_key":                  true,
	"account_deactivated":              true,
	"billing_not_active":               true,
	"Arrearage":                        true,
	"pre_consume_token_quota_failed":   true,
}

// 1 级错误类型
var level1ErrorTypes = map[string]bool{
	"insufficient_quota":    true,
	"authentication_error":  true,
	"permission_error":      true,
	"forbidden":             true,
}

// 1 级关键词
var level1Keywords = []string{
	"credit balance is too low",
	"organization has been disabled",
	"exceeded your current quota",
	"not authorized",
	"security token included in the request is invalid",
	"operation not allowed",
}

// 1 级不可重试状态码
var level1StatusCodes = map[int]bool{
	504: true,
	524: true,
}

// 2 级错误码
var level2ErrorCodes = map[string]bool{
	"do_request_failed":              true,
	"empty_response":                 true,
	"bad_response":                   true,
	"bad_response_body":              true,
	"bad_response_status_code":       true,
	"read_response_body_failed":      true,
	"channel:response_time_exceeded": true,
	"aws_invoke_error":               true,
}

// 3 级错误码
var level3ErrorCodes = map[string]bool{
	"invalid_request":          true,
	"sensitive_words_detected": true,
	"prompt_blocked":           true,
	"convert_request_failed":   true,
	"bad_request_body":         true,
	"read_request_body_failed": true,
	"insufficient_user_quota":  true,
	"model_not_found":          true,
}

func (c *Classifier) Classify(info *ErrorInfo) int {
	// 优先查自定义规则
	if c.db != nil {
		if level := c.checkCustomRules(info); level > 0 {
			return level
		}
	}

	// 1 级判断
	if level1ErrorCodes[info.ErrorCode] {
		return 1
	}
	if level1ErrorTypes[info.ErrorType] {
		return 1
	}
	if level1StatusCodes[info.StatusCode] {
		return 1
	}
	lowerMsg := strings.ToLower(info.Message)
	for _, kw := range level1Keywords {
		if strings.Contains(lowerMsg, kw) {
			return 1
		}
	}

	// 2 级判断
	if level2ErrorCodes[info.ErrorCode] {
		return 2
	}
	if isRetryable5xx(info.StatusCode) {
		return 2
	}

	// 3 级判断
	if level3ErrorCodes[info.ErrorCode] {
		return 3
	}

	// 默认 3 级
	return 3
}

func isRetryable5xx(code int) bool {
	if code < 500 || code > 599 {
		return false
	}
	// 504 和 524 是 1 级（不可重试），不算 2 级
	if code == 504 || code == 524 {
		return false
	}
	return true
}

func (c *Classifier) checkCustomRules(info *ErrorInfo) int {
	// 查询匹配的自定义规则（按优先级：精确错误码 > 错误类型 > 状态码 > 关键词）
	var rules []struct {
		Level int `db:"level"`
	}

	// 精确错误码匹配
	if info.ErrorCode != "" {
		c.db.Select(&rules,
			"SELECT level FROM alert_rules WHERE error_code = ? AND enabled = 1 LIMIT 1",
			info.ErrorCode)
		if len(rules) > 0 {
			return rules[0].Level
		}
	}

	// 状态码匹配
	if info.StatusCode > 0 {
		c.db.Select(&rules,
			"SELECT level FROM alert_rules WHERE status_code = ? AND enabled = 1 LIMIT 1",
			info.StatusCode)
		if len(rules) > 0 {
			return rules[0].Level
		}
	}

	return 0
}
```

**Step 4: 运行测试确认通过**

Run: `cd panel && go test ./internal/monitor/ -v -run TestClassify`
Expected: PASS

**Step 5: Commit**

```bash
git add internal/monitor/
git commit -m "feat(panel/monitor): error classifier with 3-level grading"
```

---

### Task 5: 频率升级器

**Files:**
- Create: `panel/internal/monitor/escalator.go`
- Create: `panel/internal/monitor/escalator_test.go`

**Step 1: 编写频率升级测试**

```go
// panel/internal/monitor/escalator_test.go
package monitor

import (
	"testing"
	"time"
)

func TestEscalator_NoUpgrade(t *testing.T) {
	e := NewEscalator(5*time.Minute, 10)
	// 同一通道 9 次 2 级错误，不升级
	for i := 0; i < 9; i++ {
		level := e.Check(100, 2)
		if level != 2 {
			t.Errorf("iteration %d: expected 2, got %d", i, level)
		}
	}
}

func TestEscalator_Upgrade(t *testing.T) {
	e := NewEscalator(5*time.Minute, 10)
	// 同一通道 10 次 2 级错误，第 10 次升级为 1 级
	for i := 0; i < 9; i++ {
		e.Check(100, 2)
	}
	level := e.Check(100, 2)
	if level != 1 {
		t.Errorf("expected 1 after threshold, got %d", level)
	}
}

func TestEscalator_DifferentChannels(t *testing.T) {
	e := NewEscalator(5*time.Minute, 10)
	// 不同通道各 5 次，都不升级
	for i := 0; i < 5; i++ {
		e.Check(100, 2)
		e.Check(200, 2)
	}
	if level := e.Check(100, 2); level != 2 {
		t.Errorf("channel 100: expected 2, got %d", level)
	}
}

func TestEscalator_OnlyLevel2(t *testing.T) {
	e := NewEscalator(5*time.Minute, 10)
	// 1 级和 3 级不参与频率升级
	for i := 0; i < 20; i++ {
		if level := e.Check(100, 1); level != 1 {
			t.Errorf("level 1 should pass through, got %d", level)
		}
		if level := e.Check(100, 3); level != 3 {
			t.Errorf("level 3 should pass through, got %d", level)
		}
	}
}
```

**Step 2: 运行测试确认失败**

Run: `cd panel && go test ./internal/monitor/ -v -run TestEscalator`
Expected: FAIL

**Step 3: 实现频率升级器**

```go
// panel/internal/monitor/escalator.go
package monitor

import (
	"sync"
	"time"
)

type channelWindow struct {
	count     int
	windowEnd time.Time
}

// Escalator 频率升级器：同一通道在窗口内 2 级错误超过阈值时升为 1 级
type Escalator struct {
	window    time.Duration
	threshold int
	mu        sync.Mutex
	channels  map[int]*channelWindow
}

func NewEscalator(window time.Duration, threshold int) *Escalator {
	return &Escalator{
		window:    window,
		threshold: threshold,
		channels:  make(map[int]*channelWindow),
	}
}

// Check 检查并返回可能升级后的级别
func (e *Escalator) Check(channelID int, level int) int {
	if level != 2 {
		return level
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	now := time.Now()
	cw, ok := e.channels[channelID]
	if !ok || now.After(cw.windowEnd) {
		e.channels[channelID] = &channelWindow{count: 1, windowEnd: now.Add(e.window)}
		return 2
	}

	cw.count++
	if cw.count >= e.threshold {
		return 1
	}
	return 2
}
```

**Step 4: 运行测试确认通过**

Run: `cd panel && go test ./internal/monitor/ -v -run TestEscalator`
Expected: PASS

**Step 5: Commit**

```bash
git add internal/monitor/escalator.go internal/monitor/escalator_test.go
git commit -m "feat(panel/monitor): frequency escalator for level 2 → 1 upgrade"
```

---

## Phase 3: 值班与告警

### Task 6: 值班状态判断

**Files:**
- Create: `panel/internal/monitor/duty.go`
- Create: `panel/internal/monitor/duty_test.go`

**Step 1: 编写值班判断测试**

```go
// panel/internal/monitor/duty_test.go
package monitor

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api-panel/internal/store"
)

func TestDuty_ManualOverride(t *testing.T) {
	d := NewDutyChecker()

	// 强制有人值班
	cfg := &store.DutyConfig{ManualOverride: 1, Timezone: "Asia/Shanghai"}
	if !d.IsOnDuty(cfg, time.Date(2026, 3, 29, 2, 0, 0, 0, time.UTC)) {
		t.Error("manual override=1 should be on duty")
	}

	// 强制无人值班
	cfg.ManualOverride = 2
	if d.IsOnDuty(cfg, time.Date(2026, 3, 30, 10, 0, 0, 0, time.UTC)) {
		t.Error("manual override=2 should be off duty")
	}
}

func TestDuty_WorkHours(t *testing.T) {
	d := NewDutyChecker()
	cfg := &store.DutyConfig{
		ManualOverride: 0,
		WorkStart:      "09:00",
		WorkEnd:        "18:00",
		WorkDays:       "1,2,3,4,5",
		Timezone:       "Asia/Shanghai",
	}

	loc, _ := time.LoadLocation("Asia/Shanghai")

	// 周一 10:00 — 有人值班
	monday := time.Date(2026, 3, 30, 10, 0, 0, 0, loc) // 2026-03-30 是周一
	if !d.IsOnDuty(cfg, monday) {
		t.Error("Monday 10:00 should be on duty")
	}

	// 周一 20:00 — 无人值班
	mondayNight := time.Date(2026, 3, 30, 20, 0, 0, 0, loc)
	if d.IsOnDuty(cfg, mondayNight) {
		t.Error("Monday 20:00 should be off duty")
	}

	// 周六 10:00 — 无人值班
	saturday := time.Date(2026, 4, 4, 10, 0, 0, 0, loc)
	if d.IsOnDuty(cfg, saturday) {
		t.Error("Saturday 10:00 should be off duty")
	}
}
```

**Step 2: 运行测试确认失败**

Run: `cd panel && go test ./internal/monitor/ -v -run TestDuty`
Expected: FAIL

**Step 3: 实现值班判断**

```go
// panel/internal/monitor/duty.go
package monitor

import (
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api-panel/internal/store"
)

type DutyChecker struct{}

func NewDutyChecker() *DutyChecker {
	return &DutyChecker{}
}

func (d *DutyChecker) IsOnDuty(cfg *store.DutyConfig, now time.Time) bool {
	// 优先级 1：手动覆盖
	switch cfg.ManualOverride {
	case 1:
		return true
	case 2:
		return false
	}

	// 优先级 2：时间段规则
	loc, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	localNow := now.In(loc)

	// 检查是否工作日
	weekday := int(localNow.Weekday())
	if weekday == 0 {
		weekday = 7 // 周日 = 7
	}
	workDays := parseWorkDays(cfg.WorkDays)
	if !workDays[weekday] {
		return false
	}

	// 检查是否在工作时间内
	startH, startM := parseTime(cfg.WorkStart)
	endH, endM := parseTime(cfg.WorkEnd)

	nowMinutes := localNow.Hour()*60 + localNow.Minute()
	startMinutes := startH*60 + startM
	endMinutes := endH*60 + endM

	return nowMinutes >= startMinutes && nowMinutes < endMinutes
}

func parseWorkDays(s string) map[int]bool {
	m := make(map[int]bool)
	for _, part := range strings.Split(s, ",") {
		if d, err := strconv.Atoi(strings.TrimSpace(part)); err == nil {
			m[d] = true
		}
	}
	return m
}

func parseTime(s string) (int, int) {
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return 0, 0
	}
	h, _ := strconv.Atoi(parts[0])
	m, _ := strconv.Atoi(parts[1])
	return h, m
}
```

**Step 4: 运行测试确认通过**

Run: `cd panel && go test ./internal/monitor/ -v -run TestDuty`
Expected: PASS

**Step 5: Commit**

```bash
git add internal/monitor/duty.go internal/monitor/duty_test.go
git commit -m "feat(panel/monitor): duty checker with manual override and time rules"
```

---

### Task 7: 告警器（防骚扰 + 通知分发）

**Files:**
- Create: `panel/internal/monitor/alerter.go`
- Create: `panel/internal/monitor/alerter_test.go`

**Step 1: 编写告警器测试**

```go
// panel/internal/monitor/alerter_test.go
package monitor

import (
	"os"
	"testing"
	"time"
)

func TestAlerter_ShouldNotify(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	db, _ := store.InitSQLite(dbPath)
	defer db.Close()

	a := NewAlerter(db, AlerterConfig{
		ThrottleInterval: 5 * time.Minute,
		HourlyLimit:      10,
	})

	// 第一次告警应该通过
	if !a.ShouldNotify(100, "invalid_api_key") {
		t.Error("first alert should pass")
	}

	// 立即再次告警应该被节流
	if a.ShouldNotify(100, "invalid_api_key") {
		t.Error("immediate repeat should be throttled")
	}

	// 不同通道应该通过
	if !a.ShouldNotify(200, "invalid_api_key") {
		t.Error("different channel should pass")
	}
}

func TestAlerter_NotifyStrategy(t *testing.T) {
	tests := []struct {
		name    string
		level   int
		onDuty  bool
		expect  []string
	}{
		{"level1_on_duty", 1, true, []string{"email", "page_popup", "sound"}},
		{"level1_off_duty", 1, false, []string{"sms", "email", "page_popup"}},
		{"level2_on_duty", 2, true, []string{"page_highlight"}},
		{"level2_off_duty", 2, false, []string{"page_highlight", "email"}},
		{"level3_any", 3, true, []string{"page_normal"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			methods := NotifyMethods(tt.level, tt.onDuty)
			if len(methods) != len(tt.expect) {
				t.Errorf("expected %v, got %v", tt.expect, methods)
			}
		})
	}
}
```

> 注意：此测试需要在文件顶部 import `store` 包。

**Step 2: 运行测试确认失败**

Run: `cd panel && go test ./internal/monitor/ -v -run TestAlerter`
Expected: FAIL

**Step 3: 实现告警器**

```go
// panel/internal/monitor/alerter.go
package monitor

import (
	"fmt"
	"time"

	"github.com/QuantumNous/new-api-panel/internal/store"
	"github.com/jmoiron/sqlx"
)

type AlerterConfig struct {
	ThrottleInterval time.Duration
	HourlyLimit      int
}

type Alerter struct {
	db  *sqlx.DB
	cfg AlerterConfig
}

func NewAlerter(db *sqlx.DB, cfg AlerterConfig) *Alerter {
	return &Alerter{db: db, cfg: cfg}
}

// ShouldNotify 检查是否应该发送通知（防骚扰）
func (a *Alerter) ShouldNotify(channelID int, errorCode string) bool {
	key := fmt.Sprintf("%d:%s", channelID, errorCode)

	var throttle store.AlertThrottle
	err := a.db.Get(&throttle,
		"SELECT * FROM alert_throttle WHERE throttle_key = ?", key)

	now := time.Now()

	if err != nil {
		// 无记录，插入并允许
		a.db.Exec(
			`INSERT INTO alert_throttle (throttle_key, last_alert_at, count_in_window, window_start)
			 VALUES (?, ?, 1, ?)`, key, now, now)
		return true
	}

	// 检查是否超过节流间隔
	if now.Sub(throttle.LastAlertAt) < a.cfg.ThrottleInterval {
		return false
	}

	// 更新记录
	a.db.Exec(
		"UPDATE alert_throttle SET last_alert_at = ?, count_in_window = count_in_window + 1 WHERE throttle_key = ?",
		now, key)
	return true
}

// RecordAlert 记录告警历史
func (a *Alerter) RecordAlert(logID, channelID int, errorCode string, level int, notifyType string) {
	a.db.Exec(
		`INSERT INTO alert_history (log_id, channel_id, error_code, level, notify_type)
		 VALUES (?, ?, ?, ?, ?)`,
		logID, channelID, errorCode, level, notifyType)
}

// NotifyMethods 根据级别和值班状态返回通知方式
func NotifyMethods(level int, onDuty bool) []string {
	switch level {
	case 1:
		if onDuty {
			return []string{"email", "page_popup", "sound"}
		}
		return []string{"sms", "email", "page_popup"}
	case 2:
		if onDuty {
			return []string{"page_highlight"}
		}
		return []string{"page_highlight", "email"}
	default:
		return []string{"page_normal"}
	}
}
```

**Step 4: 运行测试确认通过**

Run: `cd panel && go test ./internal/monitor/ -v -run TestAlerter`
Expected: PASS

**Step 5: Commit**

```bash
git add internal/monitor/alerter.go internal/monitor/alerter_test.go
git commit -m "feat(panel/monitor): alerter with throttling and notify strategy"
```

---

### Task 8: 通知发送器（复用 new-api 配置）

**Files:**
- Create: `panel/internal/monitor/notifier.go`

**Step 1: 实现通知发送器**

```go
// panel/internal/monitor/notifier.go
package monitor

import (
	"crypto/tls"
	"fmt"
	"log"
	"net/smtp"
	"strings"

	"github.com/jmoiron/sqlx"
)

// NotifyConfig 从 new-api options 表读取的通知配置
type NotifyConfig struct {
	SMTPServer  string
	SMTPPort    int
	SMTPAccount string
	SMTPFrom    string
	SMTPToken   string
	SMTPSSL     bool
}

type Notifier struct {
	pgDB *sqlx.DB // new-api PG，读取 options
	cfg  *NotifyConfig
}

func NewNotifier(pgDB *sqlx.DB) *Notifier {
	return &Notifier{pgDB: pgDB}
}

// LoadConfig 从 new-api 的 options 表加载通知配置
func (n *Notifier) LoadConfig() error {
	type Option struct {
		Key   string `db:"key"`
		Value string `db:"value"`
	}

	var opts []Option
	err := n.pgDB.Select(&opts,
		`SELECT "key", value FROM options WHERE "key" IN
		 ('SMTPServer','SMTPPort','SMTPAccount','SMTPFrom','SMTPToken','SMTPSSLEnabled')`)
	if err != nil {
		return fmt.Errorf("load notify config: %w", err)
	}

	cfg := &NotifyConfig{}
	for _, o := range opts {
		switch o.Key {
		case "SMTPServer":
			cfg.SMTPServer = o.Value
		case "SMTPPort":
			fmt.Sscanf(o.Value, "%d", &cfg.SMTPPort)
		case "SMTPAccount":
			cfg.SMTPAccount = o.Value
		case "SMTPFrom":
			cfg.SMTPFrom = o.Value
		case "SMTPToken":
			cfg.SMTPToken = o.Value
		case "SMTPSSLEnabled":
			cfg.SMTPSSL = o.Value == "true"
		}
	}
	n.cfg = cfg
	return nil
}

// SendEmail 发送邮件告警
func (n *Notifier) SendEmail(to, subject, body string) error {
	if n.cfg == nil || n.cfg.SMTPServer == "" {
		log.Println("[monitor] SMTP not configured, skip email")
		return nil
	}

	from := n.cfg.SMTPFrom
	if from == "" {
		from = n.cfg.SMTPAccount
	}

	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nContent-Type: text/html; charset=UTF-8\r\n\r\n%s",
		from, to, subject, body)

	addr := fmt.Sprintf("%s:%d", n.cfg.SMTPServer, n.cfg.SMTPPort)
	auth := smtp.PlainAuth("", n.cfg.SMTPAccount, n.cfg.SMTPToken, n.cfg.SMTPServer)

	if n.cfg.SMTPSSL || n.cfg.SMTPPort == 465 {
		return n.sendWithTLS(addr, auth, from, to, msg)
	}
	return smtp.SendMail(addr, auth, from, strings.Split(to, ";"), []byte(msg))
}

func (n *Notifier) sendWithTLS(addr string, auth smtp.Auth, from, to, msg string) error {
	tlsConfig := &tls.Config{ServerName: n.cfg.SMTPServer}
	conn, err := tls.Dial("tcp", addr, tlsConfig)
	if err != nil {
		return err
	}
	client, err := smtp.NewClient(conn, n.cfg.SMTPServer)
	if err != nil {
		return err
	}
	defer client.Close()

	if err = client.Auth(auth); err != nil {
		return err
	}
	if err = client.Mail(from); err != nil {
		return err
	}
	for _, rcpt := range strings.Split(to, ";") {
		if err = client.Rcpt(strings.TrimSpace(rcpt)); err != nil {
			return err
		}
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	w.Write([]byte(msg))
	w.Close()
	return client.Quit()
}
```

> 第一版只实现邮件发送。Webhook/Bark/Gotify 可在后续迭代中按需添加，逻辑类似。

**Step 2: Commit**

```bash
git add internal/monitor/notifier.go
git commit -m "feat(panel/monitor): notifier with SMTP support, reads new-api options"
```

---

## Phase 4: 轮询器 + SSE 推送 + 路由集成

### Task 9: 轮询器（Poller）

**Files:**
- Create: `panel/internal/monitor/poller.go`

**Step 1: 实现轮询器**

```go
// panel/internal/monitor/poller.go
package monitor

import (
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/QuantumNous/new-api-panel/internal/store"
	"github.com/jmoiron/sqlx"
)

// ClassifiedError 分级后的错误
type ClassifiedError struct {
	store.ErrorLog
	Level     int       `json:"level"`
	ErrorInfo ErrorInfo `json:"error_info"`
}

// Poller 定时轮询 new-api 错误日志
type Poller struct {
	pgDB       *sqlx.DB
	sqliteDB   *sqlx.DB
	classifier *Classifier
	escalator  *Escalator
	alerter    *Alerter
	interval   time.Duration
	lastSeenID int
	mu         sync.RWMutex
	listeners  []chan ClassifiedError
	stopCh     chan struct{}
}

type PollerConfig struct {
	PGDB                       *sqlx.DB
	SQLiteDB                   *sqlx.DB
	Interval                   time.Duration
	FrequencyUpgradeWindow     time.Duration
	FrequencyUpgradeThreshold  int
}

func NewPoller(cfg PollerConfig) *Poller {
	classifier := NewClassifier(cfg.SQLiteDB)
	escalator := NewEscalator(cfg.FrequencyUpgradeWindow, cfg.FrequencyUpgradeThreshold)

	return &Poller{
		pgDB:       cfg.PGDB,
		sqliteDB:   cfg.SQLiteDB,
		classifier: classifier,
		escalator:  escalator,
		interval:   cfg.Interval,
		listeners:  make([]chan ClassifiedError, 0),
		stopCh:     make(chan struct{}),
	}
}

// Subscribe 注册一个 SSE 监听者
func (p *Poller) Subscribe() chan ClassifiedError {
	ch := make(chan ClassifiedError, 100)
	p.mu.Lock()
	p.listeners = append(p.listeners, ch)
	p.mu.Unlock()
	return ch
}

// Unsubscribe 移除监听者
func (p *Poller) Unsubscribe(ch chan ClassifiedError) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, l := range p.listeners {
		if l == ch {
			p.listeners = append(p.listeners[:i], p.listeners[i+1:]...)
			close(ch)
			return
		}
	}
}

// Start 启动轮询
func (p *Poller) Start() {
	// 初始化 lastSeenID：取当前最大 ID
	var maxID int
	p.pgDB.Get(&maxID, "SELECT COALESCE(MAX(id), 0) FROM logs WHERE type = 5")
	p.lastSeenID = maxID
	log.Printf("[monitor] poller started, last_seen_id=%d, interval=%s", maxID, p.interval)

	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			p.poll()
		case <-p.stopCh:
			log.Println("[monitor] poller stopped")
			return
		}
	}
}

func (p *Poller) Stop() {
	close(p.stopCh)
}

func (p *Poller) poll() {
	logs, err := store.FetchNewErrors(p.pgDB, p.lastSeenID)
	if err != nil {
		log.Printf("[monitor] poll error: %v", err)
		return
	}
	if len(logs) == 0 {
		return
	}

	for _, el := range logs {
		// 解析 other JSON
		info := parseErrorInfo(el)
		info.Message = el.Content

		// 分级
		level := p.classifier.Classify(&info)
		level = p.escalator.Check(el.ChannelID, level)

		ce := ClassifiedError{
			ErrorLog:  el,
			Level:     level,
			ErrorInfo: info,
		}

		// 推送给所有 SSE 监听者
		p.mu.RLock()
		for _, ch := range p.listeners {
			select {
			case ch <- ce:
			default:
				// 缓冲区满，跳过（避免阻塞轮询）
			}
		}
		p.mu.RUnlock()

		// 更新 lastSeenID
		if el.ID > p.lastSeenID {
			p.lastSeenID = el.ID
		}
	}

	log.Printf("[monitor] polled %d new errors, last_id=%d", len(logs), p.lastSeenID)
}

func parseErrorInfo(el store.ErrorLog) ErrorInfo {
	var info ErrorInfo
	if el.Other != "" {
		var m map[string]interface{}
		if err := json.Unmarshal([]byte(el.Other), &m); err == nil {
			if v, ok := m["error_code"].(string); ok {
				info.ErrorCode = v
			}
			if v, ok := m["error_type"].(string); ok {
				info.ErrorType = v
			}
			if v, ok := m["status_code"].(float64); ok {
				info.StatusCode = int(v)
			}
			if v, ok := m["channel_id"].(float64); ok {
				info.ChannelID = int(v)
			}
		}
	}
	return info
}
```

**Step 2: Commit**

```bash
git add internal/monitor/poller.go
git commit -m "feat(panel/monitor): poller with classify + escalate + fan-out"
```

---

### Task 10: 告警器集成（Alerter）

**Files:**
- Create: `panel/internal/monitor/alerter.go`

**Step 1: 实现告警器**

告警器串联值班判断 + 防骚扰 + 通知发送。

```go
// panel/internal/monitor/alerter.go
package monitor

import (
	"fmt"
	"log"
	"time"

	"github.com/QuantumNous/new-api-panel/internal/store"
	"github.com/jmoiron/sqlx"
)

type AlerterConfig struct {
	SQLiteDB         *sqlx.DB
	PGDB             *sqlx.DB // 读 new-api options
	ThrottleInterval time.Duration
	HourlyLimit      int
}

type Alerter struct {
	sqliteDB         *sqlx.DB
	duty             *DutyChecker
	notifier         *Notifier
	throttleInterval time.Duration
	hourlyLimit      int
}

func NewAlerter(cfg AlerterConfig) *Alerter {
	notifier := NewNotifier(cfg.PGDB)
	return &Alerter{
		sqliteDB:         cfg.SQLiteDB,
		duty:             NewDutyChecker(),
		notifier:         notifier,
		throttleInterval: cfg.ThrottleInterval,
		hourlyLimit:      cfg.HourlyLimit,
	}
}

// Process 处理一条分级后的错误，决定是否发送告警
func (a *Alerter) Process(ce ClassifiedError) {
	// 3 级不发通知
	if ce.Level == 3 {
		return
	}

	// 防骚扰检查
	throttleKey := fmt.Sprintf("%d:%s", ce.ChannelID, ce.ErrorInfo.ErrorCode)
	if a.isThrottled(throttleKey) {
		return
	}

	// 获取值班状态
	var cfg store.DutyConfig
	a.sqliteDB.Get(&cfg, "SELECT * FROM duty_config WHERE id = 1")
	onDuty := a.duty.IsOnDuty(&cfg, time.Now())

	// 根据级别和值班状态决定通知方式
	switch ce.Level {
	case 1:
		subject := fmt.Sprintf("[1级告警] 通道 %s 错误: %s", ce.ChannelName, ce.ErrorInfo.ErrorCode)
		content := fmt.Sprintf("通道: %s (ID:%d)\n模型: %s\n错误码: %s\n错误类型: %s\n状态码: %d\n内容: %s",
			ce.ChannelName, ce.ChannelID, ce.ModelName,
			ce.ErrorInfo.ErrorCode, ce.ErrorInfo.ErrorType,
			ce.ErrorInfo.StatusCode, ce.Content)

		// 有人值班：邮件；无人值班：邮件 + 短信（短信暂用邮件代替）
		if err := a.notifier.SendEmail(subject, content); err != nil {
			log.Printf("[alerter] send email failed: %v", err)
		}
		a.recordAlert(ce, "email")

	case 2:
		if !onDuty {
			subject := fmt.Sprintf("[2级告警] 通道 %s 异常: %s", ce.ChannelName, ce.ErrorInfo.ErrorCode)
			content := fmt.Sprintf("通道: %s (ID:%d)\n模型: %s\n错误码: %s\n状态码: %d",
				ce.ChannelName, ce.ChannelID, ce.ModelName,
				ce.ErrorInfo.ErrorCode, ce.ErrorInfo.StatusCode)
			if err := a.notifier.SendEmail(subject, content); err != nil {
				log.Printf("[alerter] send email failed: %v", err)
			}
			a.recordAlert(ce, "email")
		}
	}

	a.updateThrottle(throttleKey)
}

func (a *Alerter) isThrottled(key string) bool {
	var t store.AlertThrottle
	err := a.sqliteDB.Get(&t, "SELECT * FROM alert_throttle WHERE throttle_key = ?", key)
	if err != nil {
		return false
	}
	return time.Since(t.LastAlertAt) < a.throttleInterval
}

func (a *Alerter) updateThrottle(key string) {
	now := time.Now()
	a.sqliteDB.Exec(`INSERT INTO alert_throttle (throttle_key, last_alert_at, count_in_window, window_start)
		VALUES (?, ?, 1, ?)
		ON CONFLICT(throttle_key) DO UPDATE SET
			last_alert_at = ?,
			count_in_window = count_in_window + 1`,
		key, now, now, now)
}

func (a *Alerter) recordAlert(ce ClassifiedError, notifyType string) {
	a.sqliteDB.Exec(`INSERT INTO alert_history (log_id, channel_id, error_code, level, notify_type)
		VALUES (?, ?, ?, ?, ?)`,
		ce.ID, ce.ChannelID, ce.ErrorInfo.ErrorCode, ce.Level, notifyType)
}
```

**Step 2: 在 Poller 中集成 Alerter**

在 `poller.go` 的 `poll()` 方法中，推送给 SSE 监听者之后，添加：

```go
// 告警处理
if p.alerter != nil {
    p.alerter.Process(ce)
}
```

**Step 3: Commit**

```bash
git add internal/monitor/alerter.go
git commit -m "feat(panel/monitor): alerter with duty check + throttle + email notify"
```

---

### Task 11: SSE 推送 Handler

**Files:**
- Create: `panel/internal/handler/monitor.go`

**Step 1: 实现监控 API Handler**

```go
// panel/internal/handler/monitor.go
package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api-panel/internal/monitor"
	"github.com/QuantumNous/new-api-panel/internal/store"
	"github.com/gin-gonic/gin"
	"github.com/jmoiron/sqlx"
)

var (
	monitorPoller *monitor.Poller
	sqliteDB      *sqlx.DB
	pgDB          *sqlx.DB
)

// InitMonitor 初始化监控模块（在 main.go 中调用）
func InitMonitor(p *monitor.Poller, sqlite *sqlx.DB, pg *sqlx.DB) {
	monitorPoller = p
	sqliteDB = sqlite
	pgDB = pg
}

// MonitorSSE SSE 实时推送错误流
func MonitorSSE(c *gin.Context) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")

	ch := monitorPoller.Subscribe()
	defer monitorPoller.Unsubscribe(ch)

	for {
		select {
		case ce, ok := <-ch:
			if !ok {
				return
			}
			data, _ := json.Marshal(ce)
			fmt.Fprintf(c.Writer, "data: %s\n\n", data)
			c.Writer.Flush()
		case <-c.Request.Context().Done():
			return
		}
	}
}

// MonitorErrors 错误列表（分页 + 筛选）
func MonitorErrors(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "50"))
	level, _ := strconv.Atoi(c.DefaultQuery("level", "0"))
	channelID, _ := strconv.Atoi(c.DefaultQuery("channel_id", "0"))

	if page < 1 {
		page = 1
	}
	offset := (page - 1) * pageSize

	// 从 PG 查询错误日志
	query := `SELECT id, created_at, content, channel_id, model_name,
	                 token_name, username, "group", request_id, other
	          FROM logs WHERE type = 5`
	args := []interface{}{}
	argIdx := 1

	if channelID > 0 {
		query += fmt.Sprintf(" AND channel_id = $%d", argIdx)
		args = append(args, channelID)
		argIdx++
	}

	query += " ORDER BY id DESC"
	query += fmt.Sprintf(" LIMIT $%d OFFSET $%d", argIdx, argIdx+1)
	args = append(args, pageSize, offset)

	var logs []store.ErrorLog
	err := pgDB.Select(&logs, query, args...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 对每条日志做分级（用于前端展示）
	classifier := monitor.NewClassifier(sqliteDB)
	type classifiedLog struct {
		store.ErrorLog
		Level     int              `json:"level"`
		ErrorInfo monitor.ErrorInfo `json:"error_info"`
	}
	result := make([]classifiedLog, 0, len(logs))
	for _, el := range logs {
		info := monitor.ParseErrorInfo(el)
		info.Message = el.Content
		lvl := classifier.Classify(&info)
		// 按 level 筛选
		if level > 0 && lvl != level {
			continue
		}
		result = append(result, classifiedLog{ErrorLog: el, Level: lvl, ErrorInfo: info})
	}

	c.JSON(http.StatusOK, gin.H{"data": result})
}

// MonitorStats 统计概览
func MonitorStats(c *gin.Context) {
	// 近 1 小时各级别计数
	oneHourAgo := time.Now().Unix() - 3600
	var logs []store.ErrorLog
	pgDB.Select(&logs,
		`SELECT id, content, channel_id, other FROM logs
		 WHERE type = 5 AND created_at > $1`, oneHourAgo)

	classifier := monitor.NewClassifier(sqliteDB)
	counts := map[int]int{1: 0, 2: 0, 3: 0}
	for _, el := range logs {
		info := monitor.ParseErrorInfo(el)
		info.Message = el.Content
		lvl := classifier.Classify(&info)
		counts[lvl]++
	}

	// 近 24 小时趋势（按小时聚合）
	dayAgo := time.Now().Unix() - 86400
	var allLogs []store.ErrorLog
	pgDB.Select(&allLogs,
		`SELECT id, created_at, content, channel_id, other FROM logs
		 WHERE type = 5 AND created_at > $1
		 ORDER BY created_at ASC`, dayAgo)

	type HourBucket struct {
		Hour   string `json:"hour"`
		Level1 int    `json:"level1"`
		Level2 int    `json:"level2"`
		Level3 int    `json:"level3"`
	}
	buckets := make(map[string]*HourBucket)
	for _, el := range allLogs {
		info := monitor.ParseErrorInfo(el)
		info.Message = el.Content
		lvl := classifier.Classify(&info)
		hour := time.Unix(el.CreatedAt, 0).Format("15:00")
		b, ok := buckets[hour]
		if !ok {
			b = &HourBucket{Hour: hour}
			buckets[hour] = b
		}
		switch lvl {
		case 1:
			b.Level1++
		case 2:
			b.Level2++
		case 3:
			b.Level3++
		}
	}

	trend := make([]HourBucket, 0, len(buckets))
	for _, b := range buckets {
		trend = append(trend, *b)
	}

	c.JSON(http.StatusOK, gin.H{
		"counts": counts,
		"trend":  trend,
	})
}

// --- 值班 API ---

func GetDutyConfig(c *gin.Context) {
	var cfg store.DutyConfig
	sqliteDB.Get(&cfg, "SELECT * FROM duty_config WHERE id = 1")
	duty := monitor.NewDutyChecker()
	c.JSON(http.StatusOK, gin.H{
		"config":  cfg,
		"on_duty": duty.IsOnDuty(&cfg, time.Now()),
	})
}

func UpdateDutyConfig(c *gin.Context) {
	var req struct {
		WorkStart string `json:"work_start"`
		WorkEnd   string `json:"work_end"`
		WorkDays  string `json:"work_days"`
		Timezone  string `json:"timezone"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	sqliteDB.Exec(`UPDATE duty_config SET work_start=?, work_end=?, work_days=?, timezone=?, updated_at=CURRENT_TIMESTAMP WHERE id=1`,
		req.WorkStart, req.WorkEnd, req.WorkDays, req.Timezone)
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func OverrideDuty(c *gin.Context) {
	var req struct {
		Override int `json:"override"` // 0=取消, 1=强制有人, 2=强制无人
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	sqliteDB.Exec("UPDATE duty_config SET manual_override=?, updated_at=CURRENT_TIMESTAMP WHERE id=1", req.Override)
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// --- 告警规则 API ---

func GetAlertRules(c *gin.Context) {
	var rules []store.AlertRule
	sqliteDB.Select(&rules, "SELECT * FROM alert_rules ORDER BY level ASC, id ASC")
	c.JSON(http.StatusOK, gin.H{"data": rules})
}

func CreateAlertRule(c *gin.Context) {
	var rule store.AlertRule
	if err := c.ShouldBindJSON(&rule); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	result, err := sqliteDB.Exec(`INSERT INTO alert_rules (error_code, error_type, status_code, keyword, level, enabled)
		VALUES (?, ?, ?, ?, ?, ?)`,
		rule.ErrorCode, rule.ErrorType, rule.StatusCode, rule.Keyword, rule.Level, rule.Enabled)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	id, _ := result.LastInsertId()
	rule.ID = id
	c.JSON(http.StatusOK, gin.H{"data": rule})
}

func UpdateAlertRule(c *gin.Context) {
	id := c.Param("id")
	var rule store.AlertRule
	if err := c.ShouldBindJSON(&rule); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	sqliteDB.Exec(`UPDATE alert_rules SET error_code=?, error_type=?, status_code=?, keyword=?, level=?, enabled=?, updated_at=CURRENT_TIMESTAMP WHERE id=?`,
		rule.ErrorCode, rule.ErrorType, rule.StatusCode, rule.Keyword, rule.Level, rule.Enabled, id)
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func DeleteAlertRule(c *gin.Context) {
	id := c.Param("id")
	sqliteDB.Exec("DELETE FROM alert_rules WHERE id=?", id)
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func GetAlertHistory(c *gin.Context) {
	var history []store.AlertHistory
	sqliteDB.Select(&history, "SELECT * FROM alert_history ORDER BY id DESC LIMIT 100")
	c.JSON(http.StatusOK, gin.H{"data": history})
}
```

> 注意：`ParseErrorInfo` 需要从 `poller.go` 中导出（首字母大写）。

**Step 2: Commit**

```bash
git add internal/handler/monitor.go
git commit -m "feat(panel/monitor): handler layer — SSE, errors, stats, duty, rules APIs"
```

---

### Task 12: main.go 路由集成

**Files:**
- Modify: `panel/main.go`

**Step 1: 在 main.go 中初始化监控模块并注册路由**

在 `auth.InitAdmin(hash)` 之后、`r := gin.Default()` 之前，添加初始化逻辑：

```go
import (
	// 新增 imports
	"github.com/QuantumNous/new-api-panel/internal/monitor"
	"github.com/QuantumNous/new-api-panel/internal/store"
	"time"
)

// --- 监控模块初始化 ---
var monitorEnabled bool

newAPIDBDSN := os.Getenv("NEWAPI_DB_DSN")
if newAPIDBDSN != "" {
	monitorEnabled = true

	// SQLite
	sqlitePath := os.Getenv("MONITOR_SQLITE_PATH")
	if sqlitePath == "" {
		sqlitePath = "/data/monitor.db"
	}
	sqliteDB, err := store.InitSQLite(sqlitePath)
	if err != nil {
		log.Fatal("failed to init monitor SQLite:", err)
	}

	// PG 只读连接
	pgDB, err := store.InitPG(newAPIDBDSN)
	if err != nil {
		log.Fatal("failed to connect new-api PG:", err)
	}

	// 轮询间隔
	pollInterval := 30 * time.Second
	if v := os.Getenv("MONITOR_POLL_INTERVAL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			pollInterval = d
		}
	}

	// 频率升级配置
	freqWindow := 5 * time.Minute
	freqThreshold := 10
	if v := os.Getenv("FREQUENCY_UPGRADE_WINDOW"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			freqWindow = d
		}
	}
	if v := os.Getenv("FREQUENCY_UPGRADE_THRESHOLD"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			freqThreshold = n
		}
	}

	// 防骚扰配置
	throttleInterval := 5 * time.Minute
	hourlyLimit := 10
	if v := os.Getenv("ALERT_THROTTLE_INTERVAL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			throttleInterval = d
		}
	}
	if v := os.Getenv("ALERT_HOURLY_LIMIT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			hourlyLimit = n
		}
	}

	poller := monitor.NewPoller(monitor.PollerConfig{
		PGDB:                      pgDB,
		SQLiteDB:                  sqliteDB,
		Interval:                  pollInterval,
		FrequencyUpgradeWindow:    freqWindow,
		FrequencyUpgradeThreshold: freqThreshold,
	})

	alerter := monitor.NewAlerter(monitor.AlerterConfig{
		SQLiteDB:         sqliteDB,
		PGDB:             pgDB,
		ThrottleInterval: throttleInterval,
		HourlyLimit:      hourlyLimit,
	})
	poller.SetAlerter(alerter)

	handler.InitMonitor(poller, sqliteDB, pgDB)
	go poller.Start()

	log.Println("Monitor module enabled")
} else {
	log.Println("NEWAPI_DB_DSN not set, monitor module disabled")
}
```

在认证路由组中添加监控路由：

```go
// 监控（仅当 NEWAPI_DB_DSN 配置时启用）
if monitorEnabled {
	api.GET("/monitor/errors", handler.MonitorErrors)
	api.GET("/monitor/stats", handler.MonitorStats)
	api.GET("/monitor/sse", handler.MonitorSSE)

	api.GET("/monitor/duty", handler.GetDutyConfig)
	api.PUT("/monitor/duty", handler.UpdateDutyConfig)
	api.POST("/monitor/duty/override", handler.OverrideDuty)

	api.GET("/monitor/rules", handler.GetAlertRules)
	api.POST("/monitor/rules", handler.CreateAlertRule)
	api.PUT("/monitor/rules/:id", handler.UpdateAlertRule)
	api.DELETE("/monitor/rules/:id", handler.DeleteAlertRule)

	api.GET("/monitor/alerts", handler.GetAlertHistory)
}
```

**Step 2: 编译验证**

Run: `cd panel && go build -o /dev/null .`
Expected: 编译成功

**Step 3: Commit**

```bash
git add main.go
git commit -m "feat(panel): integrate monitor module into main.go with env config"
```

---

## Phase 5: 前端 — 监控大盘

### Task 13: 安装前端依赖

**Files:**
- Modify: `panel/web/package.json`

**Step 1: 安装 VChart**

```bash
cd panel/web
bun add @visactor/vchart @visactor/react-vchart
```

> VChart 是 Semi Design 生态的图表库，与项目 UI 风格一致。

**Step 2: Commit**

```bash
git add package.json bun.lockb
git commit -m "chore(panel/web): add @visactor/vchart for monitor charts"
```

---

### Task 14: SSE Hook

**Files:**
- Create: `panel/web/src/hooks/useMonitorSSE.ts`

**Step 1: 实现 SSE 连接 Hook**

```tsx
// panel/web/src/hooks/useMonitorSSE.ts
import { useEffect, useRef, useCallback, useState } from 'react'

export interface ClassifiedError {
  id: number
  created_at: number
  content: string
  channel_id: number
  channel_name: string
  model_name: string
  token_name: string
  username: string
  group: string
  request_id: string
  level: number
  error_info: {
    error_code: string
    error_type: string
    status_code: number
    channel_id: number
  }
}

export function useMonitorSSE(enabled: boolean) {
  const [errors, setErrors] = useState<ClassifiedError[]>([])
  const [connected, setConnected] = useState(false)
  const esRef = useRef<EventSource | null>(null)

  const connect = useCallback(() => {
    if (esRef.current) esRef.current.close()

    const es = new EventSource('/api/monitor/sse')
    esRef.current = es

    es.onopen = () => setConnected(true)

    es.onmessage = (e) => {
      try {
        const err: ClassifiedError = JSON.parse(e.data)
        setErrors(prev => [err, ...prev].slice(0, 500)) // 保留最近 500 条
      } catch {
        // 忽略解析失败
      }
    }

    es.onerror = () => {
      setConnected(false)
      es.close()
      // 3 秒后重连
      setTimeout(() => {
        if (enabled) connect()
      }, 3000)
    }
  }, [enabled])

  useEffect(() => {
    if (enabled) {
      connect()
    }
    return () => {
      esRef.current?.close()
      esRef.current = null
    }
  }, [enabled, connect])

  const clearErrors = useCallback(() => setErrors([]), [])

  return { errors, connected, clearErrors }
}
```

**Step 2: Commit**

```bash
git add src/hooks/useMonitorSSE.ts
git commit -m "feat(panel/web): SSE hook for real-time monitor errors"
```

---

### Task 15: 监控大盘页面

**Files:**
- Create: `panel/web/src/pages/Monitor.tsx`

**Step 1: 实现监控大盘主页面**

```tsx
// panel/web/src/pages/Monitor.tsx
import { useEffect, useState, useCallback, useRef } from 'react'
import { Card, Table, Tag, Select, Typography, Switch, Button, Notification } from '@douyinfe/semi-ui'
import { IconBell, IconBellStroked } from '@douyinfe/semi-icons'
import axios from 'axios'
import { useMonitorSSE, ClassifiedError } from '../hooks/useMonitorSSE'
import { useInterval } from '../hooks/useInterval'

const LEVEL_CONFIG: Record<number, { color: string; text: string }> = {
  1: { color: 'red', text: '1级' },
  2: { color: 'orange', text: '2级' },
  3: { color: 'grey', text: '3级' },
}

interface Stats {
  level1: number
  level2: number
  level3: number
  trend: { time: string; level1: number; level2: number; level3: number }[]
}

interface DutyStatus {
  on_duty: boolean
  manual_override: number
  work_start: string
  work_end: string
}

export default function Monitor() {
  const [stats, setStats] = useState<Stats | null>(null)
  const [duty, setDuty] = useState<DutyStatus | null>(null)
  const [levelFilter, setLevelFilter] = useState<number | ''>('')
  const [channelFilter, setChannelFilter] = useState('')
  const [soundEnabled, setSoundEnabled] = useState(true)
  const audioRef = useRef<HTMLAudioElement | null>(null)

  const { errors, connected } = useMonitorSSE(true)

  // 拉取统计数据
  const fetchStats = useCallback(async () => {
    try {
      const res = await axios.get('/api/monitor/stats')
      setStats(res.data.data)
    } catch { /* 静默 */ }
  }, [])

  // 拉取值班状态
  const fetchDuty = useCallback(async () => {
    try {
      const res = await axios.get('/api/monitor/duty')
      setDuty(res.data.data)
    } catch { /* 静默 */ }
  }, [])

  useEffect(() => {
    fetchStats()
    fetchDuty()
  }, [fetchStats, fetchDuty])

  // 每 30 秒刷新统计
  useInterval(() => fetchStats(), 30000)

  // 1 级错误声音 + 浏览器通知
  useEffect(() => {
    if (errors.length === 0) return
    const latest = errors[0]
    if (latest.level === 1) {
      if (soundEnabled && audioRef.current) {
        audioRef.current.play().catch(() => {})
      }
      if (Notification.requestPermission) {
        new window.Notification('1级告警', {
          body: `通道 ${latest.channel_name}: ${latest.error_info.error_code}`,
        })
      }
    }
  }, [errors.length])

  // 切换值班状态
  const toggleDuty = async () => {
    if (!duty) return
    const next = duty.manual_override === 1 ? 2 : 1
    await axios.post('/api/monitor/duty/override', { manual_override: next })
    fetchDuty()
  }

  // 筛选
  const filtered = errors.filter(e => {
    if (levelFilter && e.level !== levelFilter) return false
    if (channelFilter && !e.channel_name?.includes(channelFilter)) return false
    return true
  })

  const columns = [
    {
      title: '时间',
      dataIndex: 'created_at',
      key: 'time',
      width: 100,
      render: (v: number) => new Date(v * 1000).toLocaleTimeString(),
    },
    {
      title: '级别',
      dataIndex: 'level',
      key: 'level',
      width: 70,
      render: (v: number) => {
        const cfg = LEVEL_CONFIG[v] || LEVEL_CONFIG[3]
        return <Tag color={cfg.color} size="small">{cfg.text}</Tag>
      },
    },
    {
      title: '错误码',
      dataIndex: 'error_info',
      key: 'error_code',
      width: 200,
      render: (_: unknown, r: ClassifiedError) =>
        <Typography.Text copyable size="small" style={{ fontFamily: 'monospace' }}>
          {r.error_info.error_code || '-'}
        </Typography.Text>,
    },
    {
      title: '通道',
      dataIndex: 'channel_name',
      key: 'channel',
      width: 150,
      render: (v: string) => v || '-',
    },
    {
      title: '模型',
      dataIndex: 'model_name',
      key: 'model',
      width: 150,
    },
    {
      title: '错误摘要',
      dataIndex: 'content',
      key: 'content',
      render: (v: string) =>
        <Typography.Text ellipsis={{ showTooltip: true }} style={{ maxWidth: 400 }}>
          {v}
        </Typography.Text>,
    },
  ]

  const expandedRowRender = (record?: ClassifiedError) => {
    if (!record) return null
    return (
      <div style={{ padding: 12, background: '#f9f9f9', fontFamily: 'monospace', fontSize: 12 }}>
        <p>Request ID: {record.request_id}</p>
        <p>Error Type: {record.error_info.error_type}</p>
        <p>Status Code: {record.error_info.status_code}</p>
        <p>Channel ID: {record.channel_id}</p>
        <p>User: {record.username} / Token: {record.token_name}</p>
        <p>Content: {record.content}</p>
      </div>
    )
  }

  return (
    <div>
      {/* 告警音频 */}
      <audio ref={audioRef} src="/alert.mp3" preload="auto" />

      {/* 顶部：值班状态 + 告警控制 */}
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 16 }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
          <h2 style={{ margin: 0 }}>错误监控</h2>
          <Tag color={connected ? 'green' : 'red'} size="small">
            {connected ? 'SSE 已连接' : 'SSE 断开'}
          </Tag>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: 16 }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <div style={{
              width: 10, height: 10, borderRadius: '50%',
              background: duty?.on_duty ? '#00b42a' : '#f53f3f',
            }} />
            <Typography.Text size="small">
              {duty?.on_duty ? '有人值班' : '无人值班'}
            </Typography.Text>
            <Button size="small" onClick={toggleDuty}>
              {duty?.manual_override === 1 ? '切为无人' : '切为有人'}
            </Button>
          </div>
          <Button
            icon={soundEnabled ? <IconBell /> : <IconBellStroked />}
            size="small"
            onClick={() => setSoundEnabled(!soundEnabled)}
          >
            {soundEnabled ? '静音' : '开启声音'}
          </Button>
        </div>
      </div>

      {/* 统计卡片 */}
      <div style={{ display: 'flex', gap: 16, marginBottom: 16 }}>
        {[
          { label: '1级错误', count: stats?.level1 ?? 0, color: '#f53f3f' },
          { label: '2级错误', count: stats?.level2 ?? 0, color: '#ff7d00' },
          { label: '3级错误', count: stats?.level3 ?? 0, color: '#86909c' },
        ].map(item => (
          <Card key={item.label} style={{ flex: 1, textAlign: 'center' }}>
            <Typography.Text type="tertiary" size="small">{item.label}（近1小时）</Typography.Text>
            <div style={{ fontSize: 32, fontWeight: 'bold', color: item.color }}>{item.count}</div>
          </Card>
        ))}
      </div>

      {/* 筛选栏 */}
      <Card style={{ marginBottom: 16 }}>
        <div style={{ display: 'flex', gap: 16, alignItems: 'center' }}>
          <Select
            placeholder="级别筛选"
            value={levelFilter}
            onChange={v => setLevelFilter(v as number | '')}
            style={{ width: 120 }}
            size="small"
            allowClear
          >
            <Select.Option value={1}>1级</Select.Option>
            <Select.Option value={2}>2级</Select.Option>
            <Select.Option value={3}>3级</Select.Option>
          </Select>
          <Select
            placeholder="通道筛选"
            value={channelFilter}
            onChange={v => setChannelFilter(v as string)}
            style={{ width: 200 }}
            size="small"
            allowClear
            filter
          >
            {[...new Set(errors.map(e => e.channel_name).filter(Boolean))].map(ch => (
              <Select.Option key={ch} value={ch}>{ch}</Select.Option>
            ))}
          </Select>
          <Typography.Text type="tertiary" size="small">
            共 {filtered.length} 条
          </Typography.Text>
        </div>
      </Card>

      {/* 错误列表 */}
      <Card>
        <Table
          dataSource={filtered}
          columns={columns}
          rowKey="id"
          pagination={{ pageSize: 50 }}
          expandedRowRender={expandedRowRender}
          size="small"
        />
      </Card>
    </div>
  )
}
```

**Step 2: Commit**

```bash
git add src/pages/Monitor.tsx
git commit -m "feat(panel/web): Monitor dashboard page with SSE + stats + filters"
```

---

### Task 16: 告警配置页面

**Files:**
- Create: `panel/web/src/pages/AlertConfig.tsx`

**Step 1: 实现告警配置页面**

```tsx
// panel/web/src/pages/AlertConfig.tsx
import { useEffect, useState } from 'react'
import { Card, Table, Button, Modal, Form, InputNumber, Input, Select, Switch, Toast, Typography, TimePicker } from '@douyinfe/semi-ui'
import axios from 'axios'

interface AlertRule {
  id: number
  error_code: string
  error_type: string
  status_code: number
  keyword: string
  level: number
  enabled: number
}

interface DutyConfig {
  manual_override: number
  work_start: string
  work_end: string
  work_days: string
  timezone: string
}

export default function AlertConfig() {
  const [rules, setRules] = useState<AlertRule[]>([])
  const [duty, setDuty] = useState<DutyConfig | null>(null)
  const [showRuleModal, setShowRuleModal] = useState(false)
  const [editingRule, setEditingRule] = useState<AlertRule | null>(null)

  const fetchRules = async () => {
    const res = await axios.get('/api/monitor/rules')
    setRules(res.data.data || [])
  }

  const fetchDuty = async () => {
    const res = await axios.get('/api/monitor/duty')
    setDuty(res.data.data)
  }

  useEffect(() => {
    fetchRules()
    fetchDuty()
  }, [])

  const handleSaveRule = async (values: Partial<AlertRule>) => {
    if (editingRule) {
      await axios.put(`/api/monitor/rules/${editingRule.id}`, values)
    } else {
      await axios.post('/api/monitor/rules', values)
    }
    Toast.success('保存成功')
    setShowRuleModal(false)
    setEditingRule(null)
    fetchRules()
  }

  const handleDeleteRule = async (id: number) => {
    Modal.confirm({
      title: '确认删除',
      content: '删除后不可恢复',
      onOk: async () => {
        await axios.delete(`/api/monitor/rules/${id}`)
        Toast.success('已删除')
        fetchRules()
      },
    })
  }

  const handleSaveDuty = async (values: Partial<DutyConfig>) => {
    await axios.put('/api/monitor/duty', values)
    Toast.success('值班配置已更新')
    fetchDuty()
  }

  const ruleColumns = [
    { title: '错误码', dataIndex: 'error_code', key: 'error_code' },
    { title: '错误类型', dataIndex: 'error_type', key: 'error_type' },
    { title: '状态码', dataIndex: 'status_code', key: 'status_code', render: (v: number) => v || '-' },
    { title: '关键词', dataIndex: 'keyword', key: 'keyword', render: (v: string) => v || '-' },
    {
      title: '级别',
      dataIndex: 'level',
      key: 'level',
      render: (v: number) => {
        const colors: Record<number, string> = { 1: 'red', 2: 'orange', 3: 'grey' }
        return <span style={{ color: colors[v] }}>{v}级</span>
      },
    },
    {
      title: '启用',
      dataIndex: 'enabled',
      key: 'enabled',
      render: (v: number, r: AlertRule) => (
        <Switch
          checked={v === 1}
          size="small"
          onChange={async (checked) => {
            await axios.put(`/api/monitor/rules/${r.id}`, { enabled: checked ? 1 : 0 })
            fetchRules()
          }}
        />
      ),
    },
    {
      title: '操作',
      key: 'action',
      render: (_: unknown, r: AlertRule) => (
        <div style={{ display: 'flex', gap: 8 }}>
          <Button size="small" onClick={() => { setEditingRule(r); setShowRuleModal(true) }}>编辑</Button>
          <Button size="small" type="danger" onClick={() => handleDeleteRule(r.id)}>删除</Button>
        </div>
      ),
    },
  ]

  return (
    <div>
      <h2>告警配置</h2>

      {/* 值班时间配置 */}
      <Card title="值班时间" style={{ marginBottom: 16 }}>
        {duty && (
          <Form initValues={duty} onSubmit={handleSaveDuty} layout="horizontal">
            <Form.Input field="work_start" label="开始时间" style={{ width: 120 }} />
            <Form.Input field="work_end" label="结束时间" style={{ width: 120 }} />
            <Form.Input field="work_days" label="工作日" placeholder="1,2,3,4,5" style={{ width: 200 }} />
            <Form.Input field="timezone" label="时区" style={{ width: 200 }} />
            <Button htmlType="submit" type="primary">保存</Button>
          </Form>
        )}
      </Card>

      {/* 分级规则 */}
      <Card
        title="自定义分级规则"
        headerExtraContent={
          <Button size="small" type="primary" onClick={() => { setEditingRule(null); setShowRuleModal(true) }}>
            新增规则
          </Button>
        }
      >
        <Table dataSource={rules} columns={ruleColumns} rowKey="id" pagination={false} size="small" />
      </Card>

      {/* 规则编辑弹窗 */}
      <Modal
        title={editingRule ? '编辑规则' : '新增规则'}
        visible={showRuleModal}
        onCancel={() => { setShowRuleModal(false); setEditingRule(null) }}
        footer={null}
      >
        <Form initValues={editingRule || { level: 3, enabled: 1 }} onSubmit={handleSaveRule}>
          <Form.Input field="error_code" label="错误码" />
          <Form.Input field="error_type" label="错误类型" />
          <Form.InputNumber field="status_code" label="状态码" />
          <Form.Input field="keyword" label="关键词" />
          <Form.Select field="level" label="级别">
            <Form.Select.Option value={1}>1级（紧急）</Form.Select.Option>
            <Form.Select.Option value={2}>2级（关注）</Form.Select.Option>
            <Form.Select.Option value={3}>3级（低优先级）</Form.Select.Option>
          </Form.Select>
          <Button htmlType="submit" type="primary" style={{ marginTop: 16 }}>保存</Button>
        </Form>
      </Modal>
    </div>
  )
}
```

**Step 2: Commit**

```bash
git add src/pages/AlertConfig.tsx
git commit -m "feat(panel/web): AlertConfig page with rule CRUD + duty settings"
```

---

### Task 17: 路由注册 + 导航菜单

**Files:**
- Modify: `panel/web/src/App.tsx`

**Step 1: 添加监控页面路由和导航**

在 `App.tsx` 中：

1. 顶部添加 import：
```tsx
import Monitor from './pages/Monitor'
import AlertConfig from './pages/AlertConfig'
```

2. Nav items 数组中添加：
```tsx
{ itemKey: '/monitor', text: '错误监控', icon: <IconBell /> },
{ itemKey: '/alert-config', text: '告警配置', icon: <IconSetting /> },
```

3. Routes 中添加：
```tsx
<Route path="/monitor" element={<Monitor />} />
<Route path="/alert-config" element={<AlertConfig />} />
```

4. 顶部 import 添加图标：
```tsx
import { IconDesktop, IconServer, IconUpload, IconFile, IconPulse, IconExit, IconBell, IconSetting } from '@douyinfe/semi-icons'
```

**Step 2: 编译验证**

Run: `cd panel/web && bun run build`
Expected: 编译成功

**Step 3: Commit**

```bash
git add src/App.tsx
git commit -m "feat(panel/web): add Monitor and AlertConfig routes to navigation"
```

---

## Phase 6: 收尾

### Task 18: 告警音频文件

**Files:**
- Create: `panel/web/public/alert.mp3`

**Step 1: 生成简单告警音**

使用一个简短的 beep 音频文件。可以从网上下载一个免费的 alert sound，或用 ffmpeg 生成：

```bash
# 生成一个 0.5 秒的 800Hz beep
ffmpeg -f lavfi -i "sine=frequency=800:duration=0.5" -ac 1 -ar 22050 panel/web/public/alert.mp3
```

> 如果没有 ffmpeg，可以手动放一个小的 mp3 文件到 `panel/web/public/alert.mp3`。

**Step 2: Commit**

```bash
git add web/public/alert.mp3
git commit -m "chore(panel/web): add alert sound for level-1 errors"
```

---

### Task 19: Dockerfile 更新

**Files:**
- Modify: `panel/Dockerfile`

**Step 1: 添加 SQLite 数据卷**

在 Dockerfile 中确保：
- 构建阶段无需改动（纯 Go，modernc.org/sqlite 不需要 CGO）
- 运行阶段添加数据目录：

```dockerfile
# 在运行阶段添加
RUN mkdir -p /data
VOLUME ["/data"]
```

**Step 2: 更新 K8s 部署配置**

在 `deploy/k3s/panel.yaml` 中添加：
- 环境变量 `NEWAPI_DB_DSN`、`MONITOR_SQLITE_PATH`
- PVC 挂载 `/data` 目录

**Step 3: Commit**

```bash
git add Dockerfile deploy/k3s/panel.yaml
git commit -m "chore(panel): add SQLite volume and monitor env vars to deployment"
```

---

### Task 20: 全量编译 + 集成测试

**Step 1: 后端编译**

Run: `cd panel && go build -o panel-linux .`
Expected: 编译成功

**Step 2: 前端编译**

Run: `cd panel/web && bun run build`
Expected: 编译成功

**Step 3: 运行所有测试**

Run: `cd panel && go test ./... -v`
Expected: 所有测试通过

**Step 4: 最终 Commit**

```bash
git add -A
git commit -m "feat(panel): error monitor dashboard — complete implementation"
```
