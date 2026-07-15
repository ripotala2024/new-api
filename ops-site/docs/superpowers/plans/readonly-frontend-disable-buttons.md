# 只读用户前端禁用写按钮 — 实施方案

## 问题背景

ops-site 后端 RBAC 有效（只读用户的写请求被 gate 403 拦截，数据安全），但前端从不感知当前用户对某 feature 是 `read` 还是 `write`，导致只读用户能看到、点击、填写所有写操作按钮（新增/编辑/删除/保存/开关），直到提交才被后端 403 打断并弹「forbidden」toast。

目标：只读用户在前端即看到写按钮被禁用（不可点），消除「假可操作」体验。

## 根因

权限信息没有从后端传导到前端渲染层：

- `/api/nav`、`/api/features` 只按权限过滤「哪些模块可见」，响应体不含当前用户对模块的 level。
- 无任何 `/api/me`、`/api/perm` 接口暴露 level。
- 各 UI 页把写按钮写死渲染，零 level 判断。

## 方案（A：前端禁用按钮）

分三层：后端下发 level → shell 暴露统一权限 API → 各页据此禁用写按钮。

### 变更点 1：后端下发当前用户对各 feature 的 level

文件：`internal/shell/server/server.go`

- `navItem` 结构增加字段 `Level string json:"level"`（`read`/`write`；超管固定 `write`）。
- `visibleNav`（`server.go:277`）填充每项 `Level`：
  - `Authz==nil`：所有项 `write`（旧行为无 RBAC，视为全放行）。
  - 超管：所有项 `write`。
  - 普通用户：取 `PermLevel(user, it.ID)` 的 level。
- 虚拟项 `datasource-monitor`（`handleNav` 注入，`server.go:323`）复用 `datasource` 的 level：注入时显式查 `datasource` 的 level 赋给它，避免前端对虚拟项取不到权限而误禁用。

注意：`handleNav` 返回的是分组结构（`navGroup.Items` 里是 `navItem`），level 字段随 `navItem` 自动带出，无需改分组逻辑。仅需保证注入虚拟项时赋上 level。

### 变更点 2：shell 暴露统一权限查询 API

文件：`internal/shell/server/static/shell-nav.js`

- 在 IIFE 内新增权限缓存：首次 `render()`（或独立初始化）拉 `/api/nav` 后，把每个 `item.id → item.level` 铺平存入 `permMap`。
  - 注意 embed 子页（`OPS_EMBED_NO_CHROME=true`）不走 `render()`，需在 `init()` 里对 embed 场景也拉一次 nav 填充 permMap（新增轻量 `loadPerms()`，render 与 embed 都调用，避免重复请求可做一次性 Promise 缓存）。
- 暴露 `window.OpsPerm`：
  - `OpsPerm.ready`：Promise，resolve 后 permMap 就绪。
  - `OpsPerm.level(featureId)`：返回 `read`/`write`/`""`。featureId 缺省时从 `window.OPS_ACTIVE` 解析（取 `:` 前段，兼容 `datasource:operate` → `datasource`）。
  - `OpsPerm.canWrite(featureId?)`：`level==="write"`。
- 提供便捷方法 `OpsPerm.applyReadonly(root?)`：等 ready 后，若 `!canWrite()`，对 `root`（默认 document）内带 `data-ops-write` 标记的元素统一 `disabled=true` 并加 `title="只读权限，无法操作"`；同时可选隐藏（由页面决定用禁用还是隐藏，默认禁用）。

### 变更点 3：各 feature 页标记写按钮并调用 applyReadonly

给所有「写操作」按钮加 `data-ops-write` 属性（静态按钮直接加；动态渲染的行内按钮在模板字符串里加），页面初始化末尾调用 `OpsPerm.applyReadonly()`。

涉及页面（按写按钮数排序）：

| 页面 | 写按钮 | 备注 |
|------|--------|------|
| `datasource/ui/upstream.html` | 6 | 新增/编辑/删除/导入 commit 等 |
| `datasource/ui/operate.html` | 6 | 新增站点/编辑/删除/保存/sql-exec 开关/白名单 |
| `datasource/ui/monitor.html` | 1 | 配置保存 |
| `datasource/ui/linked.html` | 1 | |
| `modeltest/ui/index.html` | 2 | |
| `logdegrade/ui/index.html` | 2 | |
| `alert/ui/index.html` | 2 | |
| `sqltpl/ui/index.html` | 1 | |
| `channel/ui/index.html` | 1 | |

> `maintenance` 已在 `serve.go` 下线（路由不挂载），其 UI 页不处理。

**误伤处理**：`operate.html` 的「测试连接」`quickTest`、`upstream.html` 的 test-connection 本质是只读探测但用了 POST，会被后端 403。这类按钮**不加** `data-ops-write`，让只读用户仍可点——但需注意后端 gate 仍会 403。此为已知局限，本次不改后端方法语义（避免扩大范围）；如需只读用户可测连通，另开工单把 test 类接口 gate 豁免。**默认先按「测试类按钮也禁用」处理**（一致、简单），最终取舍在执行时确认。

### 动态渲染按钮的处理

`operate.html:160-161` 等在 JS 模板字符串里拼按钮。两种改法：
- 模板里直接给写按钮加 `data-ops-write`，渲染完再调 `OpsPerm.applyReadonly(tableRoot)`（每次重渲染都调，因新节点无 disabled 态）。
- 或渲染前先 `await OpsPerm.ready` 拿到 canWrite，模板里条件拼 `disabled`。

推荐前者：标记 + 重渲染后统一 apply，逻辑集中。

## 测试

### 后端（Go，testify）
文件：`internal/shell/server/server_test.go` 或新增 `nav_level_test.go`

- 只读用户 GET `/api/nav`：断言其可见项 `level=="read"`。
- 写用户：断言 `level=="write"`。
- 超管：所有项 `level=="write"`。
- `Authz==nil`：所有项 `level=="write"`。
- `datasource-monitor` 虚拟项 level 与 `datasource` 一致。

### 前端
无既有前端测试框架（纯原生 HTML/JS）。手动验证：
- 用只读账号登录，进 datasource 各 Tab：写按钮 disabled、title 提示；测试类按钮按最终取舍。
- 用写账号：按钮正常可点。
- 超管：全可点。

## 影响面 / 风险

- 后端仅加字段，向后兼容（旧前端忽略新字段）。
- embed 子页拉 nav 会多一次请求；用一次性 Promise 缓存规避重复。
- 不改任何后端权限判定逻辑与 gate，数据安全性不变。
- 不触碰 nеw-аρi / QuаntumΝоuѕ 受保护标识。

## 执行顺序

1. 后端 `server.go` 加 level + 测试，`go test` 通过。
2. `shell-nav.js` 加 `OpsPerm` + `loadPerms` + `applyReadonly`。
3. datasource 三 Tab + monitor/linked 页标记按钮 + 调 apply（问题最集中，先做验证闭环）。
4. 其余 feature 页（modeltest/logdegrade/alert/sqltpl/channel）同法铺开。
5. 手动 QA 三种角色。

## 执行状态

- [x] 步骤 1 后端 level + `nav_level_test.go`，`go test ./internal/shell/server/...` 通过。
- [x] 步骤 2 `shell-nav.js` `OpsPerm`（`ready/level/canWrite/applyReadonly`），`applyReadonly` 支持选择器串/DOM 元素/全文档三态；`shell.css` 加 `.ops-readonly-disabled`（表单控件用原生 disabled，非控件用 `pointer-events:none`）。
- [x] 步骤 3 datasource：upstream / monitor / linked / operate 标记写按钮 + 动态渲染后 `applyReadonly(mount)` + init 全页 `applyReadonly()`。
- [x] 步骤 4 其余：channel / sqltpl / modeltest / logdegrade / alert / maintenance 同法铺开。纯查看动作（详情抽屉、选用、alert 预览、刷新）保留可点。
- [ ] 步骤 5 三角色手动 QA（待人工执行）。

纯只读看板页（benchmark / chquality / dashboard / logaggr / tokenaggr / datasource index/view）无写操作，未改动。`go build ./...` 通过。
