# ops-site 设计复盘后续迭代 — 设计文档

> 日期：2026-06-11
> 范围：基于 `ops-site/docs/design-review-20260611.md` P0+P1 共 12 项的可实施设计
> 编排：4 批主题化迭代
> 依据：复盘文档逐路由代码核对（路由树、recent commits、关键 bug 定位均已现场复核与文档一致）

---

## 0. 目标与不变量

**目标**：把复盘报告 §1-6 暴露的六类问题——信息架构、鉴权体验、组件分裂、数据流、加载空态、URL 状态——按 4 批主题化迭代收敛到一致状态。

**范围边界**：
- 包含：复盘 P0（5 项）+ P1（7 项）。
- 不包含：P2/P3 共 7 项（报错大屏改造、Balance 站点 CRUD UI、FilterBar 扩展、ModelTest 安全 Dialog、移除 i18next、补冒烟测试、alert-config kind 枚举）。
- 不引入暗色主题。
- 不替换核心库（保留 TanStack Router/Query、Tailwind、Base UI、recharts）。
- 不改后端契约（4 批均不要求后端配合）。

**不变量**（每批结束都必须满足）：

1. 路由表（最终态）只有一个 `/audit`；所有可达页面都进侧栏，或显式 EmptyState 标"建设中"。
2. `lib/http.ts`（API）/`lib/health.ts`（ops-site 自检）是仅有的两条 fetch 出口；禁手写 `fetch(...)`。
3. 全站 Modal/Drawer 只允许 `composite/Drawer` 与 `ui/Dialog` 两条路径，禁手写。
4. Tailwind tokens（`tokens.css` 的 `slate-*` 系）是唯一灰色板，禁出现 `bg-gray-*`。
5. 所有列表页筛选/分页进 URL（用 TanStack Router `validateSearch`）。
6. 每批 PR 必须 `bun run lint && bun run test && bun run build` 全绿。

**4 批主题与依赖**：

| 批 | 主题 | 涉及复盘项 | 串/并 |
|---|---|---|---|
| 1 | 快赢与脚手架 | P0-1 ~ P0-5 + 抽 PageHeader | 串行（基础） |
| 2 | 鉴权与登录体验 | P1-6 + P1-7 | 串行（依赖批 1 PageHeader） |
| 3 | 组件收敛与设计系统统一 | P1-8 + P1-9 + P1-12 | 可与批 4 并行 |
| 4 | 数据流与 URL 状态 | P1-10 + P1-11 | 可与批 3 并行（合并时批 3 先） |

---

## 1. 批 1 快赢与脚手架

**目标**：清掉所有低风险信息架构与体验问题，并抽出 `PageHeader` 给后续批用。

### 1.1 修 base path bug

`routes/dashboard/index.tsx:124` 的 `HealthCard` 内 `fetch('/health')` 在 `BASE_PATH='/ops'` 同域反代下会打到主站根。

- 新建 `web/src/lib/health.ts`，导出 `getOpsHealth()`：内部 `fetch(\`${BASE_PATH}/health\`)`，不带 `Authorization`。
- 不在 `lib/apiFetch.ts` 上加 `skipAuth`/`baseOverride` 旁路开关——`apiFetch` 是认证 API 入口，加旁路会污染语义。
- `HealthCard` 改 import `getOpsHealth`（react-query 包装在批 4 §4.2 完成）。

### 1.2 删 `/audit` 占位路由

- 直接删 `web/src/routes/_admin/audit.tsx` 文件。
- 重新生成 `routeTree.gen.ts`（`bun run dev` 自动生成或 `bunx tsr generate`）。
- 验证：`grep -n "'/audit'" web/src/routeTree.gen.ts` 只剩一处定义。

### 1.3 侧栏补告警入口 + sql-templates EmptyState

- `Sidebar.tsx` 运维组追加 `{ to: '/alert-config', label: '告警配置', icon: BellRing }`，并补 `{ to: '/sql-templates', label: 'SQL 模板', icon: Database }`。
- `routes/_admin/sql-templates.tsx` 改为渲染：

  ```tsx
  <EmptyState
    title="SQL 模板（建设中）"
    description="只读 SQL 模板浏览，W1 范围交付"
  />
  ```

### 1.4 首页 redirect + Topbar 身份与环境

**首页**：
- `routes/index.tsx` 在 `beforeLoad` 中 `throw redirect({ to: '/dashboard' })`。

**Topbar**（数据源批 2 §2.5 会再次升级为 router context）：
- 删硬编码"V1 开发环境"；改为 `import.meta.env.DEV` 时显示灰色"开发环境"徽章。
- 新增身份块：`UID {uid} · {role}`，`role` 由 `lib/auth.ts` 新增 `resolveAuthSource(): 'token' | 'cookie'` 决定（`localStorage['admin_token']` 有 → token，否则 cookie）。徽章颜色 token=蓝、cookie=琥珀。
- 退出按钮在 cookie 模式下文案改为"退出 ops-site"，并 toast 一次"主站会话仍有效，需主站登出"。

### 1.5 抽 `composite/PageHeader` + 渠道详情套用

新增 `web/src/components/composite/PageHeader.tsx`：

```tsx
type Props = {
  title: ReactNode;
  subtitle?: ReactNode;
  back?: { to: string } | { onClick: () => void };
  actions?: ReactNode;
};
```

- `back.to` 优先（router `<Link>`），否则 `onClick`（用于浏览器返回）。
- 顺手套到 `channel/$id`、`dashboard`、`balance`、`audit` 四页顶部。

### 1.6 测试

- `composite/PageHeader.test.tsx`：渲染 + back link + actions 插槽。
- `features/channel/__tests__/ChannelDetailPage.test.tsx` 补"返回链接"渲染断言。
- 现有 `routes/audit` vitest 套件跑通——验证删占位路由不破坏 `/audit` 命中。

### 1.7 风险与回滚

- 1.2 重新生成 `routeTree.gen.ts` 时若手动改过该文件需 stash；当前 `routeTree.gen.ts` 是 generated，未观察到人工改动。
- 1.5 给四页统一套 PageHeader 工期紧时可只给 `channel/$id`；其余三页的 PageHeader 推到批 3 §3.5 规范一并落地。
- 1.4 Topbar 的 `resolveAuthSource()` 是新增导出，需补单测覆盖 token/cookie 分支。

### 1.8 完成标志

- `bun run lint && bun run test && bun run build` 全绿；
- 浏览器 Network 中 `/health` 请求路径为 `/ops/health`；
- 侧栏全部入口可达；
- QA 走 12 条路由烟测无回归。

---

## 2. 批 2 鉴权与登录体验

**目标**：消除未登录闪屏、修 401 hack、登录页无损增强、Topbar 身份对接 `_app` 守卫产物。

### 2.1 引入 pathless layout `_app.tsx`

新建 `web/src/routes/_app.tsx`：

```tsx
export const Route = createFileRoute('/_app')({
  beforeLoad: ({ location }) => {
    const creds = readCredentials();
    const hasCookieHint = !!document.cookie.match(/(?:^|; )session=/);
    if (!creds && !hasCookieHint) {
      throw redirect({
        to: '/auth/login',
        search: { redirect: location.href, reason: 'unauthenticated' },
      });
    }
  },
  component: () => <AppShell><Outlet /></AppShell>,
});
```

迁移：除 `routes/auth/*` 外，所有路由文件移到 `routes/_app/` 目录下（TanStack Router pathless layout 约定）。`routeTree.gen.ts` 自动重建。`__root.tsx` 退化为只渲染 `<Outlet />`。

登录页/forbidden 因不在 `_app` 下脱离 AppShell，删 `login.tsx` 中 `fixed inset-0 z-50` 遮罩 hack。

### 2.2 401 改 router 跳转

`lib/http.ts`：

```ts
let unauthorizedHandled = false;
function handle401(reason: 'expired') {
  if (unauthorizedHandled) return;
  unauthorizedHandled = true;
  clearCredentials();
  routerRef.current?.navigate({
    to: '/auth/login',
    search: {
      redirect: window.location.pathname + window.location.search,
      reason,
    },
  }).finally(() => { unauthorizedHandled = false; });
}
```

403 同理跳 `/auth/forbidden`，`search.attempted` 携带被拒访问的路径。

`routerRef` 处理循环引用：新建 `lib/router.ts` 暴露 `routerRef = { current: null as Router | null }`；`main.tsx` 创建 router 后立即赋值；`http.ts` 通过 `routerRef.current?.navigate(...)` 调用。

### 2.3 登录页无损增强

`routes/auth/login.tsx`（令牌表单保持常驻主位）：

1. 顶部新增提示横幅，根据 `useSearch().reason` 选文案：
   - `unauthenticated`：未登录或会话不存在。
   - `expired`：会话已过期，请重新登录。
2. 表单上方新增静默 cookie 探活横幅：进页时调用 `GET /api/v1/user/self`（不发 `Authorization`，仅 cookie），200 即显示"检测到主站会话，一键进入"按钮，点击后 router 跳到 `redirect` 或 `/dashboard`；失败不显示任何东西。
3. uid 字段：`useEffect` 中 `resolveUid()` 仅填空白项（与现有 dev 预填同语义）。

### 2.4 forbidden 页升级

`routes/auth/forbidden.tsx`：

- 显示当前 uid 与登录方式（"以 UID {uid} · 令牌登录被拒访问 {attempted}"）。
- 三个按钮：返回上一页（`router.history.back()`）、切换账号（清凭据后跳 login）、回到首页。
- 裸 `<a>` 全改 router `<Link>`。

### 2.5 Topbar 接入身份（承接批 1 §1.4 的渐进升级）

批 1 §1.4 已把 Topbar 的身份徽章用 `localStorage` 直读实现——本批第二次动这个文件，把数据源升级到 router context，避免每次重渲染都直读 localStorage：

- 身份从 `_app` 注入 router context（`createRootRouteWithContext<{ auth: AuthState }>`）。
- Topbar 通过 `useRouteContext()` 读，渲染逻辑不变（UI 由批 1 已落地）。

### 2.6 测试

- `routes/_app.test.tsx`：未登录访问 `/dashboard` 触发 redirect，search 含 `redirect` 与 `reason`。
- `lib/http.test.ts`：模拟 401 触发 `routerRef.navigate`；连续两个 401 验证单飞锁只跳一次。
- `routes/auth/login.test.tsx`：reason=expired 显示横幅；cookie 探活成功显示一键进入按钮。

### 2.7 风险与回滚

- pathless layout 是批量文件移动，回滚预案：保留旧 `__root.tsx` 在分支前一个 commit；移动文件单独成一个 commit，便于 revert。
- `routerRef` 初始化时序：第一个请求理论上在 router 挂载之后才发；如观察到时序异常，`http.ts` 兜底用 `window.location.href` 同步跳转。
- cookie 探活 endpoint：`/api/v1/user/self` 与现有 `lib/auth.ts` cookie 回退逻辑一致，沿用即可；如该端点不可用，改用 `GET /api/v1/dashboard/self` 等已知存在端点。

### 2.8 完成标志

- 未登录访问 `/dashboard` 直接跳 login（无闪屏）；
- 401 跳转无 toast+1.5s 延迟；
- 登录页能并排显示"会话过期"横幅与令牌表单；
- Topbar 显示 `UID 1 · 令牌登录` 徽章；
- `grep -rn "setTimeout" web/src/lib/http.ts` 无命中。

---

## 3. 批 3 组件收敛与设计系统统一

**目标**：把"四套 Modal、两套 Pagination、两套 StatCard、两种灰色板、三种加载态"收敛到 composite 层一套真相。

### 3.1 删 token 私有 Pagination

- 删除 `web/src/features/token/components/Pagination.tsx`。
- `routes/token/index.tsx` 改 import `components/composite/Pagination`。
- prop 差异以 composite 标准为准（`page/pageSize/total/onPageChange`），改 token 页调用方而非反向。
- ">5000 截断警告"能力下沉到 composite/Pagination 作为 `truncatedAt?: number` 可选 prop；如评审认为污染共享组件，改为 token 页在 Pagination 外层叠一行警告（不下沉）——这条作为评审决策点，不阻塞主线。

### 3.2 dashboard 改用 composite/StatCard

- 删 `routes/dashboard/index.tsx` 第 29-60 行内嵌 StatCard。
- 全部 4 张卡改 import `composite/StatCard`。
- 内嵌版独有能力（如 footer/hint）补进 composite/StatCard，不在调用方手写。

### 3.3 三套手写 Modal/Drawer 收敛

迁到 `components/composite/Drawer`：

- `routes/_admin/alert-config/index.tsx` 编辑抽屉
- `features/portal/EditModal.tsx`
- `features/balance/ThresholdEditModal.tsx`

迁移要点：

- 沿用 token 详情页 `<Drawer open onOpenChange title footer>` 形态。
- 表单内核（`react-hook-form`）不动，只换外壳。
- 关闭语义统一：ESC、点击遮罩、关闭按钮三种都走 `onOpenChange(false)`；表单 dirty 时弹 `confirm('放弃修改？')`，复用 `lib/confirm.ts`（铁律 8）。

副产物：在 `ops-site/CLAUDE.md` 新增前端铁律——"新页面禁止手写 modal/drawer/pagination/statcard，必须用 composite 层；如能力不足，先扩展 composite 而非分叉"。

### 3.4 Balance 去 `balance.css` 迁 Tailwind tokens

- 删除 `features/balance/balance.css`。
- `BalancePage.tsx`、`StationCard.tsx` 等 `className` 全改 Tailwind 原子类，色板用 `slate-*`。
- 加载态改 `ui/Skeleton`（卡片骨架，3-4 占位卡）。
- 错误态改 `EmptyState` + 重试。
- 现有"按状态排序"、"60s 轮询"、"手动刷新"逻辑不动。

### 3.5 加载/空态规范落地

新建 `ops-site/docs/ui-conventions.md`，规范如下：

| 场景 | 加载 | 错误 | 空态 |
|---|---|---|---|
| 表格类 | `DataTable` 自带 skeleton | `EmptyState` + 重试 + 错误摘要 | `EmptyState` + 行动按钮 |
| 卡片/详情类 | `ui/Skeleton` | `EmptyState` + 重试 | `EmptyState` + 行动 |
| 全页 | 同卡片类 | 同卡片类 | 同卡片类 |

涉及落地（仅本批改到的）：token、balance、portal 浏览页。其余按"改到再修"原则不主动碰。

portal 浏览页空态补 action：`<EmptyState ... action={<Link to="/portal-links">去添加入口</Link>} />`。

### 3.6 测试

- `composite/Pagination.test.tsx`：补 `truncatedAt` 行为（如下沉）。
- `composite/Drawer.test.tsx`：补 dirty 关闭确认断言。
- `routes/dashboard.test.tsx`（新）：4 张 StatCard 渲染 + 单卡 error 态独立。
- `features/balance/__tests__/BalancePage.test.tsx`（新）：渲染 + skeleton + 空态行动。
- 现有 alert-config / portal AdminPage / token 测试套件全绿（验证 Drawer/Pagination 替换无回归）。

### 3.7 风险与回滚

- 3.4 Balance 迁 Tailwind 是本批改动量最大的；建议拆成本批最后一个 commit，便于 revert。
- 3.3 三处手写 Modal 形态各异，迁移时需"形似 token 详情 Drawer"，不发明第三种风格。
- 3.1 `truncatedAt` 下沉与否作为评审决策点。

### 3.8 完成标志

- `grep -rn "Pagination" web/src/features/token/components/` 无私有实现；
- `grep -rn "balance.css" web/src/` 无命中；
- `grep -rn "bg-gray-" web/src/` 无命中；
- 原本手写 Modal 三处全部用 composite/Drawer；
- token、balance、portal 三页加载/错误/空态符合规范表。

---

## 4. 批 4 数据流与 URL 状态

**目标**：手写 fetch 孤儿统一到 react-query；channel/modeltest-history/audit 三页筛选/分页迁到 URL 状态。

### 4.1 ErrorPanel 迁 react-query

`features/channel-errors/components/ErrorPanel.tsx`：

- 删 `useState/useEffect/cancelled` 三件套。
- 改 `useQuery({ queryKey: ['channel-errors', channelId, timeRange, source], queryFn, refetchInterval: 30_000 })`。
- 错误态用 `EmptyState + 重试`。
- 色板 `bg-gray-*` → `bg-slate-*`（孤儿清理）。
- 时间窗/来源过滤用 `composite/FilterBar` tabs 能力。
- 单渠道"恢复"补 `lib/confirm.ts` 二次确认。

### 4.2 HealthCard 迁 react-query

承接批 1 §1.1 已建的 `getOpsHealth`，包入 react-query：

```ts
useQuery({ queryKey: ['ops-health'], queryFn: getOpsHealth, refetchInterval: 30_000 });
```

与其他 3 张卡的 loading/error/重试行为一致。

### 4.3 channel 列表 URL 状态

`routes/channel/index.tsx` 加 `validateSearch`：

```ts
const channelSearchSchema = z.object({
  q: z.string().optional(),
  type: z.string().optional(),
  group: z.string().optional(),
  status: z.enum(['all', 'enabled', 'disabled']).optional(),
});
```

筛选/搜索从组件 state 迁到 `useSearch()`，更新走 `router.navigate({ search: (prev) => ({ ...prev, q: ... }) })`。

注意：channel 列表当前后端固定 `limit=1000`、无客户端分页。本次只迁筛选/搜索，不引入分页 search 字段（分页改造列在复盘 P2，超出本次范围）。

### 4.4 modeltest history URL 状态

`routes/modeltest/history.tsx` 同模板：迁 `q/status/from/to/page/pageSize` 到 `validateSearch`。`composite/Pagination` search 字段命名与 audit 一致（`page/pageSize`）。

### 4.5 audit URL 状态

`routes/audit/index.tsx` 同模板：迁 `actor/actor_kind/object/action/from/to/page/pageSize`。

交互模式（评审决策点）：
- **默认（推荐）**：onChange debounce 300ms 后写入 URL，与 channel/modeltest-history 一致，无"应用"按钮的隐式提交。
- 备选：保留 react-hook-form，仅在"应用筛选"按钮点击时一次性写入 URL。

### 4.6 抽 `useUrlSearchState` hook（可选）

三页 search 写入逻辑相似，可抽：

```ts
function useUrlSearchState<T>(route: ...): [T, (patch: Partial<T>) => void];
```

不阻塞批 4 完成；如引入意外 re-render 风险，回退为各页直接调 `navigate`。

### 4.7 测试

- `features/channel-errors/__tests__/ErrorPanel.test.tsx`：mock `useQuery`，断言 loading/error/data 三态、重试触发 refetch、恢复操作触发 confirm。
- `routes/channel/__tests__/ChannelList.url-state.test.tsx`：渲染 `/channel?q=foo&status=enabled`，断言 FilterBar 反映状态；触发筛选变更，断言 URL 更新。
- `routes/audit/__tests__/AuditPage.url-state.test.tsx`：同上。
- `routes/modeltest/__tests__/HistoryPage.test.tsx`（已有）：补 URL state 用例。

### 4.8 风险与回滚

- 4.5 audit 输入即写 URL 会改变交互节奏，作为评审决策点；保守可选"应用"按钮模式。
- 4.6 hook 抽取可选，不阻塞主线。

### 4.9 完成标志

- `features/channel-errors/components/ErrorPanel.tsx` 无 fetch 相关 state；
- `grep -rn "fetch('/health')" web/src/` 无命中；
- channel/modeltest-history/audit 三页刷新不丢筛选；URL 可分享；
- `grep -rn "bg-gray-" web/src/` 仍为零。

---

## 5. 批间依赖与并行性

```
批 1 ──> 批 2
       │
       └──> 批 3 ─┐
              │   ├─> 合并（批 3 先）
              批 4 ─┘
```

- 批 1 提供 PageHeader → 批 3 dashboard/balance/audit 套用。
- 批 2 提供 `routerRef` 与 `_app` 守卫 → 批 4 401 处理已干净。
- 批 3 立"composite 唯一真相"前端铁律 → 批 4 写 ErrorPanel 时按规收敛。
- 批 1/2 必须串行（修地基）；批 3/4 可并行。合并时批 3 先、批 4 rebase（dashboard、audit 两文件可能冲突）。

---

## 6. 验收清单（4 批合并后整体）

- [ ] `routeTree.gen.ts` 中 `/audit` 仅一处定义。
- [ ] 浏览器 Network 中 `/health` 路径为 `/ops/health`。
- [ ] 侧栏全部入口（含告警配置、SQL 模板）可达。
- [ ] 未登录访问 `/dashboard` 直接 redirect 到 `/auth/login`，无闪屏；登录后 redirect 回原路径。
- [ ] 401 触发无 toast+1.5s 延迟；并发 401 只跳一次。
- [ ] 登录页"会话过期"横幅 + 静默 cookie 探活 + 令牌表单常驻三态共存。
- [ ] Topbar 显示 `UID {n} · {token|cookie}` 身份徽章；DEV 模式才显示"开发环境"。
- [ ] `grep -rn "balance.css\|bg-gray-" web/src/` 无命中。
- [ ] 三处手写 Modal/Drawer 全部迁到 composite/Drawer。
- [ ] dashboard 4 张卡用 composite/StatCard。
- [ ] token、balance、portal 三页加载/错误/空态符合 `ui-conventions.md`。
- [ ] channel/modeltest-history/audit 三页 URL 可分享、刷新不丢筛选。
- [ ] ErrorPanel/HealthCard 全部基于 react-query。
- [ ] 4 批 PR 全部 `bun run lint && bun run test && bun run build` 全绿。

---

## 7. 评审决策点（实施前需确认）

1. 批 3 §3.1：`truncatedAt` 是否下沉到 composite/Pagination？
2. 批 4 §4.5：audit 筛选是 onChange debounce 还是"应用"按钮？
3. 批 1 §1.5：PageHeader 套用范围是 channel/$id 一页还是同步落地 dashboard/balance/audit 四页？

这三条不影响整体方向；实施每批前对应单元开工时再做最终决策。
