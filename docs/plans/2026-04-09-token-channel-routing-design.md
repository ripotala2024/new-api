# 令牌定向调度（Token Channel Routing）设计文档

## 概述

允许管理员为特定令牌配置固定的渠道路由，绕过常规的 group + priority + weight 调度流程，请求直接发送到指定渠道。支持主备切换：主渠道不可用时自动尝试备用渠道。

## 需求

| 维度 | 决定 |
|------|------|
| 调度粒度 | 令牌级别，该令牌所有请求固定走绑定渠道 |
| 渠道绑定 | 主备模式：一个主渠道 + 一个备渠道 |
| 模型匹配 | 忽略，绑定后不检查模型是否匹配 |
| 失败处理 | 主渠道失败 → 备渠道 → 都失败则报错，不回退常规调度 |
| 配置位置 | 系统设置级（options 表 JSON 配置） |
| 使用规模 | 少量特殊令牌 |

## 现有基础设施

系统已有 `specific_channel_id` 机制：

1. **`middleware/auth.go:437-444`**：Token key 包含 `|` 时（如 `sk-xxxx|123`），提取渠道 ID，仅限管理员
2. **`middleware/distributor.go:33-53`**：context 中有 `specific_channel_id` 时跳过所有调度逻辑
3. **`controller/relay.go:343`**：指定渠道时禁用重试

本设计复用此基础设施并扩展主备切换能力。

## 数据结构

### 存储

`options` 表新增一行：

- Key: `TokenChannelRoutes`
- Value: JSON 字符串

```json
{
  "sk-abcdef1234567890abcdef1234567890abcdef12345678": {
    "primary": 10,
    "backup": 12
  },
  "sk-xyz9876543210000xyz9876543210000xyz987654321000": {
    "primary": 5,
    "backup": null
  }
}
```

### Go 类型

```go
// setting/operation_setting/token_channel_route.go

type TokenChannelRoute struct {
    Primary int  `json:"primary"`
    Backup  *int `json:"backup,omitempty"`
}

// 内存缓存，启动时从 options 加载
// key = token key string, value = TokenChannelRoute
var tokenChannelRouteMap *types.SafeMap[string, TokenChannelRoute]
```

### 新增 Context Key

```go
// constant/context_key.go
ContextKeyTokenFixedRoute       ContextKey = "token_fixed_route"        // bool
ContextKeyTokenFixedRouteBackup ContextKey = "token_fixed_route_backup" // int (backup channel ID)
```

## 调度流程

```
请求进入 Distribute()
  │
  ├─ 已有: 检查 specific_channel_id (管理员 | 语法)
  │   └─ 命中 → 直接使用指定渠道（现有逻辑不变）
  │
  ├─ 新增: 检查 TokenChannelRoutes 内存缓存
  │   │  获取 token key → 查 tokenChannelRouteMap
  │   ├─ 命中 →
  │   │   ├─ 加载 primary channel (model.GetChannelById)
  │   │   ├─ 检查 channel 是否启用
  │   │   │   ├─ 启用 → 使用 primary channel
  │   │   │   └─ 未启用 → 尝试 backup channel
  │   │   │       ├─ backup 存在且启用 → 使用 backup channel
  │   │   │       └─ backup 不存在/未启用 → 返回 503 错误
  │   │   ├─ 设置 ContextKeyTokenFixedRoute = true
  │   │   └─ 设置 ContextKeyTokenFixedRouteBackup = backup channel ID
  │   │
  │   └─ 未命中 → 继续
  │
  └─ 正常调度: affinity → CacheGetRandomSatisfiedChannel
```

## 重试/主备切换

修改 `controller/relay.go` 的重试判断：

```
shouldRetry() 判断：
  ├─ 有 specific_channel_id (管理员手动指定) → 不重试（现有逻辑不变）
  │
  ├─ 有 token_fixed_route →
  │   ├─ 有 backup 且未使用过 → 允许重试，切换到 backup channel
  │   └─ 无 backup 或 backup 已使用 → 不重试
  │
  └─ 正常重试逻辑
```

重试时：
1. 从 context 取出 `ContextKeyTokenFixedRouteBackup`
2. 加载 backup channel
3. 调用 `SetupContextForSelectedChannel` 设置新渠道
4. 标记 backup 已使用（防止循环重试）

## 配置管理

### 后端

- 新增 `setting/operation_setting/token_channel_route.go`
- 遵循现有 setting 模式：内存缓存 + JSON 序列化/反序列化
- `UpdateTokenChannelRoutes(jsonStr string) error` — 更新时校验 JSON 格式和渠道 ID 有效性
- `GetTokenChannelRoute(tokenKey string) (TokenChannelRoute, bool)` — 查询接口

### 前端

- 在系统设置 → 运营设置页面新增「令牌定向调度」配置区
- 使用 TextArea + JSON 校验（与 ModelRatio 配置一致的 UI 模式）

### API

复用现有的 `PUT /api/option/` 接口，key 为 `TokenChannelRoutes`。

在 `model/option.go` 的 `updateOptionMap` 函数中新增 case：

```go
case "TokenChannelRoutes":
    err = operation_setting.UpdateTokenChannelRoutes(value)
```

## 优先级

从高到低：

1. **管理员 `|` 语法** (`specific_channel_id`) — 最高优先级，完全跳过其他逻辑
2. **TokenChannelRoutes 定向调度** — 本功能，跳过 group/model 匹配
3. **Channel Affinity** — 规则匹配的粘性路由
4. **正常调度** — group + priority + weight 随机选择

## 不变的部分

- 已有的 `specific_channel_id` 管理员语法保持不变
- 正常的 group + priority + weight 调度逻辑完全不受影响
- 令牌的配额（`RemainQuota`）仍然生效
- 令牌的 `ModelLimits` 在定向调度时被跳过（不做模型匹配）
- 渠道的 `ModelMapping` 仍然生效（如果渠道配置了模型映射，会正常应用）
