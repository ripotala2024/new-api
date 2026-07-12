## Why

运管平台(ops-site)是多页应用:每个功能页(`/f/<id>/`)引入共享外壳脚本 `shell-nav.js`,由脚本注入左侧导航栏与顶栏,再套用 `/static/shell.css` 的浅色科技风设计系统,视觉上"内嵌在平台里"。唯独「性能压测」(benchmark)功能页是从独立工具移植而来,它不引入外壳脚本、不套用平台样式,而是自带一整套深色 CRT 复古控制台(荧光绿、VT323 像素字、扫描线噪点)。结果是:点击菜单后 benchmark 渲染成一个脱离平台的独立页面,并且设计语言与平台其余部分完全冲突。

## What Changes

- benchmark 功能页接入平台共享外壳:引入 `/static/shell.css` 与 `shell-nav.js`,采用 `<body class="ops-shell">` + `<main class="ops-main">` 骨架,并设置 `window.OPS_ACTIVE = "benchmark"`,使左侧导航栏、顶栏、当前项高亮与其他功能页一致——不再"跳出平台"。
- benchmark UI 的视觉风格从深色 CRT 复古风完整改造为平台浅色科技风:配色、字体、边框、圆角、按钮、徽章全部改用 `shell.css` 的设计 token(`--bg`/`--surface`/`--accent`/`ops-card`/`ops-btn` 等),移除自带的外部字体引用(JetBrains Mono / VT323)与 CRT 扫描线/噪点效果。
- 压测控制台的信息布局重构为卡片式仪表盘:顶部指标卡片行(运行中模型 / In-flight / 总请求 / 总 Token / 失败 / 队列),下方累计总览表格与多通道实时面板改用 `ops-card` 卡片网格承载,贴合 dashboard 功能页的既有视觉语言。
- 二次确认/提示统一走平台 `OpsUI.confirm`/`OpsUI.toast`,替换 benchmark 自带的错误 banner 与原生交互(与全站铁律一致)。
- 后端展现契约保持不变:benchmark 的既有 API 端点(config/groups/start/stop/start-all/stop-all/metrics/timeseries/recent)、runner、jobs、数据模型与 `OPS_BENCH_SK` 例外机制不动。本次主体为前端展现层改造。
- **修复:单模型调档后端补齐**。通读前端发现 `console.js` 的「单模型调档(Workers/QPS 实时调整)」调用 `PATCH /api/models/{model}`,但该路由在移植进 ops-site 时未随 `feature.go` 注册、`handler.go` 无实现——当前点「应用」必然 404,功能是坏的。本次补齐:在 `feature.go` 注册该路由,在 `handler.go` 新增 handler,复用 `Scheduler.Stop`/`Start` 实现"改 Workers/QPS 并按运行态决定是否重启 group",修好调档并在重构后的 UI 中保留该功能。
- **激活:`/api/recent` 死端点利用**。`Recent` handler 已实现(返回最近 50 条请求明细,持久层读取,支持按 model 过滤)但前端从未调用。本次在重构后的仪表盘新增「最近请求」展示区,调用 `GET /api/recent` 呈现最近请求明细,使其从死端点变为可用功能。

## Capabilities

### New Capabilities
- `benchmark-console-ui`: 定义 benchmark 压测控制台功能页的前端展现契约——外壳接入(导航内嵌、当前项高亮)、平台设计系统一致性(浅色科技风 token)、卡片式仪表盘布局的实时数据渲染,以及在数据缺失/未就绪/请求失败等边界下的展现行为。

### Modified Capabilities
<!-- 无既有 spec,不涉及修改现有能力 -->

## Impact

- 前端资源(改动):
  - `ops-site/internal/feature/benchmark/ui/index.html` — 重写为平台外壳骨架
  - `ops-site/internal/feature/benchmark/ui/console.css` — 从 CRT 深色风重写为平台浅色 token
  - `ops-site/internal/feature/benchmark/ui/console.js` — 调整 DOM 渲染以匹配新卡片布局(数据获取/轮询逻辑不变)
- 后端(两处补齐,其余不动):
  - `feature.go` — 新增注册 `PATCH /api/models/{model}` 路由
  - `handler.go` — 新增调档 handler(改 cfg 的 Workers/QPS,运行中则 Stop→Start 重启 group,返回 `{ok, restarted}`)
  - `runner.go` — 可能新增一个"改模型配置 + 按需重启"的方法及 cfg 写锁(保护与 findModel/StartAll 的并发)
  - `scheduler.go`、`embed.go`、既有 9 个 API 契约、runner 装配、数据模型不动;`Recent` handler 已实现无需改,仅前端接入。
- 依赖:移除对 Google Fonts(JetBrains Mono / VT323 / Noto Sans SC CDN)的外部引用,统一使用 `shell.css` 的系统字体栈。
- 风险面:主体为展现层;后端仅新增调档路由/handler,复用既有 Scheduler 能力,不触碰计费、relay 权限口径、数据库 schema 与跨 DB 兼容。调档涉及运行中 group 的 Stop→Start,需注意并发与 cfg 写锁。
