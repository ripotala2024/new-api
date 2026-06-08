# 管理员"所有令牌"Tab 功能设计

## 概述

在现有 `/keys` 令牌管理页面增加第二个 Tab，让管理员查看和管理所有用户的令牌。非管理员保持现有单 Tab 视图不变。

## 需求背景

**当前痛点**：管理员需要跨用户排查令牌问题时，只能在用户管理页逐个进入用户的令牌列表，无法全局搜索和批量管理。

**目标用户**：role >= 10 的管理员（RoleAdminUser / RoleRootUser）。

**核心场景**：
1. 按用户名搜索某用户的所有令牌
2. 按状态/分组批量筛选失效令牌
3. 跨用户编辑/删除令牌（如紧急禁用某个泄漏的 key）

## 方案选型

**采用方案 A**：最小改动 —— 复用现有组件 + 参数模式切换

| 备选方案 | 优点 | 缺点 | 评分 |
|---------|------|------|------|
| **A. 复用 + query 参数** | 改动量小（~15 文件），复用表格/分页/搜索，测试面窄 | Table 内 if 分支增多 | ✅ 推荐 |
| B. 独立 admin 路由 | 代码隔离干净 | 重复代码 ~2000 行，测试翻倍 | ❌ |
| C. 泛化 Table 组件 | 最优雅 | 重构工作量大，性价比低 | ❌ |

## 详细设计

### 1. 架构 & 权限控制

#### 1.1 流程图

```
用户访问 /keys
    ↓
前端读 userStore.role
    ↓
    ├─ role < 10（非管理员）→ 单 Tab"我的令牌" → GET /api/token
    └─ role >= 10（管理员）→ 双 Tab"我的令牌 | 所有令牌"
              ↓ 点"所有令牌"
              URL: /keys?view=all → GET /api/token/all（AdminAuth 守卫）
```

#### 1.2 三层权限防护

| 层级 | 实现 | 拦截点 |
|------|------|--------|
| **路由层（第一道）** | `middleware.AdminAuth()` | 非管理员请求 `/api/token/all*` 直接 403 |
| **Controller 层（第二道）** | `if c.GetInt("role") < common.RoleAdminUser { return MsgUnauthorized }` | 显式确认角色，防路由配置失误 |
| **前端 UI 层（第三道）** | `{isAdmin && <TabsTrigger>所有令牌</TabsTrigger>}`<br>`if (view === 'all' && !isAdmin) throw Error` | Tab 不可见 + 请求守卫 |

#### 1.3 关键安全点

1. **独立 admin 接口**：`UpdateTokenAdmin` / `DeleteTokenAdmin` 不复用原 `UpdateToken` / `DeleteToken`，内部逻辑：
   - 管理员操作时**不校验 `userId` 匹配**（原接口强制 `WHERE user_id = ? AND id = ?`）
   - 仍然强制校验 `role >= 10`
2. **model 层新增 `GetTokenByIdForAdmin(id int)` 变体**，不带 userId 过滤
3. **审计日志**（如已有）：记录操作者 ID 和目标 token 的 user_id

### 2. 后端契约

#### 2.1 数据模型扩展

`model.Token` 新增一个非持久化字段（与现有 `DeptName` 同模式）：

```go
// model/token.go
type Token struct {
    // ... 现有字段
    DeptName string `json:"dept_name" gorm:"-"`  // 已有
    Username string `json:"username" gorm:"-"`   // 新增：仅管理员"所有令牌"视图填充
}
```

#### 2.2 model 层新增函数（`model/token.go`）

```go
// 全量分页（不带 userId 过滤），按 id desc
func GetAllTokensForAdmin(startIdx, num int) ([]*Token, error)
func CountAllTokens() (int64, error)

// 多维搜索
func SearchAllTokensForAdmin(params AdminTokenSearchParams, offset, limit int) ([]*Token, int64, error)

type AdminTokenSearchParams struct {
    Keyword  string  // 令牌名 LIKE（复用 sanitizeLikePattern）
    Token    string  // 密钥精确/前缀
    Username string  // 用户名 LIKE（join users 表，先查 users 得 []userId，再 WHERE user_id IN (...)）
    Status   *int    // nil=不过滤，非 nil 按状态筛选
    Group    string  // 分组精确匹配
}

// 跨用户读取/更新/删除（不带 userId 约束，仅供 admin controller 调用）
func GetTokenByIdForAdmin(id int) (*Token, error)

// 批量查 id→username 映射（避免 N+1）
func GetUsernamesByIds(userIds []int) map[int]string
```

**实现要点**：
- `SearchAllTokensForAdmin` 按 username 搜索时：`SELECT id FROM users WHERE username LIKE ? ESCAPE '!'` → `WHERE tokens.user_id IN (...)`
- `GetUsernamesByIds`：一条 SQL `SELECT id, username FROM users WHERE id IN (...)`，构造 map 返回
- 沿用 `sanitizeLikePattern` 防 SQL 注入
- `group` 列是保留字，使用 `commonGroupCol` 变量（Rule 2）

#### 2.3 username 字段填充策略

仿照 `buildMaskedTokenResponses` 批量填充 `DeptName` 的写法，新增：

```go
func fillTokenUsernames(tokens []*Token) {
    userIds := make(map[int]bool)
    for _, t := range tokens {
        if t.UserId > 0 {
            userIds[t.UserId] = true
        }
    }
    idToName := model.GetUsernamesByIds(keysOfMap(userIds))
    for _, t := range tokens {
        t.Username = idToName[t.UserId]
    }
}
```

在 `buildMaskedTokenResponsesForAdmin(tokens []*Token)` 中调用（复用现有 `buildMaskedTokenResponses` + 追加填充 username）。

#### 2.4 controller 新增函数（`controller/token.go`）

| 函数 | 路由 | 说明 |
|------|------|------|
| `GetAllTokensAdmin` | `GET /api/token/all` | 全量分页，填充 username + dept_name + 掩码 key，显式校验 `role >= 10` |
| `SearchAllTokensAdmin` | `GET /api/token/all/search` | 多维搜索（keyword/token/username/status/group），显式校验角色 |
| `UpdateTokenAdmin` | `PUT /api/token/all` | 跨用户更新（body 带 token.Id，不校验 userId 匹配），复用 `validateTokenQuotaAgainstDept` |
| `DeleteTokenAdmin` | `DELETE /api/token/all/:id` | 跨用户删除 |

**每个 controller 入口伪代码**：
```go
func GetAllTokensAdmin(c *gin.Context) {
    if c.GetInt("role") < common.RoleAdminUser {
        common.ApiErrorI18n(c, i18n.MsgUnauthorized)
        return
    }
    // ... 查询逻辑
}
```

#### 2.5 路由挂载（`router/api-router.go`）

```go
adminTokenRoute := apiRouter.Group("/token")
adminTokenRoute.Use(middleware.AdminAuth())  // 强制管理员身份
{
    adminTokenRoute.GET("/all", controller.GetAllTokensAdmin)
    adminTokenRoute.GET("/all/search", middleware.SearchRateLimit(), controller.SearchAllTokensAdmin)
    adminTokenRoute.PUT("/all", controller.UpdateTokenAdmin)
    adminTokenRoute.DELETE("/all/:id", controller.DeleteTokenAdmin)
}
```

#### 2.6 响应格式

完全复用现有 `common.ApiSuccess(c, pageInfo)` 分页结构：
```json
{
  "success": true,
  "data": {
    "page": 1,
    "total": 123,
    "items": [
      {
        "id": 456,
        "user_id": 789,
        "username": "alice",   // ← 新增字段，view=my 时为空
        "name": "测试令牌",
        "key": "sk-****d4s0",
        "dept_name": "研发部",
        // ... 其他现有字段
      }
    ]
  }
}
```

### 3. 前端 Tab + 列 + 搜索

#### 3.1 路由层（`routes/_authenticated/keys/index.tsx`）

`apiKeySearchSchema` 新增字段：

```ts
const apiKeySearchSchema = z.object({
  page: z.number().optional().catch(1),
  pageSize: z.number().optional().catch(10),
  status: z.array(z.enum(API_KEY_STATUS_OPTIONS.map(s => s.value as `${number}`))).optional().catch([]),
  filter: z.string().optional().catch(''),
  // ↓ 新增
  view: z.enum(['my', 'all']).optional().catch('my'),
  username: z.string().optional().catch(''),  // 仅 all 视图用
  group: z.string().optional().catch(''),     // 仅 all 视图用
})
```

#### 3.2 Tab 结构（`features/keys/components/api-keys-table.tsx`）

```tsx
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useUserStore } from '@/stores/auth-store'

const userRole = useUserStore(state => state.user?.role ?? 0)
const isAdmin = userRole >= 10
const search = Route.useSearch()
const navigate = Route.useNavigate()

// 非管理员强制 view=my
const view = isAdmin ? (search.view ?? 'my') : 'my'

return (
  <>
    {isAdmin && (
      <Tabs value={view} onValueChange={(v) => navigate({ search: { ...search, view: v, page: 1 } })}>
        <TabsList>
          <TabsTrigger value="my">{t('My Tokens')}</TabsTrigger>
          <TabsTrigger value="all">{t('All Tokens')}</TabsTrigger>
        </TabsList>
      </Tabs>
    )}
    {/* 搜索栏：view=all 时多渲染 username/status/group 过滤器 */}
    {/* 表格：传 view 和 isAdmin，根据 view 决定列和接口 */}
  </>
)
```

**切 Tab 时重置 `page: 1`**，避免在第 3 页切换后超出新列表范围。

#### 3.3 列定义（`features/keys/components/api-keys-columns.tsx`）

改为函数形式 `getApiKeyColumns(view: 'my' | 'all', isAdmin: boolean, t: TFunction)`：

```tsx
export function getApiKeyColumns(view: 'my' | 'all', isAdmin: boolean, t: TFunction) {
  const columns = [
    // 现有列：复选框、令牌名、密钥、分组、额度、状态、操作
  ]
  
  // view=all 时在"令牌名"列后插入"所属用户"列
  if (view === 'all') {
    columns.splice(2, 0, {
      accessorKey: 'username',
      header: t('Owner'),
      cell: ({ row }) => <span className="text-muted-foreground">{row.original.username || '-'}</span>,
    })
  }
  
  return columns
}
```

#### 3.4 数据请求（`features/keys/components/api-keys-provider.tsx`）

```ts
const endpoint = view === 'all'
  ? (hasSearch ? '/api/token/all/search' : '/api/token/all')
  : (hasSearch ? '/api/token/search' : '/api/token')

const { data, isLoading } = useQuery({
  queryKey: ['tokens', view, page, pageSize, filter, username, status, group],
  queryFn: async () => {
    // 前端守卫：即使 URL 被手动篡改也拦截
    if (view === 'all' && userRole < 10) {
      throw new Error(t('Permission denied'))
    }
    const params = view === 'all'
      ? { page, pageSize, keyword: filter, username, status, group }
      : { page, pageSize, keyword: filter }
    return api.get(endpoint, { params })
  },
  enabled: !(view === 'all' && !isAdmin),  // 非管理员不发 all 请求
})
```

#### 3.5 行操作（`features/keys/components/data-table-row-actions.tsx`）

编辑/删除按钮点击时，根据 `view` 切换接口：

```tsx
const handleDelete = async (tokenId: number) => {
  const endpoint = view === 'all' ? `/api/token/all/${tokenId}` : `/api/token/${tokenId}`
  await api.delete(endpoint)
  refetch()
}

const handleUpdate = async (token: ApiKey) => {
  const endpoint = view === 'all' ? '/api/token/all' : '/api/token'
  await api.put(endpoint, token)
  refetch()
}
```

通过 Context 或 props 传入 `view`。

#### 3.6 搜索栏（`view=all` 时新增控件）

| 控件 | 维度 | 形态 | 显示时机 |
|------|------|------|---------|
| 文本框（现有） | 令牌名 / 密钥 | 复用现有 `filter` 参数 | 始终显示 |
| 文本框（新增） | 用户名 | `<Input placeholder={t('Filter by username')} />` | `view=all` |
| 下拉（新增） | 状态 | `<Select options={statusOptions} />` | `view=all` |
| 下拉（新增） | 分组 | `<Combobox>` 复用 `api-key-group-combobox.tsx` | `view=all` |

`view=my` 时仅显示令牌名/密钥搜索，新增控件条件渲染隐藏。

#### 3.7 i18n 新增（`web/default/src/i18n/locales/*.json`）

```json
{
  "My Tokens": "我的令牌",
  "All Tokens": "所有令牌",
  "Owner": "所属用户",
  "Filter by username": "按用户名筛选",
  "Filter by status": "按状态筛选",
  "Filter by group": "按分组筛选"
}
```

### 4. 错误处理 & 测试

#### 4.1 错误处理

| 场景 | 处理 |
|------|------|
| 非管理员访问 `/api/token/all*` | 后端 AdminAuth 返回 403 + `MsgUnauthorized`；前端守卫提前拦截 |
| 非管理员手动改 URL `?view=all` | 前端 `view` 强制回退 `my`，Tab 不渲染，请求守卫抛错 |
| admin 更新/删除不存在的 token | `GetTokenByIdForAdmin` 返回 not found，controller 返回 ApiError |
| username 搜索无匹配用户 | `userId IN ()` 空集 → 返回空列表 total=0，不报错 |
| 搜索关键词非法（`%%`、超长等） | 复用 `sanitizeLikePattern` 的错误返回 |
| admin 改他人令牌额度超部门上限 | 复用 `validateTokenQuotaAgainstDept` 校验，拒绝更新 |

#### 4.2 测试策略

##### 后端单测（`controller/token_admin_*_test.go`）

仿照现有 `token_admin_policy_test.go` 写法：

1. **权限校验**（核心）：
   - 普通用户（role=1）调 `GetAllTokensAdmin` → 期望 401/403
   - 管理员（role=10）调 → 期望 200 + 列表
   - 普通用户调 `UpdateTokenAdmin` 改他人令牌 → 拒绝
2. **跨用户操作**：
   - 管理员更新属于另一 userId 的令牌 → 成功
   - 管理员删除他人令牌 → 成功
3. **username 填充**：
   - 返回的 token 列表每条都带正确 username
   - 断言查询次数或至少断言值正确（避免 N+1）
4. **多维搜索**：
   - 按 username 过滤 → 断言结果集只含该用户
   - 按 status / group 过滤 → 断言符合条件
   - 组合过滤（username + status）→ 交集正确
5. **边界**：
   - username 无匹配 → 返回空列表
   - 非法 keyword（连续 `%%`）→ 返回错误

##### model 层单测（`model/token_test.go` 追加）

- `GetAllTokensForAdmin` 分页正确（不含 userId 过滤）
- `CountAllTokens` 返回全量总数
- `SearchAllTokensForAdmin` 各维度单独和组合测试
- `GetUsernamesByIds` 批量映射正确、空切片返回空 map

##### 三库兼容性测试

- 在 SQLite / MySQL / PostgreSQL 分别跑单测
- 特别注意：
  - `username LIKE ... ESCAPE '!'` 在三库都生效
  - `user_id IN (...)` 空集行为一致
  - `group` 列使用 `commonGroupCol` 变量（Rule 2）
  - `commonTrueVal` / `commonFalseVal` 用于布尔条件（Rule 2）

##### 前端验证（手动）

项目若无组件测试框架则手动验证清单：

1. **角色隔离**：
   - 管理员登录 → 看到双 Tab
   - 非管理员登录 → 只看到单 Tab
   - 非管理员手动改 URL `?view=all` → Tab 不出现，请求被拦截
2. **Tab 切换**：
   - 点"所有令牌" → URL 变 `?view=all`，列表刷新，显示 username 列
   - 点"我的令牌" → URL 变 `?view=my`，username 列消失
3. **搜索**：
   - 在"所有令牌"输入 username → 过滤正确
   - 选择 status / group → 结果集符合条件
   - 组合搜索 → 交集正确
4. **跨用户操作**：
   - 管理员编辑他人令牌 → 成功保存
   - 管理员删除他人令牌 → 成功删除
5. **分页**：
   - 切 Tab 时重置到第 1 页
   - 翻页后切 Tab 再切回 → 页码保留或重置（按需确认）

#### 4.3 验证清单（实现后执行）

```bash
# 编译检查
go build ./...
go test ./controller/... ./model/... -v

# 前端构建
cd web/default
bun install
bun run build  # 类型检查 + 构建

# 浏览器实测（按 CLAUDE.md 用 Docker PG）
docker-compose -f docker-compose.dev.yml up -d
# 以管理员和非管理员身份分别登录测试
```

## 实施计划

### Phase 1: 后端基础（~4h）

1. **model 层**（`model/token.go`）：
   - 新增 `Username` 字段（非持久化）
   - 实现 `GetAllTokensForAdmin` / `CountAllTokens`
   - 实现 `GetUsernamesByIds` 批量查询
   - 实现 `SearchAllTokensForAdmin` 多维搜索
   - 实现 `GetTokenByIdForAdmin`
2. **controller 层**（`controller/token.go`）：
   - 实现 `buildMaskedTokenResponsesForAdmin` 填充 username
   - 实现 `GetAllTokensAdmin`
   - 实现 `SearchAllTokensAdmin`
   - 实现 `UpdateTokenAdmin`（复用 `validateTokenQuotaAgainstDept`）
   - 实现 `DeleteTokenAdmin`
3. **路由挂载**（`router/api-router.go`）：
   - 新增 `adminTokenRoute` group + `AdminAuth()` 中间件
   - 挂载 4 个新接口

### Phase 2: 后端测试（~2h）

4. **单测**（`controller/token_admin_*_test.go` / `model/token_test.go`）：
   - 权限校验（普通用户拒绝、管理员通过）
   - 跨用户操作（更新/删除他人令牌）
   - username 填充正确性
   - 多维搜索各维度
   - 三库兼容性（SQLite/MySQL/PG）

### Phase 3: 前端基础（~3h）

5. **路由层**（`routes/_authenticated/keys/index.tsx`）：
   - `apiKeySearchSchema` 新增 `view` / `username` / `group` 字段
6. **Tab 结构**（`features/keys/components/api-keys-table.tsx`）：
   - 引入 `Tabs` 组件
   - 读取 `userStore.role` 判断管理员
   - 条件渲染双 Tab（管理员）或单 Tab（非管理员）
   - 切 Tab 时重置 `page: 1`
7. **列定义**（`features/keys/components/api-keys-columns.tsx`）：
   - 改为 `getApiKeyColumns(view, isAdmin, t)` 函数
   - `view=all` 时插入 `username` 列
8. **数据请求**（`features/keys/components/api-keys-provider.tsx`）：
   - 根据 `view` 切换 endpoint（`/api/token` vs `/api/token/all`）
   - 请求守卫：`view=all && !isAdmin` 抛错
   - `queryKey` 包含 `view` / `username` / `group`

### Phase 4: 前端搜索和操作（~2h）

9. **搜索栏**（新增或扩展现有搜索组件）：
   - `view=all` 时显示 username / status / group 过滤器
   - `view=my` 时隐藏新增控件
10. **行操作**（`features/keys/components/data-table-row-actions.tsx`）：
    - 编辑/删除按钮根据 `view` 切换接口（`/api/token` vs `/api/token/all`）

### Phase 5: i18n & 验证（~1h）

11. **i18n**（`web/default/src/i18n/locales/*.json`）：
    - 新增 `My Tokens` / `All Tokens` / `Owner` / `Filter by username` 等键
    - 中英文都补全
12. **手动验证**（按 4.3 验证清单执行）：
    - 管理员/非管理员角色切换
    - Tab 切换 + 列显示
    - 五维搜索
    - 跨用户增删改查
    - URL 篡改拦截

**总计工时**：~12h（含测试和验证）

## 风险与缓解

| 风险 | 影响 | 缓解措施 |
|------|------|---------|
| N+1 查询拖慢 admin 列表 | 性能 | 批量 `GetUsernamesByIds`，一次查完所有 username |
| 三库 SQL 兼容性问题 | 上线 | 单测覆盖三库，使用 `commonGroupCol` / `commonTrueVal` |
| 前端权限守卫被绕过 | 安全 | 后端两层校验（路由 + controller），前端只是辅助 UX |
| `view=all` 搜索性能差（全量扫描）| 性能 | 加索引（`users.username`）；限制模糊搜索条件（沿用 `sanitizeLikePattern`）|
| 管理员误删他人令牌 | 数据安全 | 删除前二次确认弹窗；未来可加审计日志 |

## 未来扩展

- **审计日志**：记录管理员跨用户操作（操作者、目标 user_id、时间戳、操作类型）
- **批量操作**：管理员批量禁用/删除多个用户的令牌
- **导出功能**：导出"所有令牌"列表为 CSV/Excel
- **高级筛选**：按创建时间、过期时间、额度范围等
- **令牌使用统计**：在"所有令牌"Tab 显示每个令牌的请求量/消耗

## 总结

本设计以**最小改动 + 三层权限防护 + 批量查询优化**为核心，在现有架构上低成本扩展管理员全局令牌管理能力。方案复用现有组件和逻辑，测试面可控，预计 12h 内可完成实施和验证。
