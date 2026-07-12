## 1. 前置调研与依赖清单

- [ ] 1.1 通读 `console.js` 完整实现(含此前省略的中段约 434 行),列出全部 DOM 依赖清单:`getElementById`/`querySelector` 命中的 id/class,标注哪些由数据渲染逻辑读写、必须在新 DOM 中保留
- [ ] 1.2 梳理现有渲染函数与数据流:轮询哪几个端点、各自更新哪些 DOM 区域(指标条 / 累计总览 / 通道面板 / sparkline),明确"数据逻辑保留、渲染逻辑重写"的切割线
- [ ] 1.3 从 `shell.css` 提取本次要用到的设计 token 与组件类清单(`--bg`/`--surface`/`--accent`/`ops-card`/`ops-btn*`/`ops-badge*`/表格样式),作为重写基准
- [x] 1.4 读 `internal/store/store.go` 的 `Recent` 与请求行结构(已完成,见 dom-inventory §5b):`store.Request` 全字段已定,展示列已选定;核实 `store.Request` 无 json tag → 输出大驼峰 key,需补 snake_case tag;确认 `Scheduler.Start/Stop` 具备停启能力、调档在 runner 加写锁串行化

## 2. 外壳接入(index.html 重写)

- [ ] 2.1 重写 `ui/index.html`:改用 `<body class="ops-shell">` + `<main class="ops-main">` 骨架,引入 `/static/shell.css`,移除 Google Fonts CDN 与自带 `.bar`/`.frame` 结构
- [ ] 2.2 在脚本加载前设置 `window.OPS_ACTIVE = "benchmark"`,并在页尾引入 `shell-nav.js`(置于业务 `console.js` 之前或按平台约定顺序)
- [ ] 2.3 保留 `window.BENCH_PREFIX='/f/benchmark'` 注入与 `console.css`/`console.js` 的引用路径
- [ ] 2.4 在 `ops-main` 内搭出卡片布局骨架容器:顶部指标卡片行、累计总览卡片(含 table)、多通道面板卡片网格三个区域,保留必要 DOM id

## 3. 视觉风格改造(console.css 重写)

- [ ] 3.1 移除深色 CRT 主题:删除深色底色、荧光绿/像素字、扫描线(`::before`)与噪点(`::after`)等装饰
- [ ] 3.2 用平台 token 重写配色/字体/边框/圆角/间距;数值区使用 `font-variant-numeric: tabular-nums`,不引入外部等宽字体
- [ ] 3.3 指标卡片行样式:基于 `ops-card` 的指标小卡(标题 + 大号数值),响应式网格
- [ ] 3.4 累计总览表格样式:套用 `shell.css` 的 `<table>`/thead/tbody 规则,置于 `ops-card` 内
- [ ] 3.5 通道面板卡片样式:每通道一张 `ops-card`,卡内吞吐/延迟/异常指标 + sparkline canvas 区域;异常用 `ops-badge`/错误 pill 配色
- [ ] 3.6 sparkline canvas 配色改为平台浅色方案(`--accent` 蓝系描边 + 浅色基线)

## 4. 后端补齐:调档路由 + handler

- [ ] 4.1 `runner.go` 新增 `UpdateModel(name, workers, qps) (restarted bool, err error)`:runner 级互斥锁保护 `cfg.Models` 读写,校验 workers≥1/qps≥0,更新配置;若模型在运行(sched 有 group)则 Stop→以新配置 Start 并返回 restarted=true,否则仅改配置返回 false
- [ ] 4.2 `handler.go` 新增 `PatchModel`:解析 `{workers,qps}`,`ready=false` 返回 503,模型不存在返回 404,非法输入返回 400,成功返回 `{ok:true, restarted}`
- [ ] 4.3 `feature.go` 注册 `r.Handle(http.MethodPatch, "/api/models/{model}", f.h.PatchModel)`(Go 1.22 路径参数,注意 muxRouter 前缀拼接)
- [ ] 4.4 为调档补后端表驱动测试(testify):运行中调档→restarted=true 且新配置生效;未运行→restarted=false;非法输入→拒绝;未知模型→404;并发调档同模型不产生重复 group
- [ ] 4.5 给 `store.Request` 补 snake_case json tag(`id`/`run_id`/`model`/`category`/`template_id`/`stream`/`status_code`/`success`/`error_kind`/`error_msg`/`latency_ms`/`prompt_tokens`/`completion_tokens`/`cache_read_tokens`/`cache_creation_tokens`/`reasoning_tokens`/`total_tokens`/`usage_estimated`/`created_at`),使 `/api/recent` 输出与其余端点风格统一;跑 store 既有测试确认位置绑定 Scan 不受影响

## 5. 渲染逻辑适配(console.js)

- [ ] 5.1 保留数据侧逻辑不变:API 调用、1.5s 轮询、错误分类映射、数值格式化(fmt/pct/ms/sec)、sparkline 绘制核心
- [ ] 5.2 重写 DOM 构建/更新逻辑以匹配新卡片布局(指标卡片行、总览表、通道卡片网格),对齐第 2 步保留的 DOM id
- [ ] 5.3 sparkline `drawSpark` 调整为浅色配色并确认 devicePixelRatio 适配与 resize 防抖重绘保留
- [ ] 5.4 将自带错误 banner 与原生交互替换为平台 `OpsUI.toast`/`OpsUI.confirm`
- [ ] 5.5 启动/停止按钮改用 `ops-btn-primary`/`ops-btn-danger`,操作成功后立即刷新并据运行态更新按钮 disabled 状态
- [ ] 5.6 调档功能接入修好的 `PATCH /api/models/{model}`:保留 Workers/QPS 输入 + 应用按钮,高负载(Workers>32/QPS>100)走 `OpsUI.confirm` 二次确认;据 `res.restarted` 提示是否已重启
- [ ] 5.7 新增「最近请求」展示区:调用 `GET /api/recent`(按需带 `?model=`),以 `ops-card` + 平台表格渲染定死的列(时间/模型/类目/流式/状态码/结果/延迟/输入·输出·合计 Token),失败请求用 `ERROR_LABEL` 中文化 + 状态码,ErrorMsg 作 hover;含空态与请求失败提示。字段按 snake_case key 取值(对齐 4.5)

## 6. 边界与状态处理(对齐 EARS 规格)

- [ ] 6.1 后端未就绪(`/api/config` `ready=false`):展示明确未就绪提示(含后端 error),禁用启动/调档类操作
- [ ] 6.2 无任何压测数据:指标卡片显示零值/占位,总览表与通道面板显示空态提示,不渲染残缺表格
- [ ] 6.3 轮询请求失败:保留上次成功数据 + toast 告知,下周期自动重试,不清空仪表盘、不中断轮询
- [ ] 6.4 `/api/nav` 失败:主内容区仍正常渲染,不白屏、不阻塞压测操作
- [ ] 6.5 调档非法输入(workers<1/qps<0)前端阻止提交或后端 400;未知模型 404;均不影响其他模型
- [ ] 6.6 「最近请求」区:空列表显示空态、请求失败仅提示不影响其余仪表盘

## 7. 验证

- [ ] 7.1 本地起 ops-site(dev 栈),配置真实 `OPS_BENCH_SK`,进入 `/f/benchmark/`
- [ ] 7.2 浏览器实测外壳内嵌:左侧栏 + 顶栏正常注入、「性能压测」项高亮、时钟/退出登录可用,确认不再"跳出平台"
- [ ] 7.3 实测四态渲染:未就绪 / 无数据空态 / 运行中(指标+总览+通道+sparkline 实时刷新)/ 停止后按钮状态,逐项目视核对
- [ ] 7.4 实测调档:对运行中模型改 Workers/QPS→确认重启且提示"已重启";对未运行模型调档→仅改配置;高负载触发二次确认;非法输入被拒
- [ ] 7.5 实测「最近请求」区:有数据时列出明细、切换 model 过滤、空态与失败提示正常
- [ ] 7.6 实测异常:模拟一次轮询失败,确认保留旧数据 + toast + 自动重试;窗口 resize 确认 sparkline 清晰重绘
- [ ] 7.7 视觉一致性核对:与 dashboard 等功能页并排比对配色/字体/卡片风格,确认无 CRT 残留、无外部字体
- [ ] 7.8 运行既有 Go 测试 + 新增调档测试全绿;git diff 核对后端改动仅限 `feature.go`/`handler.go`/`runner.go` 的调档相关增量
