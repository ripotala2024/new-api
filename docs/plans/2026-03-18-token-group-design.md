# 令牌分组设计文档

> 日期：2026-03-18
> 状态：已批准

## 概述

在单个用户账号内对令牌（Token）进行分组管理，使同一分组内的多个令牌共享相同的额度上限和模型访问权限限制。

## 需求决策

| 维度 | 决策 |
|------|------|
| 额度模式 | 额度上限继承：分组设定上限，Token 独立计数 |
| 模型权限 | 交集模式：可用模型 = 分组允许 ∩ Token 自身允许 |
| 归属关系 | 单分组：一个 Token 最多属于一个分组 |
| 管理范围 | 用户自管理，管理员可查看所有 |
| 额度关系 | 细分用户额度：所有分组额度之和 ≤ 用户总额度 |
| 未分组 Token | 保持现状，独立 RemainQuota |

## 方案选型

选定方案 A：新建 `TokenGroup` 表。独立实体，语义清晰，扩展性好。

淘汰方案：
- 方案 B（Token 表内嵌分组字段）：数据一致性难保证
- 方案 C（虚拟 Token）：语义混乱

## §1 数据模型

### 新增 `token_groups` 表

```go
type TokenGroup struct {
    Id                 int            `json:"id" gorm:"primaryKey"`
    UserId             int            `json:"user_id" gorm:"index;not null"`
    Name               string         `json:"name" gorm:"type:varchar(100);not null"`
    QuotaLimit         int            `json:"quota_limit" gorm:"type:int;default:0"`
    UsedQuota          int            `json:"used_quota" gorm:"type:int;default:0"`
    ModelLimitsEnabled bool           `json:"model_limits_enabled" gorm:"default:false"`
    ModelLimits        string         `json:"model_limits" gorm:"type:text"`
    Status             int            `json:"status" gorm:"type:int;default:1"`
    CreatedAt          int64          `json:"created_at" gorm:"bigint"`
    DeletedAt          gorm.DeletedAt `json:"-" gorm:"index"`
}
```

约束：`UNIQUE(user_id, name)` — 同一用户下分组名唯一。

### Token 表变更

```go
// Token struct 新增字段
TokenGroupId int `json:"token_group_id" gorm:"type:int;default:0;index"` // 0 = 未分组
```

## §2 API 端点

### 新增端点

```
GET    /api/token-group/              — 获取当前用户的分组列表（分页）
POST   /api/token-group/              — 创建分组
PUT    /api/token-group/              — 更新分组
DELETE /api/token-group/:id           — 删除分组（组内 Token 自动解除关联）
GET    /api/token-group/:id/tokens    — 获取分组下的 Token 列表
PUT    /api/token-group/:id/tokens    — 批量设置 Token 归属分组
GET    /api/token-group/all           — 管理员查看所有用户的分组
```

### 现有端点变更

- `POST/PUT /api/token/` 支持 `token_group_id` 字段
- `GET /api/token/` 返回中包含 `token_group_id` 和 `token_group_name`

### 业务规则

1. 创建/更新分组时：所有分组 `QuotaLimit` 之和 ≤ 用户 `Quota`
2. 删除分组时：组内 Token 的 `TokenGroupId` 置 0，回退独立模式
3. Token 加入分组：`RemainQuota` 冻结，由分组 `QuotaLimit` 控制
4. Token 离开分组：恢复独立额度模式，`RemainQuota` 重新生效
## §3 中间件与 Relay 层改动

### `middleware/auth.go` — `SetupContextForToken` 变更

Token 已分组时：

1. 查询 `TokenGroup`（走缓存）
2. 检查分组额度：`UsedQuota < QuotaLimit`，否则 abort
3. 覆盖 context：`token_quota` = 分组剩余额度，`token_unlimited_quota` = false
4. 模型权限交集计算：
   - 分组启用 + Token 启用 → 取交集
   - 仅分组启用 → 用分组列表
   - 仅 Token 启用 → 用 Token 列表（现有逻辑）
   - 都未启用 → 不限制
5. 写入 `token_group_id` 到 context

### `middleware/distributor.go` — 无需改动

模型权限已在 auth 层投影到 `token_model_limit`，下游逻辑自然生效。

### `service/quota.go` — 扣费增加分组维度

```
PostConsumeQuota:
  ... 现有 User/Token 扣费 ...
  if tokenGroupId > 0:
      UpdateTokenGroupUsedQuota(tokenGroupId, actualCost)
```

### 缓存策略

- `TokenGroup` 加入 Redis 缓存层（与 Token 缓存类似）
- 扣费时异步更新缓存 `UsedQuota`
- BatchUpdate 新增 `BatchUpdateTypeTokenGroupUsedQuota` 类型

## §4 前端设计

### 页面结构

在现有 Token 页面（`/console/token`）中增加 Tab 切换：

```
/console/token
  ├─ Tab: 令牌列表（现有）
  └─ Tab: 令牌分组（新增）
```

### 令牌分组 Tab

- 分组列表表格：名称 | 额度上限 | 已用额度 | 使用率(进度条) | 模型限制 | 状态 | Token 数量 | 操作
- 创建/编辑分组弹窗：名称、额度上限（显示可分配余量）、模型限制开关+多选、状态
- 管理 Token 弹窗：穿梭框，左侧未分组 Token，右侧当前分组 Token

### 现有 Token 列表变更

- 新增"所属分组"列
- 编辑弹窗新增"所属分组"下拉选择
- 属于分组时，额度字段显示只读，提示"由分组控制"

### i18n

新增文案需在 `web/src/i18n/locales/` 下所有语言文件中添加翻译 key。
## §5 错误处理与边界情况

### 额度边界

| 场景 | 处理方式 |
|------|----------|
| 分组 QuotaLimit 之和 > 用户 Quota | 拒绝操作，返回错误 |
| 管理员下调用户 Quota 导致超限 | 不主动调整分组，请求时用户级检查先拦截 |
| 分组额度用尽，用户总额度有余 | 拒绝，提示"令牌分组额度已用尽" |
| 用户总额度用尽，分组额度有余 | 拒绝，提示"用户额度不足"（现有逻辑优先） |

### 分组生命周期

| 场景 | 处理方式 |
|------|----------|
| 删除分组 | 组内 Token `TokenGroupId` 置 0 |
| 禁用分组 | 组内 Token 请求被拦截 |
| 删除用户 | 级联软删除所有 TokenGroup |

### Token 归属变更

| 场景 | 处理方式 |
|------|----------|
| Token 从分组 A → 分组 B | A.UsedQuota 减，B.UsedQuota 加 |
| Token 移出分组 | 分组 UsedQuota 减，Token 恢复独立模式 |
| Token 加入分组 | 分组 UsedQuota 加，Token RemainQuota 冻结 |
| Token 被删除 | 所属分组 UsedQuota 减 |

### 并发安全

- `gorm.Expr("used_quota + ?", cost)` 原子操作
- 预检查与扣费间允许轻微超额（与现有容忍度一致）
- BatchUpdate 新增 `BatchUpdateTypeTokenGroupUsedQuota`

### 数据一致性

- 定时任务从组内 Token 聚合重算分组 UsedQuota 作为兜底
- 管理员可手动触发"重算分组额度"
