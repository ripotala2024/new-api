# Task 7 功能迁移台账（classic → web/src 新版 UI）

合流 commit `aab414854` 已删除 `web/classic`。本台账逐项记录 Task 7 三项迁移的
**契约核对 → 实现 → 验收**，每条标注「已迁移 / 上游已覆盖 / 确认废弃 / 待决」。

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

## 第 2 项：FRT 周迁移 —— 未开始

后端三个路由已存在且前端零消费方（已核验）：

| 方法 | 路径 | router 位置 |
|---|---|---|
| GET | `/api/admin/migration/frt-weeks` | `:541` |
| GET | `/api/admin/migration/frt-weeks/status` | `:542` |
| POST | `/api/admin/migration/frt-weeks/:weekNo/execute` | `:543` |

参照码（classic 已删，需从合流前取）：
`git show 1fec5ea9b:web/classic/src/components/settings/FrtMigrationSetting.jsx`（9.3K）。
落点：系统设置下的一个 section，注册进对应 `section-registry.tsx`。

三项里边界最清楚的一项，建议作为下一个任务。

## 第 3 项：分组影响预警 + 标签重命名 —— 部分完成

**修正 FINDING-3 的端点清单。** 原记录称缺 `/api/tag/rename{,/preview}` 前端，
且未提分组重命名其实已有前端。逐条对照已提交的树重新核验：

| 端点 | router 位置 | 前端消费方 | 结论 |
|---|---|---|---|
| GET `/api/group/rename/preview` | `:423` | `features/system-settings/models/rename-group-dialog.tsx`（231 行，preview + 执行两条 mutation，经 `rename-group-api.ts`） | **已迁移**，非缺口 |
| POST `/api/group/rename` | `:424` | 同上 | **已迁移**，非缺口 |
| GET `/api/group/impact` | `:425` | 无 | **待迁移** |
| GET `/api/group/delete/preview` | `:426` | 无 | **待迁移** |
| POST `/api/group/delete` | `:427` | 无 | **待迁移** |
| GET `/api/tag/rename/preview` | `:434` | 无 | **待迁移** |
| POST `/api/tag/rename` | `:435` | 无 | **待迁移** |

即真实缺口是「分组删除影响分析 + 标签重命名」，不是 FINDING-3 记的那个组合。
`rename-group-dialog.tsx` 可作为标签重命名的实现参照（同样的 preview → 执行两步形态）。

## 计划要求的批量核对 —— 未开始

3 个大设置文件（SystemSetting 63.7K / CustomOAuthSetting 34.5K / PersonalSetting 21.7K）、
13 个设置文件、26 个 `pages/`、`App.jsx` 37 条路由。
