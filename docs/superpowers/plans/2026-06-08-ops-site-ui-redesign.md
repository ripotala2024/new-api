# ops-site 前端 UI 统一改造 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 ops-site 前端从"每页各写各的"改造成一套 shadcn 为底、原型配色为皮的共享组件体系，全站 11 页统一套用 页头→StatCard→FilterBar→表格→分页 的基线结构。

**Architecture:** 三层组件目录 `components/ui`（shadcn 原子）+ `components/composite`（业务复合组件）+ `components/layout`（布局壳）。排序/分页纯前端，零后端改动。`confirm()` 保留 Promise 签名换真模态。三阶段推进：组件库地基 → 渠道+令牌样板页 → 全站铺开。

**Tech Stack:** React 19, TypeScript, TanStack Router/Query/Table/Virtual, shadcn (base-nova), Tailwind 3.4, Vitest + Testing Library, sonner, lucide-react。

**设计文档:** `docs/superpowers/specs/2026-06-08-ops-site-ui-redesign-design.md`

**前置事实（已核查现状）:**
- `components.json` 已存在，但 css 路径写成 `src/styles/index.css`（实际是 `global.css`）、icon 写 hugeicons（实际用 lucide）—— 需修正
- 缺 `src/lib/utils.ts`（shadcn 的 `cn()`）、缺 `clsx`/`tailwind-merge`/`class-variance-authority` 依赖
- `Toaster richColors` 已在 `src/main.tsx` 挂好
- 测试范式：Vitest + Testing Library + `vi.mock`
- 工作目录约定：所有命令在 `ops-site/web/` 下执行
- 包管理器：bun（铁律 3）

---

## File Structure

新增：
- `src/lib/utils.ts` — shadcn `cn()` 工具
- `src/components/ui/{button,badge,input,select,card,dialog,table,skeleton}.tsx` — shadcn 原子
- `src/components/composite/{StatCard,StatCardGroup,FilterBar,DataTable,Pagination,Drawer,ConfirmHost,EmptyState}.tsx` — 业务复合组件
- `src/components/layout/{AppShell,Sidebar,Topbar}.tsx` — 布局壳
- 各组件对应 `*.test.tsx`

修改：
- `src/lib/confirm.ts` — 换真模态实现（保留签名）
- `src/routes/__root.tsx` — 布局拆进 AppShell + 挂 ConfirmHost
- `src/styles/tokens.css` — 补 shadcn CSS 变量
- 各 feature 页面 → 改用 composite 组件

---

# 阶段 1 — 组件库地基

## Task 1: shadcn 前置修复 + cn() 工具

**Files:**
- Modify: `ops-site/web/components.json`
- Create: `ops-site/web/src/lib/utils.ts`
- Create: `ops-site/web/src/lib/utils.test.ts`

- [ ] **Step 1: 安装缺失依赖**

Run（在 `ops-site/web/` 下）：
```bash
bun add clsx tailwind-merge class-variance-authority
```
Expected: 三个包写入 `package.json` dependencies。

- [ ] **Step 2: 修正 components.json 路径与 icon**

把 `components.json` 的 `tailwind.css` 改为 `src/styles/global.css`，`iconLibrary` 改为 `lucide`：
```json
  "tailwind": {
    "config": "tailwind.config.ts",
    "css": "src/styles/global.css",
    "baseColor": "neutral",
    "cssVariables": true,
    "prefix": ""
  },
  "iconLibrary": "lucide",
```

- [ ] **Step 3: 写 cn() 的失败测试**

```ts
// src/lib/utils.test.ts
import { describe, it, expect } from 'vitest';
import { cn } from './utils';

describe('cn', () => {
  it('merges class names', () => {
    expect(cn('a', 'b')).toBe('a b');
  });
  it('dedupes conflicting tailwind classes (last wins)', () => {
    expect(cn('px-2', 'px-4')).toBe('px-4');
  });
  it('drops falsy values', () => {
    expect(cn('a', false && 'b', undefined, 'c')).toBe('a c');
  });
});
```

- [ ] **Step 4: 运行测试确认失败**

Run: `bun run test -- src/lib/utils.test.ts`
Expected: FAIL — `cn` is not defined / 找不到模块。

- [ ] **Step 5: 实现 cn()**

```ts
// src/lib/utils.ts
import { clsx, type ClassValue } from 'clsx';
import { twMerge } from 'tailwind-merge';

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}
```

- [ ] **Step 6: 运行测试确认通过**

Run: `bun run test -- src/lib/utils.test.ts`
Expected: PASS（3 个用例）。

- [ ] **Step 7: 提交**

```bash
git add ops-site/web/package.json ops-site/web/bun.lockb ops-site/web/components.json ops-site/web/src/lib/utils.ts ops-site/web/src/lib/utils.test.ts
git commit -m "chore(ops-site): shadcn 前置修复 + cn() 工具"
```

## Task 2: 主题 CSS 变量 + shadcn 原子组件生成

**Files:**
- Modify: `ops-site/web/src/styles/tokens.css`
- Create: `ops-site/web/src/components/ui/{button,badge,input,select,card,dialog,table,skeleton}.tsx`（CLI 生成）

- [ ] **Step 1: 补 shadcn 所需 CSS 变量**

在 `src/styles/tokens.css` 的 `:root {}` 块末尾（`--font-sans` 之后、闭合 `}` 之前）追加 shadcn 语义变量，映射到原型配色：
```css
  /* shadcn semantic variables (映射到原型浅色系) */
  --background: 0 0% 100%;
  --foreground: 222 47% 11%;        /* #0f172a slate-900 */
  --card: 0 0% 100%;
  --card-foreground: 222 47% 11%;
  --popover: 0 0% 100%;
  --popover-foreground: 222 47% 11%;
  --primary: 221 83% 53%;           /* #2563eb blue-600 */
  --primary-foreground: 0 0% 100%;
  --secondary: 210 40% 96%;         /* #f1f5f9 slate-100 */
  --secondary-foreground: 222 47% 11%;
  --muted: 210 40% 96%;
  --muted-foreground: 215 16% 47%;  /* #64748b slate-500 */
  --accent: 214 95% 93%;            /* #dbeafe blue-100 */
  --accent-foreground: 221 83% 53%;
  --destructive: 0 72% 51%;         /* #dc2626 red-600 */
  --destructive-foreground: 0 0% 100%;
  --border: 214 32% 91%;            /* #e2e8f0 slate-200 */
  --input: 214 32% 91%;
  --ring: 221 83% 53%;
  --radius: 0.5rem;
```

- [ ] **Step 2: 在 tailwind.config.ts 暴露 shadcn 颜色**

在 `theme.extend.colors` 内追加（与现有 slate/blue 并列）：
```ts
        border: 'hsl(var(--border))',
        input: 'hsl(var(--input))',
        ring: 'hsl(var(--ring))',
        background: 'hsl(var(--background))',
        foreground: 'hsl(var(--foreground))',
        primary: { DEFAULT: 'hsl(var(--primary))', foreground: 'hsl(var(--primary-foreground))' },
        secondary: { DEFAULT: 'hsl(var(--secondary))', foreground: 'hsl(var(--secondary-foreground))' },
        destructive: { DEFAULT: 'hsl(var(--destructive))', foreground: 'hsl(var(--destructive-foreground))' },
        muted: { DEFAULT: 'hsl(var(--muted))', foreground: 'hsl(var(--muted-foreground))' },
        accent: { DEFAULT: 'hsl(var(--accent))', foreground: 'hsl(var(--accent-foreground))' },
        card: { DEFAULT: 'hsl(var(--card))', foreground: 'hsl(var(--card-foreground))' },
        popover: { DEFAULT: 'hsl(var(--popover))', foreground: 'hsl(var(--popover-foreground))' },
```

- [ ] **Step 2b: 在 borderRadius 增加 shadcn 三档**

`theme.extend.borderRadius` 内追加：
```ts
        'shadcn-lg': 'var(--radius)',
        'shadcn-md': 'calc(var(--radius) - 2px)',
        'shadcn-sm': 'calc(var(--radius) - 4px)',
```
（不覆盖现有 `lg`/`md`/`sm`，避免破坏既有页面。shadcn 组件改用 `rounded-shadcn-*`。）

- [ ] **Step 3: CLI 生成 8 个原子组件**

Run（在 `ops-site/web/` 下）：
```bash
bunx shadcn@2.1.7 add button badge input select card dialog table skeleton --yes
```
Expected: 在 `src/components/ui/` 下生成 8 个 `.tsx` 文件。若 CLI 因 base-nova style 或 registry 失败，回退手动从 https://ui.shadcn.com 拷贝对应组件源码到 `src/components/ui/`，并把内部 `@/lib/utils` import 保持不变。

- [ ] **Step 4: 校验类型与构建**

Run: `bun run typecheck`
Expected: PASS（无类型错误；若 shadcn 组件引用了未装的 radix 包，按报错 `bun add` 补齐对应 `@radix-ui/*`）。

- [ ] **Step 5: 提交**

```bash
git add ops-site/web/src/styles/tokens.css ops-site/web/tailwind.config.ts ops-site/web/src/components/ui ops-site/web/package.json ops-site/web/bun.lockb
git commit -m "feat(ops-site): shadcn 主题变量 + 生成 8 个 ui 原子组件"
```

## Task 3: StatCard + StatCardGroup（点击即筛选）

**Files:**
- Create: `ops-site/web/src/components/composite/StatCard.tsx`
- Create: `ops-site/web/src/components/composite/StatCard.test.tsx`

- [ ] **Step 1: 写失败测试**

```tsx
// src/components/composite/StatCard.test.tsx
import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { StatCard, StatCardGroup } from './StatCard';

describe('StatCard', () => {
  it('renders label and value', () => {
    render(<StatCard label="全部渠道" value={128} />);
    expect(screen.getByText('全部渠道')).toBeInTheDocument();
    expect(screen.getByText('128')).toBeInTheDocument();
  });

  it('fires onClick when clicked', () => {
    const onClick = vi.fn();
    render(<StatCard label="已启用" value={96} onClick={onClick} />);
    fireEvent.click(screen.getByRole('button'));
    expect(onClick).toHaveBeenCalledOnce();
  });

  it('applies active style when active', () => {
    render(<StatCard label="异常" value={4} active onClick={() => {}} />);
    expect(screen.getByRole('button')).toHaveAttribute('aria-pressed', 'true');
  });

  it('group renders all children in a grid', () => {
    render(
      <StatCardGroup>
        <StatCard label="A" value={1} />
        <StatCard label="B" value={2} />
      </StatCardGroup>,
    );
    expect(screen.getByText('A')).toBeInTheDocument();
    expect(screen.getByText('B')).toBeInTheDocument();
  });
});
```

- [ ] **Step 2: 运行确认失败**

Run: `bun run test -- src/components/composite/StatCard.test.tsx`
Expected: FAIL — 模块不存在。

- [ ] **Step 3: 实现 StatCard + StatCardGroup**

```tsx
// src/components/composite/StatCard.tsx
import type { ReactNode } from 'react';
import { cn } from '@/lib/utils';

interface StatCardProps {
  label: string;
  value: ReactNode;
  sub?: ReactNode;
  active?: boolean;
  onClick?: () => void;
}

export function StatCard({ label, value, sub, active, onClick }: StatCardProps) {
  const clickable = typeof onClick === 'function';
  return (
    <div
      role={clickable ? 'button' : undefined}
      tabIndex={clickable ? 0 : undefined}
      aria-pressed={clickable ? !!active : undefined}
      onClick={onClick}
      onKeyDown={(e) => {
        if (clickable && (e.key === 'Enter' || e.key === ' ')) {
          e.preventDefault();
          onClick!();
        }
      }}
      className={cn(
        'rounded-xl border border-slate-200 bg-white p-[18px_20px] transition-all',
        clickable && 'cursor-pointer select-none hover:-translate-y-px hover:border-blue-500 hover:shadow-md',
        active && 'border-blue-600 shadow-[0_0_0_3px_rgba(37,99,235,0.12)]',
      )}
    >
      <div className="mb-2 text-xs font-medium text-slate-600">{label}</div>
      <div className="text-[26px] font-bold leading-none text-slate-900">{value}</div>
      {sub && <div className="mt-1.5 text-xs text-slate-600">{sub}</div>}
    </div>
  );
}

export function StatCardGroup({ children }: { children: ReactNode }) {
  return <div className="grid grid-cols-2 gap-4 md:grid-cols-4">{children}</div>;
}
```

- [ ] **Step 4: 运行确认通过**

Run: `bun run test -- src/components/composite/StatCard.test.tsx`
Expected: PASS（4 个用例）。

- [ ] **Step 5: 提交**

```bash
git add ops-site/web/src/components/composite/StatCard.tsx ops-site/web/src/components/composite/StatCard.test.tsx
git commit -m "feat(ops-site): StatCard + StatCardGroup 点击筛选组件"
```

## Task 4: ConfirmHost + confirm() 真模态（清铁律 8 违规）

**关键约束:** 保留 `confirm(): Promise<boolean>` 签名，现有调用点（`token/index.tsx`、`TokenActionsForm` 等 `await confirm({...})`）零修改。`ConfirmOptions` 在原有 `{title, message, confirmText?, cancelText?}` 基础上增加可选 `variant?: 'danger' | 'default'`。

**Files:**
- Create: `ops-site/web/src/components/composite/ConfirmHost.tsx`
- Create: `ops-site/web/src/components/composite/ConfirmHost.test.tsx`
- Modify: `ops-site/web/src/lib/confirm.ts`

- [ ] **Step 1: 重写 confirm.ts —— 事件总线 + Promise**

```ts
// src/lib/confirm.ts
export interface ConfirmOptions {
  title: string;
  message: string;
  confirmText?: string;
  cancelText?: string;
  variant?: 'danger' | 'default';
}

type Resolver = (ok: boolean) => void;
type Listener = (options: ConfirmOptions, resolve: Resolver) => void;

let listener: Listener | null = null;

// ConfirmHost 挂载时注册；卸载时清空。
export function registerConfirmListener(fn: Listener | null) {
  listener = fn;
}

export function confirm(options: ConfirmOptions): Promise<boolean> {
  if (!listener) {
    // Host 未挂载兜底：永不静默通过危险操作
    return Promise.resolve(false);
  }
  return new Promise<boolean>((resolve) => listener!(options, resolve));
}
```

- [ ] **Step 2: 写 ConfirmHost 失败测试**

```tsx
// src/components/composite/ConfirmHost.test.tsx
import { describe, it, expect, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { ConfirmHost } from './ConfirmHost';
import { confirm } from '@/lib/confirm';

describe('ConfirmHost', () => {
  beforeEach(() => render(<ConfirmHost />));

  it('resolves true when confirm button clicked', async () => {
    const p = confirm({ title: '禁用令牌', message: '确定？', confirmText: '禁用' });
    await screen.findByText('禁用令牌');
    fireEvent.click(screen.getByRole('button', { name: '禁用' }));
    await expect(p).resolves.toBe(true);
  });

  it('resolves false when cancel clicked', async () => {
    const p = confirm({ title: 'T', message: 'M' });
    await screen.findByText('T');
    fireEvent.click(screen.getByRole('button', { name: '取消' }));
    await expect(p).resolves.toBe(false);
  });

  it('applies danger variant class on confirm button', async () => {
    confirm({ title: 'T', message: 'M', confirmText: 'Del', variant: 'danger' });
    const btn = await screen.findByRole('button', { name: 'Del' });
    expect(btn.className).toContain('bg-red');
  });
});
```

- [ ] **Step 3: 运行确认失败**

Run: `bun run test -- src/components/composite/ConfirmHost.test.tsx`
Expected: FAIL — 模块不存在。

- [ ] **Step 4: 实现 ConfirmHost**

```tsx
// src/components/composite/ConfirmHost.tsx
import { useEffect, useState } from 'react';
import { registerConfirmListener, type ConfirmOptions } from '@/lib/confirm';
import { cn } from '@/lib/utils';

interface Pending {
  options: ConfirmOptions;
  resolve: (ok: boolean) => void;
}

export function ConfirmHost() {
  const [pending, setPending] = useState<Pending | null>(null);

  useEffect(() => {
    registerConfirmListener((options, resolve) => setPending({ options, resolve }));
    return () => registerConfirmListener(null);
  }, []);

  if (!pending) return null;
  const { options, resolve } = pending;
  const danger = options.variant === 'danger';

  const close = (ok: boolean) => {
    resolve(ok);
    setPending(null);
  };

  return (
    <div
      className="fixed inset-0 z-[1000] flex items-center justify-center bg-black/45"
      onClick={() => close(false)}
    >
      <div
        className="w-[360px] rounded-xl bg-white p-7 shadow-2xl"
        onClick={(e) => e.stopPropagation()}
      >
        <h3 className="mb-2 text-center text-base font-semibold text-slate-900">{options.title}</h3>
        <p className="mb-6 text-center text-sm leading-relaxed text-slate-600">{options.message}</p>
        <div className="flex justify-center gap-2.5">
          <button
            onClick={() => close(false)}
            className="rounded-md border border-slate-200 bg-white px-6 py-2 text-sm font-medium text-slate-600 hover:bg-slate-50"
          >
            {options.cancelText ?? '取消'}
          </button>
          <button
            onClick={() => close(true)}
            className={cn(
              'rounded-md px-6 py-2 text-sm font-medium text-white',
              danger ? 'bg-red-500 hover:bg-red-600' : 'bg-blue-600 hover:bg-blue-700',
            )}
          >
            {options.confirmText ?? '确定'}
          </button>
        </div>
      </div>
    </div>
  );
}
```

- [ ] **Step 5: 运行确认通过**

Run: `bun run test -- src/components/composite/ConfirmHost.test.tsx`
Expected: PASS（3 个用例）。

- [ ] **Step 6: 校验现有 token 测试不回归**

Run: `bun run test -- src/features/token`
Expected: PASS（现有 `confirm` 被 mock，签名未变，不受影响）。

- [ ] **Step 7: 提交**

```bash
git add ops-site/web/src/lib/confirm.ts ops-site/web/src/components/composite/ConfirmHost.tsx ops-site/web/src/components/composite/ConfirmHost.test.tsx
git commit -m "feat(ops-site): confirm() 真模态实现，清除 window.confirm（铁律 8）"
```

## Task 5: EmptyState

**Files:**
- Create: `ops-site/web/src/components/composite/EmptyState.tsx`
- Create: `ops-site/web/src/components/composite/EmptyState.test.tsx`

- [ ] **Step 1: 写失败测试**

```tsx
// src/components/composite/EmptyState.test.tsx
import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { EmptyState } from './EmptyState';

describe('EmptyState', () => {
  it('renders empty variant message', () => {
    render(<EmptyState variant="empty" message="暂无数据" />);
    expect(screen.getByText('暂无数据')).toBeInTheDocument();
  });
  it('renders error variant with retry button', () => {
    const onRetry = vi.fn();
    render(<EmptyState variant="error" message="加载失败" onRetry={onRetry} />);
    fireEvent.click(screen.getByRole('button', { name: '重试' }));
    expect(onRetry).toHaveBeenCalledOnce();
  });
});
```

- [ ] **Step 2: 运行确认失败**

Run: `bun run test -- src/components/composite/EmptyState.test.tsx`
Expected: FAIL — 模块不存在。

- [ ] **Step 3: 实现 EmptyState**

```tsx
// src/components/composite/EmptyState.tsx
import { Inbox, AlertTriangle } from 'lucide-react';

interface EmptyStateProps {
  variant?: 'empty' | 'error';
  message: string;
  onRetry?: () => void;
}

export function EmptyState({ variant = 'empty', message, onRetry }: EmptyStateProps) {
  const Icon = variant === 'error' ? AlertTriangle : Inbox;
  return (
    <div className="flex flex-col items-center justify-center gap-3 py-16 text-slate-400">
      <Icon className="h-10 w-10" />
      <p className="text-sm">{message}</p>
      {onRetry && (
        <button
          onClick={onRetry}
          className="rounded-md border border-slate-200 px-3 py-1.5 text-sm text-blue-600 hover:bg-slate-50"
        >
          重试
        </button>
      )}
    </div>
  );
}
```

- [ ] **Step 4: 运行确认通过**

Run: `bun run test -- src/components/composite/EmptyState.test.tsx`
Expected: PASS（2 个用例）。

- [ ] **Step 5: 提交**

```bash
git add ops-site/web/src/components/composite/EmptyState.tsx ops-site/web/src/components/composite/EmptyState.test.tsx
git commit -m "feat(ops-site): EmptyState 空态/错误态组件"
```

## Task 6: DataTable（前端排序 + 加载/空态）

**Files:**
- Create: `ops-site/web/src/components/composite/DataTable.tsx`
- Create: `ops-site/web/src/components/composite/DataTable.test.tsx`

依赖：`@tanstack/react-table`（已装）、`EmptyState`（Task 5）、`ui/skeleton`（Task 2）。

- [ ] **Step 1: 写失败测试**

```tsx
// src/components/composite/DataTable.test.tsx
import { describe, it, expect } from 'vitest';
import { render, screen, fireEvent, within } from '@testing-library/react';
import { useState } from 'react';
import type { ColumnDef, SortingState } from '@tanstack/react-table';
import { DataTable } from './DataTable';

interface Row { id: number; name: string; latency: number; }
const columns: ColumnDef<Row>[] = [
  { accessorKey: 'name', header: '名称' },
  { accessorKey: 'latency', header: '响应', enableSorting: true },
];
const data: Row[] = [
  { id: 1, name: 'A', latency: 300 },
  { id: 2, name: 'B', latency: 100 },
];

function Harness() {
  const [sorting, setSorting] = useState<SortingState>([]);
  return <DataTable columns={columns} data={data} rowKey={(r) => r.id} sorting={sorting} onSortingChange={setSorting} />;
}

describe('DataTable', () => {
  it('renders rows', () => {
    render(<DataTable columns={columns} data={data} rowKey={(r) => r.id} />);
    expect(screen.getByText('A')).toBeInTheDocument();
    expect(screen.getByText('B')).toBeInTheDocument();
  });

  it('sorts ascending when sortable header clicked', () => {
    render(<Harness />);
    fireEvent.click(screen.getByText('响应'));
    const rows = screen.getAllByRole('row').slice(1); // skip header
    expect(within(rows[0]).getByText('100')).toBeInTheDocument();
  });

  it('shows skeleton when loading', () => {
    render(<DataTable columns={columns} data={[]} rowKey={(r) => r.id} loading />);
    expect(screen.getByTestId('datatable-skeleton')).toBeInTheDocument();
  });

  it('shows empty state when no data', () => {
    render(<DataTable columns={columns} data={[]} rowKey={(r) => r.id} emptyMessage="无渠道" />);
    expect(screen.getByText('无渠道')).toBeInTheDocument();
  });
});
```

- [ ] **Step 2: 运行确认失败**

Run: `bun run test -- src/components/composite/DataTable.test.tsx`
Expected: FAIL — 模块不存在。

- [ ] **Step 3: 实现 DataTable**

```tsx
// src/components/composite/DataTable.tsx
import {
  flexRender, getCoreRowModel, getSortedRowModel,
  useReactTable, type ColumnDef, type SortingState,
} from '@tanstack/react-table';
import { ArrowUpDown, ArrowUp, ArrowDown } from 'lucide-react';
import { Skeleton } from '@/components/ui/skeleton';
import { EmptyState } from './EmptyState';

interface DataTableProps<T> {
  columns: ColumnDef<T>[];
  data: T[];
  rowKey: (row: T) => string | number;
  sorting?: SortingState;
  onSortingChange?: (s: SortingState) => void;
  loading?: boolean;
  emptyMessage?: string;
  onRetry?: () => void;
  error?: boolean;
}

export function DataTable<T>({
  columns, data, rowKey, sorting, onSortingChange,
  loading, emptyMessage = '暂无数据', onRetry, error,
}: DataTableProps<T>) {
  const table = useReactTable({
    data,
    columns,
    state: sorting ? { sorting } : undefined,
    onSortingChange: onSortingChange
      ? (updater) => {
          const next = typeof updater === 'function' ? updater(sorting ?? []) : updater;
          onSortingChange(next);
        }
      : undefined,
    getCoreRowModel: getCoreRowModel(),
    getSortedRowModel: getSortedRowModel(),
  });

  if (loading) {
    return (
      <div data-testid="datatable-skeleton" className="space-y-2 p-4">
        {Array.from({ length: 6 }).map((_, i) => <Skeleton key={i} className="h-10 w-full" />)}
      </div>
    );
  }
  if (error) return <EmptyState variant="error" message={emptyMessage} onRetry={onRetry} />;
  if (data.length === 0) return <EmptyState variant="empty" message={emptyMessage} />;

  return (
    <table className="w-full border-collapse">
      <thead>
        {table.getHeaderGroups().map((hg) => (
          <tr key={hg.id}>
            {hg.headers.map((h) => {
              const sortable = h.column.getCanSort();
              const dir = h.column.getIsSorted();
              return (
                <th
                  key={h.id}
                  onClick={sortable ? h.column.getToggleSortingHandler() : undefined}
                  className={`border-b border-slate-200 bg-slate-50 px-4 py-[11px] text-left text-xs font-medium text-slate-600 ${sortable ? 'cursor-pointer select-none' : ''}`}
                >
                  <span className="inline-flex items-center gap-1">
                    {flexRender(h.column.columnDef.header, h.getContext())}
                    {sortable && (dir === 'asc' ? <ArrowUp className="h-3 w-3" /> : dir === 'desc' ? <ArrowDown className="h-3 w-3" /> : <ArrowUpDown className="h-3 w-3 text-slate-400" />)}
                  </span>
                </th>
              );
            })}
          </tr>
        ))}
      </thead>
      <tbody>
        {table.getRowModel().rows.map((row) => (
          <tr key={rowKey(row.original)} className="hover:bg-slate-50">
            {row.getVisibleCells().map((cell) => (
              <td key={cell.id} className="border-b border-slate-100 px-4 py-3 text-sm text-slate-900">
                {flexRender(cell.column.columnDef.cell, cell.getContext())}
              </td>
            ))}
          </tr>
        ))}
      </tbody>
    </table>
  );
}
```

- [ ] **Step 4: 运行确认通过**

Run: `bun run test -- src/components/composite/DataTable.test.tsx`
Expected: PASS（4 个用例）。

- [ ] **Step 5: 提交**

```bash
git add ops-site/web/src/components/composite/DataTable.tsx ops-site/web/src/components/composite/DataTable.test.tsx
git commit -m "feat(ops-site): DataTable 前端排序+加载/空/错误态"
```

## Task 7: FilterBar（搜索 + Tab + 下拉容器）

**Files:**
- Create: `ops-site/web/src/components/composite/FilterBar.tsx`
- Create: `ops-site/web/src/components/composite/FilterBar.test.tsx`

- [ ] **Step 1: 写失败测试**

```tsx
// src/components/composite/FilterBar.test.tsx
import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { FilterBar } from './FilterBar';

describe('FilterBar', () => {
  it('fires search onChange on input', () => {
    const onChange = vi.fn();
    render(<FilterBar search={{ value: '', onChange, placeholder: '搜索渠道' }} />);
    fireEvent.change(screen.getByPlaceholderText('搜索渠道'), { target: { value: 'x' } });
    expect(onChange).toHaveBeenCalledWith('x');
  });

  it('fires tab onChange and marks active', () => {
    const onChange = vi.fn();
    render(<FilterBar tabs={[{ value: 'all', options: [
      { label: '全部', value: 'all' }, { label: '启用', value: 'enabled' },
    ], onChange }]} />);
    fireEvent.click(screen.getByRole('button', { name: '启用' }));
    expect(onChange).toHaveBeenCalledWith('enabled');
  });

  it('renders children slot', () => {
    render(<FilterBar><span>自定义</span></FilterBar>);
    expect(screen.getByText('自定义')).toBeInTheDocument();
  });
});
```

- [ ] **Step 2: 运行确认失败**

Run: `bun run test -- src/components/composite/FilterBar.test.tsx`
Expected: FAIL — 模块不存在。

- [ ] **Step 3: 实现 FilterBar**

```tsx
// src/components/composite/FilterBar.tsx
import type { ReactNode } from 'react';
import { cn } from '@/lib/utils';

interface Opt { label: string; value: string; }
interface TabGroup { options: Opt[]; value: string; onChange: (v: string) => void; }
interface SelectGroup { options: Opt[]; value: string; onChange: (v: string) => void; placeholder?: string; }

interface FilterBarProps {
  search?: { value: string; onChange: (v: string) => void; placeholder?: string };
  tabs?: TabGroup[];
  selects?: SelectGroup[];
  children?: ReactNode;
}

export function FilterBar({ search, tabs, selects, children }: FilterBarProps) {
  return (
    <div className="flex flex-wrap items-center gap-3 rounded-xl border border-slate-200 bg-white px-5 py-3.5">
      {search && (
        <input
          value={search.value}
          onChange={(e) => search.onChange(e.target.value)}
          placeholder={search.placeholder}
          className="w-[220px] rounded-lg border border-slate-200 bg-slate-50 px-3 py-1.5 text-sm outline-none focus:border-blue-500"
        />
      )}
      {tabs?.map((g, gi) => (
        <div key={gi} className="flex gap-1">
          {g.options.map((o) => (
            <button
              key={o.value}
              onClick={() => g.onChange(o.value)}
              className={cn(
                'rounded-md border px-3 py-1 text-sm transition-colors',
                g.value === o.value
                  ? 'border-blue-600 bg-blue-600 text-white'
                  : 'border-slate-200 text-slate-600 hover:border-blue-500 hover:text-slate-900',
              )}
            >
              {o.label}
            </button>
          ))}
        </div>
      ))}
      {selects?.map((s, si) => (
        <select
          key={si}
          value={s.value}
          onChange={(e) => s.onChange(e.target.value)}
          className="rounded-lg border border-slate-200 bg-white px-3 py-1.5 text-sm text-slate-700 outline-none"
        >
          {s.placeholder && <option value="">{s.placeholder}</option>}
          {s.options.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
        </select>
      ))}
      {children}
    </div>
  );
}
```

- [ ] **Step 4: 运行确认通过**

Run: `bun run test -- src/components/composite/FilterBar.test.tsx`
Expected: PASS（3 个用例）。

- [ ] **Step 5: 提交**

```bash
git add ops-site/web/src/components/composite/FilterBar.tsx ops-site/web/src/components/composite/FilterBar.test.tsx
git commit -m "feat(ops-site): FilterBar 搜索/Tab/下拉容器组件"
```

## Task 8: Pagination（通用分页，替代 token 专属版）

**Files:**
- Create: `ops-site/web/src/components/composite/Pagination.tsx`
- Create: `ops-site/web/src/components/composite/Pagination.test.tsx`

接口与现有 `features/token/components/Pagination.tsx` 兼容（`page/pageSize/total/onChange`），但 UI 改为原型风格（信息条 + 页码按钮）。

- [ ] **Step 1: 写失败测试**

```tsx
// src/components/composite/Pagination.test.tsx
import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { Pagination } from './Pagination';

describe('Pagination', () => {
  it('renders range info', () => {
    render(<Pagination page={1} pageSize={50} total={128} onChange={() => {}} />);
    expect(screen.getByText('显示 1-50 / 128')).toBeInTheDocument();
  });
  it('disables prev on first page', () => {
    render(<Pagination page={1} pageSize={50} total={128} onChange={() => {}} />);
    expect(screen.getByRole('button', { name: '上一页' })).toBeDisabled();
  });
  it('disables next on last page', () => {
    render(<Pagination page={3} pageSize={50} total={128} onChange={() => {}} />);
    expect(screen.getByRole('button', { name: '下一页' })).toBeDisabled();
  });
  it('fires onChange with target page', () => {
    const onChange = vi.fn();
    render(<Pagination page={1} pageSize={50} total={128} onChange={onChange} />);
    fireEvent.click(screen.getByRole('button', { name: '下一页' }));
    expect(onChange).toHaveBeenCalledWith(2);
  });
});
```

- [ ] **Step 2: 运行确认失败**

Run: `bun run test -- src/components/composite/Pagination.test.tsx`
Expected: FAIL — 模块不存在。

- [ ] **Step 3: 实现 Pagination**

```tsx
// src/components/composite/Pagination.tsx
import { cn } from '@/lib/utils';

interface PaginationProps {
  page: number;
  pageSize: number;
  total: number;
  onChange: (page: number) => void;
}

export function Pagination({ page, pageSize, total, onChange }: PaginationProps) {
  const lastPage = Math.max(1, Math.ceil(total / pageSize));
  const start = total === 0 ? 0 : (page - 1) * pageSize + 1;
  const end = Math.min(page * pageSize, total);

  return (
    <div className="flex items-center justify-between px-4 py-2.5">
      <span className="text-xs text-slate-600">显示 {start}-{end} / {total}</span>
      <div className="flex items-center gap-1">
        <button
          onClick={() => onChange(page - 1)}
          disabled={page <= 1}
          className="rounded-md border border-slate-200 px-2.5 py-1 text-xs text-slate-600 disabled:opacity-40 hover:enabled:border-blue-500"
        >
          上一页
        </button>
        <span className="px-2 text-xs text-slate-600">第 {page} / {lastPage} 页</span>
        <button
          onClick={() => onChange(page + 1)}
          disabled={page >= lastPage}
          className={cn(
            'rounded-md border border-slate-200 px-2.5 py-1 text-xs text-slate-600',
            'disabled:opacity-40 hover:enabled:border-blue-500',
          )}
        >
          下一页
        </button>
      </div>
    </div>
  );
}
```

- [ ] **Step 4: 运行确认通过**

Run: `bun run test -- src/components/composite/Pagination.test.tsx`
Expected: PASS（4 个用例）。

- [ ] **Step 5: 提交**

```bash
git add ops-site/web/src/components/composite/Pagination.tsx ops-site/web/src/components/composite/Pagination.test.tsx
git commit -m "feat(ops-site): 通用 Pagination 组件"
```

## Task 9: Drawer（右侧详情抽屉）

**Files:**
- Create: `ops-site/web/src/components/composite/Drawer.tsx`
- Create: `ops-site/web/src/components/composite/Drawer.test.tsx`

- [ ] **Step 1: 写失败测试**

```tsx
// src/components/composite/Drawer.test.tsx
import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { Drawer } from './Drawer';

describe('Drawer', () => {
  it('renders title and children when open', () => {
    render(<Drawer open title="渠道详情" onClose={() => {}}>内容</Drawer>);
    expect(screen.getByText('渠道详情')).toBeInTheDocument();
    expect(screen.getByText('内容')).toBeInTheDocument();
  });
  it('calls onClose when close button clicked', () => {
    const onClose = vi.fn();
    render(<Drawer open title="T" onClose={onClose}>x</Drawer>);
    fireEvent.click(screen.getByRole('button', { name: '关闭' }));
    expect(onClose).toHaveBeenCalledOnce();
  });
  it('renders nothing when closed', () => {
    render(<Drawer open={false} title="T" onClose={() => {}}>x</Drawer>);
    expect(screen.queryByText('T')).not.toBeInTheDocument();
  });
});
```

- [ ] **Step 2: 运行确认失败**

Run: `bun run test -- src/components/composite/Drawer.test.tsx`
Expected: FAIL — 模块不存在。

- [ ] **Step 3: 实现 Drawer**

```tsx
// src/components/composite/Drawer.tsx
import type { ReactNode } from 'react';
import { X } from 'lucide-react';

interface DrawerProps {
  open: boolean;
  title: string;
  onClose: () => void;
  children: ReactNode;
  width?: number;
}

export function Drawer({ open, title, onClose, children, width = 460 }: DrawerProps) {
  if (!open) return null;
  return (
    <>
      <div className="fixed inset-0 z-[1000] bg-black/30" onClick={onClose} />
      <div
        className="fixed right-0 top-0 z-[1001] flex h-screen flex-col bg-white shadow-2xl transition-transform"
        style={{ width }}
      >
        <div className="flex items-center justify-between border-b border-slate-200 px-6 py-5">
          <h2 className="text-base font-semibold text-slate-900">{title}</h2>
          <button onClick={onClose} aria-label="关闭" className="text-slate-400 hover:text-slate-600">
            <X className="h-5 w-5" />
          </button>
        </div>
        <div className="flex-1 overflow-auto p-6">{children}</div>
      </div>
    </>
  );
}
```

- [ ] **Step 4: 运行确认通过**

Run: `bun run test -- src/components/composite/Drawer.test.tsx`
Expected: PASS（3 个用例）。

- [ ] **Step 5: 提交**

```bash
git add ops-site/web/src/components/composite/Drawer.tsx ops-site/web/src/components/composite/Drawer.test.tsx
git commit -m "feat(ops-site): Drawer 详情抽屉组件"
```

## Task 10: layout 布局壳 + 接入 __root

**Files:**
- Create: `ops-site/web/src/components/layout/{Sidebar,Topbar,AppShell}.tsx`
- Modify: `ops-site/web/src/routes/__root.tsx`

把现有 `__root.tsx` 内联布局抽成组件，导航数据（`businessNavItems`/`opsNavItems`）从 `__root.tsx` 迁入 `Sidebar.tsx`。AppShell 内挂 `ConfirmHost`。

- [ ] **Step 1: 实现 Sidebar**

```tsx
// src/components/layout/Sidebar.tsx
import { Link } from '@tanstack/react-router';
import {
  LayoutDashboard, Radio, LineChart, Wallet, Key, FlaskConical,
  ScrollText, Activity, Link2,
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
] as const;

const navCls =
  'flex items-center gap-3 rounded-lg px-3 py-2 text-sm font-medium text-slate-600 transition-colors hover:bg-blue-50 hover:text-slate-900 [&.active]:bg-blue-50 [&.active]:text-blue-600 [&.active]:border-l-2 [&.active]:border-blue-600';

export function Sidebar() {
  return (
    <aside className="flex w-60 flex-col border-r border-slate-200 bg-white">
      <div className="flex items-center gap-3 border-b border-slate-200 p-5">
        <div className="h-9 w-9 rounded-lg bg-gradient-to-br from-blue-600 to-blue-700" />
        <div>
          <div className="text-sm font-semibold text-slate-900">运管平台</div>
          <div className="text-[11px] text-slate-500">Operations Center</div>
        </div>
      </div>
      <nav className="flex-1 space-y-6 p-4">
        <div className="space-y-1">
          {businessNavItems.map(({ to, label, icon: Icon }) => (
            <Link key={to} to={to} className={navCls}><Icon className="h-5 w-5" /><span>{label}</span></Link>
          ))}
        </div>
        <div className="space-y-1">
          <div className="px-3 py-1 text-xs font-semibold uppercase tracking-wider text-slate-500">运维</div>
          {opsNavItems.map(({ to, label, icon: Icon }) => (
            <Link key={to} to={to} className={navCls}><Icon className="h-5 w-5" /><span>{label}</span></Link>
          ))}
        </div>
      </nav>
    </aside>
  );
}
```

- [ ] **Step 2: 实现 Topbar**

```tsx
// src/components/layout/Topbar.tsx
import { LogOut } from 'lucide-react';

interface TopbarProps { onLogout: () => void; }

export function Topbar({ onLogout }: TopbarProps) {
  return (
    <header className="flex h-14 items-center justify-between border-b border-slate-200 bg-white px-6">
      <span className="text-sm text-slate-600">ops-site V1 开发环境</span>
      <button
        type="button"
        onClick={onLogout}
        className="flex items-center gap-1.5 text-sm text-slate-500 transition-colors hover:text-red-600"
      >
        <LogOut className="h-4 w-4" /><span>退出</span>
      </button>
    </header>
  );
}
```

- [ ] **Step 3: 实现 AppShell（挂 ConfirmHost）**

```tsx
// src/components/layout/AppShell.tsx
import type { ReactNode } from 'react';
import { Sidebar } from './Sidebar';
import { Topbar } from './Topbar';
import { ConfirmHost } from '@/components/composite/ConfirmHost';
import { HealthBanner } from '@/features/admin/components/health-banner';

interface AppShellProps { onLogout: () => void; children: ReactNode; }

export function AppShell({ onLogout, children }: AppShellProps) {
  return (
    <div className="flex h-screen bg-slate-50">
      <Sidebar />
      <div className="flex flex-1 flex-col overflow-hidden">
        <HealthBanner />
        <Topbar onLogout={onLogout} />
        <main className="flex-1 overflow-auto p-6">{children}</main>
      </div>
      <ConfirmHost />
    </div>
  );
}
```

- [ ] **Step 4: 改写 __root.tsx 使用 AppShell**

```tsx
// src/routes/__root.tsx
import { createRootRoute, Outlet, useNavigate } from '@tanstack/react-router';
import { TanStackRouterDevtools } from '@tanstack/router-devtools';
import { clearCredentials } from '@/lib/auth';
import { AppShell } from '@/components/layout/AppShell';
import '../styles/global.css';

export const Route = createRootRoute({ component: RootLayout });

function RootLayout() {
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

- [ ] **Step 5: 校验类型 + 起 dev 自查**

Run: `bun run typecheck`
Expected: PASS。

Run: `bun run dev`，浏览器打开后确认侧边栏/顶栏渲染正常、导航可点、登录页除外页面进入 AppShell。确认后停掉 dev。

- [ ] **Step 6: 提交**

```bash
git add ops-site/web/src/components/layout ops-site/web/src/routes/__root.tsx
git commit -m "feat(ops-site): 抽出 AppShell/Sidebar/Topbar 布局壳并挂 ConfirmHost"
```

## Task 11: 阶段 1 收尾 gate

- [ ] **Step 1: 全量 typecheck**

Run: `bun run typecheck`
Expected: PASS。

- [ ] **Step 2: 全量 lint**

Run: `bun run lint`
Expected: PASS（如有 import 顺序/未用变量告警，就地修）。

- [ ] **Step 3: 全量测试**

Run: `bun run test`
Expected: PASS（新组件单测 + 现有回归全绿）。

- [ ] **Step 4: 扫铁律 8 残留**

Run: `grep -rnE "window\.(confirm|alert|prompt)" ops-site/web/src` 应无业务代码命中；
Run: `grep -rn "from 'sonner'" ops-site/web/src/features ops-site/web/src/routes` 应无命中（仅 `lib/notify.ts` + `main.tsx` 允许）。
Expected: 两条命令均无违规命中。

- [ ] **Step 5: 提交（若有修复）**

```bash
git add -A ops-site/web
git commit -m "chore(ops-site): 阶段 1 组件库地基收尾 gate"
```

---

# 阶段 2 — 样板页打通（渠道 + 令牌）

## Task 12: 渠道管理页改用新组件

**Files:**
- Modify: `ops-site/web/src/features/channel/components/ChannelListTable.tsx`
- Test: `ops-site/web/src/features/channel/components/ChannelListTable.test.tsx`（新建）

**现状:** `ChannelListTable` 用 `useChannelList()` 一次拉全量，本地 `useState` 做 keyword/status/type/group 筛选，手写 `<table>`，行操作探活/恢复用 `notify`。改造目标：StatCardGroup（按状态筛选）+ FilterBar + DataTable（前端排序）+ 通用 Pagination（前端切页），保留探活/恢复逻辑与 `useManualProbe`/`useRestoreChannel`/`useBatchProbe`。

`ChannelListItem` 字段：`id, name, type, type_raw, status, status_raw, group?, last_probe_status?, last_probe_ts?, last_probe_http_status?`。

- [ ] **Step 1: 写列定义 + 渲染测试（失败）**

```tsx
// src/features/channel/components/ChannelListTable.test.tsx
import { describe, it, expect, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { ChannelListTable } from './ChannelListTable';
import * as api from '@/api/channel';

vi.mock('@/api/channel', async (orig) => ({
  ...(await orig<typeof api>()),
  useChannelList: vi.fn(),
  useManualProbe: vi.fn(() => ({ mutate: vi.fn(), isPending: false })),
  useRestoreChannel: vi.fn(() => ({ mutate: vi.fn(), isPending: false })),
  useBatchProbe: vi.fn(() => ({ mutate: vi.fn(), isPending: false })),
}));

function wrap(ui: React.ReactNode) {
  const qc = new QueryClient();
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>);
}

it('renders channel rows from list', () => {
  (api.useChannelList as unknown as vi.Mock).mockReturnValue({
    data: [
      { id: 1, name: 'OpenAI-主', type: 'OpenAI', type_raw: 1, status: '启用', status_raw: 1 },
      { id: 2, name: 'Azure-东亚', type: 'Azure', type_raw: 3, status: '禁用', status_raw: 2 },
    ],
    isLoading: false, error: null,
  });
  wrap(<ChannelListTable />);
  expect(screen.getByText('OpenAI-主')).toBeInTheDocument();
  expect(screen.getByText('Azure-东亚')).toBeInTheDocument();
});

it('shows loading skeleton', () => {
  (api.useChannelList as unknown as vi.Mock).mockReturnValue({ data: undefined, isLoading: true, error: null });
  wrap(<ChannelListTable />);
  expect(screen.getByTestId('datatable-skeleton')).toBeInTheDocument();
});
```

- [ ] **Step 2: 运行确认失败**

Run: `bun run test -- src/features/channel/components/ChannelListTable.test.tsx`
Expected: FAIL（现有组件结构不匹配新断言，如无 skeleton testid）。

- [ ] **Step 3: 重写 ChannelListTable 装配**

用 `StatCardGroup`（全部/启用/禁用/异常，点击设 statusFilter）+ `FilterBar`（搜索 keyword + 类型/分组下拉）+ `DataTable`（columns 含 name/type/status/响应/操作，`enableSorting` 给响应与状态）+ `Pagination`（前端按 50/页切片）。保留 `handleProbe`/`handleRestore`/批量探活逻辑与 `notify` 调用。筛选/排序/分页态用组件本地 `useState`（渠道页无 URL search route，沿用现状本地态即可）。

**列定义骨架：**
```tsx
const columns: ColumnDef<ChannelListItem>[] = [
  { accessorKey: 'name', header: '名称',
    cell: ({ row }) => <span className="font-semibold text-slate-800">{row.original.name}</span> },
  { accessorKey: 'type', header: '类型',
    cell: ({ row }) => <span className="rounded-md bg-slate-100 px-2 py-0.5 text-xs">{row.original.type}</span> },
  { accessorKey: 'status_raw', header: '状态', enableSorting: true,
    cell: ({ row }) => <ProbeStatusBadge ... /> },
  { id: 'actions', header: '操作', enableSorting: false,
    cell: ({ row }) => <行操作按钮 探活/恢复 /> },
];
```

- [ ] **Step 4: 运行确认通过**

Run: `bun run test -- src/features/channel/components/ChannelListTable.test.tsx`
Expected: PASS（2 个用例）。

- [ ] **Step 5: dev 自查对照原型**

Run: `bun run dev`，打开渠道管理页，对照 `prototypes/html/渠道管理.html`：StatCard 点击筛选、搜索、表头排序、分页、行操作探活后 Toast、详情。确认后停 dev。

- [ ] **Step 6: 提交**

```bash
git add ops-site/web/src/features/channel
git commit -m "feat(ops-site): 渠道管理页改用统一组件（StatCard/FilterBar/DataTable/分页）"
```

## Task 13: 令牌管理页改用新组件

**Files:**
- Modify: `ops-site/web/src/features/token/components/TokenTable.tsx`
- Modify: `ops-site/web/src/features/token/components/TokenFilterBar.tsx`
- Modify: `ops-site/web/src/routes/token/index.tsx`
- Delete: `ops-site/web/src/features/token/components/Pagination.tsx`（被通用 Pagination 替代）

**现状:** 令牌页后端已分页（`page`/`page_size` 在 URL search），用虚拟 grid `TokenTable`、专属 `Pagination`、专属 `TokenFilterBar`。`TokenDrawer` 已存在保留。改造目标：FilterBar 统一化、TokenTable 换 DataTable（前端对当前页排序）、Pagination 换通用版、新增 StatCardGroup（按状态：全部/启用/禁用，点击设 `status` search 参数）。`confirm`/`notify` 调用与 `useDisableToken`/`useEnableToken` 保留。

**关键:** 令牌可能上万条，DataTable 在令牌页传当前页数据（≤page_size，默认 50），无需虚拟滚动；删除 `react-virtual` 用法。排序仅对当前页（设计已确认）。

- [ ] **Step 1: 改 TokenTable 为基于 DataTable 的列定义**

```tsx
// src/features/token/components/TokenTable.tsx
import type { ColumnDef, SortingState } from '@tanstack/react-table';
import { DataTable } from '@/components/composite/DataTable';
import { TokenStatus } from '../constants';
import type { TokenDTO } from '../types';

interface Props {
  rows: TokenDTO[];
  loading?: boolean;
  sorting: SortingState;
  onSortingChange: (s: SortingState) => void;
  onDisable: (t: TokenDTO) => void;
  onEnable: (t: TokenDTO) => void;
  onOpenDetail: (t: TokenDTO) => void;
}

export function TokenTable({ rows, loading, sorting, onSortingChange, onDisable, onEnable, onOpenDetail }: Props) {
  const columns: ColumnDef<TokenDTO>[] = [
    { accessorKey: 'key', header: 'Token', cell: ({ row }) => <span className="font-mono text-xs">{row.original.key}</span> },
    { accessorKey: 'username', header: '用户',
      cell: ({ row }) => <span>{row.original.username} <span className="text-slate-400">(#{row.original.user_id})</span></span> },
    { accessorKey: 'status', header: '状态', enableSorting: true,
      cell: ({ row }) => row.original.status === TokenStatus.Enabled
        ? <span className="rounded-full bg-green-100 px-2 py-0.5 text-xs text-green-700">启用</span>
        : <span className="rounded-full bg-slate-200 px-2 py-0.5 text-xs text-slate-600">禁用</span> },
    { accessorKey: 'quota', header: '额度', enableSorting: true,
      cell: ({ row }) => <span>{row.original.used_quota.toLocaleString()} / {row.original.quota.toLocaleString()}</span> },
    { accessorKey: 'created_time', header: '创建时间', enableSorting: true,
      cell: ({ row }) => <span className="text-slate-500">{new Date(row.original.created_time * 1000).toLocaleString('zh-CN')}</span> },
    { id: 'actions', header: '操作', enableSorting: false,
      cell: ({ row }) => (
        <div className="flex gap-1">
          {row.original.status === TokenStatus.Enabled
            ? <button className="rounded border px-2 py-0.5 text-xs text-red-600" onClick={() => onDisable(row.original)}>禁用</button>
            : <button className="rounded border px-2 py-0.5 text-xs text-green-700" onClick={() => onEnable(row.original)}>启用</button>}
          <button className="rounded border px-2 py-0.5 text-xs" onClick={() => onOpenDetail(row.original)}>详情</button>
        </div>
      ) },
  ];
  return (
    <DataTable
      columns={columns} data={rows} rowKey={(t) => t.id}
      sorting={sorting} onSortingChange={onSortingChange}
      loading={loading} emptyMessage="无令牌记录"
    />
  );
}
```

- [ ] **Step 2: 改 TokenFilterBar 用通用 FilterBar**

把现有 `TokenFilterBar` 内部布局替换为 `<FilterBar search={...} selects={...}>`，对外 `onSubmit` 接口保持不变（`token/index.tsx` 调用点不改）。状态下拉用 selects：全部/启用(1)/禁用(2)。

- [ ] **Step 3: 改 token/index.tsx 装配**

- 加 `const [sorting, setSorting] = useState<SortingState>([])` 传给 TokenTable
- `import { Pagination } from '@/components/composite/Pagination'`（替换原 token 专属版 import）
- 加 StatCardGroup：全部/启用/禁用，点击 `updateSearch({ status })`
- 删除 `data.total > 5000` 黄条改为 DataTable 上方提示条（保留阈值逻辑）

- [ ] **Step 4: 删除专属 Pagination 并改回归测试**

删除 `features/token/components/Pagination.tsx`。若有引用它的测试，改指向通用组件。

- [ ] **Step 5: 运行令牌相关测试**

Run: `bun run test -- src/features/token`
Expected: PASS（`TokenActionsForm.test` 等保持绿；如断言依赖旧 DOM 结构则同步更新）。

- [ ] **Step 6: dev 自查对照原型**

Run: `bun run dev`，打开令牌管理页对照 `prototypes/html/令牌管理.html`：StatCard、搜索、当前页排序、分页、禁用→真模态确认（非 window.confirm）→Toast、详情抽屉。确认后停 dev。

- [ ] **Step 7: 提交**

```bash
git add -A ops-site/web/src/features/token ops-site/web/src/routes/token
git commit -m "feat(ops-site): 令牌管理页改用统一组件 + 真模态确认"
```

## Task 14: 阶段 2 收尾 gate

- [ ] **Step 1: typecheck + lint + test 全量**

Run: `bun run typecheck && bun run lint && bun run test`
Expected: 全 PASS。

- [ ] **Step 2: dev 双页交叉核对**

Run: `bun run dev`，渠道页与令牌页并排对照原型，确认两页风格统一、五分区结构齐备、所有缺失功能（搜索/排序/分页/模态/抽屉/Toast）均工作。

- [ ] **Step 3: 提交（若有修复）**

```bash
git add -A ops-site/web && git commit -m "chore(ops-site): 阶段 2 样板页收尾 gate"
```

---

# 阶段 3 — 全站铺开

**统一改造配方（每页通用，下面各 Task 引用此配方）:**

1. 页头：标题 + 副标题 + 右上主操作（若有）。用 `<div>` + 既有 Tailwind，不新建组件。
2. 列表型页面：套 `StatCardGroup` + `FilterBar` + `DataTable` + `Pagination`；非列表型（仪表盘/向导）只统一卡片样式与配色，不强套表格。
3. 所有 `window.confirm`/`alert` → `confirm()`；所有直接 `import { toast } from 'sonner'` → `notify`。
4. 加载/失败/空 → `DataTable` 内建三态或 `EmptyState`。
5. 每页 dev 自查；列表页若有原型图则对照，运维页以"复用同套组件 + 基线结构"为口径。
6. 每页独立提交。

每个 Task 完成判据：`bun run typecheck` 通过 + 该页 dev 渲染正常 + 无铁律 8 残留。

## Task 15: 报错大屏页

**Files:** `ops-site/web/src/features/channel-errors/components/{ErrorPanel,ErrorListTable}.tsx`
原型：`prototypes/html/报错大屏.html`。`ErrorTrendChart` 走图表包装层（铁律 6），本任务不碰图表内部，仅统一其外层卡片样式。

- [ ] **Step 1:** 按配方 1-4 改造 ErrorPanel 布局 + ErrorListTable 换 DataTable（错误聚合列表，列：渠道/错误类型/次数/最近时间，次数可排序）。
- [ ] **Step 2:** `bun run typecheck`，期望 PASS。
- [ ] **Step 3:** `bun run dev` 对照报错大屏原型自查（StatCard 错误分级、趋势图卡片、错误列表）。
- [ ] **Step 4:** 提交 `git add -A ops-site/web/src/features/channel-errors && git commit -m "feat(ops-site): 报错大屏页统一改造"`

## Task 16: 渠道余额监控页

**Files:** `ops-site/web/src/features/balance/BalancePage.tsx`
原型：`prototypes/html/渠道余额监控.html`。

- [ ] **Step 1:** 按配方改造：StatCardGroup（余额阈值分级）+ FilterBar + DataTable（渠道/余额/阈值/状态，余额可排序）+ Pagination。
- [ ] **Step 2:** `bun run typecheck`，期望 PASS。
- [ ] **Step 3:** `bun run dev` 对照余额监控原型自查。
- [ ] **Step 4:** 提交 `git add -A ops-site/web/src/features/balance && git commit -m "feat(ops-site): 余额监控页统一改造"`

## Task 17: 号池入口页（管理门户 portal）

**Files:** `ops-site/web/src/features/portal/BrowsePage.tsx`
原型：`prototypes/html/号池入口.html`。此页偏入口卡片导航，按配方第 2 条"非列表型只统一卡片样式与配色"。

- [ ] **Step 1:** 统一页头 + 卡片网格用 `ui/card` + 原型配色；若有列表区则套 DataTable。
- [ ] **Step 2:** `bun run typecheck`，期望 PASS。
- [ ] **Step 3:** `bun run dev` 对照号池入口原型自查。
- [ ] **Step 4:** 提交 `git add -A ops-site/web/src/features/portal && git commit -m "feat(ops-site): 号池入口页统一改造"`

## Task 18: 模型测试页

**Files:** `ops-site/web/src/routes/modeltest/index.tsx` + `ops-site/web/src/features/modeltest/components/*`
原型：`prototypes/html/模型测试.html`。此页是三步向导（step1/2/3 + SimpleTabs），按配方第 2 条非列表型处理：统一页头、Tab 样式、表单卡片配色与按钮（用 `ui/button`），历史记录列表（`modeltest/history.tsx`）套 DataTable。

- [ ] **Step 1:** 统一向导页头 + SimpleTabs 改用原型 tab 样式；表单按钮换 `ui/button`；`history.tsx` 列表换 DataTable。
- [ ] **Step 2:** `bun run typecheck`，期望 PASS。
- [ ] **Step 3:** `bun run test -- src/routes/modeltest`，期望现有 `ModelTestPage.test`/`HistoryPage.test` PASS（如断言依赖旧 DOM 则同步更新）。
- [ ] **Step 4:** `bun run dev` 对照模型测试原型自查向导流程。
- [ ] **Step 5:** 提交 `git add -A ops-site/web/src/features/modeltest ops-site/web/src/routes/modeltest && git commit -m "feat(ops-site): 模型测试页统一改造"`

## Task 19: 数据看板页（dashboard）

**Files:** `ops-site/web/src/routes/dashboard/index.tsx`
无对应原型图（运维页口径）。当前页内有内联 `StatCard`/`CronCard` 等局部组件，改用统一 `StatCardGroup` + `ui/card`，删除页内重复的局部 StatCard 定义。

- [ ] **Step 1:** 删除 `dashboard/index.tsx` 内联 `StatCard`，改 import `@/components/composite/StatCard`；卡片统一 `ui/card`。
- [ ] **Step 2:** `bun run typecheck`，期望 PASS。
- [ ] **Step 3:** `bun run dev` 自查看板渲染、卡片配色对齐其他页。
- [ ] **Step 4:** 提交 `git add -A ops-site/web/src/routes/dashboard && git commit -m "feat(ops-site): 数据看板页统一组件"`

## Task 20: 运维页统一（Cron / 审计 / Portal 管理 / 告警配置 / SQL 模板）

**Files:**
- `ops-site/web/src/routes/_admin/{audit,cron-status,portal-links,sql-templates}.tsx`
- `ops-site/web/src/routes/_admin/alert-config/index.tsx`
- `ops-site/web/src/features/cron/components/{JobsTable,RunsRow}.tsx`
- `ops-site/web/src/routes/audit/index.tsx`

无对应原型图（运维页口径）。5 页均为列表/表格型，逐页套配方。每页独立小提交。

- [ ] **Step 1: Cron 状态** — `JobsTable` 换 DataTable（job/状态/最近运行/耗时，可排序）；`RunsRow` 行展开保留。typecheck → dev 自查 → 提交 `feat(ops-site): Cron 状态页统一改造`。
- [ ] **Step 2: 审计日志** — `audit/index.tsx` + `_admin/audit.tsx` 套 FilterBar（actor/动作/时间）+ DataTable + Pagination。typecheck → dev 自查 → 提交 `feat(ops-site): 审计日志页统一改造`。
- [ ] **Step 3: Portal 管理** — `_admin/portal-links.tsx` 套 DataTable（链接 CRUD，编辑/删除走 confirm 真模态）。typecheck → dev 自查 → 提交 `feat(ops-site): Portal 管理页统一改造`。
- [ ] **Step 4: 告警配置** — `_admin/alert-config/index.tsx` 统一表单卡片 + DataTable（规则列表）。typecheck → dev 自查 → 提交 `feat(ops-site): 告警配置页统一改造`。
- [ ] **Step 5: SQL 模板** — `_admin/sql-templates.tsx` 套 DataTable（模板列表）+ 执行操作 confirm 真模态。typecheck → dev 自查 → 提交 `feat(ops-site): SQL 模板页统一改造`。

## Task 21: 首页与登录页收口

**Files:** `ops-site/web/src/routes/index.tsx`、`ops-site/web/src/routes/auth/{login,forbidden}.tsx`

- [ ] **Step 1:** 首页 `index.tsx` 套统一页头样式（占位欢迎页，配色对齐）。登录/forbidden 页确认在 AppShell 下渲染合理（如不希望登录页带 sidebar，在此 Task 评估是否给 auth 路由单独布局——若现状可接受则不改，仅记录）。
- [ ] **Step 2:** `bun run typecheck`，期望 PASS。
- [ ] **Step 3:** 提交 `git add -A ops-site/web/src/routes/index.tsx ops-site/web/src/routes/auth && git commit -m "feat(ops-site): 首页/登录页收口"`

## Task 22: 全站终验 gate

- [ ] **Step 1: 全量质量门**

Run: `bun run typecheck && bun run lint && bun run test`
Expected: 全 PASS。

- [ ] **Step 2: 铁律 8 全站扫描**

Run: `grep -rnE "window\.(confirm|alert|prompt)" ops-site/web/src`（无业务命中）
Run: `grep -rn "from 'sonner'" ops-site/web/src/features ops-site/web/src/routes`（无命中，仅 lib/notify + main.tsx 允许）
Expected: 均无违规。

- [ ] **Step 3: 全站 dev 巡检**

Run: `bun run dev`，逐页点过 11 页，确认风格统一、五分区基线齐备、交互闭环。对照 6 张原型图核对业务页。

- [ ] **Step 4: 收尾提交**

```bash
git add -A ops-site/web && git commit -m "chore(ops-site): 全站 UI 统一改造终验"
```

---

## 完成判据汇总

- 全 11 页套用统一基线结构，业务 6 页配色/间距对齐原型
- 渠道页：搜索 + 前端排序 + 前端分页；令牌页：搜索 + 当前页排序 + 后端分页
- 全站无 `window.confirm`/`alert`/`prompt`；features/routes 无直接 import sonner
- 列表页加载/失败/空/结果过多四态统一
- 新增组件单测全绿 + 现有回归全绿
- `bun run typecheck` + `bun run lint` + `bun run test` 全 PASS
