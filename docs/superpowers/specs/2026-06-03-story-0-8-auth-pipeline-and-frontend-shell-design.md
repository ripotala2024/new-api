# Story 0.8 鉴权链路与前端外壳 - 设计文档

**日期**: 2026-06-03  
**Story Key**: 0-8-auth-pipeline-and-frontend-shell  
**设计者**: Claude (Opus 4.7)  
**状态**: 待审核

## 1. 概述

### 1.1 目标

实现 ops-site 的完整鉴权链路与前端外壳定型，为 W1-W7 业务功能铺路：

1. **后端鉴权 middleware**：透传主站 `/api/user/self` + 60s 缓存防雪崩 + 401/403/502 分类处理
2. **前端全局拦截器**：401 跳主站登录（带回跳）+ 403 显示权限不足页面 + 5xx toast 提示
3. **前端外壳升级**：sidebar 8 nav（6 业务 + 2 运维）+ 4 运维子页占位
4. **Portal 跳转策略**：region-tabs + 新标签页打开（`rel="noopener noreferrer"`）
5. **W0 PoC K6 验证**：端到端鉴权 + audit_log 正确记录 `ops-site:user:<uid>`

### 1.2 关键约束

- **不引入二套登录系统**（架构 D2.1）：ops-site 完全信任主站鉴权
- **60s 缓存防雪崩**（架构 §820）：每请求都打主站会导致主站不可用
- **3s 超时**：鉴权链路比普通业务接口（5s）要求更快响应
- **角色检查**：role ≥ 10（RoleAdminUser）才能访问 ops-site
- **UI 铁律**：禁用 `window.alert/confirm`，必须走自定义组件（架构 §823-858）

### 1.3 依赖

- **Story 0.1**：前端骨架（sidebar 6 nav + 三段布局）已落地
- **主站 API**：`/api/user/self` 端点（`controller/user.go`）已支持 Authorization header + cookie 双路径
- **主站 Login**：`/login?redirect=` 参数已支持（登录成功后自动跳回）

## 2. 架构设计

### 2.1 整体流程

```
浏览器访问 ops-site
  ↓
  Authorization header 或 cookie
  ↓
ops-site middleware/auth.go
  ↓
  提取凭据 → 查本地缓存（sync.Map）
  ├─ 缓存命中（60s TTL 内）
  │   ↓ 直接放行，设置 ginCtx
  └─ 缓存穿透
      ↓
      HTTP GET 主站 /api/user/self (timeout 3s)
      ├─ 200 + role≥10 → 写缓存 + 放行
      ├─ 200 + role<10  → 403 envelope
      ├─ 401            → 401 envelope
      └─ 5xx/timeout    → 502 envelope
  ↓
  401/403 → 前端 axios 拦截器
  ├─ 401 → 跳主站登录（1.5s 延迟 + toast 提示 + redirect 参数）
  └─ 403 → 跳 /auth/forbidden 页面
```

### 2.2 关键设计决策

#### 决策 1：缓存键使用 SHA256 哈希

**选择**: 缓存 key = `SHA256(Authorization_header 或 cookie_hash)`

**理由**:
- 安全性：避免明文 token 存内存
- 唯一性：token/cookie 不同用户必定不同
- 性能：SHA256 计算开销可忽略（< 1ms）

**替代方案**：明文 token 作 key（更简单但不安全）

#### 决策 2：缓存清理策略

**选择**: 后台 goroutine 每 30s 扫描一次 `sync.Map`，删除 `expireAt < now()` 的条目

**理由**:
- 防内存泄漏：长时间运行后缓存不会无限增长
- 性能开销小：30s 扫描一次，`sync.Map.Range()` 遍历开销可控
- 无需第三方库：`sync.Map` + `time.Ticker` 是 Go 标准库

**替代方案**：引入 `patrickmn/go-cache`（违反 CC-10 不引入非必要库）

#### 决策 3：错误分类

**选择**: 401/403/502 三种 envelope，前端分别处理

**理由**:
- 401：鉴权失败 → 跳登录（用户 token 过期/无效）
- 403：鉴权成功但角色不够 → 显示"需要 admin"（不跳登录，因为已登录）
- 502：主站不可达 → 提示"系统异常"（区分"鉴权失败"与"工具不可用"）

**替代方案**：全部返回 401（前端无法区分）

#### 决策 4：401 跳转延迟 1.5s

**选择**: `notify.warning()` 提示 → 1.5s 后跳转

**理由**:
- 用户友好度（NFR-2）：避免无提示突兀跳走
- 防无限跳转：`/auth/forbidden` 本身不要求登录

**替代方案**：立即跳转（用户体验差）

#### 决策 5：sidebar 运维段仅显示 2 项

**选择**: cron-status / audit 显示；alert-config / sql-templates 创建文件但不加 sidebar

**理由**:
- 避免 sidebar 过长（超过两屏）
- 后续 story 可随时追加到 sidebar（基础设施已就位）

**替代方案**：全部显示 4 项（sidebar 过长，UX 不佳）

## 3. 后端详细设计

### 3.1 文件结构

```
ops-site/internal/server/middleware/
├── auth.go          # 本 story 新增
├── request_id.go    # Story 0.1 迁移（从 server.go）
└── cors.go          # Story 0.1 迁移（从 server.go）
```

### 3.2 核心数据结构

```go
// auth.go

package middleware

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

// 全局缓存实例
var (
    authCache     sync.Map
    cacheTTL      time.Duration
    cleanInterval = 30 * time.Second
    cleanOnce     sync.Once  // 确保清理 goroutine 只启动一次
)

// 主站响应结构
type MainStationResponse struct {
    Success bool     `json:"success"`
    Message string   `json:"message"`
    Data    UserInfo `json:"data"`
}

// 错误类型
type MainStationError struct {
    Type string  // "unauthorized" | "server_error" | "unreachable"
    Err  error
}
```

### 3.3 Middleware 核心逻辑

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
        setCachedAuth(cacheKey, user, cacheTTL)
        setUserContext(c, user)
        c.Next()
    }
}
```

### 3.4 关键函数实现

#### 凭据提取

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

#### 缓存 key 生成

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

#### 主站调用

```go
func callMainStationAuth(cfg *config.Config, token, cookie string, c *gin.Context) (*UserInfo, error) {
    client := &http.Client{Timeout: 3 * time.Second}
    
    endpoint := cfg.MainStationURL + cfg.MainStationAuthEndpoint
    req, _ := http.NewRequest("GET", endpoint, nil)
    
    if token != "" {
        req.Header.Set("Authorization", "Bearer "+token)
        // 从 token 提取 user_id（主站要求）
        userId := extractUserIdFromToken(token)
        req.Header.Set("New-Api-User", userId)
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

#### 缓存清理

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
            return true // 继续遍历
        })
    }
}
```

#### 错误响应 envelope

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

### 3.5 路由接入

```go
// server.go 修改

func NewRouter(cfg *config.Config, db *gorm.DB) *gin.Engine {
    // ... 现有代码（Recovery / RequestID / CORS）...
    
    // API v1 路由组 — 全部需要鉴权
    apiV1 := router.Group("/api/v1")
    apiV1.Use(middleware.MainStationAuth(cfg))  // 👈 关键接入点
    
    // 临时占位（K6 冒烟用）
    apiV1.GET("/portal-links", func(c *gin.Context) {
        // 此时 c.GetInt("id") 必有值（middleware 保证）
        userId := c.GetInt("id")
        c.JSON(200, gin.H{
            "success": true,
            "data": []any{},
            "user_id": userId,
        })
    })
    
    // 删除原来的 stubAdminAuth
    
    return router
}
```

### 3.6 配置新增

```go
// internal/config/config.go

type Config struct {
    // ... 现有字段 ...
    
    // 本 story 新增
    AuthCacheTTL            int    `env:"OPS_SITE_AUTH_CACHE_TTL_SEC" envDefault:"60"`
    MainStationAuthEndpoint string `env:"OPS_SITE_MAIN_STATION_AUTH_ENDPOINT" envDefault:"/api/user/self"`
}

// Validate 追加校验
func (c *Config) Validate() error {
    // ... 现有校验 ...
    
    if c.AuthCacheTTL < 0 || c.AuthCacheTTL > 300 {
        return fmt.Errorf("AUTH_CACHE_TTL 必须在 0-300 之间")
    }
    
    return nil
}
```

## 4. 前端详细设计

### 4.1 文件结构

```
ops-site/web/src/
├── lib/
│   ├── http.ts          # 本 story 新增（axios + 拦截器）
│   ├── notify.ts        # 升级（集成 sonner）
│   └── confirm.ts       # 未来 story（本 story 不涉及）
├── routes/
│   ├── __root.tsx       # 修改（sidebar 8 nav）
│   ├── auth/
│   │   └── forbidden.tsx  # 新增（403 页面）
│   ├── portal/
│   │   └── index.tsx    # 修改（region-tabs）
│   └── _admin.tsx       # 新增（layout）
│       ├── cron-status/index.tsx
│       ├── audit/index.tsx
│       ├── alert-config/index.tsx
│       └── sql-templates/index.tsx
└── main.tsx             # 修改（QueryClient 配置）
```

### 4.2 axios 实例 + 拦截器

```typescript
// lib/http.ts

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

### 4.3 notify.ts 升级

```typescript
// lib/notify.ts

import { toast } from 'sonner'

export const notify = {
  success: (msg: string) => {
    toast.success(msg, { duration: 3000, position: 'top-right' })
  },
  error: (msg: string) => {
    toast.error(msg, { duration: 4000, position: 'top-right' })
  },
  warning: (msg: string) => {
    toast.warning(msg, { duration: 1500, position: 'top-right' })
  },
  info: (msg: string) => {
    toast.info(msg, { duration: 3000, position: 'top-right' })
  },
}
```

### 4.4 TanStack Query 配置

```typescript
// main.tsx

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { Toaster } from 'sonner'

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

function App() {
  return (
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
      <Toaster richColors />
    </QueryClientProvider>
  )
}
```

### 4.5 403 Forbidden 页面

```tsx
// routes/auth/forbidden.tsx

import { Link } from '@tanstack/react-router'
import { ShieldAlert } from 'lucide-react'
import { createFileRoute } from '@tanstack/react-router'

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

### 4.6 __root.tsx 升级（sidebar 8 nav）

关键修改点：
1. 业务 nav 6 项保持不变
2. 新增分隔线 + "运维"小标
3. 运维 nav 2 项（cron-status / audit）
4. active 样式严格对齐原型：`bg-blue-100 text-blue-700 border-l-2 border-blue-600`

（完整代码见第 4 部分呈现）

### 4.7 _admin Layout

```tsx
// routes/_admin.tsx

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

### 4.8 Portal region-tabs

```tsx
// routes/portal/index.tsx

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
              className={`pb-3 px-1 border-b-2 font-medium text-sm ${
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
          className="block p-4 bg-white border border-slate-200 rounded-lg hover:shadow-md"
        >
          <h3 className="font-semibold text-slate-900">示例链接</h3>
          <p className="mt-1 text-sm text-slate-600">点击在新标签页打开</p>
        </a>
      </div>
    </div>
  )
}
```

### 4.9 ESLint 规则（安全约束）

```javascript
// eslint.config.js

export default [
  // ... 现有配置
  {
    rules: {
      'react/jsx-no-target-blank': ['error', {
        allowReferrer: false,
        enforceDynamicLinks: 'always',
      }],
    },
  },
]
```

## 5. 测试策略

### 5.1 后端单元测试（6 个用例）

**文件**: `internal/server/middleware/auth_test.go`

**用例清单**:
1. 缓存命中 → 不调主站，直接放行
2. 缓存穿透 + 主站 200 + role=10 → 写缓存 + 放行
3. 主站 200 + role=1 → 403 envelope
4. 主站 401 → 401 envelope + 不写缓存
5. 主站 5xx → 502 envelope
6. 缺失 Authorization 和 cookie → 401 envelope

**技术栈**: `httptest.NewServer` mock 主站端点，零外部依赖

### 5.2 前端单元测试（3 个用例）

**文件**: `web/src/lib/http.test.ts`

**用例清单**:
1. 401 触发 `window.location.href` 跳转
2. 403 触发 `/auth/forbidden` 跳转
3. 500 触发 `notify.error` toast

**技术栈**: `vitest` + `msw` mock axios

### 5.3 静态扫描

**文件**: `scripts/check_auth_middleware.sh`

**检查项**:
1. `apiV1.Use(middleware.MainStationAuth)` 必须存在
2. `auth.go` 不引入 `gorm` 或 `database/sql`

### 5.4 W0 PoC K6 端到端冒烟

**文件**: `scripts/smoke_w0_k6.sh`

**流程**:
1. curl 登录主站 admin → 拿 token
2. curl ops-site `/api/v1/portal-links` → 200
3. 查询 `audit_log` → actor = `ops-site:user:<uid>`

**通过条件**: 全部步骤返回 0

## 6. 数据流与状态管理

### 6.1 鉴权状态流转

```
浏览器本地
├─ localStorage: access_token（如有）
└─ cookie: session_id（同源场景）
  ↓
axios request interceptor
  ↓ 注入 Authorization header
ops-site middleware
  ↓ 查缓存 / 调主站
ginCtx
├─ c.Set("id", userId)
├─ c.Set("username", ...)
└─ c.Set("role", ...)
  ↓
handler 读取 c.GetInt("id")
  ↓
audit.UserActor(userId) → "ops-site:user:<uid>"
```

### 6.2 缓存生命周期

```
首次请求
  ↓ 缓存穿透
主站返回 200 + role≥10
  ↓ 写入 sync.Map
  key: SHA256(token)
  value: {user, expireAt: now + 60s}
  ↓
后续请求（60s 内）
  ↓ 缓存命中
直接放行（不调主站）
  ↓
60s 后
  ↓ 后台 goroutine 清理
缓存失效 → 下次请求重新调主站
```

### 6.3 错误传播路径

```
主站异常（5xx / timeout）
  ↓ middleware 返回 502
axios 拦截器
  ↓ status >= 500
notify.error("系统异常")
  ↓ TanStack Query retry
最多 3 次
  ↓ 仍失败
toast 红色提示，不跳转
```

## 7. 安全考虑

### 7.1 缓存安全

- **缓存 key 哈希化**: SHA256(token) 而非明文，避免内存泄漏 token
- **TTL 上限 300s**: 配置校验，防止配置错误导致过长缓存
- **后台清理**: 防止长时间运行内存泄漏

### 7.2 跳转安全

- **redirect 参数编码**: `encodeURIComponent(window.location.href)` 防 XSS
- **rel="noopener noreferrer"**: Portal 卡片新标签页打开，防 `window.opener` 反向操控
- **ESLint 强制**: `react/jsx-no-target-blank` 规则自动校验

### 7.3 CORS 与 cookie

- **同源场景**: cookie 自动透传（ops-site 与主站同域）
- **跨域场景**: 走 Authorization header + `New-Api-User` header
- **withCredentials**: axios 配置开启，支持跨域 cookie

## 8. 性能考虑

### 8.1 缓存命中率

- **预期**: 60s TTL，单用户每分钟约 10 次请求 → 命中率 90%
- **雪崩防护**: 无缓存时，100 并发会打爆主站；有缓存后，100 并发 → 主站仅承受 10 个真实请求

### 8.2 主站调用超时

- **3s 超时**: 比普通业务（5s）更严格，鉴权失败快速返回
- **不重试**: 写动作才重试，鉴权失败立即返回 401

### 8.3 前端 retry 策略

- **4xx 不重试**: 避免 401 时反复调用触发多次跳转
- **5xx 重试 3 次**: 临时网络抖动容错

## 9. 可观测性

### 9.1 日志记录点

- middleware 每次调主站：记录 `userId`, `endpoint`, `latency`, `status`
- 缓存命中：debug 级别
- 主站 5xx：error 级别 + 告警

### 9.2 审计记录

- 每次成功鉴权：`audit_log.action = "auth.success"`
- actor: `ops-site:user:<uid>`
- object_type: `session`
- object_id: `request_id`

## 10. 未来扩展

### 10.1 短期（W1-W7）

- alert-config / sql-templates 加入 sidebar（仅追加 navItems）
- 真实 portal_link CRUD（Epic 6）

### 10.2 中期（V2）

- 缓存升级为 Redis（多实例部署）
- 主站 `/api/user/self` 改为 gRPC（性能优化）
- 角色细粒度控制（不同页面要求不同 role）

### 10.3 长期

- SSO 集成（主站支持 OIDC 后自动升级）
- 审计日志可视化查询

## 11. 风险与缓解

### 11.1 主站不可用

**风险**: 主站挂掉 → ops-site 无法鉴权 → 完全不可用

**缓解**:
- 缓存 60s 兜底（主站短时间抖动不影响）
- 主站告警优先级高于 ops-site
- 未来引入降级策略（缓存延长到 5 分钟）

### 11.2 缓存击穿

**风险**: 60s 后大量并发 → 同时调主站 → 雪崩

**缓解**:
- 缓存更新用 `sync.Once` 保证单次请求（未来优化）
- 主站限流保护

### 11.3 token 窃取

**风险**: token 存 localStorage → XSS 攻击可窃取

**缓解**:
- V1 接受此风险（主站同样用 localStorage）
- 未来升级 HttpOnly cookie

## 12. 交付清单

### 12.1 代码文件

**后端**:
- `internal/server/middleware/auth.go`（新增）
- `internal/server/middleware/request_id.go`（迁移）
- `internal/server/middleware/cors.go`（迁移）
- `internal/server/server.go`（修改：接入 middleware）
- `internal/config/config.go`（修改：新增 2 个字段）

**前端**:
- `web/src/lib/http.ts`（新增）
- `web/src/lib/notify.ts`（升级）
- `web/src/routes/__root.tsx`（修改）
- `web/src/routes/_admin.tsx`（新增）
- `web/src/routes/_admin/{cron-status,audit,alert-config,sql-templates}/index.tsx`（新增 4 个）
- `web/src/routes/auth/forbidden.tsx`（新增）
- `web/src/routes/portal/index.tsx`（修改）
- `web/src/main.tsx`（修改）
- `web/eslint.config.js`（修改）

### 12.2 测试文件

- `internal/server/middleware/auth_test.go`（新增）
- `web/src/lib/http.test.ts`（新增）
- `scripts/check_auth_middleware.sh`（新增）
- `scripts/smoke_w0_k6.sh`（新增）

### 12.3 配置文件

- `.env.example`（追加 2 行）
- `ops-site/CLAUDE.md`（追加 2 个 env 说明）

### 12.4 文档

- 本设计文档
- 实施计划（由 writing-plans skill 生成）

## 13. 验收标准

1. ✅ 后端 6 个单元测试全过
2. ✅ 前端 3 个拦截器测试全过
3. ✅ 静态扫描通过（路由覆盖 + 依赖检查）
4. ✅ W0 PoC K6 冒烟脚本通过（真实主站登录 → ops-site 调用 → audit_log 正确）
5. ✅ sidebar 8 nav 显示正确（6 业务 + 2 运维）
6. ✅ 4 个运维子页占位文件存在且可访问
7. ✅ Portal region-tabs 切换正常
8. ✅ 手动测试：token 过期 → 401 → 跳主站登录 → 登录回跳 ops-site

## 14. 参考资料

- [Story 0.8 用户故事](../bmad/stories-ops-site-20260602/0-8-auth-pipeline-and-frontend-shell.md)
- [架构文档 D2.1](../bmad/architecture/architecture-ops-site-20260602/architecture.md#D2.1)
- [架构文档 §817-821 鉴权流程](../bmad/architecture/architecture-ops-site-20260602/architecture.md#鉴权流程)
- [主站 controller/user.go](../../../controller/user.go) - `/api/user/self` 端点
- [主站 middleware/auth.go](../../../middleware/auth.go) - `authHelper` 函数
- [Story 0.1 前端骨架](../bmad/stories-ops-site-20260602/0-1-project-skeleton.md)

---

**设计完成日期**: 2026-06-03  
**下一步**: 调用 writing-plans skill 生成实施计划

