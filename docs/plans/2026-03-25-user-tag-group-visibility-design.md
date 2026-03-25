# 用户标签控制可见分组 — 设计文档

## 背景

当前系统中，用户创建令牌时可见的分组列表由 `userUsableGroups`（全局默认）+ `GroupSpecialUsableGroup`（按用户 Group 覆盖）决定。用户的 `Group` 字段同时承担计费倍率、渠道路由、可见分组控制等多个职责，耦合度高。

业务需求：管理员希望给不同用户打标签，控制其创建令牌时只能看到特定的分组子集，且不影响现有的计费和路由逻辑。

## 方案

新增独立的 `Tag` 字段，与 `Group` 职责完全分离。Tag 只控制"用户能看到哪些分组"，不参与计费、路由、auto 分组等逻辑。

## 数据模型

### User 表新增字段

```go
Tag string `json:"tag" gorm:"type:varchar(64);default:''"`
```

- 空字符串表示无标签，走原有逻辑
- 一个用户只能有一个标签

### 新增系统配置项 `TagUsableGroups`

存储在 `option` 表，JSON 格式：

```json
{
  "tagA": {
    "1-CC专属1-稳定性强": "1-CC专属",
    "2-Gemini专用1-稳定": "2-Gemini专属"
  },
  "tagB": {
    "VIP1": "VIP专属"
  }
}
```

- 外层 key：标签名
- 内层 key：实际分组名（必须在 `GroupRatio` 中存在）
- 内层 value：对该标签用户展示的描述/别名

## 后端逻辑变更

### 唯一改动点：`service/group.go` — `GetUserUsableGroups`

```go
func GetUserUsableGroups(userGroup string, userTag string) map[string]string {
    // 有 tag 且有配置 → 完全替换默认列表
    if userTag != "" {
        tagGroups := setting.GetTagUsableGroups(userTag)
        if tagGroups != nil && len(tagGroups) > 0 {
            return tagGroups
        }
    }

    // 无 tag 或 tag 未配置 → 走原有逻辑，完全不变
    groupsCopy := setting.GetUserUsableGroupsCopy()
    if userGroup != "" {
        specialSettings, b := ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup.Get(userGroup)
        if b {
            // 现有 +:/- 逻辑不变 ...
        }
    }
    return groupsCopy
}
```

### 调用方变更

| 调用方 | 变更 |
|--------|------|
| `controller/group.go` — `GetUserGroups` | 从 context 取 tag 传入 |
| `GetUserAutoGroup` | **不变**，不透传 tag |
| `GroupInUserUsableGroups` | **不变**（Playground 未使用） |

### 不涉及的模块

- 计费逻辑（`relay/helper/price.go` 等）
- 渠道路由（`middleware/distributor.go`）
- `GroupSpecialUsableGroup` 机制
- `GetUserAutoGroup` / auto 分组展开

## setting 模块

新增 `setting/tag_usable_groups.go`：

- `tagUsableGroups map[string]map[string]string` + 读写锁
- `GetTagUsableGroups(tag string) map[string]string`
- `UpdateTagUsableGroupsByJSONString(jsonStr string) error`
- `TagUsableGroups2JSONString() string`
- 配置项 key：`TagUsableGroups`，存 option 表

## 前端变更

### 后台设置页面

- 在系统设置中新增 JSON 文本框，编辑 `TagUsableGroups` 配置
- 与现有 `GroupRatio` 等 JSON 配置风格一致

### 用户管理页面

- 用户编辑弹窗中新增 tag 字段（下拉选择或输入框）
- 下拉选项从 `TagUsableGroups` 配置的 key 列表获取

## 影响范围分析

| 模块 | 是否受影响 | 说明 |
|------|-----------|------|
| `/api/user/self/groups` 接口 | 是 | 有 tag 用户返回 tag 对应的分组列表 |
| 令牌创建分组下拉 | 是 | 数据来自上述接口，自动生效 |
| 计费倍率 | 否 | 使用实际分组名计费，tag 不参与 |
| 渠道路由 | 否 | 使用实际分组名路由，tag 不参与 |
| auto 分组 | 否 | `GetUserAutoGroup` 不变 |
| Playground | 否 | 暂不使用，不改动 |

## 数据库迁移

```sql
ALTER TABLE users ADD COLUMN tag VARCHAR(64) DEFAULT '';
```

三种数据库（SQLite、MySQL、PostgreSQL）均兼容。
