# ops-site 复盘后续迭代 · 批 1 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 实施 ops-site 设计复盘后续迭代的批 1（快赢与脚手架），覆盖 spec 中 P0-1 至 P0-5 共 5 个单元 + 抽出 PageHeader composite 组件。

**Architecture:** 单分支顺序提交（每任务一个 commit），不引入 worktree。所有改动局限在 `ops-site/web/src/`，不动后端 Go 代码、不改路由骨架（`_app` 改造属于批 2）。

**Tech Stack:** TanStack Router (file-based routing + `tsr generate`)、TanStack Query、Tailwind + tokens.css (slate)、lucide-react、vitest、bun。

**Spec 引用：** `docs/superpowers/specs/2026-06-11-ops-site-design-review-iteration-design.md` §1。

**范围裁剪（与 spec 偏差，已在 spec §1.7 / §7 预留）：**

- Task 8 PageHeader 仅套用到 `channel/$id` 一页；spec §1.5 提到的 dashboard/balance/audit 三页推到批 3 §3.5「加载/空态规范落地」一并做（避免批 1 PR 体积膨胀）。

**前置假设：**

- 工作目录：`/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/`
- 前端目录：`ops-site/web/`
- 包管理器：`bun`（项目铁律 Rule 3）
- 测试框架：vitest（已有 `web/src/components/composite/*.test.tsx` 同目录命名约定）

---

## 任务索引

1. Task 1：新建 `lib/health.ts` + HealthCard 改用 getOpsHealth
2. Task 2：删 `_admin/audit.tsx` 占位路由 + 重新生成路由树
3. Task 3：侧栏补告警/SQL 模板入口 + sql-templates 改 EmptyState
4. Task 4：首页 `/` 改 redirect 到 `/dashboard`
5. Task 5：`lib/auth.ts` 新增 `resolveAuthSource()` + 单测
6. Task 6：Topbar 改造（身份徽章 + DEV 徽章 + cookie 模式退出提示）
7. Task 7：新建 `composite/PageHeader.tsx` + 单测
8. Task 8：渠道详情页套用 PageHeader

---

## Task 1：新建 `lib/health.ts` + HealthCard 改用 getOpsHealth

**目的：** 修 spec §1.1 真 bug。`fetch('/health')` 在 `BASE_PATH='/ops'` 同域反代下被路由到主站根。

**Files:**
- Create: `ops-site/web/src/lib/health.ts`
- Modify: `ops-site/web/src/routes/dashboard/index.tsx`（HealthCard 内 fetch 调用，约 100-130 行附近）
- Test: `ops-site/web/src/lib/__tests__/health.test.ts`

注意：`lib/__tests__/` 目录此前不存在（grep 验证，composite 用同目录 `*.test.tsx`），健康端点逻辑细但非组件，建立 lib 子测试目录是合理切分。

- [ ] **Step 1.1：写失败测试**

文件 `ops-site/web/src/lib/__tests__/health.test.ts`：

```ts
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { getOpsHealth } from '@/lib/health';

describe('getOpsHealth', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn());
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('调用 ${BASE_PATH}/health 而非裸 /health', async () => {
    const fetchMock = vi.mocked(global.fetch);
    fetchMock.mockResolvedValue(
      new Response(JSON.stringify({ data: { mode: 'prod', version: '1.0.0' } }), { status: 200 }),
    );
    await getOpsHealth();
    const url = fetchMock.mock.calls[0][0] as string;
    // BASE_PATH 默认 '/ops'，测试运行时 import.meta.env.VITE_BASE_PATH 未注入也走默认
    expect(url).toBe('/ops/health');
  });

  it('200 返回解析后的 JSON', async () => {
    vi.mocked(global.fetch).mockResolvedValue(
      new Response(JSON.stringify({ data: { mode: 'prod', version: '1.0.0' } }), { status: 200 }),
    );
    const r = await getOpsHealth();
    expect(r).toEqual({ data: { mode: 'prod', version: '1.0.0' } });
  });

  it('非 200 返回 null', async () => {
    vi.mocked(global.fetch).mockResolvedValue(new Response('', { status: 500 }));
    const r = await getOpsHealth();
    expect(r).toBeNull();
  });
});
```

- [ ] **Step 1.2：运行测试确认失败**

```bash
cd ops-site/web && bun run test src/lib/__tests__/health.test.ts
```

预期：FAIL，提示 `Cannot find module '@/lib/health'`。

- [ ] **Step 1.3：实现 `lib/health.ts`**

文件 `ops-site/web/src/lib/health.ts`：

```ts
import { BASE_PATH } from './env';

export interface OpsHealth {
  data: { mode: string; version: string };
}

/**
 * 获取 ops-site 自身健康状态。
 *
 * 必须走 ${BASE_PATH}/health 而非裸 /health：
 * 同域反代部署下（生产默认形态），nginx 把 /ops/* 转给 ops-site Go 进程，
 * 裸 /health 会落到主站根路径，返回主站健康状态甚至 404。
 *
 * 不带 Authorization 头：/health 是公开探活端点，加头反而触发主站鉴权链。
 */
export async function getOpsHealth(): Promise<OpsHealth | null> {
  const r = await fetch(`${BASE_PATH}/health`);
  return r.ok ? ((await r.json()) as OpsHealth) : null;
}
```

- [ ] **Step 1.4：运行测试确认通过**

```bash
cd ops-site/web && bun run test src/lib/__tests__/health.test.ts
```

预期：3 passed。

- [ ] **Step 1.5：HealthCard 切到 getOpsHealth**

修改 `ops-site/web/src/routes/dashboard/index.tsx`，将 HealthCard 中的 fetch 替换：

```tsx
// 顶部 import 增加：
import { getOpsHealth } from '@/lib/health'

// HealthCard 内部 queryFn 替换为：
function HealthCard() {
  const { data, isLoading } = useQuery({
    queryKey: ['dashboard', 'health'],
    queryFn: getOpsHealth,
    refetchInterval: 30_000,
  })
  if (isLoading) return <StatCard icon={ShieldCheck} label="服务状态" value="…" />
  if (!data) return <StatCard icon={ShieldCheck} label="服务状态" value="离线" tone="danger" />
  return (
    <StatCard
      icon={ShieldCheck}
      label="服务状态"
      value="在线"
      hint={`mode=${data.data.mode} version=${data.data.version}`}
      tone="success"
    />
  )
}
```

注意：dashboard 内部 StatCard 是页内手写的（接口含 `icon/tone/hint`），与 `composite/StatCard` 接口不一致，**本批不替换**（属批 3 §3.2 范围）。

- [ ] **Step 1.6：跑全量 lint + test + build**

```bash
cd ops-site/web && bun run lint && bun run test && bun run build
```

预期：全绿。

- [ ] **Step 1.7：commit**

```bash
git add ops-site/web/src/lib/health.ts ops-site/web/src/lib/__tests__/health.test.ts ops-site/web/src/routes/dashboard/index.tsx
git commit -m "fix(ops-site/dashboard): HealthCard 走 BASE_PATH/health 修同域反代 base path bug

新建 lib/health.ts 封装 getOpsHealth()，HealthCard 通过它访问 \${BASE_PATH}/health
而非裸 /health。同域反代下原代码会被 nginx 路由到主站根路径，卡片显示的'在线'
可能根本不是 ops-site 状态。

依据 docs/superpowers/specs/2026-06-11-ops-site-design-review-iteration-design.md §1.1。"
```

---

## Task 2：删 `_admin/audit.tsx` 占位路由

**目的：** 修 spec §1.2 路由二义。`routes/audit/index.tsx`（真页面）与 `routes/_admin/audit.tsx`（"审计 (placeholder)"）并存，路由树同时生成 `/audit` 与 `/audit/`。

**Files:**
- Delete: `ops-site/web/src/routes/_admin/audit.tsx`
- Auto-regen: `ops-site/web/src/routeTree.gen.ts`（由 `tsr generate` 重建）

- [ ] **Step 2.1：确认占位文件内容是占位**

```bash
cat ops-site/web/src/routes/_admin/audit.tsx
```

预期：内容为简短组件，文案含"审计 (placeholder)"。如发现已变更（被人接管为真实业务页），停止本任务、汇报。

- [ ] **Step 2.2：删除占位文件**

```bash
rm ops-site/web/src/routes/_admin/audit.tsx
```

- [ ] **Step 2.3：重新生成路由树**

```bash
cd ops-site/web && bunx tsr generate
```

如果 `tsr` 命令不存在，改为：

```bash
cd ops-site/web && bun run dev &
sleep 3 && kill %1
```

启动 dev 服务器会触发 `@tanstack/router-plugin` 重新生成 `routeTree.gen.ts`。

- [ ] **Step 2.4：验证路由树只剩一处 /audit**

```bash
grep -n "'/audit" ops-site/web/src/routeTree.gen.ts
```

预期：只匹配真路由 `/audit/`（来自 `routes/audit/index.tsx`），不再有 `_admin/audit` 相关条目。

- [ ] **Step 2.5：跑现有 audit 测试**

```bash
cd ops-site/web && bun run test src/routes/audit
```

预期：现有 audit 测试集全绿（如有）；如该路径无测试文件，跳过本步。

- [ ] **Step 2.6：跑全量构建**

```bash
cd ops-site/web && bun run lint && bun run test && bun run build
```

预期：全绿。

- [ ] **Step 2.7：commit**

```bash
git add -A ops-site/web/src/routes/_admin/audit.tsx ops-site/web/src/routeTree.gen.ts
git commit -m "fix(ops-site): 删除 /audit 占位路由消除二义

routes/_admin/audit.tsx 是 '审计 (placeholder)' 占位组件，与真实 routes/audit/index.tsx
并存导致 routeTree 生成 /audit 与 /audit/ 两个节点，命中谁取决于 TanStack Router 内部
排序，QA 基线踩在未定义行为上。

依据 docs/superpowers/specs/2026-06-11-ops-site-design-review-iteration-design.md §1.2。"
```

---

## Task 3：侧栏补「告警配置」「SQL 模板」入口 + sql-templates 改 EmptyState

**目的：** 修 spec §1.3 信息架构问题。`/alert-config` 完整实现却无导航入口；`/sql-templates` 是无说明占位页。

**Files:**
- Modify: `ops-site/web/src/components/layout/Sidebar.tsx`
- Modify: `ops-site/web/src/routes/_admin/sql-templates.tsx`

- [ ] **Step 3.1：侧栏运维组追加两项**

修改 `ops-site/web/src/components/layout/Sidebar.tsx`，更新 lucide-react 导入与 `opsNavItems`：

```tsx
import { Link } from '@tanstack/react-router';
import {
  LayoutDashboard, Radio, LineChart, Wallet, Key, FlaskConical,
  ScrollText, Activity, Link2, BellRing, Database,
} from 'lucide-react';

const businessNavItems = [
  { to: '/portal', label: '管理门户', icon: LayoutDashboard },
  { to: '/channel', label: '渠道管理', icon: Radio },
  { to: '/dashboard', label: '数据看板', icon: LineChart },
  { to: '/balance', label: '余额管理', icon: Wallet },
  { to: '/token', label: '令牌管理', icon: Key },
  { to: '/modeltest', label: '模型测试', icon: FlaskConical },
] as const;

const opsNavItems = [
  { to: '/cron-status', label: 'Cron 状态', icon: Activity },
  { to: '/audit', label: '审计日志', icon: ScrollText },
  { to: '/portal-links', label: 'Portal 管理', icon: Link2 },
  { to: '/alert-config', label: '告警配置', icon: BellRing },
  { to: '/sql-templates', label: 'SQL 模板', icon: Database },
] as const;
```

下方组件渲染逻辑不变。

- [ ] **Step 3.2：sql-templates 改 EmptyState**

修改 `ops-site/web/src/routes/_admin/sql-templates.tsx`：

```tsx
import { createFileRoute } from '@tanstack/react-router';
import { EmptyState } from '@/components/composite/EmptyState';

export const Route = createFileRoute('/_admin/sql-templates')({
  component: SqlTemplatesPage,
});

function SqlTemplatesPage() {
  return (
    <EmptyState
      variant="empty"
      message="SQL 模板（建设中）：只读 SQL 模板浏览，W1 范围交付"
    />
  );
}
```

注意：当前 `composite/EmptyState` 接口为 `{ variant?, message, onRetry? }`（非 spec §1.3 草稿中的 `title/description`）。本任务沿用现有接口避免改 composite；EmptyState 接口扩展（增加 `title`/`action`）属于批 3 §3.5 范围。

- [ ] **Step 3.3：浏览器手测（dev 起后看一眼）**

```bash
cd ops-site && ./dev.sh fe up
# 浏览器打开 /ops/，登录后看侧栏运维组是否有 5 项；点 SQL 模板应显示"建设中"文案
./dev.sh fe down
```

如 dev.sh 未提供 `fe up/down` 子命令，按当前项目 dev 启动方式手测；不阻塞 commit。

- [ ] **Step 3.4：跑全量构建**

```bash
cd ops-site/web && bun run lint && bun run test && bun run build
```

预期：全绿。

- [ ] **Step 3.5：commit**

```bash
git add ops-site/web/src/components/layout/Sidebar.tsx ops-site/web/src/routes/_admin/sql-templates.tsx
git commit -m "feat(ops-site/sidebar): 补告警配置/SQL 模板入口，sql-templates 改 EmptyState

侧栏运维组追加 BellRing(告警配置)/Database(SQL 模板)；sql-templates 占位页改用
composite/EmptyState 显式标注'建设中：W1 范围交付'，避免误入者以为是坏页。

依据 docs/superpowers/specs/2026-06-11-ops-site-design-review-iteration-design.md §1.3。"
```

---

## Task 4：首页 `/` 改 redirect 到 `/dashboard`

**目的：** 修 spec §1.4 首部分。生产用户落到 `/` 看到的是开发期占位语「ops-site V1 dev mode」。

**Files:**
- Modify: `ops-site/web/src/routes/index.tsx`

- [ ] **Step 4.1：实现 redirect**

替换 `ops-site/web/src/routes/index.tsx` 全文：

```tsx
import { createFileRoute, redirect } from '@tanstack/react-router';

export const Route = createFileRoute('/')({
  beforeLoad: () => {
    throw redirect({ to: '/dashboard' });
  },
});
```

注意：去掉 `component: Home`——`beforeLoad` 抛 redirect 后路由不会渲染。删掉原 `Home` 函数。

- [ ] **Step 4.2：跑全量构建**

```bash
cd ops-site/web && bun run lint && bun run test && bun run build
```

预期：全绿。

- [ ] **Step 4.3：手测验证**

启动 dev，浏览器访问 `http://localhost:3002/ops/`（带或不带尾斜杠），应自动跳到 `/ops/dashboard`。如已登录跳到 dashboard；未登录目前会触发 401 → toast → 1.5s 跳 login（hack 流程，批 2 §2.2 修），不阻塞本任务。

- [ ] **Step 4.4：commit**

```bash
git add ops-site/web/src/routes/index.tsx
git commit -m "feat(ops-site): 首页 / 改 redirect 到 /dashboard

去掉 dev 占位文案'ops-site V1 dev mode'。生产用户访问根路径直接落到看板。

依据 docs/superpowers/specs/2026-06-11-ops-site-design-review-iteration-design.md §1.4。"
```

---

## Task 5：`lib/auth.ts` 新增 `resolveAuthSource()` + 单测

**目的：** Topbar 改造（Task 6）需要区分「令牌登录 / cookie 会话」两种来源。把判定逻辑下沉到 `lib/auth.ts`，避免 Topbar 直接读 localStorage。

**Files:**
- Modify: `ops-site/web/src/lib/auth.ts`（追加导出函数，不动现有函数）
- Test: `ops-site/web/src/lib/__tests__/auth.test.ts`

注意：`lib/__tests__/` 目录由 Task 1 创建。

- [ ] **Step 5.1：写失败测试**

文件 `ops-site/web/src/lib/__tests__/auth.test.ts`：

```ts
import { describe, it, expect, beforeEach } from 'vitest';
import { resolveAuthSource } from '@/lib/auth';

describe('resolveAuthSource', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it('localStorage 有 access_token → token', () => {
    localStorage.setItem('access_token', 'abc');
    expect(resolveAuthSource()).toBe('token');
  });

  it('localStorage 无 access_token → cookie', () => {
    expect(resolveAuthSource()).toBe('cookie');
  });

  it('access_token 为空字符串 → cookie（不算令牌登录）', () => {
    localStorage.setItem('access_token', '');
    expect(resolveAuthSource()).toBe('cookie');
  });
});
```

- [ ] **Step 5.2：运行测试确认失败**

```bash
cd ops-site/web && bun run test src/lib/__tests__/auth.test.ts
```

预期：FAIL，提示 `resolveAuthSource` 未导出。

- [ ] **Step 5.3：实现 resolveAuthSource**

在 `ops-site/web/src/lib/auth.ts` 末尾追加：

```ts
export type AuthSource = 'token' | 'cookie';

/**
 * 判定当前登录来源。
 *
 * - 'token'：通过 ops-site 自有登录页粘贴主站令牌登录（localStorage['access_token'] 有值）
 * - 'cookie'：直接复用主站同域 cookie 会话（无 access_token，由主站 web 写的 'user' 镜像）
 *
 * Topbar 用此判定显示身份徽章颜色与退出文案。
 */
export function resolveAuthSource(): AuthSource {
  const token = localStorage.getItem(TOKEN_KEY);
  return token ? 'token' : 'cookie';
}
```

- [ ] **Step 5.4：运行测试确认通过**

```bash
cd ops-site/web && bun run test src/lib/__tests__/auth.test.ts
```

预期：3 passed。

- [ ] **Step 5.5：跑全量 lint + test**

```bash
cd ops-site/web && bun run lint && bun run test
```

预期：全绿。

- [ ] **Step 5.6：commit**

```bash
git add ops-site/web/src/lib/auth.ts ops-site/web/src/lib/__tests__/auth.test.ts
git commit -m "feat(ops-site/auth): 新增 resolveAuthSource 区分令牌/cookie 登录

为 Topbar 身份徽章准备数据源。判定逻辑：localStorage['access_token'] 有 → token，
否则 cookie。空字符串视为无（兜底）。

依据 docs/superpowers/specs/2026-06-11-ops-site-design-review-iteration-design.md §1.4。"
```

---

## Task 6：Topbar 改造（身份徽章 + DEV 徽章 + cookie 退出提示）

**目的：** 修 spec §1.4 后半部分。当前 Topbar 硬编码"V1 开发环境"，生产也显示；操作者看不到自己身份；cookie 模式退出语义不清。

承接说明：本任务用 `localStorage` 直读实现身份徽章；批 2 §2.5 会再次升级数据源到 router context（spec 已显式标注「渐进升级」）。

**Files:**
- Modify: `ops-site/web/src/components/layout/Topbar.tsx`
- Test: `ops-site/web/src/components/layout/__tests__/Topbar.test.tsx`

注意：`components/layout/__tests__/` 目录此前不存在（验证：`ls ops-site/web/src/components/layout/`），需新建。如项目偏好同目录命名（如 composite 那样），改用 `Topbar.test.tsx` 同目录——先验证：

```bash
ls ops-site/web/src/components/layout/
```

如已有 `*.test.tsx` 同目录，沿用同目录命名；本计划默认用 `__tests__/` 子目录（与 lib 一致）。

- [ ] **Step 6.1：写失败测试**

文件 `ops-site/web/src/components/layout/__tests__/Topbar.test.tsx`：

```tsx
import { describe, it, expect, beforeEach, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import { Topbar } from '@/components/layout/Topbar';
import * as notify from '@/lib/notify';

describe('Topbar', () => {
  beforeEach(() => {
    localStorage.clear();
    vi.restoreAllMocks();
  });

  it('显示 UID + 令牌登录徽章（access_token 存在）', () => {
    localStorage.setItem('access_token', 'abc');
    localStorage.setItem('uid', '1');
    render(<Topbar onLogout={() => {}} />);
    expect(screen.getByText(/UID 1/)).toBeInTheDocument();
    expect(screen.getByText(/令牌登录/)).toBeInTheDocument();
  });

  it('显示 UID + cookie 会话徽章（无 access_token）', () => {
    localStorage.setItem('uid', '2');
    render(<Topbar onLogout={() => {}} />);
    expect(screen.getByText(/UID 2/)).toBeInTheDocument();
    expect(screen.getByText(/cookie 会话/)).toBeInTheDocument();
  });

  it('uid 缺失时显示"未登录"', () => {
    render(<Topbar onLogout={() => {}} />);
    expect(screen.getByText(/未登录/)).toBeInTheDocument();
  });

  it('DEV 模式显示开发环境徽章', () => {
    // import.meta.env.DEV 在 vitest 默认为 true
    render(<Topbar onLogout={() => {}} />);
    expect(screen.getByText(/开发环境/)).toBeInTheDocument();
  });

  it('cookie 模式点退出会 toast 提示主站会话仍有效', () => {
    const infoSpy = vi.spyOn(notify, 'info').mockImplementation(() => {});
    localStorage.setItem('uid', '1');
    const onLogout = vi.fn();
    render(<Topbar onLogout={onLogout} />);
    screen.getByRole('button', { name: /退出/ }).click();
    expect(infoSpy).toHaveBeenCalledWith(expect.stringContaining('主站会话仍有效'));
    expect(onLogout).toHaveBeenCalled();
  });

  it('token 模式点退出不出现主站会话提示', () => {
    const infoSpy = vi.spyOn(notify, 'info').mockImplementation(() => {});
    localStorage.setItem('access_token', 'abc');
    localStorage.setItem('uid', '1');
    const onLogout = vi.fn();
    render(<Topbar onLogout={onLogout} />);
    screen.getByRole('button', { name: /退出/ }).click();
    expect(infoSpy).not.toHaveBeenCalled();
    expect(onLogout).toHaveBeenCalled();
  });
});
```

注意：测试用 `notify.info` 假设 `lib/notify.ts` 已导出 `info()`。如果只导出 `success/error/warning`（先 grep 验证），把 §6.3 实现里的 `notify.info` 替换为 `notify.warning` 并同步更新测试。

- [ ] **Step 6.2：运行测试确认失败**

```bash
cd ops-site/web && bun run test src/components/layout/__tests__/Topbar.test.tsx
```

预期：FAIL（找不到 UID 徽章 / 退出 toast 等元素）。

- [ ] **Step 6.3：实现新版 Topbar**

替换 `ops-site/web/src/components/layout/Topbar.tsx` 全文：

```tsx
import { LogOut, User } from 'lucide-react';
import { resolveAuthSource, resolveUid } from '@/lib/auth';
import { info } from '@/lib/notify';

interface TopbarProps { onLogout: () => void; }

export function Topbar({ onLogout }: TopbarProps) {
  const uid = resolveUid();
  const source = resolveAuthSource();

  const handleLogout = () => {
    if (source === 'cookie') {
      info('已退出 ops-site，主站会话仍有效（如需完全登出请到主站操作）');
    }
    onLogout();
  };

  return (
    <header className="flex h-14 items-center justify-between border-b border-slate-200 bg-white px-6">
      <div className="flex items-center gap-3">
        {uid != null ? (
          <span
            className={
              'inline-flex items-center gap-1.5 rounded-md px-2 py-0.5 text-xs font-medium ' +
              (source === 'token'
                ? 'bg-blue-50 text-blue-700'
                : 'bg-amber-50 text-amber-700')
            }
          >
            <User className="h-3.5 w-3.5" />
            UID {uid} · {source === 'token' ? '令牌登录' : 'cookie 会话'}
          </span>
        ) : (
          <span className="text-xs text-slate-500">未登录</span>
        )}
        {import.meta.env.DEV && (
          <span className="inline-flex items-center rounded-md bg-slate-100 px-2 py-0.5 text-xs text-slate-600">
            开发环境
          </span>
        )}
      </div>
      <button
        type="button"
        onClick={handleLogout}
        className="flex items-center gap-1.5 text-sm text-slate-500 transition-colors hover:text-red-600"
      >
        <LogOut className="h-4 w-4" />
        <span>{source === 'cookie' ? '退出 ops-site' : '退出'}</span>
      </button>
    </header>
  );
}
```

- [ ] **Step 6.4：验证 notify.info 是否存在**

```bash
grep -n "export function info\|export const info" ops-site/web/src/lib/notify.ts
```

如未导出 `info`，看现有有什么（success/error/warning），二选一：
- (a) 在 `lib/notify.ts` 加 `info` 导出（一行：`export const info = (msg: string) => toast.info(msg);`，沿用文件已有 toast 实例）；
- (b) 测试与实现里 `info` 改为 `warning`（cookie 退出更接近"提示"语义，也能接受）。

本计划默认 (a)：保持语义清晰。

- [ ] **Step 6.5：运行测试确认通过**

```bash
cd ops-site/web && bun run test src/components/layout/__tests__/Topbar.test.tsx
```

预期：6 passed（DEV 徽断言 + UID 三态 + 退出两态）。

- [ ] **Step 6.6：跑全量 lint + test + build**

```bash
cd ops-site/web && bun run lint && bun run test && bun run build
```

预期：全绿。

- [ ] **Step 6.7：commit**

```bash
git add ops-site/web/src/components/layout/Topbar.tsx \
        ops-site/web/src/components/layout/__tests__/Topbar.test.tsx \
        ops-site/web/src/lib/notify.ts
git commit -m "feat(ops-site/topbar): 显示身份徽章+DEV 徽章，cookie 退出补提示

- 删硬编码'V1 开发环境'，仅 import.meta.env.DEV 时显示开发环境徽章
- 新增身份徽章：UID + 登录方式（token=蓝/cookie=琥珀）
- cookie 模式退出 toast 提示'主站会话仍有效'
- 退出按钮文案 cookie 模式改为'退出 ops-site'

数据源直读 localStorage（批 2 §2.5 会升级为 router context）。

依据 docs/superpowers/specs/2026-06-11-ops-site-design-review-iteration-design.md §1.4。"
```

---

## Task 7：新建 `composite/PageHeader.tsx` + 单测

**目的：** 抽 spec §1.5 的页头 composite 组件，本批仅给 channel/$id 套用（Task 8）；批 3 §3.5 落地规范时给其他页面套用。

**Files:**
- Create: `ops-site/web/src/components/composite/PageHeader.tsx`
- Test: `ops-site/web/src/components/composite/PageHeader.test.tsx`（沿用 composite 同目录命名）

- [ ] **Step 7.1：写失败测试**

文件 `ops-site/web/src/components/composite/PageHeader.test.tsx`：

```tsx
import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { PageHeader } from '@/components/composite/PageHeader';
import { createMemoryHistory, createRouter, RouterProvider, createRootRoute, createRoute, Outlet } from '@tanstack/react-router';

// 最小化 router 上下文（PageHeader 用 Link 时需要）
function renderWithRouter(ui: React.ReactNode) {
  const rootRoute = createRootRoute({ component: () => <Outlet /> });
  const indexRoute = createRoute({ getParentRoute: () => rootRoute, path: '/', component: () => <>{ui}</> });
  const channelRoute = createRoute({ getParentRoute: () => rootRoute, path: '/channel', component: () => <div>渠道列表</div> });
  const router = createRouter({
    routeTree: rootRoute.addChildren([indexRoute, channelRoute]),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  });
  return render(<RouterProvider router={router} />);
}

describe('PageHeader', () => {
  it('渲染标题与副标题', () => {
    renderWithRouter(<PageHeader title="渠道详情" subtitle="OpenAI 官方" />);
    expect(screen.getByRole('heading', { name: '渠道详情' })).toBeInTheDocument();
    expect(screen.getByText('OpenAI 官方')).toBeInTheDocument();
  });

  it('back.to 渲染为 router Link', () => {
    renderWithRouter(<PageHeader title="渠道详情" back={{ to: '/channel' }} />);
    const link = screen.getByRole('link', { name: /返回/ });
    expect(link).toHaveAttribute('href', '/channel');
  });

  it('back.onClick 渲染为 button 并触发回调', () => {
    const onClick = vi.fn();
    renderWithRouter(<PageHeader title="渠道详情" back={{ onClick }} />);
    fireEvent.click(screen.getByRole('button', { name: /返回/ }));
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it('actions 插槽渲染', () => {
    renderWithRouter(
      <PageHeader title="渠道详情" actions={<button>导出</button>} />,
    );
    expect(screen.getByRole('button', { name: '导出' })).toBeInTheDocument();
  });

  it('无 back 时不渲染返回控件', () => {
    renderWithRouter(<PageHeader title="渠道详情" />);
    expect(screen.queryByRole('link', { name: /返回/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /返回/ })).not.toBeInTheDocument();
  });
});
```

注意：上面 `renderWithRouter` 的 boilerplate 较重；如果项目已有 `test-utils` 提供 `renderWithRouter`，直接复用。先验证：

```bash
ls ops-site/web/src/test-utils/ 2>/dev/null || ls ops-site/web/src/test/ 2>/dev/null
grep -rn "renderWithRouter\|RouterProvider" ops-site/web/src --include='*.test.tsx' | head -5
```

如已有工具，导入复用，删本测试中 `renderWithRouter` 局部定义。

- [ ] **Step 7.2：运行测试确认失败**

```bash
cd ops-site/web && bun run test src/components/composite/PageHeader.test.tsx
```

预期：FAIL，提示 `Cannot find module '@/components/composite/PageHeader'`。

- [ ] **Step 7.3：实现 PageHeader**

文件 `ops-site/web/src/components/composite/PageHeader.tsx`：

```tsx
import type { ReactNode } from 'react';
import { Link } from '@tanstack/react-router';
import { ArrowLeft } from 'lucide-react';

type BackProp =
  | { to: string; onClick?: never }
  | { to?: never; onClick: () => void };

interface PageHeaderProps {
  title: ReactNode;
  subtitle?: ReactNode;
  back?: BackProp;
  actions?: ReactNode;
}

/**
 * 页头规范组件。统一标题/副标题/返回/右侧操作位四要素。
 *
 * back 二选一：
 * - { to: '/channel' } → router Link（适合"返回列表"语义）
 * - { onClick: () => router.history.back() } → button（适合"返回上一页"语义）
 */
export function PageHeader({ title, subtitle, back, actions }: PageHeaderProps) {
  return (
    <div className="mb-6 flex items-start justify-between gap-4">
      <div className="flex items-start gap-3">
        {back && (
          back.to !== undefined ? (
            <Link
              to={back.to}
              aria-label="返回"
              className="mt-0.5 inline-flex h-8 w-8 items-center justify-center rounded-md border border-slate-200 text-slate-500 transition-colors hover:border-slate-300 hover:text-slate-900"
            >
              <ArrowLeft className="h-4 w-4" />
            </Link>
          ) : (
            <button
              type="button"
              aria-label="返回"
              onClick={back.onClick}
              className="mt-0.5 inline-flex h-8 w-8 items-center justify-center rounded-md border border-slate-200 text-slate-500 transition-colors hover:border-slate-300 hover:text-slate-900"
            >
              <ArrowLeft className="h-4 w-4" />
            </button>
          )
        )}
        <div>
          <h1 className="text-2xl font-bold text-slate-900">{title}</h1>
          {subtitle && <p className="mt-1 text-sm text-slate-500">{subtitle}</p>}
        </div>
      </div>
      {actions && <div className="flex items-center gap-2">{actions}</div>}
    </div>
  );
}
```

- [ ] **Step 7.4：运行测试确认通过**

```bash
cd ops-site/web && bun run test src/components/composite/PageHeader.test.tsx
```

预期：5 passed。

- [ ] **Step 7.5：commit**

```bash
git add ops-site/web/src/components/composite/PageHeader.tsx ops-site/web/src/components/composite/PageHeader.test.tsx
git commit -m "feat(ops-site/composite): 新增 PageHeader 组件（标题/副标题/返回/操作位）

统一页头规范：title 必填，subtitle/back/actions 选填。back 二选一——to(router Link)
或 onClick(button)。本批 §1.5 仅渠道详情页套用，其他页推批 3 §3.5。

依据 docs/superpowers/specs/2026-06-11-ops-site-design-review-iteration-design.md §1.5。"
```

---

## Task 8：渠道详情页套用 PageHeader

**目的：** 修 spec §1.5 后半部分。`/channel/$id` 当前 h1 直接写"渠道详情：{name}"，无返回入口。

**Files:**
- Modify: `ops-site/web/src/features/channel/components/ChannelDetailPage.tsx`

- [ ] **Step 8.1：替换 h1 为 PageHeader**

定位 `ChannelDetailPage.tsx` 中（约 39-43 行）：

```tsx
{/* 标题 */}
<h1 className="text-2xl font-bold mb-6">
  渠道详情：{system.name}
</h1>
```

替换为：

```tsx
<PageHeader
  title={`渠道 #${system.id}`}
  subtitle={system.name}
  back={{ to: '/channel' }}
/>
```

并在文件顶部 import 区追加：

```tsx
import { PageHeader } from '@/components/composite/PageHeader';
```

注意：`title` 用 `渠道 #${id}`、`subtitle` 用 `name`，便于扫一眼定位渠道编号；如评审更喜欢原"渠道详情：xxx"形态，把 title 改回该字符串、subtitle 留空也行——这是显示偏好，不影响后续。

- [ ] **Step 8.2：跑全量 lint + test + build**

```bash
cd ops-site/web && bun run lint && bun run test && bun run build
```

预期：全绿。如有 ChannelDetailPage 现存测试，断言可能依赖原 h1 文案需同步更新；先跑：

```bash
cd ops-site/web && bun run test src/features/channel
```

发现失败再调测试。

- [ ] **Step 8.3：手测**

启动 dev，浏览器进入任意 `/ops/channel/<id>`，应看到：
- 页头左上角"渠道 #<id>"+下方副标题渠道名+左侧返回箭头按钮；
- 点返回箭头跳到 `/ops/channel`（路由 Link，非 history.back）。

- [ ] **Step 8.4：commit**

```bash
git add ops-site/web/src/features/channel/components/ChannelDetailPage.tsx
git commit -m "feat(ops-site/channel): 详情页套用 PageHeader（含返回列表入口）

把页内手写 h1'渠道详情：xxx'换为 composite/PageHeader：
- title='渠道 #<id>'，subtitle=渠道名
- back={ to: '/channel' } 渲染返回箭头链接

dashboard/balance/audit 三页推批 3 §3.5 一并落地（spec §1.7 已预留）。

依据 docs/superpowers/specs/2026-06-11-ops-site-design-review-iteration-design.md §1.5。"
```

---

## 整批验收清单

按顺序完成 Task 1-8 后，跑一次整批验收：

```bash
cd ops-site/web
bun run lint
bun run test
bun run build
```

逐项核对：

- [ ] `grep -n "fetch('/health')" ops-site/web/src/` 无命中（旧 fetch 已替换）。
- [ ] `grep -n "BASE_PATH" ops-site/web/src/lib/health.ts` 命中（新封装存在）。
- [ ] `ls ops-site/web/src/routes/_admin/audit.tsx` 不存在（占位删除）。
- [ ] `grep -c "'/audit" ops-site/web/src/routeTree.gen.ts` 仅匹配真路由。
- [ ] 浏览器访问 `/ops/`：自动跳到 `/ops/dashboard`。
- [ ] 浏览器访问 `/ops/sql-templates`：显示 EmptyState"建设中"文案。
- [ ] 侧栏运维组共 5 项：Cron 状态 / 审计日志 / Portal 管理 / 告警配置 / SQL 模板。
- [ ] Topbar 显示`UID {n} · 令牌登录` 蓝徽章（或 `cookie 会话` 琥珀徽章）；DEV 时另显示灰色"开发环境"徽章；prod 构建无该徽章。
- [ ] cookie 模式点退出会出现一条 toast 提示主站会话仍有效。
- [ ] `/channel/<id>`：左上角有返回箭头 + "渠道 #<id>" 标题 + 渠道名副标题；返回跳到 `/channel`。
- [ ] 浏览器 DevTools Network：`/health` 请求路径为 `/ops/health`。

## 与后续批的衔接

批 1 完成后，按 spec §0 的依赖图，继续：

- **批 2 鉴权与登录体验**：依赖批 1 已交付的`PageHeader`、`resolveAuthSource`，并会再次升级 Topbar 数据源到 router context（spec §2.5 已显式标注「渐进升级」）。
- **批 3 / 批 4** 可与批 2 串行后并行；spec §0「批间依赖与并行性」描述了合并顺序。

调用方式：批 1 全部 commit 推到分支并合并主线后，再次调用 `/aib:superpowers-writing-plans` 并把 spec §2 切片传入（"基于 spec §2 生成批 2 实施计划"）。

## 编码作业铁律提醒（每个 Task 都适用）

- 每个 Task 一个 commit，commit message 必须引用 spec 章节号（已在每个 Task 末尾示例中体现）。
- 测试先行：每个新文件先写 `*.test.ts(x)`，跑确认 FAIL，再写实现，跑确认 PASS。
- 不引入新依赖（lucide-react / TanStack 全家桶 / vitest 已齐）。
- 任何 `bg-gray-*` 出现都视为破窗——本批未触及，但 grep 验收清单防引回归。
- 严格中文 commit；不引入 i18n 字符串（spec 已明确 i18next 在批外）。
