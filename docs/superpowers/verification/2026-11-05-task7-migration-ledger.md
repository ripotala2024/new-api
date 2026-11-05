# Task 7 功能迁移台账（classic → web/src 新版 UI）

合流 commit `aab414854` 已删除 `web/classic`。本台账逐项记录 Task 7 三项迁移的
**契约核对 → 实现 → 验收**，每条标注「已迁移 / 上游已覆盖 / 确认废弃 / 待决」。

> **本台账是 Task 7 的进度来源。** 计划文件
> `docs/superpowers/plans/2026-11-04-upstream-sync-classic-removal.md` 里的复选框
> 从未勾选过，已失效，不要据此判断进度。
>
> 当前：第 1 项令牌部门已完成（`064787c1b`），第 2 项 FRT 周迁移已完成（`1e6bfa7ce`），
> 第 3 项分组影响预警 + 标签重命名已完成（未提交）。
> **Task 7 剩余：计划要求的批量核对（见文末），以及三项均未做的真实浏览器验收。**

参照码来源：`web/src/components/table/token-groups/*.jsx`（8 个 Semi Design 文件，
运行时死代码但保留未删，Task 7 完成前不得删除）；更早版本可从 `1fec5ea9b` 取。

---

## 第 1 项：令牌部门 / 号池

### 后端契约（已核对，`controller/token_dept.go` + `model/token_dept.go`）

| 方法 | 路径 | handler | 鉴权 | 说明 |
|---|---|---|---|---|
| GET | `/api/token-dept/` | `GetTokenDepts` | UserAuth | 分页，item 带 `token_count` |
| POST | `/api/token-dept/` | `CreateTokenDept` | UserAuth | 名称必填、≤100、同用户查重 |
| PUT | `/api/token-dept/` | `UpdateTokenDept` | UserAuth | body 带 `id`；缩额度校验见下 |
| DELETE | `/api/token-dept/:id` | `DeleteTokenDept` | UserAuth | 软删，令牌转无部门 |
| GET | `/api/token-dept/:id/tokens` | `GetTokenDeptTokens` | UserAuth | 返回脱敏令牌数组 |
| PUT | `/api/token-dept/:id/tokens` | `UpdateTokenDeptTokens` | UserAuth | body `{token_ids:[]}`，全量覆盖 |
| GET | `/api/token-dept/:id/diagnose` | `DiagnoseTokenDept` | UserAuth | 单部门诊断 |
| GET | `/api/token-dept/diagnose-all` | `DiagnoseAllTokenDepts` | UserAuth | 全量，上限 1000 个部门 |
| GET | `/api/token-dept/all` | `GetAllTokenDeptsAdmin` | **AdminAuth** | 全站，可选 `user_id` 过滤 |

`model.TokenDept` 字段：`id` / `user_id` / `name` / `quota_limit` / `used_quota` /
`model_limits_enabled` / `model_limits`(逗号分隔字符串) / `status`(1启用 0禁用) / `created_at`。

关键后端语义（前端必须跟随，不能自行发明）：
- `quota_limit === 0` 表示**无限额度**，不是"零额度"
- 缩减额度时后端校验新上限 ≥ 已分配令牌 `remain_quota` 之和，错误带 `Allocated` 参数
- `PUT /:id/tokens` 是**先全量 unlink 再 assign**，不是增量
- 诊断告警 8 种 type，其中 `diagnose-all` 的 `issues` 是 `"type:model1,model2"` 拼接字符串，
  而单部门 `diagnose` 的 `warnings` 是结构化 `{type, models[]}` —— 两个接口格式不同，勿混用

### 参照码审计 —— 发现 2 个缺陷，不照搬

**缺陷 A（参照码 bug，重写时修掉）**
`token-groups/modals/ManageTokensModal.jsx:37` 用 `tk.group_id` 判断令牌是否已属其他部门：
```js
disabled: tk.group_id && tk.group_id !== group.id,
```
但 `model.Token` 的 JSON 字段是 **`dept_id`**（`model/token.go:37`），
全仓没有 `json:"group_id"`，`tokenResponse`（`controller/token.go:43`）也只是嵌 `*model.Token`
加 `auto_groups`。所以 `tk.group_id` 恒为 `undefined`，**`disabled` 恒为 false** ——
该保护从未生效。新实现用 `dept_id`。

**缺陷 B（后端数据完整性，需你决定是否本轮修）**
`UpdateTokenDeptTokens`（`controller/token_dept.go:200`）把令牌从**别的部门**抢过来时，
只重算当前部门的 `used_quota`：
- `AssignTokensToDept`（`model/token_dept.go:163`）直接 `UPDATE dept_id = ?`，不管原 `dept_id`
- `RecalcTokenDeptUsedQuota(id)`（`:229`）只算本部门
- 源部门的 `used_quota` 仍包含已迁走令牌的用量 → **源部门额度被永久虚占**

缺陷 A 让这条路径更容易触发：UI 本意是禁止跨部门抢占，但保护没生效。
修 A 之后前端不再发起跨部门改派，但后端 API 仍可被直接调用，所以 A 不构成对 B 的修复。
`RecalcAllTokenDeptUsedQuotas()`（`:171`）启动时会修正，即重启可自愈 —— 这也解释了
为何该缺陷一直没被发现。

**状态：已修** —— 选 (a) 本轮一并修。`GetDeptIdsOfTokens` 在改派前捕获源部门集合，
改派后逐个 `RecalcTokenDeptUsedQuota`。见 `controller/token_dept_reassign_test.go`。

### 新发现的第 4 处缺口（原计划未列）

classic 的**令牌编辑弹窗**自带部门选择器（`EditTokenModal.jsx:638` 的 `field='dept_id'`，
配 `:277` 拉 `/api/token-dept/` 列表、`:301` 的 `ensureDeptOption` 回填已删部门名），
而新版 `web/src/features/keys/lib/api-key-form.ts` 的表单字段里**没有 `dept_id`**。

后端 `Token.Update` 白名单明确含 `dept_id`（`model/token.go:399`，注释标注"为我方"字段），
说明这是定开能力且仍在支持。

影响：即使令牌部门页做好了，用户也只能从「部门 → 批量选令牌」一个方向关联，
没法在建/改单个令牌时直接指定部门。两个方向在 classic 里都有。

**状态：已纳入本轮并实现** —— `api-key-form.ts` 已加 `dept_id` 字段，编辑抽屉已加部门
选择器（含失效部门回填）。另修了一个 base-ui 回显 bug，见下「缺陷 D」。

---

## 已确认（2026-11-05 结）

1. **缺陷 B（跨部门改派源部门额度虚占）** —— 选 (a)，本轮已修。
2. **第 4 处缺口（令牌编辑里的部门选择器）** —— 纳入本轮，已实现。

### 实现期间新增发现

**缺陷 D（部门选择器回显，本轮引入并已修）**
抽屉里的部门选择器用裸 `<SelectValue />`，而 base-ui 的 `Select.Value` 默认渲染
`value` 本身。这里 `value` 是部门 id，于是触发按钮显示 `3` 而不是 `ops`。

隔离探针确认（脱离抽屉只渲染 `Select`，`value='3'` + 选项 `3 → ops`，按钮文本为 `"3"`），
并经 `SelectValue.d.ts` 的 API 契约印证：须经 root 的 `items` 映射，或给 `Value` 传
格式化函数。仓库里另 61 处裸用都是「value 即 label」的场景，所以从未暴露。

修法：给 `SelectValue` 传格式化函数，把 id 映射回部门名，失效部门回落 `#id`。

**缺陷 E（管理员路径漏了 dept_id 保全）**
`UpdateToken` 与 `UpdateTokenAdmin` 各自解析请求体、各自决定 `DeptId`。修前者时极易
漏掉后者，后果同形：管理员只改个备注，令牌被静默踢出部门。已补
`controller/token_dept_admin_preserve_test.go` 锁定。

注意易错点：`dept_id` 的 json tag 挂在外层 `tokenRequest` 的指针字段上，**遮蔽**了内嵌
`model.Token` 的同名字段（内嵌值恒为 0）。判定必须走 `resolveDeptId(current)`，
不能直读 `request.Token.DeptId`。

---

## 进度

- [x] 后端契约核对（9 个路由 + 数据模型 + 3 条关键语义）
- [x] 参照码审计（2 缺陷 + 1 新缺口）
- [x] 实现 `web/src/features/token-depts/`（18 文件）
- [x] 路由 + 侧边栏注册（`/token-depts`，侧边栏挂「API 密钥」下）
- [x] i18n（55 个文案键 × 7 语言全覆盖）
- [x] 缺陷 A 修复（`dept_id` 替代不存在的 `group_id`）
- [x] 缺陷 B 修复（`GetDeptIdsOfTokens` + 逐个重算源部门，带 `controller/token_dept_reassign_test.go`）
- [x] 新发现缺陷 C（候选令牌 `page_size:1000` 被后端钳到 100，>100 个密钥无法分配；改为翻页到底）
- [x] 缺陷 D 修复（部门选择器回显，base-ui `Select.Value` 默认渲染 value 本身）
- [x] 缺陷 E 修复（`UpdateTokenAdmin` 同步 `dept_id` 保全语义）
- [x] 验收：build 通过、前端全量测试绿（204 文件 / 2493 用例）、后端
      `./controller/ ./model/` 全绿
- [x] **typecheck 已跑通**：绕开 `bun check -b`，直接 `npx tsc --noEmit`，干净通过
- [x] 真实浏览器验收（部分）：登录 → 列表渲染 → `dept_name` 列正确显示 → 侧栏入口，
      均通过；**编辑抽屉的下拉交互未经浏览器验证**，改以 jsdom 组件测试覆盖（7 用例，
      经变异验证），仍建议人工点一遍确认视觉与交互手感
- [x] 提交：`064787c1b`（41 文件）

### 参照码可删（本项完成后）

`web/src/components/table/token-groups/` 6 个 Semi Design `.jsx` 是令牌部门的旧实现，
已被本项取代，现在可以删。另 2 个保留的 `.jsx`（`pages/Ranking`、
`pages/Setting/Ratio/GroupRatioSettings`）仍需按计划先做覆盖核对再决定去留。

### 本轮测试的变异验证记录

所有新增测试都做了「改坏源码确认转红」：
- 删 `payload.dept_id` 回传 + 分页只取第一页 → 前端 5 用例转红
- `UpdateTokenAdmin` 改回无条件取值 → Go 报 `got dept_id=0, want 1`
- 回退裸 `SelectValue` → 抽屉 3 用例转红
- 删失效部门占位项逻辑 → 抽屉 1 用例转红

### 测试写法备忘

`fireEvent.click` **打不开也提交不了** base-ui 的 `Select`（需完整 pointer 序列），
必须用 `userEvent.click`。踩过一次，2 个用例因此假红。

## 第 2 项：FRT 周迁移 —— 已完成

### 后端契约（已核对，`controller/migration.go` + `model/migration.go`）

| 方法 | 路径 | router 位置 | 鉴权 |
|---|---|---|---|
| GET | `/api/admin/migration/frt-weeks` | `:541` | AdminAuth |
| GET | `/api/admin/migration/frt-weeks/status` | `:542` | AdminAuth |
| POST | `/api/admin/migration/frt-weeks/:weekNo/execute` | `:543` | AdminAuth |

参照码：`git show 1fec5ea9b:web/classic/src/components/settings/FrtMigrationSetting.jsx`（9.3K）。

关键后端语义（前端必须跟随，不能自行发明）：
- **列表与执行接口在非 PG 日志库时返回 HTTP 200 + `success: false`**
  （`controller/migration.go:57`），不是 HTTP 错误。前端若 `throw`，这条「本部署不支持
  迁移」的原因就会塌缩成通用报错，操作者只看到一张空表。故列表查询把它当**可渲染状态**
  处理，而非请求失败。
- **status 接口的 payload 在顶层，不在 `data` 下**（`controller/migration.go:47`）。
  与 `SystemTaskResponse` 形状不同，不可复用。
- `runningWeekNo` 空闲时为 `-1`（不是 `0`，也不是 `null`）。
- **两套状态词汇不可混用**：周状态只有 4 个值 `pending` / `partial` / `completed` /
  `no_data`（`model/migration.go:82,86,151,154,156`）；执行状态是
  `starting` / `adding_column` / ... / `completed` / `failed`。后端**不存在**
  `running` 或 `failed` 的周状态 —— 正在执行的周靠 `weekNo === runningWeekNo` 识别。
- 执行端点只用互斥锁 + PG 判断拦截，**接受任意周次**（`controller/migration.go:75-88`），
  不校验该周是否已完成。故 `partial` 周可续跑，`completed` 周重跑也幂等。
- 失败状态由后台 goroutine **保持 3 秒**供前端显示（`controller/migration.go:106`），
  之后 `runningWeekNo` 归 `-1`。前端必须在这 3 秒窗口内把 `failed` 渲染出来。

### 实现

`web/src/features/system-settings/maintenance/frt-migration-section.tsx`：按周表格
（周次 / 日期区间 / 记录数 / 状态）+ 每行执行按钮 + 整体完成进度 + 注意事项列表。
以 `Database migration` 标题注册进 `operations/section-registry.tsx`；
API 封装在 `system-settings/api.ts`，响应类型在 `system-settings/types.ts`。

### 变异验证记录

写完 12 个用例后注入 5 个似真缺陷，确认测试能转红。**3 个立刻被抓，2 个存活** ——
存活的两个才是这轮的真正收获：

| 注入的缺陷 | 首轮结果 | 处置 |
|---|---|---|
| `success:false` 改成 `throw` | 转红 | — |
| 去掉 POST 成功后的状态种子 | 转红（2 用例） | — |
| 删 `failed` 分支渲染 | 转红 | — |
| POST 被拒后不清 `startingWeekNo` | **存活** | 补用例 |
| 轮询守卫改回 `?.` 可选链 | **存活** | 补用例 |

- **「按钮卡死」为何没被抓到**：完成态 effect 会顺带把 `startingWeekNo` 清掉，
  掩盖了缺失的重置。只有 status 接口**自身失败**（query 永远没有 data、effect 跑不了）
  时才暴露。补了「status 接口挂掉时 POST 被拒」用例。
- **「无限轮询」为何没被抓到**：挂载后的首次请求一旦落地，`data` 在两种写法下都有值，
  `?.` 与显式 `data ? ... : false` 不再分歧。真正分歧在 status 接口**报错**时 ——
  `data` 恒为 `undefined`，`undefined !== -1` 为真 → 判定为"正在运行" → 每 2 秒重试，
  只要标签页开着就永不停。补了 fake timer 用例锁定。

教训与第 1 项同形：**只测 happy path 的错误分支会漏掉"错误态下的错误态"**。
两个存活缺陷都只在「依赖的查询本身失败」时才显形。

### 进度

- [x] 后端契约核对（3 路由 + 6 条关键语义，逐条读 Go 源码确认，非推测）
- [x] 实现 `frt-migration-section.tsx` + section 注册 + API/类型封装
- [x] i18n（24 个文案键 × 7 语言全覆盖）
- [x] 12 个 jsdom 用例，经 5 项变异验证（2 项存活 → 补测至全红）
- [x] 验收：`npx tsc --noEmit` 干净、`bun run build` 退出 0、前端全量测试绿
      （205 文件 / 2505 用例）
- [x] oxlint 在本项 5 个文件上退出 0

### 两处预存问题（已确认与本项无关，未改动）

1. `bun run lint` 在**干净基线**上即失败（`scripts/sync-i18n.mjs` 等文件的预存 error）。
   已用 `git stash -u` 验证基线 `exit=1`。
2. `bun run i18n:sync` 在干净检出上会重排 **zh-TW 约 5100 行**（`JSON.parse` 把
   `"360"` / `"1000"` 这类整数形 key 提到前面），并把 `footer.newapi.*` 重新转义成
   `footer.newapi.*`。同样已在基线复现。

   故本项 24 个 key 采用**文本追加**写入 7 个语言文件，保持其余字节不变：diff 为纯新增
   （7 文件 +175 行），唯一的"删除"行是上一个末尾条目补回尾逗号。zh 为真实译文，
   其余 6 语言沿用英文原串 —— 与第 1 项一致。

## 第 3 项：分组影响预警 + 标签重命名 —— 已完成

**修正 FINDING-3 的端点清单。** 原记录称缺 `/api/tag/rename{,/preview}` 前端，
且未提分组重命名其实已有前端。逐条对照已提交的树重新核验：

| 端点 | router 位置 | 前端消费方 | 结论 |
|---|---|---|---|
| GET `/api/group/rename/preview` | `:423` | `features/system-settings/models/rename-group-dialog.tsx`（231 行，preview + 执行两条 mutation，经 `rename-group-api.ts`） | **已迁移**，非缺口 |
| POST `/api/group/rename` | `:424` | 同上 | **已迁移**，非缺口 |
| GET `/api/group/impact` | `:425` | `models/group-impact-dialog.tsx`（经 `group-impact-api.ts`） | **已迁移** |
| GET `/api/group/delete/preview` | `:426` | 无 —— 见下「刻意未接入」 | **确认不接入** |
| POST `/api/group/delete` | `:427` | 同 `group-impact-dialog.tsx` | **已迁移** |
| GET `/api/tag/rename/preview` | `:434` | `models/rename-tag-dialog.tsx`（经 `rename-tag-api.ts`） | **已迁移** |
| POST `/api/tag/rename` | `:435` | 同上 | **已迁移** |

即真实缺口是「分组删除影响分析 + 标签重命名」，不是 FINDING-3 记的那个组合。

### 分组侧实现（已完成）

`group-impact-dialog.tsx` + `group-impact-api.ts`，挂在分组倍率可视化编辑器
（`group-ratio-visual-editor.tsx`）的两个既有入口上：

- **删除按钮**（原先只删本地行、不调后端）→ 已持久化的分组走影响预览 + 后端级联；
  本会话新增、尚未保存的行（`persistedName === ''`）直接本地删，不查后端
- **「用户可选」复选框**取消勾选 → 走 `kind=unselect` 预警，**确认后只改本地状态**，
  随页面保存统一提交。勾选（放宽权限）与新增行不预警
- `default` / `auto` 的删除按钮补了禁用态。后端 `validateDelete` 本就会拒，
  但不禁用的话管理员会看完影响、点确认、才吃一个报错 toast

**`/api/group/delete/preview` 刻意不接入**：它与 `/api/group/impact?kind=delete`
返回同一个 `*GroupImpact`（`controller/group.go:166` 的注释说明它只是为了与 rename 的
preview/execute 成对结构保持一致）。前端统一走 `impact` 一条路径，避免两个等价端点
各写一遍。记为「确认不接入」而非缺口。

### 标签侧实现（已完成）

**原计划外的发现：标签重命名在新版 UI 没有宿主。** `TagUsableGroups` 在 `web/src` 里
完全不可编辑，唯一引用是 `src/pages/Setting/Ratio/GroupRatioSettings.jsx` —— 而它是
无人引用的死代码（即本项第三个复选框列的「遗留零散文件」之一）。classic 的
`TagRenameModal` 挂在 `TagUsableGroupRules.jsx`（250 行）里，那个宿主也从未迁移。

故本轮先补宿主再挂改名（经用户确认走此路径）：

- `tag-usable-groups-editor.tsx` —— 标签可用分组规则编辑器。按 `map[tag]map[group]desc`
  （`setting/tag_usable_groups.go:9`）扁平化/回写，形态对齐既有的
  `group-special-usable-editor.tsx`；挂在「分组可见性」tab 下
- `rename-tag-dialog.tsx` + `rename-tag-api.ts` —— preview → 执行两步，
  形态对齐 `rename-group-dialog.tsx`
- `default` 标签的改名按钮禁用（`reservedTagNames` 会拒），并标注「对无标签用户生效」
- 新增 `TagUsableGroups` 贯穿表单链路：`types.ts` 两处 settings 类型、
  `billing/section-registry.tsx` 的 `getGroupDefaults`、`ratio-settings-card.tsx`
  的 schema/normalize/reset/save 四处、`group-ratio-form.tsx` 的 `GroupFormValues`

### 验收

- 新增测试 13 项（`group-impact.test.tsx` 6 + `tag-usable-groups.test.tsx` 7），
  全部经变异验证：删除按钮绕过弹窗 → 2 项转红；保留分组/标签放开禁用 → 各 1 项转红；
  `canConfirm` 忽略 `new_conflict` → 1 项转红
- `npx tsc -b` 仅剩 3 个预存错误（已 `git stash` 比对确认与本改动无关）
- 前端全量测试通过；oxlint 与 oxfmt 在本项文件上干净
- i18n 46 个键 × 7 语言，zh / zh-TW 实译，其余 4 语言留英文原串（仓库既有惯例）
- **未做真实浏览器验收** —— 计划 Task 7 的 Verification 要求用 `agent-browser` 走一遍，
  本项仅 jsdom 组件测试覆盖，级联的真实数据表现与弹窗交互手感均未实测

## 计划要求的批量核对 —— 未开始

3 个大设置文件（SystemSetting 63.7K / CustomOAuthSetting 34.5K / PersonalSetting 21.7K）、
13 个设置文件、26 个 `pages/`、`App.jsx` 37 条路由。
