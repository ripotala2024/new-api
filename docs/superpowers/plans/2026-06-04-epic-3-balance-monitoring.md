# Epic 3: 渠道余额监控实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 实现上游 new-api 站点的用户配额监控，每小时自动轮询余额，按三态阈值分类（充足/预警/不足），状态跳变时触发告警。

**Architecture:** 
- 独立的 upstream_station 表管理上游站点配置
- providerclient 按站点类型路由余额查询（V1 支持 new-api）
- balancepoll cron 每小时轮询所有 enabled 站点，写入 balance_history
- 状态评估逻辑根据 balance_threshold 三态阈值判定
- 告警触发检测状态跳变和长期停留

**Tech Stack:**
- 后端：Go 1.25, Gin, GORM, gocron/v2
- 数据库：SQLite（ops-site 自有库）
- 前端：React 19, TanStack Router/Query, Tailwind CSS

**Dependencies:**
- Story 0.4 - secret_store（存储 user token）
- Story 0.5 - cron 调度框架
- Story 0.7 - 告警通道分发器

---

## File Structure

### Backend Files

**Database Models:**
- `ops-site/internal/repo/opsdb/upstream_station.go` - upstream_station 表 GORM model
- `ops-site/internal/repo/opsdb/balance_threshold.go` - balance_threshold 表 GORM model
- `ops-site/internal/repo/opsdb/balance_history.go` - balance_history 表 GORM model（已存在，需调整）

**Provider Client:**
- `ops-site/internal/upstream/providerclient/types.go` - BalanceResult 类型定义
- `ops-site/internal/upstream/providerclient/client.go` - ProviderClient 主结构
- `ops-site/internal/upstream/providerclient/new_api.go` - new-api 类型实现
- `ops-site/internal/upstream/providerclient/errors.go` - 错误分类

**Balance Poll Service:**
- `ops-site/internal/service/balancepoll/poller.go` - 轮询主逻辑
- `ops-site/internal/service/balancepoll/evaluator.go` - 状态评估
- `ops-site/internal/service/balancepoll/alerter_integration.go` - 告警触发

**HTTP Handlers:**
- `ops-site/internal/handler/balance/list.go` - GET /api/v1/balance/stations
- `ops-site/internal/handler/balance/update_threshold.go` - PUT /api/v1/balance/threshold/:id

**Tests:**
- `ops-site/internal/upstream/providerclient/new_api_test.go`
- `ops-site/internal/service/balancepoll/poller_test.go`
- `ops-site/internal/service/balancepoll/evaluator_test.go`

### Frontend Files

**Features:**
- `ops-site/web/src/features/balance/BalancePage.tsx` - 主页面
- `ops-site/web/src/features/balance/StationCard.tsx` - 站点卡片组件
- `ops-site/web/src/features/balance/ThresholdEditModal.tsx` - 阈值编辑对话框
- `ops-site/web/src/features/balance/balance.css` - 样式

**API Client:**
- `ops-site/web/src/api/balanceApi.ts` - 余额相关 API 封装

**Routing:**
- `ops-site/web/src/routes/balance.tsx` - 路由注册

---

## Phase 1: Story 3.1 - 余额轮询基础设施

### Task 1: 创建 upstream_station 表 GORM model

**Files:**
- Create: `ops-site/internal/repo/opsdb/upstream_station.go`

- [ ] **Step 1: 创建 upstream_station.go 文件并定义结构**

```go
package opsdb

import "time"

type UpstreamStation struct {
	ID           int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	Name         string    `json:"name" gorm:"not null;uniqueIndex"`
	Type         string    `json:"type" gorm:"not null"` // new-api | sub2api | custom
	BaseURL      string    `json:"base_url" gorm:"not null"`
	UserTokenRef string    `json:"user_token_ref" gorm:"not null"`
	Enabled      bool      `json:"enabled" gorm:"not null;default:true"`
	CreatedAt    time.Time `json:"created_at" gorm:"not null;autoCreateTime"`
	UpdatedAt    time.Time `json:"updated_at" gorm:"not null;autoUpdateTime"`
}

func (UpstreamStation) TableName() string {
	return "upstream_station"
}
```

- [ ] **Step 2: 编译验证**

```bash
cd ops-site
go build ./internal/repo/opsdb/...
```

Expected: 编译成功，无错误

- [ ] **Step 3: Commit**

```bash
git add internal/repo/opsdb/upstream_station.go
git commit -m "feat(opsdb): add upstream_station table model

Story 3.1: 上游站点配置表，记录站点类型、URL、token 引用

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 2: 创建 balance_threshold 表 GORM model

**Files:**
- Create: `ops-site/internal/repo/opsdb/balance_threshold.go`

- [ ] **Step 1: 创建 balance_threshold.go 文件并定义结构**

```go
package opsdb

import "time"

type BalanceThreshold struct {
	ID            int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	StationID     int64     `json:"station_id" gorm:"not null;uniqueIndex"`
	SufficientMin float64   `json:"sufficient_min" gorm:"not null"`
	WarningMin    float64   `json:"warning_min" gorm:"not null"`
	CreatedAt     time.Time `json:"created_at" gorm:"not null;autoCreateTime"`
	UpdatedAt     time.Time `json:"updated_at" gorm:"not null;autoUpdateTime"`
}

func (BalanceThreshold) TableName() string {
	return "balance_threshold"
}
```

- [ ] **Step 2: 编译验证**

```bash
cd ops-site
go build ./internal/repo/opsdb/...
```

Expected: 编译成功

- [ ] **Step 3: Commit**

```bash
git add internal/repo/opsdb/balance_threshold.go
git commit -m "feat(opsdb): add balance_threshold table model

Story 3.2: 三态阈值配置表

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 3: 调整 balance_history 表 GORM model

**Files:**
- Modify: `ops-site/internal/repo/opsdb/balance_history.go`

- [ ] **Step 1: 读取现有 balance_history.go**

```bash
cat ops-site/internal/repo/opsdb/balance_history.go
```

- [ ] **Step 2: 调整字段定义（改为 station_id + 新增字段）**

```go
package opsdb

import (
	"database/sql"
	"time"
)

type BalanceHistory struct {
	ID         int64              `json:"id" gorm:"primaryKey;autoIncrement"`
	StationID  int64              `json:"station_id" gorm:"not null;index:idx_balance_history_station_ts"`
	Ts         time.Time          `json:"ts" gorm:"not null;index:idx_balance_history_station_ts"`
	Quota      sql.NullFloat64    `json:"quota"`
	UsedQuota  sql.NullFloat64    `json:"used_quota"`
	Balance    sql.NullFloat64    `json:"balance"`
	Currency   sql.NullString     `json:"currency"`
	Status     sql.NullString     `json:"status"` // sufficient | warning | insufficient
	Source     string             `json:"source" gorm:"not null"` // cron | manual
	ErrorMsg   sql.NullString     `json:"error_msg"`
	CreatedAt  time.Time          `json:"created_at" gorm:"not null;autoCreateTime"`
}

func (BalanceHistory) TableName() string {
	return "balance_history"
}
```

- [ ] **Step 3: 编译验证**

```bash
cd ops-site
go build ./internal/repo/opsdb/...
```

Expected: 编译成功

- [ ] **Step 4: Commit**

```bash
git add internal/repo/opsdb/balance_history.go
git commit -m "refactor(opsdb): adjust balance_history for station_id

Story 3.1: 改为关联 upstream_station，新增 quota/used_quota/status

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 4: 实现 providerclient 类型定义和错误分类

**Files:**
- Create: `ops-site/internal/upstream/providerclient/types.go`
- Create: `ops-site/internal/upstream/providerclient/errors.go`

- [ ] **Step 1: 创建 types.go 定义 BalanceResult**

```go
package providerclient

type BalanceResult struct {
	Quota     float64 // 总配额
	UsedQuota float64 // 已使用配额
	Balance   float64 // 可用余额
	Currency  string  // 币种
	Source    string  // 数据来源标记: new-api | sub2api | unsupported
	Error     error   // 查询错误
}
```

- [ ] **Step 2: 创建 errors.go 定义错误类型**

```go
package providerclient

import "fmt"

type ErrorType string

const (
	ErrorTypeNetwork     ErrorType = "network"
	ErrorTypeAuth        ErrorType = "auth"
	ErrorTypeServer      ErrorType = "server"
	ErrorTypeTimeout     ErrorType = "timeout"
	ErrorTypeUnsupported ErrorType = "unsupported"
)

type BalanceError struct {
	Type    ErrorType
	Message string
	Wrapped error
}

func (e *BalanceError) Error() string {
	if e.Wrapped != nil {
		return fmt.Sprintf("[%s] %s: %v", e.Type, e.Message, e.Wrapped)
	}
	return fmt.Sprintf("[%s] %s", e.Type, e.Message)
}

func (e *BalanceError) Unwrap() error {
	return e.Wrapped
}
```

- [ ] **Step 3: 编译验证**

```bash
cd ops-site
go build ./internal/upstream/providerclient/...
```

Expected: 编译成功

- [ ] **Step 4: Commit**

```bash
git add internal/upstream/providerclient/types.go internal/upstream/providerclient/errors.go
git commit -m "feat(providerclient): add BalanceResult type and error classification

Story 3.1: 余额查询结果结构和错误分类

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 5: 实现 new-api 余额查询

**Files:**
- Create: `ops-site/internal/upstream/providerclient/new_api.go`
- Create: `ops-site/internal/upstream/providerclient/new_api_test.go`

- [ ] **Step 1: 编写 new-api 查询失败的测试**

```go
package providerclient

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/secret"
)

func TestQueryNewAPIBalance_AuthError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
	}))
	defer server.Close()

	mockStore := &mockSecretStore{token: "test-token"}
	client := NewProviderClient(mockStore)
	station := &opsdb.UpstreamStation{
		BaseURL:      server.URL,
		UserTokenRef: "test-key",
	}

	result := client.queryNewAPIBalance(station)

	assert.Error(t, result.Error)
	assert.Contains(t, result.Error.Error(), "auth")
}

type mockSecretStore struct {
	token string
	err   error
}

func (m *mockSecretStore) Get(key string) (string, error) {
	if m.err != nil {
		return "", m.err
	}
	return m.token, nil
}
```

- [ ] **Step 2: 运行测试验证失败**

```bash
cd ops-site
go test ./internal/upstream/providerclient/ -v -run TestQueryNewAPIBalance_AuthError
```

Expected: FAIL (queryNewAPIBalance 未定义)

- [ ] **Step 3: 实现 new-api 查询逻辑**

```go
package providerclient

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

func (pc *ProviderClient) queryNewAPIBalance(station *opsdb.UpstreamStation) BalanceResult {
	// 1. 从 secret_store 获取 token
	token, err := pc.secretStore.Get(station.UserTokenRef)
	if err != nil {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeAuth,
				Message: "failed to get token from secret store",
				Wrapped: err,
			},
		}
	}

	// 2. 构造请求
	url := fmt.Sprintf("%s/api/user/self", station.BaseURL)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeNetwork,
				Message: "failed to create request",
				Wrapped: err,
			},
		}
	}
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", token))

	// 3. 发送请求
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeNetwork,
				Message: "request failed",
				Wrapped: err,
			},
		}
	}
	defer resp.Body.Close()

	// 4. 检查状态码
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeAuth,
				Message: fmt.Sprintf("authentication failed: HTTP %d", resp.StatusCode),
			},
		}
	}
	if resp.StatusCode >= 500 {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeServer,
				Message: fmt.Sprintf("server error: HTTP %d", resp.StatusCode),
			},
		}
	}
	if resp.StatusCode != 200 {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeNetwork,
				Message: fmt.Sprintf("unexpected status: HTTP %d", resp.StatusCode),
			},
		}
	}

	// 5. 解析响应
	var userResp struct {
		Success bool `json:"success"`
		Data    struct {
			Quota     int64 `json:"quota"`
			UsedQuota int64 `json:"used_quota"`
		} `json:"data"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&userResp); err != nil {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeServer,
				Message: "failed to parse response",
				Wrapped: err,
			},
		}
	}

	if !userResp.Success {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeServer,
				Message: "API returned success=false",
			},
		}
	}

	// 6. 单位转换 (new-api 内部单位 500000 = 1 USD)
	quota := float64(userResp.Data.Quota) / 500000.0
	usedQuota := float64(userResp.Data.UsedQuota) / 500000.0

	return BalanceResult{
		Quota:     quota,
		UsedQuota: usedQuota,
		Balance:   quota - usedQuota,
		Currency:  "USD",
		Source:    "new-api",
	}
}
```

- [ ] **Step 4: 运行测试验证通过**

```bash
cd ops-site
go test ./internal/upstream/providerclient/ -v -run TestQueryNewAPIBalance_AuthError
```

Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/upstream/providerclient/new_api.go internal/upstream/providerclient/new_api_test.go
git commit -m "feat(providerclient): implement new-api balance query

Story 3.1: 查询上游 new-api 站点 /api/user/self，解析 quota/used_quota

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 6: 实现 ProviderClient 主结构和路由逻辑

**Files:**
- Create: `ops-site/internal/upstream/providerclient/client.go`

- [ ] **Step 1: 编写测试验证 sub2api 返回 unsupported**

```go
// 添加到 new_api_test.go
func TestQueryBalance_Unsupported(t *testing.T) {
	mockStore := &mockSecretStore{token: "test-token"}
	client := NewProviderClient(mockStore)
	station := &opsdb.UpstreamStation{
		Type: "sub2api",
	}

	result := client.QueryBalance(station)

	assert.Equal(t, "unsupported", result.Source)
	assert.NoError(t, result.Error)
}
```

- [ ] **Step 2: 运行测试验证失败**

```bash
cd ops-site
go test ./internal/upstream/providerclient/ -v -run TestQueryBalance_Unsupported
```

Expected: FAIL (NewProviderClient 未定义)

- [ ] **Step 3: 实现 ProviderClient 主结构**

```go
package providerclient

import (
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

// SecretStore 接口定义
type SecretStore interface {
	Get(key string) (string, error)
}

// ProviderClient 余额查询客户端
type ProviderClient struct {
	secretStore SecretStore
}

// NewProviderClient 创建新的 ProviderClient
func NewProviderClient(secretStore SecretStore) *ProviderClient {
	return &ProviderClient{
		secretStore: secretStore,
	}
}

// QueryBalance 按站点类型路由到对应的查询实现
func (pc *ProviderClient) QueryBalance(station *opsdb.UpstreamStation) BalanceResult {
	switch station.Type {
	case "new-api":
		return pc.queryNewAPIBalance(station)
	case "sub2api":
		return BalanceResult{Source: "unsupported"}
	case "custom":
		return BalanceResult{Source: "unsupported"}
	default:
		return BalanceResult{Source: "unsupported"}
	}
}
```

- [ ] **Step 4: 运行测试验证通过**

```bash
cd ops-site
go test ./internal/upstream/providerclient/ -v
```

Expected: 所有测试 PASS

- [ ] **Step 5: Commit**

```bash
git add internal/upstream/providerclient/client.go internal/upstream/providerclient/new_api_test.go
git commit -m "feat(providerclient): add ProviderClient with type routing

Story 3.1: 按 station.Type 路由，V1 支持 new-api，其他返回 unsupported

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 7: 实现 balancepoll 轮询主逻辑

**Files:**
- Create: `ops-site/internal/service/balancepoll/poller.go`
- Create: `ops-site/internal/service/balancepoll/poller_test.go`

- [ ] **Step 1: 编写 PollAll 测试（集成测试标记）**

```go
package balancepoll

import (
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/providerclient"
)

func TestPollAll_Integration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}

	// 准备测试数据库
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	assert.NoError(t, err)

	db.AutoMigrate(&opsdb.UpstreamStation{}, &opsdb.BalanceHistory{})

	// 插入测试站点
	station := &opsdb.UpstreamStation{
		Name:         "test-station",
		Type:         "new-api",
		BaseURL:      "http://localhost:9999",
		UserTokenRef: "test-token",
		Enabled:      true,
	}
	db.Create(station)

	// 创建 mock provider client
	mockClient := &mockProviderClient{
		result: providerclient.BalanceResult{
			Quota:     100.0,
			UsedQuota: 50.0,
			Balance:   50.0,
			Currency:  "USD",
			Source:    "new-api",
		},
	}

	poller := NewPoller(db, mockClient, nil)
	err = poller.PollAll()
	assert.NoError(t, err)

	// 验证 balance_history 写入
	var history opsdb.BalanceHistory
	db.Where("station_id = ?", station.ID).First(&history)
	assert.NotZero(t, history.ID)
	assert.Equal(t, int64(100), history.Quota.Float64)
	assert.Equal(t, "cron", history.Source)
}

type mockProviderClient struct {
	result providerclient.BalanceResult
}

func (m *mockProviderClient) QueryBalance(station *opsdb.UpstreamStation) providerclient.BalanceResult {
	return m.result
}
```

- [ ] **Step 2: 运行测试验证失败**

```bash
cd ops-site
go test ./internal/service/balancepoll/ -v
```

Expected: FAIL (NewPoller 未定义)


- [ ] **Step 3: 实现 Poller 结构和 PollAll 方法**

```go
package balancepoll

import (
	"database/sql"
	"time"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/providerclient"
)

type ProviderClient interface {
	QueryBalance(station *opsdb.UpstreamStation) providerclient.BalanceResult
}

type Alerter interface {
	Send(alert interface{}) error
}

type Poller struct {
	db             *gorm.DB
	providerClient ProviderClient
	alerter        Alerter
}

func NewPoller(db *gorm.DB, providerClient ProviderClient, alerter Alerter) *Poller {
	return &Poller{
		db:             db,
		providerClient: providerClient,
		alerter:        alerter,
	}
}

func (p *Poller) PollAll() error {
	var stations []opsdb.UpstreamStation
	if err := p.db.Where("enabled = ?", true).Find(&stations).Error; err != nil {
		return err
	}

	for _, station := range stations {
		result := p.providerClient.QueryBalance(&station)

		history := &opsdb.BalanceHistory{
			StationID: station.ID,
			Ts:        time.Now(),
			Source:    "cron",
		}

		if result.Error != nil {
			history.ErrorMsg = sql.NullString{String: result.Error.Error(), Valid: true}
		} else {
			history.Quota = sql.NullFloat64{Float64: result.Quota, Valid: true}
			history.UsedQuota = sql.NullFloat64{Float64: result.UsedQuota, Valid: true}
			history.Balance = sql.NullFloat64{Float64: result.Balance, Valid: true}
			history.Currency = sql.NullString{String: result.Currency, Valid: true}
		}

		p.db.Create(history)

		// 避免对上游压力
		time.Sleep(1 * time.Second)
	}

	return nil
}
```

- [ ] **Step 4: 运行测试验证通过**

```bash
cd ops-site
go test ./internal/service/balancepoll/ -v
```

Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/service/balancepoll/poller.go internal/service/balancepoll/poller_test.go
git commit -m "feat(balancepoll): implement PollAll to query all enabled stations

Story 3.1: 遍历所有 enabled 站点，调用 providerclient，写入 balance_history

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Phase 2: Story 3.2 - 状态评估与阈值配置

### Task 8: 实现状态评估逻辑

**Files:**
- Create: `ops-site/internal/service/balancepoll/evaluator.go`
- Create: `ops-site/internal/service/balancepoll/evaluator_test.go`

- [ ] **Step 1: 编写状态评估测试**

```go
package balancepoll

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

func TestEvaluateStatus_Sufficient(t *testing.T) {
	db, _ := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	db.AutoMigrate(&opsdb.BalanceThreshold{})

	threshold := &opsdb.BalanceThreshold{
		StationID:     1,
		SufficientMin: 100.0,
		WarningMin:    50.0,
	}
	db.Create(threshold)

	poller := &Poller{db: db}
	status := poller.evaluateStatus(1, 150.0)

	assert.Equal(t, "sufficient", status)
}

func TestEvaluateStatus_Warning(t *testing.T) {
	db, _ := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	db.AutoMigrate(&opsdb.BalanceThreshold{})

	threshold := &opsdb.BalanceThreshold{
		StationID:     1,
		SufficientMin: 100.0,
		WarningMin:    50.0,
	}
	db.Create(threshold)

	poller := &Poller{db: db}
	status := poller.evaluateStatus(1, 75.0)

	assert.Equal(t, "warning", status)
}

func TestEvaluateStatus_Insufficient(t *testing.T) {
	db, _ := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	db.AutoMigrate(&opsdb.BalanceThreshold{})

	threshold := &opsdb.BalanceThreshold{
		StationID:     1,
		SufficientMin: 100.0,
		WarningMin:    50.0,
	}
	db.Create(threshold)

	poller := &Poller{db: db}
	status := poller.evaluateStatus(1, 30.0)

	assert.Equal(t, "insufficient", status)
}
```

- [ ] **Step 2: 运行测试验证失败**

```bash
cd ops-site
go test ./internal/service/balancepoll/ -v -run TestEvaluateStatus
```

Expected: FAIL (evaluateStatus 未定义)


- [ ] **Step 3: 实现 evaluateStatus 方法**

```go
package balancepoll

import (
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

func (p *Poller) evaluateStatus(stationID int64, balance float64) string {
	var threshold opsdb.BalanceThreshold
	if err := p.db.Where("station_id = ?", stationID).First(&threshold).Error; err != nil {
		return "unknown"
	}

	if balance >= threshold.SufficientMin {
		return "sufficient"
	} else if balance >= threshold.WarningMin {
		return "warning"
	} else {
		return "insufficient"
	}
}
```

- [ ] **Step 4: 运行测试验证通过**

```bash
cd ops-site
go test ./internal/service/balancepoll/ -v -run TestEvaluateStatus
```

Expected: 所有测试 PASS

- [ ] **Step 5: 修改 PollAll 集成状态评估**

在 `poller.go` 的 PollAll 方法中，result.Error 为 nil 的分支添加状态评估：

```go
if result.Error != nil {
	history.ErrorMsg = sql.NullString{String: result.Error.Error(), Valid: true}
} else {
	history.Quota = sql.NullFloat64{Float64: result.Quota, Valid: true}
	history.UsedQuota = sql.NullFloat64{Float64: result.UsedQuota, Valid: true}
	history.Balance = sql.NullFloat64{Float64: result.Balance, Valid: true}
	history.Currency = sql.NullString{String: result.Currency, Valid: true}
	
	// 评估状态
	status := p.evaluateStatus(station.ID, result.Balance)
	history.Status = sql.NullString{String: status, Valid: true}
}
```

- [ ] **Step 6: 运行测试验证**

```bash
cd ops-site
go test ./internal/service/balancepoll/ -v
```

Expected: 所有测试 PASS

- [ ] **Step 7: Commit**

```bash
git add internal/service/balancepoll/evaluator.go internal/service/balancepoll/evaluator_test.go internal/service/balancepoll/poller.go
git commit -m "feat(balancepoll): add status evaluation logic

Story 3.2: 根据 balance_threshold 三态阈值评估状态

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 9: 实现后端 API - 站点列表查询

**Files:**
- Create: `ops-site/internal/handler/balance/list.go`
- Modify: `ops-site/internal/server/router.go` (注册路由)

- [ ] **Step 1: 实现 ListUpstreamStations handler**

```go
package balance

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

type Handler struct {
	db *gorm.DB
}

func NewHandler(db *gorm.DB) *Handler {
	return &Handler{db: db}
}

type StationResponse struct {
	ID            int64                  `json:"id"`
	Name          string                 `json:"name"`
	Type          string                 `json:"type"`
	BaseURL       string                 `json:"base_url"`
	Enabled       bool                   `json:"enabled"`
	LatestBalance *BalanceHistoryDetail  `json:"latest_balance"`
	Threshold     *ThresholdDetail       `json:"threshold"`
}

type BalanceHistoryDetail struct {
	Balance    float64 `json:"balance"`
	Quota      float64 `json:"quota"`
	UsedQuota  float64 `json:"used_quota"`
	Currency   string  `json:"currency"`
	Status     string  `json:"status"`
	Ts         string  `json:"ts"`
	ErrorMsg   *string `json:"error_msg"`
}

type ThresholdDetail struct {
	SufficientMin float64 `json:"sufficient_min"`
	WarningMin    float64 `json:"warning_min"`
}

func (h *Handler) ListUpstreamStations(c *gin.Context) {
	var stations []opsdb.UpstreamStation
	if err := h.db.Find(&stations).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": "failed to query stations",
		})
		return
	}

	var response []StationResponse
	for _, station := range stations {
		item := StationResponse{
			ID:      station.ID,
			Name:    station.Name,
			Type:    station.Type,
			BaseURL: station.BaseURL,
			Enabled: station.Enabled,
		}

		// 查询最新余额记录
		var latestHistory opsdb.BalanceHistory
		if err := h.db.Where("station_id = ?", station.ID).
			Order("ts DESC").
			First(&latestHistory).Error; err == nil {
			detail := &BalanceHistoryDetail{
				Ts: latestHistory.Ts.Format("2006-01-02T15:04:05Z07:00"),
			}
			if latestHistory.Balance.Valid {
				detail.Balance = latestHistory.Balance.Float64
				detail.Quota = latestHistory.Quota.Float64
				detail.UsedQuota = latestHistory.UsedQuota.Float64
				detail.Currency = latestHistory.Currency.String
				detail.Status = latestHistory.Status.String
			}
			if latestHistory.ErrorMsg.Valid {
				msg := latestHistory.ErrorMsg.String
				detail.ErrorMsg = &msg
			}
			item.LatestBalance = detail
		}

		// 查询阈值配置
		var threshold opsdb.BalanceThreshold
		if err := h.db.Where("station_id = ?", station.ID).
			First(&threshold).Error; err == nil {
			item.Threshold = &ThresholdDetail{
				SufficientMin: threshold.SufficientMin,
				WarningMin:    threshold.WarningMin,
			}
		}

		response = append(response, item)
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    response,
	})
}
```

- [ ] **Step 2: 注册路由到 router.go**

在 `internal/server/router.go` 中添加：

```go
balanceHandler := balance.NewHandler(db)
balanceRoute := apiV1.Group("/balance")
{
	balanceRoute.GET("/stations", balanceHandler.ListUpstreamStations)
}
```

- [ ] **Step 3: 编译验证**

```bash
cd ops-site
go build ./cmd/ops-site
```

Expected: 编译成功

- [ ] **Step 4: Commit**

```bash
git add internal/handler/balance/list.go internal/server/router.go
git commit -m "feat(handler): add GET /api/v1/balance/stations endpoint

Story 3.2: 返回站点列表 + 最新余额 + 阈值配置

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 10: 实现后端 API - 更新阈值

**Files:**
- Create: `ops-site/internal/handler/balance/update_threshold.go`

- [ ] **Step 1: 实现 UpdateBalanceThreshold handler**

```go
package balance

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

type UpdateThresholdRequest struct {
	SufficientMin float64 `json:"sufficient_min" binding:"required"`
	WarningMin    float64 `json:"warning_min" binding:"required"`
}

func (h *Handler) UpdateBalanceThreshold(c *gin.Context) {
	stationID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "invalid station_id",
		})
		return
	}

	var req UpdateThresholdRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "invalid request body",
		})
		return
	}

	// 校验阈值合理性
	if req.WarningMin >= req.SufficientMin {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "warning_min must be less than sufficient_min",
		})
		return
	}

	// 检查 station 是否存在
	var station opsdb.UpstreamStation
	if err := h.db.First(&station, stationID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": "station not found",
		})
		return
	}

	// Upsert threshold
	var threshold opsdb.BalanceThreshold
	result := h.db.Where("station_id = ?", stationID).First(&threshold)
	
	if result.Error != nil {
		// 不存在，创建
		threshold = opsdb.BalanceThreshold{
			StationID:     stationID,
			SufficientMin: req.SufficientMin,
			WarningMin:    req.WarningMin,
		}
		h.db.Create(&threshold)
	} else {
		// 已存在，更新
		h.db.Model(&threshold).Updates(map[string]interface{}{
			"sufficient_min": req.SufficientMin,
			"warning_min":    req.WarningMin,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "阈值已更新",
	})
}
```

- [ ] **Step 2: 注册路由**

在 `internal/server/router.go` 的 balance 路由组中添加：

```go
balanceRoute.PUT("/threshold/:id", balanceHandler.UpdateBalanceThreshold)
```

- [ ] **Step 3: 编译验证**

```bash
cd ops-site
go build ./cmd/ops-site
```

Expected: 编译成功

- [ ] **Step 4: Commit**

```bash
git add internal/handler/balance/update_threshold.go internal/server/router.go
git commit -m "feat(handler): add PUT /api/v1/balance/threshold/:id endpoint

Story 3.2: 更新站点阈值配置，校验 warning_min < sufficient_min

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 11: 实现前端 API 客户端

**Files:**
- Create: `ops-site/web/src/api/balanceApi.ts`

- [ ] **Step 1: 创建 balanceApi.ts**

```typescript
import axios from 'axios';

export interface UpstreamStation {
  id: number;
  name: string;
  type: string;
  base_url: string;
  enabled: boolean;
  latest_balance?: BalanceHistoryDetail;
  threshold?: ThresholdDetail;
}

export interface BalanceHistoryDetail {
  balance: number;
  quota: number;
  used_quota: number;
  currency: string;
  status: 'sufficient' | 'warning' | 'insufficient' | 'unknown';
  ts: string;
  error_msg?: string;
}

export interface ThresholdDetail {
  sufficient_min: number;
  warning_min: number;
}

export interface UpdateThresholdRequest {
  sufficient_min: number;
  warning_min: number;
}

const API_BASE = '/api/v1/balance';

export const balanceApi = {
  async fetchStations(): Promise<UpstreamStation[]> {
    const response = await axios.get(`${API_BASE}/stations`);
    if (!response.data.success) {
      throw new Error(response.data.message || 'Failed to fetch stations');
    }
    return response.data.data;
  },

  async updateThreshold(stationId: number, data: UpdateThresholdRequest): Promise<void> {
    const response = await axios.put(`${API_BASE}/threshold/${stationId}`, data);
    if (!response.data.success) {
      throw new Error(response.data.message || 'Failed to update threshold');
    }
  },
};
```

- [ ] **Step 2: 编译验证**

```bash
cd ops-site/web
bun run build
```

Expected: 编译成功

- [ ] **Step 3: Commit**

```bash
git add web/src/api/balanceApi.ts
git commit -m "feat(web): add balance API client

Story 3.2: 封装站点列表查询和阈值更新 API

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 12: 实现前端 - 站点卡片组件

**Files:**
- Create: `ops-site/web/src/features/balance/StationCard.tsx`
- Create: `ops-site/web/src/features/balance/balance.css`

- [ ] **Step 1: 创建 StationCard.tsx**

```typescript
import React from 'react';
import { UpstreamStation } from '../../api/balanceApi';
import './balance.css';

interface StationCardProps {
  station: UpstreamStation;
  onConfigureThreshold: (station: UpstreamStation) => void;
}

const STATUS_CONFIG = {
  insufficient: { color: 'red', icon: '🔴', label: '不足' },
  warning: { color: 'yellow', icon: '🟡', label: '预警' },
  sufficient: { color: 'green', icon: '🟢', label: '充足' },
  unknown: { color: 'gray', icon: '⚪', label: '未知' },
} as const;

export function StationCard({ station, onConfigureThreshold }: StationCardProps) {
  const status = station.latest_balance?.status || 'unknown';
  const config = STATUS_CONFIG[status];

  const formatRelativeTime = (ts: string) => {
    const date = new Date(ts);
    const now = new Date();
    const diffMs = now.getTime() - date.getTime();
    const diffMins = Math.floor(diffMs / 60000);
    
    if (diffMins < 1) return '刚刚';
    if (diffMins < 60) return `${diffMins} 分钟前`;
    const diffHours = Math.floor(diffMins / 60);
    if (diffHours < 24) return `${diffHours} 小时前`;
    const diffDays = Math.floor(diffHours / 24);
    return `${diffDays} 天前`;
  };

  return (
    <div className={`station-card status-${status}`}>
      <div className="card-header">
        <span className="status-icon">{config.icon}</span>
        <h3>{station.name}</h3>
        <span className={`badge badge-${config.color}`}>{config.label}</span>
      </div>

      <div className="card-body">
        {station.latest_balance?.error_msg ? (
          <div className="error-message">
            查询失败: {station.latest_balance.error_msg}
          </div>
        ) : station.latest_balance ? (
          <>
            <div className="balance-value">
              余额: ${station.latest_balance.balance.toFixed(2)}
            </div>
            <div className="quota-detail">
              配额: ${station.latest_balance.quota.toFixed(2)} / 
              已用: ${station.latest_balance.used_quota.toFixed(2)}
            </div>
            <div className="threshold-info">
              {station.threshold ? (
                <>
                  阈值: 预警 ${station.threshold.warning_min} / 
                        充足 ${station.threshold.sufficient_min}
                </>
              ) : (
                <span className="text-muted">未配置阈值</span>
              )}
            </div>
            <div className="timestamp">
              上次更新: {formatRelativeTime(station.latest_balance.ts)}
            </div>
          </>
        ) : (
          <div className="no-data">暂无余额数据</div>
        )}
      </div>

      <div className="card-actions">
        <button
          className="btn btn-sm btn-secondary"
          onClick={() => onConfigureThreshold(station)}
        >
          配置阈值
        </button>
      </div>
    </div>
  );
}
```

- [ ] **Step 2: 创建 balance.css 样式**

```css
.station-card {
  border: 1px solid var(--color-border);
  border-radius: 8px;
  padding: 16px;
  margin-bottom: 12px;
  transition: all 0.2s;
  background: white;
}

.station-card.status-insufficient {
  border-left: 4px solid #ef4444;
  background: #fef2f2;
}

.station-card.status-warning {
  border-left: 4px solid #f59e0b;
  background: #fffbeb;
}

.station-card.status-sufficient {
  border-left: 4px solid #10b981;
  background: #f0fdf4;
}

.station-card.status-unknown {
  border-left: 4px solid #6b7280;
  background: #f9fafb;
}

.card-header {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 16px;
}

.status-icon {
  font-size: 20px;
}

.card-header h3 {
  flex: 1;
  margin: 0;
  font-size: 18px;
  font-weight: 600;
}

.badge {
  padding: 4px 12px;
  border-radius: 12px;
  font-size: 12px;
  font-weight: 500;
}

.badge-red { background: #fee2e2; color: #dc2626; }
.badge-yellow { background: #fef3c7; color: #d97706; }
.badge-green { background: #d1fae5; color: #059669; }
.badge-gray { background: #f3f4f6; color: #6b7280; }

.card-body {
  margin-bottom: 16px;
}

.balance-value {
  font-size: 24px;
  font-weight: 600;
  margin-bottom: 8px;
}

.quota-detail,
.threshold-info {
  font-size: 14px;
  color: #6b7280;
  margin-bottom: 4px;
}

.timestamp {
  font-size: 12px;
  color: #9ca3af;
  margin-top: 8px;
}

.error-message {
  color: #dc2626;
  padding: 8px;
  background: #fef2f2;
  border-radius: 4px;
  font-size: 14px;
}

.card-actions {
  display: flex;
  gap: 8px;
}

.btn {
  padding: 8px 16px;
  border: none;
  border-radius: 6px;
  cursor: pointer;
  font-size: 14px;
  transition: all 0.2s;
}

.btn-sm {
  padding: 6px 12px;
  font-size: 13px;
}

.btn-secondary {
  background: #f3f4f6;
  color: #374151;
}

.btn-secondary:hover {
  background: #e5e7eb;
}
```

- [ ] **Step 3: 编译验证**

```bash
cd ops-site/web
bun run build
```

Expected: 编译成功

- [ ] **Step 4: Commit**

```bash
git add web/src/features/balance/StationCard.tsx web/src/features/balance/balance.css
git commit -m "feat(web): add StationCard component

Story 3.2: 站点卡片组件，按状态着色显示余额信息

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 13: 实现前端 - 阈值编辑对话框

**Files:**
- Create: `ops-site/web/src/features/balance/ThresholdEditModal.tsx`

- [ ] **Step 1: 创建 ThresholdEditModal.tsx**

```typescript
import React, { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { UpstreamStation, balanceApi } from '../../api/balanceApi';

interface ThresholdEditModalProps {
  station: UpstreamStation;
  onClose: () => void;
}

export function ThresholdEditModal({ station, onClose }: ThresholdEditModalProps) {
  const [sufficientMin, setSufficientMin] = useState(
    station.threshold?.sufficient_min || 100
  );
  const [warningMin, setWarningMin] = useState(
    station.threshold?.warning_min || 50
  );
  const [error, setError] = useState('');

  const queryClient = useQueryClient();

  const mutation = useMutation({
    mutationFn: () => balanceApi.updateThreshold(station.id, {
      sufficient_min: sufficientMin,
      warning_min: warningMin,
    }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['balance-stations'] });
      onClose();
    },
    onError: (err: any) => {
      setError(err.message || '更新失败');
    },
  });

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    setError('');

    if (warningMin >= sufficientMin) {
      setError('预警阈值必须小于充足阈值');
      return;
    }

    mutation.mutate();
  };

  const previewStatus = (balance: number) => {
    if (balance >= sufficientMin) return '充足';
    if (balance >= warningMin) return '预警';
    return '不足';
  };

  return (
    <div className="modal-overlay" onClick={onClose}>
      <div className="modal-content" onClick={(e) => e.stopPropagation()}>
        <div className="modal-header">
          <h2>配置阈值 - {station.name}</h2>
          <button className="modal-close" onClick={onClose}>✕</button>
        </div>

        <form onSubmit={handleSubmit}>
          <div className="modal-body">
            <div className="form-field">
              <label>充足阈值 (USD)</label>
              <input
                type="number"
                step="0.01"
                value={sufficientMin}
                onChange={(e) => setSufficientMin(parseFloat(e.target.value))}
                required
              />
              <small className="helper-text">余额 ≥ 此值时显示为"充足"</small>
            </div>

            <div className="form-field">
              <label>预警阈值 (USD)</label>
              <input
                type="number"
                step="0.01"
                value={warningMin}
                onChange={(e) => setWarningMin(parseFloat(e.target.value))}
                required
              />
              <small className="helper-text">
                余额 ≥ 此值且 &lt; 充足阈值时显示为"预警"
              </small>
            </div>

            {station.latest_balance?.balance !== undefined && (
              <div className="info-box">
                <strong>当前余额:</strong> ${station.latest_balance.balance.toFixed(2)}
                <br />
                <strong>新状态预览:</strong>{' '}
                {previewStatus(station.latest_balance.balance)}
              </div>
            )}

            {error && <div className="error-box">{error}</div>}
          </div>

          <div className="modal-actions">
            <button type="button" className="btn btn-secondary" onClick={onClose}>
              取消
            </button>
            <button
              type="submit"
              className="btn btn-primary"
              disabled={mutation.isPending}
            >
              {mutation.isPending ? '保存中...' : '保存'}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
```

- [ ] **Step 2: 在 balance.css 添加模态框样式**

```css
.modal-overlay {
  position: fixed;
  top: 0;
  left: 0;
  right: 0;
  bottom: 0;
  background: rgba(0, 0, 0, 0.5);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 1000;
}

.modal-content {
  background: white;
  border-radius: 8px;
  width: 90%;
  max-width: 500px;
  box-shadow: 0 20px 25px -5px rgba(0, 0, 0, 0.1);
}

.modal-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 16px 20px;
  border-bottom: 1px solid #e5e7eb;
}

.modal-header h2 {
  margin: 0;
  font-size: 18px;
  font-weight: 600;
}

.modal-close {
  background: none;
  border: none;
  font-size: 24px;
  cursor: pointer;
  color: #6b7280;
  padding: 0;
  width: 32px;
  height: 32px;
}

.modal-close:hover {
  color: #374151;
}

.modal-body {
  padding: 20px;
}

.form-field {
  margin-bottom: 16px;
}

.form-field label {
  display: block;
  font-weight: 500;
  margin-bottom: 6px;
  color: #374151;
}

.form-field input {
  width: 100%;
  padding: 8px 12px;
  border: 1px solid #d1d5db;
  border-radius: 6px;
  font-size: 14px;
}

.form-field input:focus {
  outline: none;
  border-color: #3b82f6;
  box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
}

.helper-text {
  display: block;
  margin-top: 4px;
  font-size: 12px;
  color: #6b7280;
}

.info-box {
  background: #eff6ff;
  border: 1px solid #bfdbfe;
  border-radius: 6px;
  padding: 12px;
  font-size: 14px;
  margin-top: 16px;
}

.error-box {
  background: #fef2f2;
  border: 1px solid #fecaca;
  border-radius: 6px;
  padding: 12px;
  font-size: 14px;
  color: #dc2626;
  margin-top: 16px;
}

.modal-actions {
  display: flex;
  gap: 8px;
  justify-content: flex-end;
  padding: 16px 20px;
  border-top: 1px solid #e5e7eb;
}

.btn-primary {
  background: #3b82f6;
  color: white;
}

.btn-primary:hover:not(:disabled) {
  background: #2563eb;
}

.btn-primary:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
```

- [ ] **Step 3: 编译验证**

```bash
cd ops-site/web
bun run build
```

Expected: 编译成功

- [ ] **Step 4: Commit**

```bash
git add web/src/features/balance/ThresholdEditModal.tsx web/src/features/balance/balance.css
git commit -m "feat(web): add ThresholdEditModal component

Story 3.2: 阈值编辑对话框，校验并预览新状态

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 14: 实现前端 - 余额监控主页面

**Files:**
- Create: `ops-site/web/src/features/balance/BalancePage.tsx`
- Create: `ops-site/web/src/routes/balance.tsx`

- [ ] **Step 1: 创建 BalancePage.tsx**

```typescript
import React, { useState, useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';
import { balanceApi, UpstreamStation } from '../../api/balanceApi';
import { StationCard } from './StationCard';
import { ThresholdEditModal } from './ThresholdEditModal';
import './balance.css';

export function BalancePage() {
  const [editingStation, setEditingStation] = useState<UpstreamStation | null>(null);

  const { data, isLoading, refetch } = useQuery({
    queryKey: ['balance-stations'],
    queryFn: balanceApi.fetchStations,
    refetchInterval: 60000, // 每分钟自动刷新
  });

  const sortedStations = useMemo(() => {
    if (!data) return [];
    
    const order = {
      insufficient: 0,
      warning: 1,
      sufficient: 2,
      unknown: 3,
    };

    return [...data].sort((a, b) => {
      const aStatus = a.latest_balance?.status || 'unknown';
      const bStatus = b.latest_balance?.status || 'unknown';
      return order[aStatus] - order[bStatus];
    });
  }, [data]);

  if (isLoading) {
    return <div className="loading">加载中...</div>;
  }

  return (
    <div className="balance-page">
      <div className="page-header">
        <h1>余额监控</h1>
        <button className="btn btn-secondary" onClick={() => refetch()}>
          刷新
        </button>
      </div>

      <div className="station-list">
        {sortedStations.length === 0 ? (
          <div className="empty-state">
            暂无站点数据
          </div>
        ) : (
          sortedStations.map((station) => (
            <StationCard
              key={station.id}
              station={station}
              onConfigureThreshold={setEditingStation}
            />
          ))
        )}
      </div>

      {editingStation && (
        <ThresholdEditModal
          station={editingStation}
          onClose={() => setEditingStation(null)}
        />
      )}
    </div>
  );
}
```

- [ ] **Step 2: 在 balance.css 添加页面级样式**

```css
.balance-page {
  padding: 24px;
  max-width: 1200px;
  margin: 0 auto;
}

.page-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 24px;
}

.page-header h1 {
  margin: 0;
  font-size: 28px;
  font-weight: 700;
}

.station-list {
  display: flex;
  flex-direction: column;
  gap: 0;
}

.loading,
.empty-state {
  text-align: center;
  padding: 48px;
  color: #6b7280;
  font-size: 16px;
}
```

- [ ] **Step 3: 创建路由注册文件**

```typescript
// ops-site/web/src/routes/balance.tsx
import { createFileRoute } from '@tanstack/react-router';
import { BalancePage } from '../features/balance/BalancePage';

export const Route = createFileRoute('/balance')({
  component: BalancePage,
});
```

- [ ] **Step 4: 编译验证**

```bash
cd ops-site/web
bun run build
```

Expected: 编译成功

- [ ] **Step 5: Commit**

```bash
git add web/src/features/balance/BalancePage.tsx web/src/features/balance/balance.css web/src/routes/balance.tsx
git commit -m "feat(web): add BalancePage with auto-refresh

Story 3.2: 余额监控主页面，按状态排序，每分钟自动刷新

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Phase 3: Story 3.3 - 告警触发

### Task 15: 实现状态跳变告警检测

**Files:**
- Create: `ops-site/internal/service/balancepoll/alerter_integration.go`

- [ ] **Step 1: 实现 checkAndAlert 方法**

```go
package balancepoll

import (
	"fmt"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

type Alert struct {
	Type     string
	DedupKey string
	Title    string
	Message  string
	Severity string
}

func (p *Poller) checkAndAlert(stationID int64, stationName string, balance float64, currentStatus string) {
	if p.alerter == nil {
		return
	}

	// 获取上一次状态
	var lastHistory opsdb.BalanceHistory
	err := p.db.Where("station_id = ?", stationID).
		Where("status IS NOT NULL").
		Order("ts DESC").
		Offset(1).
		First(&lastHistory).Error

	if err != nil {
		// 没有上一次记录，不触发告警
		return
	}

	lastStatus := lastHistory.Status.String

	// 状态跳变检测：从非 insufficient 跳到 insufficient
	if lastStatus != "insufficient" && currentStatus == "insufficient" {
		alert := Alert{
			Type:     "balance_insufficient",
			DedupKey: fmt.Sprintf("balance:%d:insufficient", stationID),
			Title:    fmt.Sprintf("站点 %s 余额不足", stationName),
			Message:  fmt.Sprintf("当前余额: %.2f USD", balance),
			Severity: "high",
		}
		p.alerter.Send(alert)
	}
}
```

- [ ] **Step 2: 修改 PollAll 集成告警检测**

在 `poller.go` 的 PollAll 方法中，状态评估之后添加告警检测：

```go
// 评估状态
status := p.evaluateStatus(station.ID, result.Balance)
history.Status = sql.NullString{String: status, Valid: true}

// 检查状态跳变并触发告警
p.checkAndAlert(station.ID, station.Name, result.Balance, status)
```

- [ ] **Step 3: 编译验证**

```bash
cd ops-site
go build ./internal/service/balancepoll/...
```

Expected: 编译成功

- [ ] **Step 4: Commit**

```bash
git add internal/service/balancepoll/alerter_integration.go internal/service/balancepoll/poller.go
git commit -m "feat(balancepoll): add status transition alert detection

Story 3.3: 状态跳变到 insufficient 触发即时告警

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 16: 实现长期停留重提醒检测

**Files:**
- Modify: `ops-site/internal/service/balancepoll/alerter_integration.go`

- [ ] **Step 1: 添加 CheckPersistentInsufficient 方法**

```go
func (p *Poller) CheckPersistentInsufficient() error {
	if p.alerter == nil {
		return nil
	}

	var stations []opsdb.UpstreamStation
	if err := p.db.Where("enabled = ?", true).Find(&stations).Error; err != nil {
		return err
	}

	for _, station := range stations {
		// 查询最近 6 小时的历史记录
		var histories []opsdb.BalanceHistory
		sixHoursAgo := time.Now().Add(-6 * time.Hour)
		err := p.db.Where("station_id = ?", station.ID).
			Where("ts >= ?", sixHoursAgo).
			Where("status IS NOT NULL").
			Order("ts ASC").
			Find(&histories).Error

		if err != nil || len(histories) == 0 {
			continue
		}

		// 检查是否持续 insufficient
		allInsufficient := true
		for _, h := range histories {
			if h.Status.String != "insufficient" {
				allInsufficient = false
				break
			}
		}

		if allInsufficient {
			alert := Alert{
				Type:     "balance_persistent_insufficient",
				DedupKey: fmt.Sprintf("balance:%d:persistent_insufficient", station.ID),
				Title:    fmt.Sprintf("站点 %s 余额持续不足", station.Name),
				Message:  fmt.Sprintf("已持续 6 小时处于不足状态，请尽快充值"),
				Severity: "critical",
			}
			p.alerter.Send(alert)
		}

		time.Sleep(500 * time.Millisecond)
	}

	return nil
}
```

- [ ] **Step 2: 添加 time import**

在文件顶部添加：

```go
import (
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)
```

- [ ] **Step 3: 编译验证**

```bash
cd ops-site
go build ./internal/service/balancepoll/...
```

Expected: 编译成功

- [ ] **Step 4: Commit**

```bash
git add internal/service/balancepoll/alerter_integration.go
git commit -m "feat(balancepoll): add persistent insufficient alert

Story 3.3: 持续 6 小时 insufficient 触发重提醒告警

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 17: 注册 cron 任务

**Files:**
- Modify: `ops-site/cmd/ops-site/main.go`

- [ ] **Step 1: 读取现有 main.go 查找 cron 注册位置**

```bash
cat ops-site/cmd/ops-site/main.go | grep -A 10 "scheduler"
```

- [ ] **Step 2: 在 cron 调度器注册两个任务**

在 main.go 的 scheduler 初始化之后添加：

```go
// 初始化 balance poller
balancePoller := balancepoll.NewPoller(db, providerClient, alerter)

// 每小时轮询余额
scheduler.NewJob(
	gocron.DurationJob(1*time.Hour),
	gocron.NewTask(balancePoller.PollAll),
	gocron.WithName("balance_poll"),
)

// 每 6 小时检查持续 insufficient
scheduler.NewJob(
	gocron.DurationJob(6*time.Hour),
	gocron.NewTask(balancePoller.CheckPersistentInsufficient),
	gocron.WithName("balance_persistent_check"),
)
```

- [ ] **Step 3: 确保依赖注入正确**

确保 main.go 中已初始化：
- `db` - GORM 数据库连接
- `providerClient` - providerclient.NewProviderClient(secretStore)
- `alerter` - 告警分发器（Story 0.7）

- [ ] **Step 4: 编译验证**

```bash
cd ops-site
go build ./cmd/ops-site
```

Expected: 编译成功

- [ ] **Step 5: Commit**

```bash
git add cmd/ops-site/main.go
git commit -m "feat(main): register balance poll cron jobs

Story 3.1 + 3.3: 每小时轮询 + 每 6 小时持续不足检查

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 18: 数据库迁移脚本

**Files:**
- Create: `ops-site/migrations/003_add_balance_tables.sql`

- [ ] **Step 1: 创建迁移 SQL**

```sql
-- 003_add_balance_tables.sql

-- upstream_station 表
CREATE TABLE IF NOT EXISTS upstream_station (
  id                INTEGER PRIMARY KEY AUTOINCREMENT,
  name              TEXT NOT NULL,
  type              TEXT NOT NULL,
  base_url          TEXT NOT NULL,
  user_token_ref    TEXT NOT NULL,
  enabled           INTEGER NOT NULL DEFAULT 1,
  created_at        DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at        DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_upstream_station_name 
  ON upstream_station(name);
CREATE INDEX IF NOT EXISTS idx_upstream_station_enabled 
  ON upstream_station(enabled);

-- balance_threshold 表
CREATE TABLE IF NOT EXISTS balance_threshold (
  id                  INTEGER PRIMARY KEY AUTOINCREMENT,
  station_id          INTEGER NOT NULL,
  sufficient_min      REAL NOT NULL,
  warning_min         REAL NOT NULL,
  created_at          DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at          DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  FOREIGN KEY (station_id) REFERENCES upstream_station(id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_balance_threshold_station 
  ON balance_threshold(station_id);

-- balance_history 表（已在 Story 0.2 创建，此处仅调整字段）
-- 如果已存在旧版本，需要手动迁移数据
ALTER TABLE balance_history ADD COLUMN station_id INTEGER;
ALTER TABLE balance_history ADD COLUMN quota REAL;
ALTER TABLE balance_history ADD COLUMN used_quota REAL;
ALTER TABLE balance_history ADD COLUMN source TEXT DEFAULT 'cron';

-- 如果 balance_history 表不存在，创建完整版本
CREATE TABLE IF NOT EXISTS balance_history (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  station_id  INTEGER NOT NULL,
  ts          DATETIME NOT NULL,
  quota       REAL,
  used_quota  REAL,
  balance     REAL,
  currency    TEXT DEFAULT 'USD',
  status      TEXT,
  source      TEXT NOT NULL,
  error_msg   TEXT,
  created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  FOREIGN KEY (station_id) REFERENCES upstream_station(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_balance_history_station_ts 
  ON balance_history(station_id, ts DESC);
```

- [ ] **Step 2: 测试迁移脚本**

```bash
cd ops-site
sqlite3 test.db < migrations/003_add_balance_tables.sql
sqlite3 test.db ".schema upstream_station"
sqlite3 test.db ".schema balance_threshold"
rm test.db
```

Expected: 表结构正确输出

- [ ] **Step 3: Commit**

```bash
git add migrations/003_add_balance_tables.sql
git commit -m "feat(migrations): add balance monitoring tables

Story 3.1 + 3.2: upstream_station, balance_threshold, balance_history

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## 验收测试

### Task 19: 端到端验证

- [ ] **Step 1: 启动 ops-site 服务**

```bash
cd ops-site
./bin/ops-site --port 3001
```

- [ ] **Step 2: 创建测试数据 - 添加上游站点**

```bash
# 在 ops-site 数据库中插入测试站点
sqlite3 ops-site.db <<EOF
INSERT INTO upstream_station (name, type, base_url, user_token_ref, enabled)
VALUES ('测试站点', 'new-api', 'http://localhost:3000', 'test-token', 1);

INSERT INTO secret_store (key, value)
VALUES ('test-token', 'sk-test-token-encrypted');

INSERT INTO balance_threshold (station_id, sufficient_min, warning_min)
VALUES (1, 100.0, 50.0);
EOF
```

- [ ] **Step 3: 手动触发一次轮询**

```bash
# 通过内部 API 或直接调用 PollAll
curl -X POST http://localhost:3001/internal/balance/poll
```

- [ ] **Step 4: 验证 balance_history 写入**

```bash
sqlite3 ops-site.db "SELECT * FROM balance_history ORDER BY ts DESC LIMIT 1;"
```

Expected: 看到最新的余额记录

- [ ] **Step 5: 访问前端页面验证**

打开浏览器访问：http://localhost:3001/balance

验证：
- ✅ 站点列表按状态排序（不足 → 预警 → 充足）
- ✅ 卡片颜色正确（红/黄/绿）
- ✅ 余额信息显示完整
- ✅ 点击"配置阈值"弹出对话框
- ✅ 修改阈值后状态立即更新

- [ ] **Step 6: 验证告警触发**

模拟状态跳变：

```bash
# 插入一条 insufficient 状态记录
sqlite3 ops-site.db <<EOF
INSERT INTO balance_history (station_id, ts, balance, status, source)
VALUES (1, datetime('now'), 10.0, 'insufficient', 'manual');
EOF
```

再次触发轮询，检查告警通道是否收到告警。

Expected: 收到"站点 测试站点 余额不足"告警

---

## 收尾工作

### Task 20: 文档更新

**Files:**
- Create: `ops-site/docs/balance-monitoring.md`

- [ ] **Step 1: 编写功能文档**

```markdown
# 余额监控功能

## 概述

ops-site 提供上游 new-api 站点的用户配额监控，自动轮询余额并按三态阈值分类，状态跳变时触发告警。

## 功能特性

- 每小时自动轮询所有 enabled 站点
- 三态阈值分类：充足（绿）/ 预警（黄）/ 不足（红）
- 状态跳变即时告警
- 持续 6 小时不足重提醒
- 前端可视化展示，支持阈值配置

## 配置上游站点

1. 在上游 new-api 站点创建用户并获取 API token
2. 在 ops-site 数据库插入 upstream_station 记录
3. 将 token 存入 secret_store（加密）
4. 配置 balance_threshold 阈值

```sql
INSERT INTO upstream_station (name, type, base_url, user_token_ref, enabled)
VALUES ('华东节点', 'new-api', 'https://api-east.example.com', 'east-token', 1);

INSERT INTO secret_store (key, value)
VALUES ('east-token', '<encrypted-token>');

INSERT INTO balance_threshold (station_id, sufficient_min, warning_min)
VALUES (1, 100.0, 50.0);
```

## API 端点

- `GET /api/v1/balance/stations` - 获取站点列表
- `PUT /api/v1/balance/threshold/:id` - 更新阈值

## 前端路由

- `/balance` - 余额监控页面

## Cron 任务

- `balance_poll` - 每小时轮询
- `balance_persistent_check` - 每 6 小时检查持续不足
```

- [ ] **Step 2: Commit**

```bash
git add docs/balance-monitoring.md
git commit -m "docs: add balance monitoring feature documentation

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## 计划完成

所有任务已定义完毕。实施计划已保存到 `docs/superpowers/plans/2026-06-04-epic-3-balance-monitoring.md`。

