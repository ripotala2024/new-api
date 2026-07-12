# 修复计划：用户升级/降级后权限缓存不刷新（需重登才生效）

## 问题回顾

管理员对某用户 promote/demote（或 disable）后，该用户"看/不看全部令牌"的权限不生效，必须退出重登。根因两条独立链路：

- **后端**：`authHelper` 每次请求的 role/status/group 全部从 gin session 读取，session 只在登录时 `setupLogin` 写入，`ManageUser` 改 role 后无法触碰目标用户的 session。
- **前端**：`_authenticated` layout 的 `beforeLoad` 虽会 `getSelf()` 回写 authStore，但被 `sessionVerified` 内存标记锁死为"整个会话只验证一次"，导致刷新前 role 永不更新。

采用方案 **B1（后端鉴权时按缓存校准 role/status/group）+ F1（前端放开会话内的 self 复验）**。

## 方案 B1：后端鉴权按缓存校准

### 目标
`authHelper` 用 session 确认"是谁 + 已登录"，但 role/status/group 以 `model.GetUserCache(id)` 为准，覆盖 session 旧值后再做 `minRole`/status 判断与 `c.Set`。配合 `ManageUser` 已有的 `InvalidateUserCache`，改 role 后目标用户下次请求即生效。顺带修复"禁用后仍可请求"（同源问题）。

### 改动点：`middleware/auth.go` 的 `authHelper`

位置：session 分支取到 `id` 之后、`status`/`role` 判断（现 L124-L139）之前，插入校准逻辑。

```go
// 用缓存中的最新用户信息校准 role/status/group，避免 session 中的旧值
// 导致角色变更 / 禁用在重登前不生效。仅对 session 登录路径校准；
// access-token 路径已在上文直接从 DB 取到最新 user，无需重复校准。
if !useAccessToken {
    if uc, cacheErr := model.GetUserCache(id.(int)); cacheErr == nil && uc != nil {
        role = uc.Status // 占位，见下方字段映射
        role = uc.??? 
    }
}
```

实际字段映射（`UserBase` 已含 `Role`? —— 注意：`UserBase` 目前**没有 Role 字段**，见下方“依赖调整”）：
- `role`  ← 需要 `UserBase.Role`（**新增字段**）
- `status` ← `uc.Status`
- `group` ← `uc.Group`（`c.Set("group"/"user_group")` 改用校准值，不再用 `session.Get("group")`）

降级原则（关键，防误伤）：
- `GetUserCache` 返回 error 或 nil → **保持 session 旧值**，绝不因缓存读失败把已登录用户判成 0 role / 未登录而 403。
- 仅当缓存成功读到且字段有效（role 通过 `common.IsValidateRole`、status 非 0）时才覆盖。

### 依赖调整：`UserBase` 增加 Role 字段

`model/user_cache.go` 的 `UserBase` 结构当前无 `Role`。鉴权要按缓存判 role，必须让缓存带上 role：

1. `UserBase` 增 `Role int json:"role"`。
2. `GetUserCache` 的 DB 回源分支（L131-140）填充 `Role: user.Role`。
3. `populateUserCache` 依赖 `user.ToBaseUser()` —— 需确认 `ToBaseUser()` 是否包含 Role，不含则补（`model/user.go`）。
4. `updateUserCache` / 新增 `updateUserRoleCache`：`ManageUser` promote/demote 后除 `InvalidateUserCache` 外，缓存重建时自然带上新 role（因走 DB 回源）。`InvalidateUserCache` 已删除整个 hash，下次 `GetUserCache` 从 DB 重建，Role 会是最新值——**无需额外写 role 缓存**，确认这一点后可不加 `updateUserRoleCache`。

> 决策：优先靠 `InvalidateUserCache` + DB 回源重建，最小改动。仅当发现有"只更新 role 不失效整 hash"的路径时才补字段级更新。

### 开销与影响面
- `authHelper` 是所有 `UserAuth/AdminAuth/RootAuth` 的必经路径。B1 每请求多一次 `GetUserCache`：
  - Redis 启用：命中 hash 直接返回，开销极低。
  - Redis 未启用：`GetUserCache` 落 DB（`GetUserById`）。这些接口是管理台/用户 API（非 relay 高频转发路径，relay 走 TokenAuth 不走 authHelper），可接受。
- 确认 relay 转发链路不经过 `authHelper`（走 `TokenAuth`），故不影响转发 QPS。

### 附带收益
- `GetSelf`（controller/user.go:436）用 `c.GetInt("role")` 算 permissions、却返回 `user.Role` 的不一致，B1 后 `c.Set("role")` 已是最新值，自动对齐。
- "禁用后仍可请求"随 status 校准一并修复。

## 方案 F1：前端放开会话内 self 复验

### 目标
role 变更后无需重登、无需手动刷新整页，导航即可让"所有令牌"Tab 正确显隐。

### 改动点：`web/default/src/routes/_authenticated/route.tsx`

当前 `sessionVerified` 内存布尔标记使 `getSelf()` 回写整会话仅一次。改为**带时间窗的复验**（TTL 内跳过，过期则重验并回写），兼顾体验与请求量：

```ts
// 上次成功复验的时间戳；0 表示尚未验证
let lastVerifiedAt = 0
const VERIFY_TTL_MS = 30_000 // 30s 内不重复复验，过期则下次导航重新拉取

// beforeLoad 内：
const now = Date.now()
if (now - lastVerifiedAt > VERIFY_TTL_MS) {
  const res = await getSelf().catch(...401 判定...)
  if (res?.success && res.data) {
    auth.setUser(res.data)     // 回写最新 role -> Tab 显隐即时更新
    lastVerifiedAt = now
  } else if (res) {
    auth.reset(); throw redirect(...sign-in...)
  }
  // res === null（网络错误/5xx）：放行，不更新 lastVerifiedAt，下次导航再试
}
```

- 保留原有 401→登出、网络错误→放行的降级语义，仅把"一次性"改成"TTL 复验"。
- 安全不依赖 F1：即便前端显示了旧 Tab，B1 已让后端 `/api/token/all` 的 AdminAuth 正确 403（设计文档三层防护第一/二道仍在）。F1 纯体验优化。
- TTL 取值：30s 兼顾"角色变更后短时间内自动生效"与"避免每次导航都打 self"。可按需调。

## 验证计划

### 后端（B1）
1. 新增/补充 `middleware` 或 `model` 层单测：
   - `GetUserCache` 在 promote 后（先 `InvalidateUserCache` 再读）返回新 role。
   - 断言 `UserBase.Role` 字段随 DB 回源正确填充。
2. 手动/集成验证（PG，本机 docker）：
   - 普通用户登录 → 管理员 promote → 该用户**不重登**直接请求 `/api/token/all` → 应从 403 变为可访问。
   - demote 反向验证。
   - disable 后该用户请求应立即被拦截（顺带回归）。
   - Redis 关闭场景重跑一遍（走 DB 回源分支）。
3. 回归：access-token 认证路径（`New-Api-User` header + Authorization）不受影响。

### 前端（F1）
1. 管理员改目标用户 role 后，目标用户端在 30s 内下一次路由导航，"所有令牌"Tab 显隐正确切换。
2. 网络异常时不误登出（模拟 self 返回 5xx/超时）。
3. 401 仍正确跳登录页。

### 编译/构建
- 后端：`go build ./...` + 相关包 `go test`。
- 前端：`cd web/default && bun run build`（或 typecheck）。

## 风险与缓解

| 风险 | 缓解 |
|------|------|
| 鉴权核心改动引入回归/把用户误踢 | 缓存读失败严格 fallback 回 session 旧值，绝不 403；access-token 分支不进校准 |
| `UserBase` 加字段影响既有缓存反序列化 | Redis hash 缺 `Role` 字段时 `RedisHGetObj` 得零值→触发 `IsValidateRole` 校验失败→fallback session；旧缓存自然随 TTL/失效重建 |
| 每请求多一次缓存读 | Redis 命中开销可忽略；relay 高频路径走 TokenAuth 不受影响 |
| F1 TTL 内仍有最长 30s 延迟 | 安全由后端 B1 兜底；30s 仅影响 UI 显隐体验 |

## 落地顺序
1. B1：`UserBase` 加 `Role` + `GetUserCache`/`ToBaseUser` 填充 → `authHelper` 校准逻辑 → 单测。
2. F1：`_authenticated/route.tsx` TTL 复验。
3. 全量验证（含 Redis 开/关、PG）。
4. 更新 CHANGELOG。
