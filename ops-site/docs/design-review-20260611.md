# ops-site 设计复盘报告

> ⚠️ **历史快照（2026-06-11 评审当时状态）**：本报告评审的是当时的 React 前端（`web/src/`，已于 P4 删除）并对照旧原型 `prototypes/html/`（已于 P4 清理）。原型素材现迁移至 `docs/superpowers/specs/mockups/`（新架构视觉真值）。下文保留评审当时的路径与措辞作为存档，不代表当前代码结构。

> 日期：2026-06-11
> 范围：ops-site 前端全部页面（从登录页到每个子页面）
> 侧重：UI/UX 交互设计 + 前端代码设计（后端仅在直接影响体验处提及）
> 方法：逐路由阅读源码 + 对照 `prototypes/html/` 原型与 PRD 22 FR + 复核 `qa/baseline-20260606` 基线

---

## 0. 复盘范围与方法

本次复盘覆盖路由树中的全部 19 条路由（`web/src/routeTree.gen.ts`）：

| 分类 | 路由 |
|---|---|
| 认证 | `/auth/login`、`/auth/forbidden` |
| 业务六页 | `/portal`、`/channel`、`/channel/$id`、`/dashboard`、`/balance`、`/token`、`/modeltest`（含 history / questions / sessions/$id） |
| 运维页 | `/cron-status`、`/audit`、`/portal-links`、`/alert-config`、`/sql-templates` |
| 其他 | `/`（首页占位）、`/audit`（重复定义，见 §3.2） |

同时复盘了共享层：`components/layout/`（AppShell/Sidebar/Topbar）、`components/composite/`（DataTable/FilterBar/Pagination/Drawer/EmptyState/StatCard/ConfirmHost）、`lib/`（http/apiFetch/auth/notify/confirm/env）、`styles/tokens.css`。

**一个先行澄清**：`prototypes/html/gen1.py` 中的 CSS 是深色系（`#0f1729`），但六张终版原型 HTML 的 body 均为浅色（`#f0f4f8`，已逐一核实）。当前实现跟随的是浅色终版，**主题选择没有偏离原型真值**，本报告不建议做暗色模式。

---

## 1. 总体评价

**做得好的**（值得保持的设计资产）：

1. 数据请求主流采用 TanStack Query，缓存失效/轮询模式统一（channel、token、cron、balance、portal、audit、alert）。
2. 反馈链路守住了铁律 8：全站无 `window.alert/confirm`，统一走 `lib/confirm.ts` + `lib/notify.ts`。
3. Token 页是全站标杆：`validateSearch` URL 状态持久化 + `@tanstack/react-virtual` 虚拟滚动 + 乐观更新（`patchListCaches`），其余页面应向它看齐。
4. QA 基线（2026-06-06）修复后 12 条路由全绿、鉴权链路（`Authorization` + `New-Api-User` 双头）统一收口到 `lib/http.ts` / `lib/apiFetch.ts`。
5. composite 组件层有测试（DataTable/FilterBar/Pagination/Drawer/EmptyState/StatCard/ConfirmHost 均有 `.test.tsx`），ModelTest 是唯一有路由级测试的业务模块。

**核心问题**（按影响排序）：

1. **信息架构失序**：已实现的 `/alert-config` 页面没有任何导航入口；`/audit` 路由被定义两次；`_admin` 布局分组随意；`/` 首页是 dev 占位文案。
2. **意图偏差**：原型「报错大屏」（全局错误聚合页）未实现，`/dashboard` 被一个 ops-site 自检页占用，错误视图只剩渠道详情页内嵌的单渠道面板。
3. **共享组件体系空转**：composite 层造好的轮子（StatCard、Drawer、Pagination）在多个页面被重复手写绕开，出现「一个仓库四套 Modal、两套 Pagination、两套 StatCard」。
4. **一致性渐裂**：Balance 页整页脱离 Tailwind tokens 用独立 CSS；ErrorPanel 用手写 fetch + `bg-gray-*` 色板；加载/空态三种风格并存。
5. **鉴权体验粗糙**：未登录闪屏（无路由级守卫）、401 跳转用 `setTimeout` hack、Topbar 不显示当前操作者身份（对全程审计的平台是缺口）、生产环境会显示「V1 开发环境」字样。
6. **一个真 bug**：`dashboard/index.tsx:124` 的 `fetch('/health')` 绕过 `BASE_PATH='/ops'`，同域反代部署下会打到主站根路径。

---

## 2. 登录与鉴权体验

### 2.1 登录页 `/auth/login`（`routes/auth/login.tsx`）

**现状**：令牌粘贴（主表单：管理员令牌 + 用户 ID + 选填主站地址）+ 底部小字「我已登录主站，直接进入」（cookie 探活）。dev 模式由 `/dev/login-defaults` 预填。登录成功后以 `GET /cron-jobs` 做鉴权探针，失败回滚凭据并按 401/403/5xx 给针对性提示。

**亮点**：
- 探针选型讲究（只读 GET、无副作用）；失败回滚 `clearCredentials()` 干净。
- 401/403 错误文案有区分（令牌无效 vs 非管理员）。
- 令牌输入框有显隐切换；dev 预填只填空白项、不覆盖手输。

**问题与建议**：

| # | 问题 | 建议 |
|---|---|---|
| L-1 | 同域反代（生产默认形态）下，cookie 直入才是零成本路径，但用户每次都要先面对令牌表单 | **无损增强（不弱化令牌表单）**：页面加载时静默 cookie 探活，命中则在表单上方显示「检测到主站会话，一键进入」横幅；未命中不显示任何东西。令牌表单保持常驻主位——它是「本地跑 ops-site 连生产/预发主站」的调试主力路径（跨域 cookie 带不过去），不可折叠 |
| L-2 | 「用户 ID」需要手填，但主站 web 已把 `localStorage['user']` 写在同域下，`lib/auth.ts:resolveUid()` 已有解析逻辑（目前仅用于 cookie 回退） | 用 `resolveUid()` 预填 uid 空白项，与 dev 预填同样的「仅填空白」语义 |
| L-3 | 表单无前端校验库（uid 应为数字、令牌格式），靠提交后报错 | 轻量校验即可（uid `inputMode="numeric"` 已有，补 pattern/提示），不必引入 react-hook-form |
| L-4 | uid=1 时登录后静默同步令牌到 secret_store，同步失败只 toast 一条错误，用户不理解后果（重启后回落 .env 旧令牌） | 同步失败的文案补充影响说明与重试入口 |

### 2.2 会话失效与 403（`lib/http.ts:29-58`）

- **401 处理是 hack**：`notify.error('登录已失效…') + setTimeout 1.5s + window.location.href`。整页跳转丢 SPA 状态，1.5 秒里用户可以继续点出更多失败请求。建议：改 `router.navigate({ to: '/auth/login', search: { redirect, reason: 'expired' } })`，登录页根据 `reason` 显示「会话已过期，请重新登录」横幅（替代 toast + 延时）。
- **403 静默整页跳 forbidden**：用户操作到一半被无预警甩出。至少补一条说明性提示，或在 forbidden 页回显「访问 X 被拒绝」。
- 多个并发请求同时 401 时会触发多次 toast + 多次跳转赋值（无去重锁）。

### 2.3 forbidden 页（`routes/auth/forbidden.tsx`）

文案是合格的（说明了需要管理员角色、给了行动指引），但：
- 用裸 `<a href={BASE_PATH + '/auth/login'}>` 而非 router `Link`（整页刷新）；
- 没有「切换账号」（= 清凭据后去登录页）与「返回上一页」；
- 不显示当前是以什么身份（uid）被拒的——排查「为什么 403」时这是第一个要知道的信息。

### 2.4 路由守卫缺位 + 认证页被包进 AppShell（`routes/__root.tsx`）

- `__root.tsx` 给**所有**路由（含 login/forbidden）套 `AppShell`，登录页靠 `fixed inset-0 z-50` 遮罩把侧栏盖住——侧栏其实还挂在登录页背后。
- 全站没有任何 `beforeLoad` 凭据预检：未登录直开 `/channel` 会先渲染页面骨架、发起数据请求、收到 401、toast、1.5s 后才跳登录——一套完整的「闪屏」。

**建议**：TanStack Router 标准解法——建 pathless layout `_app.tsx`（套 AppShell + `beforeLoad` 检查 localStorage 凭据或会话标记，无则 `redirect` 到登录页），auth 两页放 shell 外。改造后登录页的 `fixed inset-0` hack 自然删除。

### 2.5 Topbar 身份缺失（`components/layout/Topbar.tsx`）

Topbar 只有硬编码的「ops-site V1 开发环境」+ 退出按钮：
- 生产部署也会显示「开发环境」；
- **操作者看不到自己当前身份**。ops-site 的所有写操作都按 actor 进 `audit_log`，「我现在是谁」应该常驻可见（localStorage 已有 uid，可显示「UID 1 · 管理员」，并区分「令牌登录 / 主站会话」两种来源）；
- 退出无确认（误触成本低，可接受，但 cookie 会话模式下「退出」只清了本地凭据、主站会话仍在，语义上应提示「已退出 ops-site，主站会话仍有效」）。

---

## 3. 信息架构与导航

### 3.1 侧栏与路由不同步（`components/layout/Sidebar.tsx`）

侧栏只有 9 项（业务 6 + 运维 3：Cron 状态 / 审计日志 / Portal 管理），但路由树有 11 个可达页面：

- **`/alert-config` 完整实现却无任何入口**——告警规则 CRUD 是核心运维能力，现在只能手输 URL。
- **`/sql-templates` 无入口且是无说明的占位页**（整页只有一个 `<h1>`），误入者不知道这是「未建设」还是「坏了」。

**建议**：运维组导航补「告警配置」；sql-templates 要么加「建设中（W1 范围）」的 EmptyState 说明并挂入导航，要么暂时从路由树移除。

### 3.2 `/audit` 路由二义

`routes/audit/index.tsx`（真页面，筛选 + JSON diff 展开）与 `routes/_admin/audit.tsx`（内容为 `审计 (placeholder)` 的占位组件）同时存在，路由树同时生成 `/audit` 与 `/audit/` 两个节点，谁被命中取决于 TanStack Router 的内部排序——QA 基线恰好测到真页面，但这是踩在未定义行为上。**占位文件应直接删除。**

### 3.3 `_admin` 分组随意（`routes/_admin.tsx`）

当前归组完全没有规则可循：

| 页面 | 位置 |
|---|---|
| audit 真页面 | 组外（`routes/audit/`） |
| audit 占位 | 组内 |
| cron-status / portal-links / sql-templates / alert-config | 组内 |
| portal 浏览页 | 组外 |

而 `_admin.tsx` 布局本身只贡献了一行「运维子页」灰色小标题，价值趋近于零。

**建议**：二选一——
- a)（推荐）让路由分组与侧栏分组一致：业务 6 页平铺，运维 4 页（cron-status / audit / alert-config / portal-links）统一进 `_admin`，布局组件升级为带页头/面包屑的真实布局；
- b) 删除 `_admin` 布局，全部平铺，分组只体现在侧栏。

### 3.4 首页 `/` 是占位（`routes/index.tsx`）

内容为「ops-site V1 dev mode / 环境就绪」。生产用户登录后若落到 `/`（或直接访问域名根）看到的是一句开发期占位语。**建议**：`beforeLoad` 里 `redirect` 到 `/dashboard`（与登录成功后的默认落点一致）。

### 3.5 页内导航缺失

- 渠道详情页（`/channel/$id`）无「返回渠道列表」入口，用户只能靠浏览器返回；
- 全站无统一页头规范：有的页面有 `<h1>`+副标题（dashboard、balance），有的直接是表格（channel）。建议抽一个 `PageHeader`（标题/副标题/返回/右侧操作位）composite 组件，逐页套用。

---

## 4. 意图偏差：报错大屏去哪了

这是本次复盘发现的**最大一处设计意图与实现的偏差**：

| | 原型 `报错大屏.html` + FR-7/8/9 | 实际实现 |
|---|---|---|
| 定位 | **全局**错误聚合大屏 | `/dashboard` 是 ops-site **自身健康自检页** |
| 内容 | 4 个统计卡（按严重度）、时间/错误码/渠道过滤、7 天 502/503 趋势图、按渠道聚合的错误表、Top-N、钻取 | Cron 最近 50 次成功率 / Portal 链接数 / 告警规则数 / 服务在线状态 4 张卡 |
| 错误视图 | 独立一级页面 | 只存在于渠道详情页内嵌 `ErrorPanel`（单渠道视角） |

支撑全局视图的资产其实都在：错误聚合 cron（FR-7）已落库 `error_aggregation`，后端 `GET /api/v1/errors` 支持全局查询（`channel_id` 可不传），趋势图/列表组件（`features/channel-errors/`）已存在。**缺的只是一个页面把它们拼起来。**

侧栏把 `/dashboard` 叫「数据看板」也加重了语义混乱——它实际是「系统自检」。

**建议（P2，需确认产品意图）**：把 `/dashboard` 改造为全局报错大屏（统计卡 + 时间窗/错误码/来源过滤 + 全局趋势 + Top-N 渠道/错误码 + 行点击钻取到 `/channel/$id`），现有 4 张自检卡移到 `/cron-status` 顶部（它们本来就是「ops-site 自己是否健康」的信息）。若近期不做，至少先把侧栏文案从「数据看板」改为「系统状态」，消除期待落差。

---

## 5. 逐页复盘

### 5.1 Portal 浏览页 `/portal`（`features/portal/BrowsePage.tsx`）

- **现状**：按分类 tab + 卡片网格展示已启用的 portal_link，点击外跳。
- **亮点**：分类 tab + 响应式网格符合原型「号池入口」意图；数据走 react-query。
- **问题**：①与管理页割裂——管理员在浏览页发现链接配错，需要自己知道去「Portal 管理」；②空态只有一句「暂无配套系统入口」，无行动指引。
- **建议**：页头加「管理」按钮直达 `/portal-links`；空态 EmptyState 加「去添加入口」action。

### 5.2 渠道列表 `/channel`（`features/channel/components/ChannelListTable.tsx`）

- **亮点**：是共享组件用得最标准的页面之一（FilterBar tabs+selects+search、DataTable、EmptyState+重试）；批量探活有确认框；类型/分组选项从数据 memo 推导。
- **问题**：
  1. 过滤器/搜索不进 URL——筛到一半进详情再返回，状态全丢（对运维高频「列表↔详情」往返动线伤害明显）；
  2. 后端固定 `limit=1000` 一次拉全量、前端无分页无虚拟滚动（当前几百渠道可用，规模翻倍后会卡）；
  3. 单渠道「探活/恢复」点击即发（`ChannelListTable.tsx` 全文件只有批量探活一处 `confirm`）——「恢复」是写主站的操作，与 token 页「禁用/启用必确认」的标准不一致。
- **建议**：套用 token 页 `validateSearch` 模式；恢复操作补确认框；分页或虚拟滚动列入规模预案。

### 5.3 渠道详情 `/channel/$id`（`features/channel/components/ChannelDetailPage.tsx` 等）

- **亮点**：system/upstream 双栏 diff（DiffField 五种差异态 + ModelsDiff 三分类）是全站信息设计最好的部分，QA/原型意图完整落地。
- **问题**：
  1. 无返回列表入口、无页头；
  2. `ErrorPanel.tsx` 是全站数据流孤儿：手写 `fetch+useState+useEffect`（其余页面全是 react-query），错误态只有一行字没有重试；
  3. `ErrorPanel` 用 `bg-gray-100/200`、`text-gray-500` 色板，全站其余地方是 `slate-*`（tokens.css 也只定义了 slate）——同屏出现两套灰；
  4. 时间范围/来源切换按钮手写，没用 FilterBar 的 tabs 能力。
- **建议**：迁 react-query（`queryKey: ['channel-errors', channelId, timeRange, source]`）、色板改 slate、补返回+页头、按钮组复用 FilterBar。

### 5.4 数据看板 `/dashboard`（`routes/dashboard/index.tsx`）

- 定位问题见 §4。此外两处代码设计问题：
  1. **真 bug**：`HealthCard` 用裸 `fetch('/health')`（第 124 行）。`/health` 挂在 ops-site 根（`${BASE_PATH}/health` 之外），生产同域反代下这个绝对路径会被 nginx 路由到**主站**的 `/health`（或 404），卡片显示的「在线」可能根本不是 ops-site 的状态。应走统一 http 客户端或显式拼 `BASE_PATH`；
  2. 页内手写了一个 `StatCard`（29-60 行），而 `components/composite/StatCard.tsx` 带着测试躺在仓库里**零引用**——典型的「造了轮子不用」。
- 亮点：30s 轮询 + 每卡独立 loading/error 容错（单卡失败不拖垮整页）的结构是对的，改造成报错大屏时可保留骨架。

### 5.5 余额监控 `/balance`（`features/balance/`）

- **亮点**：按状态排序（insufficient→warning→sufficient→unknown）、60s 轮询 + staleTime 防叠加、手动刷新、错误态带重试——交互逻辑是六页里较完整的。
- **问题**（该页是**一致性重灾区**）：
  1. 整页用独立 `balance.css` 的类名体系（`.balance-page .page-header .btn .btn-secondary .empty-state`），与全站 Tailwind + tokens.css 完全脱节，等于第二套设计系统；
  2. `ThresholdEditModal` 手写 modal（不用 composite Drawer / ui Dialog）；
  3. 加载态是一行「加载中...」字符串（无 skeleton）；
  4. 对照原型「渠道余额监控」：缺统计卡（站点数/预警数/今日消耗）、缺图表、缺表格视图——现在只有卡片列表；
  5. **upstream_station 没有任何管理 UI**：`balanceApi.ts` 只有 `GET /stations` 和阈值编辑，加站点要直接 SQL 插库 + 手动往 secret_store 注 token（`docs/balance-monitoring.md` 自述）。作为「运维平台」，自己的配置项却要 DBA 操作，是体验断层。
- **建议**：P1 先做 1-3（迁 Tailwind、共享 Drawer、统一 loading）；4-5 列 P2（站点管理 UI 需后端补 CRUD 端点，标注依赖）。

### 5.6 令牌管理 `/token`（`features/token/`）

- **亮点（全站标杆）**：`validateSearch` 把筛选/分页全部放进 URL；`@tanstack/react-virtual` 虚拟滚动扛大列表；禁用/启用走 confirm + 乐观更新（`patchListCaches`）；>5000 条结果给截断警告。
- **问题**：
  1. 自带一份 `features/token/components/Pagination.tsx`，与 `components/composite/Pagination.tsx` 功能重复（且 composite 版有测试）；
  2. `TokenFilterBar` 整个手写——因为通用 FilterBar 不支持日期范围/数值范围，这是共享组件能力不足逼出来的分叉（FilterBar 的问题，不是 token 页的问题）；
  3. 行内明文区按钮较多，但整体可接受。
- **建议**：删私有 Pagination 改用 composite 版（P1）；FilterBar 扩展日期/数值范围后收编 TokenFilterBar（P2）。

### 5.7 模型测试 `/modeltest`（4 子页，`features/modeltest/`）

- **亮点**：功能完成度最高的模块（创建会话→三步测试→结论→历史→克隆→题库管理闭环）；唯一有路由级测试的模块；会话参数摘要条、重置流程完整。
- **问题**：
  1. **明文 API Key 用 toast 展示**（`sessions/$sessionId.tsx:75`：`notify.success(\`API Key: ${key}…\`)`）——toast 会进通知队列、停留时间不可控、截图/录屏直接泄露。后端特意用 POST 取明文避免日志泄露，前端却用最易泄露的方式展示，前后矛盾；
  2. `SimpleTabs` 手写 tab 组件（仓库无通用 Tabs）；
  3. history 页筛选不进 URL（与 token 页同源不同命）；
  4. 题库预加载失败静默（「不阻塞主流程」注释），用户进入第二步才发现没题；
  5. 克隆成功只 toast 出新会话号，建议直接 navigate 过去（详情页的克隆已经这么做了，主页面行为不一致）。
- **建议**：①改为带「复制」按钮的 Dialog、默认打码点击显示（P1/P2 之间，安全相关建议提前）；②③④小改进列 P2/P3。

### 5.8 Cron 状态 `/cron-status`（`features/cron/`）

- **亮点**：运维页里设计最好的——状态徽章、相对时间（「3 分钟前」）、连续失败计数标红、展开行看运行历史、30s 轮询且后台 tab 自动暂停（`refetchIntervalInBackground: false`）。
- **问题**：只有自动轮询没有手动刷新按钮（运维盯问题时会想立刻刷）；若 §4 落地，自检 4 卡迁来此页时正好一起补。

### 5.9 审计日志 `/audit`（`routes/audit/index.tsx`）

- **亮点**：筛选维度齐全（actor/actor_kind/object/action/时间范围，react-hook-form 管理）；展开行 JSON before/after 并排 diff；actor_kind 语义徽章（user 蓝/auto 琥珀/system 灰）。
- **问题**：①路由二义（见 §3.2）；②offset/筛选都在组件 state，不进 URL——审计场景「把这条查询发给同事」是高频需求，URL 持久化价值比别的页更高；③用的是 composite Pagination（好），但与 token 页私有版并存的全局问题见 §6.1。

### 5.10 Portal 管理 `/portal-links`（`features/portal/AdminPage.tsx` + `EditModal.tsx`）

- **亮点**：CRUD + 缓存失效完整；启用开关有 `aria-checked`；icon picker 支持 lucide 动态搜索。
- **问题**：`EditModal` 手写 modal（第三套）；icon picker 靠字符串匹配 lucide 导出名，图标库升级即碎（建议白名单枚举）；删除有 confirm（好）。

### 5.11 告警配置 `/alert-config`（`routes/_admin/alert-config/index.tsx`）

- **亮点**：列表+抽屉编辑一体、channels 多选、dedup 窗口可配；secret 凭据指引文案到位（提示去 secret-store 配）。
- **问题**：①**无导航入口**（见 §3.1，最重要）；②编辑抽屉手写（第四套 modal/drawer）；③ `kind` 是自由文本输入（`register('kind', { required: true })`），拼错一个字母规则就静默失效——应改下拉枚举（后端支持的 kind 集合）；④ `params` 是裸 JSON textarea，无 `JSON.parse` 预校验，存坏 JSON 要等运行期才炸。

### 5.12 SQL 模板 `/sql-templates`（`routes/_admin/sql-templates.tsx`）

整页一个 `<h1>` 占位。按 QA 记录这是「W1 范围、by design」，但当前形态（无导航入口 + 无说明文案）对误入者等同于坏页。**建议**：EmptyState 说明「建设中：只读 SQL 模板浏览（W1 交付）」，或暂时从路由树摘除。

---

## 6. 横切代码设计问题

### 6.1 共享组件体系空转

| 能力 | composite 层（有测试） | 实际使用情况 |
|---|---|---|
| Pagination | `composite/Pagination.tsx` | audit/modeltest-history 在用；**token 页自带一份重复实现** |
| StatCard | `composite/StatCard.tsx` | **全站零引用**；dashboard 手写了一个同名组件 |
| Drawer | `composite/Drawer.tsx` | token 详情在用；**alert-config、portal EditModal、balance ThresholdEditModal 各自手写** |
| Tabs | （无） | modeltest 手写 `SimpleTabs`、ErrorPanel 手写按钮组、FilterBar 内置 tabs——三套 |
| FilterBar | `composite/FilterBar.tsx`（仅 tabs+select+search） | channel/modeltest-history 在用；**token 页因缺日期/数值范围被迫整个手写** |

这不是「没有设计系统」，而是「设计系统建到一半，后续页面各走各路」。**建议**：以「composite 层是唯一真相」为收敛原则——删重复实现、补 FilterBar 能力缺口、新增通用 Tabs，并在 ops-site/CLAUDE.md 加一条前端铁律（新页面禁止手写已有 composite 能力）。

### 6.2 数据请求三代并存

- 主流：react-query（90%）；
- 孤儿一：`ErrorPanel.tsx` 手写 fetch+useState（无缓存、无重试、自管 cancelled 标记）；
- 孤儿二：dashboard `HealthCard` 裸 `fetch('/health')`（**含 base path bug**，见 §5.4）。

统一到 react-query 后，这两处的 loading/error/重试行为自动与全站一致。

### 6.3 加载 / 错误 / 空态不统一

| 风格 | 出现位置 |
|---|---|
| DataTable skeleton | channel、audit、alert-config、modeltest-history |
| 「加载中...」字符串 | token、balance、portal、ErrorPanel |
| 卡片占位 `…` | dashboard |

错误态同理（EmptyState+重试 / 行内红字 / 仅 toast 三种）。**建议规范**：表格类 = DataTable skeleton + EmptyState（带 action 按钮）；卡片/详情类 = ui/Skeleton；错误必有重试入口；空态必有「下一步做什么」。

### 6.4 URL 状态持久化只有 token 页做了

channel 列表、modeltest history、audit 的筛选/分页都在组件 state。token 页的 `validateSearch` 模式是现成范本，复制成本低、收益直接（刷新不丢、可分享、详情往返不丢）。

### 6.5 依赖卫生

- `i18next` / `react-i18next` / `i18next-browser-languagedetector` 三件套在 `package.json` 里，但 `src/` 零引用（已验证）。内部中文平台短期无多语言诉求，建议移除，省掉「这平台要不要 i18n」的认知负担。
- recharts 直接 import 在 `features/channel-errors/components/ErrorTrendChart.tsx`：铁律 6 点名禁的是 `@visactor/*`/`echarts` 且要求 `features/<domain>/components/charts/` 包装——recharts 不在点名清单内、文件也在 feature 边界内，**算软偏差**：建议挪到 `components/charts/` 子目录并把色板接到 tokens（改造报错大屏时顺手做）。

### 6.6 测试

composite 组件 + modeltest 有测试，其余页面为零。不必追求全覆盖，但**本次优化改到的页面应同步补冒烟测试**（渲染 + 关键交互），防止「为了一致性重构反而引回归」。

---

## 7. 优化方案清单（P0 → P3）

> effort：S ≤ 半天；M ≈ 1–2 天；L ≥ 3 天。「依赖」列标注需要后端配合的项。

### P0 快赢（低风险，建议一批做完）

| # | 项 | 涉及文件 | effort |
|---|---|---|---|
| 1 | 修 `fetch('/health')` base path bug：走统一 http 客户端或拼 `BASE_PATH` | `routes/dashboard/index.tsx` | S |
| 2 | 删 `/audit` 占位路由，消除二义 | 删 `routes/_admin/audit.tsx` | S |
| 3 | 侧栏补「告警配置」入口；sql-templates 加「建设中」EmptyState（或摘除路由） | `components/layout/Sidebar.tsx`、`routes/_admin/sql-templates.tsx` | S |
| 4 | `/` redirect 到 `/dashboard`；Topbar 去掉「V1 开发环境」硬编码、显示当前身份（UID + 登录方式） | `routes/index.tsx`、`components/layout/Topbar.tsx` | S |
| 5 | 渠道详情页加返回按钮 + 页头（顺手抽 `PageHeader` composite） | `features/channel/components/ChannelDetailPage.tsx`、新 `components/composite/PageHeader.tsx` | S |

### P1 一致性与登录体验

| # | 项 | 涉及文件 | effort |
|---|---|---|---|
| 6 | 登录页无损增强：**令牌表单保持常驻主位**（本地调试连生产/预发主站的主力路径，不折叠不弱化）；叠加静默 cookie 探活→命中时表单上方显示「一键进入」横幅；uid 用 `resolveUid()` 仅预填空白项 | `routes/auth/login.tsx`、`lib/auth.ts` | M |
| 7 | auth 路由移出 AppShell（pathless layout `_app`）+ `beforeLoad` 凭据预检消除未登录闪屏；401 跳转改 router 导航 + 登录页「会话过期」横幅（去 setTimeout hack） | `routes/__root.tsx`、新 `routes/_app.tsx`、`lib/http.ts` | M |
| 8 | 组件收敛：删 token 私有 Pagination；dashboard 改用 composite StatCard；alert-config / portal EditModal / ThresholdEditModal 迁共享 Drawer（或 ui/Dialog） | `features/token/components/Pagination.tsx`（删）、`routes/dashboard/index.tsx`、`routes/_admin/alert-config/index.tsx`、`features/portal/EditModal.tsx`、`features/balance/ThresholdEditModal.tsx` | M |
| 9 | Balance 页去 `balance.css`，迁 Tailwind tokens；loading 改 skeleton | `features/balance/*`（删 `balance.css`） | M |
| 10 | ErrorPanel / HealthCard 迁 react-query；ErrorPanel 色板 gray→slate、按钮组复用 FilterBar；单渠道「恢复」操作补确认框 | `features/channel-errors/components/ErrorPanel.tsx`、`features/channel/components/ChannelListTable.tsx` | S |
| 11 | URL 状态统一：channel 列表 / modeltest history / audit 套 token 页 `validateSearch` 模式 | `routes/channel/index.tsx`、`routes/modeltest/history.tsx`、`routes/audit/index.tsx` | M |
| 12 | 加载/空态统一规范落地（§6.3），空态补行动指引 | token/balance/portal 等 | M |

### P2 较大改造（逐项单独确认后再动）

| # | 项 | 涉及文件 | effort | 依赖 |
|---|---|---|---|---|
| 13 | `/dashboard` 改造为全局报错大屏（统计卡/全局趋势/Top-N/钻取，对齐原型+FR-8）；自检 4 卡迁 `/cron-status` | `routes/dashboard/index.tsx`、`features/channel-errors/*`、`routes/_admin/cron-status.tsx` | L | `/api/v1/errors` 已支持全局查询，Top-N 聚合可前端算或后端加参数 |
| 14 | Balance 对齐原型：统计卡 + 表格视图 + upstream_station 管理 UI | `features/balance/*` | L | **后端需新增 station CRUD 端点**（含 secret 注入流程） |
| 15 | FilterBar 扩展日期/数值范围能力，收编 TokenFilterBar | `components/composite/FilterBar.tsx`、`features/token/components/TokenFilterBar.tsx` | M | — |
| 16 | ModelTest reveal key 改安全 Dialog（默认打码 + 复制按钮）；SimpleTabs 抽通用 Tabs | `routes/modeltest/sessions/$sessionId.tsx`、新 `components/composite/Tabs.tsx` | S–M | — |

### P3 可选

| # | 项 | effort |
|---|---|---|
| 17 | 移除 i18next 三件套依赖 | S |
| 18 | 为本次改造过的页面补冒烟测试 | M |
| 19 | alert-config：kind 改枚举下拉 + params JSON 预校验 | S |

---

## 附录 A：原型 / FR ↔ 实现 对照表

| 原型 | FR | 实现页面 | 对齐度 | 主要缺口 |
|---|---|---|---|---|
| 号池入口.html | FR-1/2 | `/portal` + `/portal-links` | 高 | 浏览/管理割裂；卡片无「今日调用」统计（原型有，依赖数据源，可不做） |
| 渠道管理.html | FR-3~6 | `/channel` + `/channel/$id` | 高 | 规则说明卡未呈现（降级规则对操作者不可见）；列表无 URL 状态 |
| 报错大屏.html | FR-7~9 | **未实现**（`/dashboard` 被自检页占用） | **低** | 全局错误页整体缺失（§4） |
| 渠道余额监控.html | FR-10~12 | `/balance` | 中 | 缺统计卡/图表/表格视图；station 无管理 UI；样式脱离设计系统 |
| 令牌管理.html | FR-15/16 | `/token` | 高 | 原型的批量勾选操作未做（现为逐行操作） |
| 模型测试.html | FR-19 | `/modeltest` ×4 | 高（超出原型） | 实现比原型单次测试更完整（三步会话流） |

## 附录 B：证据索引（关键结论对应文件）

- 登录/鉴权：`web/src/routes/auth/login.tsx`、`web/src/lib/http.ts:29-58`、`web/src/lib/auth.ts`、`web/src/routes/auth/forbidden.tsx`、`web/src/routes/__root.tsx`
- 导航/路由：`web/src/components/layout/Sidebar.tsx:7-20`、`web/src/routeTree.gen.ts`（`/audit` 与 `/audit/` 并存）、`web/src/routes/_admin.tsx`、`web/src/routes/_admin/audit.tsx`、`web/src/routes/index.tsx`
- 报错大屏偏差：`web/src/routes/dashboard/index.tsx`、`web/src/features/channel-errors/components/ErrorPanel.tsx`（`channelId` 必填 prop）、`prototypes/html/报错大屏.html`
- base path bug：`web/src/routes/dashboard/index.tsx:124` + `web/src/lib/env.ts:21`（`BASE_PATH='/ops'`）
- 组件重复：`web/src/features/token/components/Pagination.tsx` vs `web/src/components/composite/Pagination.tsx`；composite `StatCard` 零业务引用（grep 验证）
- Balance 脱离设计系统：`web/src/features/balance/balance.css`、`BalancePage.tsx`
- reveal key 走 toast：`web/src/routes/modeltest/sessions/$sessionId.tsx:75`
- alert-config 校验缺失：`web/src/routes/_admin/alert-config/index.tsx:142,160`
- i18next 零引用：`web/package.json` + `grep -rl i18next web/src/` 为空
- 原型浅色确认：六张 `prototypes/html/*.html` body `background:#f0f4f8`（gen1.py 深色为早期迭代）
