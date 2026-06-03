# Story 0.8 鉴权链路与前端外壳 - 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 实现 ops-site 完整鉴权链路（主站透传 + 60s 缓存）与前端外壳定型（sidebar 8 nav + 拦截器）

**Architecture:** 后端 middleware 调主站 `/api/user/self` + sync.Map 缓存 + 后台清理 goroutine；前端 axios 拦截器分类处理 401/403/502；sidebar 升级为 8 nav（6 业务 + 2 运维）+ 4 运维子页占位

**Tech Stack:** Go 1.22 (gin, sync.Map), React 19, TypeScript, axios, sonner, TanStack Router, Tailwind CSS

---

## 文件结构概览

### 后端新增/修改
- `ops-site/internal/server/middleware/auth.go` (新增 ~300 行)
- `ops-site/internal/config/config.go` (修改：追加 2 个字段 + 校验)
- `ops-site/internal/server/server.go` (修改：接入 middleware)
- `ops-site/internal/server/middleware/auth_test.go` (新增 ~400 行)

### 前端新增/修改
- `ops-site/web/src/lib/http.ts` (新增 ~60 行)
- `ops-site/web/src/lib/notify.ts` (修改：集成 sonner)
- `ops-site/web/src/main.tsx` (修改：QueryClient 配置)
- `ops-site/web/src/routes/__root.tsx` (修改：sidebar 8 nav)
- `ops-site/web/src/routes/_admin.tsx` (新增)
- `ops-site/web/src/routes/_admin/cron-status/index.tsx` (新增占位)
- `ops-site/web/src/routes/_admin/audit/index.tsx` (新增占位)
- `ops-site/web/src/routes/_admin/alert-config/index.tsx` (新增占位)
- `ops-site/web/src/routes/_admin/sql-templates/index.tsx` (新增占位)
- `ops-site/web/src/routes/auth/forbidden.tsx` (新增)
- `ops-site/web/src/routes/portal/index.tsx` (修改：region-tabs)
- `ops-site/web/eslint.config.js` (修改：追加规则)
- `ops-site/web/src/lib/http.test.ts` (新增 ~150 行)

### 测试脚本
- `ops-site/scripts/check_auth_middleware.sh` (新增)
- `ops-site/scripts/smoke_w0_k6.sh` (新增)

---

## Task 1: 配置层新增字段

**Files:**
- Modify: `ops-site/internal/config/config.go` (追加 2 个字段 + 校验)

- [ ] **Step 1: 读取现有 config.go**

运行：
```bash
head -30 ops-site/internal/config/config.go
```

预期：看到 `type Config struct` 定义

- [ ] **Step 2: 追加 2 个字段到 Config 结构体**

在 `Config` 结构体末尾追加：

```go
	// 鉴权缓存配置（Story 0.8）
	AuthCacheTTL            int    `env:"OPS_SITE_AUTH_CACHE_TTL_SEC" envDefault:"60"`
	MainStationAuthEndpoint string `env:"OPS_SITE_MAIN_STATION_AUTH_ENDPOINT" envDefault:"/api/user/self"`
```

- [ ] **Step 3: 追加 Validate 校验逻辑**

在 `Validate()` 函数末尾追加（`return nil` 之前）：

```go
	if c.AuthCacheTTL < 0 || c.AuthCacheTTL > 300 {
		return fmt.Errorf("AUTH_CACHE_TTL 必须在 0-300 之间，当前值: %d", c.AuthCacheTTL)
	}
```

- [ ] **Step 4: 验证编译**

运行：
```bash
cd ops-site && go build -o /dev/null ./...
```

预期：编译成功，无错误

- [ ] **Step 5: Commit**

```bash
git add ops-site/internal/config/config.go
git commit -m "feat(config): add auth cache TTL and main station endpoint config

- AuthCacheTTL: 缓存 TTL，默认 60s，上限 300s
- MainStationAuthEndpoint: 主站鉴权端点，默认 /api/user/self
- Validate 校验 TTL 范围"
```

---

## Task 2: 后端 auth middleware - 数据结构与辅助函数

**Files:**
- Create: `ops-site/internal/server/middleware/auth.go`

- [ ] **Step 1: 创建 auth.go 骨架**

创建文件 `ops-site/internal/server/middleware/auth.go`：

```go
package middleware

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"ops-site/internal/config"
)

// 缓存条目
type authCacheEntry struct {
	User     UserInfo
	ExpireAt time.Time
}

type UserInfo struct {
	Id       int    `json:"id"`
	Username string `json:"username"`
	Role     int    `json:"role"`
}

// 主站响应结构
type MainStationResponse struct {
	Success bool     `json:"success"`
	Message string   `json:"message"`
	Data    UserInfo `json:"data"`
}

// 错误类型
type MainStationError struct {
	Type string
	Err  error
}

func (e *MainStationError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.Type, e.Err)
	}
	return e.Type
}

// 全局缓存实例
var (
	authCache     sync.Map
	cacheTTL      time.Duration
	cleanInterval = 30 * time.Second
	cleanOnce     sync.Once
)
```

- [ ] **Step 2: 实现 extractCredentials**

追加到 `auth.go`：

```go
func extractCredentials(c *gin.Context) (token, cookie string) {
	// 优先 Authorization header
	auth := c.GetHeader("Authorization")
	if strings.HasPrefix(auth, "Bearer ") {
		token = strings.TrimSpace(auth[7:])
	}

	// 其次 cookie（同源场景）
	if token == "" {
		cookie, _ = c.Cookie("session_id")
	}

	return
}
```

- [ ] **Step 3: 实现 generateCacheKey**

追加：

```go
func generateCacheKey(token, cookie string) string {
	input := token
	if input == "" {
		input = cookie
	}
	hash := sha256.Sum256([]byte(input))
	return hex.EncodeToString(hash[:])
}
```

- [ ] **Step 4: 实现缓存读写**

追加：

```go
func getCachedAuth(key string) (authCacheEntry, bool) {
	if val, ok := authCache.Load(key); ok {
		entry := val.(authCacheEntry)
		if time.Now().Before(entry.ExpireAt) {
			return entry, true
		}
		authCache.Delete(key)
	}
	return authCacheEntry{}, false
}

func setCachedAuth(key string, user UserInfo, ttl time.Duration) {
	entry := authCacheEntry{
		User:     user,
		ExpireAt: time.Now().Add(ttl),
	}
	authCache.Store(key, entry)
}
```

- [ ] **Step 5: 实现 setUserContext**

追加：

```go
func setUserContext(c *gin.Context, user UserInfo) {
	c.Set("id", user.Id)
	c.Set("username", user.Username)
	c.Set("role", user.Role)
}
```

- [ ] **Step 6: 验证编译**

```bash
cd ops-site && go build -o /dev/null ./internal/server/middleware
```

预期：编译成功

- [ ] **Step 7: Commit**

```bash
git add ops-site/internal/server/middleware/auth.go
git commit -m "feat(middleware): add auth middleware data structures and helpers

- authCacheEntry, UserInfo, MainStationResponse 结构体
- extractCredentials: 提取 token/cookie
- generateCacheKey: SHA256 哈希
- getCachedAuth/setCachedAuth: 缓存读写
- setUserContext: 设置 ginCtx"
```

---

## Task 3: 后端 auth middleware - 主站调用与错误处理

**Files:**
- Modify: `ops-site/internal/server/middleware/auth.go` (追加主站调用逻辑)

- [ ] **Step 1: 实现 callMainStationAuth**

追加到 `auth.go`：

```go
func callMainStationAuth(cfg *config.Config, token, cookie string, c *gin.Context) (*UserInfo, error) {
	client := &http.Client{Timeout: 3 * time.Second}

	endpoint := cfg.MainStationURL + cfg.MainStationAuthEndpoint
	req, err := http.NewRequest("GET", endpoint, nil)
	if err != nil {
		return nil, &MainStationError{Type: "unreachable", Err: err}
	}

	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		// 从 ginCtx 读取 New-Api-User header（如有）
		if userId := c.GetHeader("New-Api-User"); userId != "" {
			req.Header.Set("New-Api-User", userId)
		}
	} else {
		req.Header.Set("Cookie", "session_id="+cookie)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, &MainStationError{Type: "unreachable", Err: err}
	}
	defer resp.Body.Close()

	if resp.StatusCode == 401 {
		return nil, &MainStationError{Type: "unauthorized"}
	}
	if resp.StatusCode >= 500 {
		return nil, &MainStationError{Type: "server_error"}
	}

	var result MainStationResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, &MainStationError{Type: "unreachable", Err: err}
	}

	if !result.Success {
		return nil, &MainStationError{Type: "unauthorized"}
	}

	return &result.Data, nil
}
```

- [ ] **Step 2: 实现错误响应函数**

追加：

```go
func abortWith401(c *gin.Context, msg string) {
	c.JSON(401, gin.H{
		"success": false,
		"code":    "unauthorized",
		"message": msg,
	})
	c.Abort()
}

func abortWith403(c *gin.Context, msg string) {
	c.JSON(403, gin.H{
		"success": false,
		"code":    "role_forbidden",
		"message": msg,
	})
	c.Abort()
}

func abortWith502(c *gin.Context, msg string) {
	c.JSON(502, gin.H{
		"success": false,
		"code":    "main_station_unreachable",
		"message": msg,
	})
	c.Abort()
}

func handleAuthError(c *gin.Context, err error) {
	msErr := err.(*MainStationError)
	switch msErr.Type {
	case "unauthorized":
		abortWith401(c, "主站鉴权失败")
	case "server_error":
		abortWith502(c, "主站服务异常")
	case "unreachable":
		abortWith502(c, "无法连接主站")
	}
}
```

- [ ] **Step 3: 验证编译**

```bash
cd ops-site && go build -o /dev/null ./internal/server/middleware
```

预期：编译成功

- [ ] **Step 4: Commit**

```bash
git add ops-site/internal/server/middleware/auth.go
git commit -m "feat(middleware): add main station auth call and error handling

- callMainStationAuth: 3s 超时调用主站 /api/user/self
- abortWith401/403/502: 分类错误响应
- handleAuthError: 统一错误处理路由"
```

---

## Task 4: 后端 auth middleware - 主入口与缓存清理

**Files:**
- Modify: `ops-site/internal/server/middleware/auth.go` (追加 MainStationAuth + cleanAuthCache)

- [ ] **Step 1: 实现 cleanAuthCache 后台清理**

追加到 `auth.go`：

```go
func cleanAuthCache() {
	ticker := time.NewTicker(cleanInterval)
	defer ticker.Stop()

	for range ticker.C {
		now := time.Now()
		authCache.Range(func(key, value interface{}) bool {
			entry := value.(authCacheEntry)
			if entry.ExpireAt.Before(now) {
				authCache.Delete(key)
			}
			return true
		})
	}
}
```

- [ ] **Step 2: 实现 MainStationAuth middleware**

追加：

```go
func MainStationAuth(cfg *config.Config) gin.HandlerFunc {
	cacheTTL = time.Duration(cfg.AuthCacheTTL) * time.Second

	// 启动后台清理 goroutine（只启动一次）
	cleanOnce.Do(func() {
		go cleanAuthCache()
	})

	return func(c *gin.Context) {
		// 1. 提取凭据
		token, cookie := extractCredentials(c)
		if token == "" && cookie == "" {
			abortWith401(c, "未提供认证凭据")
			return
		}

		// 2. 生成缓存 key
		cacheKey := generateCacheKey(token, cookie)

		// 3. 查缓存
		if entry, ok := getCachedAuth(cacheKey); ok {
			setUserContext(c, entry.User)
			c.Next()
			return
		}

		// 4. 缓存穿透 → 调主站
		user, err := callMainStationAuth(cfg, token, cookie, c)
		if err != nil {
			handleAuthError(c, err)
			return
		}

		// 5. 角色检查
		if user.Role < 10 { // RoleAdminUser
			abortWith403(c, "需要管理员角色")
			return
		}

		// 6. 写缓存 + 放行
		setCachedAuth(cacheKey, *user, cacheTTL)
		setUserContext(c, *user)
		c.Next()
	}
}
```

- [ ] **Step 3: 验证编译**

```bash
cd ops-site && go build -o /dev/null ./internal/server/middleware
```

预期：编译成功

- [ ] **Step 4: Commit**

```bash
git add ops-site/internal/server/middleware/auth.go
git commit -m "feat(middleware): add MainStationAuth middleware and cache cleanup

- MainStationAuth: 鉴权主入口（缓存 → 主站 → 角色检查）
- cleanAuthCache: 每 30s 扫描清理过期缓存
- cleanOnce.Do: 确保清理 goroutine 只启动一次"
```

---

## Task 5: 后端路由接入 middleware

**Files:**
- Modify: `ops-site/internal/server/server.go` (接入 MainStationAuth)

- [ ] **Step 1: 找到 apiV1 路由组定义**

运行：
```bash
grep -n "apiV1 := router.Group" ops-site/internal/server/server.go
```

预期：找到类似 `apiV1 := router.Group("/api/v1")` 的行

- [ ] **Step 2: 在 apiV1.Group 下一行插入 middleware**

在 `apiV1 := router.Group("/api/v1")` 后插入：

```go
	apiV1.Use(middleware.MainStationAuth(cfg))
```

- [ ] **Step 3: 删除原 stubAdminAuth（如有）**

搜索并删除：
```bash
grep -n "stubAdminAuth" ops-site/internal/server/server.go
```

如找到，删除该行及相关定义

- [ ] **Step 4: 添加临时占位端点（K6 冒烟用）**

在 apiV1 路由组内追加：

```go
	// 临时占位（K6 冒烟测试用）
	apiV1.GET("/portal-links", func(c *gin.Context) {
		userId := c.GetInt("id")
		c.JSON(200, gin.H{
			"success": true,
			"data":    []interface{}{},
			"user_id": userId,
		})
	})
```

- [ ] **Step 5: 验证编译**

```bash
cd ops-site && go build -o /dev/null ./...
```

预期：编译成功

- [ ] **Step 6: Commit**

```bash
git add ops-site/internal/server/server.go
git commit -m "feat(server): integrate MainStationAuth middleware into apiV1

- apiV1.Use(middleware.MainStationAuth(cfg))
- 删除原 stubAdminAuth
- 添加临时 /portal-links 端点（K6 冒烟用）"
```

---

## Task 6: 后端单元测试 - 测试骨架与 mock

**Files:**
- Create: `ops-site/internal/server/middleware/auth_test.go`

- [ ] **Step 1: 创建 auth_test.go 骨架**

创建文件 `ops-site/internal/server/middleware/auth_test.go`：

```go
package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"ops-site/internal/config"
)

// Mock 主站服务器
func setupMockMainStation(t *testing.T, response MainStationResponse, statusCode int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 验证路径
		assert.Equal(t, "/api/user/self", r.URL.Path)

		w.WriteHeader(statusCode)
		json.NewEncoder(w).Encode(response)
	}))
}

// 创建测试 router
func setupTestRouter(cfg *config.Config) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(MainStationAuth(cfg))
	router.GET("/test", func(c *gin.Context) {
		userId := c.GetInt("id")
		c.JSON(200, gin.H{"user_id": userId})
	})
	return router
}
```

- [ ] **Step 2: 验证编译**

```bash
cd ops-site && go test -c ./internal/server/middleware -o /dev/null
```

预期：编译成功（测试还未运行）

- [ ] **Step 3: Commit**

```bash
git add ops-site/internal/server/middleware/auth_test.go
git commit -m "test(middleware): add auth_test.go skeleton and mock helpers

- setupMockMainStation: mock 主站 HTTP 服务器
- setupTestRouter: 创建测试 gin router"
```

---

## Task 7: 后端单元测试 - 6 个测试用例

**Files:**
- Modify: `ops-site/internal/server/middleware/auth_test.go` (追加 6 个测试)

- [ ] **Step 1: 测试用例 1 - 缓存命中**

追加到 `auth_test.go`：

```go
func TestAuthMiddleware_CacheHit(t *testing.T) {
	// 预热缓存
	cacheKey := generateCacheKey("test-token", "")
	setCachedAuth(cacheKey, UserInfo{Id: 1, Username: "admin", Role: 10}, 60*time.Second)

	cfg := &config.Config{
		MainStationURL:          "http://fake.com",
		MainStationAuthEndpoint: "/api/user/self",
		AuthCacheTTL:            60,
	}
	router := setupTestRouter(cfg)

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	assert.Equal(t, 200, w.Code)
	assert.Contains(t, w.Body.String(), `"user_id":1`)
}
```

- [ ] **Step 2: 运行测试验证通过**

```bash
cd ops-site && go test ./internal/server/middleware -v -run TestAuthMiddleware_CacheHit
```

预期：PASS

- [ ] **Step 3: 测试用例 2 - 缓存穿透 + 主站 200 + role=10**

追加：

```go
func TestAuthMiddleware_MainStation200_Admin(t *testing.T) {
	mockServer := setupMockMainStation(t, MainStationResponse{
		Success: true,
		Data:    UserInfo{Id: 2, Username: "admin2", Role: 10},
	}, 200)
	defer mockServer.Close()

	cfg := &config.Config{
		MainStationURL:          mockServer.URL,
		MainStationAuthEndpoint: "/api/user/self",
		AuthCacheTTL:            60,
	}
	router := setupTestRouter(cfg)

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer new-token")
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	assert.Equal(t, 200, w.Code)
	assert.Contains(t, w.Body.String(), `"user_id":2`)

	// 验证缓存已写入
	cacheKey := generateCacheKey("new-token", "")
	_, ok := getCachedAuth(cacheKey)
	assert.True(t, ok)
}
```

- [ ] **Step 4: 运行测试验证通过**

```bash
cd ops-site && go test ./internal/server/middleware -v -run TestAuthMiddleware_MainStation200_Admin
```

预期：PASS

- [ ] **Step 5: 测试用例 3 - 主站 200 但 role=1**

追加：

```go
func TestAuthMiddleware_MainStation200_CommonUser(t *testing.T) {
	mockServer := setupMockMainStation(t, MainStationResponse{
		Success: true,
		Data:    UserInfo{Id: 3, Username: "user", Role: 1},
	}, 200)
	defer mockServer.Close()

	cfg := &config.Config{
		MainStationURL:          mockServer.URL,
		MainStationAuthEndpoint: "/api/user/self",
		AuthCacheTTL:            60,
	}
	router := setupTestRouter(cfg)

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer token")
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	assert.Equal(t, 403, w.Code)
	assert.Contains(t, w.Body.String(), `"code":"role_forbidden"`)
}
```

- [ ] **Step 6: 运行测试验证通过**

```bash
cd ops-site && go test ./internal/server/middleware -v -run TestAuthMiddleware_MainStation200_CommonUser
```

预期：PASS

- [ ] **Step 7: Commit 前 3 个测试**

```bash
git add ops-site/internal/server/middleware/auth_test.go
git commit -m "test(middleware): add first 3 auth test cases

- TestAuthMiddleware_CacheHit: 缓存命中不调主站
- TestAuthMiddleware_MainStation200_Admin: 穿透调主站成功
- TestAuthMiddleware_MainStation200_CommonUser: role < 10 返回 403"
```

---

## Task 8: 后端单元测试 - 剩余 3 个测试用例

**Files:**
- Modify: `ops-site/internal/server/middleware/auth_test.go` (追加剩余 3 个测试)

- [ ] **Step 1: 测试用例 4 - 主站 401**

追加到 `auth_test.go`：

```go
func TestAuthMiddleware_MainStation401(t *testing.T) {
	mockServer := setupMockMainStation(t, MainStationResponse{
		Success: false,
		Message: "token invalid",
	}, 401)
	defer mockServer.Close()

	cfg := &config.Config{
		MainStationURL:          mockServer.URL,
		MainStationAuthEndpoint: "/api/user/self",
		AuthCacheTTL:            60,
	}
	router := setupTestRouter(cfg)

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer invalid")
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	assert.Equal(t, 401, w.Code)
	assert.Contains(t, w.Body.String(), `"code":"unauthorized"`)

	// 验证不写缓存
	cacheKey := generateCacheKey("invalid", "")
	_, ok := getCachedAuth(cacheKey)
	assert.False(t, ok)
}
```

- [ ] **Step 2: 测试用例 5 - 主站 5xx**

追加：

```go
func TestAuthMiddleware_MainStation5xx(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
	}))
	defer mockServer.Close()

	cfg := &config.Config{
		MainStationURL:          mockServer.URL,
		MainStationAuthEndpoint: "/api/user/self",
		AuthCacheTTL:            60,
	}
	router := setupTestRouter(cfg)

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer token")
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	assert.Equal(t, 502, w.Code)
	assert.Contains(t, w.Body.String(), `"code":"main_station_unreachable"`)
}
```

- [ ] **Step 3: 测试用例 6 - 缺失凭据**

追加：

```go
func TestAuthMiddleware_MissingCredentials(t *testing.T) {
	cfg := &config.Config{
		MainStationURL:          "http://fake.com",
		MainStationAuthEndpoint: "/api/user/self",
		AuthCacheTTL:            60,
	}
	router := setupTestRouter(cfg)

	req := httptest.NewRequest("GET", "/test", nil)
	// 不设置 Authorization 和 cookie
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	assert.Equal(t, 401, w.Code)
	assert.Contains(t, w.Body.String(), `"code":"unauthorized"`)
}
```

- [ ] **Step 4: 运行全部测试**

```bash
cd ops-site && go test ./internal/server/middleware -v
```

预期：全部 6 个测试 PASS

- [ ] **Step 5: Commit**

```bash
git add ops-site/internal/server/middleware/auth_test.go
git commit -m "test(middleware): add remaining 3 auth test cases

- TestAuthMiddleware_MainStation401: 401 不写缓存
- TestAuthMiddleware_MainStation5xx: 5xx 返回 502
- TestAuthMiddleware_MissingCredentials: 无凭据返回 401
- 全部 6 个测试通过"
```

---

## Task 9: 前端依赖安装

**Files:**
- Modify: `ops-site/web/package.json` (通过 bun add)

- [ ] **Step 1: 安装 axios**

```bash
cd ops-site/web && bun add axios
```

预期：axios 添加到 dependencies

- [ ] **Step 2: 安装 sonner**

```bash
cd ops-site/web && bun add sonner
```

预期：sonner 添加到 dependencies

- [ ] **Step 3: 安装测试依赖（vitest + msw）**

```bash
cd ops-site/web && bun add -d vitest msw @vitest/ui
```

预期：添加到 devDependencies

- [ ] **Step 4: 验证依赖**

```bash
cd ops-site/web && bun install
```

预期：lock 文件更新，无错误

- [ ] **Step 5: Commit**

```bash
git add ops-site/web/package.json ops-site/web/bun.lockb
git commit -m "feat(web): add axios, sonner, and test dependencies

- axios: HTTP 客户端
- sonner: toast 通知库
- vitest + msw: 前端单元测试"
```

---

## Task 10: 前端 http.ts - axios 实例与拦截器

**Files:**
- Create: `ops-site/web/src/lib/http.ts`

- [ ] **Step 1: 创建 http.ts**

创建文件 `ops-site/web/src/lib/http.ts`：

```typescript
import axios, { AxiosError } from 'axios'
import { notify } from './notify'

const MAIN_STATION_URL = import.meta.env.VITE_MAIN_STATION_URL || 'http://localhost:3000'

export const http = axios.create({
  baseURL: '/api/v1',
  timeout: 10000,
  withCredentials: true,
})

// Request 拦截器
http.interceptors.request.use(
  (config) => {
    const token = localStorage.getItem('access_token')
    if (token) {
      config.headers.Authorization = `Bearer ${token}`
    }
    return config
  },
  (error) => Promise.reject(error)
)

// Response 拦截器
http.interceptors.response.use(
  (response) => response,
  (error: AxiosError<{ success: boolean; code: string; message: string }>) => {
    const status = error.response?.status
    const message = error.response?.data?.message || '请求失败'

    if (status === 401) {
      handleUnauthorized()
      return Promise.reject(error)
    }

    if (status === 403) {
      handleForbidden()
      return Promise.reject(error)
    }

    if (status && status >= 500) {
      notify.error(`系统异常: ${message}`)
      return Promise.reject(error)
    }

    notify.error(message)
    return Promise.reject(error)
  }
)

function handleUnauthorized() {
  notify.warning('登录已失效，正在跳转主站登录...')
  
  setTimeout(() => {
    const currentUrl = window.location.href
    const redirectUrl = `${MAIN_STATION_URL}/login?redirect=${encodeURIComponent(currentUrl)}`
    window.location.href = redirectUrl
  }, 1500)
}

function handleForbidden() {
  window.location.href = '/auth/forbidden'
}
```

- [ ] **Step 2: 验证编译**

```bash
cd ops-site/web && bun run build
```

预期：编译成功（可能有 notify 未定义警告，下一个 task 修复）

- [ ] **Step 3: Commit**

```bash
git add ops-site/web/src/lib/http.ts
git commit -m "feat(web): add axios http client with interceptors

- Request 拦截器注入 Authorization header
- Response 拦截器分类处理 401/403/5xx
- 401 → 1.5s 后跳主站登录（带 redirect）
- 403 → 跳 /auth/forbidden"
```

---

## Task 11: 前端 notify.ts 升级

**Files:**
- Modify: `ops-site/web/src/lib/notify.ts` (集成 sonner)

- [ ] **Step 1: 读取现有 notify.ts**

```bash
cat ops-site/web/src/lib/notify.ts
```

预期：看到现有实现（Story 0.1）

- [ ] **Step 2: 替换为 sonner 实现**

完全替换 `notify.ts` 内容为：

```typescript
import { toast } from 'sonner'

export const notify = {
  success: (msg: string) => {
    toast.success(msg, {
      duration: 3000,
      position: 'top-right',
    })
  },

  error: (msg: string) => {
    toast.error(msg, {
      duration: 4000,
      position: 'top-right',
    })
  },

  warning: (msg: string) => {
    toast.warning(msg, {
      duration: 1500,
      position: 'top-right',
    })
  },

  info: (msg: string) => {
    toast.info(msg, {
      duration: 3000,
      position: 'top-right',
    })
  },
}
```

- [ ] **Step 3: 验证编译**

```bash
cd ops-site/web && bun run build
```

预期：编译成功

- [ ] **Step 4: Commit**

```bash
git add ops-site/web/src/lib/notify.ts
git commit -m "feat(web): upgrade notify.ts to use sonner

- 替换为 sonner toast
- 保持 API 一致（success/error/warning/info）
- 右上角位置 + 自定义 duration"
```

---

## Task 12: 前端 main.tsx 配置 QueryClient 与 Toaster

**Files:**
- Modify: `ops-site/web/src/main.tsx`

- [ ] **Step 1: 读取现有 main.tsx**

```bash
head -50 ops-site/web/src/main.tsx
```

预期：看到 QueryClientProvider

- [ ] **Step 2: 修改 QueryClient 配置**

找到 `new QueryClient({...})` 部分，替换 `defaultOptions.queries` 为：

```typescript
const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: (failureCount, error: any) => {
        const status = error?.response?.status
        if (status && status >= 400 && status < 500) {
          return false // 4xx 不重试
        }
        return failureCount < 3 // 5xx 重试 3 次
      },
      staleTime: 30000,
    },
  },
})
```

- [ ] **Step 3: 追加 Toaster 组件**

在 `import` 区域追加：

```typescript
import { Toaster } from 'sonner'
```

在 `<QueryClientProvider>` 内部追加 `<Toaster richColors />`：

```typescript
<QueryClientProvider client={queryClient}>
  <RouterProvider router={router} />
  <Toaster richColors />
</QueryClientProvider>
```

- [ ] **Step 4: 验证编译**

```bash
cd ops-site/web && bun run build
```

预期：编译成功

- [ ] **Step 5: Commit**

```bash
git add ops-site/web/src/main.tsx
git commit -m "feat(web): configure QueryClient retry and add Toaster

- 4xx 不重试（避免 401 反复跳转）
- 5xx 重试 3 次
- 添加 sonner Toaster 组件"
```

---

## Task 13: 前端 403 Forbidden 页面

**Files:**
- Create: `ops-site/web/src/routes/auth/forbidden.tsx`

- [ ] **Step 1: 创建 auth 目录**

```bash
mkdir -p ops-site/web/src/routes/auth
```

- [ ] **Step 2: 创建 forbidden.tsx**

创建文件 `ops-site/web/src/routes/auth/forbidden.tsx`：

```typescript
import { Link, createFileRoute } from '@tanstack/react-router'
import { ShieldAlert } from 'lucide-react'

export const Route = createFileRoute('/auth/forbidden')({
  component: ForbiddenPage,
})

function ForbiddenPage() {
  const MAIN_STATION_URL = import.meta.env.VITE_MAIN_STATION_URL || 'http://localhost:3000'

  return (
    <div className="flex items-center justify-center min-h-screen bg-slate-50">
      <div className="text-center space-y-6 max-w-md">
        <ShieldAlert className="w-16 h-16 mx-auto text-red-500" />
        <h1 className="text-2xl font-bold text-slate-900">权限不足</h1>
        <p className="text-slate-600">
          当前账号没有访问 ops-site 的权限。
          <br />
          需要管理员角色（role ≥ 10）才能访问。
        </p>
        <div className="space-y-3">
          <a
            href={`${MAIN_STATION_URL}/user`}
            className="block px-4 py-2 bg-blue-600 text-white rounded-lg hover:bg-blue-700"
          >
            前往主站个人中心
          </a>
          <Link
            to="/"
            className="block px-4 py-2 text-slate-600 hover:text-slate-900"
          >
            返回首页
          </Link>
        </div>
      </div>
    </div>
  )
}
```

- [ ] **Step 3: 验证编译**

```bash
cd ops-site/web && bun run build
```

预期：编译成功

- [ ] **Step 4: Commit**

```bash
git add ops-site/web/src/routes/auth/forbidden.tsx
git commit -m "feat(web): add 403 Forbidden page

- ShieldAlert 图标 + 权限不足提示
- 跳主站个人中心按钮
- 返回首页链接"
```

---

## Task 14: 前端 __root.tsx 升级 sidebar 8 nav

**Files:**
- Modify: `ops-site/web/src/routes/__root.tsx`

- [ ] **Step 1: 读取现有 __root.tsx**

```bash
grep -n "businessNavItems\|const navItems" ops-site/web/src/routes/__root.tsx
```

预期：找到 nav 定义

- [ ] **Step 2: 在 import 区域追加图标**

找到 lucide-react import，追加 `Activity, ScrollText`：

```typescript
import {
  LayoutDashboard,
  Radio,
  LineChart,
  Wallet,
  Key,
  FlaskConical,
  Activity,
  ScrollText,
} from 'lucide-react'
```

- [ ] **Step 3: 定义 adminNavItems**

在 `businessNavItems` 后追加：

```typescript
// 运维 nav（2 项，本 story）
const adminNavItems = [
  { to: '/_admin/cron-status', label: 'Cron 状态', icon: Activity },
  { to: '/_admin/audit', label: '审计', icon: ScrollText },
]
```

- [ ] **Step 4: 在 sidebar nav 渲染区域追加运维段**

在渲染 `businessNavItems` 的循环后追加：

```tsx
          {/* 分隔线 */}
          <div className="pt-4 pb-2">
            <div className="h-px bg-slate-200"></div>
            <p className="mt-2 px-3 text-xs font-medium text-slate-500 uppercase tracking-wide">
              运维
            </p>
          </div>

          {/* 运维段 */}
          {adminNavItems.map(({ to, label, icon: Icon }) => (
            <Link
              key={to}
              to={to}
              className="flex items-center gap-3 px-3 py-2 rounded-lg text-slate-700 hover:bg-slate-100 transition-colors [&.active]:bg-blue-100 [&.active]:text-blue-700 [&.active]:border-l-2 [&.active]:border-blue-600"
            >
              <Icon className="w-5 h-5" />
              <span>{label}</span>
            </Link>
          ))}
```

- [ ] **Step 5: 验证编译**

```bash
cd ops-site/web && bun run build
```

预期：编译成功

- [ ] **Step 6: Commit**

```bash
git add ops-site/web/src/routes/__root.tsx
git commit -m "feat(web): upgrade sidebar to 8 nav (6 business + 2 admin)

- 追加 Activity, ScrollText 图标
- 定义 adminNavItems（cron-status / audit）
- 渲染分隔线 + 运维小标 + 运维段"
```

---

## Task 15: 前端 _admin Layout 与 4 个运维子页

**Files:**
- Create: `ops-site/web/src/routes/_admin.tsx`
- Create: `ops-site/web/src/routes/_admin/cron-status/index.tsx`
- Create: `ops-site/web/src/routes/_admin/audit/index.tsx`
- Create: `ops-site/web/src/routes/_admin/alert-config/index.tsx`
- Create: `ops-site/web/src/routes/_admin/sql-templates/index.tsx`

- [ ] **Step 1: 创建 _admin.tsx layout**

创建文件 `ops-site/web/src/routes/_admin.tsx`：

```typescript
import { createFileRoute, Outlet } from '@tanstack/react-router'

export const Route = createFileRoute('/_admin')({
  component: AdminLayout,
})

function AdminLayout() {
  return (
    <div className="space-y-4">
      <div className="border-b border-slate-200 pb-2">
        <h2 className="text-lg font-semibold text-slate-700">运维子页</h2>
      </div>
      <Outlet />
    </div>
  )
}
```

- [ ] **Step 2: 创建 cron-status 占位**

```bash
mkdir -p ops-site/web/src/routes/_admin/cron-status
```

创建 `ops-site/web/src/routes/_admin/cron-status/index.tsx`：

```typescript
import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/_admin/cron-status/')({
  component: CronStatusPage,
})

function CronStatusPage() {
  return (
    <div>
      <h1 className="text-2xl font-bold text-slate-900">Cron 状态 (placeholder)</h1>
      <p className="mt-2 text-slate-600">此页面由后续 story 实现</p>
    </div>
  )
}
```

- [ ] **Step 3: 创建 audit 占位**

```bash
mkdir -p ops-site/web/src/routes/_admin/audit
```

创建 `ops-site/web/src/routes/_admin/audit/index.tsx`：

```typescript
import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/_admin/audit/')({
  component: AuditPage,
})

function AuditPage() {
  return (
    <div>
      <h1 className="text-2xl font-bold text-slate-900">审计 (placeholder)</h1>
      <p className="mt-2 text-slate-600">此页面由后续 story 实现</p>
    </div>
  )
}
```

- [ ] **Step 4: 创建 alert-config 占位**

```bash
mkdir -p ops-site/web/src/routes/_admin/alert-config
```

创建 `ops-site/web/src/routes/_admin/alert-config/index.tsx`：

```typescript
import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/_admin/alert-config/')({
  component: AlertConfigPage,
})

function AlertConfigPage() {
  return (
    <div>
      <h1 className="text-2xl font-bold text-slate-900">告警配置 (placeholder)</h1>
      <p className="mt-2 text-slate-600">此页面由后续 story 实现</p>
    </div>
  )
}
```

- [ ] **Step 5: 创建 sql-templates 占位**

```bash
mkdir -p ops-site/web/src/routes/_admin/sql-templates
```

创建 `ops-site/web/src/routes/_admin/sql-templates/index.tsx`：

```typescript
import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/_admin/sql-templates/')({
  component: SqlTemplatesPage,
})

function SqlTemplatesPage() {
  return (
    <div>
      <h1 className="text-2xl font-bold text-slate-900">SQL 模板 (placeholder)</h1>
      <p className="mt-2 text-slate-600">此页面由后续 story 实现</p>
    </div>
  )
}
```

- [ ] **Step 6: 验证编译**

```bash
cd ops-site/web && bun run build
```

预期：编译成功

- [ ] **Step 7: Commit**

```bash
git add ops-site/web/src/routes/_admin.tsx ops-site/web/src/routes/_admin/
git commit -m "feat(web): add _admin layout and 4 admin sub-pages

- _admin.tsx: pathless layout with '运维子页' header
- cron-status/audit/alert-config/sql-templates: placeholder pages
- 全部占位，后续 story 实现"
```

---

## Task 16: 前端 Portal 页面升级 - region-tabs

**Files:**
- Modify: `ops-site/web/src/routes/portal/index.tsx`

- [ ] **Step 1: 读取现有 portal/index.tsx**

```bash
cat ops-site/web/src/routes/portal/index.tsx
```

预期：看到 Story 0.1 的占位实现

- [ ] **Step 2: 完全替换为 region-tabs 实现**

替换 `portal/index.tsx` 为：

```typescript
import { createFileRoute, Link, useSearch } from '@tanstack/react-router'

export const Route = createFileRoute('/portal/')({
  component: PortalPage,
  validateSearch: (search: Record<string, unknown>) => ({
    region: (search.region as string) || 'default',
  }),
})

const regions = [
  { key: 'default', label: '默认' },
  { key: 'domestic', label: '国内' },
  { key: 'overseas', label: '海外' },
]

function PortalPage() {
  const { region } = useSearch({ from: '/portal/' })
  
  return (
    <div className="space-y-6">
      <h1 className="text-2xl font-bold text-slate-900">管理门户</h1>

      {/* Region Tabs */}
      <div className="border-b border-slate-200">
        <nav className="flex gap-8">
          {regions.map((r) => (
            <Link
              key={r.key}
              to="/portal"
              search={{ region: r.key }}
              className={`pb-3 px-1 border-b-2 font-medium text-sm transition-colors ${
                region === r.key
                  ? 'border-blue-600 text-blue-600'
                  : 'border-transparent text-slate-600 hover:text-slate-900'
              }`}
            >
              {r.label}
            </Link>
          ))}
        </nav>
      </div>

      {/* 占位卡片 */}
      <div className="grid grid-cols-3 gap-4">
        <a
          href="https://example.com"
          target="_blank"
          rel="noopener noreferrer"
          className="block p-4 bg-white border border-slate-200 rounded-lg hover:shadow-md transition-shadow"
        >
          <h3 className="font-semibold text-slate-900">示例链接</h3>
          <p className="mt-1 text-sm text-slate-600">点击在新标签页打开</p>
        </a>
      </div>

      <p className="text-sm text-slate-500">
        真实 portal_link CRUD 由 Epic 6 Story 6.1/6.2 实现
      </p>
    </div>
  )
}
```

- [ ] **Step 3: 验证编译**

```bash
cd ops-site/web && bun run build
```

预期：编译成功

- [ ] **Step 4: Commit**

```bash
git add ops-site/web/src/routes/portal/index.tsx
git commit -m "feat(web): upgrade Portal page with region-tabs

- 3 个 region tabs: default/domestic/overseas
- 通过 search param 实现（?region=）
- 占位卡片 + rel=\"noopener noreferrer\""
```

---

## Task 17: 前端 ESLint 规则追加

**Files:**
- Modify: `ops-site/web/eslint.config.js`

- [ ] **Step 1: 读取现有 eslint.config.js**

```bash
tail -20 ops-site/web/eslint.config.js
```

预期：看到 export default [...] 结构

- [ ] **Step 2: 在数组末尾追加规则对象**

在 export default 数组最后一个对象后追加：

```javascript
  {
    rules: {
      'react/jsx-no-target-blank': ['error', {
        allowReferrer: false,
        enforceDynamicLinks: 'always',
      }],
    },
  },
```

- [ ] **Step 3: 运行 lint 检查**

```bash
cd ops-site/web && bun run lint
```

预期：无错误

- [ ] **Step 4: Commit**

```bash
git add ops-site/web/eslint.config.js
git commit -m "feat(web): add ESLint rule for target blank security

- react/jsx-no-target-blank: 强制 rel=\"noopener noreferrer\"
- 防止 window.opener 反向操控"
```

---

## Task 18: 前端单元测试配置

**Files:**
- Create: `ops-site/web/vitest.config.ts`
- Modify: `ops-site/web/package.json` (追加 test 脚本)

- [ ] **Step 1: 创建 vitest.config.ts**

创建文件 `ops-site/web/vitest.config.ts`：

```typescript
import { defineConfig } from 'vitest/config'
import path from 'path'

export default defineConfig({
  test: {
    globals: true,
    environment: 'jsdom',
    setupFiles: './src/lib/test-setup.ts',
  },
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
    },
  },
})
```

- [ ] **Step 2: 创建 test-setup.ts**

创建文件 `ops-site/web/src/lib/test-setup.ts`：

```typescript
import { vi } from 'vitest'

// Mock localStorage
const localStorageMock = {
  getItem: vi.fn(),
  setItem: vi.fn(),
  removeItem: vi.fn(),
  clear: vi.fn(),
}
global.localStorage = localStorageMock as any

// Mock window.location
delete (window as any).location
window.location = { href: '' } as any
```

- [ ] **Step 3: 在 package.json 追加 test 脚本**

在 `scripts` 对象追加：

```json
"test": "vitest",
"test:ui": "vitest --ui"
```

- [ ] **Step 4: 验证配置**

```bash
cd ops-site/web && bun run test --version
```

预期：显示 vitest 版本

- [ ] **Step 5: Commit**

```bash
git add ops-site/web/vitest.config.ts ops-site/web/src/lib/test-setup.ts ops-site/web/package.json
git commit -m "feat(web): add vitest configuration

- vitest.config.ts: jsdom 环境 + test-setup
- test-setup.ts: mock localStorage + window.location
- package.json: 追加 test 脚本"
```

---

## Task 19: 前端 http.test.ts - 3 个拦截器测试

**Files:**
- Create: `ops-site/web/src/lib/http.test.ts`

- [ ] **Step 1: 创建 http.test.ts 骨架**

创建文件 `ops-site/web/src/lib/http.test.ts`：

```typescript
import { describe, it, expect, vi, beforeAll, afterEach, afterAll } from 'vitest'
import { http } from './http'
import { setupServer } from 'msw/node'
import { http as mswHttp, HttpResponse } from 'msw'

// Mock notify
vi.mock('./notify', () => ({
  notify: {
    error: vi.fn(),
    warning: vi.fn(),
  },
}))

const server = setupServer()

beforeAll(() => server.listen())
afterEach(() => server.resetHandlers())
afterAll(() => server.close())
```

- [ ] **Step 2: 测试用例 1 - 401 触发跳转**

追加：

```typescript
describe('http interceptor - 401', () => {
  it('should redirect to main station login on 401', async () => {
    // Mock API 返回 401
    server.use(
      mswHttp.get('/api/v1/test', () => {
        return HttpResponse.json(
          { success: false, code: 'unauthorized', message: 'token invalid' },
          { status: 401 }
        )
      })
    )

    // 执行请求
    try {
      await http.get('/test')
    } catch (error) {
      // 预期抛错
    }

    // 等待 1.5s 延迟
    await new Promise(resolve => setTimeout(resolve, 1600))

    // 断言：跳转到主站登录
    expect(window.location.href).toContain('/login?redirect=')
  })
})
```

- [ ] **Step 3: 测试用例 2 - 403 触发 forbidden**

追加：

```typescript
describe('http interceptor - 403', () => {
  it('should navigate to /auth/forbidden on 403', async () => {
    server.use(
      mswHttp.get('/api/v1/test', () => {
        return HttpResponse.json(
          { success: false, code: 'role_forbidden', message: 'need admin' },
          { status: 403 }
        )
      })
    )

    try {
      await http.get('/test')
    } catch (error) {
      // 预期抛错
    }

    // 断言：跳转到 forbidden 页面
    expect(window.location.href).toBe('/auth/forbidden')
  })
})
```

- [ ] **Step 4: 测试用例 3 - 500 触发 toast**

追加：

```typescript
describe('http interceptor - 500', () => {
  it('should show error toast on 500', async () => {
    const { notify } = await import('./notify')

    server.use(
      mswHttp.get('/api/v1/test', () => {
        return HttpResponse.json(
          { success: false, message: 'internal error' },
          { status: 500 }
        )
      })
    )

    try {
      await http.get('/test')
    } catch (error) {
      // 预期抛错
    }

    // 断言：调用了 notify.error
    expect(notify.error).toHaveBeenCalledWith(expect.stringContaining('系统异常'))
  })
})
```

- [ ] **Step 5: 运行测试**

```bash
cd ops-site/web && bun run test
```

预期：3 个测试 PASS

- [ ] **Step 6: Commit**

```bash
git add ops-site/web/src/lib/http.test.ts
git commit -m "test(web): add http interceptor tests

- 401 触发跳转主站登录（带 redirect）
- 403 触发跳转 /auth/forbidden
- 500 触发 notify.error toast
- 使用 msw mock axios"
```

---

## Task 20: 静态扫描脚本

**Files:**
- Create: `ops-site/scripts/check_auth_middleware.sh`

- [ ] **Step 1: 创建 scripts 目录**

```bash
mkdir -p ops-site/scripts
```

- [ ] **Step 2: 创建 check_auth_middleware.sh**

创建文件 `ops-site/scripts/check_auth_middleware.sh`：

```bash
#!/bin/bash
set -e

echo "=== Auth Middleware 静态扫描 ==="

# 检查 1：所有 /api/v1 路由必须挂载 auth middleware
echo "检查 1: 路由鉴权覆盖..."

ROUTER_FILE="internal/server/server.go"

if ! grep -q "apiV1.Use(middleware.MainStationAuth" "$ROUTER_FILE"; then
  echo "❌ 未找到 apiV1.Use(middleware.MainStationAuth)"
  exit 1
fi

ROUTES=$(grep -E "apiV1\.(GET|POST|PUT|DELETE)" "$ROUTER_FILE" | wc -l)

if [ "$ROUTES" -eq 0 ]; then
  echo "⚠️ 未找到任何 apiV1 路由"
fi

echo "✅ 找到 $ROUTES 个 apiV1 路由，middleware 已接入"

# 检查 2：auth.go 不引入 gorm 或 database/sql
echo "检查 2: auth.go 不直接访问数据库..."

AUTH_FILE="internal/server/middleware/auth.go"

if grep -q "gorm.io/gorm\|database/sql" "$AUTH_FILE"; then
  echo "❌ auth.go 不应引入 gorm 或 database/sql"
  exit 1
fi

echo "✅ auth.go 未引入数据库依赖"

echo ""
echo "🎉 静态扫描通过"
```

- [ ] **Step 3: 添加执行权限**

```bash
chmod +x ops-site/scripts/check_auth_middleware.sh
```

- [ ] **Step 4: 运行静态扫描**

```bash
cd ops-site && bash scripts/check_auth_middleware.sh
```

预期：全部检查通过

- [ ] **Step 5: Commit**

```bash
git add ops-site/scripts/check_auth_middleware.sh
git commit -m "test(scripts): add auth middleware static check script

- 检查 apiV1.Use(middleware.MainStationAuth) 存在
- 检查 auth.go 不引入 gorm/database/sql"
```

---

## Task 21: W0 PoC K6 端到端冒烟脚本

**Files:**
- Create: `ops-site/scripts/smoke_w0_k6.sh`

- [ ] **Step 1: 创建 smoke_w0_k6.sh**

创建文件 `ops-site/scripts/smoke_w0_k6.sh`：

```bash
#!/bin/bash
set -e

echo "=== W0 PoC K6 冒烟测试 ==="

# 前置条件检查
if ! curl -s http://localhost:3000/health > /dev/null 2>&1; then
  echo "❌ 主站未启动（端口 3000）"
  exit 1
fi

if ! curl -s http://localhost:3001/health > /dev/null 2>&1; then
  echo "❌ ops-site 未启动（端口 3001）"
  exit 1
fi

# 步骤 1：登录主站获取 token
echo "步骤 1: 登录主站..."
LOGIN_RESP=$(curl -s -X POST http://localhost:3000/api/user/login \
  -H "Content-Type: application/json" \
  -d '{"username":"admin","password":"admin123"}')

TOKEN=$(echo $LOGIN_RESP | jq -r '.data.access_token // empty')
USER_ID=$(echo $LOGIN_RESP | jq -r '.data.id // empty')

if [ -z "$TOKEN" ]; then
  echo "❌ 登录失败: $LOGIN_RESP"
  exit 1
fi

echo "✅ 登录成功，user_id=$USER_ID"

# 步骤 2：调用 ops-site API
echo "步骤 2: 调用 ops-site /api/v1/portal-links..."
OPS_RESP=$(curl -s -X GET http://localhost:3001/api/v1/portal-links \
  -H "Authorization: Bearer $TOKEN" \
  -H "New-Api-User: $USER_ID")

SUCCESS=$(echo $OPS_RESP | jq -r '.success // false')

if [ "$SUCCESS" != "true" ]; then
  echo "❌ ops-site 调用失败: $OPS_RESP"
  exit 1
fi

echo "✅ ops-site 调用成功"

# 步骤 3：验证 audit_log（可选，需要数据库访问）
echo "步骤 3: 验证 audit_log（跳过 - 需要数据库访问配置）"

echo ""
echo "🎉 W0 PoC K6 冒烟测试全部通过"
```

- [ ] **Step 2: 添加执行权限**

```bash
chmod +x ops-site/scripts/smoke_w0_k6.sh
```

- [ ] **Step 3: Commit**

```bash
git add ops-site/scripts/smoke_w0_k6.sh
git commit -m "test(scripts): add W0 PoC K6 smoke test script

- 登录主站获取 token
- 调用 ops-site /api/v1/portal-links
- 验证 200 响应（audit_log 验证可选）"
```

---

## Task 22: 配置文件更新

**Files:**
- Modify: `ops-site/.env.example`
- Modify: `ops-site/CLAUDE.md`

- [ ] **Step 1: 追加 .env.example**

在 `ops-site/.env.example` 末尾追加：

```env
# 鉴权缓存配置（Story 0.8）
OPS_SITE_AUTH_CACHE_TTL_SEC=60
OPS_SITE_MAIN_STATION_AUTH_ENDPOINT=/api/user/self
```

- [ ] **Step 2: 追加 CLAUDE.md 说明**

在 `ops-site/CLAUDE.md` 环境变量说明区域追加：

```markdown
### 鉴权配置

- `OPS_SITE_AUTH_CACHE_TTL_SEC`: 鉴权缓存 TTL（秒），默认 60，上限 300
- `OPS_SITE_MAIN_STATION_AUTH_ENDPOINT`: 主站鉴权端点，默认 `/api/user/self`
```

- [ ] **Step 3: Commit**

```bash
git add ops-site/.env.example ops-site/CLAUDE.md
git commit -m "docs: update config files for auth cache settings

- .env.example: 追加 AUTH_CACHE_TTL_SEC 和 AUTH_ENDPOINT
- CLAUDE.md: 追加环境变量说明"
```

---

## Task 23: 验收测试与最终验证

**Files:**
- N/A (手动验证)

- [ ] **Step 1: 运行后端测试**

```bash
cd ops-site && go test ./internal/server/middleware -v
```

预期：全部 6 个测试 PASS

- [ ] **Step 2: 运行前端测试**

```bash
cd ops-site/web && bun run test
```

预期：全部 3 个测试 PASS

- [ ] **Step 3: 运行静态扫描**

```bash
cd ops-site && bash scripts/check_auth_middleware.sh
```

预期：全部检查通过

- [ ] **Step 4: 编译前后端**

```bash
cd ops-site && go build -o /dev/null ./...
cd ops-site/web && bun run build
```

预期：全部编译成功

- [ ] **Step 5: 启动服务（可选手动测试）**

如需手动验证：

1. 启动主站：`cd .. && go run main.go`
2. 启动 ops-site：`cd ops-site && go run main.go`
3. 访问 `http://localhost:3001`
4. 验证 sidebar 8 nav 显示
5. 验证 4 个运维子页可访问
6. 验证 Portal region-tabs 切换

- [ ] **Step 6: 最终 commit（可选）**

如有遗漏文件：

```bash
git status
git add <any-missing-files>
git commit -m "chore: final cleanup for Story 0.8"
```

---

## 验收清单

完成所有 task 后，检查以下验收标准：

- [ ] ✅ 后端 6 个单元测试全过
- [ ] ✅ 前端 3 个拦截器测试全过
- [ ] ✅ 静态扫描通过（路由覆盖 + 依赖检查）
- [ ] ✅ sidebar 8 nav 显示正确（6 业务 + 2 运维）
- [ ] ✅ 4 个运维子页占位文件存在且可访问
- [ ] ✅ Portal region-tabs 切换正常
- [ ] ✅ 编译无错误（Go + TypeScript）
- [ ] ✅ ESLint 通过

---

## 交付物清单

### 后端代码
- `ops-site/internal/server/middleware/auth.go` (~300 行)
- `ops-site/internal/config/config.go` (修改：+2 字段 + 校验)
- `ops-site/internal/server/server.go` (修改：接入 middleware)

### 后端测试
- `ops-site/internal/server/middleware/auth_test.go` (~400 行，6 个测试)

### 前端代码
- `ops-site/web/src/lib/http.ts` (新增 ~60 行)
- `ops-site/web/src/lib/notify.ts` (修改：sonner)
- `ops-site/web/src/main.tsx` (修改：QueryClient + Toaster)
- `ops-site/web/src/routes/__root.tsx` (修改：sidebar 8 nav)
- `ops-site/web/src/routes/_admin.tsx` (新增)
- `ops-site/web/src/routes/_admin/{cron-status,audit,alert-config,sql-templates}/index.tsx` (新增 4 个)
- `ops-site/web/src/routes/auth/forbidden.tsx` (新增)
- `ops-site/web/src/routes/portal/index.tsx` (修改：region-tabs)
- `ops-site/web/eslint.config.js` (修改：追加规则)

### 前端测试
- `ops-site/web/vitest.config.ts` (新增)
- `ops-site/web/src/lib/test-setup.ts` (新增)
- `ops-site/web/src/lib/http.test.ts` (新增 ~150 行，3 个测试)

### 测试脚本
- `ops-site/scripts/check_auth_middleware.sh` (新增)
- `ops-site/scripts/smoke_w0_k6.sh` (新增)

### 配置文档
- `ops-site/.env.example` (追加 2 行)
- `ops-site/CLAUDE.md` (追加环境变量说明)

---

## 实施计划完成

**Plan created:** 2026-06-03  
**Total tasks:** 23  
**Estimated time:** 4-6 小时（含测试调试）

**Next steps:** 选择执行方式

