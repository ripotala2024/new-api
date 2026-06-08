# ops-site 前端 UI 统一改造 — 设计文档

- 日期：2026-06-08
- 范围：`ops-site/web/`（纯前端，零后端改动）
- 状态：设计已逐节获 chb 确认，待写实施计划

## 1. 背景与问题

`ops-site/prototypes/html/` 下有 6 张原型页（报错大屏 / 余额监控 / 渠道管理 / 号池入口 / 模型测试 / 令牌管理），是 ops-site 视觉与交互的唯一真值（见 `ops-site/CLAUDE.md` 必读文档第 4 条）。当前前端实现与原型存在两类差距：

1. **风格漂移**：没有共享 UI 组件库（`src/` 下无 `ui/` 目录），每个 feature 各写各的表格、徽章、按钮，导致页面风格不统一，且与原型的浅色系（`#f0f4f8` 背景、`#2563eb` 主蓝、Noto Sans SC）虽配色 token 已对齐，但组件层各行其是。
2. **功能缺失**：
   - 渠道页 `useChannelList()` 一次拉全量、前端本地筛选，**无分页、无排序**。
   - 令牌页后端已分页（`page`/`page_size`），但**不支持排序**；表格用虚拟 grid 而非原型的标准表格。
   - `lib/confirm.ts` 仍是 `window.confirm` 占位（带 TODO），**直接违反 ops-site 铁律 8**（禁止 `window.confirm`/`alert`/`prompt`）。
   - 缺统一的 StatCard（点击即筛选）、FilterBar、详情抽屉、空态/加载态。

### 目标

把"每页各写各的"前端，改造成一套以 **shadcn 为底、原型配色为皮**的共享组件体系，全站 11 页（6 业务 + 5 运维）统一套用 **页头 → StatCard → FilterBar → 表格 → 分页** 的基线结构。

### 关键约束（已确认决策）

| 维度 | 决策 |
|---|---|
| 改造范围 | 全站统一（6 业务页 + 5 运维页 + 布局壳） |
| 组件库策略 | shadcn CLI 为底 + 主题对齐原型配色 |
| 共享组件 | 全量一次建齐 |
| 排序/分页 | **纯前端**实现，零后端改动 |
| 模态/确认 | Promise 式 `confirm()`，保留现有 API 签名，仅换实现 |
| 推进节奏 | 三阶段一次性规划进单一 spec/plan |

## 2. 全站基线页面结构

从 6 张原型提炼，全 11 页统一套用（已确认方案 A — 全套用）：

```
① 页头      标题 + 副标题 + 右上主操作按钮
② StatCard  统计卡片行，点击即筛选（蓝框 = 选中态）
③ FilterBar 搜索框 + Tab 切换 + 下拉筛选
④ 表格      表头可排序(↕) + 状态徽章 + 行内操作
⑤ 分页      信息 + 页码；行操作触发模态确认 / 详情抽屉
```

布局壳：左侧固定 240px sidebar（logo + 导航，active 态左侧 3px 蓝条）+ 顶部 60px topbar（标题 + 时间 + 头像）。

## 3. 架构与目录结构

### 新增目录（`ops-site/web/src/`）

```
components/
  ui/                    # shadcn 基础原子（CLI 生成 + 主题改造）
    button.tsx  badge.tsx  input.tsx  select.tsx
    card.tsx  dialog.tsx  table.tsx  skeleton.tsx
  composite/             # ops-site 业务复合组件（手写，组合 ui/ 原子）
    StatCard.tsx         # 点击即筛选的统计卡，含选中态
    StatCardGroup.tsx
    FilterBar.tsx        # 搜索框 + Tab + 下拉的容器
    DataTable.tsx        # 包 @tanstack/react-table，含前端排序
    Pagination.tsx       # 通用分页（替代 token 专属版）
    Drawer.tsx           # 右侧详情抽屉
    ConfirmHost.tsx      # 根挂载，承接 confirm() 的真模态
    EmptyState.tsx
  layout/
    AppShell.tsx         # sidebar + topbar 布局壳（从 __root.tsx 抽出）
    Sidebar.tsx  Topbar.tsx
```

### 改造现有

- `lib/confirm.ts` — 保留 `confirm(): Promise<boolean>` 签名，实现改为驱动 `ConfirmHost`
- `routes/__root.tsx` — 布局拆进 `layout/AppShell`
- `styles/tokens.css` — 已对齐，仅补 shadcn 需要的 CSS 变量（`--background`/`--foreground`/`--primary` 等映射到现有色值）
- 各 feature 的表格/抽屉/筛选 → 改用 `composite/` 组件

### 关键边界（守 ops-site 铁律）

- **铁律 6**：图表仍走 `features/<domain>/components/charts/` 包装，本次不碰
- **铁律 8**：`window.confirm`/`alert` 彻底消除；Toast 走现有 `lib/notify`、确认走 `lib/confirm`；`pages`/`features` 禁止直接 import sonner
- shadcn 组件归 `components/ui/`，不散落到 features

## 4. 核心组件契约与数据流

### DataTable（包 `@tanstack/react-table`）

```ts
interface DataTableProps<T> {
  columns: ColumnDef<T>[];      // 列定义，含 enableSorting
  data: T[];                    // 当前页/全量数据（前端排序）
  sorting?: SortingState;       // 受控排序态，存 URL search
  onSortingChange?: (s: SortingState) => void;
  loading?: boolean;            // 显示 Skeleton 行
  empty?: ReactNode;            // 空态，缺省 EmptyState
  rowKey: (row: T) => string | number;
  virtual?: boolean;            // 大列表开虚拟滚动（react-virtual）
}
```

- 排序纯前端：`getSortedRowModel`，表头点击切 asc/desc/none
- 渠道页传全量 `data`（量级百，够用）；令牌页传当前页 `data`（后端已分页），排序对当前页排
- 令牌页大列表保留 `@tanstack/react-virtual`，作为 DataTable 的可选 `virtual` 模式

### StatCard / StatCardGroup（点击即筛选）

```ts
interface StatCardProps {
  label: string; value: ReactNode; sub?: ReactNode;
  active?: boolean;             // 选中态（蓝框）
  onClick?: () => void;         // 点击 → 设置筛选条件
}
```

- 与 FilterBar 共享同一份"筛选态"，点卡片 = 设 status filter
- 筛选态统一存 URL search params（沿用 token 页 `validateSearch` 模式），刷新可还原

### FilterBar（容器，不写死字段）

```ts
interface FilterBarProps {
  search?: { value: string; onChange: (v: string) => void; placeholder?: string };
  tabs?: { options: {label: string; value: string}[]; value: string; onChange: (v: string) => void }[];
  selects?: { options: {label: string; value: string}[]; value: string; onChange: (v: string) => void; placeholder?: string }[];
  children?: ReactNode;         // 页面专属筛选器插槽
}
```

### confirm() 数据流（Promise 式，签名不变）

```
页面调 await confirm({title, message, variant})
  → confirm.ts 创建 Promise，把 options + resolve 推给 ConfirmHost（Context/事件）
  → ConfirmHost 渲染原型风格 Modal
  → 用户点确认/取消 → resolve(true/false) → Promise 兑现
```

- `ConfirmHost` 在 `AppShell` 根挂一次
- `variant: 'danger' | 'default'` 控制确认按钮配色（禁用 = 红、启用 = 绿，对齐原型）
- 现有 `await confirm({...})` 调用点代码零修改

### Drawer

受控 `open + onClose`，右滑入场（对齐原型 `cubic-bezier`），承接渠道/令牌详情。

### 状态单一来源

**筛选 / 排序 / 分页态统一进 URL search**，StatCard 和 FilterBar 共享同一份态。

## 5. 错误处理、状态反馈与测试

### 统一三态（每个列表页一致）

| 态 | 现状 | 改造后 |
|---|---|---|
| 加载中 | 纯文本"加载中..." | DataTable 内 `Skeleton` 骨架行 |
| 加载失败 | 各页自写红框 | 统一 `EmptyState variant="error"`，带 message + 重试按钮 |
| 空结果 | 大多没处理 | `EmptyState variant="empty"`，文案 + 可选操作 |
| 结果过多 | token 页有 5000 阈值黄条 | 保留，挪进 DataTable header 提示条 |

### 反馈机制（严守铁律 8）

- 成功/失败 Toast：统一走 `lib/notify`（已存在，配色对齐原型 badge 色）
- 危险操作确认：`lib/confirm`，`danger` variant 红色确认按钮
- 全局兜底：`__root.tsx` 已有 `HealthBanner`，保留
- mutation 错误：沿用现有 try/catch + `notify.error`；DataTable 行操作（探活/启禁用）失败时 Toast 提示，不阻塞表格

### 测试策略

组件单测（Vitest + Testing Library，项目已配）：

- `DataTable` — 排序点击切换 asc/desc/none、空态/加载态渲染
- `StatCard` — 点击触发 onClick、active 态样式
- `confirm/ConfirmHost` — Promise 兑现 true/false、danger variant
- `Pagination` — 页码计算、边界（首页/末页禁用）

回归：现有 `TokenActionsForm.test`、`ModelsDiff.test`、`HistoryPage.test` 等保持通过。

视觉验收：阶段 2 两页打通后，本地起 dev server 对照原型 6 张图逐页核对（不做像素级断言，人工核对配色/间距/交互）。运维页无对应原型图，以"复用同一套 composite 组件 + 基线结构"为验收口径。

### 不做（YAGNI）

- 不引入 Storybook（组件靠单测 + dev server 验收）
- 不做暗色主题（原型是浅色系）
- 不动后端、不碰图表包装层、不重构 i18n

## 6. 实施阶段划分（一次性规划，方案 A）

### 阶段 1 — 组件库地基（无可见变化）

- shadcn init + 主题 CSS 变量映射到现有 `tokens.css` 色值
- 生成 ui/ 原子：Button/Badge/Input/Select/Card/Dialog/Table/Skeleton
- 手写 composite/：StatCard(Group)/FilterBar/DataTable/Pagination/Drawer/ConfirmHost/EmptyState
- 抽 layout/：AppShell/Sidebar/Topbar
- `lib/confirm.ts` 换真模态实现
- 组件单测

### 阶段 2 — 样板页打通（2 页可见）

- 渠道管理 + 令牌管理两页改用新组件
- 验证组件齐套、交互闭环：搜索/排序/分页/模态/抽屉全跑通
- dev server 对照原型核对

### 阶段 3 — 全站铺开（全站一致）

- 业务页：报错大屏 / 余额监控 / 号池入口 / 模型测试
- 运维页：Cron 状态 / 审计 / Portal 管理 / 告警配置 / SQL 模板
- 布局壳统一收口

## 7. 验收标准

- 全 11 页套用统一基线结构，配色/间距对齐原型 6 张图
- 渠道页具备搜索 + 排序 + 分页；令牌页具备搜索 + 排序（前端）+ 分页
- 全站无 `window.confirm`/`alert`/`prompt`；`pages`/`features` 无直接 import sonner
- 列表页加载/失败/空/结果过多四态统一
- 新增组件单测通过，现有回归测试通过
- `bun run typecheck` + `bun run lint` 通过
