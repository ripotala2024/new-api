# 令牌 RPM 限速与固定渠道绑定 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 给 Token 增加管理员级 RPM 限速与固定渠道绑定两项策略，仅 admin 可写、可见，运行时复用现有限流与强制渠道路径。

**Architecture:** Token 表新增三个独立列（`rpm_limit / channel_route_enabled / channel_route_id`），由 GORM `AutoMigrate` 自动建列；`TokenAuth` 中间件按需注入 `specific_channel_id`（header 优先）；新增 `TokenRateLimit` 中间件复用 `userRedisRateLimiter` 同款滑窗算法（Redis/内存双模）；前端 default+classic 双主题各加一段管理员策略表单 + 复用渠道列表接口的可搜索 Combobox。

**Tech Stack:** Go 1.22+, Gin, GORM, Redis go-redis；React 19 + Base UI（default 主题）/ React 18 + Semi Design（classic 主题）；i18n: `nicksnyder/go-i18n` (yaml) + i18next (json)。

**关联文档：** [设计文档](../superpowers/specs/2026-05-14-token-rpm-and-channel-binding-design.md)

---

## 文件结构总览

| 路径 | 动作 | 责任 |
|---|---|---|
| `model/token.go` | 修改 | 新增 3 列字段 + 把字段写入 `Update()` 的 Select 列表 |
| `controller/token.go` | 修改 | `AddToken/UpdateToken` 增加权限门 + 字段一致性校验 |
| `i18n/keys.go` + `i18n/locales/{en,zh-CN,zh-TW}.yaml` | 修改 | 新增 2 个 i18n key |
| `middleware/rate-limit.go` | 修改 | 新增 `TokenRateLimit()` 中间件工厂 |
| `middleware/auth.go` | 修改 | `SetupContextForToken` 注入 `specific_channel_id`（header 缺席时） + token RPM 上下文 |
| `router/relay-router.go` | 修改 | 在每个 `TokenAuth()` 后接入 `TokenRateLimit()` |
| `middleware/rate-limit_test.go` | 新增 | RPM 中间件单测（内存/直通/超限） |
| `controller/token_test.go` | 新增 | 权限门 + 字段一致性测试 |
| `web/default/src/features/keys/types.ts` | 修改 | `apiKeySchema` + `ApiKeyFormData` 加 3 字段 |
| `web/default/src/features/keys/lib/api-key-form.ts` | 修改 | zod schema + defaults + payload 转换 |
| `web/default/src/features/keys/components/token-channel-combobox.tsx` | 新增 | 渠道下拉（克隆 group combobox 结构） |
| `web/default/src/features/keys/components/api-keys-mutate-drawer.tsx` | 修改 | 接入「管理员策略」分组（条件渲染） |
| `web/default/src/i18n/locales/{en,zh,...}.json` | 修改 | 前端文案 |
| `web/classic/src/components/table/tokens/modals/EditTokenModal.jsx` | 修改 | classic 主题对等表单 |

---

## Task 1: 数据模型 — Token 表新增三列

**Files:**
- Modify: `model/token.go:14-35` (Token struct)
- Modify: `model/token.go:300-302` (Update 函数 Select 列表)

- [ ] **Step 1: 在 Token struct 中新增三列**

在 `model/token.go` 的 `Token` struct 中，紧跟 `Remark` 字段之后、`DeletedAt` 之前插入：

```go
	// 管理员令牌策略字段（仅 RoleAdminUser 及以上可写；零值即未启用）
	RPMLimit            int  `json:"rpm_limit" gorm:"default:0"`
	ChannelRouteEnabled bool `json:"channel_route_enabled" gorm:"default:false"`
	ChannelRouteId      int  `json:"channel_route_id" gorm:"default:0"`
```

- [ ] **Step 2: 把三个新列加入 `Update` 的 Select 白名单**

定位 `model/token.go:300-301`，将原本的 Select 列表：

```go
	err = DB.Model(token).Select("name", "status", "expired_time", "remain_quota", "unlimited_quota",
		"model_limits_enabled", "model_limits", "allow_ips", "group", "cross_group_retry", "dept_id", "remark").Updates(token).Error
```

替换为：

```go
	err = DB.Model(token).Select("name", "status", "expired_time", "remain_quota", "unlimited_quota",
		"model_limits_enabled", "model_limits", "allow_ips", "group", "cross_group_retry", "dept_id", "remark",
		"rpm_limit", "channel_route_enabled", "channel_route_id").Updates(token).Error
```

- [ ] **Step 3: 编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/.claude/worktrees/sad-goodall-590356 && go build ./model/...`
Expected: 无错误。

- [ ] **Step 4: 启动一次以触发 AutoMigrate（SQLite 即可，本地最快）**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/.claude/worktrees/sad-goodall-590356 && SQL_DSN= go run main.go 2>&1 | head -40`
Expected: 输出含 `database migrated`，启动后 Ctrl+C 终止。

> 说明：`AutoMigrate` 会自动 `ADD COLUMN` 到 `tokens` 表。SQLite 不支持 `ALTER COLUMN`，但仅 `ADD COLUMN` 是支持的。MySQL/PostgreSQL 由 CI 验证。

- [ ] **Step 5: 提交**

```bash
git add model/token.go
git commit -m "feat(token): add rpm_limit / channel_route_enabled / channel_route_id columns"
```

---

## Task 2: i18n key 与翻译文案

**Files:**
- Modify: `i18n/keys.go:60-74` (token 相关 const block)
- Modify: `i18n/locales/en.yaml`
- Modify: `i18n/locales/zh-CN.yaml`
- Modify: `i18n/locales/zh-TW.yaml`

- [ ] **Step 1: 添加 i18n key 常量**

在 `i18n/keys.go` 第 60-74 行的 token-related const 块末尾（`MsgTokenDeptLimitBelowAllocated` 之后）新增两行：

```go
	// 管理员令牌策略字段
	MsgTokenRPMLimitExceeded       = "token.rpm_limit_exceeded"
	MsgTokenChannelRouteIdRequired = "token.channel_route_id_required"
```

- [ ] **Step 2: 添加英文翻译**

在 `i18n/locales/en.yaml` 中检索 `token.quota_exceed_dept_limit:`，在该行附近的 `token.*` 区域追加：

```yaml
token.rpm_limit_exceeded: "Token RPM limit exceeded: max {{.Max}}/min"
token.channel_route_id_required: "channel_route_id is required when channel_route_enabled is true"
```

- [ ] **Step 3: 添加简中翻译**

在 `i18n/locales/zh-CN.yaml` 同位置（`token.*` 区域）追加：

```yaml
token.rpm_limit_exceeded: "令牌 RPM 已超限：最大 {{.Max}}/分钟"
token.channel_route_id_required: "启用固定渠道时必须指定渠道 ID"
```

- [ ] **Step 4: 添加繁中翻译**

在 `i18n/locales/zh-TW.yaml` 同位置追加：

```yaml
token.rpm_limit_exceeded: "令牌 RPM 已超限：最大 {{.Max}}/分鐘"
token.channel_route_id_required: "啟用固定渠道時必須指定渠道 ID"
```

- [ ] **Step 5: 编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/.claude/worktrees/sad-goodall-590356 && go build ./i18n/...`
Expected: 无错误。

- [ ] **Step 6: 提交**

```bash
git add i18n/keys.go i18n/locales/en.yaml i18n/locales/zh-CN.yaml i18n/locales/zh-TW.yaml
git commit -m "feat(i18n): add token rpm/channel-route i18n keys"
```

---

## Task 3: 后端 — Controller 权限门 + 字段一致性校验

**Files:**
- Modify: `controller/token.go:187-262` (AddToken)
- Modify: `controller/token.go:278-353` (UpdateToken)

> **关键决策（来自 spec § 3 / § 4.3）**：
> - 非管理员的策略字段被**静默清零**（不报错、不拒整请求）。
> - 启用绑定但 ID ≤ 0 → 400 + `MsgTokenChannelRouteIdRequired`。
> - `RPMLimit < 0` 强制归零。
> - role 在 context 里取自 `c.GetInt("role")`，已由 `middleware/auth.go::authHelper` 注入。

- [ ] **Step 1: 抽取一个内部辅助函数**

在 `controller/token.go` 文件末尾（`validateTokenQuotaAgainstDept` 函数附近）追加一个小辅助：

```go
// applyAdminTokenPolicy 处理管理员级令牌策略字段（RPMLimit / ChannelRouteEnabled / ChannelRouteId）。
// 非管理员请求会静默清零这些字段；任何角色都会执行字段间一致性校验。
// 校验失败时已写 response，调用方应直接 return。
func applyAdminTokenPolicy(c *gin.Context, token *model.Token) bool {
	if c.GetInt("role") < common.RoleAdminUser {
		token.RPMLimit = 0
		token.ChannelRouteEnabled = false
		token.ChannelRouteId = 0
	}
	if token.RPMLimit < 0 {
		token.RPMLimit = 0
	}
	if token.ChannelRouteEnabled && token.ChannelRouteId <= 0 {
		common.ApiErrorI18n(c, i18n.MsgTokenChannelRouteIdRequired)
		return false
	}
	return true
}
```

- [ ] **Step 2: 在 AddToken 中接入策略**

在 `controller/token.go:236-252` 的 `cleanToken := model.Token{...}` 构造**之前**插入：

```go
	if !applyAdminTokenPolicy(c, &token) {
		return
	}
```

并把构造体扩展为：

```go
	cleanToken := model.Token{
		UserId:              c.GetInt("id"),
		Name:                token.Name,
		Key:                 key,
		CreatedTime:         common.GetTimestamp(),
		AccessedTime:        common.GetTimestamp(),
		ExpiredTime:         token.ExpiredTime,
		RemainQuota:         token.RemainQuota,
		UnlimitedQuota:      token.UnlimitedQuota,
		ModelLimitsEnabled:  token.ModelLimitsEnabled,
		ModelLimits:         token.ModelLimits,
		AllowIps:            token.AllowIps,
		Group:               token.Group,
		CrossGroupRetry:     token.CrossGroupRetry,
		DeptId:              token.DeptId,
		Remark:              token.Remark,
		RPMLimit:            token.RPMLimit,
		ChannelRouteEnabled: token.ChannelRouteEnabled,
		ChannelRouteId:      token.ChannelRouteId,
	}
```

- [ ] **Step 3: 在 UpdateToken 中接入策略**

定位 `controller/token.go:317-342` 的 `if statusOnly != "" { ... } else { ... }` 块。在 `else` 分支顶部（紧贴 `// 部门额度校验` 上方）插入：

```go
		if !applyAdminTokenPolicy(c, &token) {
			return
		}
```

并把 `else` 分支末尾的 `cleanToken.Remark = token.Remark` 之后追加：

```go
		cleanToken.RPMLimit = token.RPMLimit
		cleanToken.ChannelRouteEnabled = token.ChannelRouteEnabled
		cleanToken.ChannelRouteId = token.ChannelRouteId
```

- [ ] **Step 4: 编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/.claude/worktrees/sad-goodall-590356 && go build ./controller/...`
Expected: 无错误。

- [ ] **Step 5: 提交**

```bash
git add controller/token.go
git commit -m "feat(token): admin-only policy fields with role gate and consistency check"
```

---

## Task 4: 后端 — 中间件 `TokenRateLimit`

**Files:**
- Modify: `middleware/rate-limit.go` (文件末尾追加)

> **关键决策**：
> - 仅 `RPMLimit > 0` 时拦截；`= 0` 直通。
> - 滑窗 60s，max = `RPMLimit`，key = `rateLimit:TR:token:{tokenId}`。
> - 复用现有 `userRedisRateLimiter`（已抽出"按字符串 key 限流"语义）+ `inMemoryRateLimiter`（go map+lock）。
> - 超限 → 429 + i18n `MsgTokenRPMLimitExceeded`，参数 `Max=RPMLimit`。

- [ ] **Step 1: 在 `middleware/rate-limit.go` 末尾追加 `TokenRateLimit`**

```go
// TokenRateLimit returns a per-token RPM limiter.
// Reads token id and rpm limit from gin context (set by TokenAuth).
// When rpm <= 0 (default), the middleware is a no-op.
// Window is fixed 60s. Exceeding the limit aborts with 429.
func TokenRateLimit() func(c *gin.Context) {
	return func(c *gin.Context) {
		tokenId := c.GetInt("token_id")
		rpm := c.GetInt("token_rpm_limit")
		if tokenId <= 0 || rpm <= 0 {
			c.Next()
			return
		}
		const window int64 = 60
		if common.RedisEnabled {
			key := fmt.Sprintf("rateLimit:TR:token:%d", tokenId)
			userRedisRateLimiter(c, rpm, window, key)
			if c.IsAborted() {
				// Replace the body with i18n-aware payload.
			}
			return
		}
		// in-memory fallback
		inMemoryRateLimiter.Init(common.RateLimitKeyExpirationDuration)
		key := fmt.Sprintf("TR:token:%d", tokenId)
		if !inMemoryRateLimiter.Request(key, rpm, window) {
			abortWithOpenAiMessage(c, http.StatusTooManyRequests,
				i18n.T(c, i18n.MsgTokenRPMLimitExceeded, map[string]any{"Max": rpm}))
			return
		}
	}
}
```

> 注意：上面 Redis 分支保留了 `userRedisRateLimiter`（已写 c.Status + c.Abort），但它给的是裸 status 不带 i18n body。为了在 Redis 模式下也输出统一文案，下一步重构。

- [ ] **Step 2: 抽出"判定但不响应"的 Redis 限流原语**

在 `middleware/rate-limit.go` 中，紧跟 `userRedisRateLimiter` 函数定义之后追加：

```go
// userRedisRateLimitCheck is a non-aborting variant of userRedisRateLimiter.
// Returns (allowed, ok) where ok=false means infrastructure failure (caller decides fallback).
// Caller is responsible for emitting the response on disallowed/error.
func userRedisRateLimitCheck(ctx context.Context, key string, maxRequestNum int, duration int64) (allowed bool, ok bool) {
	rdb := common.RDB
	listLength, err := rdb.LLen(ctx, key).Result()
	if err != nil {
		return false, false
	}
	if listLength < int64(maxRequestNum) {
		rdb.LPush(ctx, key, time.Now().Format(timeFormat))
		rdb.Expire(ctx, key, common.RateLimitKeyExpirationDuration)
		return true, true
	}
	oldTimeStr, _ := rdb.LIndex(ctx, key, -1).Result()
	oldTime, err := time.Parse(timeFormat, oldTimeStr)
	if err != nil {
		return false, false
	}
	nowTime := time.Now()
	if int64(nowTime.Sub(oldTime).Seconds()) < duration {
		rdb.Expire(ctx, key, common.RateLimitKeyExpirationDuration)
		return false, true
	}
	rdb.LPush(ctx, key, time.Now().Format(timeFormat))
	rdb.LTrim(ctx, key, 0, int64(maxRequestNum-1))
	rdb.Expire(ctx, key, common.RateLimitKeyExpirationDuration)
	return true, true
}
```

- [ ] **Step 3: 重写 `TokenRateLimit` 使用新原语**

把 Step 1 的 `TokenRateLimit` 替换为：

```go
func TokenRateLimit() func(c *gin.Context) {
	return func(c *gin.Context) {
		tokenId := c.GetInt("token_id")
		rpm := c.GetInt("token_rpm_limit")
		if tokenId <= 0 || rpm <= 0 {
			c.Next()
			return
		}
		const window int64 = 60
		if common.RedisEnabled {
			key := fmt.Sprintf("rateLimit:TR:token:%d", tokenId)
			allowed, ok := userRedisRateLimitCheck(context.Background(), key, rpm, window)
			if !ok {
				abortWithOpenAiMessage(c, http.StatusInternalServerError,
					common.TranslateMessage(c, i18n.MsgRetryLater))
				return
			}
			if !allowed {
				abortWithOpenAiMessage(c, http.StatusTooManyRequests,
					i18n.T(c, i18n.MsgTokenRPMLimitExceeded, map[string]any{"Max": rpm}))
				return
			}
			return
		}
		inMemoryRateLimiter.Init(common.RateLimitKeyExpirationDuration)
		key := fmt.Sprintf("TR:token:%d", tokenId)
		if !inMemoryRateLimiter.Request(key, rpm, window) {
			abortWithOpenAiMessage(c, http.StatusTooManyRequests,
				i18n.T(c, i18n.MsgTokenRPMLimitExceeded, map[string]any{"Max": rpm}))
			return
		}
	}
}
```

- [ ] **Step 4: 确认 import 完整**

`middleware/rate-limit.go` 文件顶部的 import 应已包含 `context`、`fmt`、`net/http`、`time`、`github.com/QuantumNous/new-api/common`、`github.com/gin-gonic/gin`。新增需要：

```go
	"github.com/QuantumNous/new-api/i18n"
```

确保已 import；若未 import 则补上。

- [ ] **Step 5: 编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/.claude/worktrees/sad-goodall-590356 && go build ./middleware/...`
Expected: 无错误。

- [ ] **Step 6: 提交**

```bash
git add middleware/rate-limit.go
git commit -m "feat(middleware): TokenRateLimit middleware with Redis/in-memory dual mode"
```

---

## Task 5: 后端 — TokenAuth 注入 specific_channel_id 与 RPM 上下文

**Files:**
- Modify: `middleware/auth.go:471-481` (`SetupContextForToken` 的尾部，紧贴 `if len(parts) > 1 ...` 之前)

> **关键决策**：
> - header `Channel-Id`（`parts[1]` 路径）已在 `middleware/auth.go:475` 优先注入；令牌绑定**仅在未注入时**补刀。
> - 把 `RPMLimit` 写入 `c.Set("token_rpm_limit", token.RPMLimit)` 供 `TokenRateLimit` 消费。
> - 渠道不存在/禁用由 distributor 既有分支处理（403/400），此处不二次校验。

- [ ] **Step 1: 在 SetupContextForToken 中注入新上下文**

定位 `middleware/auth.go:471-472`（紧随 `common.SetContextKey(c, constant.ContextKeyTokenCrossGroupRetry, token.CrossGroupRetry)`）插入：

```go
	common.SetContextKey(c, constant.ContextKeyTokenRPMLimit, token.RPMLimit)
	c.Set("token_rpm_limit", token.RPMLimit)

	if token.ChannelRouteEnabled && token.ChannelRouteId > 0 {
		if _, headerSet := c.Get("specific_channel_id"); !headerSet {
			c.Set("specific_channel_id", strconv.Itoa(token.ChannelRouteId))
		}
	}
```

> 说明：使用 `c.Set("token_rpm_limit", ...)` 是为兼容 `c.GetInt(...)`（gin 默认可读 int）。`ContextKeyTokenRPMLimit` 提供常量化访问入口供未来其他中间件复用。

- [ ] **Step 2: 添加 ContextKey 常量**

在 `constant/context_key.go:22`（`ContextKeyTokenDeptId` 之后、`ContextKey channel related` 注释之前）插入：

```go
	ContextKeyTokenRPMLimit          ContextKey = "token_rpm_limit"
```

- [ ] **Step 3: 确认 import**

`middleware/auth.go` 已 import `"strconv"`（第 11 行用于其他逻辑）。无需补 import。

- [ ] **Step 4: 编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/.claude/worktrees/sad-goodall-590356 && go build ./middleware/... ./constant/...`
Expected: 无错误。

- [ ] **Step 5: 提交**

```bash
git add middleware/auth.go constant/context_key.go
git commit -m "feat(middleware): inject token-bound channel and RPM into request context"
```

---

## Task 6: 后端 — Router 接入 TokenRateLimit

**Files:**
- Modify: `router/relay-router.go:69-73` (relayV1Router)
- Modify: `router/relay-router.go:189-194` (relayGeminiRouter)
- Modify: `router/relay-router.go:179-182` (relaySunoRouter)
- Modify: `router/relay-router.go:204-205` (registerMjRouterGroup)

> **范围说明**：所有用 `middleware.TokenAuth()` 的 relay 入口都要挂 `TokenRateLimit()`。`/v1/models`、`/v1beta/models`、`/v1beta/openai/models`、`/pg`（playground）这些**只读 / 非计费**端点不挂 — RPM 限的是 relay 调用本身。

- [ ] **Step 1: relayV1Router 接入**

定位 `router/relay-router.go:72-73`：

```go
	relayV1Router.Use(middleware.TokenAuth())
	relayV1Router.Use(middleware.ModelRequestRateLimit())
```

替换为：

```go
	relayV1Router.Use(middleware.TokenAuth())
	relayV1Router.Use(middleware.TokenRateLimit())
	relayV1Router.Use(middleware.ModelRequestRateLimit())
```

- [ ] **Step 2: relayGeminiRouter 接入**

定位 `router/relay-router.go:192-193`：

```go
	relayGeminiRouter.Use(middleware.TokenAuth())
	relayGeminiRouter.Use(middleware.ModelRequestRateLimit())
```

替换为：

```go
	relayGeminiRouter.Use(middleware.TokenAuth())
	relayGeminiRouter.Use(middleware.TokenRateLimit())
	relayGeminiRouter.Use(middleware.ModelRequestRateLimit())
```

- [ ] **Step 3: relaySunoRouter 接入**

定位 `router/relay-router.go:182`：

```go
	relaySunoRouter.Use(middleware.TokenAuth(), middleware.Distribute())
```

替换为：

```go
	relaySunoRouter.Use(middleware.TokenAuth(), middleware.TokenRateLimit(), middleware.Distribute())
```

- [ ] **Step 4: registerMjRouterGroup 接入**

定位 `router/relay-router.go:205`：

```go
	relayMjRouter.Use(middleware.TokenAuth(), middleware.Distribute())
```

替换为：

```go
	relayMjRouter.Use(middleware.TokenAuth(), middleware.TokenRateLimit(), middleware.Distribute())
```

- [ ] **Step 5: 编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/.claude/worktrees/sad-goodall-590356 && go build ./router/...`
Expected: 无错误。

- [ ] **Step 6: 全栈编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/.claude/worktrees/sad-goodall-590356 && go build ./...`
Expected: 无错误。

- [ ] **Step 7: 提交**

```bash
git add router/relay-router.go
git commit -m "feat(router): wire TokenRateLimit into all relay entry points"
```

---

## Task 7: 后端单测 — TokenRateLimit 中间件

**Files:**
- Create: `middleware/rate-limit_test.go`

> 项目中既有的 middleware 单测较少；本测覆盖**内存模式**（CI 默认无 Redis），Redis 模式留作集成测试。
> 使用 `gin.SetMode(gin.TestMode) + httptest.NewRecorder` 标准 pattern。

- [ ] **Step 1: 创建测试文件**

```go
package middleware

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
	// 强制走内存限流分支
	common.RedisEnabled = false
}

// newTokenRateLimitRouter builds a gin engine with TokenRateLimit gated by
// pre-injected (token_id, token_rpm_limit) — both as int.
func newTokenRateLimitRouter(tokenId, rpm int) *gin.Engine {
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("token_id", tokenId)
		c.Set("token_rpm_limit", rpm)
		c.Next()
	})
	r.Use(TokenRateLimit())
	r.GET("/ping", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})
	return r
}

func doPing(t *testing.T, r *gin.Engine) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code
}
```

- [ ] **Step 2: 添加直通测试（RPM=0）**

在文件末尾追加：

```go
func TestTokenRateLimit_Disabled_PassesThrough(t *testing.T) {
	r := newTokenRateLimitRouter(1001, 0)
	for i := 0; i < 5; i++ {
		if got := doPing(t, r); got != http.StatusOK {
			t.Fatalf("attempt %d: expected 200, got %d", i+1, got)
		}
	}
}

func TestTokenRateLimit_NoTokenId_PassesThrough(t *testing.T) {
	r := newTokenRateLimitRouter(0, 100)
	if got := doPing(t, r); got != http.StatusOK {
		t.Fatalf("expected 200 when token_id<=0, got %d", got)
	}
}
```

- [ ] **Step 3: 添加超限测试**

```go
func TestTokenRateLimit_BlocksAfterMax(t *testing.T) {
	const rpm = 3
	r := newTokenRateLimitRouter(2002, rpm)

	for i := 0; i < rpm; i++ {
		if got := doPing(t, r); got != http.StatusOK {
			t.Fatalf("first %d should be 200, attempt %d got %d", rpm, i+1, got)
		}
	}
	if got := doPing(t, r); got != http.StatusTooManyRequests {
		t.Fatalf("attempt %d: expected 429, got %d", rpm+1, got)
	}
}

func TestTokenRateLimit_PerTokenIsolation(t *testing.T) {
	const rpm = 2
	rA := newTokenRateLimitRouter(3001, rpm)
	rB := newTokenRateLimitRouter(3002, rpm)

	for i := 0; i < rpm; i++ {
		if got := doPing(t, rA); got != http.StatusOK {
			t.Fatalf("A attempt %d: expected 200, got %d", i+1, got)
		}
	}
	// A 已满
	if got := doPing(t, rA); got != http.StatusTooManyRequests {
		t.Fatalf("A overflow: expected 429, got %d", got)
	}
	// B 不受影响
	if got := doPing(t, rB); got != http.StatusOK {
		t.Fatalf("B should still be OK, got %d", got)
	}
}
```

- [ ] **Step 4: 添加并发安全冒烟测试**

```go
func TestTokenRateLimit_ConcurrentSafety(t *testing.T) {
	const rpm = 10
	r := newTokenRateLimitRouter(4001, rpm)

	var wg sync.WaitGroup
	results := make([]int, 30)
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/ping", nil)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			results[idx] = w.Code
		}(i)
	}
	wg.Wait()

	pass, blocked := 0, 0
	for _, code := range results {
		switch code {
		case http.StatusOK:
			pass++
		case http.StatusTooManyRequests:
			blocked++
		default:
			t.Fatalf("unexpected status %d", code)
		}
	}
	if pass != rpm {
		t.Fatalf("expected exactly %d successful requests, got %d (blocked=%d)", rpm, pass, blocked)
	}
}
```

- [ ] **Step 5: 运行测试**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/.claude/worktrees/sad-goodall-590356 && go test ./middleware/ -run TokenRateLimit -v`
Expected: 4 个测试全部 PASS。

- [ ] **Step 6: 提交**

```bash
git add middleware/rate-limit_test.go
git commit -m "test(middleware): TokenRateLimit memory-mode coverage"
```

---

## Task 8: 后端单测 — Controller 权限门

**Files:**
- Create: `controller/token_policy_test.go`

> 仅测纯函数 `applyAdminTokenPolicy`，避免引入 GORM/DB；保持单元测试纯粹。

- [ ] **Step 1: 创建测试文件**

```go
package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func newPolicyCtx(role int) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader([]byte("{}")))
	c.Set("role", role)
	return c, w
}

func TestApplyAdminTokenPolicy_NonAdminCleared(t *testing.T) {
	c, _ := newPolicyCtx(common.RoleCommonUser)
	tk := &model.Token{RPMLimit: 50, ChannelRouteEnabled: true, ChannelRouteId: 7}
	if !applyAdminTokenPolicy(c, tk) {
		t.Fatalf("non-admin should pass after clearing fields")
	}
	if tk.RPMLimit != 0 || tk.ChannelRouteEnabled || tk.ChannelRouteId != 0 {
		t.Fatalf("fields should be zeroed for non-admin: %+v", tk)
	}
}

func TestApplyAdminTokenPolicy_AdminPasses(t *testing.T) {
	c, _ := newPolicyCtx(common.RoleAdminUser)
	tk := &model.Token{RPMLimit: 50, ChannelRouteEnabled: true, ChannelRouteId: 7}
	if !applyAdminTokenPolicy(c, tk) {
		t.Fatalf("admin with valid fields should pass")
	}
	if tk.RPMLimit != 50 || !tk.ChannelRouteEnabled || tk.ChannelRouteId != 7 {
		t.Fatalf("admin fields must be preserved: %+v", tk)
	}
}

func TestApplyAdminTokenPolicy_NegativeRPMNormalized(t *testing.T) {
	c, _ := newPolicyCtx(common.RoleAdminUser)
	tk := &model.Token{RPMLimit: -5}
	if !applyAdminTokenPolicy(c, tk) {
		t.Fatalf("should pass after normalizing")
	}
	if tk.RPMLimit != 0 {
		t.Fatalf("expected RPMLimit normalized to 0, got %d", tk.RPMLimit)
	}
}

func TestApplyAdminTokenPolicy_EnableWithoutId400(t *testing.T) {
	c, w := newPolicyCtx(common.RoleAdminUser)
	tk := &model.Token{ChannelRouteEnabled: true, ChannelRouteId: 0}
	if applyAdminTokenPolicy(c, tk) {
		t.Fatalf("enable without id must NOT pass")
	}
	if w.Code == 0 || w.Code == http.StatusOK {
		// ApiErrorI18n returns 200-with-success=false convention; check body shape.
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not JSON: %v / %s", err, w.Body.String())
	}
	if ok, _ := body["success"].(bool); ok {
		t.Fatalf("expected success=false in body, got %v", body)
	}
}
```

- [ ] **Step 2: 运行测试**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/.claude/worktrees/sad-goodall-590356 && go test ./controller/ -run ApplyAdminTokenPolicy -v`
Expected: 4 个测试全部 PASS。

- [ ] **Step 3: 提交**

```bash
git add controller/token_policy_test.go
git commit -m "test(controller): admin token policy gate coverage"
```

---

## Task 9: 前端 default 主题 — 类型与表单 schema

**Files:**
- Modify: `web/default/src/features/keys/types.ts`
- Modify: `web/default/src/features/keys/lib/api-key-form.ts`

- [ ] **Step 1: 扩展 `apiKeySchema`**

在 `web/default/src/features/keys/types.ts:7-30` 的 `apiKeySchema` 中，紧贴 `allow_ips` 字段之后追加：

```ts
  rpm_limit: z.number().nullish().default(0),
  channel_route_enabled: z
    .preprocess((v) => {
      if (v === 1) return true
      if (v === 0) return false
      return v
    }, z.boolean())
    .optional()
    .default(false),
  channel_route_id: z.number().nullish().default(0),
```

- [ ] **Step 2: 扩展 `ApiKeyFormData`**

在 `types.ts:67-77` 的 `ApiKeyFormData` interface 末尾追加：

```ts
  rpm_limit?: number
  channel_route_enabled?: boolean
  channel_route_id?: number
```

- [ ] **Step 3: 扩展 zod form schema**

在 `web/default/src/features/keys/lib/api-key-form.ts:10-20` 的 `apiKeyFormSchema` 中追加（紧贴 `tokenCount` 之前）：

```ts
  rpm_limit: z.number().min(0).optional(),
  channel_route_enabled: z.boolean().optional(),
  channel_route_id: z.number().nullable().optional(),
```

- [ ] **Step 4: 扩展 `API_KEY_FORM_DEFAULT_VALUES`**

在 `api-key-form.ts:28-38` 的 defaults 末尾追加：

```ts
  rpm_limit: 0,
  channel_route_enabled: false,
  channel_route_id: null,
```

- [ ] **Step 5: 扩展 `transformFormDataToPayload`**

在 `api-key-form.ts:57-75` 的返回对象末尾追加：

```ts
    rpm_limit: data.rpm_limit ?? 0,
    channel_route_enabled: !!data.channel_route_enabled,
    channel_route_id: data.channel_route_enabled
      ? (data.channel_route_id ?? 0)
      : 0,
```

- [ ] **Step 6: 扩展 `transformApiKeyToFormDefaults`**

在 `api-key-form.ts:80-99` 的返回对象末尾追加：

```ts
    rpm_limit: apiKey.rpm_limit ?? 0,
    channel_route_enabled: !!apiKey.channel_route_enabled,
    channel_route_id: apiKey.channel_route_id ?? null,
```

- [ ] **Step 7: 类型检查**

Run: `cd web/default && bun run typecheck 2>&1 | tail -20`
（若项目无 `typecheck` 脚本，则跑 `bunx tsc --noEmit`）
Expected: 无错误。

- [ ] **Step 8: 提交**

```bash
git add web/default/src/features/keys/types.ts web/default/src/features/keys/lib/api-key-form.ts
git commit -m "feat(default-ui): types and form schema for token RPM/channel-binding"
```

---

## Task 10: 前端 default 主题 — 渠道下拉 Combobox 组件

**Files:**
- Create: `web/default/src/features/keys/components/token-channel-combobox.tsx`

> **决策**：克隆 `api-key-group-combobox.tsx` 结构（Popover + Command + CommandInput + CommandList），去除 ratio badge，简化为 `{name} (ID: {id})` 渲染。搜索同时按 ID 与名称匹配。

- [ ] **Step 1: 创建组件文件**

```tsx
import { useMemo, useState } from 'react'
import { Check, ChevronsUpDown } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'

export type TokenChannelOption = {
  id: number
  name: string
}

type TokenChannelComboboxProps = {
  options: TokenChannelOption[]
  value?: number | null
  onValueChange: (value: number | null) => void
  placeholder?: string
  disabled?: boolean
}

export function TokenChannelCombobox({
  options,
  value,
  onValueChange,
  placeholder,
  disabled,
}: TokenChannelComboboxProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [searchValue, setSearchValue] = useState('')

  const sortedOptions = useMemo(
    () => [...options].sort((a, b) => a.id - b.id),
    [options]
  )

  const filteredOptions = useMemo(() => {
    const q = searchValue.trim().toLowerCase()
    if (!q) return sortedOptions
    return sortedOptions.filter(
      (opt) =>
        String(opt.id).includes(q) ||
        opt.name.toLowerCase().includes(q)
    )
  }, [sortedOptions, searchValue])

  const selected = sortedOptions.find((opt) => opt.id === value)

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <Button
            type='button'
            variant='outline'
            role='combobox'
            aria-expanded={open}
            disabled={disabled}
            className='border-input bg-muted/40 hover:bg-muted/55 hover:text-foreground active:bg-background data-popup-open:border-ring data-popup-open:bg-background data-popup-open:ring-ring/20 h-auto min-h-12 w-full justify-between gap-2 rounded-lg px-3 py-2 text-start shadow-none transition-[background-color,border-color,box-shadow] duration-150 data-popup-open:ring-[3px]'
          />
        }
      >
        <span className='block truncate font-medium'>
          {selected
            ? `${selected.name} (ID: ${selected.id})`
            : placeholder || t('Select target channel')}
        </span>
        <ChevronsUpDown className='h-4 w-4 shrink-0 opacity-50' />
      </PopoverTrigger>
      <PopoverContent
        className='w-[var(--anchor-width)] overflow-hidden rounded-xl p-0 shadow-lg'
        onWheel={(e) => e.stopPropagation()}
        onTouchMove={(e) => e.stopPropagation()}
        onPointerDown={(e) => e.stopPropagation()}
      >
        <Command shouldFilter={false}>
          <CommandInput
            placeholder={t('Search by ID or name...')}
            value={searchValue}
            onValueChange={setSearchValue}
          />
          <CommandList className='max-h-[360px]'>
            <CommandEmpty>{t('No channel found.')}</CommandEmpty>
            <CommandGroup>
              {filteredOptions.map((opt) => (
                <CommandItem
                  key={opt.id}
                  value={String(opt.id)}
                  onSelect={() => {
                    onValueChange(opt.id)
                    setOpen(false)
                    setSearchValue('')
                  }}
                  className='data-[selected=true]:bg-muted gap-3 rounded-lg px-3 py-3'
                >
                  <Check
                    className={cn(
                      'h-4 w-4',
                      value === opt.id ? 'opacity-100' : 'opacity-0'
                    )}
                  />
                  <span className='block truncate font-medium'>
                    {opt.name} <span className='text-muted-foreground text-xs'>(ID: {opt.id})</span>
                  </span>
                </CommandItem>
              ))}
            </CommandGroup>
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}
```

- [ ] **Step 2: 类型检查**

Run: `cd web/default && bunx tsc --noEmit 2>&1 | tail -10`
Expected: 无错误。

- [ ] **Step 3: 提交**

```bash
git add web/default/src/features/keys/components/token-channel-combobox.tsx
git commit -m "feat(default-ui): TokenChannelCombobox component"
```

---

## Task 11: 前端 default 主题 — 接入「管理员策略」分组

**Files:**
- Modify: `web/default/src/features/keys/components/api-keys-mutate-drawer.tsx`

> **决策**：
> - 用 `useAuthStore()` 取角色，`role >= 10`（`RoleAdminUser`）才渲染整个分组容器。
> - RPM：标准 `<Input type="number" min={0} />` + 提示 `0 means no limit`。
> - 渠道绑定：`<Switch>` + `<TokenChannelCombobox>`，禁用渠道（`status !== 1`）不在选项中。
> - 渠道列表来源：`getChannels({p: 0, page_size: 1000})`（已存在的 admin 接口）。

- [ ] **Step 1: 在 imports 区添加依赖**

定位 `api-keys-mutate-drawer.tsx` 文件顶部 imports 块，确认/补充：

```ts
import { useQuery } from '@tanstack/react-query'
import { useAuthStore } from '@/stores/auth-store'
import { getChannels } from '@/features/channels/api'
import { TokenChannelCombobox } from './token-channel-combobox'
```

> 说明：若 `getChannels` 路径不同（例如其它项目把 channel API 放在 `lib/api`），按 channel-mutate-drawer 第 343 行的实际 import 路径调整。

- [ ] **Step 2: 在组件内添加 role 与渠道列表查询**

在 form setup 之后（约 `form.watch(...)` 系列附近）插入：

```tsx
  const userRole = useAuthStore((s) => s.auth.user?.role ?? 0)
  const isAdminUser = userRole >= 10

  const { data: channelOptionsData } = useQuery({
    queryKey: ['token_channel_options'],
    queryFn: () => getChannels({ p: 0, page_size: 1000 }),
    enabled: isAdminUser && open,
  })

  const channelOptions = useMemo(() => {
    const items = channelOptionsData?.data?.items ?? []
    return items
      .filter((ch: { status: number }) => ch.status === 1)
      .map((ch: { id: number; name: string }) => ({ id: ch.id, name: ch.name }))
  }, [channelOptionsData])

  const channelRouteEnabled = form.watch('channel_route_enabled')
```

- [ ] **Step 3: 在表单合适位置插入「管理员策略」分组**

在表单 JSX 中找到 `allow_ips` 或 `cross_group_retry` 字段所在分组的末尾（即"高级设置"区域底部），插入：

```tsx
{isAdminUser && (
  <div className='space-y-4 rounded-lg border border-dashed p-4'>
    <div className='space-y-1'>
      <h4 className='text-sm font-semibold'>{t('Admin Policy')}</h4>
      <p className='text-muted-foreground text-xs'>
        {t('Visible to admins only. Applied at runtime regardless of caller role.')}
      </p>
    </div>

    <FormField
      control={form.control}
      name='rpm_limit'
      render={({ field }) => (
        <FormItem>
          <FormLabel>{t('RPM Limit')}</FormLabel>
          <FormControl>
            <Input
              type='number'
              min={0}
              value={field.value ?? 0}
              onChange={(e) => field.onChange(Number(e.target.value) || 0)}
            />
          </FormControl>
          <FormDescription>{t('0 means no limit')}</FormDescription>
          <FormMessage />
        </FormItem>
      )}
    />

    <FormField
      control={form.control}
      name='channel_route_enabled'
      render={({ field }) => (
        <FormItem className='flex items-center justify-between'>
          <div className='space-y-0.5'>
            <FormLabel>{t('Bind Fixed Channel')}</FormLabel>
            <FormDescription>
              {t('Force this token to always use the selected channel')}
            </FormDescription>
          </div>
          <FormControl>
            <Switch checked={!!field.value} onCheckedChange={field.onChange} />
          </FormControl>
        </FormItem>
      )}
    />

    {channelRouteEnabled && (
      <FormField
        control={form.control}
        name='channel_route_id'
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('Target Channel')}</FormLabel>
            <FormControl>
              <TokenChannelCombobox
                options={channelOptions}
                value={field.value ?? null}
                onValueChange={(v) => field.onChange(v ?? 0)}
                placeholder={t('Select target channel')}
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
    )}
  </div>
)}
```

> 注：`Switch` / `Input` / `FormField` / `FormItem` 等组件已在文件中 import 过；如缺，参考已有 `model_limits` 字段的 import 行。

- [ ] **Step 4: 类型检查**

Run: `cd web/default && bunx tsc --noEmit 2>&1 | tail -15`
Expected: 无错误。

- [ ] **Step 5: 启动 dev server 浏览器手测**

Run: `cd web/default && bun run dev` （后台启动）
打开浏览器 → 登录 admin → 创建/编辑令牌 → 验证：
- 普通用户：看不到「管理员策略」分组。
- admin：能看到分组、RPM 输入限非负、开关打开后下拉显示渠道列表（按 ID 升序）。
- 下拉支持按 ID 或名称模糊搜索。

- [ ] **Step 6: 提交**

```bash
git add web/default/src/features/keys/components/api-keys-mutate-drawer.tsx
git commit -m "feat(default-ui): admin policy form group with RPM and channel binding"
```

---

## Task 12: 前端 default 主题 — i18n 文案

**Files:**
- Modify: `web/default/src/i18n/locales/en.json`
- Modify: `web/default/src/i18n/locales/zh.json`
- Modify: `web/default/src/i18n/locales/fr.json`
- Modify: `web/default/src/i18n/locales/ru.json`
- Modify: `web/default/src/i18n/locales/ja.json`
- Modify: `web/default/src/i18n/locales/vi.json`

> **决策**：英文为基准；其它语言可先把英文作为兜底，后续再让翻译同事润色。本计划提供英文 + 中文版本；其它语言用英文兜底（i18next 找不到 key 时会回落 fallback）。

- [ ] **Step 1: en.json 加 key（按字母序插入）**

在 `web/default/src/i18n/locales/en.json` 中插入以下 key（建议放在与现有 token / channel 相关 key 同一区域）：

```json
"Admin Policy": "Admin Policy",
"Visible to admins only. Applied at runtime regardless of caller role.": "Visible to admins only. Applied at runtime regardless of caller role.",
"RPM Limit": "RPM Limit",
"0 means no limit": "0 means no limit",
"Bind Fixed Channel": "Bind Fixed Channel",
"Force this token to always use the selected channel": "Force this token to always use the selected channel",
"Target Channel": "Target Channel",
"Select target channel": "Select target channel",
"Search by ID or name...": "Search by ID or name...",
"No channel found.": "No channel found."
```

- [ ] **Step 2: zh.json 加翻译**

在 `web/default/src/i18n/locales/zh.json` 中相应位置插入：

```json
"Admin Policy": "管理员策略",
"Visible to admins only. Applied at runtime regardless of caller role.": "仅管理员可见，写入后对所有调用者生效。",
"RPM Limit": "RPM 限速",
"0 means no limit": "0 表示不限制",
"Bind Fixed Channel": "绑定固定渠道",
"Force this token to always use the selected channel": "强制该令牌的所有请求走选定渠道",
"Target Channel": "目标渠道",
"Select target channel": "选择目标渠道",
"Search by ID or name...": "按 ID 或名称搜索...",
"No channel found.": "未找到渠道。"
```

- [ ] **Step 3: 其它语言文件保持兜底**

`fr.json` / `ru.json` / `ja.json` / `vi.json` 不强制要求本期翻译；可由 `bun run i18n:sync`（项目自带工具）扫描后批量补 key 占位。

Run: `cd web/default && bun run i18n:sync 2>&1 | tail -10`
Expected: 工具自动把新 key 同步到其它语言文件。

- [ ] **Step 4: 提交**

```bash
git add web/default/src/i18n/locales/
git commit -m "i18n(default-ui): admin token policy form copy"
```

---

## Task 13: 前端 classic 主题 — 表单字段

**Files:**
- Modify: `web/classic/src/components/table/tokens/modals/EditTokenModal.jsx`

> **决策**：classic 主题用 Semi Design。
> - admin 判定：`import { isAdmin } from '../../../../helpers/utils'`（已存在）。
> - 渠道列表：`API.get('/api/channel/?p=0&page_size=1000')`（已被 `EditChannelModal.jsx:454` 使用，复用）。
> - RPM：`<Form.InputNumber min={0}>`，0 表示不限制。
> - 渠道绑定：`<Form.Switch>` + `<Form.Select filter showClear>`，`optionList: [{label: 'name (ID: id)', value: id}]`。

- [ ] **Step 1: 扩展 `getInitValues`**

定位 `EditTokenModal.jsx:74-88`，把 `getInitValues` 返回对象末尾追加：

```jsx
    rpm_limit: 0,
    channel_route_enabled: false,
    channel_route_id: 0,
```

- [ ] **Step 2: 添加渠道列表 state + 加载逻辑**

在文件顶部 imports 区添加：

```jsx
import { isAdmin } from '../../../../helpers/utils';
import { API } from '../../../../helpers';
```

在组件内（其它 useState 附近）添加：

```jsx
const [channelOptions, setChannelOptions] = useState([]);
const [channelOptionsLoading, setChannelOptionsLoading] = useState(false);

const loadChannelOptions = async () => {
  if (!isAdmin()) return;
  setChannelOptionsLoading(true);
  try {
    const res = await API.get('/api/channel/?p=0&page_size=1000');
    const items = res.data?.data?.items || [];
    const opts = items
      .filter((ch) => ch.status === 1)
      .sort((a, b) => a.id - b.id)
      .map((ch) => ({ label: `${ch.name} (ID: ${ch.id})`, value: ch.id }));
    setChannelOptions(opts);
  } finally {
    setChannelOptionsLoading(false);
  }
};
```

挂在已有的 `useEffect`（drawer 打开时触发）里调用 `loadChannelOptions()`。

- [ ] **Step 3: 在 JSX 末尾插入「管理员策略」分组**

定位 `EditTokenModal.jsx:704-706`（`</Row></Card>` 之前），在 `IP白名单` `Form.TextArea` 之后追加：

```jsx
{isAdmin() && (
  <Col span={24}>
    <div style={{
      borderTop: '1px dashed #e5e7eb',
      marginTop: 12,
      paddingTop: 12,
    }}>
      <div style={{ fontWeight: 600, marginBottom: 4 }}>{t('管理员策略')}</div>
      <div style={{ color: '#6b7280', fontSize: 12, marginBottom: 12 }}>
        {t('仅管理员可见，写入后对所有调用者生效')}
      </div>

      <Form.InputNumber
        field='rpm_limit'
        label={t('RPM 限速')}
        min={0}
        step={1}
        extraText={t('0 表示不限制')}
        style={{ width: '100%' }}
      />

      <Form.Switch
        field='channel_route_enabled'
        label={t('绑定固定渠道')}
        extraText={t('开启后该令牌的所有请求强制走选定渠道')}
      />

      {inputs.channel_route_enabled && (
        <Form.Select
          field='channel_route_id'
          label={t('目标渠道')}
          placeholder={t('请选择渠道')}
          optionList={channelOptions}
          loading={channelOptionsLoading}
          filter
          showClear
          autoClearSearchValue={false}
          searchPosition='dropdown'
          style={{ width: '100%' }}
        />
      )}
    </div>
  </Col>
)}
```

> 说明：`inputs.channel_route_enabled` 是已有的 inputs state（form 受控值）；如果项目用 `formApiRef.current?.getValue` 模式，相应替换为该形式。

- [ ] **Step 4: 在 submit 前确保 payload 包含三字段**

定位 `EditTokenModal.jsx:265-280` 附近的提交序列化逻辑（`localInputs.model_limits = ...joined` 处），保持原有逻辑不变；三字段已经从 form state 自然带入，无需额外处理。

但要 sanity-check 提交的 payload：在保存按钮回调里 `console.log('payload', localInputs)` 一次（验证后删除）。

- [ ] **Step 5: 浏览器手测**

Run: `cd web/classic && bun run dev` （或 npm/vite，查 `web/classic/package.json` 的 scripts）
打开 → 切到 classic 主题 → admin 登录 → 创建/编辑令牌：
- 普通用户看不到「管理员策略」。
- admin 能看到、能修改、保存后回显正确。

- [ ] **Step 6: 提交**

```bash
git add web/classic/src/components/table/tokens/modals/EditTokenModal.jsx
git commit -m "feat(classic-ui): admin policy form for token RPM and channel binding"
```

---

## Task 14: 端到端联调与回归

**Files:** 无新文件，纯手测。

> **目标**：覆盖所有 spec § 6 的测试用例。

- [ ] **Step 1: 启动后端 + Redis（推荐）**

Run:
```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/.claude/worktrees/sad-goodall-590356
docker run -d --rm -p 6379:6379 --name new-api-redis-test redis:7
REDIS_CONN_STRING=redis://localhost:6379 SQL_DSN= go run main.go &
```
Expected: 后端启动，监听默认端口（通常 3000）。

- [ ] **Step 2: 创建测试令牌（admin 视图）**

通过 default 主题前端，admin 创建一个令牌：
- RPM Limit = 3
- Bind Fixed Channel = ON
- Target Channel = 选一个已启用渠道

记录 token key 与目标渠道 ID。

- [ ] **Step 3: 验证 RPM 限速**

Run:
```bash
TOKEN="sk-..."  # 上一步生成的 key
for i in 1 2 3 4 5; do
  curl -s -o /dev/null -w "%{http_code}\n" \
    -H "Authorization: Bearer $TOKEN" \
    -H "Content-Type: application/json" \
    -d '{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}]}' \
    http://localhost:3000/v1/chat/completions
  sleep 0.1
done
```
Expected: 前 3 次返回 200/4xx（业务），第 4、5 次返回 `429`，body 包含 `Token RPM limit exceeded: max 3/min`。

- [ ] **Step 4: 验证渠道绑定生效**

通过 admin 后台 channel 列表把"目标渠道"禁用 → 用上面的 token 再请求一次：
Expected: HTTP 403，body 含 `MsgDistributorChannelDisabled` 对应文案（"渠道已被禁用"或英文等）。

恢复渠道 → 删除该渠道 → 再请求一次：
Expected: HTTP 400，body 含 `Invalid channel ID` 文案。

- [ ] **Step 5: 验证 header 优先级**

恢复一个有效绑定 → 用 admin 自己的访问 token 加 header `Authorization: Bearer <admin_token>-<other_channel_id>` 请求 → Expected: 命中 `<other_channel_id>` 而非令牌绑定渠道（注意 admin 多渠道的 `parts[1]` header 形式见 [middleware/auth.go:475](middleware/auth.go:475)）。

- [ ] **Step 6: 验证非管理员写入被静默清零**

用普通用户 token 调用 `PUT /api/token`，body 含 `rpm_limit: 999, channel_route_enabled: true, channel_route_id: 1`：
Expected: 200 success，但 `GET` 回令牌发现这三个字段都是零值。

- [ ] **Step 7: 关闭测试环境**

```bash
docker stop new-api-redis-test
# 杀掉后台 go run（pkill main 或 fg + Ctrl+C）
```

- [ ] **Step 8: 联调通过后无需提交（手测无文件变更）**

如有 verbose log 痕迹（如忘删的 console.log）→ 单独再提交清理。

---

## 自审清单（写完后留存，便于执行者把关）

| 项 | 是否覆盖 |
|---|---|
| Token 表三列 + AutoMigrate | Task 1 |
| Update Select 白名单更新 | Task 1 Step 2 |
| i18n 后端三语言 + key 常量 | Task 2 |
| Controller 权限门 + 一致性校验 | Task 3 |
| TokenRateLimit 中间件 + Redis/内存双模 | Task 4 |
| TokenAuth 注入 specific_channel_id（header 优先） | Task 5 |
| TokenAuth 注入 token_rpm_limit | Task 5 |
| ContextKeyTokenRPMLimit 常量 | Task 5 Step 2 |
| 中间件接入所有 relay 入口 | Task 6 |
| RPM 中间件单测（直通/超限/隔离/并发） | Task 7 |
| 权限门单测（admin/非 admin/异常组合） | Task 8 |
| default 主题 types + form schema | Task 9 |
| TokenChannelCombobox 组件 | Task 10 |
| default 主题表单分组 + 条件渲染 | Task 11 |
| default 主题 i18n 文案 | Task 12 |
| classic 主题表单分组 + admin 守门 | Task 13 |
| 端到端手测覆盖 spec § 6 全部用例 | Task 14 |

## 风险与回滚

- **回滚数据库**：新列允许 null/默认值，删除列在 SQLite 上需重建表；推荐"保留列、停止读写"作为低风险回滚（代码层判断）。
- **回滚代码**：每个 Task 独立 commit，按需 `git revert <sha>` 即可回滚单个改动。
- **行为兜底**：若 i18n key 缺失，go-i18n 会返回 key 字符串本身（如 `token.rpm_limit_exceeded`），仍可读 — 不阻塞功能。





















