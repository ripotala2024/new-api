## Context

ops-site 是 Go `net/http` 单体后端 + 多页(MPA)前端。每个 Feature 挂在 `/f/<id>/` 前缀下,自带一份 `ui/index.html`(经 `embed.FS` 打包),由 `ServeIndex` 直接返回整页 HTML。合规功能页的统一约定是:

- `<link rel="stylesheet" href="/static/shell.css">` 引入平台设计系统;
- `<body class="ops-shell">` + `<main class="ops-main">` 骨架;
- 引入 `shell-nav.js` 并设 `window.OPS_ACTIVE="<id>"`,由脚本请求 `/api/nav` 后注入左侧栏 + 顶栏、标记当前项高亮、挂载 `OpsUI` 弹窗与 clock/logout。

benchmark 从独立压测工具移植而来,是**唯一未遵守该约定**的功能页:它自带深色 CRT 主题(`console.css`)、外部字体(JetBrains Mono/VT323)、自研 `.bar`/`.frame` 骨架与错误 banner,且不引入 `shell-nav.js`。因此渲染成一个脱离平台、风格冲突的独立页。后端 9 个 API(`/api/config`、`/api/groups`、`start`/`stop`/`start-all`/`stop-all`、`/api/metrics`、`/api/timeseries`、`/api/recent`)、runner、jobs、`OPS_BENCH_SK` 例外机制均正常,无需改动。

约束:
- 平台无前端构建链,功能页是手写 HTML + 原生 JS(vanilla),本改造 MUST 沿用,不得引入 React/打包器。
- 铁律:改动应局限于 benchmark 单个 Feature 的 `ui/` 目录,不动横切外壳。
- 后端 API 契约冻结,本次为纯展现层改造。

## Goals / Non-Goals

**Goals:**
- benchmark 功能页接入平台外壳,点菜单不再"跳出平台",导航/顶栏/当前项高亮与其他页一致。
- 视觉风格从深色 CRT 复古风完整改造为平台浅色科技风,复用 `shell.css` 设计 token 与通用组件类。
- 压测数据以卡片式仪表盘布局呈现(顶部指标卡片行 + 累计总览表 + 多通道面板),贴合 dashboard 视觉语言。
- 二次确认/提示统一走 `OpsUI`。

**Non-Goals:**
- 不改既有 9 个 API 的契约、runner 装配主流程、jobs、数据模型、迁移(仅新增调档路由/handler,及必要的 cfg 写锁)。
- 不改压测的业务语义(轮询周期、指标口径、错误分类、启动/停止逻辑)。
- 不改 `Scheduler` 与 `Recent` handler 的实现(调档复用 Stop/Start;recent 仅前端接入)。
- 不引入前端框架或构建工具。
- 不调整 benchmark 在导航分组中的位置(仍属「测试」组)。

## Decisions

### 决策 1:平台外壳原生重写,而非 iframe 内嵌

**选择**:用平台 vanilla 约定重写 benchmark 的 `index.html`/`console.css`/`console.js`,让它成为一个合规功能页。

**备选**:用 `<iframe>` 把现有 CRT 页嵌进主内容区。

**理由**:平台是 MPA,不存在需要被 iframe 包裹的"主容器"——每个功能页本身就是整页并自注入外壳。iframe 会带来双滚动条、外壳无法覆盖 iframe 内部风格(CRT 主题仍在)、`OpsUI`/登录态/高亮无法统一等问题,且违背既有约定。原生重写是唯一与平台一致的路径,后端零改动。

### 决策 2:保留数据获取与轮询逻辑,只改渲染层

**选择**:`console.js` 的 API 调用、轮询周期(1.5s)、错误分类映射、数值格式化、canvas sparkline 绘制等**数据侧逻辑保持不变**;仅重写 DOM 构建/渲染部分以适配卡片布局,并将错误 banner 与原生交互替换为 `OpsUI`。

**理由**:数据契约冻结,复用成熟逻辑可最小化回归风险。渲染层是风格/布局差异的所在,是本次改造的真正焦点。

### 决策 3:卡片布局映射(现结构 → 平台卡片)

- 顶部 `.bar-row-stats` 指标 ticker → 指标卡片行(每指标一张 `ops-card` 小卡或指标卡网格)。
- `§00 累计总览` 的 `.ov-grid` 自绘表格 → `ops-card` 容器内的平台标准 `<table>`(套用 `shell.css` 的 thead/tbody 样式)。
- `§01 通道面板` 的 `.channels` 网格 → `ops-card` 卡片网格,每通道一张卡,卡内含吞吐/延迟/异常与 sparkline canvas。
- 顶部 `全部启动/全部停止` 按钮 → `ops-btn-primary`/`ops-btn-danger`。

**理由**:与用户确认的"卡片式仪表盘"一致,直接复用 dashboard 的视觉语言,降低新样式面。

### 决策 4:字体与外部依赖去除

移除 Google Fonts CDN(JetBrains Mono / VT323 / Noto Sans SC 远程引用),统一用 `shell.css` 的系统字体栈(`"Noto Sans SC", system-ui, ...`)。数值展示如需等宽,用 CSS `font-variant-numeric: tabular-nums`(平台已在用),不引入外部等宽字体。

**理由**:去除外部网络依赖,消除像素字体这一最刺眼的风格冲突源,与平台其余页对齐。

### 决策 5:补齐单模型调档后端(修复移植缺陷)

**背景**:通读发现 `console.js:280` 调 `PATCH /api/models/{model}` 做调档,但 `feature.go` 未注册该路由、`handler.go` 无实现——移植时丢了。当前点「应用」必然 404,功能是坏的。

**选择**:补齐后端使调档可用。
- `feature.go`:注册 `r.Handle(http.MethodPatch, "/api/models/{model}", f.h.PatchModel)`(Go 1.22 路径参数)。
- `handler.go`:新增 `PatchModel`——解析 body `{workers, qps}`,校验(workers≥1、qps≥0),经 runner 更新 `cfg.Models[i]` 的 Workers/QPS;若该模型当前在运行(`sched` 中存在 group),先 `Stop(name)` 再以新配置 `Start`,返回 `{ok:true, restarted:true}`;未运行则仅改配置返回 `{ok:true, restarted:false}`。
- `runner.go`:新增 `UpdateModel(name, workers, qps) (restarted bool, err error)`,内部加互斥锁保护 `r.cfg.Models` 的读写(与 `findModel`/`StartAll` 遍历并发安全),运行态判断与 Stop→Start 编排在此完成。

**备选**:移除调档(用户否决,选择修好);或原样搬迁保留 404(用户否决)。

**理由**:`Scheduler` 已具备 Stop/Start,调档只是"改配置 + 按运行态重启"的组合,不必改 scheduler。前端 `applyTune` 已按 `res.restarted` 显示"(已重启)",契约天然对齐。修复后调档成为真实可用能力,而非移植遗留的坏按钮。

**并发注意**:`r.cfg.Models` 目前无锁(装配后只读)。引入调档写入后,`findModel` 返回 `*config.Model` 指针的调用方(StartGroup 直接解引用传值给 Start)需确保读到的是一致快照;实现时以 runner 级互斥锁串行化"读模型配置"与"改模型配置 + 重启"。

### 决策 6:激活 `/api/recent` 死端点

**背景**:`Recent` handler 已实现(`r.st.Recent(50, model)` 返回 `{requests:[...]}`,持久层读取、重启后仍在、支持按 model 过滤),但 `console.js` 从未调用。

**选择**:前端在重构后的仪表盘新增「最近请求」展示区,调用 `GET /api/recent`(可带 `?model=` 过滤)呈现最近 50 条请求明细,置于 `ops-card` 内。

**已读 `store.go` 定死的返回结构**:`handler.Recent` 输出 `{"requests": []store.Request}`,`store.Request` 全字段见 dom-inventory §5b。展示区选定列:`时间` · `模型` · `类目` · `流式` · `状态码` · `结果(成功徽章 / 失败 ErrorKind 中文化+状态码)` · `延迟(秒)` · `输入/输出/合计 Token`;ErrorMsg 作 hover/title,缓存与推理 token 备用不占主列。

**★ JSON key 修正(核实后新增的后端小改动)**:`store.Request` **无 json tag**,当前 `/api/recent` 会输出大驼峰 key(`ID`/`Model`/`LatencyMs`/`CreatedAt`…),与 benchmark 其余 API 的 snake_case 风格割裂。决策:给 `store.Request` 补 snake_case json tag,使 `/api/recent` 输出风格统一。此改动只影响序列化 key,不动表结构与 store 逻辑(`InsertBatch`/`Recent`/`IterateRun` 均按列位置 Scan,不受 tag 影响);需跑一遍 store 既有测试确认无回归。

**理由**:handler 与持久化都现成,近乎零后端成本即可把死端点转为对运维有价值的"最近请求"可观测视图,契合卡片式仪表盘定位。补 json tag 是顺带把序列化契约理顺,避免前端按大写 key 取值这种反直觉写法。

## Risks / Trade-offs

- [重写 `console.js` 渲染层可能遗漏隐藏的 DOM 依赖(如某些 id 被多处引用)] → 实现前通读被省略的 console.js 中段(约 434 行),列出全部 `getElementById`/`querySelector` 依赖清单,新 DOM 保留必要 id;改造后用真实压测数据在浏览器逐项目视验证(启动/运行中/停止/失败四态)。
- [失去 CRT 风格的"数据感/科技感",用户主观上可能觉得不如原设计有辨识度] → 用户已确认「完全对齐平台」优先于保留 CRT 辨识度;卡片仪表盘 + tabular-nums 数字仍能表达数据密度。
- [sparkline canvas 在浅色背景下的配色需重调(原用荧光绿基线)] → 改用平台 `--accent` 蓝系描边 + 浅色基线,随 resize 防抖重绘并适配 devicePixelRatio。
- [轮询失败时若清空仪表盘会造成闪烁] → 规格已约束:失败时保留上次成功数据、下周期自动重试,仅以 toast 告知。
- [调档 Stop→Start 存在竞态:并发调档同一模型、或调档与 start-all 同时发生,可能重复启动或状态错乱] → runner 级互斥锁串行化模型配置读写与重启;`Scheduler.Start` 对已存在 group 已做幂等(`if exists return`),Stop 后再 Start 可保证单实例。
- [调档重启会中断该模型正在进行的压测请求(in-flight 被 cancel)] → 属预期语义(改并发/限流必然重启 group),前端提示"(已重启)";累计指标不清零(agg 快照持久),仅当前 in-flight 丢弃。
- [`/api/recent` 序列化 key 为大驼峰(store.Request 无 json tag),前端若按 snake_case 取值会全空] → 已核实结构(dom-inventory §5b);决策补 json tag 统一为 snake_case,前端按 snake_case 接入;跑 store 既有测试防回归。

## Migration Plan

1. 在 benchmark `ui/` 内按平台约定重写三件套(index.html / console.css / console.js),后端不动。
2. 本地起 ops-site(dev 栈),用真实 `OPS_BENCH_SK` 走一轮压测,逐项验证四态与外壳内嵌、高亮、`OpsUI`、图表重绘。
3. 因是纯前端 embed 资源,回滚 = 还原这三个文件即可,无数据/接口/迁移风险。

## Open Questions

- 指标卡片行具体取哪几项作为"关键指标"置顶,是否需要与 dashboard 现有指标卡命名/单位口径完全统一?(倾向:沿用规格所列 6 项,实现时对齐 dashboard 措辞)
- 多通道面板在通道数很多时的布局(卡片网格列数/是否分页或滚动)——留待实现阶段按真实通道规模定。
