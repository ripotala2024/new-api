# 分组改名级联更新 — 设计文档

- **日期**: 2026-05-15
- **作者**: chb
- **状态**: 待实施
- **关联问题**: 上游 newapi 在管理员后台修改分组名称时，仅更新 `GroupRatio` JSON 配置，不级联更新引用该分组名的 token、user、channel、abilities 表以及其他多处 JSON 配置；导致原本绑定到旧分组名的令牌全部失效，需要用户/管理员逐个手工重设
- **目标**: 通过新增"重命名分组"接口，**一次操作原子化级联更新**所有引用旧分组名的位置

---

## 1. 背景

### 1.1 现状

经源码探索（`controller/option.go:209`、`model/option.go:506`、`web/default/.../group-ratio-visual-editor.tsx:241`）确认：上游版本截至本设计撰写时**未修复**改名级联问题。改名时仅 `GroupRatio` JSON 自身完成 `delete 旧 key + 写新 key`，其他引用全部断裂。

### 1.2 分组名在系统中的引用面

#### 数据库表（4 张）

| 表 | 字段 | 形态 | 作用 |
|---|---|---|---|
| `tokens` | `group` | 单值 string | 令牌可指定优先使用某分组；中继时按其找渠道、计费 |
| `users` | `group` | 单值 string | 用户的默认分组 |
| `channels` | `group` | 逗号分隔多值 | 渠道挂载在哪些分组下提供服务 |
| `abilities` | `group` | 联合主键之一 | 由 `channels.group × channels.models` 派生，路由查找索引 |

#### option 表 JSON 配置（8 个 key）

| key | 结构 | 说明 |
|---|---|---|
| `GroupRatio` | `map[string]float64` | 分组基础倍率（顶层 key 为分组名） |
| `TopupGroupRatio` | `map[string]float64` | 充值倍率分组（顶层 key 为分组名） |
| `UserUsableGroups` | `map[string]string` | 用户可见可选分组及展示名（顶层 key 为分组名） |
| `GroupGroupRatio` | `map[string]map[string]float64` | 用户分组×调用分组的交叉倍率（外层和内层 key 都是分组名） |
| `GroupSpecialUsableGroup` | `map[string]map[string]string` | 用户分组的特殊可用分组规则（外层 key 是分组名；内层 key 含 `+:` / `-:` 前缀剥离后是分组名） |
| `AutoGroups` | `[]string` | auto 重试分组列表（数组元素是分组名） |
| `TagUsableGroups` | `map[string]map[string]string` | 按 tag 的可见分组（嵌套 map，内层是分组名 → 展示名） |
| `ModelRequestRateLimitGroup` | `map[string][2]int` | 各分组速率限制（顶层 key 为分组名） |

#### 缓存

`token_cache`、`user_group_cache`、`channel_cache`、`group_ratio` 内存 map 等。这些是从 DB 派生的副本，**不是真正的"持久化引用"**，但需要在改名后失效以使新名生效。

### 1.3 现状的问题表象

管理员把 `1-3-CC专属` 改名为 `1-4-CC专属` 后：
- 该分组下所有令牌的 `tokens.group` 仍为 `1-3-CC专属`，调用时按旧名查 `GroupRatio` 找不到（默认倍率 1，且日志告警），按旧名查 `abilities` 找不到任何渠道
- 用户列表里仍有 `users.group = "1-3-CC专属"` 的用户，默认分组失效
- 渠道里仍打着 `"...,1-3-CC专属,..."` 的标签，新分组没有渠道可用
- `GroupGroupRatio`、`UserUsableGroups`、`AutoGroups` 等配置里旧名仍被引用

---

## 2. 目标与非目标

### 2.1 目标

- 提供 admin-only 接口 `POST /api/group/rename`，**原子化**完成分组改名的全部级联更新
- 提供配套的 `GET /api/group/rename/preview` 接口，让管理员在执行前看到"将影响 N 个令牌、M 个渠道、K 个用户、若干 JSON 配置"
- 新版前端（`web/default/`）和经典前端（`web/classic/`）双主题都提供"重命名分组"按钮入口
- 改名期间不影响在线 API 调用（事务影响面控制在 100ms 量级，缓存切换瞬间不导致请求失败）
- 三种数据库（SQLite / MySQL / PostgreSQL）全部支持

### 2.2 非目标

- **不解决**多实例并发场景的分布式锁问题（多实例同时改同一分组的概率极低，本期仅做单实例进程内锁；后续如需可补 Redis 分布式锁）
- **不修改**现有 GroupRatio 保存接口的语义（保存 GroupRatio JSON 仍只更新 GroupRatio 本身，不做级联——避免误触发，级联必须经过显式的 rename 接口）
- **不重构**底层"分组按 name 关联"的设计（不改成"按 id 关联"，那是更大的重构，不在本期范围）

---

## 3. 方案对比

### 3.1 方案 A：后端 diff `GroupRatio` JSON 推断改名（已否决）

每次保存 `GroupRatio` 时，后端对比新旧 JSON 找出 `{deleted_keys, added_keys}`，推断出 old→new 映射后做级联。

**否决原因**：
- 同时增删多个 key 时，无法确定 `{删除:[a,b], 新增:[c,d]}` 是 a→c+b→d、a→d+b→c、还是 a/b 删除+c/d 新增。歧义无法消除
- "粘贴一段 JSON 全量替换"是常见运维操作，把它当成"全删全增"还是"两次改名"无法判断
- 推错会造成数据被错误改名，严重事故

### 3.2 方案 B：前端传 `renames` 列表（已否决）

可视化编辑器在保存 GroupRatio 时附带 `renames=[{old, new}]` 列表。

**否决原因**：
- JSON 模式无法走该路径（没有 old→new 上下文），仍要回退方案 A 或不支持
- 把"是否级联"语义混在"保存倍率配置"流程里，事务边界模糊
- 用户得不到"本次改名影响范围"的反馈

### 3.3 方案 C：独立"重命名分组"接口（采用）

新增 `POST /api/group/rename` 与配套的 `GET /api/group/rename/preview`。改名走独立路径，参数明确（`{old_name, new_name}`），事务可控，UI 上单独按钮触发。

**采用原因**：
- 语义清晰，无歧义
- 事务边界清晰：所有表 + 所有 JSON 配置在一个 DB 事务内
- UI 反馈明确：先看 preview 影响面，再确认执行
- JSON 模式自然兜底：管理员若坚持手编 JSON 文本，保存仍只更新 GroupRatio 本身（不级联）

---

## 4. 整体架构

```
┌─ 前端：可视化编辑器 ────────────────────────┐
│  default 主题: SimpleEditDialog 加 [📝 重命名] │
│  classic 主题: 行内 Input 改只读，操作列加按钮 │
│  → 弹出 RenameGroupDialog/Modal              │
│      1. 输入新名 + 前端校验                  │
│      2. GET /api/group/rename/preview        │
│      3. 渲染影响面                           │
│      4. 二次确认                             │
│      5. POST /api/group/rename               │
└────────────────────┬─────────────────────────┘
                     │
                     ▼
┌─ router/api-router.go ────────────────────────┐
│  POST /api/group/rename            (AdminAuth) │
│  GET  /api/group/rename/preview    (AdminAuth) │
└────────────────────┬─────────────────────────┘
                     ▼
┌─ controller/group.go ─────────────────────────┐
│  RenameGroup(c)        — 执行                  │
│  PreviewRenameGroup(c) — 预览                  │
└────────────────────┬─────────────────────────┘
                     ▼
┌─ service/group_rename.go (新增) ──────────────┐
│  RenameGroup(old, new, dryRun) (Result, err)   │
│  PreviewRenameGroup(old, new) (Affected, err)  │
│                                                │
│  事务内（DB.Transaction）：                     │
│   1. tokens.group       UPDATE WHERE group=?   │
│   2. users.group        UPDATE WHERE group=?   │
│   3. channels.group     SELECT + 内存替换 + UPDATE
│   4. abilities.group    UPDATE WHERE group=?   │
│   5. options 表 8 个 key 的 JSON 改写           │
│      （内存配置 ratio_setting.* 同步刷新）      │
│  事务提交后：                                    │
│   6. 主动失效 token_cache/user_cache/channel_cache
└────────────────────────────────────────────────┘
```

### 4.1 关键约束

- 整个 rename 期间持有 `groupRatioRawJSONMutex` 写锁（已存在），防止并发写 GroupRatio
- 入口仅 admin（`AdminAuth` 中间件）
- "影响预览"和"实际执行"是两个调用，避免点错按钮直接改库
- `dry_run=true` 参数让 POST 接口也能在不改库的情况下"演练"：完整跑事务后强制 ROLLBACK，仅返回 affected 计数
- `dry_run` 与 `preview` 的区别：`preview` 仅用 `SELECT COUNT` 等只读查询估算，**不开事务**；`dry_run` 开真事务、跑完整 UPDATE 后回滚，能验证 SQL 真的能跑通（包含约束/类型问题）。`preview` 给前端常规用，`dry_run` 给运维兜底验证

---

## 5. API 协议

### 5.1 影响预览

```
GET  /api/group/rename/preview?old_name={old}&new_name={new}
权限: AdminAuth
```

**响应**：

```json
{
  "success": true,
  "data": {
    "old_name": "1-3-CC专属",
    "new_name": "1-4-CC专属",
    "validation": {
      "old_exists": true,
      "new_conflict": false,
      "is_reserved": false,
      "name_format_valid": true
    },
    "affected": {
      "tokens": 12,
      "users": 3,
      "channels": 5,
      "abilities": 18,
      "options": [
        "GroupRatio", "UserUsableGroups", "GroupGroupRatio"
      ]
    }
  }
}
```

`validation` 任一项不通过，前端禁止提交并提示原因。`affected.options` 仅列出**实际有引用旧名**的 option key（无引用的不出现）。

### 5.2 执行重命名

```
POST /api/group/rename
权限: AdminAuth
Content-Type: application/json
```

**请求**：

```json
{
  "old_name": "1-3-CC专属",
  "new_name": "1-4-CC专属",
  "dry_run": false
}
```

**响应（成功）**：

```json
{
  "success": true,
  "data": {
    "tokens": 12,
    "users": 3,
    "channels": 5,
    "abilities": 18,
    "options_updated": ["GroupRatio", "UserUsableGroups", "GroupGroupRatio"]
  }
}
```

**响应（失败）**：标准 `{success:false, message:"..."}`，HTTP 200。错误场景：

| 场景 | 提示 |
|---|---|
| `old_name` 不存在于任意一处引用 | "分组未在系统中使用" |
| `new_name` 已存在于 `GroupRatio` | "目标分组已存在" |
| `old_name ∈ {default, auto}` | "保留分组不可改名" |
| `old_name == new_name` | "未发生改名" |
| `new_name` 含 `,` / 长度超限 / 空 | "分组名格式不合法" |
| 事务失败 | "重命名失败：{db error}" |

### 5.3 校验规则

- `old_name`、`new_name` trim 后非空，长度 1-64
- `new_name` 不含 `,`（因 `channels.group` 是逗号分隔的多值）
- 保留字：`default`、`auto`
- `old_name == new_name` 直接拒绝

---

## 6. 后端数据层实现

### 6.1 新增文件

`service/group_rename.go`：

```go
package service

type RenameGroupAffected struct {
    Tokens    int      `json:"tokens"`
    Users     int      `json:"users"`
    Channels  int      `json:"channels"`
    Abilities int      `json:"abilities"`
    Options   []string `json:"options"`
}

type RenameGroupResult struct {
    Tokens         int      `json:"tokens"`
    Users          int      `json:"users"`
    Channels       int      `json:"channels"`
    Abilities      int      `json:"abilities"`
    OptionsUpdated []string `json:"options_updated"`
}

// PreviewRenameGroup 仅查询，不改库。
func PreviewRenameGroup(oldName, newName string) (*RenameGroupAffected, *Validation, error)

// RenameGroup 全量级联重命名分组。dryRun=true 时事务强制回滚。
func RenameGroup(oldName, newName string, dryRun bool) (*RenameGroupResult, error)
```

### 6.2 子函数职责

#### 6.2.1 单值字段更新

```go
// 适用 tokens.group、users.group、abilities.group
func renameSingleValueColumn(tx *gorm.DB, table, oldName, newName string) (int64, error) {
    // 用 commonGroupCol 处理 PG 与 MySQL 的列引用差异
    res := tx.Table(table).Where(commonGroupCol+" = ?", oldName).Update(commonGroupCol, newName)
    return res.RowsAffected, res.Error
}
```

#### 6.2.2 多值字段更新（channels.group）

`channels.group` 形如 `"default,vip,svip"`。**不可用 SQL `REPLACE` 函数**——`default` 替换 `def` 会变成 `aultivip`。

```go
func renameChannelGroup(tx *gorm.DB, oldName, newName string) (int64, error) {
    // 1) 先 SELECT 命中 oldName 的 channel
    var channels []Channel
    err := tx.Where(commonGroupCol+" LIKE ?", "%"+oldName+"%").Find(&channels).Error
    // 2) 内存里精确判断 + 替换
    var affected int64
    for _, ch := range channels {
        parts := strings.Split(ch.Group, ",")
        changed := false
        for i, p := range parts {
            if strings.TrimSpace(p) == oldName {
                parts[i] = newName
                changed = true
            }
        }
        if changed {
            ch.Group = strings.Join(parts, ",")
            if err := tx.Model(&Channel{}).Where("id = ?", ch.Id).Update(commonGroupCol, ch.Group).Error; err != nil {
                return affected, err
            }
            affected++
        }
    }
    return affected, nil
}
```

> `commonGroupCol` 来自 `model/main.go`，对应 PG 的 `"group"` 与 MySQL/SQLite 的 `\`group\``。

#### 6.2.3 Option JSON 更新

每个 option key 单独函数，按结构特点处理：

```go
// 简单顶层 map：GroupRatio, TopupGroupRatio, UserUsableGroups, ModelRequestRateLimitGroup
func renameTopLevelKey(rawJSON string, oldName, newName string) (newJSON string, changed bool, err error)

// 嵌套二层 map：GroupGroupRatio (外层key+内层key都改), TagUsableGroups
func renameNestedKey(rawJSON string, oldName, newName string) (newJSON string, changed bool, err error)

// 嵌套二层带前缀剥离：GroupSpecialUsableGroup（内层 key 形如 "+:premium"、"-:default"，需剥离前缀后比较）
func renameSpecialUsableKey(rawJSON string, oldName, newName string) (newJSON string, changed bool, err error)

// 字符串数组：AutoGroups
func renameInArray(rawJSON string, oldName, newName string) (newJSON string, changed bool, err error)
```

**关键约束：保 GroupRatio 顶层 key 顺序**——前端 `GetGroupRatioOrderedKeys()` 依赖原始 JSON 字符串的 key 顺序，不能用普通 `map` marshal。实现策略：

1. 用 `json.Decoder` 流式解析原 JSON，**逐个 token 重写** key 与 value
2. 命中 oldName 时输出 newName，其他原样输出
3. 保持原始空格/换行可不强求（前端展示用 ordered keys 不依赖空白）

可参考 `setting/ratio_setting/group_ratio.go:117 extractJSONObjectKeys` 的流式解析风格。

#### 6.2.4 Option 写回

```go
func updateOptionInTx(tx *gorm.DB, key string, newJSON string) error {
    return tx.Model(&Option{}).Where("key = ?", key).Update("value", newJSON).Error
}
```

事务提交后再调用 `ratio_setting.UpdateGroupRatioByJSONString` 等函数刷新内存配置（这些函数有自己的锁，不能在事务里调用避免锁顺序问题）。

### 6.3 事务编排

```go
func RenameGroup(oldName, newName string, dryRun bool) (*RenameGroupResult, error) {
    if err := validateRename(oldName, newName); err != nil {
        return nil, err
    }

    groupRatioRawJSONMutex.Lock()
    defer groupRatioRawJSONMutex.Unlock()

    var result RenameGroupResult
    var optionPatches []optionPatch  // 事务里收集要回写内存的 patch

    txErr := DB.Transaction(func(tx *gorm.DB) error {
        n1, err := renameSingleValueColumn(tx, "tokens", oldName, newName)
        if err != nil { return err }
        result.Tokens = int(n1)

        n2, err := renameSingleValueColumn(tx, "users", oldName, newName)
        if err != nil { return err }
        result.Users = int(n2)

        n3, err := renameChannelGroup(tx, oldName, newName)
        if err != nil { return err }
        result.Channels = int(n3)

        n4, err := renameSingleValueColumn(tx, "abilities", oldName, newName)
        if err != nil { return err }
        result.Abilities = int(n4)

        opts, patches, err := renameOptionGroups(tx, oldName, newName)
        if err != nil { return err }
        result.OptionsUpdated = opts
        optionPatches = patches

        if dryRun {
            return errDryRunRollback
        }
        return nil
    })

    if txErr != nil && !errors.Is(txErr, errDryRunRollback) {
        return nil, txErr
    }

    if !dryRun {
        applyOptionPatchesInMemory(optionPatches)  // 调用 ratio_setting.UpdateGroupRatioByJSONString 等
        invalidateGroupCaches(oldName, newName)
    }

    return &result, nil
}
```

### 6.4 缓存失效顺序

```go
func invalidateGroupCaches(oldName, newName string) {
    // 1. 内存配置已通过 applyOptionPatchesInMemory 同步刷新（group_ratio map 已是最新）
    // 2. 失效 token_cache：调用项目已有的 model.InvalidateAllTokenCache（如不存在则新增）
    //    实现方式：SCAN 匹配 "token:*" 前缀的 key 后批量 DEL；或直接维护一个版本号让旧缓存失效
    model.InvalidateTokenCacheByGroup(oldName, newName)
    // 3. 失效 user group cache（同上模式）
    model.InvalidateUserGroupCacheByGroup(oldName, newName)
    // 4. 重建 channel cache
    model.InitChannelCache()
}
```

> 缓存清理失败只记日志、不阻塞主流程。重启后自愈。
> 实现细节：项目里 `common/redis.go` 已有 SCAN 工具或可参考 `model/token_cache.go` 现有失效函数；具体复用哪个由实施时确定，不影响接口契约。

### 6.5 跨数据库兼容性

按 `CLAUDE.md` Rule 2：
- 所有 SQL 走 GORM 抽象（`tx.Where`、`tx.Update`），列名用 `commonGroupCol` 自动适配 PG/MySQL/SQLite 的引用语法
- 不使用 `JSONB`/`STRING_AGG`/`GROUP_CONCAT` 等数据库特有函数
- channels.group 的 SELECT-update 模式在三库下均工作（不依赖 `REPLACE` 函数）

---

## 7. 前端实现

### 7.1 default 主题（React 19 + Base UI）

**修改**：`web/default/src/features/system-settings/models/group-ratio-visual-editor.tsx`

`SimpleEditDialog`（编辑某行的弹窗）增加 `📝 重命名` 次级按钮，点击打开新组件 `RenameGroupDialog`。

**新增**：`web/default/src/features/system-settings/models/rename-group-dialog.tsx`

```typescript
type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  originalName: string
  onSuccess: () => void  // 成功后通知 invalidateQueries
}

export function RenameGroupDialog({ open, onOpenChange, originalName, onSuccess }: Props) {
  const [newName, setNewName] = useState('')
  const [preview, setPreview] = useState<RenameAffected | null>(null)

  const previewMutation = useMutation({ mutationFn: previewRenameGroup })
  const renameMutation = useMutation({ mutationFn: renameGroup })

  // ...UI
}
```

**API 调用层**：`web/default/src/features/system-settings/models/api.ts` 增加：

```typescript
export async function previewRenameGroup(input: { old_name: string; new_name: string })
export async function renameGroup(input: { old_name: string; new_name: string; dry_run?: boolean })
```

### 7.2 classic 主题（React 18 + Semi UI）

**修改**：`web/classic/src/pages/Setting/Ratio/components/GroupTable.jsx`

- 行内 name `Input` 改为 **`disabled`**（只读），并在下方加提示文字 `t('Use the rename button to rename a group with cascading updates')`
- 操作列在 `IconDelete` 旁加一个 `IconEdit` 图标按钮（重命名）
- 点击打开新组件 `RenameGroupModal`

**新增**：`web/classic/src/pages/Setting/Ratio/components/RenameGroupModal.jsx`

UI 行为与 default 主题完全一致：原名展示 + 新名输入 + 预览影响 + 二次确认。

### 7.3 i18n

新增以下 i18n key（en + zh + 其他已存在语言保持英文兜底）：

```
"Rename group"
"Rename group with cascade"
"Original group name"
"New group name"
"Preview impact"
"Confirm rename"
"Rename succeeded"
"Affected tokens: {{count}}"
"Affected users: {{count}}"
"Affected channels: {{count}}"
"Affected abilities: {{count}}"
"Affected options: {{names}}"
"Cannot rename reserved group"
"Target group already exists"
"Group name cannot contain comma"
"Use the rename button to rename a group with cascading updates"
```

### 7.4 前端校验

- 新名 trim 后非空
- 长度 1-64
- 不含 `,`
- 不等于 `default`、`auto`
- 不等于原名
- 必须先点击"预览影响"成功后才能点击"确认重命名"

---

## 8. 测试与质量

### 8.1 后端单测（PG 集成）

走 PG Docker 容器（按 CLAUDE.md `local-docker-postgres-debug` 约定），文件 `service/group_rename_test.go`：

| 用例 | 验证 |
|---|---|
| `TestRenameGroup_HappyPath` | 4 张表 + 全部相关 option 全部更新；返回的 affected counts 准确；事务后内存配置已刷新 |
| `TestRenameGroup_NewNameConflict` | 新名已存在 → 返回错误，DB 无变化 |
| `TestRenameGroup_OldNameNotExist` | 旧名无任何引用 → 错误，DB 无变化 |
| `TestRenameGroup_ReservedName` | `default` / `auto` 改名 → 拒绝 |
| `TestRenameGroup_SameName` | old == new → success:false，DB 无变化 |
| `TestRenameGroup_InvalidName` | 含 `,` / 过长 / 空 → 拒绝 |
| `TestRenameGroup_DryRun` | `dry_run=true` 返回 affected 但 DB 完全无变化（事务回滚） |
| `TestRenameGroup_ChannelMultiValue` | `channels.group = "default,vip,svip"` rename `vip`→`pro` 后变 `"default,pro,svip"`；rename `def` 不会误伤 `default` |
| `TestRenameGroup_OptionKeyOrder` | rename 后 `GroupRatio` 的 key 顺序保持原始位置 |
| `TestRenameGroup_NestedOption` | `GroupGroupRatio` 外层和内层 key 都正确替换；`GroupSpecialUsableGroup` 的 `+:`/`-:` 前缀不破坏 |
| `TestRenameGroup_TransactionRollback` | mock DB 在某一步返回 error，事务回滚，所有表无变化 |

### 8.2 controller 测试

`controller/group_rename_test.go`：

- 鉴权：非 admin 调用返回 403
- 入参 JSON 解析错误 → success:false
- preview 与 rename 行为一致

### 8.3 兜底 SQLite 验证

保留一条 SQLite happy path 用例，自证 GORM 抽象在 SQLite 也能跑（按项目 Rule 2 三库都要支持）。

### 8.4 前端测试

- default 主题：Vitest + React Testing Library 测 `RenameGroupDialog` 状态机（preview 未触发不能确认；预览失败不能确认；成功后调用 `onSuccess`）
- classic 主题：手工验证（项目惯例）

### 8.5 集成手工验证步骤

1. 启动 dev：`bun run dev`（前端）+ `go run main.go`（后端，连 PG）
2. 准备数据：建分组 `1-3-CC专属`，关联 1 个用户、1 个令牌、1 个渠道
3. 在 default UI 点 重命名 → 输入 `1-4-CC专属` → 预览影响 → 确认
4. 验证 4 张表 + 全部 option 已更新
5. 立即发起一次聊天请求，确认在线调用正常
6. classic 主题重复 3-5 步

### 8.6 质量门

- `go vet ./service/... ./controller/...`
- `go test ./service/... ./controller/...`
- 前端 default：`bun run typecheck` + `bun run lint`
- 前端 classic：`bun run typecheck`

---

## 9. 发布与风险

### 9.1 改动文件清单

**新增**：
- `service/group_rename.go`
- `service/group_rename_test.go`
- `controller/group_rename_test.go`
- `web/default/src/features/system-settings/models/rename-group-dialog.tsx`
- `web/classic/src/pages/Setting/Ratio/components/RenameGroupModal.jsx`
- `docs/superpowers/specs/2026-05-15-group-rename-cascade-design.md`（本文）

**修改**：
- `controller/group.go` — 加 `RenameGroup` 与 `PreviewRenameGroup` handler
- `router/api-router.go` — 注册 2 个新路由
- `web/default/src/features/system-settings/models/group-ratio-visual-editor.tsx` — `SimpleEditDialog` 加重命名按钮
- `web/default/src/features/system-settings/models/api.ts` — 加 API 调用函数
- `web/default/src/i18n/locales/{en,zh}.json`
- `web/classic/src/pages/Setting/Ratio/components/GroupTable.jsx` — Input 改只读 + 操作列加按钮
- `web/classic/src/i18n/locales/{en,zh,...}.json`

### 9.2 数据库迁移

**无**。本改动不动表结构。

### 9.3 兼容性

- 后端：新增 2 个路由，不影响现有接口；GroupRatio 保存接口语义不变
- 前端：classic 行内 Input 改只读是有意的破坏性 UI 变化（防止误操作触发非级联改名）
- 数据：无 schema 变化

### 9.4 回滚方案

新增功能性接口 + UI 增强，无 schema 变更。回滚 = `git revert` + 重新部署，无数据修复成本。

### 9.5 风险

| 风险 | 概率 | 后果 | 缓解 |
|---|---|---|---|
| classic 用户习惯行内改名 | 中 | UI 体验变化 | Input 旁加 tooltip 解释；指向新按钮 |
| 大量 token/channel 导致事务长 | 低 | SQLite 写阻塞 | 加事务超时；MySQL/PG 不受影响 |
| Option JSON 解析失败（旧脏数据） | 低 | rename 整体失败回滚 | 单个 option 解析失败时跳过并记日志，不阻塞整体；返回 `options_updated` 列表反映实际更新 |
| 缓存清理失败 | 低 | 短期倍率不准 | 仅记日志；重启自愈 |
| 多实例并发改同一分组 | 极低 | 数据混乱 | 进程内 RWMutex；多实例本期不解决 |
| 改名期间在线调用 | 极低 | 缓存切换瞬间倍率告警日志 | 缓存失效顺序：先 group_ratio 内存 map → 再 token/user/channel 缓存；MVCC 读写分离不阻塞调用 |

### 9.6 改名期间在线调用影响（已分析）

| 数据库 | 锁粒度 | 影响 |
|---|---|---|
| MySQL InnoDB | 行锁（基于 group 索引） | 仅锁 `group=旧名` 行；SELECT MVCC 不阻塞 |
| PostgreSQL | 行锁（MVCC） | 同上 |
| SQLite | 库级写锁（WAL 模式下读不阻塞） | 事务期间其他写操作排队（如计费 UpdateUsedQuota），通常 ≤ 100ms |

在线调用 99% 走缓存路径（token_cache / channel_cache / group_ratio map），不与事务竞争行锁。**不强制低峰期操作**，但低峰期更稳。

### 9.7 后续优化项（不在本期）

- 多实例分布式锁（如有需求）
- 改名审计日志（记录谁在何时把哪个分组改成什么名字）
- 批量改名（一次改多个）
