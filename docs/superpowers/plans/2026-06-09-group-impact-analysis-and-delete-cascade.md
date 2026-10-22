# 分组失效影响分析与删除级联（一期）

状态：一期已实现，待测试环境验证（分支 `feat/group-delete-cascade-impact`）
范围：仅旧版 UI（`web/classic`）+ 后端
关联问题：系统分组被删除后，令牌侧残留分组导致编辑令牌报 `无权将令牌分配到分组 X`

---

## 1. 问题陈述

旧版 UI「系统设置 → 分组与模型定价设置 → 分组相关设置 → 可视化编辑」的「分组管理」表格中，删除一行分组或取消勾选「用户可选」，仅在前端本地改 rows，再经 `serializeGroupTable` 把 `GroupRatio` / `UserUsableGroups` 两个 option 整体覆盖回写（`PUT /api/option/`）。后端 `controller/option.go:227` 的 `GroupRatio` 分支只做 `CheckGroupRatio`（校验倍率非负），**无 diff、无级联、无预警**。

`tokens.group` / `tokens.groups` 中的残留分组名无人清理，后续撞上写侧校验即报错。

同一张表格的**重命名**已有完整级联（`service/group_rename.go`：事务内改 tokens / users / channels / abilities / 8 个 option key，带 preview 预览），删除与取消勾选没有对应实现。

### 1.1 报错出口

| 出口 | 位置 | 表现 |
|---|---|---|
| 可用分组弹窗 | `AvailableGroupsModal.jsx` | `ordered` 初值直接取 `token.groups` 原始值，死分组仍在列表（名字退化为 raw key、无倍率 tag），点确定即报错 |
| 普通编辑弹窗 | `EditTokenModal.jsx:325` | `passthroughRef` 原样透传 `groups` 回写，改名称/备注也会命中同一校验 |
| relay 运行时 | `middleware/auth.go:430` | 删除 → `分组 X 已被弃用`（`:439` `ContainsGroupRatio` 分支）；取消勾选 → `无权访问 X 分组`（`:433` `GetUserUsableGroups` 分支） |

写侧校验点：`controller/token.go:243`（Add）/ `:354`（Update）/ `:679`（UpdateAdmin），均经 `validateTokenGroups` → `service.GetUserUsableGroups`。

### 1.2 两个 map 的分工

- `GroupRatio` —— 分组存在性 + 计费倍率，**全集**。表格「倍率」列写它。
- `UserUsableGroups` —— 其中哪些对用户开放自选，值为描述文案，**子集**。表格「用户可选」checkbox 与「描述」列写它（`GroupTable.jsx:48` `serializeGroupTable`：仅 `row.selectable` 为真才写入）。

因此取消勾选 = 从子集移除、全集保留；删除 = 两者同时移除。

### 1.3 「无分组」是合法态，不是故障

已验证，级联置空后令牌退化成的状态与新建令牌一致：

- `EditTokenModal.jsx:94` `getInitValues` 中 `group: ''`，新建令牌默认无分组
- `auth.go:430` 为 `if tokenGroup != ""` 才校验，空值直接跳过，`usingGroup` 保持用户自身分组
- `channel_select.go:129` 多分组分支要求 `len(param.TokenGroups) > 0`，空则回落常规单组路由
- `TokensColumnDefs.jsx:56` `isAvailableGroupsUnset` 专门为这批令牌渲染 danger 三角与「请设置可用分组」tooltip

**结论：级联置空后不禁用令牌**。preview 把数字摆明，管理员仍按确认即为知情决定。

### 1.4 首位失效的放大效应

`auth.go:430` 取 `tokenGroup := token.Group`（单值列），而 `NormalizeGroups` 保证 `groups[0] == group`。

- `groups = ["X","A"]`，X 失效 → auth 中间件直接 403，**走不到** `channel_select` 多分组降级逻辑，A 组完好却用不上
- `groups = ["A","X"]`，X 失效 → auth 放行，`buildTokenGroupCandidates` 静默剔除 X，令牌正常工作

同一令牌、同一失效分组，拖拽顺序不同，一个全挂一个无感。这是删除必须级联（摘项后 `NormalizeGroups` 自动把 A 顶到首位）、取消勾选必须单独标注首位失效令牌的原因。

### 1.5 rename preview 现存统计缺口

`PreviewRenameGroup`（`group_rename.go:397`）只查 `tokens.group` 单值列：

```go
model.DB.Table("tokens").Where(groupCol+" = ?", oldName).Count(&n)
```

而 execute 是 `renameTokenGroups`（扫 `groups` JSON 数组）+ `renameSingleValueColumn` 相加（`:259-263`）。偏差：

- `groups=["A","X"]` 非首位命中 → preview 数不到，execute 会改
- 首位命中（`group` 与 `groups[0]` 同值）→ 两个函数各计一次，**重复计数**

受影响人群恰是多分组令牌，即本问题的核心人群。一期顺带修成单源。

---

## 2. 入口清点

判定标准：能让一个已绑定的分组对某些令牌失效。

| # | 入口 | 位置 | 可逆 | 豁免 | 一期 |
|---|---|---|---|---|---|
| 1 | 删除分组 | 分组管理 · 垃圾桶 | 否 | 无 | ✅ |
| 2 | 取消勾选「用户可选」 | 分组管理 · checkbox | 是 | 有（见下） | ✅ |
| 3 | 重命名分组 | 分组管理 · 铅笔 | 是 | 无 | ✅ 仅修 preview 口径 |
| 4 | 标签可用分组删规则 | `TagUsableGroupRules.jsx` | 是 | 无 | 二期 |
| 5 | 分组特殊可用分组删/改规则 | `GroupSpecialUsableRules.jsx` | 是 | 无 | 二期 |
| 6 | 用户管理改用户 group / tag | `controller/user.go:635` | 是 | 无 | 二期 |

入口 2 的豁免来源（`service/group.go` 求值顺序）：

1. `:19-22` tag 模式 —— 用户有 tag 且 `TagUsableGroups` 有配置，或系统配了 `default` 标签，直接 return 该列表，`UserUsableGroups` 完全不参与
2. `:35-38` `GroupSpecialUsableGroup` 的 `+:X` 规则可把分组塞回
3. `:46-48` 无条件把用户自身所属分组加入可用列表，故 `users.group == X` 的用户不受影响

因此取消勾选**不能按「令牌绑了该分组」直接计数**，须按令牌所有者逐个求值。删除可简单计数（`ContainsGroupRatio` 对所有人一视同仁）。

### 2.1 已确认不在范围

- 自动分组列表（`AutoGroupList.jsx`）—— 仅影响 `group == "auto"` 令牌的选组顺序，不影响绑定合法性
- 分组特殊倍率（`GroupGroupRatioRules.jsx`）—— 仅改倍率数值，不改可用性

---

## 3. 设计

六个入口最终都收敛到同一判断：**对用户 U，分组 X 现在还可用吗** = `GetUserUsableGroups(U.group, U.tag)[X]` && `ContainsGroupRatio(X)`。故不做六套预警，抽一个共用影响分析服务，各入口按自己的「假设变更」调用。

### 3.1 新增 `service/group_impact.go`

```go
// GroupImpactKind 描述假设变更的类型
type GroupImpactKind string

const (
    // 从 GroupRatio + UserUsableGroups 同时移除（不可逆），对全体用户生效
    GroupImpactDelete GroupImpactKind = "delete"
    // 仅从 UserUsableGroups 移除（可逆），按所有者逐个求值
    GroupImpactUnselect GroupImpactKind = "unselect"
)

// GroupImpactToken 单个受影响令牌的摘要（用于前端展开列表）
type GroupImpactToken struct {
    Id       int    `json:"id"`
    Name     string `json:"name"`
    UserId   int    `json:"user_id"`
    Username string `json:"username"`
    Bucket   string `json:"bucket"`
}

// GroupImpact 影响分析结果
type GroupImpact struct {
    GroupName string `json:"group_name"`
    Kind      GroupImpactKind `json:"kind"`

    Tokens      int `json:"tokens"`        // 受影响令牌总数（去重后）
    TokensRemainOthers int `json:"tokens_remain_others"` // 移除后仍有其他分组
    TokensBecomeEmpty  int `json:"tokens_become_empty"`  // delete：移除后无分组
    TokensHeadBroken   int `json:"tokens_head_broken"`   // unselect：首位失效，令牌完全不可用

    Users   int      `json:"users"`   // users.group == X
    Options []string `json:"options"` // 将被改写的 option key

    // 需要管理员逐条确认的令牌（BecomeEmpty / HeadBroken 两类），上限 200 条
    Critical []GroupImpactToken `json:"critical"`
    CriticalTruncated bool `json:"critical_truncated"`
}

func AnalyzeGroupImpact(groupName string, kind GroupImpactKind) (*GroupImpact, error)
```

**分桶语义**（后果不同，文案必须区分）：

| kind | bucket | 后果 |
|---|---|---|
| delete | `remain_others` | 继续可用，少一个降级目标 |
| delete | `become_empty` | 变为无分组态，**跟随所属用户的默认分组计费** |
| unselect | `remain_others` | 该分组被 `buildTokenGroupCandidates` 静默跳过，仅失去一个降级目标 |
| unselect | `head_broken` | `token.group` 即该分组 → auth 403，**令牌完全不可用** |

unselect 不存在 `become_empty`：无级联，`groups` 原样保留；且 `groups[0]`（即 `token.group`）若未失效则必然可用，候选集不会空。

**扫描策略（单源，供 delete / unselect / rename preview 共用）**：

```
WHERE group = X OR groups LIKE '%X%'
→ 按 id 游标分页（参考 model/main.go:685，Offset 会因行序变化漏行）
→ 内存内精确匹配：group == X 或 GetGroupsList() 含 X
→ 按 token.id 去重（修 1.5 的重复计数）
```

LIKE 仅作粗筛，必须内存精确比对 —— 分组名可能互为前缀（`A-测试` / `A-测试2`），参考 `renameTokenGroups:165` 的既有注释。

**unselect 的逐所有者求值**：按 `distinct user_id` 批量取 users 的 group/tag，以 `(userGroup, userTag)` 为键缓存求值结果，避免 N 次 `GetUserUsableGroups`。

### 3.2 `service/group.go` 小重构（避免逻辑复制）

unselect 需要模拟「X 从 `UserUsableGroups` 移除后」的可用性，但不能真改全局内存配置。抽出可注入 base 的内部函数：

```go
// 原 GetUserUsableGroups 退化为 thin wrapper
func GetUserUsableGroups(userGroup string, userTag ...string) map[string]string {
    return getUserUsableGroupsFrom(setting.GetUserUsableGroupsCopy(), userGroup, userTag...)
}

func getUserUsableGroupsFrom(base map[string]string, userGroup string, userTag ...string) map[string]string
```

模拟时传入「已删掉 X 的 base 副本」。**不复制 tag / special / 自身分组三段判断逻辑**，否则必然与 `group.go` 漂移 —— 这正是 1.5 那个缺口的成因。

行为保持完全一致，`GetUserUsableGroups` 的现有调用方零改动。

### 3.3 新增 `service/group_delete.go`

对称 `group_rename.go`，但删除是**有损**操作，每张表须单独定兜底策略：

| 表 / 字段 | 处理 |
|---|---|
| `tokens.groups`（JSON 数组） | 摘掉该项，重新 Marshal 后 `NormalizeGroups()` 重建不变式（首位自动顶替） |
| `tokens.group`（单值） | 由 `NormalizeGroups` 收敛；无剩余分组则置空（规则 4） |
| `users.group`（单值） | 回落 `default`（无「剩余首位」可退） |
| `channels.group` / `abilities.group` | **不动**，见 3.4 |
| 8 个 option key | 删键，复用 rename 的 rewriter 表结构改写为 delete 语义 |

写 tokens 用 `map[string]any` 而非结构体 —— 归一化可能产出空串，结构体形式的 `Updates` 会跳过零值（同 `model/main.go:700` 既有注释）。

option 删除语义（对应 `optionKeyRewriters()` 的 8 个 key）：

- 顶层键删除：`GroupRatio`、`TopupGroupRatio`、`UserUsableGroups`、`ModelRequestRateLimitGroup`
- 嵌套删除：`GroupGroupRatio`、`TagUsableGroups` —— X 既可能是外层键（用户分组）也可能是内层键，**两侧都删**
- 数组移除：`AutoGroups`
- 特殊键删除：`group_ratio_setting.group_special_usable_group` —— 外层为用户分组，内层键形如 `+:X` / `-:X` / `X`，三种前缀全删

事务结构、`dryRun` 回滚哨兵、提交后内存回写（`applyOptionPatchesInMemory`）、缓存失效（`invalidateGroupCaches`）全部复用 rename 的既有模式。保留分组守卫沿用 `reservedGroupNames`（`default` / `auto`）。

### 3.4 channels / abilities 不动（刻意决定）

分组从 `GroupRatio` 消失后，`auth.go:439` 的 `ContainsGroupRatio` 即拦掉全部流量，渠道上残留的组名是死重量而非故障源。若真摘掉，管理员想恢复须逐个渠道手点回去；留着则重建同名分组即全部复活。

### 3.5 接口

```
GET  /api/group/impact?group_name=X&kind=delete|unselect   → *GroupImpact
GET  /api/group/delete/preview?group_name=X                → *GroupImpact（kind=delete 的别名，便于与 rename 对称）
POST /api/group/delete  {group_name, dry_run?}             → *GroupDeleteResult
```

注册在 `router/api-router.go:350` 既有 `groupRoute`（已挂 `middleware.AdminAuth()`）。

**级联不挂在 `PUT /api/option/` 的 `GroupRatio` 分支做 key diff** —— 「手动编辑」tab 允许整段粘贴 JSON，一个笔误会连带清空一批令牌的分组绑定，风险不可接受。必须是显式删除接口 + 带受影响条数的二次确认。

### 3.6 前端（`web/classic`）

**删除按钮**（`GroupTable.jsx:239` Popconfirm）→ 改为打开 `DeleteGroupModal`，流程对齐 `RenameGroupModal`：预览影响 → 展示分桶 → 二次确认 → `POST /api/group/delete` → `props.refresh()`。不再只改本地 rows。

**取消勾选**（`GroupTable.jsx:178` checkbox）→ 勾掉时先拉 `kind=unselect` 的影响分析，有受影响令牌则弹确认框（重点标注 `head_broken` 那批）。确认后仅改本地状态，仍随页面「保存」按钮统一提交。**只预警不级联** —— 取消勾选可逆，级联清掉 `tokens.groups` 会把可逆操作变成不可逆，管理员想勾回来时绑定已消失。

**保留分组守卫**：`GroupTable.jsx:217` 的 `reserved` 当前只 disable 了改名按钮，下方 Popconfirm 删除按钮无判断，现可直接删掉 `default`。前端补 disabled + tooltip，后端同时守卫。

**弹窗文案**（delete）：

```
删除分组「X」

受影响令牌 12 个
  ├ 移除后仍有其他分组      9 个
  └ 移除后无分组            3 个  [展开]
      这些令牌将跟随所属用户的默认分组计费
受影响用户 2 个 —— 分组将回落 default
受影响配置项 GroupRatio, UserUsableGroups, TagUsableGroups

此操作不可撤销。
```

「跟随用户默认分组计费」这句必须保留：令牌原本锁在 0.35x 特价组，置空后按用户自身分组（可能 1.0x）计费。不是加阻拦，是管理员做判断所必需的信息。

**已知限制**（沿用 rename 既有行为，不在本期解决）：删除成功后 `props.refresh()` 会从服务端重载 options，表格内未保存的本地编辑（倍率、描述）将丢失。

### 3.7 rename preview 口径修正

`PreviewRenameGroup` 的 tokens 统计改为调用 3.1 的共用扫描函数，与 execute 同源。execute 侧 `result.Tokens = n1 + nTokenGroups` 的相加去掉，改为取共用扫描的去重计数。

---

## 4. 任务拆解

| # | 文件 | 内容 |
|---|---|---|
| 1 | `service/group.go` | 抽出 `getUserUsableGroupsFrom(base, userGroup, userTag...)`，`GetUserUsableGroups` 降为 wrapper |
| 2 | `service/group_impact.go` | 新增：共用扫描（游标分页 + 内存精确匹配 + id 去重）、分桶、按所有者求值并缓存 |
| 3 | `service/group_delete_options.go` | 新增：8 个 option key 的 delete rewriter（顶层/嵌套双侧/数组/特殊前缀） |
| 4 | `service/group_delete.go` | 新增：事务级联 tokens + users + options，dryRun 回滚，内存回写，缓存失效，保留分组守卫 |
| 5 | `service/group_rename.go` | preview tokens 统计改调共用扫描；execute 去掉重复相加 |
| 6 | `controller/group.go` | 新增 `GetGroupImpact` / `PreviewDeleteGroup` / `DeleteGroup` |
| 7 | `router/api-router.go` | 注册 3 条路由到既有 `groupRoute` |
| 8 | `web/classic/.../DeleteGroupModal.jsx` | 新增：预览 + 分桶展示 + critical 列表展开 + 二次确认 |
| 9 | `web/classic/.../GroupTable.jsx` | 删除按钮改走弹窗；checkbox 勾掉时预警；`default`/`auto` 删除守卫 |
| 10 | i18n | `i18n/`（en/zh）+ `web/classic/src/i18n/locales/*.json` 新增文案 |
| 11 | `CHANGELOG.md` | 行为变更记录 |

---

## 5. 测试

遵循 AGENTS.md「Backend test quality」：`require` 用于 setup/致命断言，`assert` 用于取值校验；确定性表驱动，显式输入与精确预期。

| 测试 | 锁定的契约 |
|---|---|
| `group_impact_test.go` 分桶 | delete 的 `remain_others` / `become_empty`；unselect 的 `remain_others` / `head_broken`。含 `groups=["X","A"]` 与 `["A","X"]` 两种顺序 |
| `group_impact_test.go` 去重 | `group == X` 且 `groups[0] == X` 的令牌只计一次（回归 1.5 重复计数） |
| `group_impact_test.go` 前缀 | `A-测试` 与 `A-测试2` 共存时不误伤（LIKE 粗筛 + 精确匹配） |
| `group_impact_test.go` 豁免 | unselect 下 tag 模式用户 / `+:X` 规则用户 / `users.group == X` 用户均不计入 |
| `group_delete_test.go` 不变式 | 级联后 `groups[0] == group`；唯一分组被删则双列置空（`NormalizeGroups` 规则 4） |
| `group_delete_test.go` 保留分组 | `default` / `auto` 被拒 |
| `group_delete_options_test.go` | 8 个 key 的删除语义，含 `GroupGroupRatio` 外层与内层双侧、`group_special_usable_group` 三种前缀 |
| `group_rename_test.go` 新增 | preview.Tokens == execute.Tokens（回归 1.5 偏差） |

跨库：按 AGENTS.md 规则 2，`tokens.groups` 用 `LIKE` 而非 PG JSONB 操作符；`group` 列经 `model.GetGroupCol()` 拼接（PG 保留字）；`users.group` 回落用 GORM `Updates`。

验证方式：`go build ./... && go test ./service/... ./controller/...`。按项目 dev-specs，PG 调试经本机 docker 容器执行 SQL；当前 `docker ps` 无输出（容器未启动），届时先拉起再验证，若无法拉起将明确声明哪些跨库行为仅经 SQLite 验证。

---

## 6. 二期（记录，不在本次实施）

共用影响分析服务（3.1）落地后，二期只需各入口接入 + 对应确认弹窗，无需新的统计逻辑。

**入口 4 —— 标签可用分组删规则**（`TagUsableGroupRules.jsx`）。后果比预想重：`service/group.go:19-22` 的逻辑是 tag 有配置即**完全替换**默认列表、`UserUsableGroups` 完全不参与，故从某标签下删掉一个分组等于对该标签全部用户抽掉它，`UserUsableGroups` 里勾着也救不回来。另 `:95-100` 折叠面板标题栏的删除按钮是**整标签批量删**（`items.forEach(onRemove)`），一次点击可能干掉十几条规则。`default` 标签是兜底（`group.go:16-18`：无 tag 用户按 `default` 处理），删它影响全体无标签用户。

**入口 5 —— 分组特殊可用分组删/改规则**（`GroupSpecialUsableRules.jsx`）。删掉一条 `+:X`，原本靠它才能用 X 的用户立刻失去 X。这条正是入口 2 的豁免来源，两者组合会相互掩盖：取消勾选时因有 `+:` 规则而显示「无影响」，之后删掉该规则令牌才真正挂掉，而删规则这一步也无预警。

**入口 6 —— 用户管理改 group / tag**（`controller/user.go:635` `UpdateUser`）。改 tag 会让用户整份可用分组列表换一套（`group.go:19`）；改 group 会让原先靠 `:46-48` 兜底可用的分组失效，也会换掉 `GroupSpecialUsableGroup` 的匹配键。`UpdateUser` 当前无任何令牌分组相关校验。

**新版前端（`web/default`）**：经搜索确认当前未实现令牌多分组 / 可用分组功能，无对应改造面。待其补齐后再同步。

---

## 7. 实施记录与偏差

实际落地与 §3 设计一致，三处细化：

1. **锁改名**：`renameMutex` 改名为 `groupMutationMutex`，删除与重命名共用一把锁。
   并发的改名与删除会相互破坏级联结果，不能各持一把。
2. **扫描函数双版本**：`scanTokensReferencingGroup`（读 `model.DB`）与
   `scanTokensReferencingGroupTx`（接受 `*gorm.DB`）。后者让 `DeleteGroup` /
   `RenameGroup` 在事务内复用同一口径，`deleteGroupFromTokens` 直接基于它改写，
   保证 preview 数字与实际改写行数一致。
3. **前端新增行标记**：新增 `_isNew` 字段区分「本会话新增、尚未保存」的行，
   这类行直接本地删除、取消勾选也不查后端。不能用「名字是否在 `groupRatio` prop 中」
   判断——父组件会把本组件 `onChange` 的结果回传为 prop，新增行同样出现在其中，
   判定会恒为真。`serializeGroupTable` 不读该字段，故不会污染提交内容。

未采纳：`AvailableGroupsModal.jsx` 的读侧兜底（`ordered` 初值按 `groupOptions` 过滤）。
按「不考虑存量数据」的前提，级联落地后弹窗不会再出现死分组。若后续发现有直接改库等
旁路写入途径，再补这层防御。

### 验证状态

- `go build ./...` 通过；`go vet ./service/ ./controller/` 无输出
- 新增与分组相关的 Go 测试 95 项全通过（`-run "Group|Delete|Rename|UserUsable"`）
- `web/classic` 构建通过；新增文件过 eslint 与 prettier
  （`GroupTable.jsx` 的 `missing header` 与 prettier 告警为改动前既有问题，未动）
- **未验证**：本机无 PG 容器（`docker ps` 无输出），级联的跨库行为、
  真实数据下的 preview 数字、前端两个弹窗的实际交互均待测试环境验证。
  纯函数层（option 改写、分桶判定、剩余分组计算）已有确定性表驱动测试覆盖。

### 测试环境建议验证点

1. 删一个被多分组令牌引用的分组，确认 preview 的「仍有其他分组 / 将无分组」数字与实际一致
2. 删 `groups=["X","A"]`（X 为首位）的令牌所属分组，确认 A 顶替首位且令牌仍可正常调用
3. 删唯一分组的令牌，确认退化为无分组态、列表页亮起「请设置可用分组」告警三角
4. 取消勾选某分组，确认预览区分了主分组失效的令牌，且重新勾选可恢复
5. 确认 `default` / `auto` 的删除按钮为禁用态
6. 确认删除后「分组特殊可用分组」里该分组的 `+:` / `-:` 规则一并消失（否则分组会复活）
7. 重命名预览的受影响令牌数现在应覆盖 `groups` 数组里非首位命中的令牌
