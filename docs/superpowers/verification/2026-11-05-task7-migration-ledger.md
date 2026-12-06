# Task 7 功能迁移台账（classic → web/src 新版 UI）

合流 commit `aab414854` 已删除 `web/classic`。本台账逐项记录 Task 7 三项迁移的
**契约核对 → 实现 → 验收**，每条标注「已迁移 / 上游已覆盖 / 确认废弃 / 待决」。

> **本台账是 Task 7 的进度来源。** 计划文件
> `docs/superpowers/plans/2026-11-04-upstream-sync-classic-removal.md` 里的复选框
> 从未勾选过，已失效，不要据此判断进度。
>
> 当前：第 1 项令牌部门已完成（`064787c1b`），第 2 项 FRT 周迁移已完成（`1e6bfa7ce`），
> 第 3 项分组影响预警 + 标签重命名已完成（`4d8b19bd3`）。
> 批量核对已完成（2026-11-05），产出见冲突台账第十节，挖出 4 个缺口 + 1 个待拍板项，
> 用户决定全补，已完成（`f4368fcee`）。
> **真实浏览器验收已完成（2026-11-06，见文末）—— 挖出 1 个真 bug（排行榜入口
> 在新装站点不可见），已修并补回归测试。Task 7 至此全部收口。**

参照码来源：`web/src/components/table/token-groups/` 的 **6 个** Semi Design `.jsx`
（运行时死代码，第 1 项已完成，现在可删）。全仓共 8 个遗留 `.jsx` = 这 6 个 +
`pages/Ranking/index.jsx` + `pages/Setting/Ratio/GroupRatioSettings.jsx`，后两者
的去留判定见冲突台账第十节。classic 更早版本可从 `1fec5ea9b` 取。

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
已被本项取代，现在可以删。

另 2 个 `.jsx` 的覆盖核对**已于 2026-11-05 完成**（冲突台账第十节）：
- `pages/Setting/Ratio/GroupRatioSettings.jsx` —— 6 个 key 全部有落点，**可删**
- `pages/Ranking/index.jsx` —— **不可删**，它是消耗排行榜（GAP-3）的唯一现存实现
  与参照码。注意别被 `features/rankings/` 误导：后者调上游 `/api/rankings`
  （站点公开榜单），与我方 `/api/log/ranking`（消耗额排行）不是同一功能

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

## 第 4 项：5 个缺口补齐（2026-11-05 起，用户决定全补）

批量核对挖出的 4 个缺口 + 1 个待拍板项，用户决定**全部本轮补齐**，
`upstream_bind_client_context` 也接入 UI。实施顺序由小到大，早暴露工具链问题：
GAP-5 → GAP-1 → GAP-2 → GAP-4 → GAP-3。

### GAP-5 `upstream_bind_client_context` —— 已完成

挂在 `maintenance/performance-section.tsx`，自成一块「Upstream Request Lifecycle」，
不并入磁盘缓存或性能监控（它改的是中转行为，不是观测项）。

链路 4 处：`perfSchema` + `FlatPerfDefaults` + `buildFormDefaults` +
`normalizeFormValues`（该文件刻意用嵌套对象建模再扁平化回服务端 key，
文件头注释说明了原因：react-hook-form 7 把带点的 name 当嵌套路径，
用字面扁平 key 会让表单态与 zod 校验脱节、保存静默变成 no-op）。
另接 `types.ts` / `operations/index.tsx` / `operations/section-registry.tsx`。

保存走既有的 `Object.keys(normalized)` 差异比对，新 key 自动纳入，无需改 onSubmit。

**双态描述**：开=客户端断开时一并取消上游请求（省成本，但连接不稳会掐掉本可成功的
请求）；关（默认）=上游用独立 context 跑完。后端注释明写这是 A/B 对照的安全回退项，
故文案必须让运维看出这是行为变更而非显示差异。

#### 变异验证（4 项，1 项首轮存活）

| 注入的缺陷 | 首轮结果 | 处置 |
|---|---|---|
| `normalizeFormValues` 丢掉该 key | 转红（2 用例） | — |
| 双态描述塌缩成单一文案 | 转红 | — |
| `Switch` 的 `onCheckedChange` 改空函数 | 转红（3 用例） | — |
| `buildFormDefaults` 缺值回落改 `?? true` | **存活** | 补用例 |

**「缺值回落」为何没被抓到**：6 个用例全都显式传了这个 key，从没测过「后端没下发
该 key」——而那恰是老库升级后的真实状态（`option` 表里没有这条记录）。
回落成 `true` 会在运维从未要求的部署上静默开启级联 cancel。
补了 `omitKey` 用例（从 defaults 里真删掉这个键）后转红。

与前两项同形的教训再次出现：**缺省态/错误态要单独测，happy path 覆盖不到。**

#### 验收

- 7 个 jsdom 用例全绿，经上述 4 项变异验证
- `npx tsc -b` 仍为 3 个预存错误（未新增）
- oxlint 5 个改动文件逐个 clean；oxfmt 已格式化
- i18n 5 个键 × 7 语言，zh / zh-TW 实译，fr/ja/ru/vi 留英文原串。
  手工精确追加（未跑 `i18n:sync`），diff 为 7 文件各 +6/−1，
  唯一「删除」行是上一个末尾条目补尾逗号
- **未做真实浏览器验收** —— 留到 5 项全部完成后一起做，避免重复起栈

#### 本项踩到的工具链问题（记下以免重复）

- `SettingsPageFormActions` 的保存按钮文案是 **`Save Changes`**，不是 `Save`
- `updateSystemOption` 只给 `api.put` 传两个实参（url + body），
  断言里多写 `expect.anything()` 第三参会假红
- `oxlint` / `oxfmt` 一次传多个文件时会报「No files found to lint」，
  **必须逐文件跑**（多文件参数在本机 shell 下不被正确接收）
- `npx vitest` 必须在 `web/` 目录下跑；`cd web` 之后若 shell cwd 被重置回 worktree
  根，vitest 会扫全仓并挂起

### GAP-1 令牌余额调整 —— 已完成

`features/keys/components/dialogs/adjust-quota-dialog.tsx`，挂进
`api-keys-dialogs.tsx`，`ApiKeysDialogType` 加 `'adjust-quota'`，入口在行操作菜单。

**只增减、不设值**（classic 的刻意设计，已在代码注释里写明原因）：余额是并发热字段，
「改为某值」要先读后写，覆盖写会抹掉操作者填写期间发生的扣费。后端用
`remain_quota = remain_quota + delta` 原子落库。

#### 后端比 classic 时期多出的约束（前端已跟随）

- `UnlimitedQuota` 令牌直接拒（`controller/token.go:1000`）→ 菜单项对无限额度令牌
  **禁用而非隐藏**，并把原因写进菜单文案（「调整余额（无限额度）」）
- `DeptId > 0` 时受部门上限约束（`:1013`）→ 前端不预判，交后端报错
- 上限 `1000000000 * QuotaPerUnit`（`:1006`）
- 响应比 classic 读的多两个字段：`{remain_quota, before, delta}` →
  成功提示显示「从 X 调整为 Y」。显示 before 的理由：并发扣费会让结果与操作者的
  心算不符，给出轨迹能让这种情况自解释

#### 新增 `displayAmountToQuota()`（`lib/currency.ts`）

仓库原先只有 quota → 显示单位的格式化，**没有反向换算**。缺它的话操作者输入的
数字会被原样当成 raw quota 发走，在 TOKENS 之外的任何显示类型下都是错的金额。

比 classic 的同名函数多覆盖 `CUSTOM` 分支（classic 只有 USD/CNY/TOKENS），
且返回 `number | null` 而非 `0` —— 调用方需要区分「没填 / 填了非法值」与「真填了 0」，
回落成 0 会让空输入也通过提交校验。

#### 变异验证（12 项，3 项首轮存活）

弹窗侧 7 项：

| 注入的缺陷 | 首轮结果 | 处置 |
|---|---|---|
| `subtract` 超额校验去掉 | 转红 | — |
| admin 端点判定取反 | 转红（5 用例） | — |
| `success:false` 当成功 | 转红 | — |
| TOKENS 分支也乘 `quotaPerUnit` | 转红 | — |
| 换算不除汇率 | 转红 | — |
| 成功分支无条件读 `data.before` | **存活** | 补用例 |
| 弹窗重开不重置表单 | **存活** | 补用例 |

换算函数侧 5 项（`display-amount-to-quota.test.ts`，12 用例）：
NaN 回落 0 / 空串当 0 / CUSTOM 走 usdExchangeRate / 丢符号 —— 4 项全部转红；
第 5 项「NaN 回落 0」在**弹窗**测试里存活（被 `canSubmit` 的 `> 0` 兜住），
故给换算函数单独建了单元测试直接锁这个契约。

**两个存活缺陷的共性，与前三项一致**：都只在「响应不是标准成功形态」或
「组件不是首次挂载」时显形。
- `data` 缺失：端点正常返回三个字段，但代理或后续改版可能只回 `{success:true}`，
  此时无条件读 `data.before` 会在成功路径里抛错 —— 调整已经生效，操作者却看到
  一个坏掉的弹窗
- 表单不重置：首次打开时状态本就是空的，测试看不出差别。危险场景是操作者
  关掉弹窗、换另一个令牌再打开，陈旧金额还在，一次 Confirm 就按旧数字执行

#### 验收

- 11 个弹窗用例 + 12 个换算用例，全部经上述变异验证
- `keys` feature 全量 10 文件 / 105 用例绿
- `npx tsc -b` 仍为 3 个预存错误
- oxlint 8 个改动文件逐个 clean；oxfmt 已格式化
- i18n 17 个键 × 7 语言（其中 1 个已存在，复用现有译文）
- **未做真实浏览器验收** —— 与其余项一起留到最后

#### 🔴 范围订正：GAP-2 的实际缺口比本台账原先记的大

原记「缺一个 `smart_route_enabled` 开关」。实际核完是**整个手动多分组能力在新版
UI 都没有入口**：`ApiKey` 类型里既没有 `groups` 也没有 `smart_route_enabled`，
抽屉里的 `AutoGroupOrderEditor` 与 `cross_group_retry` 都只在
`selectedGroup === 'auto'` 时渲染。

**易混点：`cross_group_retry` 不是 `smart_route_enabled`。** 两者并存且互斥，
后端注释写得很清楚（`model/token.go:30-36`）：

| | `AutoGroups` + `CrossGroupRetry` | `Groups` + `SmartRouteEnabled` |
|---|---|---|
| 归属 | 上游 | 我方定开 |
| 生效条件 | `group == "auto"` | `group != "auto"` 且 `Groups` 非空 |
| 消费方 | `GetRequestAutoGroups` | `channel_select` 的 `TokenGroups` |

看到新版已有 `cross_group_retry` 就判「已覆盖」是错的 —— 两者管的是不同路由模式。

#### 🔴 本项发现的严重问题：GAP-5 的 i18n 曾写错层级

locale 文件**不是扁平 JSON**，顶层只有一个 `translation` 键，7693 条文案都在它下面。
台账此前「flat JSON，keys are English source strings」的描述只对 `translation`
内部成立，容易误读。

GAP-5 第一版把 5 条文案追加到了**顶层**（与 `translation` 平级），
JSON 合法、diff 看着也正常，但 i18next 运行时根本读不到 —— UI 会直接显示英文原串，
且因为 key 本身就是英文原文，**肉眼完全看不出故障**。

发现过程：GAP-1 比对文案时，`Cancel` / `Confirm` / `Add` 这类必然已存在的常用词
全部报告为「NEW」，才反查出结构问题。

已 `git checkout -- src/i18n/locales/` 回滚重写，两项文案一并写进 `translation` 层，
并加了结构断言（顶层必须恰为 `['translation']`）。

**教训**：往 locale 追加前必须先验证顶层结构，不能假设扁平。这类错误没有任何
报错信号 —— typecheck、lint、测试、build 全部照常通过。

### GAP-2 手动多分组 + 智能路由开关 —— 已完成

范围见上面的「范围订正」：补的是整套手动多分组能力，不只一个开关。

#### 实现决策：新建组件，不改上游的 `auto-group-order-editor.tsx`

`auto-group-order-editor.tsx` 与 `auto-group-order-item.tsx` 都是**上游文件**
（`d904b9700`，作者 CaIon，commit 名 "improve group configuration UX and drag
sorting" —— 上游正在动这块）。改它们等于每次合流多一处手工冲突。

故新建 `features/keys/components/manual-group-order-editor.tsx`，**复用**上游的
`AutoGroupOrderItem`（纯展示件，props 只有 `group/index/count/onMove/onRemove`，
无 auto 语义耦合），两个上游编辑器文件零改动。抽屉 `api-keys-mutate-drawer.tsx`
本来就已被我方改过（`064787c1b`），加挂载点不增加冲突面。

代价是两个编辑器有部分相似逻辑。可接受：业务规则本就不同（auto 有
`inherit/custom` 双模式与全局继承，手动多分组没有；上限来源也不同），
强行合并要全程按 mode 分支，复杂度未必更低。

#### 必须守住的不变式：`groups[0] == group`

后端 `NormalizeGroups()`（`model/token.go:87`）强制此约束，**8 处调用**
（3 个 controller 路径 + `model/main.go` 两处迁移 + `service/group_rename.go` +
`service/group_delete.go`）。前端若只改 `groups` 不同步 `group`，后端会用
`groups[0]` 反向覆盖 `group` —— **操作者选的主分组被静默改掉**。

三条路径都要维持，缺一不可：
1. 改主分组下拉 → 改写 `manual_groups` 首位
2. 拖拽/上下移动改变首位 → 同步 `group`
3. 列表为空时首次添加 → 自动把主分组 seed 到首位（操作者无需知道这个约束）

#### 其他跟随后端的语义

- **单分组发空串，不发 `["x"]`**：一元数组会让令牌进入 `channel_select` 的
  多分组代码路径。`manual_groups.length <= 1` 时 `groups` 发 `''`
- **`smart_route_enabled` 在单分组下强制 false**，避免与 `groups` 不一致的脏状态；
  开关也只在 `manualGroupCount > 1` 时渲染（后端只对 `len(TokenGroups)>1` 分流）
- **切到 auto 时清空手动侧**（含表单状态，不只是 payload）
- **加载已有密钥时不按可用分组过滤 `groups`**：链条里的分组可能已被管理员下线，
  过滤掉会让操作者在不知情下丢一段路由配置。保留原值使其可见、可手动删
- `groups` 后端存 JSON 字符串，故 `apiKeySchema` 用 preprocess 解析，
  且对非法 JSON / 非数组 / 缺失三种情况兜底为 `[]` —— 解析抛错会连带打挂整个
  密钥列表，不只是路由列

#### 变异验证（15 项，2 项首轮存活）

表单/类型层 9 项，全部转红：单分组也发 JSON 数组 / auto 下不清空 groups /
不变式校验去掉 / 加分组不 seed 主分组 / JSON 解析失败不兜底 / 非数组不兜底 /
删到一个不清空 / 候选不排除 auto / 加载时按可用分组过滤。

抽屉联动层 4 项：

| 注入的缺陷 | 首轮结果 | 处置 |
|---|---|---|
| 切主分组不改写首位 | 转红 | — |
| 开关渲染条件放宽到 `>= 0` | 转红 | — |
| 切到 auto 不清手动侧表单状态 | **存活** | 补用例 |
| 编辑器 `onChange` 不同步 `group` | **存活** | 补用例 |

**两个存活缺陷的共性（与前几项同形）**：都不在「一次性正向操作」路径上。
- 不清手动侧：`toPayload` 提交时会清零，所以提交断言看不出问题。真实危害在
  **往返**——切到 auto 再切回来，旧链条还在表单里，操作者看到一段不生效的配置，
  而下一次保存会把它静默重新启用。补了「auto 往返后链条必须为空」用例
- `onChange` 不同步 `group`：下拉改主分组的路径已被覆盖，但**拖拽重排**改变首位
  是另一条路径，之前完全没测。补了「上移第二项后 `group` 跟随」用例

#### 验收

- 新增 18（表单）+ 9（编辑器）+ 7（抽屉联动）= 34 个用例
- `keys` feature 全量 11 文件 / 127 用例绿；连同 GAP-1/GAP-5 共 15 文件 / 165 用例绿
- `npx tsc -b` 3 个预存错误（**比对方式见下**）
- oxlint 7 个改动文件 clean，唯一 warning（`prefer-number-properties`）
  经基线确认为预存
- i18n 12 个键 × 7 语言，zh / zh-TW 实译；结构断言已加（顶层必须恰为
  `['translation']`）
- **未做真实浏览器验收** —— 与其余项一起留到最后

#### ⚠️ typecheck 基线比对方式更正

**`git stash push -- web/src` 比对基线的做法不可靠。** stash 只收已跟踪文件，
新建的测试文件留在工作区、却引用被 stash 掉的新增代码，于是基线侧报出 24 个
错误 —— 全是假错误，无法判断。

可靠做法：把 HEAD 导到临时目录，软链 `node_modules` 后在那里跑 tsc：

```
git archive HEAD web pkg | tar -x -C /tmp/baseline-web
ln -s "$PWD/web/node_modules" /tmp/baseline-web/web/node_modules
cd /tmp/baseline-web/web && npx tsc -b
```

**`pkg` 必须一起导出**：`features/pricing/lib/__tests__/billing-expression.test.ts`
会 import `pkg/billingexpr/testdata/frontend_simulation.json`，只导 `web` 会多出
2 个找不到模块的假错误（我第一次就这样误判基线是 5 个）。

实测基线 = 3 个，与改动后一致、同一批文件（`api-keys-mutate-drawer.test.tsx`
与 `auto-group-form.test.ts` 的 fixture 缺字段、`token-dept-usage-cell.tsx`
的 `asChild`）。注意这两个 fixture 现在还多缺 `groups` / `smart_route_enabled`
——错误条数不变，但内容变了，只看条数会漏判。

#### 本项中途引入并修掉的 2 个类型错误

往 `api-keys-mutate-drawer.test.tsx` 追加用例时，`getControlByLabel` 的重载签名
没加 `'Routing group order'`，tsc 从 3 升到 5。已在重载里补上该字面量类型。
**教训**：这个辅助函数用字面量联合类型做重载，新增 label 必须同步签名，
否则报的是 "No overload matches this call" 而非缺字段，容易看错方向。

### GAP-4 补全倍率锁定 `CompletionRatioMeta` —— 已完成

新建 `features/system-settings/models/completion-ratio-meta.ts`（解析 + 查询），
在 `model-pricing-sheet.tsx` 的 per-token tab 消费：锁定横幅 + 禁用 completion
lane + `disabledReason` 说明固定倍率值。

#### 关键设计：只读通道，不进表单 schema

`CompletionRatioMeta` **不是 option 表里的记录** —— 后端在 `GetOptions` 里按 8 个
倍率 key 收集模型名，逐个走 `ratio_setting.GetCompletionRatioInfo` 合成下发
（`controller/option.go:106`）。

所以刻意**不放进 `createModelSchema`**，而是作为独立只读 prop 穿过
`section-registry → RatioSettingsCard → ModelRatioForm → ModelRatioVisualEditor
→ ModelPricingSheet/EditorPanel`。放进表单 schema 会被当成可写字段、保存时回传一个
后端不存在的 key。同理也没进 `buildModelSnapshots` 的 saved/draft 对称结构。

#### 跟随后端的语义

- `locked` 来自 `getHardcodedCompletionModelRatio` 的硬编码表
  （`setting/ratio_setting/model_ratio.go:494`），**前端照搬后端下发值，不自己判**。
  后端另有一条例外：模型名含 `/` 且已配置时直接返回不锁（`:469`）—— 自己实现判断
  必然漏掉这类分支
- **只有显式 `locked === true` 才锁**：非布尔真值（如 `"yes"`）不算，避免类型意外
  禁掉定价输入
- **未知模型按未锁处理**：后端只为出现在倍率表里的模型下发条目，新增模型必然缺条目，
  默认锁定会让它的补全价格永久不可编辑
- **`ratio: 0` 必须保留**：0 是合法的固定倍率（免费补全），当缺失处理会让横幅显示
  `-` 而隐藏真实值
- **ratio 不可读时仍保留 `locked`**：`locked` 才是门控 UI 的字段，因为 ratio 读不出
  就丢掉整条会重新放开一个后端会忽略的输入框
- 解析失败一律兜底空 map：抛错会打挂整个定价编辑器，比丢掉锁定提示严重得多

#### 变异验证（9 项，全部转红，无存活）

解析层 4 项：`locked` 改真值判断 / 未知模型默认锁定 / `ratio: 0` 当缺失 /
ratio 不可读丢掉 `locked`。

UI 层 4 项：不禁用 completion lane（4 用例转红）/ 去掉锁定横幅（2 用例）/
`disabledReason` 回落通用文案 / 锁定态误扩散到所有 lane（2 用例）。

另 1 项「非法 JSON 直接 `JSON.parse` 抛出」在解析层转红。

#### 验收

- 13（解析）+ 7（UI）= 20 个新用例
- `system-settings` + `keys` + currency 全量 39 文件 / 419 用例绿
- `npx tsc -b` 3 个预存错误（用 `git archive` 法比对）
- oxlint 11 个改动文件 clean；oxfmt 已格式化
- i18n 2 个键 × 7 语言，zh / zh-TW 实译
- **未做真实浏览器验收** —— 与其余项一起留到最后

#### 本项踩到的测试定位问题

1. **`PriceLane` 的开关渲染为裸 `input[type=checkbox]`，没有可访问名**，
   既不是 `role="switch"` 也无 `aria-label`（lane 上的 `aria-label` 是给
   `PriceInput` 的）。`getByRole('switch', {name})` 一律查不到。可用写法：
   标题文本 → `closest('div')?.parentElement` → 其内唯一的 `input[type=checkbox]`
2. **lane 标题不是想当然的那几个**：实际为 `Cache read price` /
   `Cache write price` / `Image input price` / `Audio input price` /
   `Audio output price`（见 `model-pricing-core.ts:156-186`），没有 `Cache price`
3. **vitest 会吞掉 `console.log`**，探针调试拿不到输出。改用
   `expect(JSON.stringify(x)).toBe('SHOW_ME')` 故意失败，从 diff 里读实际值
4. `no-nested-ternary` 会拦嵌套三元 —— `disabledReason` 的三态判断必须抽成
   `let` 赋值或小组件（台账既有记录，本项再次命中）

### GAP-3 消耗排行榜 —— 已完成

新建 `features/consumption-rankings/`（7 文件）+ 路由
`/consumption-rankings` + 侧栏入口。参照码取自 classic 版
（`/tmp` 展开的 `1fec5ea9b`），比 `web/src/pages/Ranking/index.jsx` 新，含 CSV 导出。

**命名刻意避开 `features/rankings/`** —— 后者是上游的站点公开榜单
（`GET /api/rankings`，模型热度/市场份额），与本功能数据源、鉴权、用途全不同。

#### 侧栏模块复用既有开关

后端 `controller/user.go:574` 已有 `console.ranking` 模块且默认 `true` ——
就是给这个页面用的，无需新增模块键。侧栏按 `{ section: 'console', module: 'ranking' }`
接入 `use-sidebar-config.ts`。

#### 三套 scope 白名单不可混用（后端原文）

| 白名单 | 取值 | 位置 |
|---|---|---|
| 管理员查询 `validAdminScopes` | user / token / group / model / channel | `ranking.go:197` |
| 用户查询 `validUserScopes` | token / group / model | `:202` |
| CSV 导出 `validRankingExportScopes` | token / group / model / **channel** | `ranking_export.go:18` |

**导出不含 `user`，而管理员查询含**。前端按角色切 tab 集合，并对非导出维度隐藏导出
按钮——否则必然吃 400。

另有第四套：`USERNAME_FILTER_SCOPES`（token/group/model/channel）。它含 channel
而 `validUserScopes` 不含，初看像矛盾，实则不是：username 筛选只在管理员分支生效
（`:321` 注释明写普通用户恒传空 username，否则能窥探他人排行），而管理员可用 channel。

#### 其他跟随后端的语义

- **429 是可渲染状态，不是失败**：信号量 `RankingMaxConcurrent` 满时返回 429
  （`:216`）。专门定义 `RankingBusyError`，UI 渲染「服务繁忙 + 重试按钮」，
  而不是塌缩成通用报错——查询根本没跑，告诉操作者「失败」是错的
- **`success:false` 走 HTTP 200**（`:255`），必须读 payload 而非捕获异常。
  与 FRT 周迁移那条同形
- **`period=all` 可能被后端静默收窄到近 180 天**（`checkAndFallbackTimeRange`，
  超 `RankingMaxRows` 时触发）。**后端不回传任何回退信号**，故 UI 只能静态提示
  「可能收窄」，不能声称「已收窄」。另注意该回退**只在管理员分支调用**（`:249`），
  self 版没有
- **导出不传 `limit`**：后端固定 `limit=0` 导出全量行，传了 Top-N 值会让操作者
  误以为文件被截断
- **`username` 只在回车/失焦提交**：信号量只有 2，逐字符触发会打满导致页面卡顿。
  classic 的注释特意标了「不要改成受控即时查询或加防抖」，照搬
- **`custom` 空区间不发请求**：后端 custom 分支拿不到日期参数会退化到「今日」
  （`parsePeriodToTimeRange`），页面显示自定义区间、数据却是今日的**静默错**。
  清空选择器回传 `[]` 是 truthy，必须逐元素判 `instanceof Date`
- **日期格式用本地时间**，不能用 `toISOString()`（会按 UTC 偏移，可能差一天）

#### 修掉的 classic 缺陷

classic 版 `fetchData` 只在 `res.data.success` 为真时 `setData`，
`success:false` 时**不报错也不清空**——页面静默停在旧数据上。新实现把它渲染成
明确的错误条。

#### 变异验证（11 项，3 项首轮存活）

| 注入的缺陷 | 首轮结果 | 处置 |
|---|---|---|
| 普通用户也给 admin scopes | 转红 | — |
| 普通用户也打 admin 端点 | 转红 | — |
| 导出按钮不按白名单隐藏 | 转红 | — |
| `success:false` 不显示 | 转红 | — |
| 导出带上 `limit` | 转红 | — |
| 429 不识别 | 转红 | — |
| `all` 提示去掉 | 转红 | — |
| `formatRangeDate` 改 `toISOString` | 转红（3 用例） | — |
| `canQuery` 恒真（custom 空区间也查） | **存活** | 抽纯函数 + 补测 |
| 切 custom 不 seed 默认区间 | **存活** | 补测 |
| username 改即时查询 | **存活** | 补测 |

#### ⚠️ 变异验证本身的一个陷阱（本项踩到，值得记住）

「username 改即时查询」这条，我第一次注入的变异是把
`buildRankingQueryParams({ username })` 改成 `username: usernameInput`，
测试不转红。差点据此认为测试无效、或功能本就没保障。

实际是**变异本身失效**：那段在 `useMemo` 里，依赖数组仍是 `[..., username, ...]`,
改了 body 不改依赖，memo 不重算，行为完全没变。用探针打印请求次数才发现
正常码与变异码都是 `before=2, after=2`。

把依赖数组一并改掉后立刻转红（2 用例）。同理「切 custom 不 seed」那条，
原变异 `if (false)` 走不到真实分支（初始区间本就有值），换成「离开 custom 时清空区间」
才触达。

**教训：变异不转红时，先确认变异真的改变了行为**，否则会把有效的测试误判为无效，
或反过来给自己一个虚假的「已覆盖」。对 `useMemo` / `useCallback` 里的代码，
改 body 必须同时改依赖数组。

#### 验收

- 新增 23（`query.ts` 纯函数）+ 15（页面集成）= 38 个用例
- **全量测试 216 文件 / 2640 用例绿**
- `npx tsc -b` 3 个预存错误
- `npx rsbuild build` 退出 0（路由树 `routeTree.gen.ts` 由 rsbuild 插件在
  build 时自动生成，新增路由后必须跑一次 build 否则 tsc 报
  "not assignable to parameter of type keyof FileRoutesByPath"）
- oxlint 11 个改动文件 clean；oxfmt 已格式化
- i18n 38 个键 × 7 语言，zh / zh-TW 实译
- **未做真实浏览器验收** —— 见下节

## 计划要求的批量核对 —— 已完成（2026-11-05）

**产出写入冲突台账第十节**（`2026-11-04-upstream-sync-conflict-ledger.md`），
含核对方法、范围汇总、4 个缺口详情、已迁移/已覆盖/确认废弃逐条清单。

实际核对范围（修正计划里的两处计数）：
- 3 个大设置文件（SystemSetting 63.7K / CustomOAuthSetting 34.5K / PersonalSetting 21.7K）
- 其余 13 个 `components/settings/` 文件 + **51 个 `pages/Setting/` 文件**
  （计划未列 `pages/Setting/`，但 classic 的设置实现主体在这里）
- **27 个** `pages/` 目录（计划记作 26，实际 `git ls-tree -d` 返回 27）
- `App.jsx` 37 条路由

共 **384 个 classic option key** 对 **645 个新版 key**。

### 结论：4 个缺口

| 编号 | 缺口 | 严重度 |
|---|---|---|
| GAP-1 | 令牌余额调整（`/api/token/:id/quota` + admin 版） | 功能完全缺失 |
| GAP-2 | 智能路由开关 `smart_route_enabled` | 隐蔽 —— 多分组令牌默认锁首组，无法开降级重试 |
| GAP-3 | 消耗排行榜（`/api/log/ranking` + export + self） | 整页缺失 |
| GAP-4 | 补全倍率锁定 `CompletionRatioMeta` | 静默失效 —— 锁定模型的改动被后端忽略但 UI 显示成功 |

详情（后端位置、classic 参照码、必须跟随的语义、易错点）见冲突台账第十节。

**待用户决定**：4 个缺口补哪些、本轮补还是另起；以及
`performance_setting.upstream_bind_client_context` 是否接入 UI（倾向不接入）。

### 顺带发现：Task 8 后端下线上游已基本完成

计划 Task 8 的后端改动项（默认主题、去 embed、去主题分流、theme 校验、
**存量库 `theme=classic` 白屏兜底迁移**）在合流后均已不存在或已改好，带测试。
Task 8 实际剩余只有 legacy 路由删除、两处注释清理、三库白屏实测。
详见冲突台账第十节末尾。

## 真实浏览器验收 —— 已完成（2026-11-06）

计划 Task 7 与 Task 8 都要求用 `agent-browser` 实测而非读码推断，本节是其产出。
**此前所有条目都标着「未做真实浏览器验收」，现已全部走完。**

### 环境

`docker-compose.dev.yml` 的 PG15 + Redis7 容器 + 本机编译二进制（`go build -o /tmp/na-verify`）。
数据库全新空库，经 setup 向导建 root 账号，覆盖「新装机」这一最常见起点。

### 踩到的三个环境坑（都不是产品缺陷，但都会把验收引向错误结论）

1. **`go run` 的 embed 快照会过期。** 改前端后重跑 `go run main.go`，服务端仍发旧
   bundle hash。表现是「修复明明在产物里却不生效」，极易误判为代码没写对。
   可靠做法：`go build -o <bin>` 再跑，并用 `strings <bin> | grep index\.` 核对
   嵌入的 hash 与 `web/dist` 一致。
2. **旧进程占端口不被 `pkill -f "go run main.go"` 命中。** `go run` 实际执行的是
   `~/Library/Caches/go-build/.../main`，模式对不上，于是新进程启动失败而旧进程
   继续服务。必须 `lsof -nP -iTCP:3000 -sTCP:LISTEN` 看真实 PID。
3. **rsbuild 的构建缓存会吃掉源码改动。** 连续两次 build 产物 hash 不变、
   内容仍是旧的。`rm -rf node_modules/.cache dist` 后才正确。

另：`GLOBAL_API_RATE_LIMIT=1000` 在反复登录调试下会被打满，表现为登录接口返回
空响应体、UI 停在 `/sign-in` 且无报错。验收期调到 100000 并 `redis-cli FLUSHALL`。

### 逐项实测结果

| 项 | 实测内容 | 结果 |
|---|---|---|
| 第 1 项 令牌部门 | 列表空态文案、建部门「验收部门A」、`quota_limit=0` 显示为 Unlimited（非「零额度」）、Diagnose All 返回 No issues found | 通过 |
| 第 2 项 FRT 周迁移 | `/system-settings/operations/frt-migration` 渲染说明、进度条、前置条件清单（仅 PG、单周、CONCURRENTLY 建索引、幂等）、空库「No weeks need migrating」 | 通过 |
| 第 3 项 分组影响预警 | `/system-settings/billing/group-pricing` 四个 tab；default 行的 Details 弹窗列出 ratio / 充值倍率 / 可选性 / auto 顺序 / 三类覆盖规则；Rename group with cascade 按钮在位（default 组按设计禁用） | 通过 |
| GAP-1 余额调整 | 菜单项「Adjust balance」；弹窗只有 Add/Deduct 无「设为」，文案写明增量原因；空值时 Confirm 禁用；+$5 后 `remain_quota` 5000000 → 7500000；`audit_logs` 落 `token.quota_add`「余额 ＄10.000000 → ＄15.000000」 | 通过 |
| GAP-2 手动多分组 | 单分组时提示「Add another group to enable fallback」且无开关；加第二组后出现 Smart routing 开关，文案准确描述 off=锁定首组；落库 `group=vip` / `groups=["vip","default"]` / `smart_route_enabled=t`，首位与 group 一致（`NormalizeGroups` 不变式） | 通过 |
| GAP-3 消耗排行榜 | 侧栏入口（修复后，见下）；管理员 5 个 tab（Users/API keys/Groups/Models/Channels）；Users tab 无导出按钮、API keys tab 有 Export CSV —— 与后端三套白名单一致；空数据提示正确 | 通过 |
| GAP-4 补全倍率锁定 | `gpt-4o-2024-05-13` 编辑面板显示锁定横幅「fixed at 3 by the backend」、Completion price 的 disabledReason「Fixed by the backend at ratio 3」、预览 $15 = $5 × 3 | 通过 |
| GAP-5 upstream_bind_client_context | 「Upstream Request Lifecycle」独立成块、双态描述含「safe fallback behaviour」；开启并保存后 `options` 表落 `true` | 通过 |
| Task 8 路由兜底 | `/api/nonexistent-xyz` 与 `/v1/nonexistent-xyz` 返回 404 + `application/json`（RelayNotFound），`/` 返回 200 + `text/html` | 通过 |
| Task 8 白屏兜底（PG 实库） | 空库启动落 `theme.frontend=default`；手工改为 `classic` 后重启自动改回 `default`，首页正常渲染 | 通过 |

### 🔴 验收挖出 1 个真 bug：消耗排行榜入口在新装站点不可见

**只有真实浏览器能发现这条 —— 38 个 jsdom 用例、tsc、lint、build 全绿。**

`web/src/hooks/use-sidebar-config.ts` 的 `DEFAULT_SIDEBAR_MODULES.console` 漏了
`ranking` 键。`isModuleEnabled` 按 `adminSection[module] === true` 判定，
`undefined` 一律视为关闭，于是：

- `option` 表没有 `SidebarModulesAdmin` 记录时（**全新装机即如此**），
  前端退回 `DEFAULT_SIDEBAR_MODULES`，`console.ranking` 读到 `undefined` → 入口隐藏
- 后端 `generateDefaultSidebarConfig`（`controller/user.go:574`）的 console 段
  **有** `ranking: true`，两侧默认值不一致
- 页面、路由、API 全部正常，只是无从进入 —— 这类缺陷在代码审查里几乎看不出来

修复：补 `ranking: true` 并注明与后端对齐的理由。

**回归测试** `consumption rankings sidebar entry`（3 个用例，`sidebar-config.test.tsx`）：
无存储配置时可见 / 老配置缺键经 merge 后可见 / 显式关闭仍隐藏（admin 与 user 两层）。
变异验证：删掉 `ranking: true` 后前 2 个用例立刻转红。

**顺带记录（本次不改）**：`DEFAULT_SIDEBAR_MODULES` 与
`features/system-settings/maintenance/config.ts` 的 `SIDEBAR_MODULES_DEFAULT`
是两份独立的同形默认值，前者管运行时可见性、后者管设置页表单重置。
两者与后端那份共三处，键集合互有出入（后端有 `loginLog`，前端两份都没有；
前者有 `trace`，后者没有）。本次只修 `ranking` 这一条已确认有用户可见影响的，
三处对齐属独立议题。

### 仍未验的部分（需要真实上游渠道，本地无法构造）

- 排行榜在**有数据**时的排序、Top-N 截断、`period=all` 被后端收窄到 180 天的提示
- 429（`RankingMaxConcurrent` 打满）的繁忙态渲染
- FRT 周迁移的**实际执行**（需要存量日志周数据）
- 余额调整在部门额度约束下（`DeptId > 0`）的后端拒绝路径

## Task 12 状态（2026-11-06）—— 验证门已过，合回 main 未做

**用户决定：先不合回 main，自行复核后再定。** 分支停在
`sync/upstream-2026-11`，HEAD `bd1e2e7ce`，工作区干净。
main 仍在 `aab2de0ea`，与分支相差 643 个提交、零落后。

### 已过的验证门

| 项 | 结果 |
|---|---|
| `scripts/verify-upstream-sync-contract.sh` | 静态 22 项全绿；带 `BASE_URL` 的 live 段 26 pass / 0 fail / 1 skip，CONTRACT HOLDS（脚本自身两处缺陷已修，见 `2f908edcb`） |
| `go build ./...` + `go vet ./...` | 通过 |
| `go test ./...` | 全绿 |
| 前端 `vitest run` 全量 | 216 文件 / 2645 用例，1 个预存失败（见下） |
| 前端 `rsbuild build` | 退出 0 |
| 真实浏览器验收 | 十项逐条通过（见上一节） |
| PG 三库之一的完整启动 | 空库 + 存量库（`theme=classic`）两轮均通过 |
| `CHANGELOG.md` | 已补 classic 下线与主题固定为 default 的行为变更（`bd1e2e7ce`） |
| 临时文件清理 | `/tmp` 中间产物已删 |

### 🔴 用户决定跳过、此处明确披露的两项未验

1. **MySQL 与 SQLite 的完整站点启动未做。** 只有 PostgreSQL 起过真实站点。
   白屏兜底迁移逻辑本身有三库矩阵测试（真实 PG16 + MySQL8 容器，
   `TestRetiredThemeOptionNormalizationDatabaseMatrix`），但「整站在 MySQL /
   SQLite 下能起来并正常渲染」这件事**没有实测过**。
2. **relay 实链路未打通。** 计划要求「至少打通 OpenAI 格式与 Claude 格式各一个
   真实渠道，核对返回与账单」—— 需要真实 key 与真实扣费，本地无法构造。
   本轮改动不触碰 relay 层，但这条验收门确实空着。

两项都不阻塞代码正确性判断，但**合回 main 前应由你在真实环境确认**，
尤其第 1 项：MySQL/SQLite 用户的升级路径没有被任何实测覆盖过。

### 追上游增量也未做

计划 Task 12 第一条要求再 `git fetch upstream && git merge upstream/main` 一次。
上次合流基于上游 `ba5f73677`，此后上游的新提交未追。合回 main 前若要追，
注意仍须 `--no-ff`，禁 squash/rebase（否则 merge-base 断裂，下次同步退化成
「无共同祖先」）。

## Task 11 子服务测试核验（2026-11-06 补做）

计划 Task 11 的验收项「各子服务测试通过：`go test ./ops-site/... ./cctest-probe/...
./token-portal/...`」**实测不通过**，但**全部失败都是预存的** —— 在合流前的
`1fec5ea9b` 上逐项复跑，失败集合完全一致，与本次合流无关。

| 包 | 失败形态 | 在 `1fec5ea9b` 上 |
|---|---|---|
| `ops-site/internal/feature/{logsync,maintenance,userbalance}` | build failed —— 测试里的 `fakeUpstream` / `fakeSrc` 没实现 `upstream.Upstream` 接口的新方法 | **同样 build failed，同样这 3 个包** |
| `ops-site/internal/feature/datasource` | `copy balance_target` 把 `threshold` 的 `"not-a-number"` 扫进 float64 报错 | **同样 FAIL** |
| `token-portal/internal/feature/shell` | `index.html not found — 需先执行前端构建`，3 个路由断言 500 ≠ 200 | **同样 FAIL**（需要先跑前端构建才能绿） |
| `panel/internal/handler` | `TestGetServices` 期望 1 个 service 得到 3、`TestGetServices_Error` 期望 500 得到 200 | **同样 FAIL** |
| `cctest-probe` | 无失败 | — |
| `cmd/...`（含 trace-uploader） | build + test 通过 | — |

**结论**：这条验收项从未成立过，不是本次合流打破的。四类都属
[[upstream-sync-defopen-test-harness-gaps]] 记的「fixture / 接口 / 构建产物」
三类坑，修它们是独立的债务清理，不在上游同步的范围内。
按「不改产品码、不扩大范围」的原则，本轮只做核验与披露，不动这些测试。

### 同时复核过的其他 Task 验收项（均通过）

| Task | 项 | 结果 |
|---|---|---|
| 3 / 4 | `go test ./relay/... ./service/... ./setting/... ./types/... ./dto/...` + relaykit + tokenkit | 全绿 |
| 9 | 定开路由在 `routeTree.gen.ts` 在册：`trace-query` / `degradation-rules` / `token-depts` / `consumption-rankings` | 4/4 在册 |
| 9 | i18n 七语言键数：本轮各语言均匀 +181，我方新增键 7 语言全覆盖 | 通过 |
| 10 | `web/package.json` 的 `workspaces` / `catalog:` 已清零 | 通过 |
| 10 | git 里只有一个小写 `makefile`（大写 `Makefile` 是 macOS 文件系统别名，非重复文件） | 通过 |
| 10 | `main.go` 的 embed 路径为 `web/dist`；`Dockerfile` 等无 classic 构建阶段 | 通过 |
| 10 | 上游新增六目录 `.agents` / `assets` / `e2e` / `plugins` / `relaykit` / `tokenkit` 均在 | 通过 |

### 预存但与合流无关的 i18n 现象

`zh-TW` 比其他语言少约 200 键（HEAD: 7555 vs en 7761）。合流时即如此
（`aab414854`: 7374 vs en 7580），是上游自带的翻译缺口，不是本次漏同步。

## 第二轮真实浏览器验收（2026-11-06）—— 全页扫描 + 交互落库

第一轮只验了三项迁移与五个缺口。本轮按「确保合并上游与迁移定开 UI 都顺利完成」
的要求，把**所有页面**扫了一遍，再对定开功能做交互与落库验证。

### 渲染扫描：73 个页面/区段全部通过

- 32 个顶层页面（含 `/trace-query`、`/degradation-rules`、`/consumption-rankings`
  等定开页，以及 dashboard 三个 section、usage-logs 四个 tab）
- 41 个 `system-settings` section（auth 5 / billing 6 / content 7 / models 5 /
  operations 8 / request-policies 3 / security 3 / site 4）

判据：`main` 的文本长度 + 关键错误串（`Something went wrong` / `error boundary`
/ `Failed to load` / `Not Found`）。零命中。

### 🔴 交互验证挖出 3 个渲染扫描抓不到的缺陷（已修，`eccb7e55a`）

#### 1. 会话轨迹页查询恒定 401 —— 该页自迁移起就不可用

`features/trace-query/api.ts` 用裸 `fetch`。**鉴权是内存里的
`Authorization: Bearer <accessToken>`（`lib/auth-session.ts` 的
`getCommonHeaders`），不是 cookie** —— 裸 `fetch` 一个头都不带，
而 `/api/traces` 走 `middleware.UserAuth()`。

发现过程：页面显示「Error: Failed to fetch traces」，一开始以为是没配 OSS。
在浏览器里 hook `window.fetch` 抓到实际请求 `hasAuth: false` 才定性。
**这句笼统的错误文案本身也是缺陷** —— 它把「未鉴权」「OSS 未配置」
「列举超限」压成同一句。

下载按钮同病：`window.open` 是新的导航请求，带不上内存里的头。

修复：改走 `@/lib/api`；下载取 blob 再触发；错误改用 `getServerErrorMessage`。
修完页面显示的是后端真实原因（「轨迹对象存储未配置」+「最近记录需等归档」）。

**全树复查**：其余 3 处裸 `fetch` 调自家 `/api` 的都正确 ——
`usage-logs/api.ts`（流式导出）与 `ollama-models-dialog.tsx`（SSE）因 api 客户端
不支持流式而用裸 fetch，但都显式调了 `getFreshAuthHeaders()`；
`system-update/api.ts` 打 GitHub 外部 API，`credentials: 'omit'` 正确。
非系统性问题。

#### 2. 管理员无法为用户开启会话轨迹（GAP-6）

`record_trace` 是**用户级**开关，门控 `/api/traces`（`!setting.RecordTrace`
直接 403）。后端完整支持 —— `controller/user.go` 的 `UpdateUserRequest` 含
read-modify-write 的细致处理（避免误伤 webhook/bark 字段）；classic 的
`EditUserModal.jsx` 有这个开关；**新版前端零落点**。

于是轨迹页对任何用户都永久 403 —— 页面、路由、后端全在，管理员却没有
任何办法开启。对比：`record_ip_log` 在新版有 7 处落点。

注意两层开关不是一回事，别混：站点级 `enable_trace`（`TRACE_ENABLED` 环境变量）
门控侧栏入口可见性，用户级 `record_trace` 门控能否查询。新版侧栏读前者没错。

修复：`user-form.ts` 的 schema/defaults/payload/transform 四处 + 抽屉复选框。
实测勾选后 `users.setting` 落 `{"record_trace":true}`，轨迹页随即可用。

#### 3. 侧栏设置页无法关闭排行榜与会话轨迹入口

设置页按 `sectionConfig` 的键动态渲染开关，`SIDEBAR_MODULES_DEFAULT` 缺
`ranking` / `trace` 两键就没有开关。入口照常显示（运行时
`mergeWithDefaultSidebarModules` 会补默认值），但管理员关不掉。
实测保存后 `options.SidebarModulesAdmin` 的 console 段确实没有这两个键。

三处同形默认值的 console 段键集合（这是第一轮台账记为「独立议题」的那条，
本轮核实它有真实用户影响）：

| 键 | runtime | form | backend | 后果 |
|---|---|---|---|---|
| `ranking` | ✅ | ❌→✅ | ✅ | 关不掉（已修） |
| `trace` | ✅ | ❌→✅ | ❌ | 关不掉（已修） |
| `loginLog` | ❌ | ❌ | ✅ | 后端有键但无人消费（登录日志入口走 `log`，无影响） |

### 定开功能的交互与落库验证（全部通过）

| 功能 | 实测动作 | 落库核验 |
|---|---|---|
| 令牌部门 | 建部门、Diagnose All | `token_depts` 有记录，`quota_limit=0` 显示 Unlimited |
| 余额调整 | +$5 | `remain_quota` 5000000→7500000，`audit_logs` 落 `token.quota_add`「余额 ＄10 → ＄15」 |
| 手动多分组 | 加 vip+default、开智能路由 | `group=vip` / `groups=["vip","default"]` / `smart_route_enabled=t`，首位与 group 一致 |
| 补全倍率锁定 | 查 `gpt-4o-2024-05-13` | 锁定横幅 + disabledReason + 预览 $15 = $5 × 3 |
| upstream_bind_client_context | 开启并保存 | `options` 落 `true` |
| 侧栏模块 | 关 Drawing logs 并保存 | `SidebarModulesAdmin` 落 `midjourney:false`，`/usage-logs/drawing` 从侧栏消失 |
| 分组影响预警 | default 组 Details | 弹窗列出 ratio / 充值倍率 / 可选性 / auto 顺序 / 三类覆盖规则 |
| FRT 周迁移 | 打开 section | 说明、进度条、前置条件清单、空库提示均正常 |
| 消耗排行榜 | 切 5 个 tab | Users 无导出按钮 / API keys 有 Export CSV —— 与后端三套白名单一致 |
| 会话轨迹 | 开 record_trace 后查询 | 返回两条准确后端提示（未配 OSS、新记录待归档） |
| record_trace 开关 | 勾选并保存 | `users.setting` 落 `{"record_trace":true}` |

### 🔴 发现 1 个预存缺陷（合流前后都坏，本轮不改）

**`/degradation-rules` 页面调的后端路由不存在。**

- 前端 `features/degradation-rules/api.ts` 调 `/api/degradation-rules`（5 个方法）
- 主站 `router/api-router.go` **零注册**，全仓 `*.go` 搜不到该路由
- 实测 `GET /api/degradation-rules` → **404**，但页面显示「No degradation rules
  found」而非报错 —— **静默失败，比报错更糟**：管理员以为没配规则，
  实际是功能不存在。新建规则点保存后列表仍空、弹窗不关。

**合流前的 `1fec5ea9b` 上完全一样**（`web/default/src/features/degradation-rules/api.ts`
调同一路由，`router/api-router.go` 同样零注册），所以不是本次合流打破的。

功能的真实实现在 **`ops-site/internal/feature/logdegrade/`**（独立子服务，
有完整实现 + 测试 + UI）。主站侧只有 `internal/repo/opsdb/degradation_rule_repo.go`
与 models 两个文件，**合流前后都没有任何消费方** —— 一直是孤岛代码。

处置建议（三选一，由你定）：删掉主站这个前端页面与路由入口、补主站后端路由、
或把入口改为跳转 ops-site。本轮按不扩大范围的原则只披露。

### 合流遗留：三个脚本指向已删目录（已修，`7e691e303`）

全仓搜 `web/classic` / `web/default` 残留，三处会实际失败：

| 脚本 | 问题 |
|---|---|
| `scripts/registry.sh` | 镜像构建分别 `cd` 进 `web/default` 与 `web/classic` 各构建一次 —— **整个镜像构建起不来** |
| `dev.sh` | 占位文件写 `web/{default,classic}/dist`（`main.go` 实际 embed `web/dist`，写错位置等于没写）；前端启动 `cd 'web/$theme'`；主题参数机制整套失效 |
| `ops-site/ops-dev.py` | `main-frontend` 的 `cwd` 指向 `web/classic`，`up main` 失败 |

剩余四处核实无害：`Dockerfile.logsync.dockerignore` 列已不存在的路径不影响构建、
`scripts/merge-state.sh` 是归类正则的无效分支、`repro/billing_drift` 是一次性
复现脚本、`token-portal` 一处注释（已顺手改）。

### 这一轮的方法教训

**渲染扫描过不了关。** 73 个页面全部「正常渲染」，但三个真缺陷都在交互与落库层：
两个是请求根本发不出去/发不对，一个是开关不存在。
下次验收仍要「渲染 → 交互 → 落库」三层都走，不能停在第一层。

**环境干扰会伪造缺陷。** 批量扫页面时 `/consumption-rankings` 曾命中 `Error`，
复验是会话掉线导致的误报。掉线根因是 `CRITICAL_RATE_LIMIT`（默认 20 次 /
20 分钟，管登录等敏感操作）被反复登录调试打满 —— 这是正常的安全设计。
验收期需 `CRITICAL_RATE_LIMIT=10000`，与 `GLOBAL_API_RATE_LIMIT` 是两个独立限流器。
