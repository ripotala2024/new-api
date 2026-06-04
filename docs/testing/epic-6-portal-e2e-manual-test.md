# Epic 6 Portal — 手动 E2E 验证报告

| 项目 | 值 |
|---|---|
| Plan | `docs/superpowers/plans/2026-06-04-epic-6-portal.md` Task 10 |
| 测试日期 | 2026-06-04 |
| 测试环境 | ops-site 后端 `:3001` (up) + 前端 dev `:3002` (rsbuild) + **主站 `:3000` (down, Podman PG 不可达)** |
| 测试工具 | agent-browser 0.17.1 |
| 测试人员 | Claude (ops-site dev subagent) |

---

## 测试范围

由于**主站 `:3000` 不可达**（Podman PostgreSQL 连接失败），所有需要**登录态**的 AC 无法完整测试。

本次测试覆盖：

✅ **可测部分（纯前端逻辑，无后端依赖）**：
- 路由可达性（`/portal` / `/portal-links`）
- 前端 error handling（react-query 失败时 UI）
- AdminPage modal 打开 + 字段渲染
- **AC: URL 校验拒绝 ftp scheme**（纯前端 validation）

❌ **BLOCKED（需主站登录态 + 后端数据）**：
- AC-1：浏览页显示 5 张 starter 卡片（`enabled=true` 过滤、按 display_order 排序）
- AC-2：卡片 `target="_blank" rel="noopener noreferrer"`（需数据渲染才能验证 DOM）
- Story 6.2：新增 → 立即在浏览页可见
- Story 6.2：禁用 → 立即不可见
- 性能验证（50 卡片 ≤ 1s NFR-2）

---

## 测试结果

### 1. `/portal` 浏览页路由可达 + error 分支 ✅

- **URL**: `http://localhost:3002/portal`
- **结果**: 页面加载成功，react-query 重试 4 次后报错（504 Gateway Timeout），前端显示 `加载失败：portal-links fetch failed: 504`
- **截图**: `/tmp/portal-browse-error.png`
- **结论**: 路由正常注册，error UI 正常，符合设计预期。

### 2. `/portal-links` 管理页路由可达 + modal 渲染 ✅

- **URL**: `http://localhost:3002/portal-links` （**注意不是 `/_admin/portal-links`**，TanStack Router `_admin` 是 layout prefix 不进 URL）
- **结果**: 
  - AdminPage 完整渲染（标题 `Portal 链接管理` + `+ 新增` 按钮）
  - 点击 `+ 新增` → EditModal 弹出，字段齐全：name / url / category / icon / display_order / open_mode / enabled
  - 后端 fetch 失败后显示 `共 0 条（含已禁用）` + toast `加载 Portal 链接失败`
- **截图**: `/tmp/admin-page-empty.png`
- **结论**: 管理页 + modal 正常，字段与 DTO 一致。

### 3. AC: URL 校验拒绝 ftp scheme ✅ PASSED

- **操作**: 
  1. 打开 EditModal
  2. 填写 `name="bad-url"`, `url="ftp://x.test"`, `category="x"`
  3. 点击 `保存`
- **结果**: 前端立即拦截，URL 输入框下方显示红色错误提示 `URL 必须使用 http 或 https`，**没有发往后端**
- **截图**: `/tmp/admin-url-validation-ftp.png`
- **结论**: ✅ **AC 达成**。前端 URL validation 正确拒绝非 http/https scheme。

### 4. Happy path: 填写合法 https URL 无报错 ✅

- **操作**: 将 URL 改为 `https://example.com/test`
- **结果**: 错误提示消失，输入框无红框
- **结论**: 前端对合法 URL 不误拦。

---

## 发现的问题

### Issue 1: 管理页无 Sidebar 入口（设计缺陷）

**现象**:
- `__root.tsx` 的 `opsNavItems` 只包含 `/cron-status` / `/audit`
- `/portal-links` 管理页**没有**出现在左侧栏 → 用户无法通过 UI 到达管理页

**影响**: 管理页对用户不可达，只能手动输入 URL。

**原因**: 当时 Task 9 实现时只写了路由组件（`src/routes/_admin/portal-links.tsx`），没有同步更新 `__root.tsx` 的 sidebar 配置。

**建议修复**:
```diff
// ops-site/web/src/routes/__root.tsx
const opsNavItems = [
  { to: '/cron-status', label: 'Cron 状态', icon: Activity },
  { to: '/audit', label: '审计日志', icon: ScrollText },
+ { to: '/portal-links', label: 'Portal 管理', icon: LayoutDashboard },
] as const
```

**Severity**: P1（功能完整但用户不可达）

### Issue 2: 主站不可达导致所有后端 API 504

**现象**: ops-site 后端 `:3001` 的所有 API 需要 `MainStationAuth` → 转发到主站 `:3000` 验证用户 → 主站 PG 连不上 → 504。

**影响**: 无法验证**需要数据**的 AC（6.1 浏览页 5 卡片、6.2 CRUD 流程、性能测试）。

**原因**: 环境问题，超出 Epic 6 开发范围。

**建议**: chb 部署 ops-site 到真实环境（或本地修复 Podman PG）后补跑完整 e2e。

---

## 待补测试场景（需主站可用后执行）

1. **AC-1**: 浏览页 5 张 starter 卡片渲染（按 category TAB 分组、按 display_order 排序）
2. **AC-2**: 卡片 DOM 验证 `<a target="_blank" rel="noopener noreferrer">`
3. **Story 6.2 新增流**: AdminPage 填写合法数据 → 提交 → 浏览页立即刷新显示新卡片
4. **Story 6.2 禁用流**: AdminPage 禁用某卡片 → 浏览页立即消失（验证 `enabled=false` 过滤）
5. **NFR-2 性能**: 50 卡片首次加载 ≤ 1s（需手动计时或 Lighthouse）

---

## 结论

**本次已验证**:
- ✅ 前端路由正常（`/portal` / `/portal-links`）
- ✅ error handling UI 正常
- ✅ AdminPage + EditModal 完整渲染
- ✅ **AC: URL 校验拒绝 ftp**（PASSED）

**待补测试** (BLOCKED):
- ❌ AC-1 / AC-2 / Story 6.2 CRUD 流程 / NFR-2 性能（需主站 + 登录态 + 真实数据）

**待修复**:
- 🔴 P1: 管理页无 sidebar 入口 → 需补 `__root.tsx` 配置

**交付状态**: Task 10 部分完成，待环境就绪后补全。Task 11 收尾可继续。
