# ops-site 复盘后续迭代 · 批 2 实施计划（鉴权与登录体验）

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 实施 ops-site 设计复盘后续迭代的批 2（鉴权与登录体验），消除未登录闪屏、修 401 同步跳转 hack、登录页 reason+cookie 探活并存、forbidden 页升级、Topbar 数据源升级到 router context。

**Architecture:** 新建 pathless layout `_app.tsx` 把 AppShell + 鉴权 guard 收口到一处；除 `routes/auth/*` 外所有路由迁到 `routes/_app/` 子目录（TanStack Router 文件路由约定，`tsr generate` 自动重建 `routeTree.gen.ts`）。`__root.tsx` 退化为只渲染 `<Outlet />` + Toaster。新建 `lib/router.ts` 暴露 `routerRef`，`http.ts` 通过它做 router 跳转，去掉 `setTimeout + window.location.href` hack。`_app.beforeLoad` 把已解析的 `auth: AuthState` 注入 router context，Topbar 通过 `useRouteContext()` 读取，避免重渲染时直读 localStorage。

**Tech Stack:** TanStack Router (file-based routing + `tsr generate`，pathless layout、router context)、axios（已含 `withCredentials: true`）、vitest + @testing-library/react、bun。

**Spec 引用：** `docs/superpowers/specs/2026-06-11-ops-site-design-review-iteration-design.md` §2。

**前置：** 批 1 已合（worktree 起点 `a41ef6fc0`），`lib/auth.ts` 已导出 `resolveUid`、`resolveAuthSource`、`saveCredentials`、`clearCredentials`、`TOKEN_KEY` 等；Topbar 已落地批 1 §1.4 的身份徽章 UI（数据源 localStorage 直读，本批 §2.5 升级）。

**关键架构决策（与 spec 微调，已记录）：**

1. **现存 `_admin` 嵌套到 `_app` 内**：当前 `routes/_admin.tsx` 是 pathless layout（运维子页带"运维子页"分隔头）。批 2 引入 `_app` 后会变成 `routes/_app/_admin.tsx` + `routes/_app/_admin/*`——TanStack Router 支持多层 pathless 嵌套，无需扁平化。
2. **`audit/`、`channel/`、`dashboard/`、`modeltest/`、`portal/`、`token/` 6 个子目录连同 `index.tsx`、`balance.tsx`、`_admin.tsx`、`_admin/` 整体迁入 `routes/_app/`**：仅顶层 `__root.tsx`、`auth/` 子目录原地不动。
3. **`AuthState` 类型由 `_app.tsx` 在 `beforeLoad` 计算并通过 router context 暴露**：`{ uid: string | null; source: 'token' | 'cookie' | null }`。null source 视为未登录由 guard 拦截，不会到达 Topbar。
4. **登录页脱离 AppShell**：`auth/*` 不在 `_app` 下，`login.tsx` 中现有的 `min-h-screen bg-slate-50 flex items-center justify-center` 容器即承担全屏定位（spec 中"删 fixed inset-0 z-50 遮罩 hack"在批 1 起点上已不存在裸 fixed 遮罩 — 验证后确认无需删，重点是登录页能渲染在干净 root 下）。
5. **`/api/v1/user/self` cookie 探活**：spec §2.7 已说明可改用 `/dashboard/self` 兜底；本 plan 实施时优先 `/user/self`，若探活失败 fallback 留 batch 后续观察（YAGNI）。

---

## 任务索引

1. **Task 1**：新建 `lib/router.ts` 暴露 `routerRef`（不动 main.tsx 与 http.ts，仅引入新文件 + 单测）
2. **Task 2**：迁移路由树到 `_app/` 目录（仅 `git mv` + 重新生成 `routeTree.gen.ts`，无逻辑变更）
3. **Task 3**：新建 `_app.tsx` pathless layout（含 guard + AppShell + AuthState context）+ `__root.tsx` 退化 + 单测
4. **Task 4**：`http.ts` 401/403 改 router 跳转 + 单飞锁 + 删 `setTimeout` hack + 单测
5. **Task 5**：登录页 `reason` 横幅 + cookie 探活一键进入 + 增量单测
6. **Task 6**：forbidden 页升级（uid + 三按钮 + router Link）+ 单测
7. **Task 7**：Topbar 数据源切到 router context（`useRouteContext`）+ 单测同步更新
8. **Task 8**：批 2 收尾验证（grep 验收、四关全绿）

---

## Task 1：新建 `lib/router.ts` 暴露 `routerRef`

**目的：** spec §2.2。`http.ts` 拦截器需调用 router 实例做跳转，但 `main.tsx` 又在创建 router 时 `import http`（间接通过 `lib/auth` 等），存在循环引用。提前用 `lib/router.ts` 中的 `routerRef = { current: null }` 解耦，`main.tsx` 创建 router 后赋值。

**Files:**
- Create: `ops-site/web/src/lib/router.ts`
- Test: `ops-site/web/src/lib/__tests__/router.test.ts`

注意：本任务**不**改 `main.tsx`、不动 `http.ts`，仅交付 ref 容器；Task 4 才把 http 拦截器接到这里、main.tsx 才赋值。这样切分是为了让 Task 1 完全独立可逆。

- [ ] **Step 1.1：写失败测试**

文件 `ops-site/web/src/lib/__tests__/router.test.ts`：

```ts
import { describe, it, expect, beforeEach } from 'vitest';
import { routerRef } from '@/lib/router';

describe('routerRef', () => {
  beforeEach(() => {
    routerRef.current = null;
  });

  it('初始 current 为 null', () => {
    expect(routerRef.current).toBeNull();
  });

  it('可被赋值并读出（导出引用持有者，非快照副本）', () => {
    const fakeRouter = { navigate: () => Promise.resolve() } as unknown as NonNullable<typeof routerRef.current>;
    routerRef.current = fakeRouter;
    expect(routerRef.current).toBe(fakeRouter);
  });
});
```

- [ ] **Step 1.2：运行测试确认失败**

```bash
bun run test src/lib/__tests__/router.test.ts --run
```

预期：FAIL，提示 `Cannot find module '@/lib/router'`。
- [ ] **Step 1.3：实现 routerRef**

文件 `ops-site/web/src/lib/router.ts`：

```ts
import type { Router } from '@tanstack/react-router';

/**
 * 全局 router 引用持有者。
 *
 * 用途：解耦 lib/http.ts 与 main.tsx 之间的循环引用——
 * - main.tsx：创建 router 后立即 `routerRef.current = router`
 * - http.ts：401/403 拦截器通过 `routerRef.current?.navigate(...)` 触发跳转
 *
 * 为何用 ref 容器：直接 `export let router` 需要消费方在使用时绑定到该模块的活引用，
 * 多文件互引入时 TS / bundler 可能把 router 当快照打包；ref 对象的属性读取永远走当前值。
 */
export const routerRef: { current: Router | null } = { current: null };
```

注意类型：用 `import type` 仅引类型，避免运行时把整个 `@tanstack/react-router` 打入 lib chunk。`Router` 在 ts 5.x + tsr v1 下是合法泛型导出。

- [ ] **Step 1.4：运行测试确认通过**

```bash
bun run test src/lib/__tests__/router.test.ts --run
```

预期：2 passed。

- [ ] **Step 1.5：跑全量 lint + typecheck + test + build**

```bash
bun run lint && bun run typecheck && bun run test --run && bun run build
```

预期：全绿（baseline 162 + 2 = 164 tests）。

- [ ] **Step 1.6：commit**

```bash
git add ops-site/web/src/lib/router.ts ops-site/web/src/lib/__tests__/router.test.ts
git commit -m "feat(ops-site/lib): 新增 routerRef 解耦 http 与 main 的循环引用

- routerRef = { current: Router | null }
- main.tsx（Task 3 落地）创建 router 后赋值
- http.ts（Task 4 落地）拦截器用 routerRef.current?.navigate() 跳转

依据 docs/superpowers/specs/2026-06-11-ops-site-design-review-iteration-design.md §2.2。"
```

---

## Task 2：迁移路由树到 `_app/` 目录（纯文件移动 + 路由树重建）

**目的：** spec §2.1。把除 `routes/auth/*` 外所有路由文件迁到 `routes/_app/` 子目录。本任务**不**新建 `_app.tsx`、**不**写 guard——仅做文件搬家 + `tsr generate`。Task 3 才建 `_app.tsx` 并填上守卫和 AppShell。

之所以拆成纯移动单 commit，是为了让 git 把它识别为 rename（`-M`）；任何逻辑变更与移动混在一起会让 diff 失去 rename 信息，回滚和评审都更难。

**Files（移动）：**
- Move（4 文件 + 6 目录整体迁入 `_app/`）：
  - `src/routes/_admin.tsx` → `src/routes/_app/_admin.tsx`
  - `src/routes/_admin/` → `src/routes/_app/_admin/`（含 cron-status.tsx / portal-links.tsx / sql-templates.tsx / alert-config/）
  - `src/routes/audit/` → `src/routes/_app/audit/`
  - `src/routes/balance.tsx` → `src/routes/_app/balance.tsx`
  - `src/routes/channel/` → `src/routes/_app/channel/`
  - `src/routes/dashboard/` → `src/routes/_app/dashboard/`
  - `src/routes/index.tsx` → `src/routes/_app/index.tsx`
  - `src/routes/modeltest/` → `src/routes/_app/modeltest/`（含 `__tests__/`、`sessions/`）
  - `src/routes/portal/` → `src/routes/_app/portal/`
  - `src/routes/token/` → `src/routes/_app/token/`

**保持不动：**
- `src/routes/__root.tsx`
- `src/routes/auth/` 整个子目录（login.tsx + forbidden.tsx）

**会被自动重写：**
- `src/routes/routeTree.gen.ts`（`tsr generate` 触发）

注意：本任务暂不创建 `_app.tsx`。tsr generate 在没有 `_app.tsx` 但有 `_app/` 目录的情况下行为：会把 `_app/` 视作"前缀目录"——这会导致路由 ID 全部带 `_app` 段（如 `/_app/dashboard/`）但 path 仍然是 `/dashboard/`（pathless layout 约定，下划线开头不进 url）。这是 Task 3 引入 `_app.tsx` 时正好需要的形状。

如 Task 2 完成后跑 dev / test，路由功能完全等价（path 不变，仅 ID 变），所有现有测试应照常通过。

- [ ] **Step 2.1：用 git mv 做文件搬家**

工作目录 `ops-site/web/`：

```bash
mkdir -p src/routes/_app
git mv src/routes/_admin.tsx src/routes/_app/_admin.tsx
git mv src/routes/_admin src/routes/_app/_admin
git mv src/routes/audit src/routes/_app/audit
git mv src/routes/balance.tsx src/routes/_app/balance.tsx
git mv src/routes/channel src/routes/_app/channel
git mv src/routes/dashboard src/routes/_app/dashboard
git mv src/routes/index.tsx src/routes/_app/index.tsx
git mv src/routes/modeltest src/routes/_app/modeltest
git mv src/routes/portal src/routes/_app/portal
git mv src/routes/token src/routes/_app/token
```

**预期 `git status`：** 13 项 renamed（10 行 git mv 调用，但 modeltest/`__tests__/` 与 `sessions/` 子目录跟随父目录被一并 mv，rename 在 git 里记录的是子文件）。

```bash
git status -s
```

应只看到 `R` 行（renamed）+ 一个 `M src/routes/routeTree.gen.ts`（在下一步生成后）。

- [ ] **Step 2.2：触发 tsr generate（重建 routeTree.gen.ts）**

项目用 `@tanstack/router-plugin/rspack`，dev/build 都自动触发；但要在不跑 dev 的情况下显式重建，最稳的方式是跑一次 lint（不做生成）+ 一次 build：

```bash
bun run build 2>&1 | tail -10
```

build 期间 plugin 会重写 `src/routeTree.gen.ts`。注意：本仓库已把 `routeTree.gen.ts` 提交进 git（不在 `.gitignore`），所以 build 后用 `git diff src/routeTree.gen.ts` 能看到变化。

- [ ] **Step 2.3：验证 routeTree.gen.ts 形状**

```bash
grep -nE "^const .*RouteImport = createFileRoute|id: '/_app" src/routeTree.gen.ts | head -30
```

预期：所有原 `/_admin/...`、`/audit/`、`/channel/...` 等路由 id 现在都形如 `/_app/_admin/cron-status` 或 `/_app/audit/`，且 `path: '/'` / `path: '/audit/'` / `path: '/_admin/cron-status'` 等真实 url 段保持不变。

`auth/login` 与 `auth/forbidden` 不应有 `_app` 前缀（保持 `/auth/login`、`/auth/forbidden`）。

- [ ] **Step 2.4：跑全量 lint + typecheck + test + build**

```bash
bun run lint && bun run typecheck && bun run test --run && bun run build
```

预期：全绿（仍 164 tests，所有现有路由相关测试因 path 不变仍 PASS；moveltest 的 `__tests__/` 因为 `vi.mock('@tanstack/react-router', ...)` 直接 mock 了 `createFileRoute`，对路由树形状不敏感）。

如有失败：核查 `tsr generate` 是否在 build 期间触发；必要时重新跑 build 一次。
- [ ] **Step 2.5：commit（保留 rename 信息）**

```bash
git add -A src/routes
git commit -m "refactor(ops-site/routes): 迁移路由树到 _app/ 子目录（pathless layout 准备）

除 routes/auth/* 外所有路由文件搬到 routes/_app/，为 §2.1 的 _app.tsx
guard 落地铺路。本 commit 仅 git mv + routeTree.gen.ts 重生成，无逻辑变更。

依据 docs/superpowers/specs/2026-06-11-ops-site-design-review-iteration-design.md §2.1。"
```

git 应自动用 rename 检测（`-M50` 默认），`git show --stat` 应显示 `R100`。

---

## Task 3：新建 `_app.tsx` pathless layout（guard + AppShell + AuthState context）

**目的：** spec §2.1 + §2.5。把鉴权 guard 收口到 `_app.beforeLoad`，AppShell 上移到 `_app.tsx` 渲染（取代 `__root.tsx` 中的 AppShell）；同时把当前用户身份注入 router context，Topbar 后续（Task 7）从 context 读取。

**Files:**
- Create: `ops-site/web/src/routes/_app.tsx`
- Modify: `ops-site/web/src/routes/__root.tsx`（退化为只渲染 `<Outlet />`）
- Modify: `ops-site/web/src/main.tsx`（router context 类型注入 + `routerRef.current` 赋值）
- Test: `ops-site/web/src/routes/__tests__/_app.test.tsx`

**AuthState 类型定义放哪：**
- 新增到 `lib/auth.ts`（已是身份相关 helper 集合，最自然归属）：

  ```ts
  export interface AuthState {
    uid: string | null;
    source: AuthSource | null; // null 表示未登录
  }

  export function resolveAuthState(): AuthState {
    const uid = resolveUid();
    if (!uid) return { uid: null, source: null };
    return { uid, source: resolveAuthSource() };
  }
  ```

  注意：`resolveAuthSource()` 当前在无 token 时返回 `'cookie'`（见批 1 §1.4 实现）；新 `resolveAuthState` 把"未登录"显式表达为 `source: null`，避免下游误判 cookie 模式。

- [ ] **Step 3.1：写失败测试 — `_app.test.tsx`**

文件 `ops-site/web/src/routes/__tests__/_app.test.tsx`：

```tsx
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { Route as AppRoute } from '@/routes/_app';

// 项目惯例：mock createFileRoute 让模块可加载且暴露 opts
vi.mock('@tanstack/react-router', async () => {
  const actual = await vi.importActual<typeof import('@tanstack/react-router')>(
    '@tanstack/react-router',
  );
  return {
    ...actual,
    createFileRoute: () => (opts: unknown) => opts,
  };
});

describe('_app route guard', () => {
  beforeEach(() => {
    localStorage.clear();
    document.cookie = '';
  });

  it('未登录访问任意页面 → 抛 redirect 到 /auth/login，search 含 redirect+reason', () => {
    const opts = AppRoute as unknown as {
      beforeLoad: (ctx: { location: { href: string } }) => void;
    };
    expect(() =>
      opts.beforeLoad({ location: { href: '/dashboard' } }),
    ).toThrow();
    try {
      opts.beforeLoad({ location: { href: '/dashboard' } });
    } catch (err) {
      // TanStack Router 的 redirect() 抛出含 to/search 的对象
      const e = err as { to?: string; search?: { redirect?: string; reason?: string } };
      expect(e.to).toBe('/auth/login');
      expect(e.search?.redirect).toBe('/dashboard');
      expect(e.search?.reason).toBe('unauthenticated');
    }
  });

  it('localStorage 有 access_token → 不跳转', () => {
    localStorage.setItem('access_token', 'tk-test');
    localStorage.setItem('uid', '1');
    const opts = AppRoute as unknown as {
      beforeLoad: (ctx: { location: { href: string } }) => void | { auth: unknown };
    };
    expect(() =>
      opts.beforeLoad({ location: { href: '/dashboard' } }),
    ).not.toThrow();
  });

  it('document.cookie 含 session= → 不跳转', () => {
    document.cookie = 'session=abc';
    const opts = AppRoute as unknown as {
      beforeLoad: (ctx: { location: { href: string } }) => void;
    };
    expect(() =>
      opts.beforeLoad({ location: { href: '/dashboard' } }),
    ).not.toThrow();
  });
});
```
- [ ] **Step 3.2：运行测试确认失败**

```bash
bun run test src/routes/__tests__/_app.test.tsx --run
```

预期：FAIL，提示 `Cannot find module '@/routes/_app'`。

- [ ] **Step 3.3：先在 `lib/auth.ts` 追加 `AuthState` 与 `resolveAuthState`**

在 `src/lib/auth.ts` 文件末尾追加：

```ts
export interface AuthState {
  uid: string | null;
  source: AuthSource | null;
}

/**
 * 一次性解析"谁登录 + 怎么登录"。
 *
 * - 已登录令牌：{ uid: 'X', source: 'token' }
 * - 已登录 cookie 会话：{ uid: 'X', source: 'cookie' }
 * - 未登录（uid 与 token 都没）：{ uid: null, source: null }
 *
 * 与单独的 resolveAuthSource() 区别：未登录时显式返回 source=null，
 * 而非 cookie 兜底。供 _app guard 与 router context 使用。
 */
export function resolveAuthState(): AuthState {
  const uid = resolveUid();
  if (!uid) return { uid: null, source: null };
  return { uid, source: resolveAuthSource() };
}
```

不需要单独写测试：`resolveAuthState` 是 `resolveUid + resolveAuthSource` 的薄组合，逻辑无新分支；`_app.test.tsx` 的三个用例已隐式覆盖（access_token + uid 命中 token 分支、空 localStorage 命中 unauthenticated 分支）。

- [ ] **Step 3.4：实现 `_app.tsx`**

文件 `ops-site/web/src/routes/_app.tsx`：

```tsx
import { createFileRoute, Outlet, redirect, useNavigate } from '@tanstack/react-router';
import { TanStackRouterDevtools } from '@tanstack/router-devtools';
import { AppShell } from '@/components/layout/AppShell';
import { clearCredentials, resolveAuthState } from '@/lib/auth';

export const Route = createFileRoute('/_app')({
  beforeLoad: ({ location }) => {
    const auth = resolveAuthState();
    const hasCookieHint = !!document.cookie.match(/(?:^|; )session=/);
    if (!auth.uid && !hasCookieHint) {
      throw redirect({
        to: '/auth/login',
        search: {
          redirect: location.href,
          reason: 'unauthenticated' as const,
        },
      });
    }
    // 注入到 router context，供子路由（含 Topbar）通过 useRouteContext() 读取
    return { auth };
  },
  component: AppLayout,
});

function AppLayout() {
  const navigate = useNavigate();
  function handleLogout() {
    clearCredentials();
    navigate({ to: '/auth/login' });
  }
  return (
    <AppShell onLogout={handleLogout}>
      <Outlet />
      {import.meta.env.DEV && <TanStackRouterDevtools />}
    </AppShell>
  );
}
```

注意：`reason: 'unauthenticated' as const` 的 `as const` 让该 search 字段在 TS 推导出 literal type，配合后面登录页的 `validateSearch` 收紧。
- [ ] **Step 3.5：退化 `__root.tsx`**

把 `src/routes/__root.tsx` 替换为：

```tsx
import { createRootRouteWithContext, Outlet } from '@tanstack/react-router';
import type { AuthState } from '@/lib/auth';
import '../styles/global.css';

interface RouterContext {
  auth: AuthState;
}

export const Route = createRootRouteWithContext<RouterContext>()({
  component: () => <Outlet />,
});
```

注意：
- `createRootRouteWithContext` 替换原 `createRootRoute`，把 `auth` 字段类型化注入 router context
- 删除 AppShell 引用（移到 `_app.tsx`）
- 删除 `useNavigate`/`clearCredentials`/`handleLogout`（已下移）
- 删除 `TanStackRouterDevtools`（已下移到 `_app` 内）
- 保留 `'../styles/global.css'` 在 root（全局样式必须最早加载）

- [ ] **Step 3.6：在 `main.tsx` 注入初始 context + 绑定 routerRef**

修改 `src/main.tsx` 的 `createRouter` 调用 + 后续：

```tsx
import { resolveAuthState } from './lib/auth'
import { routerRef } from './lib/router'

// ...
const router = createRouter({
  routeTree,
  basepath: BASE_PATH,
  context: { auth: resolveAuthState() },
})

routerRef.current = router

declare module '@tanstack/react-router' {
  interface Register {
    router: typeof router
  }
}
```

注意：
- `context: { auth: resolveAuthState() }` 是初始 context；`_app.beforeLoad` 返回的 `{ auth }` 会按 TanStack Router 语义合并覆盖到下游路由 context（route → child route 链路）。
- `routerRef.current = router` 必须在 `RouterProvider` 渲染前赋值（同步在 createRouter 之后立即执行即满足）。

- [ ] **Step 3.7：跑测试**

```bash
bun run test src/routes/__tests__/_app.test.tsx --run
```

预期：3 passed。

- [ ] **Step 3.8：跑全量 lint + typecheck + test + build**

```bash
bun run lint && bun run typecheck && bun run test --run && bun run build
```

预期：全绿（baseline 164 + 3 = 167 tests）。

如有 typecheck 失败：常见原因是 `__root.tsx` 用了 `createRootRouteWithContext` 但 `routeTree.gen.ts` 还是旧的 `createRootRoute` 形状——需重新跑一次 `bun run build` 触发 `tsr generate`。

- [ ] **Step 3.9：手动验证（可选但推荐）**

```bash
bun run dev
```

打开浏览器访问 `http://localhost:<port>/ops/dashboard`：
- 未登录（清空 localStorage + 无 session cookie）→ 应直接跳到 `/ops/auth/login?redirect=/dashboard&reason=unauthenticated`
- 登录后回到 `/ops/dashboard`：AppShell 正常显示，与原表现一致

确认无白屏闪烁（首屏即跳，不渲染 dashboard 再跳）。

- [ ] **Step 3.10：commit**

```bash
git add ops-site/web/src/routes/_app.tsx \
       ops-site/web/src/routes/__root.tsx \
       ops-site/web/src/main.tsx \
       ops-site/web/src/lib/auth.ts \
       ops-site/web/src/routes/__tests__/_app.test.tsx \
       ops-site/web/src/routeTree.gen.ts
git commit -m "feat(ops-site/auth): _app.tsx pathless layout + 鉴权 guard + AuthState context

- _app.beforeLoad：未登录直跳 /auth/login，search 含 redirect+reason
- AppShell + handleLogout + RouterDevtools 全部下移到 _app（取代 __root.tsx）
- __root.tsx 退化为 createRootRouteWithContext<{auth: AuthState}> 仅渲染 <Outlet />
- main.tsx：initial context + routerRef.current 绑定
- lib/auth.ts：新增 resolveAuthState() 与 AuthState 类型

依据 docs/superpowers/specs/2026-06-11-ops-site-design-review-iteration-design.md §2.1 §2.5。"
```

---

## Task 4：`http.ts` 401/403 改 router 跳转 + 单飞锁（删 setTimeout hack）

**目的：** spec §2.2。把 401/403 拦截器中的 `setTimeout(1500) + window.location.href` 全页重载换成 router navigate；新增模块级单飞锁防止并发 401 触发多次跳转。

**Files:**
- Modify: `ops-site/web/src/lib/http.ts`
- Test: `ops-site/web/src/lib/__tests__/http.test.ts`
- [ ] **Step 4.1：写失败测试**

文件 `ops-site/web/src/lib/__tests__/http.test.ts`：

```ts
import { describe, it, expect, vi, beforeEach } from 'vitest';
import type { AxiosError } from 'axios';

// Mock notify（避免真 toast）
vi.mock('@/lib/notify', () => ({
  notify: { error: vi.fn(), info: vi.fn(), success: vi.fn(), warning: vi.fn() },
}));

// Mock auth helpers（resolveUid 影响请求拦截器；clearCredentials 应被 401 触发）
vi.mock('@/lib/auth', async () => {
  const actual = await vi.importActual<typeof import('@/lib/auth')>('@/lib/auth');
  return {
    ...actual,
    resolveUid: vi.fn(() => null),
    clearCredentials: vi.fn(),
  };
});

// Mock router 引用：测试里替换 routerRef.current 为带 navigate spy 的对象
vi.mock('@/lib/router', () => ({
  routerRef: { current: null as unknown },
}));

// 注意：http.ts 是 axios.create()，拦截器在 import 时挂载——必须 import http 后再做断言
async function importHttpModule() {
  return await import('@/lib/http');
}

describe('http 401 拦截器', () => {
  beforeEach(() => {
    vi.resetModules();
  });

  it('401 调用 routerRef.navigate 跳 /auth/login，search.reason=expired', async () => {
    const navigate = vi.fn(() => Promise.resolve());
    const { routerRef } = await import('@/lib/router');
    routerRef.current = { navigate } as unknown as typeof routerRef.current;

    const { http } = await importHttpModule();
    const handler = (http.interceptors.response as unknown as {
      handlers: Array<{ rejected: (e: AxiosError) => Promise<unknown> }>;
    }).handlers.find((h) => h?.rejected);
    expect(handler).toBeDefined();

    const fakeError = {
      response: { status: 401 },
      isAxiosError: true,
      config: { url: '/anything' },
    } as unknown as AxiosError;

    // 模拟非登录页
    Object.defineProperty(window, 'location', {
      value: { pathname: '/dashboard', search: '' },
      writable: true,
    });

    await handler!.rejected(fakeError).catch(() => {});

    expect(navigate).toHaveBeenCalledWith({
      to: '/auth/login',
      search: expect.objectContaining({ reason: 'expired' }),
    });
  });

  it('单飞锁：连续两次 401 只触发一次 navigate', async () => {
    const navigate = vi.fn(() => new Promise<void>(() => {})); // 永不 resolve，模拟跳转中
    const { routerRef } = await import('@/lib/router');
    routerRef.current = { navigate } as unknown as typeof routerRef.current;

    const { http } = await importHttpModule();
    const handler = (http.interceptors.response as unknown as {
      handlers: Array<{ rejected: (e: AxiosError) => Promise<unknown> }>;
    }).handlers.find((h) => h?.rejected)!;

    const e401 = { response: { status: 401 }, isAxiosError: true, config: {} } as unknown as AxiosError;
    Object.defineProperty(window, 'location', {
      value: { pathname: '/dashboard', search: '' },
      writable: true,
    });

    handler.rejected(e401).catch(() => {});
    handler.rejected(e401).catch(() => {});

    expect(navigate).toHaveBeenCalledTimes(1);
  });

  it('403 跳 /auth/forbidden 并携带 attempted', async () => {
    const navigate = vi.fn(() => Promise.resolve());
    const { routerRef } = await import('@/lib/router');
    routerRef.current = { navigate } as unknown as typeof routerRef.current;

    const { http } = await importHttpModule();
    const handler = (http.interceptors.response as unknown as {
      handlers: Array<{ rejected: (e: AxiosError) => Promise<unknown> }>;
    }).handlers.find((h) => h?.rejected)!;

    const e403 = { response: { status: 403 }, isAxiosError: true, config: {} } as unknown as AxiosError;
    Object.defineProperty(window, 'location', {
      value: { pathname: '/portal', search: '?x=1' },
      writable: true,
    });

    await handler.rejected(e403).catch(() => {});

    expect(navigate).toHaveBeenCalledWith({
      to: '/auth/forbidden',
      search: expect.objectContaining({ attempted: '/portal?x=1' }),
    });
  });
});
```

注意：
- 测试用 `vi.resetModules()` 配合 `await import(...)` 确保每次拿到全新的 http 实例（拦截器挂载次数可控）
- `handlers.find` 取第一个 rejected handler，与 axios 内部 `InterceptorManager` 实现匹配
- `Object.defineProperty(window, 'location', ...)` 是 jsdom 下 mock pathname 的标准方式
- [ ] **Step 4.2：运行测试确认失败**

```bash
bun run test src/lib/__tests__/http.test.ts --run
```

预期：FAIL（http.ts 还没改，断言对不上）。

- [ ] **Step 4.3：改写 `lib/http.ts`**

把 `src/lib/http.ts` 改为：

```ts
import axios, { type AxiosError } from 'axios'
import { notify } from './notify'
import { BASE_PATH } from './env'
import { resolveUid, clearCredentials } from './auth'
import { routerRef } from './router'

export const http = axios.create({
  baseURL: `${BASE_PATH}/api/v1`,
  withCredentials: true,
  timeout: 10000,
})

http.interceptors.request.use(
  (config) => {
    const token = localStorage.getItem('access_token')
    if (token) {
      config.headers.Authorization = `Bearer ${token}`
    }
    // 主站 /api/user/self 强制要求 New-Api-User 头识别身份（K6 鉴权链路）。
    // 缺它即使带 Bearer 也会 401，所有透传到主站的请求都失败。
    const uid = resolveUid()
    if (uid) {
      config.headers['New-Api-User'] = uid
    }
    return config
  },
  (error) => Promise.reject(error),
)

// 单飞锁：并发 401 / 并发 403 各只触发一次 navigate；navigate 完成后释放锁
let unauthorizedHandled = false
let forbiddenHandled = false

function handle401() {
  if (unauthorizedHandled) return
  unauthorizedHandled = true
  clearCredentials()
  const search = {
    redirect: window.location.pathname + window.location.search,
    reason: 'expired' as const,
  }
  void routerRef.current
    ?.navigate({ to: '/auth/login', search })
    .finally(() => {
      unauthorizedHandled = false
    })
}

function handle403() {
  if (forbiddenHandled) return
  forbiddenHandled = true
  const search = {
    attempted: window.location.pathname + window.location.search,
  }
  void routerRef.current
    ?.navigate({ to: '/auth/forbidden', search })
    .finally(() => {
      forbiddenHandled = false
    })
}

http.interceptors.response.use(
  (response) => response,
  (error: AxiosError) => {
    const status = error.response?.status

    // 已在登录页时不自动跳转：登录页自己处理探活请求的 401/403
    const onLoginPage = window.location.pathname.startsWith(`${BASE_PATH}/auth/login`)

    if (status === 401) {
      if (onLoginPage) return Promise.reject(error)
      handle401()
    } else if (status === 403) {
      if (onLoginPage) return Promise.reject(error)
      handle403()
    } else if (status && status >= 500) {
      const msg = (error.response?.data as { message?: string })?.message || '服务器错误'
      notify.error(`服务器错误: ${msg}`)
    }

    return Promise.reject(error)
  },
)
```

变更要点：
- 删除 `setTimeout(1500)` 与 `notify.error('登录已失效...')` toast（router 跳转瞬时，不需要给 toast 留时间）
- 删除 `window.location.href = ...` 全页重载，改用 `routerRef.current?.navigate(...)`
- 401 路径用 `reason: 'expired'`（spec §2.2，与 `_app` 的 `unauthenticated` 相区分：expired 表达"会话过期被踢出"）
- 403 路径携带 `attempted` 给 forbidden 页显示
- `unauthorizedHandled` / `forbiddenHandled` 各自单飞，独立释放锁

- [ ] **Step 4.4：跑测试**

```bash
bun run test src/lib/__tests__/http.test.ts --run
```

预期：3 passed。

- [ ] **Step 4.5：跑全量 lint + typecheck + test + build**

```bash
bun run lint && bun run typecheck && bun run test --run && bun run build
```

预期：全绿（167 + 3 = 170 tests）。如 typecheck 报 `'expired' as const` 的 search 类型错——需在 `routes/auth/login.tsx` 的 `validateSearch` 里把 reason 类型扩到 `'unauthenticated' | 'expired'`，但本任务先不动登录页（Task 5 改），所以 typecheck 应仍能过——因为 `routerRef.navigate` 在 `routerRef.current = null` 时不会触发类型推断，且 `search` 参数当前是 `unknown` 兼容型。如果失败再调（Step 4.6 兜底）。

- [ ] **Step 4.6（兜底，仅当 Step 4.5 typecheck 失败时）：**

如 typecheck 报 search 字段缺失导致 navigate 报错，临时给 navigate 调用加 `as never`：

```ts
void routerRef.current
  ?.navigate({ to: '/auth/login', search } as never)
```

并在 commit message 中注明"search 类型在 Task 5 完整收敛"。但优先目标是不需要这个兜底——Task 5 会把 login.tsx 的 validateSearch 扩到含 reason，整批结束类型干净。

- [ ] **Step 4.7：commit**

```bash
git add ops-site/web/src/lib/http.ts ops-site/web/src/lib/__tests__/http.test.ts
git commit -m "feat(ops-site/http): 401/403 改 router 跳转 + 单飞锁（删 setTimeout hack）

- 401 → routerRef.navigate({ to: '/auth/login', search: { redirect, reason: 'expired' } })
- 403 → routerRef.navigate({ to: '/auth/forbidden', search: { attempted } })
- 各加模块级单飞锁 unauthorizedHandled / forbiddenHandled，并发 401/403 各跳一次
- 删除 setTimeout(1500) + window.location.href 全页重载 hack
- 删除 401 时的 'notify.error 登录已失效' toast（router 跳转瞬时）

依据 docs/superpowers/specs/2026-06-11-ops-site-design-review-iteration-design.md §2.2。"
```

---

## Task 5：登录页 `reason` 横幅 + cookie 探活一键进入

**目的：** spec §2.3。登录页接收 `_app` / `http` 抛过来的 `reason`，按文案显示横幅；进页时静默 cookie 探活，命中则显示一键进入按钮（不强制跳，给用户保留令牌登录选项）。

**Files:**
- Modify: `ops-site/web/src/routes/auth/login.tsx`
- Test: `ops-site/web/src/routes/auth/__tests__/login.test.tsx`

注意：现有 login.tsx 没有测试文件——本任务一并补建 `__tests__/` 子目录（与 modeltest 风格一致）。
- [ ] **Step 5.1：写失败测试 — `login.test.tsx`**

文件 `ops-site/web/src/routes/auth/__tests__/login.test.tsx`：

```tsx
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

const mockNav = vi.fn();
const mockSearch = { redirect: undefined as string | undefined, reason: undefined as string | undefined };

vi.mock('@tanstack/react-router', async () => {
  const actual = await vi.importActual<typeof import('@tanstack/react-router')>(
    '@tanstack/react-router',
  );
  return {
    ...actual,
    createFileRoute: () => (opts: { component: unknown }) => ({
      ...opts,
      useSearch: () => mockSearch,
    }),
    useNavigate: () => mockNav,
  };
});

// Mock http（dev 预填 + 探活 + 登录请求）
const httpGet = vi.fn();
vi.mock('@/lib/http', () => ({
  http: {
    get: (...args: unknown[]) => httpGet(...args),
  },
}));

vi.mock('@/lib/notify', () => ({
  notify: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
}));

import { LoginPage } from '@/routes/auth/login';

describe('LoginPage', () => {
  beforeEach(() => {
    mockSearch.redirect = undefined;
    mockSearch.reason = undefined;
    httpGet.mockReset();
    mockNav.mockReset();
    localStorage.clear();
    // 默认：dev login defaults 与 cookie 探活都失败
    httpGet.mockRejectedValue(new Error('no'));
  });

  it('reason=expired 时顶部显示"会话已过期"横幅', async () => {
    mockSearch.reason = 'expired';
    render(<LoginPage />);
    expect(await screen.findByText(/会话已过期/)).toBeInTheDocument();
  });

  it('reason=unauthenticated 时显示"未登录"横幅', async () => {
    mockSearch.reason = 'unauthenticated';
    render(<LoginPage />);
    expect(await screen.findByText(/未登录/)).toBeInTheDocument();
  });

  it('cookie 探活成功 → 显示"一键进入"按钮，点击 navigate 到 redirect', async () => {
    mockSearch.redirect = '/portal';
    httpGet.mockImplementation((url: string) => {
      if (url === '/user/self') return Promise.resolve({ data: { data: { id: 1 } } });
      return Promise.reject(new Error('no'));
    });
    render(<LoginPage />);
    const btn = await screen.findByRole('button', { name: /检测到主站会话.*一键进入/ });
    await userEvent.click(btn);
    expect(mockNav).toHaveBeenCalledWith({ to: '/portal' });
  });

  it('cookie 探活失败 → 不显示一键进入', async () => {
    render(<LoginPage />);
    // 等几个 tick 确保 useEffect 跑完
    await new Promise((r) => setTimeout(r, 0));
    expect(screen.queryByRole('button', { name: /一键进入/ })).not.toBeInTheDocument();
  });
});
```

注意：本测试**不**测令牌登录主流程（已是现有逻辑，未改动），仅测本批新增的两个特性。

- [ ] **Step 5.2：运行测试确认失败**

```bash
bun run test src/routes/auth/__tests__/login.test.tsx --run
```

预期：FAIL（reason 横幅、一键进入按钮都还没实现）。

- [ ] **Step 5.3：改写 `login.tsx`**

修改 `src/routes/auth/login.tsx` 的 `validateSearch` 与组件主体：

**a) `validateSearch` 扩展为：**

```tsx
validateSearch: (search: Record<string, unknown>): {
  redirect?: string;
  reason?: 'unauthenticated' | 'expired';
} => ({
  redirect: typeof search.redirect === 'string' ? search.redirect : undefined,
  reason:
    search.reason === 'unauthenticated' || search.reason === 'expired'
      ? search.reason
      : undefined,
}),
```

**b) 组件函数顶部读 `reason`：**

```tsx
const { redirect, reason } = Route.useSearch()
```

**c) 新增静默 cookie 探活 effect（仅在未带 token 时尝试）：**

```tsx
const [cookieSessionAvailable, setCookieSessionAvailable] = useState(false)

useEffect(() => {
  let cancelled = false
  // 不发 Authorization：临时 axios 调用
  http
    .get('/user/self')
    .then((resp) => {
      if (cancelled) return
      if (resp?.data?.data?.id != null) {
        setCookieSessionAvailable(true)
      }
    })
    .catch(() => {
      // 静默失败：登录页就当 cookie 不可用
    })
  return () => {
    cancelled = true
  }
}, [])
```

注意：`http.get('/user/self')` 当前会带上请求拦截器中的 Authorization 头（如 localStorage 已有 token）。但登录页场景下 token 一般是空的（清完凭据被踢回），即便有 token 探活也只是多一份验证；spec 文本"不发 Authorization 仅 cookie"是优化目标，本批先不为它专门拆 axios 实例（YAGNI）。如评审反馈强烈要求纯 cookie 探活，可临时改用 `fetch('/api/v1/user/self', { credentials: 'include' })`。
**d) 在 JSX 顶部表单上方插入 reason 横幅：**

```tsx
{reason && (
  <div
    className={cn(
      'mb-4 rounded-md border px-3 py-2 text-sm',
      reason === 'expired'
        ? 'border-amber-200 bg-amber-50 text-amber-800'
        : 'border-blue-200 bg-blue-50 text-blue-800',
    )}
  >
    {reason === 'expired' ? '会话已过期，请重新登录。' : '未登录或会话不存在。'}
  </div>
)}
```

如 `cn` 未 import，从 `@/lib/utils` 添加。

**e) 在表单上方再插入 cookie 一键进入按钮：**

```tsx
{cookieSessionAvailable && (
  <button
    type="button"
    onClick={() => navigate({ to: redirect || '/dashboard' })}
    className="mb-4 w-full rounded-md border border-emerald-200 bg-emerald-50 px-3 py-2 text-sm text-emerald-800 transition-colors hover:bg-emerald-100"
  >
    检测到主站会话，一键进入
  </button>
)}
```

**f) 把组件 export 出来（测试要用 `import { LoginPage } from '@/routes/auth/login'`）：**

确保 `function LoginPage() { ... }` 改为 `export function LoginPage() { ... }`。

注意：现有 login.tsx 是非 export 的，TanStack Router 通过 `createFileRoute(...).component` 引用，路由注册不受影响。

- [ ] **Step 5.4：跑测试**

```bash
bun run test src/routes/auth/__tests__/login.test.tsx --run
```

预期：4 passed。

如失败：
- "未登录"横幅断言失败 → 检查文案是否含"未登录"
- 一键进入按钮找不到 → 检查 `name: /检测到主站会话.*一键进入/` regex 是否匹配你写的文案

- [ ] **Step 5.5：跑全量 lint + typecheck + test + build**

```bash
bun run lint && bun run typecheck && bun run test --run && bun run build
```

预期：全绿（170 + 4 = 174 tests）。`http.test.ts` 中如果在 Task 4 用了兜底 `as never`，本任务完成后 search 类型已收敛，可同步去掉。

- [ ] **Step 5.6：commit**

```bash
git add ops-site/web/src/routes/auth/login.tsx \
       ops-site/web/src/routes/auth/__tests__/login.test.tsx
git commit -m "feat(ops-site/login): reason 横幅 + cookie 探活一键进入

- validateSearch 扩到 { redirect, reason: 'unauthenticated' | 'expired' }
- reason='expired' 显示琥珀色'会话已过期'横幅
- reason='unauthenticated' 显示蓝色'未登录'横幅
- 进页静默 GET /api/v1/user/self；200 显示绿色一键进入按钮
- 点击按钮 navigate 到 search.redirect（默认 /dashboard）

依据 docs/superpowers/specs/2026-06-11-ops-site-design-review-iteration-design.md §2.3。"
```

---

## Task 6：forbidden 页升级（uid + 三按钮 + router Link）

**目的：** spec §2.4。当前 forbidden 页只有"返回登录页"裸 `<a>`；升级为显示当前身份 + 三个按钮，全用 router Link/router history。

**Files:**
- Modify: `ops-site/web/src/routes/auth/forbidden.tsx`
- Test: `ops-site/web/src/routes/auth/__tests__/forbidden.test.tsx`

- [ ] **Step 6.1：写失败测试**

文件 `ops-site/web/src/routes/auth/__tests__/forbidden.test.tsx`：

```tsx
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';

const mockNav = vi.fn();
const mockHistoryBack = vi.fn();
const mockSearch = { attempted: undefined as string | undefined };

vi.mock('@tanstack/react-router', () => ({
  createFileRoute: () => (opts: { component: unknown }) => ({
    ...opts,
    useSearch: () => mockSearch,
  }),
  Link: ({ to, children, className }: { to: string; children: React.ReactNode; className?: string }) => (
    <a href={to} className={className}>{children}</a>
  ),
  useNavigate: () => mockNav,
  useRouter: () => ({ history: { back: mockHistoryBack } }),
}));

import { ForbiddenPage } from '@/routes/auth/forbidden';

describe('ForbiddenPage', () => {
  beforeEach(() => {
    mockSearch.attempted = undefined;
    mockNav.mockReset();
    mockHistoryBack.mockReset();
    localStorage.clear();
  });

  it('显示当前 uid 与登录方式', () => {
    localStorage.setItem('access_token', 'tk-test');
    localStorage.setItem('uid', '7');
    mockSearch.attempted = '/portal';
    render(<ForbiddenPage />);
    expect(screen.getByText(/UID 7/)).toBeInTheDocument();
    expect(screen.getByText(/令牌登录/)).toBeInTheDocument();
    expect(screen.getByText(/\/portal/)).toBeInTheDocument();
  });

  it('未登录时不显示身份段，仅显示通用文案', () => {
    render(<ForbiddenPage />);
    expect(screen.queryByText(/UID/)).not.toBeInTheDocument();
  });

  it('点击"返回上一页"调用 router.history.back', () => {
    render(<ForbiddenPage />);
    fireEvent.click(screen.getByRole('button', { name: /返回上一页/ }));
    expect(mockHistoryBack).toHaveBeenCalledTimes(1);
  });

  it('点击"切换账号"清凭据并跳 login', () => {
    localStorage.setItem('access_token', 'tk');
    localStorage.setItem('uid', '1');
    render(<ForbiddenPage />);
    fireEvent.click(screen.getByRole('button', { name: /切换账号/ }));
    expect(localStorage.getItem('access_token')).toBeNull();
    expect(mockNav).toHaveBeenCalledWith({ to: '/auth/login' });
  });

  it('"回到首页"渲染为 router Link 指向 /', () => {
    render(<ForbiddenPage />);
    const link = screen.getByRole('link', { name: /回到首页/ });
    expect(link).toHaveAttribute('href', '/');
  });
});
```
- [ ] **Step 6.2：运行测试确认失败**

```bash
bun run test src/routes/auth/__tests__/forbidden.test.tsx --run
```

预期：FAIL（forbidden.tsx 还是旧版）。

- [ ] **Step 6.3：改写 `forbidden.tsx`**

替换 `src/routes/auth/forbidden.tsx` 全文：

```tsx
import { createFileRoute, Link, useNavigate, useRouter } from '@tanstack/react-router'
import { ShieldAlert, ArrowLeft, RefreshCw, Home } from 'lucide-react'
import { resolveAuthState, clearCredentials } from '@/lib/auth'

export const Route = createFileRoute('/auth/forbidden')({
  component: ForbiddenPage,
  validateSearch: (search: Record<string, unknown>): { attempted?: string } => ({
    attempted: typeof search.attempted === 'string' ? search.attempted : undefined,
  }),
})

export function ForbiddenPage() {
  const { attempted } = Route.useSearch()
  const navigate = useNavigate()
  const router = useRouter()
  const auth = resolveAuthState()

  function handleSwitchAccount() {
    clearCredentials()
    navigate({ to: '/auth/login' })
  }

  return (
    <div className="min-h-screen bg-slate-50 flex items-center justify-center p-6">
      <div className="max-w-md w-full bg-white rounded-lg shadow-lg p-8 text-center">
        <ShieldAlert className="w-16 h-16 text-red-500 mx-auto mb-4" aria-hidden="true" />
        <h1 className="text-2xl font-bold text-slate-900 mb-2">权限不足</h1>
        {auth.uid && auth.source ? (
          <p className="text-slate-600 mb-6">
            以 UID {auth.uid} ·{' '}
            {auth.source === 'token' ? '令牌登录' : 'cookie 会话'}
            {attempted ? <> 被拒访问 <code className="rounded bg-slate-100 px-1.5 py-0.5 text-sm">{attempted}</code></> : null}。
            <br />
            您需要管理员角色才能访问 ops-site。
          </p>
        ) : (
          <p className="text-slate-600 mb-6">
            您需要管理员角色才能访问 ops-site。
            <br />
            请使用管理员账号的令牌登录，或联系系统管理员升级权限。
          </p>
        )}
        <div className="flex flex-col gap-2 sm:flex-row sm:justify-center">
          <button
            type="button"
            onClick={() => router.history.back()}
            className="inline-flex items-center justify-center gap-1.5 rounded-md border border-slate-200 px-4 py-2 text-sm text-slate-700 transition-colors hover:bg-slate-50"
          >
            <ArrowLeft className="h-4 w-4" aria-hidden="true" />
            返回上一页
          </button>
          <button
            type="button"
            onClick={handleSwitchAccount}
            className="inline-flex items-center justify-center gap-1.5 rounded-md bg-blue-600 px-4 py-2 text-sm text-white transition-colors hover:bg-blue-700"
          >
            <RefreshCw className="h-4 w-4" aria-hidden="true" />
            切换账号
          </button>
          <Link
            to="/"
            className="inline-flex items-center justify-center gap-1.5 rounded-md border border-slate-200 px-4 py-2 text-sm text-slate-700 transition-colors hover:bg-slate-50"
          >
            <Home className="h-4 w-4" aria-hidden="true" />
            回到首页
          </Link>
        </div>
      </div>
    </div>
  )
}
```

变更要点：
- `<a href="...">` → `<Link to="/">`（router 内部跳，不全页重载）
- 增加 `Route.validateSearch` 收纳 `attempted`
- 三按钮：返回上一页（`router.history.back()`）、切换账号（清凭据+navigate）、回到首页（router Link）
- 身份段：`auth.uid + auth.source` 都齐才显，否则保留通用文案兜底
- export 出 `ForbiddenPage`（测试用）

- [ ] **Step 6.4：跑测试**

```bash
bun run test src/routes/auth/__tests__/forbidden.test.tsx --run
```

预期：5 passed。

- [ ] **Step 6.5：跑全量 lint + typecheck + test + build**

```bash
bun run lint && bun run typecheck && bun run test --run && bun run build
```

预期：全绿（174 + 5 = 179 tests）。

- [ ] **Step 6.6：commit**

```bash
git add ops-site/web/src/routes/auth/forbidden.tsx \
       ops-site/web/src/routes/auth/__tests__/forbidden.test.tsx
git commit -m "feat(ops-site/forbidden): 显示 uid+登录方式+被拒路径，三按钮全 router

- 接收 search.attempted 显示被拒访问的路径
- 显示当前 UID + 令牌/cookie 登录方式（resolveAuthState 取）
- 三按钮：返回上一页（router.history.back）、切换账号（清凭据+navigate）、回到首页（Link to=/）
- 删除裸 <a href> 全改 router Link

依据 docs/superpowers/specs/2026-06-11-ops-site-design-review-iteration-design.md §2.4。"
```

---

## Task 7：Topbar 数据源切到 router context

**目的：** spec §2.5。批 1 §1.4 落地的 Topbar 当前每次重渲染都直读 localStorage（`resolveUid()` + `resolveAuthSource()`）；本任务把数据源升级到 router context，由 `_app.beforeLoad` 注入的 `auth: AuthState` 直接消费。

**Files:**
- Modify: `ops-site/web/src/components/layout/Topbar.tsx`
- Modify: `ops-site/web/src/components/layout/Topbar.test.tsx`（同目录命名）

- [ ] **Step 7.1：改 `Topbar.tsx` 数据源**

把当前的：

```tsx
import { resolveAuthSource, resolveUid } from '@/lib/auth';
// ...
export function Topbar({ onLogout }: TopbarProps) {
  const uid = resolveUid();
  const source = resolveAuthSource();
```

改为：

```tsx
import { useRouteContext } from '@tanstack/react-router';
// ...
export function Topbar({ onLogout }: TopbarProps) {
  const { auth } = useRouteContext({ from: '/_app' });
  const uid = auth.uid;
  const source = auth.source;
```

注意：
- `useRouteContext({ from: '/_app' })` 类型化定位到 `_app` 路由的 context（含 `auth: AuthState`）
- 渲染逻辑（徽章、DEV、退出按钮）一字不动
- 删除原 `resolveAuthSource`/`resolveUid` import
- `notify`、`cn`、`User`/`LogOut` icon 保留
**`source` 字段处理：** `auth.source` 类型是 `'token' | 'cookie' | null`。当前 Topbar 把 `source === 'token'` 当成蓝徽章，其他都当 cookie 琥珀徽章（包括 source=null 的"未登录"路径——但 `_app` guard 会把未登录拦在登录页，Topbar 只渲染在已登录路径下，所以 source=null 是不会出现的兜底情形）。代码层面新增一行兜底：

```tsx
{uid != null && source != null ? (
  // ... 已有徽章渲染（source==='token' 蓝 / 否则琥珀）
) : (
  <span className="text-xs text-slate-500">未登录</span>
)}
```

- [ ] **Step 7.2：改 Topbar 测试 — 切到 useRouteContext mock**

把 `src/components/layout/Topbar.test.tsx` 改为：

```tsx
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

const mockAuth: { uid: string | null; source: 'token' | 'cookie' | null } = {
  uid: null,
  source: null,
};

vi.mock('@tanstack/react-router', () => ({
  useRouteContext: () => ({ auth: mockAuth }),
}));

vi.mock('@/lib/notify', () => ({
  notify: { info: vi.fn(), success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}));

import { Topbar } from '@/components/layout/Topbar';
import { notify } from '@/lib/notify';

describe('Topbar', () => {
  beforeEach(() => {
    mockAuth.uid = null;
    mockAuth.source = null;
    vi.clearAllMocks();
  });

  it('令牌登录显示 UID 与"令牌登录"', () => {
    mockAuth.uid = '1';
    mockAuth.source = 'token';
    render(<Topbar onLogout={() => {}} />);
    expect(screen.getByText(/UID 1/)).toBeInTheDocument();
    expect(screen.getByText(/令牌登录/)).toBeInTheDocument();
  });

  it('cookie 模式显示 UID 与"cookie 会话"', () => {
    mockAuth.uid = '2';
    mockAuth.source = 'cookie';
    render(<Topbar onLogout={() => {}} />);
    expect(screen.getByText(/UID 2/)).toBeInTheDocument();
    expect(screen.getByText(/cookie 会话/)).toBeInTheDocument();
  });

  it('未登录兜底显示"未登录"（实际由 _app guard 拦截，仅极端兜底）', () => {
    mockAuth.uid = null;
    mockAuth.source = null;
    render(<Topbar onLogout={() => {}} />);
    expect(screen.getByText('未登录')).toBeInTheDocument();
  });

  it('cookie 模式点退出触发 notify.info 提示主站会话仍有效', async () => {
    mockAuth.uid = '2';
    mockAuth.source = 'cookie';
    const onLogout = vi.fn();
    render(<Topbar onLogout={onLogout} />);
    await userEvent.click(screen.getByRole('button', { name: /退出/ }));
    expect(notify.info).toHaveBeenCalled();
    expect(onLogout).toHaveBeenCalledTimes(1);
  });

  it('DEV 模式显示开发环境徽章（vitest import.meta.env.DEV=true）', () => {
    mockAuth.uid = '1';
    mockAuth.source = 'token';
    render(<Topbar onLogout={() => {}} />);
    expect(screen.getByText('开发环境')).toBeInTheDocument();
  });
});
```

注意：批 1 §1.4 的原 `Topbar.test.tsx` 用 `vi.mock('@/lib/auth')` mock `resolveUid`/`resolveAuthSource`，本任务等价改用 `useRouteContext` mock，覆盖等价、断言等价。

- [ ] **Step 7.3：跑测试**

```bash
bun run test src/components/layout/Topbar.test.tsx --run
```

预期：5 passed。

- [ ] **Step 7.4：跑全量 lint + typecheck + test + build**

```bash
bun run lint && bun run typecheck && bun run test --run && bun run build
```

预期：全绿（179 tests，原 5 个 Topbar test 数量不变，仅断言路径换数据源）。

- [ ] **Step 7.5：commit**

```bash
git add ops-site/web/src/components/layout/Topbar.tsx \
       ops-site/web/src/components/layout/Topbar.test.tsx
git commit -m "feat(ops-site/topbar): 数据源升级到 router context（取消 localStorage 直读）

承接批 1 §1.4 渐进升级——从 _app 注入的 auth: AuthState 经 useRouteContext({ from: '/_app' })
读取，避免每次重渲染都直读 localStorage。UI 与交互（蓝/琥珀徽章、DEV 徽章、cookie 退出 toast）
全部不变，测试断言切到 mock useRouteContext。

依据 docs/superpowers/specs/2026-06-11-ops-site-design-review-iteration-design.md §2.5。"
```

---

## Task 8：批 2 收尾验证（grep 验收 + 四关全绿）

**目的：** spec §2.8 完成标志逐项核对；同步验证批 2 没有把批 1 的验收清单回归。

**无文件创建/修改。** 本任务仅做验证 + 失败时返回前面 Task 修。

- [ ] **Step 8.1：跑四关全量**

```bash
bun run lint && bun run typecheck && bun run test --run && bun run build
```

预期：全绿，179 tests pass。

- [ ] **Step 8.2：spec §2.8 完成标志逐项 grep**

```bash
echo '1. lib/http.ts 无 setTimeout 残留'
grep -n 'setTimeout' src/lib/http.ts && echo '✗ 失败' || echo '✓'

echo '2. lib/http.ts 无 window.location.href 全页重载'
grep -n "window\\.location\\.href" src/lib/http.ts && echo '✗ 失败' || echo '✓'

echo '3. routes/_app.tsx 存在'
ls src/routes/_app.tsx >/dev/null 2>&1 && echo '✓' || echo '✗'

echo '4. __root.tsx 已退化（无 AppShell 引用）'
grep -c 'AppShell' src/routes/__root.tsx | grep -q '^0$' && echo '✓' || echo '✗'

echo '5. lib/router.ts 存在 + 暴露 routerRef'
grep -c 'routerRef' src/lib/router.ts

echo '6. Topbar 用 useRouteContext'
grep -c 'useRouteContext' src/components/layout/Topbar.tsx

echo '7. Topbar 不再直读 resolveUid（数据源升级）'
grep -c 'resolveUid\|resolveAuthSource' src/components/layout/Topbar.tsx | grep -q '^0$' && echo '✓' || echo '✗'

echo '8. forbidden 不再用裸 <a>'
grep -nE '<a [^>]*href=' src/routes/auth/forbidden.tsx && echo '✗ 失败' || echo '✓'

echo '9. login 含 reason 横幅渲染'
grep -c "会话已过期\|未登录或会话不存在" src/routes/auth/login.tsx

echo '10. login 含 cookie 探活按钮'
grep -c '检测到主站会话' src/routes/auth/login.tsx
```

预期所有断言为 `✓` 或非零计数。

- [ ] **Step 8.3：spec §2.7 风险预案确认**

人工核查（评审视角）：
- [ ] 路由树重生成稳定：`bun run build` 后 `git diff src/routeTree.gen.ts` 不再变化（已稳定）
- [ ] `routerRef.current` 时序：`main.tsx` 中 `routerRef.current = router` 在 `<RouterProvider>` 之前赋值
- [ ] cookie 探活 endpoint：`/user/self` 在主站可达（如本地无后端可跳过手动验证，留 staging 复测）

- [ ] **Step 8.4：手动验证（推荐 staging 或本地完整链路）**

如有完整链路环境：

1. 清空 localStorage + cookie，访问 `/ops/dashboard`：应直接跳 `/ops/auth/login?redirect=/dashboard&reason=unauthenticated`，无白屏闪烁
2. 登录后访问任意页，让后端把 token 改为非法（或本地 `localStorage.removeItem('access_token')` + 触发任意 API 调用）：应直接 router 跳 login，无 1.5s 延迟
3. 用低权限账号登录后访问需 admin 权限的端点：触发 403 应跳 `/auth/forbidden?attempted=...`
4. 登录页查看：reason=expired/unauthenticated 横幅文案对、cookie 探活成功显示绿色一键进入按钮
5. Topbar：UID + 登录方式徽章正常显示，DEV 模式显示"开发环境"小徽章

- [ ] **Step 8.5：本批无新 commit**

Task 8 仅验证，不产生 commit。如发现问题，回到对应 Task 修复并 amend / 新 commit（按当时 plan 任务编号）。

---

## 与后续批的衔接

批 2 完成后，按 spec §5 的依赖图，继续：

- **批 3 组件收敛**：批 1 的 PageHeader 在 dashboard/balance/audit 三页推广（spec §3.5）；批 1/批 2 不变更接口契约。
- **批 4 数据流**：依赖批 2 已交付的 `routerRef` + `_app` guard，401 处理已干净，写 ErrorPanel 时按规收敛即可。

调用方式：批 2 全部 commit 推到分支并合并到 main 后，再次调用 `/aib:superpowers-writing-plans` 并把 spec §3 切片传入（"基于 spec §3 生成批 3 实施计划"）。

## 编码作业铁律提醒（每个 Task 都适用）

- 每个 Task 一个 commit（Task 8 例外，纯验证），commit message 引用 spec 章节号（已在每个 Task 末尾示例中体现）。
- 测试先行：每个新文件先写 `*.test.ts(x)`，跑确认 FAIL，再写实现，跑确认 PASS。
- 不引入新依赖（lucide-react、TanStack 全家桶、vitest 已齐）。
- `bg-gray-*` 出现视为破窗——本批未触及，但全量 grep 验收时一并防回归（spec §3 才开始大规模治理）。
- 严格中文 commit；不引入 i18n 字符串（spec 已明确 i18next 在批外）。

## 验收清单（合并到 main 前自查）

- [ ] `_app.tsx` 存在且 `beforeLoad` 含未登录 redirect 逻辑
- [ ] `__root.tsx` 退化为 `createRootRouteWithContext` + 仅 `<Outlet />`
- [ ] `lib/router.ts` 暴露 `routerRef`，`main.tsx` 创建 router 后赋值
- [ ] `lib/http.ts` 无 `setTimeout` 与 `window.location.href` 残留；401/403 都走 `routerRef.navigate`
- [ ] 单飞锁：连续两个 401 只触发一次 navigate（已有 `http.test.ts` 用例）
- [ ] 登录页：`reason` 横幅 + cookie 探活按钮 + 原有令牌表单三态共存
- [ ] forbidden 页：UID + 登录方式 + 三按钮，无裸 `<a>`
- [ ] Topbar 通过 `useRouteContext` 读 auth，断言文案与批 1 §1.4 一致
- [ ] `bun run lint && bun run typecheck && bun run test --run && bun run build` 全绿
- [ ] 浏览器 Network 监控：401 触发后 1 个 `/auth/login` 请求，无 1.5s 延迟、无白屏

