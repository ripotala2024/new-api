# 令牌 RPM 限速与固定渠道绑定 设计文档

> **状态**：已对齐设计，待 writing-plans 落地实施计划。
> **作者**：sirius / Claude (brainstorming)
> **日期**：2026-05-14

## 1. 目标与背景

为单个令牌补强两项管理员级策略，避免恶意/失控令牌打挂全站，并支持把指定令牌锁死在固定渠道上：

1. **RPM 限速**：限制单令牌每分钟最大请求数，超限返回 `429`。
2. **固定渠道绑定**：开关 + 渠道下拉，开启后该令牌的所有请求强制走指定渠道（与 admin `Channel-Id` header 行为一致）。

两项功能均**仅管理员（`RoleAdminUser`）及以上**可见、可写；普通用户无感知。

## 2. 非目标

- 不引入 burst / token-bucket 策略，固定窗口滑窗即可。
- 不做 RPM × TPM 组合限速。
- 不做"绑定渠道失败时跳到同协议候选渠道"重试（与"强制绑定"语义冲突）。
- 不做协议家族（API Type / Channel Type）过滤；下拉全量列出所有启用渠道。
- 不做删除渠道时反查 token 自动解绑的级联清理（列入 follow-up）。
- 不做令牌批量编辑这两个字段的入口（保持单令牌精细调）。

## 3. 关键决策与依据

| 决策点 | 选择 | 依据 |
|---|---|---|
| 数据形态 | Token 表新增三个独立列 | 与既有 `model_limits_enabled / model_limits / allow_ips` 风格一致；`AutoMigrate` 三库自动建列；列查询/索引/统计简单 |
| 协议过滤口径 | 下拉**不过滤**，全量按 ID 升序 | 运行时不做协议校验，前端过滤反而误导；管理员了解后果 |
| 协议不匹配处理 | 强制路由不检查 | 与 admin `Channel-Id` header 行为一致 |
| 绑定渠道不可用 | 直接报错，不重试 | 复用 distributor 既有强制渠道分支，零代码改动 |
| RPM 计数 key | 单令牌（`tokenId`） | 与"避免某个令牌突然超高并发"语义最对齐 |
| 超限响应 | 立即 `429` | 与现有 `model-rate-limit` / 用户级限流一致 |
| 默认值 | `RPMLimit=0` 表示不限制；`ChannelRouteEnabled=false` 表示不绑定 | 零值即关闭，存量令牌不受影响 |
| 与 `Channel-Id` header 优先级 | header 优先，未提供时才走令牌绑定 | admin 调试场景需保留临时覆盖能力 |
| 前端覆盖范围 | default + classic 双主题 | 项目两个主题对等支持其它令牌字段 |
| 权限门 | 后端 `role >= RoleAdminUser` 校验 + 前端条件渲染 | 普通用户不可见、不可写；服务端兜底 |

## 4. 系统设计

### 4.1 数据模型变更

文件：`model/token.go`

```go
type Token struct {
    // ... 现有字段保留 ...

    // 管理员令牌策略字段
    RPMLimit            int  `json:"rpm_limit" gorm:"default:0"`
    ChannelRouteEnabled bool `json:"channel_route_enabled" gorm:"default:false"`
    ChannelRouteId      int  `json:"channel_route_id" gorm:"default:0"`
}
```

**迁移**：纯 ADD COLUMN，由 `model/main.go` 中的 `AutoMigrate` 自动执行；SQLite/MySQL/PostgreSQL 三库通用。

**JSON 类型选择**：使用 `int` / `bool` 而非指针。这两个字段是**控制平面字段**，不是 relay 上游 DTO（不受 `CLAUDE.md` Rule 6 约束），零值天然语义为"未启用"。

### 4.2 中间件链路

请求进入顺序（上 → 下）：

```
TokenAuth                       — 现有：从 token key 加载 Token，写入若干 ContextKey
   └─ 新增：若 ChannelRouteEnabled && ChannelRouteId>0
            && c.Get("specific_channel_id") 不存在
          → c.Set("specific_channel_id", strconv.Itoa(ChannelRouteId))
   └─ 新增：将 RPMLimit、TokenId 写入 ContextKey 供下游限流使用

TokenRateLimit                  — 新中间件，仅在 RPMLimit > 0 时拦截
   └─ 复用 userRateLimitFactory 同款滑窗（Redis / 内存双模）
   └─ key = "rateLimit:TR:token:{tokenId}"，window = 60s，max = RPMLimit
   └─ 超限 → abortWithOpenAiMessage 429 + i18n MsgTokenRPMLimitExceeded

Distribute                      — 现有，未改动
   └─ 自动消费 specific_channel_id 走强制渠道路径
   └─ 渠道禁用 → 403 MsgDistributorChannelDisabled
   └─ 渠道不存在 → 400 MsgDistributorInvalidChannelId

relay 主流程                    — 现有：specific_channel_id 命中时不走重试循环
```

**关键复用**：
- `middleware/rate-limit.go::userRateLimitFactory`：滑窗算法已抽象为「按字符串 key 限流」，仅需把 `key` 从 `user:{id}` 换成 `token:{id}`。
- `middleware/distributor.go:33-53`：强制渠道分支已覆盖「禁用直接 403、不存在 400、不走重试」全部需求。

**关键不重复**：
- 不新增 `ContextKeyTokenChannelRouteId` 等中间常量 — 直接复用既有 `specific_channel_id` 通道，下游零感知。

### 4.3 后端 API 与权限门

文件：`controller/token.go`

`AddToken` / `UpdateToken` 在反序列化 body 后、写库前插入：

```go
if c.GetInt("role") < common.RoleAdminUser {
    token.RPMLimit = 0
    token.ChannelRouteEnabled = false
    token.ChannelRouteId = 0
}

// 一致性校验（任何角色都执行，防数据脏）
if token.ChannelRouteEnabled && token.ChannelRouteId <= 0 {
    return /* 400 MsgTokenChannelRouteIdRequired */
}
if token.RPMLimit < 0 {
    token.RPMLimit = 0
}
```

**权限策略说明**：
- 写时校验：拒绝非管理员写入策略字段（**静默清零**而非报错，避免普通用户构造的请求体里因含未知字段被整个拒绝）。
- 读时不脱敏：策略字段对令牌主人可见（普通用户看到的是 `0 / false / 0`，正常表现为"未启用"），无敏感信息。
- 运行时执行：策略字段一旦写入数据库就生效，与请求者身份无关 — 因为请求阶段已经只剩 token key 了。

### 4.4 渠道列表数据源

**复用现有接口**：`GET /api/channel/?p=0&page_size=1000`，返回字段含 `id / name / type / status / ...`。

**不新增专用接口**。理由：
- 接口已被 `channel-mutate-drawer.tsx` 的「意图识别目标渠道下拉」复用，模式成熟。
- 接口本身仅 admin 可访问（`controller/channel.go` 路由在 admin 中间件之后）。
- 列表 1000 条上限对当前规模合理；超出后续再优化。

### 4.5 前端 — default 主题（React 19 + Base UI）

文件：`web/default/src/features/keys/`

**新增/修改**：
- `types.ts`：`ApiKey` 类型加 `rpm_limit?: number`、`channel_route_enabled?: boolean`、`channel_route_id?: number`
- `lib/api-key-form.ts`：zod schema 对应三字段 + defaults
- `components/api-keys-mutate-drawer.tsx`：
  - 通过 `useUserContext()` / 现有 user store 拿 role
  - `role >= AdminRole` 才渲染「管理员策略」分组容器
  - RPM：`<Input type="number" min={0} />`，hint `0 = 不限制`
  - 渠道绑定：`<Switch>` + 当开关打开时挂载 `<TokenChannelCombobox>`
- 新建 `components/token-channel-combobox.tsx`（克隆 `api-key-group-combobox.tsx`）：
  - `useQuery(['token_channel_options'], () => getChannels({ p: 0, page_size: 1000 }))`，与 channel-mutate-drawer 的 `all_channels_for_intercept` 同模式
  - 不按 type 过滤；仅过 `status === 1`
  - 按 `id` 升序
  - CommandInput 同时按 `${name} ${id}` 模糊匹配
  - Item 渲染：`{name} (ID: {id})`

### 4.6 前端 — classic 主题（React 18 + Semi Design）

文件：`web/classic/src/components/table/tokens/modals/EditTokenModal.jsx`

**修改**：
- 通过 `helpers/utils::isAdmin()`（项目既有工具）守门
- RPM：`<InputNumber min={0} />`
- 渠道绑定：Semi `<Switch>` + `<Select filter showClear>`，optionList 同 default

### 4.7 i18n 文案

后端（`i18n/keys.go` 加 const + `i18n/locales/{en,zh-CN,zh-TW}.yaml` 加翻译）：
- `MsgTokenRPMLimitExceeded` — "令牌 RPM 已超限：最大 {{.Max}}/分钟" / "Token RPM limit exceeded: max {{.Max}}/min"
- `MsgTokenChannelRouteIdRequired` — "启用固定渠道时必须指定渠道 ID" / "channel_route_id is required when channel_route_enabled"

前端（`web/default/src/i18n/locales/{en,zh}.json` + 其它语言）：
- `Admin Policy` / `RPM Limit` / `Bind Fixed Channel` / `Select target channel` / `0 means no limit`

## 5. 文件改动一览

| 路径 | 类型 |
|---|---|
| `model/token.go` | 修改（三字段） |
| `controller/token.go` | 修改（AddToken/UpdateToken 权限门 + 校验） |
| `middleware/rate-limit.go` | 修改（新增 `TokenRateLimit` 工厂） |
| `middleware/auth.go` | 修改（TokenAuth 注入 specific_channel_id + RPMLimit） |
| `router/api-router.go` | 修改（在 relay 路由注册 TokenRateLimit） |
| `i18n/keys.go` + `i18n/locales/*.yaml` | 修改（新增 2 个 key + 三语翻译） |
| `web/default/src/features/keys/types.ts` | 修改 |
| `web/default/src/features/keys/lib/api-key-form.ts` | 修改 |
| `web/default/src/features/keys/components/api-keys-mutate-drawer.tsx` | 修改 |
| `web/default/src/features/keys/components/token-channel-combobox.tsx` | 新增 |
| `web/default/src/i18n/locales/*.json` | 修改 |
| `web/classic/src/components/table/tokens/modals/EditTokenModal.jsx` | 修改 |
| `middleware/rate-limit_test.go` | 新增/扩 |
| `controller/token_test.go` | 新增/扩 |
| `controller/relay_test.go` | 扩 |

## 6. 测试策略

| 层级 | 用例 |
|---|---|
| 单元 — 限流 | `RPMLimit=0` 直通；`RPMLimit=N` 第 N+1 次 429（内存模式）；Redis 模式 mock 行为；时间窗口推进后恢复 |
| 单元 — 权限 | 非管理员 POST/PUT token 含三字段时静默清零；管理员可正常写入；`channel_route_enabled=true && id=0` 返回 400 |
| 集成 — 路由 | 令牌绑定渠道命中 `specific_channel_id` 强制路径；绑定渠道禁用返回 403；带了 header `Channel-Id` 时 header 优先；不带 header 时令牌绑定生效 |
| DB 兼容 | SQLite/MySQL/PostgreSQL `AutoMigrate` 启动均成功（CI 已有覆盖） |
| 前端 | RPM 输入框拒绝负数；开关默认关；非管理员看不到分组（用 user store mock role） |

## 7. 风险与缓解

| 风险 | 缓解 |
|---|---|
| 内存限流模式在多实例部署下不一致 | 文档提示生产建议配 Redis；与现有 `userRateLimitFactory` 同等约束 |
| Token 缓存未命中新字段 | Token 缓存是整对象缓存，新字段随对象一起序列化；写更新触发 cacheDeleteToken |
| 渠道删除后令牌仍指向已删 ID | distributor 既有 400 错误兜底；列入 follow-up 做级联清理 |
| 1000 条渠道列表上限 | 当前规模充足，超出后改服务端搜索接口 |
| 与 `2026-04-09-token-channel-routing` 计划冲突 | 该计划是「管理员后台 JSON 全局映射」，与本设计「令牌字段」是两条独立产品线；本期不依赖、不替代它 |

## 8. Follow-up（不在本期）

- 渠道删除时级联：自动 `UPDATE token SET channel_route_enabled=false WHERE channel_route_id={id}`
- 令牌批量编辑入口扩展（如需要）
- RPM 触发指标埋点 + 仪表盘可视化
- TPM（每分钟 tokens）维度限速
