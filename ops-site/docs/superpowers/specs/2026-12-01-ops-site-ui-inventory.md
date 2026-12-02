# ops-site UI 页面状态清单

- 日期：2026-12-01
- 基线分支：`feat/ops-site-analytics-ui-mainline`
- 对比基线：当前 `main`
- 目的：记录页面的渲染方式，作为 analytics-site 嵌入和后续 React 化的路由契约。

## 结论

当前 React 外壳已经接管所有可见页面的顶层布局。功能页分成三种状态：

- **native**：在 `web/src/features/` 中直接渲染，使用与 analytics-site 同源的 token、手写组件和 React 数据加载方式；
- **legacy-iframe**：旧 Feature 仍由 Go embed 提供 HTML/JS，React 外壳只负责侧栏、面包屑、刷新和 iframe 承载；
- **analytics-embed（后端已就绪，前端未接入导航）**：analytics-site 已有短时 SKey 免登和只读嵌入模式，ops-site 还没有把这些页面注册进自己的导航。

## 页面矩阵

| 页面/入口 | 地址 | 当前模式 | 代码证据 | 备注 |
| --- | --- | --- | --- | --- |
| 渠道健康 | `/f/dashboard/` | native | `web/src/features/dashboard/DashboardPage.tsx` | 首批 React 页面之一 |
| 报错监控列表 | `/f/errmon/` | native | `web/src/features/errmon/ErrmonPage.tsx`、`ErrmonList.tsx` | 支持筛选、事件操作 |
| 报错监控详情 | `/f/errmon/detail?event=...` | native | `ErrmonDetail.tsx`、`DetailTabs.tsx`、`LogDrawer.tsx` | 旧地址由 Go 重定向到 SPA hash |
| 延迟预警 | `/f/latmon/` | native | `web/src/features/latmon/LatmonPage.tsx` | 支持告警链接的 query |
| 用户余额监控 | `/f/userbalance/` | native | `web/src/features/userbalance/UserBalancePage.tsx` | 读写权限由外壳传入页面上下文 |
| 渠道余额监控 | `/f/datasource/monitor` | native | `web/src/features/channel-balance/ChannelBalancePage.tsx` | 虚拟导航项，权限复用 datasource |
| 渠道管理 | `/f/channel/` | legacy-iframe | `internal/feature/channel/ui/index.html` | 仍是旧 HTML/JS |
| 日志归集 | `/f/logaggr/` | legacy-iframe | `internal/feature/logaggr/ui/index.html` | 与 analytics-site 功能有重叠，暂不重复 React 化 |
| 扣费异常预警 | `/f/billingalert/` | legacy-iframe | `internal/feature/billingalert/ui/index.html` | 纯运管页面，后续可 React 化 |
| 令牌归集 | `/f/tokenaggr/` | legacy-iframe | `internal/feature/tokenaggr/ui/index.html` | 与 analytics-site 排行/日志能力有重叠 |
| 数据源设置 | `/f/datasource/` | legacy-iframe | `internal/feature/datasource/ui/index.html` | 外层页面内还有多个 iframe 子页 |
| 数据源运营站点 | `/f/datasource/operate` | legacy-iframe | `internal/feature/datasource/ui/operate.html` | 代理/配置，复杂容器 |
| 数据源上游站点 | `/f/datasource/upstream` | legacy-iframe | `internal/feature/datasource/ui/upstream.html` | 含 RPA/CDP、导入导出 |
| 关联系统/运维系统 | `/f/datasource/view`、`#ops-linked` | legacy-iframe | `linked.html`、`ops-view.html` 等 | 外壳会注入站点 tab |
| 日志同步 | `/f/logsync/` | legacy-iframe | `internal/feature/logsync/ui/index.html` | 有后台任务和配置 |
| SQL 模板 | `/f/sqltpl/` | legacy-iframe | `internal/feature/sqltpl/ui/index.html` | 纯运管页面 |
| 模型测试 | `/f/modeltest/` | legacy-iframe | `internal/feature/modeltest/ui/index.html` | Go Feature 仍挂载；旧 React route/tree 遗留已未移植 |
| 告警测试 | `/f/alert/` | legacy-iframe | `internal/feature/alert/ui/index.html` | 纯运管页面 |
| 性能压测 | `/f/benchmark/` | legacy-iframe | `internal/feature/benchmark/ui/index.html` | 视口型 iframe，适合单独改造 |
| 移动端首页 | `/f/mhome/` | legacy-iframe（侧栏隐藏） | `internal/feature/mhome/ui/index.html` | 仍挂路由，`navExcluded` 不进 PC 侧栏 |
| 移动端监控 | `/f/mhome/monitor` | legacy-iframe（侧栏隐藏） | `internal/feature/mhome/ui/monitor.html` | 由移动端入口跳转 |
| 渠道质量 | `/f/chquality/` | 未挂载 | 源码和 UI 仍在 | 当前导航和 `allFeatures` 均不启用 |
| 日志降级 | `/f/logdegrade/` | 未挂载 | 源码和 UI 仍在 | 当前导航和 `allFeatures` 均不启用 |
| 数据维护 | `/f/maintenance/` | 未挂载 | 源码和 UI 仍在 | 代码注释标记为危险操作，暂时下线 |
| 分析经营总览 | analytics-site `?embed=1&page=overview` | analytics-embed（待接入） | ops-site `GET /analytics/embed` + analytics-site `main.tsx` | 当前只可通过直接 URL/后端通道验证，未进 ops-site 导航 |
| 分析日志查询 | analytics-site `?embed=1&page=logs` | analytics-embed（待接入） | 同上 | 只读嵌入页隐藏分析站侧栏 |
| 分析分类排行 | analytics-site `?embed=1&page=rank` | analytics-embed（待接入） | 同上 | 只读嵌入会话，Redis 防重放 |

## 当前外壳代码

- `web/src/app/App.tsx`：认证保活、导航加载、hash 路由、页面切换和刷新；
- `web/src/app/pages.tsx`：native 页面注册表，目前 5 个导航项；
- `web/src/app/LegacyFrame.tsx`：legacy iframe 生命周期、登录过期回跳和移动端高度适配；
- `web/src/app/Navigation.tsx`：侧栏、移动端底部导航；
- `web/src/styles/app.css`：analytics-site 同源的视觉 token；
- `web/src/styles.css`、`legacy.css`、`benchmark.css`：旧页面共享样式构建入口，和 SPA 样式分开。

## 验证状态

- `npm ci`：通过；
- `npm run build`：通过，Vite 同时产出 SPA bundle 与 `dist/tailwind.css`；
- 当前环境没有 Go 编译器，`/usr/bin/go` 是桌面围棋程序，因此本地无法执行 `go test`、`go vet` 或 Go 二进制构建；
- 仓库既有静态扫描脚本在当前基线仍会报告历史规则冲突（例如测试中的 DingTalk URL、旧的 HTTP client/ticker 扫描），这些不是本次 UI 移植新增的页面问题；
- 真实站点数据、移动端浏览器和跨域 iframe 的验收仍待在部署环境完成。

## 下一步建议

1. 先接入已有 `/analytics/embed` 协议：增加 `AnalyticsFrame`，并在导航中注入「经营总览 / 日志查询 / 分类排行」三个虚拟入口；
2. 先只对超级管理员开放这些入口，保留 `logaggr`、`tokenaggr` 的旧入口，完成嵌入滚动、刷新、过期和错误态验收后再决定是否隐藏重叠页面；
3. 对普通 RBAC 用户若要开放分析能力，先定义按 station 的查询边界，再扩展 SKey claims 和 analytics-site 只读 API；
4. 纯运管页面按「扣费异常预警 → 渠道管理 → SQL 模板 → 日志同步/降级 → 告警/压测/模型测试」推进 React 化，数据源设置单独处理。

