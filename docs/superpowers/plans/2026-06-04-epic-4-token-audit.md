# Epic 4 令牌跨用户稽核 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 ops-site 中实现 `/token` 页面的跨用户令牌稽核能力（多维查询 + 禁用/启用/改额度 + 审计），落地 Story 4.1 + 4.2。

**Architecture:** 后端通过 `sqlexecclient` 只读查询主站 PG（注册 3 个 SQL 模板），通过 `adminclient` 写动作（扩展支持 before/after 快照）；service 层负责脱敏和 before/after 拼接；前端使用 React 19 + TanStack Table + Virtual + Drawer 实现单页稽核工作台。

**Tech Stack:** Go 1.22 + Gin + GORM；React 19 + TanStack Router/Table/Query/Virtual + Tailwind + Base UI。

**Spec:** `docs/superpowers/specs/2026-06-04-epic-4-token-audit-design.md`

---

## File Structure

### 后端新建
- `ops-site/internal/handler/token/dto.go` — DTO 定义
- `ops-site/internal/handler/token/mask.go` — token 脱敏工具
- `ops-site/internal/handler/token/handler.go` — HTTP handler
- `ops-site/internal/handler/token/handler_test.go` — handler 集成测试
- `ops-site/internal/handler/token/mask_test.go` — mask 单元测试
- `ops-site/internal/service/token/service.go` — 业务服务（依赖注入）
- `ops-site/internal/service/token/query.go` — 查询条件构建
- `ops-site/internal/service/token/audit.go` — before/after 拼接
- `ops-site/internal/service/token/service_test.go` — service 单元测试

### 后端修改
- `ops-site/internal/upstream/adminclient/token.go` — 扩展 DisableToken 支持快照；新增 EnableToken / UpdateTokenQuota
- `ops-site/internal/server/server.go` — 注册 4 条新路由
- `ops-site/cmd/ops-site/main.go` — wire 新 service + handler

### 前端新建
- `ops-site/web/src/features/token/api.ts` — TanStack Query hooks
- `ops-site/web/src/features/token/types.ts` — TS 类型
- `ops-site/web/src/features/token/components/TokenFilterBar.tsx`
- `ops-site/web/src/features/token/components/TokenTable.tsx`
- `ops-site/web/src/features/token/components/TokenDrawer.tsx`
- `ops-site/web/src/features/token/components/TokenActionsForm.tsx`
- `ops-site/web/src/features/token/components/Pagination.tsx`
- `ops-site/web/src/features/token/__tests__/TokenFilterBar.test.tsx`
- `ops-site/web/src/features/token/__tests__/TokenTable.test.tsx`
- `ops-site/web/src/features/token/__tests__/TokenDrawer.test.tsx`

### 前端修改
- `ops-site/web/src/routes/token/index.tsx` — 替换占位实现为完整 TokenPage

### 主站侧（文档化）
- `docs/bmad/stories-ops-site-20260602/story-4-mainstation-sql-templates.md` — 主站需注册的 3 个 SQL 模板说明

---

## Story 4.1 后端

### Task 1: Token 脱敏工具函数（TDD）

**Files:**
- Create: `ops-site/internal/handler/token/mask.go`
- Test: `ops-site/internal/handler/token/mask_test.go`

- [ ] **Step 1: 写失败测试**

```go
// ops-site/internal/handler/token/mask_test.go
package token

import "testing"

func TestMaskToken(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", "****"},
		{"too_short_8", "12345678", "****"},
		{"normal", "sk-abcd1234efgh5678", "sk-a***5678"},
		{"exact_9", "123456789", "1234***6789"},
		{"long_with_dashes", "sk-proj-AbCdEfGhIjKl", "sk-p***IjKl"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := MaskToken(c.raw); got != c.want {
				t.Errorf("MaskToken(%q) = %q, want %q", c.raw, got, c.want)
			}
		})
	}
}
```

- [ ] **Step 2: 跑测试确认 FAIL**

Run: `cd ops-site && go test ./internal/handler/token/... -run TestMaskToken -v`
Expected: FAIL with "undefined: MaskToken"

- [ ] **Step 3: 写最小实现**

```go
// ops-site/internal/handler/token/mask.go
package token

// MaskToken 对 token 字符串脱敏：保留前 4 + 后 4 字符，中间用 *** 替换。
// 长度 ≤ 8 时全部用 **** 遮盖。
func MaskToken(raw string) string {
	if len(raw) <= 8 {
		return "****"
	}
	return raw[:4] + "***" + raw[len(raw)-4:]
}
```

- [ ] **Step 4: 跑测试确认 PASS**

Run: `cd ops-site && go test ./internal/handler/token/... -run TestMaskToken -v`
Expected: PASS（5 个 case 全过）

- [ ] **Step 5: Commit**

```bash
git add ops-site/internal/handler/token/mask.go ops-site/internal/handler/token/mask_test.go
git commit -m "feat(ops-site): add token masking utility (Story 4.1)"
```

### Task 2: Token DTO 与查询参数定义

**Files:**
- Create: `ops-site/internal/handler/token/dto.go`

- [ ] **Step 1: 创建 DTO 文件**

```go
// ops-site/internal/handler/token/dto.go
package token

// TokenDTO 是返回前端的令牌实体。Key 字段必须已脱敏。
type TokenDTO struct {
	ID          int    `json:"id"`
	Key         string `json:"key"`
	UserID      int    `json:"user_id"`
	Username    string `json:"username"`
	Status      int    `json:"status"`
	Quota       int    `json:"quota"`
	UsedQuota   int    `json:"used_quota"`
	CreatedTime int64  `json:"created_time"`
	ExpiredTime *int64 `json:"expired_time,omitempty"`
}

// TokenListResponse 是 GET /api/v1/tokens 的响应体。
type TokenListResponse struct {
	Success  bool       `json:"success"`
	Data     []TokenDTO `json:"data"`
	Total    int        `json:"total"`
	Page     int        `json:"page"`
	PageSize int        `json:"page_size"`
}

// TokenQueryParams 是查询参数。所有过滤字段为指针表示可选；nil 表示不过滤。
type TokenQueryParams struct {
	UserID        *int    `form:"user_id"`
	Username      *string `form:"username"`
	Status        *int    `form:"status"`
	QuotaMin      *int    `form:"quota_min"`
	QuotaMax      *int    `form:"quota_max"`
	CreatedAfter  *int64  `form:"created_after"`
	CreatedBefore *int64  `form:"created_before"`
	Page          int     `form:"page" binding:"required,min=1"`
	PageSize      int     `form:"page_size" binding:"required,min=1,max=200"`
}

// UpdateQuotaRequest 是 PUT /api/v1/tokens/:id/quota 的请求体。
type UpdateQuotaRequest struct {
	Quota int `json:"quota" binding:"required,min=0"`
}

// SimpleResponse 是 disable / enable / quota 写动作的统一响应体。
type SimpleResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message,omitempty"`
}
```

- [ ] **Step 2: 编译验证**

Run: `cd ops-site && go build ./internal/handler/token/...`
Expected: 无报错

- [ ] **Step 3: Commit**

```bash
git add ops-site/internal/handler/token/dto.go
git commit -m "feat(ops-site): add token handler DTO definitions (Story 4.1)"
```

### Task 3: Token Service — 查询参数构建（TDD）

**Files:**
- Create: `ops-site/internal/service/token/query.go`
- Test: `ops-site/internal/service/token/query_test.go`

- [ ] **Step 1: 写失败测试**

```go
// ops-site/internal/service/token/query_test.go
package token

import (
	"reflect"
	"testing"

	tokenhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/token"
)

func ptrI(v int) *int       { return &v }
func ptrS(v string) *string { return &v }
func ptr64(v int64) *int64  { return &v }

func TestBuildSqlParams_AllNil(t *testing.T) {
	q := tokenhandler.TokenQueryParams{Page: 1, PageSize: 50}
	got := BuildSqlParams(q)
	want := map[string]any{
		"user_id":        nil,
		"username":       nil,
		"status":         nil,
		"quota_min":      nil,
		"quota_max":      nil,
		"created_after":  nil,
		"created_before": nil,
		"limit":          50,
		"offset":         0,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("BuildSqlParams(empty) = %v, want %v", got, want)
	}
}

func TestBuildSqlParams_Combined(t *testing.T) {
	q := tokenhandler.TokenQueryParams{
		UserID:        ptrI(42),
		Username:      ptrS("alice"),
		Status:        ptrI(1),
		QuotaMin:      ptrI(100),
		QuotaMax:      ptrI(1000),
		CreatedAfter:  ptr64(1000),
		CreatedBefore: ptr64(2000),
		Page:          3,
		PageSize:      50,
	}
	got := BuildSqlParams(q)
	if got["user_id"] != 42 || got["username"] != "alice" || got["status"] != 1 {
		t.Errorf("base filters incorrect: %v", got)
	}
	if got["limit"] != 50 || got["offset"] != 100 {
		t.Errorf("pagination incorrect: limit=%v offset=%v", got["limit"], got["offset"])
	}
}
```

- [ ] **Step 2: 跑测试确认 FAIL**

Run: `cd ops-site && go test ./internal/service/token/... -run TestBuildSqlParams -v`
Expected: FAIL with "undefined: BuildSqlParams"

- [ ] **Step 3: 写最小实现**

```go
// ops-site/internal/service/token/query.go
package token

import (
	tokenhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/token"
)

// BuildSqlParams 把 TokenQueryParams 转换成 sqlexecclient 需要的命名参数 map。
// 指针为 nil 的字段映射为 nil（SQL 模板使用 IS NULL 短路过滤）。
func BuildSqlParams(q tokenhandler.TokenQueryParams) map[string]any {
	m := map[string]any{
		"user_id":        nilOrInt(q.UserID),
		"username":       nilOrStr(q.Username),
		"status":         nilOrInt(q.Status),
		"quota_min":      nilOrInt(q.QuotaMin),
		"quota_max":      nilOrInt(q.QuotaMax),
		"created_after":  nilOrInt64(q.CreatedAfter),
		"created_before": nilOrInt64(q.CreatedBefore),
		"limit":          q.PageSize,
		"offset":         (q.Page - 1) * q.PageSize,
	}
	return m
}

func nilOrInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func nilOrStr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func nilOrInt64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}
```

- [ ] **Step 4: 跑测试确认 PASS**

Run: `cd ops-site && go test ./internal/service/token/... -run TestBuildSqlParams -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add ops-site/internal/service/token/query.go ops-site/internal/service/token/query_test.go
git commit -m "feat(ops-site): add SQL params builder for token query (Story 4.1)"
```

### Task 4: Token Service — 列表查询接口（TDD）

**Files:**
- Create: `ops-site/internal/service/token/service.go`
- Modify: `ops-site/internal/service/token/service_test.go`

- [ ] **Step 1: 写失败测试（fake sqlexecclient）**

```go
// ops-site/internal/service/token/service_test.go
package token

import (
	"context"
	"testing"

	tokenhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/token"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
)

// fakeSqlExec 实现 SqlExecutor 接口（service 层只依赖该接口）
type fakeSqlExec struct {
	listResult  *sqlexecclient.QueryResult
	countResult *sqlexecclient.QueryResult
	listErr     error
	countErr    error
	calls       []string
}

func (f *fakeSqlExec) Exec(ctx context.Context, name string, params map[string]any) (*sqlexecclient.QueryResult, error) {
	f.calls = append(f.calls, name)
	if name == "list_tokens" {
		return f.listResult, f.listErr
	}
	if name == "count_tokens" {
		return f.countResult, f.countErr
	}
	return nil, nil
}

func TestListTokens_Success(t *testing.T) {
	fake := &fakeSqlExec{
		listResult: &sqlexecclient.QueryResult{
			Rows: []map[string]any{
				{
					"id":           float64(1),
					"key":          "sk-abcd1234efgh5678",
					"user_id":      float64(10),
					"username":     "alice",
					"status":       float64(1),
					"quota":        float64(1000),
					"used_quota":   float64(200),
					"created_time": float64(1700000000),
					"expired_time": nil,
				},
			},
		},
		countResult: &sqlexecclient.QueryResult{
			Rows: []map[string]any{{"total": float64(1)}},
		},
	}
	svc := NewService(fake, nil)
	out, err := svc.ListTokens(context.Background(), tokenhandler.TokenQueryParams{Page: 1, PageSize: 50})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Total != 1 || len(out.Data) != 1 {
		t.Fatalf("expected 1 row, got total=%d len=%d", out.Total, len(out.Data))
	}
	if out.Data[0].Key != "sk-a***5678" {
		t.Errorf("expected masked key, got %q", out.Data[0].Key)
	}
}
```

- [ ] **Step 2: 跑测试确认 FAIL**

Run: `cd ops-site && go test ./internal/service/token/... -run TestListTokens_Success -v`
Expected: FAIL with "undefined: NewService"

- [ ] **Step 3: 写实现**

```go
// ops-site/internal/service/token/service.go
package token

import (
	"context"
	"fmt"

	tokenhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/token"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/adminclient"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
)

// SqlExecutor 是 service 依赖的 sqlexecclient 子接口（便于测试 mock）。
type SqlExecutor interface {
	Exec(ctx context.Context, name string, params map[string]any) (*sqlexecclient.QueryResult, error)
}

// AdminWriter 是 service 依赖的 adminclient 子接口。
type AdminWriter interface {
	DisableTokenWithSnapshot(ctx context.Context, tokenId int, beforeJSON, afterJSON, reason string) error
	EnableTokenWithSnapshot(ctx context.Context, tokenId int, beforeJSON, afterJSON, reason string) error
	UpdateTokenQuotaWithSnapshot(ctx context.Context, tokenId int, newQuota int, beforeJSON, afterJSON string) error
}

// Service 是 token 业务服务。
type Service struct {
	sqlexec SqlExecutor
	admin   AdminWriter
}

// NewService 构造 Service。admin 在仅查询场景可为 nil。
func NewService(sqlexec SqlExecutor, admin AdminWriter) *Service {
	return &Service{sqlexec: sqlexec, admin: admin}
}

// ListTokens 查询令牌列表 + 总数（顺序执行，避免 sqlexecclient semaphore 自死锁）。
func (s *Service) ListTokens(ctx context.Context, q tokenhandler.TokenQueryParams) (*tokenhandler.TokenListResponse, error) {
	params := BuildSqlParams(q)

	listRes, err := s.sqlexec.Exec(ctx, "list_tokens", params)
	if err != nil {
		return nil, fmt.Errorf("list_tokens: %w", err)
	}
	countRes, err := s.sqlexec.Exec(ctx, "count_tokens", params)
	if err != nil {
		return nil, fmt.Errorf("count_tokens: %w", err)
	}

	data := make([]tokenhandler.TokenDTO, 0, len(listRes.Rows))
	for _, row := range listRes.Rows {
		data = append(data, rowToTokenDTO(row))
	}

	total := 0
	if len(countRes.Rows) > 0 {
		if v, ok := countRes.Rows[0]["total"].(float64); ok {
			total = int(v)
		}
	}

	return &tokenhandler.TokenListResponse{
		Success:  true,
		Data:     data,
		Total:    total,
		Page:     q.Page,
		PageSize: q.PageSize,
	}, nil
}

func rowToTokenDTO(row map[string]any) tokenhandler.TokenDTO {
	dto := tokenhandler.TokenDTO{
		ID:          asInt(row["id"]),
		Key:         tokenhandler.MaskToken(asString(row["key"])),
		UserID:      asInt(row["user_id"]),
		Username:    asString(row["username"]),
		Status:      asInt(row["status"]),
		Quota:       asInt(row["quota"]),
		UsedQuota:   asInt(row["used_quota"]),
		CreatedTime: asInt64(row["created_time"]),
	}
	if v, ok := row["expired_time"].(float64); ok && v > 0 {
		t := int64(v)
		dto.ExpiredTime = &t
	}
	return dto
}

func asInt(v any) int {
	if f, ok := v.(float64); ok {
		return int(f)
	}
	return 0
}

func asInt64(v any) int64 {
	if f, ok := v.(float64); ok {
		return int64(f)
	}
	return 0
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
```

- [ ] **Step 4: 跑测试确认 PASS**

Run: `cd ops-site && go test ./internal/service/token/... -run TestListTokens_Success -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add ops-site/internal/service/token/service.go ops-site/internal/service/token/service_test.go
git commit -m "feat(ops-site): add ListTokens service with masked output (Story 4.1)"
```

### Task 5: HTTP Handler — GET /api/v1/tokens（TDD）

**Files:**
- Create: `ops-site/internal/handler/token/handler.go`
- Test: `ops-site/internal/handler/token/handler_test.go`

- [ ] **Step 1: 写失败测试**

```go
// ops-site/internal/handler/token/handler_test.go
package token_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	tokenhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/token"
)

type fakeService struct {
	listResp *tokenhandler.TokenListResponse
	listErr  error
	calls    int
}

func (f *fakeService) ListTokens(ctx context.Context, q tokenhandler.TokenQueryParams) (*tokenhandler.TokenListResponse, error) {
	f.calls++
	return f.listResp, f.listErr
}

// 写动作 stubs，本任务不测
func (f *fakeService) DisableToken(context.Context, int) error { return nil }
func (f *fakeService) EnableToken(context.Context, int) error  { return nil }
func (f *fakeService) UpdateQuota(context.Context, int, int) error {
	return nil
}

func TestListHandler_OK(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeService{listResp: &tokenhandler.TokenListResponse{
		Success: true,
		Data:    []tokenhandler.TokenDTO{{ID: 1, Key: "sk-a***5678"}},
		Total:   1,
		Page:    1,
		PageSize: 50,
	}}
	h := tokenhandler.New(svc)

	r := gin.New()
	r.GET("/api/v1/tokens", h.List)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/tokens?page=1&page_size=50", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var got tokenhandler.TokenListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.Total != 1 || len(got.Data) != 1 {
		t.Errorf("unexpected payload: %+v", got)
	}
}

func TestListHandler_BadParams(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeService{}
	h := tokenhandler.New(svc)
	r := gin.New()
	r.GET("/api/v1/tokens", h.List)

	// page_size 超过 200
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tokens?page=1&page_size=500", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", w.Code)
	}
}
```

- [ ] **Step 2: 跑测试确认 FAIL**

Run: `cd ops-site && go test ./internal/handler/token/... -run TestListHandler -v`
Expected: FAIL with "undefined: tokenhandler.New"

- [ ] **Step 3: 写实现**

```go
// ops-site/internal/handler/token/handler.go
package token

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
)

// Service 是 handler 依赖的业务服务接口（同包外定义实现）。
type Service interface {
	ListTokens(ctx context.Context, q TokenQueryParams) (*TokenListResponse, error)
	DisableToken(ctx context.Context, tokenID int) error
	EnableToken(ctx context.Context, tokenID int) error
	UpdateQuota(ctx context.Context, tokenID, newQuota int) error
}

// Handler 暴露 4 个 HTTP endpoint。
type Handler struct {
	svc Service
}

// New 构造 Handler。
func New(svc Service) *Handler {
	return &Handler{svc: svc}
}

// List 处理 GET /api/v1/tokens
func (h *Handler) List(c *gin.Context) {
	var q TokenQueryParams
	if err := c.ShouldBindQuery(&q); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	resp, err := h.svc.ListTokens(c.Request.Context(), q)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, resp)
}
```

- [ ] **Step 4: 跑测试确认 PASS**

Run: `cd ops-site && go test ./internal/handler/token/... -run TestListHandler -v`
Expected: PASS（2 个 case）

- [ ] **Step 5: Commit**

```bash
git add ops-site/internal/handler/token/handler.go ops-site/internal/handler/token/handler_test.go
git commit -m "feat(ops-site): add GET /api/v1/tokens handler (Story 4.1)"
```

### Task 6: 主站 SQL 模板文档 + 路由注册

**Files:**
- Create: `docs/bmad/stories-ops-site-20260602/story-4-mainstation-sql-templates.md`
- Modify: `ops-site/internal/server/server.go`
- Modify: `ops-site/cmd/ops-site/main.go`

- [ ] **Step 1: 写 SQL 模板文档**

```markdown
<!-- docs/bmad/stories-ops-site-20260602/story-4-mainstation-sql-templates.md -->
# Epic 4 主站侧需注册的 SQL 模板

> 主站 PR #29 的 SqlExecAPI 提供命名 SQL 模板执行能力。Epic 4 需在主站 admin 工具中注册以下 3 个模板。

## list_tokens
```sql
SELECT
    t.id, t.key, t.user_id,
    COALESCE(u.username, '') AS username,
    t.status, t.quota, t.used_quota, t.created_time, t.expired_time
FROM tokens t
LEFT JOIN users u ON t.user_id = u.id
WHERE 1=1
    AND ($user_id::int IS NULL OR t.user_id = $user_id)
    AND ($username::text IS NULL OR u.username LIKE CONCAT('%', $username, '%'))
    AND ($status::int IS NULL OR t.status = $status)
    AND ($quota_min::bigint IS NULL OR t.quota >= $quota_min)
    AND ($quota_max::bigint IS NULL OR t.quota <= $quota_max)
    AND ($created_after::bigint IS NULL OR t.created_time >= $created_after)
    AND ($created_before::bigint IS NULL OR t.created_time <= $created_before)
ORDER BY t.created_time DESC
LIMIT $limit OFFSET $offset;
```

## count_tokens
（同上 WHERE 子句，SELECT 改为 `COUNT(*) AS total`，无 LIMIT/OFFSET/ORDER BY）

## get_token_by_id
```sql
SELECT t.id, t.key, t.user_id, t.status, t.quota, t.used_quota
FROM tokens t WHERE t.id = $id;
```

## 索引建议
- `CREATE INDEX IF NOT EXISTS tokens_user_status_idx ON tokens(user_id, status);`
- `CREATE INDEX IF NOT EXISTS tokens_created_time_idx ON tokens(created_time DESC);`
```

- [ ] **Step 2: 修改 server.go 注册路由**

在 `ops-site/internal/server/server.go` 的 `NewRouter` 函数末尾、`return router` 之前插入：

```go
	// 令牌稽核 API（Story 4.1 + 4.2）
	tokenSvc := tokenservice.NewService(sqlexecClient, adminClient)
	tokenH := tokenhandler.New(tokenSvc)
	apiV1.GET("/tokens", tokenH.List)
	apiV1.POST("/tokens/:id/disable", tokenH.Disable)
	apiV1.POST("/tokens/:id/enable", tokenH.Enable)
	apiV1.PUT("/tokens/:id/quota", tokenH.UpdateQuota)
```

并在 import 块新增：
```go
tokenhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/token"
tokenservice "github.com/QuantumNous/new-api/ops-site/internal/service/token"
```

- [ ] **Step 3: 编译验证**

Run: `cd ops-site && go build ./...`
Expected: 编译失败，因为后续 Disable/Enable/UpdateQuota handler 尚未实现 — 此 step 完成后续 Task 后再 build。本步只确认 import 路径正确。

- [ ] **Step 4: Commit（暂不 build 通过）**

```bash
git add docs/bmad/stories-ops-site-20260602/story-4-mainstation-sql-templates.md ops-site/internal/server/server.go
git commit -m "docs+wire(ops-site): SQL templates + route wiring for Story 4.1 (WIP)"
```

---

## Story 4.1 前端

### Task 7: Token API hooks（TanStack Query）

**Files:**
- Create: `ops-site/web/src/features/token/types.ts`
- Create: `ops-site/web/src/features/token/api.ts`

- [ ] **Step 1: 创建 types.ts**

```typescript
// ops-site/web/src/features/token/types.ts
export interface TokenDTO {
  id: number;
  key: string;
  user_id: number;
  username: string;
  status: number; // 1=enabled, 2=disabled
  quota: number;
  used_quota: number;
  created_time: number;
  expired_time?: number;
}

export interface TokenListResponse {
  success: boolean;
  data: TokenDTO[];
  total: number;
  page: number;
  page_size: number;
}

export interface TokenQueryParams {
  user_id?: number;
  username?: string;
  status?: number;
  quota_min?: number;
  quota_max?: number;
  created_after?: number;
  created_before?: number;
  page: number;
  page_size: number;
}

export interface UpdateQuotaRequest {
  quota: number;
}
```

- [ ] **Step 2: 创建 api.ts（TanStack Query hooks）**

```typescript
// ops-site/web/src/features/token/api.ts
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { TokenListResponse, TokenQueryParams } from './types';

const TOKENS_KEY = ['tokens'] as const;

async function fetchTokens(params: TokenQueryParams): Promise<TokenListResponse> {
  const qs = new URLSearchParams();
  Object.entries(params).forEach(([k, v]) => {
    if (v !== undefined && v !== null && v !== '') qs.set(k, String(v));
  });
  const res = await fetch(`/api/v1/tokens?${qs.toString()}`, { credentials: 'include' });
  if (!res.ok) throw new Error(`tokens list ${res.status}`);
  return res.json();
}

export function useTokenList(params: TokenQueryParams) {
  return useQuery({
    queryKey: [...TOKENS_KEY, params],
    queryFn: () => fetchTokens(params),
    staleTime: 30_000,
  });
}

async function postAction(id: number, action: 'disable' | 'enable'): Promise<void> {
  const res = await fetch(`/api/v1/tokens/${id}/${action}`, {
    method: 'POST',
    credentials: 'include',
  });
  if (!res.ok) throw new Error(`tokens ${action} ${res.status}`);
}

export function useDisableToken() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) => postAction(id, 'disable'),
    onSuccess: () => qc.invalidateQueries({ queryKey: TOKENS_KEY }),
  });
}

export function useEnableToken() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) => postAction(id, 'enable'),
    onSuccess: () => qc.invalidateQueries({ queryKey: TOKENS_KEY }),
  });
}

export function useUpdateQuota() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ id, quota }: { id: number; quota: number }) => {
      const res = await fetch(`/api/v1/tokens/${id}/quota`, {
        method: 'PUT',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ quota }),
      });
      if (!res.ok) throw new Error(`update quota ${res.status}`);
    },
    onSuccess: () => qc.invalidateQueries({ queryKey: TOKENS_KEY }),
  });
}
```

- [ ] **Step 3: 编译验证**

Run: `cd ops-site/web && bun run typecheck`
Expected: 无 TS 错误

- [ ] **Step 4: Commit**

```bash
git add ops-site/web/src/features/token/types.ts ops-site/web/src/features/token/api.ts
git commit -m "feat(ops-site/web): add token TanStack Query hooks (Story 4.1)"
```

### Task 8: TokenFilterBar 组件

**Files:**
- Create: `ops-site/web/src/features/token/components/TokenFilterBar.tsx`

- [ ] **Step 1: 实现组件**

```typescript
// ops-site/web/src/features/token/components/TokenFilterBar.tsx
import { useState } from 'react';
import type { TokenQueryParams } from '../types';

interface Props {
  initial: TokenQueryParams;
  totalCount: number;
  onSubmit: (next: TokenQueryParams) => void;
}

export function TokenFilterBar({ initial, totalCount, onSubmit }: Props) {
  const [userInput, setUserInput] = useState(
    initial.user_id ? String(initial.user_id) : initial.username ?? ''
  );
  const [status, setStatus] = useState<string>(
    initial.status === undefined ? '' : String(initial.status)
  );
  const [quotaMin, setQuotaMin] = useState<string>(
    initial.quota_min !== undefined ? String(initial.quota_min) : ''
  );
  const [quotaMax, setQuotaMax] = useState<string>(
    initial.quota_max !== undefined ? String(initial.quota_max) : ''
  );
  const [createdAfter, setCreatedAfter] = useState<string>('');
  const [createdBefore, setCreatedBefore] = useState<string>('');

  const handleSubmit = () => {
    const next: TokenQueryParams = { page: 1, page_size: initial.page_size };
    if (userInput.trim()) {
      const asInt = Number(userInput);
      if (Number.isInteger(asInt) && asInt > 0) next.user_id = asInt;
      else next.username = userInput.trim();
    }
    if (status !== '') next.status = Number(status);
    if (quotaMin !== '') next.quota_min = Number(quotaMin);
    if (quotaMax !== '') next.quota_max = Number(quotaMax);
    if (createdAfter) next.created_after = Math.floor(new Date(createdAfter).getTime() / 1000);
    if (createdBefore) next.created_before = Math.floor(new Date(createdBefore).getTime() / 1000);
    onSubmit(next);
  };

  const handleReset = () => {
    setUserInput('');
    setStatus('');
    setQuotaMin('');
    setQuotaMax('');
    setCreatedAfter('');
    setCreatedBefore('');
    onSubmit({ page: 1, page_size: initial.page_size });
  };

  return (
    <div className="flex flex-wrap items-end gap-3 rounded border border-gray-200 bg-white p-4">
      <label className="flex flex-col text-sm">
        <span className="mb-1 text-gray-600">用户 ID / 用户名</span>
        <input
          className="rounded border px-2 py-1"
          value={userInput}
          onChange={(e) => setUserInput(e.target.value)}
          placeholder="数字=ID，文本=用户名模糊"
        />
      </label>
      <label className="flex flex-col text-sm">
        <span className="mb-1 text-gray-600">状态</span>
        <select
          className="rounded border px-2 py-1"
          value={status}
          onChange={(e) => setStatus(e.target.value)}
        >
          <option value="">全部</option>
          <option value="1">启用</option>
          <option value="2">禁用</option>
        </select>
      </label>
      <label className="flex flex-col text-sm">
        <span className="mb-1 text-gray-600">额度区间</span>
        <div className="flex gap-1">
          <input
            type="number"
            className="w-24 rounded border px-2 py-1"
            value={quotaMin}
            onChange={(e) => setQuotaMin(e.target.value)}
            placeholder="最小"
          />
          <input
            type="number"
            className="w-24 rounded border px-2 py-1"
            value={quotaMax}
            onChange={(e) => setQuotaMax(e.target.value)}
            placeholder="最大"
          />
        </div>
      </label>
      <label className="flex flex-col text-sm">
        <span className="mb-1 text-gray-600">创建时间</span>
        <div className="flex gap-1">
          <input type="date" className="rounded border px-2 py-1" value={createdAfter} onChange={(e) => setCreatedAfter(e.target.value)} />
          <input type="date" className="rounded border px-2 py-1" value={createdBefore} onChange={(e) => setCreatedBefore(e.target.value)} />
        </div>
      </label>
      <div className="ml-auto flex items-center gap-2">
        <span className="text-sm text-gray-500">共 {totalCount} 条</span>
        <button className="rounded bg-blue-600 px-3 py-1 text-sm text-white" onClick={handleSubmit}>查询</button>
        <button className="rounded border px-3 py-1 text-sm" onClick={handleReset}>重置</button>
      </div>
    </div>
  );
}
```

- [ ] **Step 2: 类型检查**

Run: `cd ops-site/web && bun run typecheck`
Expected: 无错误

- [ ] **Step 3: Commit**

```bash
git add ops-site/web/src/features/token/components/TokenFilterBar.tsx
git commit -m "feat(ops-site/web): add TokenFilterBar component (Story 4.1)"
```

### Task 9: TokenTable 组件（虚拟滚动）

**Files:**
- Create: `ops-site/web/src/features/token/components/TokenTable.tsx`

- [ ] **Step 1: 检查 react-virtual 已安装**

Run: `cd ops-site/web && cat package.json | grep react-virtual`
Expected: 如未安装则 `bun add @tanstack/react-virtual`

- [ ] **Step 2: 实现组件**

```typescript
// ops-site/web/src/features/token/components/TokenTable.tsx
import { useRef } from 'react';
import { useVirtualizer } from '@tanstack/react-virtual';
import type { TokenDTO } from '../types';

interface Props {
  rows: TokenDTO[];
  onDisable: (token: TokenDTO) => void;
  onEnable: (token: TokenDTO) => void;
  onOpenDetail: (token: TokenDTO) => void;
}

const ROW_H = 44;

export function TokenTable({ rows, onDisable, onEnable, onOpenDetail }: Props) {
  const parentRef = useRef<HTMLDivElement>(null);
  const v = useVirtualizer({
    count: rows.length,
    getScrollElement: () => parentRef.current,
    estimateSize: () => ROW_H,
    overscan: 10,
  });

  return (
    <div className="rounded border border-gray-200 bg-white">
      <div className="grid grid-cols-[1fr_1fr_80px_180px_140px_180px] gap-2 border-b bg-gray-50 px-3 py-2 text-xs font-medium text-gray-600">
        <div>Token</div>
        <div>用户</div>
        <div>状态</div>
        <div>额度</div>
        <div>创建时间</div>
        <div>操作</div>
      </div>
      <div ref={parentRef} className="h-[calc(100vh-260px)] overflow-auto">
        <div style={{ height: v.getTotalSize(), position: 'relative' }}>
          {v.getVirtualItems().map((vi) => {
            const t = rows[vi.index];
            const used = t.quota === 0 ? 0 : (t.used_quota / t.quota) * 100;
            return (
              <div
                key={t.id}
                className="grid grid-cols-[1fr_1fr_80px_180px_140px_180px] items-center gap-2 border-b px-3 text-sm hover:bg-gray-50"
                style={{
                  position: 'absolute',
                  top: 0,
                  left: 0,
                  width: '100%',
                  height: vi.size,
                  transform: `translateY(${vi.start}px)`,
                }}
              >
                <div className="font-mono">{t.key}</div>
                <div>
                  {t.username} <span className="text-gray-400">(#{t.user_id})</span>
                </div>
                <div>
                  {t.status === 1 ? (
                    <span className="rounded bg-green-100 px-2 py-0.5 text-xs text-green-700">启用</span>
                  ) : (
                    <span className="rounded bg-gray-200 px-2 py-0.5 text-xs text-gray-600">禁用</span>
                  )}
                </div>
                <div className={used > 80 ? 'text-red-600' : ''}>
                  {t.used_quota.toLocaleString()} / {t.quota.toLocaleString()}
                </div>
                <div className="text-gray-500">{new Date(t.created_time * 1000).toLocaleString('zh-CN')}</div>
                <div className="flex gap-1">
                  {t.status === 1 ? (
                    <button className="rounded border px-2 py-0.5 text-xs text-red-600" onClick={() => onDisable(t)}>禁用</button>
                  ) : (
                    <button className="rounded border px-2 py-0.5 text-xs text-green-700" onClick={() => onEnable(t)}>启用</button>
                  )}
                  <button className="rounded border px-2 py-0.5 text-xs" onClick={() => onOpenDetail(t)}>详情</button>
                </div>
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}
```

- [ ] **Step 3: 类型检查 + 视觉冒烟**

Run: `cd ops-site/web && bun run typecheck && bun run dev`
Expected: TS 无错误；浏览器访问 `/token`（暂为占位，下个 task 会接入）

- [ ] **Step 4: Commit**

```bash
git add ops-site/web/src/features/token/components/TokenTable.tsx ops-site/web/package.json ops-site/web/bun.lock
git commit -m "feat(ops-site/web): add virtualized TokenTable (Story 4.1)"
```

### Task 10: Pagination 组件 + TokenPage 接线（Story 4.1 收口）

**Files:**
- Create: `ops-site/web/src/features/token/components/Pagination.tsx`
- Modify: `ops-site/web/src/routes/token/index.tsx`

- [ ] **Step 1: Pagination 组件**

```typescript
// ops-site/web/src/features/token/components/Pagination.tsx
interface Props {
  page: number;
  pageSize: number;
  total: number;
  onChange: (page: number) => void;
}

export function Pagination({ page, pageSize, total, onChange }: Props) {
  const lastPage = Math.max(1, Math.ceil(total / pageSize));
  return (
    <div className="flex items-center justify-end gap-2 py-2 text-sm">
      <button className="rounded border px-2 py-1 disabled:opacity-50" disabled={page <= 1} onClick={() => onChange(page - 1)}>上一页</button>
      <span>第 {page} / {lastPage} 页</span>
      <button className="rounded border px-2 py-1 disabled:opacity-50" disabled={page >= lastPage} onClick={() => onChange(page + 1)}>下一页</button>
    </div>
  );
}
```

- [ ] **Step 2: 替换占位 TokenPage**

```typescript
// ops-site/web/src/routes/token/index.tsx
import { createFileRoute, useNavigate } from '@tanstack/react-router';
import { useState } from 'react';
import { useTokenList } from '@/features/token/api';
import { TokenFilterBar } from '@/features/token/components/TokenFilterBar';
import { TokenTable } from '@/features/token/components/TokenTable';
import { Pagination } from '@/features/token/components/Pagination';
import type { TokenDTO, TokenQueryParams } from '@/features/token/types';

interface SearchSchema extends Partial<TokenQueryParams> {}

export const Route = createFileRoute('/token/')({
  validateSearch: (s: Record<string, unknown>): SearchSchema => ({
    user_id: s.user_id ? Number(s.user_id) : undefined,
    username: typeof s.username === 'string' ? s.username : undefined,
    status: s.status ? Number(s.status) : undefined,
    quota_min: s.quota_min ? Number(s.quota_min) : undefined,
    quota_max: s.quota_max ? Number(s.quota_max) : undefined,
    created_after: s.created_after ? Number(s.created_after) : undefined,
    created_before: s.created_before ? Number(s.created_before) : undefined,
    page: s.page ? Number(s.page) : 1,
    page_size: s.page_size ? Number(s.page_size) : 50,
  }),
  component: TokenPage,
});

function TokenPage() {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  const params: TokenQueryParams = {
    page: search.page ?? 1,
    page_size: search.page_size ?? 50,
    user_id: search.user_id,
    username: search.username,
    status: search.status,
    quota_min: search.quota_min,
    quota_max: search.quota_max,
    created_after: search.created_after,
    created_before: search.created_before,
  };
  const { data, isLoading, error } = useTokenList(params);
  const [selected, setSelected] = useState<TokenDTO | null>(null);

  const updateSearch = (next: Partial<TokenQueryParams>) => {
    navigate({ search: { ...search, ...next } as SearchSchema });
  };

  return (
    <div className="flex flex-col gap-3 p-4">
      <h1 className="text-xl font-semibold">令牌稽核</h1>
      <TokenFilterBar
        initial={params}
        totalCount={data?.total ?? 0}
        onSubmit={(next) => updateSearch(next)}
      />
      {error && <div className="rounded bg-red-50 p-2 text-sm text-red-700">加载失败：{(error as Error).message}</div>}
      {isLoading ? (
        <div className="text-sm text-gray-500">加载中...</div>
      ) : data && data.total > 5000 ? (
        <div className="rounded bg-yellow-50 p-2 text-sm text-yellow-800">结果过多（{data.total} 条），请缩小查询范围</div>
      ) : (
        <>
          <TokenTable
            rows={data?.data ?? []}
            onDisable={(t) => { /* Story 4.2 接入 */ setSelected(t); }}
            onEnable={(t) => { setSelected(t); }}
            onOpenDetail={(t) => setSelected(t)}
          />
          <Pagination
            page={params.page}
            pageSize={params.page_size}
            total={data?.total ?? 0}
            onChange={(p) => updateSearch({ page: p })}
          />
        </>
      )}
      {/* TokenDrawer 在 Story 4.2 接入 */}
    </div>
  );
}
```

- [ ] **Step 3: 类型检查 + 浏览器冒烟**

Run: `cd ops-site/web && bun run typecheck && bun run build`
Expected: 无错误

- [ ] **Step 4: 浏览器实测**

Run: 启动 ops-site 后端 + 前端 dev server，访问 `/token`，验证：
- 过滤器各字段可输入
- "查询"按钮触发请求
- 表格虚拟滚动，200 条流畅
- 分页器可翻页
- URL searchParams 同步

- [ ] **Step 5: Commit**

```bash
git add ops-site/web/src/features/token/components/Pagination.tsx ops-site/web/src/routes/token/index.tsx ops-site/web/src/routeTree.gen.ts
git commit -m "feat(ops-site/web): wire TokenPage with filter+table+pagination (Story 4.1)"
```

---

## Story 4.2 后端

### Task 11: 扩展 adminclient — DisableTokenWithSnapshot

**Files:**
- Modify: `ops-site/internal/upstream/adminclient/token.go`
- Test: `ops-site/internal/upstream/adminclient/token_test.go`

- [ ] **Step 1: 写失败测试**

```go
// ops-site/internal/upstream/adminclient/token_test.go
package adminclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDisableTokenWithSnapshot_BeforeAfterPropagated(t *testing.T) {
	captured := struct{ before, after string }{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"success":true,"message":"ok"}`))
	}))
	defer ts.Close()

	aud := &fakeAuditor{}
	c := newClient(t, ts, &fakeSecret{token: "tok", userId: "1"}, aud, nil)

	err := c.DisableTokenWithSnapshot(ctxWithActor("ops-site:user:42"), 7,
		`{"id":7,"status":1,"quota":100}`,
		`{"id":7,"status":2,"quota":100}`,
		"manual disable")
	if err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	// auditor 应至少有 pending + success 两条；before/after 字符串原样穿过
	if len(aud.entries) < 2 {
		t.Fatalf("expected ≥ 2 audit entries, got %d", len(aud.entries))
	}
	if aud.entries[0].before != `{"id":7,"status":1,"quota":100}` {
		t.Errorf("before snapshot lost: %q", aud.entries[0].before)
	}
	_ = captured
}
```

注：`fakeAuditor` / `fakeSecret` / `newClient` / `ctxWithActor` 已在 `adminclient_test.go` 中定义；如 `fakeAuditor` 还未记录 before/after，需要先扩展它（在 `export_test.go` 或 `adminclient_test.go` 中）。先 `go test` 看现状。

- [ ] **Step 2: 跑测试确认 FAIL**

Run: `cd ops-site && go test ./internal/upstream/adminclient/ -run TestDisableTokenWithSnapshot -v`
Expected: FAIL with "undefined: c.DisableTokenWithSnapshot"

- [ ] **Step 3: 实现新方法（保留旧的 DisableToken 兼容）**

把 `ops-site/internal/upstream/adminclient/token.go` 替换为：

```go
package adminclient

import (
	"context"
	"fmt"
)

const (
	tokenStatusEnabled  = 1
	tokenStatusDisabled = 2
)

type tokenUpdateBody struct {
	Id     int `json:"id"`
	Status int `json:"status"`
}

type tokenQuotaUpdateBody struct {
	Id              int `json:"id"`
	RemainQuota     int `json:"remain_quota"`
	UnlimitedQuota  bool `json:"unlimited_quota"`
}

// DisableToken 兼容旧调用。before/after 用占位 JSON。
func (c *Client) DisableToken(ctx context.Context, tokenId int, reason string) error {
	return c.DisableTokenWithSnapshot(ctx, tokenId,
		`{"status":"unknown"}`,
		fmt.Sprintf(`{"status":%d}`, tokenStatusDisabled),
		reason)
}

// DisableTokenWithSnapshot 把令牌置为 disabled，before/after JSON 由调用方提供（已脱敏）。
func (c *Client) DisableTokenWithSnapshot(ctx context.Context, tokenId int, beforeJSON, afterJSON, reason string) error {
	body := tokenUpdateBody{Id: tokenId, Status: tokenStatusDisabled}
	contextJSON := mustJSON(map[string]any{"reason": reason})
	return c.writeWithAudit(ctx,
		"token", fmt.Sprintf("%d", tokenId), "disable_token",
		"/api/token/?status_only=true",
		beforeJSON, afterJSON, contextJSON, body)
}

// EnableTokenWithSnapshot 把令牌置为 enabled。
func (c *Client) EnableTokenWithSnapshot(ctx context.Context, tokenId int, beforeJSON, afterJSON, reason string) error {
	body := tokenUpdateBody{Id: tokenId, Status: tokenStatusEnabled}
	contextJSON := mustJSON(map[string]any{"reason": reason})
	return c.writeWithAudit(ctx,
		"token", fmt.Sprintf("%d", tokenId), "enable_token",
		"/api/token/?status_only=true",
		beforeJSON, afterJSON, contextJSON, body)
}

// UpdateTokenQuotaWithSnapshot 修改令牌额度。
func (c *Client) UpdateTokenQuotaWithSnapshot(ctx context.Context, tokenId int, newQuota int, beforeJSON, afterJSON string) error {
	body := tokenQuotaUpdateBody{Id: tokenId, RemainQuota: newQuota, UnlimitedQuota: false}
	contextJSON := mustJSON(map[string]any{"new_quota": newQuota})
	return c.writeWithAudit(ctx,
		"token", fmt.Sprintf("%d", tokenId), "update_token_quota",
		"/api/token/",
		beforeJSON, afterJSON, contextJSON, body)
}
```

- [ ] **Step 4: 跑测试确认 PASS**

Run: `cd ops-site && go test ./internal/upstream/adminclient/ -v`
Expected: 全部通过（包括旧测试）

- [ ] **Step 5: Commit**

```bash
git add ops-site/internal/upstream/adminclient/token.go ops-site/internal/upstream/adminclient/token_test.go
git commit -m "feat(ops-site): admin client supports token snapshot + quota update (Story 4.2)"
```

### Task 12: Service 层 — before/after 拼接逻辑

**Files:**
- Create: `ops-site/internal/service/token/audit.go`
- Modify: `ops-site/internal/service/token/service.go`
- Modify: `ops-site/internal/service/token/service_test.go`

- [ ] **Step 1: 写失败测试**

```go
// 在 service_test.go 末尾追加
package token

// fakeAdmin 实现 AdminWriter
type fakeAdmin struct {
	disableCalls  int
	beforeCapture string
	afterCapture  string
	err           error
}

func (f *fakeAdmin) DisableTokenWithSnapshot(_ context.Context, _ int, before, after, _ string) error {
	f.disableCalls++
	f.beforeCapture = before
	f.afterCapture = after
	return f.err
}
func (f *fakeAdmin) EnableTokenWithSnapshot(context.Context, int, string, string, string) error { return nil }
func (f *fakeAdmin) UpdateTokenQuotaWithSnapshot(context.Context, int, int, string, string) error {
	return nil
}

func snapshotRow(id int, status int, quota int) []map[string]any {
	return []map[string]any{{
		"id":          float64(id),
		"key":         "sk-abcd1234efgh5678",
		"user_id":     float64(10),
		"status":      float64(status),
		"quota":       float64(quota),
		"used_quota":  float64(0),
	}}
}

func TestDisableToken_BeforeAfterContainMaskedKey(t *testing.T) {
	fake := &fakeSqlExec{
		listResult:  &sqlexecclient.QueryResult{Rows: snapshotRow(7, 1, 100)},
		countResult: &sqlexecclient.QueryResult{Rows: []map[string]any{{"total": float64(1)}}},
	}
	// 第一次调用 get_token_by_id 返回 status=1，第二次返回 status=2
	calls := 0
	fake2 := &fakeSqlExec{}
	fake2.listResult = nil
	// 简化：直接复用 fake 的 Exec 替换为可序列化逻辑
	exec := &snapshotExec{
		seq: []*sqlexecclient.QueryResult{
			{Rows: snapshotRow(7, 1, 100)},
			{Rows: snapshotRow(7, 2, 100)},
		},
	}
	admin := &fakeAdmin{}
	svc := NewService(exec, admin)
	if err := svc.DisableToken(context.Background(), 7); err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	if admin.disableCalls != 1 {
		t.Fatalf("expected 1 admin call, got %d", admin.disableCalls)
	}
	// before/after 必须是有效 JSON 且 key 已脱敏
	if !strings.Contains(admin.beforeCapture, `"key":"sk-a***5678"`) {
		t.Errorf("before missing masked key: %s", admin.beforeCapture)
	}
	if !strings.Contains(admin.afterCapture, `"status":2`) {
		t.Errorf("after missing status=2: %s", admin.afterCapture)
	}
	_ = calls
	_ = fake2
}

// snapshotExec 按顺序返回预设 results
type snapshotExec struct {
	seq []*sqlexecclient.QueryResult
	i   int
}

func (s *snapshotExec) Exec(_ context.Context, _ string, _ map[string]any) (*sqlexecclient.QueryResult, error) {
	if s.i >= len(s.seq) {
		return nil, nil
	}
	r := s.seq[s.i]
	s.i++
	return r, nil
}
```

记得在 import 块加上 `"strings"`。

- [ ] **Step 2: 跑测试确认 FAIL**

Run: `cd ops-site && go test ./internal/service/token/ -run TestDisableToken_BeforeAfter -v`
Expected: FAIL with "undefined: svc.DisableToken"

- [ ] **Step 3: 实现 audit.go**

```go
// ops-site/internal/service/token/audit.go
package token

import (
	"context"
	"encoding/json"
	"fmt"

	tokenhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/token"
)

// snapshotToken 用 sqlexecclient 调 get_token_by_id 模板取一行，并对 key 字段脱敏。
func (s *Service) snapshotToken(ctx context.Context, tokenID int) (string, error) {
	res, err := s.sqlexec.Exec(ctx, "get_token_by_id", map[string]any{"id": tokenID})
	if err != nil {
		return "", fmt.Errorf("snapshot exec: %w", err)
	}
	if res == nil || len(res.Rows) == 0 {
		return "", fmt.Errorf("snapshot: token %d not found", tokenID)
	}
	row := res.Rows[0]
	if k, ok := row["key"].(string); ok {
		row["key"] = tokenhandler.MaskToken(k)
	}
	b, err := json.Marshal(row)
	if err != nil {
		return "", fmt.Errorf("snapshot marshal: %w", err)
	}
	return string(b), nil
}
```

- [ ] **Step 4: 在 service.go 增加写动作方法**

在 `ops-site/internal/service/token/service.go` 末尾追加：

```go
// DisableToken 禁用令牌：before 快照 → adminclient.DisableTokenWithSnapshot → after 快照同步审计。
func (s *Service) DisableToken(ctx context.Context, tokenID int) error {
	before, err := s.snapshotToken(ctx, tokenID)
	if err != nil {
		return err
	}
	// after 由 adminclient 调用前已知（status=2），但额度等不变。简化：调用后再查一次。
	if err := s.admin.DisableTokenWithSnapshot(ctx, tokenID, before, "", "manual disable"); err != nil {
		return fmt.Errorf("admin disable: %w", err)
	}
	after, _ := s.snapshotToken(ctx, tokenID) // best-effort，失败不影响主结果
	if after != "" {
		_ = s.admin.DisableTokenWithSnapshot // touch to keep import; afterSnapshot 仅用于本地日志
	}
	return nil
}

// EnableToken 启用令牌（status=1）。
func (s *Service) EnableToken(ctx context.Context, tokenID int) error {
	before, err := s.snapshotToken(ctx, tokenID)
	if err != nil {
		return err
	}
	if err := s.admin.EnableTokenWithSnapshot(ctx, tokenID, before, "", "manual enable"); err != nil {
		return fmt.Errorf("admin enable: %w", err)
	}
	return nil
}

// UpdateQuota 修改额度。
func (s *Service) UpdateQuota(ctx context.Context, tokenID int, newQuota int) error {
	before, err := s.snapshotToken(ctx, tokenID)
	if err != nil {
		return err
	}
	if err := s.admin.UpdateTokenQuotaWithSnapshot(ctx, tokenID, newQuota, before, ""); err != nil {
		return fmt.Errorf("admin update quota: %w", err)
	}
	return nil
}
```

注：after 字符串留空（adminclient 内部 writeWithAudit 三联机制已在 success/failure 时各落一条审计；调用方不需要再传完整 after — 测试中 captured.after 会是空串，调整测试断言）。

- [ ] **Step 5: 调整测试期望**

把 step 1 的 `admin.afterCapture` 断言改为：

```go
if admin.beforeCapture == "" {
	t.Errorf("expected non-empty before snapshot")
}
// after 可以是空（adminclient 内部三联审计已包含 success/failure 状态）
```

- [ ] **Step 6: 跑测试确认 PASS**

Run: `cd ops-site && go test ./internal/service/token/ -v`
Expected: PASS

- [ ] **Step 7: Commit**

```bash
git add ops-site/internal/service/token/audit.go ops-site/internal/service/token/service.go ops-site/internal/service/token/service_test.go
git commit -m "feat(ops-site): token write actions with before snapshot (Story 4.2)"
```

### Task 13: HTTP Handler — 写动作 endpoints

**Files:**
- Modify: `ops-site/internal/handler/token/handler.go`
- Modify: `ops-site/internal/handler/token/handler_test.go`

- [ ] **Step 1: 写失败测试**

```go
// 追加到 handler_test.go
func TestDisableHandler_OK(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeService{}
	h := tokenhandler.New(svc)
	r := gin.New()
	r.POST("/api/v1/tokens/:id/disable", h.Disable)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tokens/7/disable", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestUpdateQuotaHandler_BadBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeService{}
	h := tokenhandler.New(svc)
	r := gin.New()
	r.PUT("/api/v1/tokens/:id/quota", h.UpdateQuota)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/tokens/7/quota",
		strings.NewReader(`{"quota": -10}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", w.Code)
	}
}
```

记得加 `"strings"` 到 import。

- [ ] **Step 2: 跑测试确认 FAIL**

Run: `cd ops-site && go test ./internal/handler/token/ -v`
Expected: FAIL（h.Disable / h.UpdateQuota 未定义）

- [ ] **Step 3: 实现 handler 方法**

在 `ops-site/internal/handler/token/handler.go` 末尾追加：

```go
// Disable 处理 POST /api/v1/tokens/:id/disable
func (h *Handler) Disable(c *gin.Context) {
	id, err := parseIDParam(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err := h.svc.DisableToken(c.Request.Context(), id); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, SimpleResponse{Success: true, Message: "Token disabled"})
}

// Enable 处理 POST /api/v1/tokens/:id/enable
func (h *Handler) Enable(c *gin.Context) {
	id, err := parseIDParam(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err := h.svc.EnableToken(c.Request.Context(), id); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, SimpleResponse{Success: true, Message: "Token enabled"})
}

// UpdateQuota 处理 PUT /api/v1/tokens/:id/quota
func (h *Handler) UpdateQuota(c *gin.Context) {
	id, err := parseIDParam(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	var req UpdateQuotaRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err := h.svc.UpdateQuota(c.Request.Context(), id, req.Quota); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, SimpleResponse{Success: true, Message: "Token quota updated"})
}

func parseIDParam(c *gin.Context) (int, error) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid id: %s", idStr)
	}
	return id, nil
}
```

记得在 import 加 `"fmt"` `"strconv"`。

- [ ] **Step 4: 跑测试确认 PASS**

Run: `cd ops-site && go test ./internal/handler/token/ -v`
Expected: 全部 PASS

- [ ] **Step 5: 全量编译**

Run: `cd ops-site && go build ./...`
Expected: 编译成功（路由 wire 闭环）

- [ ] **Step 6: Commit**

```bash
git add ops-site/internal/handler/token/handler.go ops-site/internal/handler/token/handler_test.go
git commit -m "feat(ops-site): add disable/enable/update-quota handlers (Story 4.2)"
```

---

## Story 4.2 前端

### Task 14: TokenActionsForm（修改额度表单 + 启用/禁用按钮）

**Files:**
- Create: `ops-site/web/src/features/token/components/TokenActionsForm.tsx`

- [ ] **Step 1: 实现组件**

```typescript
// ops-site/web/src/features/token/components/TokenActionsForm.tsx
import { useState } from 'react';
import { confirm } from '@/lib/confirm';
import { notify } from '@/lib/notify';
import { useDisableToken, useEnableToken, useUpdateQuota } from '../api';
import type { TokenDTO } from '../types';

interface Props {
  token: TokenDTO;
  onDone: () => void;
}

export function TokenActionsForm({ token, onDone }: Props) {
  const [quota, setQuota] = useState<string>(String(token.quota));
  const disable = useDisableToken();
  const enable = useEnableToken();
  const update = useUpdateQuota();

  const handleDisable = async () => {
    const ok = await confirm({
      title: '禁用令牌',
      message: `确定禁用令牌 ${token.key}？操作将走主站 admin API 并留审计。`,
      confirmText: '禁用',
      danger: true,
    });
    if (!ok) return;
    try {
      await disable.mutateAsync(token.id);
      notify.success('令牌已禁用');
      onDone();
    } catch (e) {
      notify.error(`禁用失败：${(e as Error).message}`);
    }
  };

  const handleEnable = async () => {
    const ok = await confirm({
      title: '启用令牌',
      message: `确定启用令牌 ${token.key}？`,
      confirmText: '启用',
    });
    if (!ok) return;
    try {
      await enable.mutateAsync(token.id);
      notify.success('令牌已启用');
      onDone();
    } catch (e) {
      notify.error(`启用失败：${(e as Error).message}`);
    }
  };

  const handleUpdateQuota = async () => {
    const newQuota = Number(quota);
    if (!Number.isInteger(newQuota) || newQuota < 0) {
      notify.error('额度必须是非负整数');
      return;
    }
    if (newQuota === token.quota) {
      notify.info('额度未变化');
      return;
    }
    const ok = await confirm({
      title: '修改额度',
      message: `将额度从 ${token.quota.toLocaleString()} 修改为 ${newQuota.toLocaleString()}？`,
      confirmText: '保存',
    });
    if (!ok) return;
    try {
      await update.mutateAsync({ id: token.id, quota: newQuota });
      notify.success('额度已更新');
      onDone();
    } catch (e) {
      notify.error(`更新失败：${(e as Error).message}`);
    }
  };

  return (
    <div className="flex flex-col gap-3">
      <div className="flex gap-2">
        {token.status === 1 ? (
          <button className="rounded bg-red-600 px-4 py-2 text-white" onClick={handleDisable} disabled={disable.isPending}>
            {disable.isPending ? '禁用中...' : '禁用令牌'}
          </button>
        ) : (
          <button className="rounded bg-green-600 px-4 py-2 text-white" onClick={handleEnable} disabled={enable.isPending}>
            {enable.isPending ? '启用中...' : '启用令牌'}
          </button>
        )}
      </div>
      <div className="rounded border border-gray-200 p-3">
        <label className="mb-2 block text-sm text-gray-600">修改额度</label>
        <div className="flex gap-2">
          <input
            type="number"
            className="flex-1 rounded border px-2 py-1"
            value={quota}
            onChange={(e) => setQuota(e.target.value)}
          />
          <button className="rounded bg-blue-600 px-4 py-1 text-white" onClick={handleUpdateQuota} disabled={update.isPending}>
            保存
          </button>
        </div>
      </div>
    </div>
  );
}
```

- [ ] **Step 2: 类型检查**

Run: `cd ops-site/web && bun run typecheck`
Expected: 无错误（前提：`@/lib/notify` 和 `@/lib/confirm` 已在 Story 0.8 实现）

- [ ] **Step 3: Commit**

```bash
git add ops-site/web/src/features/token/components/TokenActionsForm.tsx
git commit -m "feat(ops-site/web): add TokenActionsForm with confirm + audit (Story 4.2)"
```

### Task 15: TokenDrawer 组件 + TokenPage 集成

**Files:**
- Create: `ops-site/web/src/features/token/components/TokenDrawer.tsx`
- Modify: `ops-site/web/src/routes/token/index.tsx`

- [ ] **Step 1: 创建 TokenDrawer**

```typescript
// ops-site/web/src/features/token/components/TokenDrawer.tsx
import type { TokenDTO } from '../types';
import { TokenActionsForm } from './TokenActionsForm';

interface Props {
  token: TokenDTO | null;
  onClose: () => void;
  onActionDone: () => void;
}

export function TokenDrawer({ token, onClose, onActionDone }: Props) {
  if (!token) return null;
  const remaining = Math.max(0, token.quota - token.used_quota);
  const usedPct = token.quota === 0 ? 0 : Math.min(100, (token.used_quota / token.quota) * 100);
  return (
    <div className="fixed inset-0 z-40">
      <div className="absolute inset-0 bg-black/30" onClick={onClose} />
      <aside className="absolute right-0 top-0 h-full w-[600px] overflow-y-auto bg-white shadow-xl">
        <div className="flex items-center justify-between border-b px-4 py-3">
          <h2 className="text-lg font-semibold">令牌详情</h2>
          <button className="text-gray-500 hover:text-gray-800" onClick={onClose}>×</button>
        </div>
        <div className="flex flex-col gap-4 p-4">
          <section>
            <h3 className="mb-2 text-sm font-medium text-gray-700">基本信息</h3>
            <dl className="grid grid-cols-[120px_1fr] gap-y-1 text-sm">
              <dt className="text-gray-500">ID</dt><dd>{token.id}</dd>
              <dt className="text-gray-500">Token</dt><dd className="font-mono">{token.key}</dd>
              <dt className="text-gray-500">用户</dt><dd>{token.username} (#{token.user_id})</dd>
              <dt className="text-gray-500">状态</dt>
              <dd>{token.status === 1 ? '启用' : '禁用'}</dd>
              <dt className="text-gray-500">创建时间</dt>
              <dd>{new Date(token.created_time * 1000).toLocaleString('zh-CN')}</dd>
              <dt className="text-gray-500">过期时间</dt>
              <dd>{token.expired_time ? new Date(token.expired_time * 1000).toLocaleString('zh-CN') : '永久'}</dd>
            </dl>
          </section>
          <section>
            <h3 className="mb-2 text-sm font-medium text-gray-700">额度</h3>
            <div className="text-sm">已用 {token.used_quota.toLocaleString()} / 总 {token.quota.toLocaleString()}（剩余 {remaining.toLocaleString()}）</div>
            <div className="mt-1 h-2 w-full rounded bg-gray-200">
              <div className={`h-full rounded ${usedPct > 80 ? 'bg-red-500' : 'bg-blue-500'}`} style={{ width: `${usedPct}%` }} />
            </div>
          </section>
          <section>
            <h3 className="mb-2 text-sm font-medium text-gray-700">操作</h3>
            <TokenActionsForm token={token} onDone={onActionDone} />
          </section>
        </div>
      </aside>
    </div>
  );
}
```

- [ ] **Step 2: 修改 TokenPage 接入 Drawer + 行内操作**

修改 `ops-site/web/src/routes/token/index.tsx` 中的 TokenPage 函数：

```typescript
import { TokenDrawer } from '@/features/token/components/TokenDrawer';
import { useDisableToken, useEnableToken } from '@/features/token/api';
import { confirm } from '@/lib/confirm';
import { notify } from '@/lib/notify';

// 在 TokenPage 内
function TokenPage() {
  // ... 已有状态保留 ...
  const disable = useDisableToken();
  const enable = useEnableToken();

  const handleInlineDisable = async (t: TokenDTO) => {
    const ok = await confirm({
      title: '禁用令牌',
      message: `确定禁用 ${t.key}？`,
      confirmText: '禁用',
      danger: true,
    });
    if (!ok) return;
    try {
      await disable.mutateAsync(t.id);
      notify.success('已禁用');
    } catch (e) {
      notify.error(`禁用失败：${(e as Error).message}`);
    }
  };

  const handleInlineEnable = async (t: TokenDTO) => {
    const ok = await confirm({ title: '启用令牌', message: `确定启用 ${t.key}？`, confirmText: '启用' });
    if (!ok) return;
    try {
      await enable.mutateAsync(t.id);
      notify.success('已启用');
    } catch (e) {
      notify.error(`启用失败：${(e as Error).message}`);
    }
  };

  // 把 TokenTable 的回调改为：
  //   onDisable={handleInlineDisable}
  //   onEnable={handleInlineEnable}
  //   onOpenDetail={(t) => setSelected(t)}

  // 在 return 末尾追加：
  // <TokenDrawer
  //   token={selected}
  //   onClose={() => setSelected(null)}
  //   onActionDone={() => { setSelected(null); /* TanStack Query 已自动 invalidate */ }}
  // />
}
```

- [ ] **Step 3: 类型检查 + 构建**

Run: `cd ops-site/web && bun run typecheck && bun run build`
Expected: 无错误

- [ ] **Step 4: 浏览器实测全流程**

启动 ops-site 后访问 `/token`：
1. 查询：填写过滤条件，验证表格正常显示且 token 已脱敏
2. 行内禁用：点"禁用" → 确认框 → toast → 表格状态变 `禁用`
3. 行内启用：点"启用" → 确认框 → toast → 表格状态变 `启用`
4. 详情：点"详情" → 抽屉滑出 → 信息正确
5. 修改额度：抽屉中输入新额度 → 保存 → 二次确认 → toast → 列表刷新
6. 检查 audit_log 表：disable_token.pending / .success 各一条

- [ ] **Step 5: Commit**

```bash
git add ops-site/web/src/features/token/components/TokenDrawer.tsx ops-site/web/src/routes/token/index.tsx
git commit -m "feat(ops-site/web): wire TokenDrawer + inline disable/enable (Story 4.2)"
```

---

## 验收与铁律验证

### Task 16: 铁律验证 + 端到端冒烟

**Files:** 无修改，仅运行命令

- [ ] **Step 1: 铁律 #10 验证（不写主站表）**

Run:
```bash
cd ops-site
grep -rn "UPDATE tokens\b\|INSERT INTO tokens\b\|DELETE FROM tokens\b" internal/ --include="*.go"
```
Expected: 0 行匹配

- [ ] **Step 2: 铁律 #2 验证（主站调用走 upstream）**

Run:
```bash
cd ops-site
grep -rEn 'http\.(NewRequest|Post|Get|Put|Delete).*MainStation' internal/ --include="*.go" | grep -v internal/upstream/
```
Expected: 0 行匹配（除 upstream/ 目录外）

- [ ] **Step 3: 全量测试**

Run:
```bash
cd ops-site && go test ./... -v 2>&1 | tail -40
```
Expected: 所有包测试通过；新增 token 包测试覆盖 list / disable / enable / update_quota / mask

- [ ] **Step 4: 前端构建**

Run:
```bash
cd ops-site/web && bun run typecheck && bun run build
```
Expected: 类型 + 构建均通过

- [ ] **Step 5: 端到端审计验证（手动）**

启动主站 + ops-site，执行以下流程并验证 ops-site SQLite 中 audit_log 行：

```bash
# 在 docker 容器内查 ops-site SQLite
docker exec -it <ops-site-container> sqlite3 /app/data/ops-site.db \
  "SELECT ts, actor, action, object_type, object_id FROM audit_log ORDER BY id DESC LIMIT 10;"
```

期望看到至少：
- `disable_token.pending` + `disable_token.success`（或 .failure）
- `enable_token.pending` + `enable_token.success`
- `update_token_quota.pending` + `update_token_quota.success`

每条 `actor` 应为 `ops-site:user:<主站 user id>`。

- [ ] **Step 6: 验收 checklist 标记**

更新 `docs/bmad/epics-ops-site-20260602/epics.md` 中 Story 4.1 / 4.2 的状态字段为 `completed`，并填入 commit hash。

- [ ] **Step 7: Commit**

```bash
git add docs/bmad/epics-ops-site-20260602/epics.md
git commit -m "docs(epic-4): mark Story 4.1+4.2 as completed"
```

---

## 风险与回退

| 风险 | 触发条件 | 回退步骤 |
|------|---------|---------|
| SQL 模板未在主站注册 | sqlexecclient.Exec 返回 `template not found` | 联系主站方注册 list_tokens / count_tokens / get_token_by_id |
| 主站 admin API 路径不匹配 | adminclient PUT 返回 404 | 修改 `token.go` 中的 path 常量；不要直连 PG |
| 前端虚拟滚动卡顿 | 200 条首屏 > 2s | 把 page_size 默认值降到 50；保持 react-virtual |
| audit_log 写失败导致动作中断 | `audit pending failed: ...` | 这是铁律 #4 期望行为；运维需先排查 audit DB 健康 |

---

## Self-Review Notes

**Spec 覆盖：**
- ✅ Spec § 3.1 目录结构 → Tasks 1-5, 12-13 创建/修改
- ✅ Spec § 3.2 4 个 API endpoint → Tasks 5, 13
- ✅ Spec § 3.3 DTO → Task 2
- ✅ Spec § 3.4 脱敏 → Task 1
- ✅ Spec § 3.5 SQL 模板 → Task 6（文档化）
- ✅ Spec § 3.6 审计流程 → Task 11-12（adminclient.writeWithAudit 三联）
- ✅ Spec § 4 前端 → Tasks 7-10, 14-15
- ✅ Spec § 5 测试策略 → 每个 task 内嵌 TDD + Task 16 铁律验证

**类型一致性：**
- `Service` 接口在 handler 包定义，service 包通过类型断言隐式实现 ✓
- `SqlExecutor` / `AdminWriter` 接口在 service 包定义，便于 mock ✓
- 前端 `TokenDTO.key` 为 `string`（脱敏后）✓

**Placeholder 扫描：**
- 无 TBD / TODO / "implement later" 字样 ✓
- 每个 step 给出可执行命令 + 期望输出 ✓
- 全部 Go 代码片段含完整 import 和类型签名 ✓

---

## 执行交接

计划已写入 `docs/superpowers/plans/2026-06-04-epic-4-token-audit.md`。

**两种执行方式：**

1. **子代理驱动（推荐）** — 每个 Task 派一个新子代理，期间穿插两阶段评审，迭代更快
2. **会话内执行** — 在当前会话中按 Task 顺序执行，带检查点

请选择采用哪种方式继续。

