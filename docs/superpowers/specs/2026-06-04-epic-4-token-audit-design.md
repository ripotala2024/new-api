# Epic 4 令牌跨用户稽核 — 设计规范

**作者：** chb + AI 实施助手
**日期：** 2026-06-04
**状态：** 待实施
**对应 Story：** Story 4.1（令牌跨用户查询页）+ Story 4.2（令牌稽核动作）
**对应 FR：** FR-15 + FR-16

---

## 1. 概述

Epic 4 在 ops-site 中提供面向运维的"令牌跨用户稽核"能力：

- **Story 4.1**：在 `/token` 页面按用户/状态/额度区间/创建时间窗多维过滤主站全部令牌，支持运维跨用户视角排查异常额度
- **Story 4.2**：在令牌列表对某令牌做禁用/启用/改额度等写动作，写动作走主站 admin API、ops-site 不直接写主站表，并自动留审计

### 核心约束

- 读走 SqlExecAPI 只读模式（**不**直接 SELECT 主站 PG）
- 写走主站 admin API（**不**直接 UPDATE/DELETE 主站 tokens 表）
- ops-site 代码路径**不存在**任何对主站 tokens 表的 UPDATE/INSERT/DELETE 语句
- 敏感字段遵循主站 admin 已有脱敏策略，ops-site **不增加**可见性
- 所有写动作必须先 `auditor.Write` 再调用 adminclient（铁律 #4）

---

## 2. 整体架构

### 2.1 数据流

```
[查询路径]
前端 UI → ops-site handler → service → sqlexecclient → 主站 SqlExecAPI → 主站 PG (tokens + users 表)
                                ↓
                          脱敏处理
                                ↓
                          返回前端

[写入路径]
前端 UI → ops-site handler → audit middleware (写 before)
                                ↓
                          adminclient → 主站 admin API → 主站 PG
                                ↓
                          audit middleware (写 after)
                                ↓
                          返回前端
```

### 2.2 系统边界

| 边界 | 实现方式 |
|------|---------|
| ops-site 不直接访问主站 PG | 所有读取走 sqlexecclient HTTP |
| ops-site 不直接写主站表 | 所有写动作走 adminclient |
| 审计先于写动作 | service 层封装 auditor.Write + adminclient.Call 顺序 |
| 失败重试 + 告警 | adminclient 内置指数退避；最终失败触发 alert dispatcher |

### 2.3 模块依赖

依赖 Epic 0 已完成的共享基础设施：

- `internal/upstream/sqlexecclient/` — 只读查询主站
- `internal/upstream/adminclient/` — 调用主站 admin API
- `internal/audit/` — 写审计日志（auditor.Write）
- `internal/alert/` — 触发告警（dispatcher）
- `internal/secret/` — 获取 admin token

---

## 3. 后端设计

### 3.1 目录结构

```
internal/handler/token/
├── handler.go        # HTTP handler（查询、禁用、启用、改额度）
├── dto.go            # 请求/响应 DTO 定义
└── mask.go           # token 脱敏工具函数

internal/service/token/
├── service.go        # 业务服务（依赖 sqlexecclient + adminclient + auditor）
├── query.go          # 动态构建 SQL 查询参数
├── audit.go          # before/after 状态查询与审计拼接
└── service_test.go   # 单元测试

（无 repo 层，直接调用 upstream 客户端）
```

### 3.2 API 端点

#### 3.2.1 查询令牌列表

```
GET /api/v1/tokens

Query Parameters:
  user_id        (int, optional)    用户 ID 精确匹配
  username       (string, optional) 用户名模糊匹配
  status         (int, optional)    1=enabled, 2=disabled
  quota_min      (int, optional)    额度下限
  quota_max      (int, optional)    额度上限
  created_after  (int64, optional)  创建时间下限（Unix timestamp）
  created_before (int64, optional)  创建时间上限（Unix timestamp）
  page           (int, required)    页码，从 1 开始
  page_size      (int, required)    每页条数，最大 200

Response (200):
{
  "success": true,
  "data": [ /* TokenDTO 数组 */ ],
  "total": 156,
  "page": 1,
  "page_size": 50
}
```

#### 3.2.2 禁用令牌

```
POST /api/v1/tokens/:id/disable

Response (200):
{
  "success": true,
  "message": "Token disabled"
}
```

#### 3.2.3 启用令牌

```
POST /api/v1/tokens/:id/enable

Response (200):
{
  "success": true,
  "message": "Token enabled"
}
```

#### 3.2.4 修改额度

```
PUT /api/v1/tokens/:id/quota
Content-Type: application/json

Body:
{
  "quota": 1000000
}

Response (200):
{
  "success": true,
  "message": "Token quota updated"
}
```

### 3.3 DTO 定义

```go
// internal/handler/token/dto.go

type TokenDTO struct {
    ID          int    `json:"id"`
    Key         string `json:"key"`           // 已脱敏，如 "sk-a***xyz9"
    UserID      int    `json:"user_id"`
    Username    string `json:"username"`
    Status      int    `json:"status"`        // 1=enabled, 2=disabled
    Quota       int    `json:"quota"`
    UsedQuota   int    `json:"used_quota"`
    CreatedTime int64  `json:"created_time"`
    ExpiredTime *int64 `json:"expired_time,omitempty"`
}

type TokenListResponse struct {
    Success  bool       `json:"success"`
    Data     []TokenDTO `json:"data"`
    Total    int        `json:"total"`
    Page     int        `json:"page"`
    PageSize int        `json:"page_size"`
}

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

type UpdateQuotaRequest struct {
    Quota int `json:"quota" binding:"required,min=0"`
}
```

### 3.4 Token 脱敏

```go
// internal/handler/token/mask.go

// MaskToken 对 token 字符串脱敏：保留前 4 + 后 4 字符，中间用 *** 替换
// 如果 token 长度 ≤ 8，全部用 **** 遮盖
func MaskToken(raw string) string {
    if len(raw) <= 8 {
        return "****"
    }
    return raw[:4] + "***" + raw[len(raw)-4:]
}
```

**脱敏时机：** 在 service 层从 sqlexecclient 取到原始数据后立即脱敏，原始 token 不进入 handler 层和响应体。

### 3.5 SQL 模板（主站侧需注册）

#### 3.5.1 list_tokens（分页查询）

```sql
SELECT
    t.id,
    t.key,
    t.user_id,
    COALESCE(u.username, '') AS username,
    t.status,
    t.quota,
    t.used_quota,
    t.created_time,
    t.expired_time
FROM tokens t
LEFT JOIN users u ON t.user_id = u.id
WHERE 1=1
    AND ($user_id IS NULL OR t.user_id = $user_id)
    AND ($username IS NULL OR u.username LIKE CONCAT('%', $username, '%'))
    AND ($status IS NULL OR t.status = $status)
    AND ($quota_min IS NULL OR t.quota >= $quota_min)
    AND ($quota_max IS NULL OR t.quota <= $quota_max)
    AND ($created_after IS NULL OR t.created_time >= $created_after)
    AND ($created_before IS NULL OR t.created_time <= $created_before)
ORDER BY t.created_time DESC
LIMIT $limit OFFSET $offset;
```

#### 3.5.2 count_tokens（总数查询）

```sql
SELECT COUNT(*) AS total
FROM tokens t
LEFT JOIN users u ON t.user_id = u.id
WHERE 1=1
    AND ($user_id IS NULL OR t.user_id = $user_id)
    AND ($username IS NULL OR u.username LIKE CONCAT('%', $username, '%'))
    AND ($status IS NULL OR t.status = $status)
    AND ($quota_min IS NULL OR t.quota >= $quota_min)
    AND ($quota_max IS NULL OR t.quota <= $quota_max)
    AND ($created_after IS NULL OR t.created_time >= $created_after)
    AND ($created_before IS NULL OR t.created_time <= $created_before);
```

#### 3.5.3 get_token_by_id（审计 before/after）

```sql
SELECT
    t.id,
    t.key,
    t.user_id,
    t.status,
    t.quota,
    t.used_quota
FROM tokens t
WHERE t.id = $id;
```

**注意：** `key` 字段返回的是主站原值，ops-site service 层接收后立即脱敏再写入 audit_log，避免 audit_log 持有明文 token。

### 3.6 审计流程（Story 4.2 核心）

#### 3.6.1 顺序保证（铁律 #4）

```
1. 查询 before 状态（sqlexecclient）
2. 写审计日志（auditor.Write，包含 before_json）
   ├─ 失败 → 整体失败，返回 5xx，不调用 adminclient
   └─ 成功 → 继续
3. 调用 adminclient（带指数退避重试）
   ├─ 最终失败 → 触发告警 + 写失败审计 + 返回 5xx
   └─ 成功 → 继续
4. 查询 after 状态（sqlexecclient）
5. 更新审计日志（写入 after_json）
6. 返回成功
```

#### 3.6.2 伪代码

```go
func (s *Service) DisableToken(ctx context.Context, tokenID int) error {
    // 1. 查询 before
    before, err := s.queryTokenByID(ctx, tokenID)
    if err != nil {
        return fmt.Errorf("query before: %w", err)
    }

    // 2. 脱敏 before 中的 key 字段
    before.Key = MaskToken(before.Key)

    // 3. 写审计（before）
    auditID, err := s.auditor.Write(ctx, audit.Entry{
        ObjectType: "token",
        ObjectID:   strconv.Itoa(tokenID),
        Action:     "disable",
        BeforeJSON: before,
    })
    if err != nil {
        return fmt.Errorf("write audit: %w", err)
    }

    // 4. 调用 adminclient（带重试）
    err = s.adminClient.DisableToken(ctx, tokenID)
    if err != nil {
        // 触发告警
        s.alertDispatcher.Send(ctx, alert.Event{
            Severity: alert.SeverityHigh,
            Source:   "token-audit",
            Message:  fmt.Sprintf("Failed to disable token %d after retries: %v", tokenID, err),
            DedupKey: fmt.Sprintf("token:%d:write-failed", tokenID),
        })
        // 更新审计为失败状态
        s.auditor.UpdateStatus(ctx, auditID, audit.StatusFailed, err.Error())
        return fmt.Errorf("admin client: %w", err)
    }

    // 5. 查询 after
    after, err := s.queryTokenByID(ctx, tokenID)
    if err != nil {
        // after 查询失败不影响整体结果，但记录到审计
        s.auditor.UpdateStatus(ctx, auditID, audit.StatusPartial, "after query failed")
        return nil
    }

    // 6. 脱敏 + 更新审计（after）
    after.Key = MaskToken(after.Key)
    s.auditor.UpdateAfter(ctx, auditID, after)

    return nil
}
```

### 3.7 错误处理

| 错误场景 | 处理方式 | HTTP 状态 |
|---------|---------|----------|
| 参数校验失败 | 直接返回错误信息 | 400 |
| sqlexecclient 超时 | 返回错误，不重试（读取） | 504 |
| sqlexecclient 5xx | 返回错误 | 502 |
| adminclient 超时 | 自动重试（指数退避 3 次） | - |
| adminclient 最终失败 | 写审计 + 触发告警 + 返回错误 | 502 |
| audit.Write 失败 | 整体失败，不调 adminclient | 500 |
| 未登录 | middleware 拦截，重定向 | 401 |
| 无权限 | middleware 拦截 | 403 |

---

## 4. 前端设计

### 4.1 路由与页面

- 路由：`/token`（已有占位文件 `ops-site/web/src/routes/token/index.tsx`）
- 单页面布局，无独立详情路由（详情走抽屉）

### 4.2 组件树

```
TokenPage (/token/index.tsx)
├── TokenFilterBar          # 多维过滤器
├── TokenTable              # 主表格 + 虚拟滚动
│   ├── TokenRow[]
│   └── ActionButtons       # 行内操作按钮
├── Pagination              # 分页器
└── TokenDrawer             # 详情抽屉
    ├── TokenDetailView     # 完整信息展示
    └── TokenActionsForm    # 修改额度表单 + 启用/禁用按钮
```

### 4.3 UI 布局

#### 4.3.1 过滤器（TokenFilterBar）

水平布局，4 个字段：

| 字段 | 输入类型 |
|------|---------|
| 用户 ID/用户名 | 文本输入框（自动判断输入数字 → user_id，文本 → username） |
| 状态 | 下拉选择（全部 / 启用 / 禁用） |
| 额度区间 | 两个数字输入框（最小 - 最大） |
| 创建时间 | 日期范围选择器（开始日期 - 结束日期） |

底部按钮：
- "查询" — 触发查询
- "重置" — 清空所有字段并刷新
- "共找到 N 条令牌" — 显示总数

#### 4.3.2 表格（TokenTable）

| 列 | 内容 |
|----|------|
| Token | 脱敏显示（如 `sk-ab***xyz9`），等宽字体 |
| 用户 | `用户名 (ID:123)` |
| 状态 | Badge：绿色=启用 / 灰色=禁用 |
| 额度 | `已用 / 总额度`，超过 80% 红色提醒 |
| 创建时间 | `YYYY-MM-DD HH:mm` |
| 操作 | 三个图标按钮：禁用/启用 + 编辑 + 详情 |

技术实现：
- TanStack Table（列定义、排序、过滤）
- `@tanstack/react-virtual`（虚拟滚动，单页 200 条）
- 表格高度自适应窗口剩余空间

#### 4.3.3 抽屉（TokenDrawer）

- 从右侧滑出，宽度 600px
- 顶部：标题 + 关闭按钮
- 内容区：
  - **基本信息**：ID / Token（脱敏）/ 用户 / 状态 / 创建时间 / 过期时间
  - **额度信息**：总额度 / 已用额度 / 剩余额度（带进度条）
  - **操作区**：
    - 启用/禁用按钮（大按钮，红色/绿色）
    - 修改额度表单（数字输入框 + 保存按钮）

### 4.4 交互流程

#### 4.4.1 查询流程

1. 用户填写过滤条件 → 点击"查询"
2. 调用 `GET /api/v1/tokens` 带参数
3. TanStack Query 缓存结果（key: `['tokens', queryParams]`）
4. URL searchParams 同步（TanStack Router）
5. 表格渲染，虚拟滚动激活

#### 4.4.2 行内禁用流程

1. 点击"禁用"按钮
2. `confirm()` 弹出确认框（lib/confirm.ts）："确定禁用令牌 sk-ab***xyz9？"
3. 调用 `POST /api/v1/tokens/:id/disable`
4. 成功：toast 提示 + 自动 refetch 列表
5. 失败：toast 显示错误信息

#### 4.4.3 修改额度流程

1. 点击"详情"或"编辑"按钮 → 打开抽屉
2. 抽屉显示完整信息 + 修改额度表单
3. 用户输入新额度 → 点击"保存"
4. `confirm()` 二次确认："将额度从 100 修改为 200？"
5. 调用 `PUT /api/v1/tokens/:id/quota`
6. 成功：toast + refetch + 关闭抽屉
7. 失败：toast 显示错误

### 4.5 状态管理

- **服务端状态**：TanStack Query
  - `useTokenList(queryParams)` — 列表查询
  - `useDisableToken()` — 禁用 mutation
  - `useEnableToken()` — 启用 mutation
  - `useUpdateQuota()` — 改额度 mutation
- **本地 UI 状态**：React useState
  - 抽屉开关状态
  - 当前选中 token ID
- **URL 状态**：TanStack Router searchParams
  - 过滤条件 + 分页参数同步到 URL

### 4.6 反馈组件

- **Toast**：通过 `lib/notify.ts`（铁律 #8）
- **Confirm**：通过 `lib/confirm.ts`（铁律 #8）
- 禁用 `window.alert` / `window.confirm` / `sonner` 直接调用

### 4.7 错误处理

| 场景 | 处理 |
|------|------|
| 网络错误 | toast: "网络请求失败，请重试" |
| 401 | 重定向登录页 |
| 403 | toast: "无权限操作此令牌" |
| 5xx | toast: 显示后端 message |
| 总条数过大 | 提示："结果过多（N 条），请缩小查询范围" |

---

## 5. 测试策略

### 5.1 后端单元测试

**`internal/service/token/service_test.go`：**

- `TestMaskToken` — 各种长度边界测试
- `TestBuildQueryParams` — 单个/组合过滤条件
- `TestDisableToken_Success` — mock sqlexecclient + adminclient + auditor
- `TestDisableToken_AuditFailedBeforeAdminCall` — 审计失败时不应调用 adminclient
- `TestDisableToken_AdminCallFailed` — 触发告警 + 失败审计
- `TestDisableToken_AfterQueryFailed` — partial 状态记录

### 5.2 后端集成测试

**`internal/handler/token/handler_test.go`：**

- `TestListTokens_MultiFilter` — 多维组合过滤
- `TestListTokens_PaginationBoundary` — 分页边界
- `TestListTokens_EmptyResult` — 空结果
- `TestDisableTokenHandler_HappyPath` — 完整成功流程
- `TestDisableTokenHandler_AdminFailedTriggerAlert` — 告警触发验证

### 5.3 前端组件测试

**`web/src/features/token/__tests__/`：**

- `TokenFilterBar.test.tsx` — 过滤条件输入、重置、表单校验
- `TokenTable.test.tsx` — 虚拟滚动、脱敏显示、Badge 颜色、操作按钮
- `TokenDrawer.test.tsx` — 打开/关闭、表单校验、二次确认

### 5.4 性能测试

- 后端：200 条数据 + JOIN users，P95 < 500ms
- 前端：首屏渲染 200 条 < 2s
- 写操作端到端 < 3s（含重试）

### 5.5 铁律验证

```bash
# 验证 ops-site 不直接写主站表
grep -r "UPDATE tokens" internal/
grep -r "INSERT INTO tokens" internal/
grep -r "DELETE FROM tokens" internal/
# 期望：0 结果

# 验证主站调用走 upstream
grep -rE "http\.(Post|Get|Put|Delete).*main.*station" internal/ --exclude-dir=upstream
# 期望：0 结果
```

---

## 6. 实施计划

### 6.1 总体估算

**3.5 ~ 5 天**完成 Story 4.1 + Story 4.2

### 6.2 Story 4.1 实施步骤（2 ~ 3 天）

1. **后端基础**（0.5 天）
   - 创建 handler/service 目录骨架
   - 实现 MaskToken 工具函数
   - 定义 DTO 和查询参数类型

2. **SQL 模板注册**（0.5 天）
   - 在主站侧注册 `list_tokens`、`count_tokens` 模板
   - 在 sqlexecclient 集成测试中验证调用

3. **查询接口实现**（1 天）
   - 实现 `GET /api/v1/tokens`
   - 动态参数构建逻辑
   - 分页 + 总数查询并行执行
   - 单元测试 + 集成测试

4. **前端实现**（1 天）
   - 创建 `features/token/` 目录
   - 实现 TokenFilterBar + TokenTable + Pagination
   - 集成 TanStack Query
   - 组件测试

### 6.3 Story 4.2 实施步骤（1.5 ~ 2 天）

1. **后端写接口**（0.5 天）
   - 实现 `POST /api/v1/tokens/:id/disable|enable`
   - 实现 `PUT /api/v1/tokens/:id/quota`
   - 集成 audit middleware

2. **审计 before/after 逻辑**（0.5 天）
   - 注册 `get_token_by_id` SQL 模板
   - 实现 service 层的查询前后状态拼接
   - 审计失败 / adminclient 失败的分支测试

3. **前端操作流程**（0.5 天）
   - 实现行内操作按钮 + confirm 弹窗
   - 实现 TokenDrawer 抽屉组件
   - 实现修改额度表单

4. **错误处理与告警**（0.5 天）
   - 失败重试链路验证
   - 告警 dedup 集成测试
   - 前端 toast 错误提示
   - 端到端流程联调

---

## 7. 依赖与前置条件

### 7.1 Epic 0 已完成的 Story（前置条件）

- ✅ Story 0.3：sqlexecclient（HTTP 只读客户端）
- ✅ Story 0.4：adminclient + secret store
- ✅ Story 0.6：审计 API（auditor.Write）
- ✅ Story 0.7：告警通道（dispatcher）
- ✅ Story 0.8：登录鉴权 pipeline

### 7.2 主站侧需要的配合

1. **SqlExecAPI 白名单注册 3 个模板：**
   - `list_tokens`
   - `count_tokens`
   - `get_token_by_id`

2. **admin API 端点确认：**
   - `POST /api/admin/token/:id/disable`
   - `POST /api/admin/token/:id/enable`
   - `PUT /api/admin/token/:id/quota`

3. **tokens 表索引建议：**
   - `(user_id, status)` 复合索引
   - `(created_time)` 索引（已存在则忽略）

### 7.3 与其他 Epic 的并行关系

Epic 4 与 Epic 2（报错大屏）、Epic 3（余额监控）**完全独立**，可以并行开发。三者均仅依赖 Epic 0 的共享基础设施。

---

## 8. 风险与缓解

| 风险 | 描述 | 缓解措施 |
|------|------|---------|
| **R1 SQL 性能** | tokens 表数据量大，JOIN users + 多维过滤可能慢 | 主站添加索引；限制单页 200 条；EXPLAIN 优化 |
| **R2 admin API 不稳定** | adminclient 调用失败影响稽核 | 已有指数退避重试；失败写审计 + 告警；前端明确提示 |
| **R3 虚拟滚动性能** | 200 条首屏渲染超 2s | TanStack Virtual 成熟方案；列数控制；降级方案：传统分页 |
| **R4 并发写冲突** | 多运维同时操作同一 token | 依赖主站乐观锁；前端失败提示刷新重试 |
| **R5 审计与写动作不原子** | auditor.Write 成功但 adminclient 中途崩溃 | 通过 `audit.UpdateStatus` 标记 partial；运维可追溯 |

---

## 9. 验收标准

### 9.1 Story 4.1 完成判据

- [ ] `/token` 页面可按用户/状态/额度/时间多维过滤
- [ ] 单页 ≤ 200 条
- [ ] 表格使用 `@tanstack/react-virtual`，首屏 ≤ 2s
- [ ] token 字段脱敏（前 4 + 后 4 + 中间 ***）
- [ ] 数据来源走 sqlexecclient（grep 验证无直连主站 PG）
- [ ] ops-site 代码路径无 `UPDATE/INSERT/DELETE tokens`（grep 验证）
- [ ] 总条数过大时优雅降级（提示用户缩小范围）

### 9.2 Story 4.2 完成判据

- [ ] 行内 + 抽屉双路径支持禁用/启用/改额度
- [ ] 写动作走 adminclient（grep 验证无直连主站 PG 写）
- [ ] audit_log 的 before/after 由 ops-site 拼接（包含完整 before、after、actor、规则 ID）
- [ ] adminclient 失败指数退避重试 3 次
- [ ] 最终失败写 audit_log + 触发告警（dedup_key 正确）
- [ ] 二次确认弹窗（修改额度时）
- [ ] 操作成功 toast + 列表自动刷新

### 9.3 测试覆盖率

- 后端单元测试覆盖率 ≥ 80%
- 后端集成测试覆盖关键流程
- 前端组件测试覆盖关键组件

---

## 10. 附录

### 10.1 相关文档

- `docs/bmad/epics-ops-site-20260602/epics.md` § Epic 4
- `docs/bmad/architecture/architecture-ops-site-20260602/architecture.md`
- `docs/bmad/prd/prd-ops-site-20260602/prd.md` § FR-15、FR-16
- `ops-site/CLAUDE.md` 10 条铁律

### 10.2 与 Story 4.1/4.2 验收标准的对应

| 验收项 | 设计章节 |
|--------|---------|
| 数据来源走 SqlExecAPI | § 3.5 SQL 模板 |
| 单页 ≤ 200 条 | § 3.3 DTO（PageSize binding 校验）|
| 敏感字段脱敏 | § 3.4 Token 脱敏 |
| 虚拟滚动 + 首屏 2s | § 4.3.2 表格 |
| 写动作走 admin API | § 3.6 审计流程 |
| before/after 拼接 | § 3.6.2 伪代码 |
| 失败重试 + 告警 | § 3.7 错误处理 |
| 不存在 UPDATE/DELETE tokens | § 5.5 铁律验证 |
