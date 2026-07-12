## ADDED Requirements

### Requirement: 压测控制台内嵌平台外壳

benchmark 功能页 SHALL 接入平台共享外壳,与其他功能页一致地在左侧导航栏与顶栏内呈现,不得渲染为脱离平台的独立页面。页面 MUST 引入 `/static/shell.css` 与共享外壳脚本 `shell-nav.js`,采用 `<body class="ops-shell">` 与 `<main class="ops-main">` 骨架,并在脚本加载前设置 `window.OPS_ACTIVE = "benchmark"`。

#### Scenario: 从平台菜单进入压测页

- **WHEN** 用户在运管平台左侧导航点击「性能压测」进入 `/f/benchmark/`
- **THEN** 页面在左侧导航栏与顶栏之内渲染压测控制台内容,视觉上与其他功能页保持同一外壳,不出现独立的、脱离平台的整页界面

#### Scenario: 当前导航项高亮

- **WHILE** 用户停留在 `/f/benchmark/` 页面
- **THEN** 左侧导航中「性能压测」项 SHALL 呈现为选中态(active 高亮),顶栏标题显示为该功能页标题

#### Scenario: 导航数据加载失败仍不破坏内容区

- **IF** 外壳脚本请求 `/api/nav` 失败或返回空
- **THEN** 页面 SHALL 仍渲染压测控制台主内容区,不因导航缺失而白屏或阻塞压测操作

### Requirement: 压测控制台遵循平台设计系统

benchmark 控制台的视觉风格 SHALL 与平台浅色科技风设计系统一致,MUST 使用 `shell.css` 暴露的设计 token(`--bg`/`--surface`/`--border`/`--fg`/`--accent` 等)及通用组件类(`ops-card`/`ops-btn`/`ops-badge` 等)。页面 MUST NOT 引入自带的深色 CRT 主题、外部字体(如 JetBrains Mono、VT323)或扫描线/噪点等与平台冲突的装饰效果。

#### Scenario: 配色与字体对齐平台

- **WHEN** 压测控制台渲染完成
- **THEN** 页面背景、卡片、文字、主色调、字体 SHALL 取自平台设计 token,与 dashboard 等功能页呈现同一设计语言,不出现深色 CRT 底色或像素字体

#### Scenario: 交互组件复用平台样式

- **WHEN** 页面渲染按钮、下拉、徽章、表格等交互组件
- **THEN** 这些组件 SHALL 使用平台通用组件类(如 `ops-btn`/`ops-btn-primary`/`ops-btn-danger`/`ops-badge`),不自定义与平台冲突的组件外观

#### Scenario: 二次确认与提示走平台统一入口

- **WHERE** 压测操作需要二次确认或结果提示(如全部停止)
- **THEN** 页面 SHALL 使用平台 `OpsUI.confirm`/`OpsUI.toast`,不使用原生 `alert`/`confirm` 或自带的错误 banner

### Requirement: 卡片式仪表盘布局呈现实时压测数据

压测控制台 SHALL 以卡片式仪表盘布局承载实时数据:顶部为关键指标卡片行(至少含 运行中模型、In-flight、总请求、总 Token、失败、队列),下方为累计总览表格与多通道实时面板,均以 `ops-card` 卡片(或卡片网格)承载。控制台 SHALL 保持既有的定时轮询数据刷新机制(config/metrics/timeseries/recent 端点),前端仅调整展现,不改变数据获取契约。

#### Scenario: 有运行数据时的仪表盘渲染

- **WHEN** 存在至少一个运行中或已产生数据的压测模型,轮询返回指标
- **THEN** 顶部指标卡片 SHALL 显示对应聚合数值,累计总览表格逐模型列出 输入/输出/合计 Token、请求数、成功率,多通道面板逐通道展示吞吐/延迟/异常

#### Scenario: 数值格式化与占位

- **WHEN** 某项指标数值为大数、缺失或非数字
- **THEN** 页面 SHALL 按既有格式化规则展示(如千分位/K/M/B 简写、成功率百分比),对缺失值显示占位符而非报错或空白

#### Scenario: 尚无任何压测数据

- **IF** 后端返回配置就绪但当前无任何压测模型在运行、无累计数据
- **THEN** 指标卡片 SHALL 显示零值或占位,总览表格与通道面板 SHALL 显示空态提示,不渲染残缺或错乱的表格

#### Scenario: 后端未就绪

- **IF** `/api/config` 返回 `ready=false`(如 benchmark 本地库不可用或初始化失败)
- **THEN** 页面 SHALL 展示明确的未就绪提示(含后端给出的错误信息),并禁用启动类操作,不静默呈现可交互但实则不可用的控制台

#### Scenario: 轮询请求失败

- **IF** 某次轮询请求(metrics/timeseries/recent 等)失败或返回非 2xx
- **THEN** 页面 SHALL 通过平台提示告知本次刷新失败并保留上一次成功的数据展示,SHALL 在下一个轮询周期自动重试,不清空已有仪表盘也不中断轮询

#### Scenario: 启动/停止操作后的状态回显

- **WHEN** 用户触发「全部启动」或「全部停止」并调用对应 API 成功
- **THEN** 页面 SHALL 立即刷新一次数据并据运行态更新按钮可用性(无运行中模型时禁用停止、全部运行时禁用启动),使按钮状态与实际运行态一致

#### Scenario: 窗口尺寸变化重绘图表

- **WHILE** 控制台展示基于 canvas 的吞吐趋势图(sparkline)
- **WHEN** 浏览器窗口尺寸发生变化
- **THEN** 图表 SHALL 在防抖后按新宽度重绘,保持清晰度(适配设备像素比),不出现拉伸模糊或错位

### Requirement: 单模型调档可用(修复移植缺陷)

系统 SHALL 支持对单个压测模型实时调整 Workers 与 QPS。后端 MUST 提供 `PATCH /api/models/{model}` 端点(在 `feature.go` 注册、`handler.go` 实现):更新该模型配置的 workers/qps,若该模型当前处于运行态则以新配置重启其压测 group,并在响应中标示是否发生重启。前端 MUST 保留调档交互(Workers/QPS 输入 + 应用按钮 + 高负载二次确认),并把结果反馈给用户。此前该路由未注册、无实现导致调档 404 的缺陷 MUST 被修复。

#### Scenario: 对运行中模型调档

- **WHEN** 用户修改某运行中模型的 Workers 或 QPS 并点击应用
- **THEN** 系统 SHALL 更新该模型配置,以新配置重启其 group,响应标示已重启(`restarted=true`),前端提示应用成功并注明已重启

#### Scenario: 对未运行模型调档

- **WHEN** 用户修改某未运行模型的 Workers 或 QPS 并点击应用
- **THEN** 系统 SHALL 仅更新该模型配置而不启动 group,响应标示未重启(`restarted=false`),下次启动时按新配置生效

#### Scenario: 高负载档位二次确认

- **WHERE** 用户填入的 Workers 或 QPS 超过高负载阈值(前端软阈值 Workers>32 或 QPS>100)
- **THEN** 前端 SHALL 先弹出二次确认(经平台 `OpsUI.confirm` 或等效确认),用户确认后才提交调档,取消则不提交

#### Scenario: 非法调档输入

- **IF** 用户提交的 workers < 1 或 qps < 0(或非数字)
- **THEN** 系统 SHALL 拒绝该调档(前端阻止提交或后端返回 4xx),不改变现有模型配置,并提示输入非法

#### Scenario: 调档目标模型不存在

- **IF** `PATCH /api/models/{model}` 的 model 不在配置中
- **THEN** 后端 SHALL 返回 404 并附错误信息,前端通过平台提示告知,不影响其他模型

#### Scenario: 后端未就绪时调档

- **IF** 后端 `ready=false`(如 SK 未配置)时收到调档请求
- **THEN** 系统 SHALL 返回服务不可用并附初始化错误信息,不尝试重启任何 group

### Requirement: 最近请求明细展示(激活 recent 端点)

控制台 SHALL 提供「最近请求」展示区,调用既有 `GET /api/recent`(可带 `?model=` 过滤)呈现最近的压测请求明细。该端点已实现(持久层读取最近 50 条,进程重启后历史仍可见);本需求为前端接入,后端仅需给 `store.Request` 补 snake_case json tag 以统一序列化契约(不改表结构与 store 逻辑)。展示区 MUST 置于卡片式仪表盘内,与平台设计一致。展示列 SHALL 至少包含:时间、模型、类目、是否流式、状态码、结果(成功徽章 / 失败时 ErrorKind 中文化 + 状态码)、延迟、输入/输出/合计 Token。

#### Scenario: 存在历史请求

- **WHEN** 控制台加载或刷新且后端有历史请求记录
- **THEN** 「最近请求」区 SHALL 按时间由近及远列出请求明细,含时间、模型、类目、流式、状态码、结果、延迟、输入/输出/合计 Token,失败请求以 `ErrorKind` 中文化 + 状态码标示

#### Scenario: recent 序列化契约

- **WHEN** 后端返回 `/api/recent` 响应
- **THEN** `requests` 数组元素的字段 key SHALL 为 snake_case(与 benchmark 其余 API 一致),前端据此取值渲染,不出现因大驼峰 key 导致的整列空白

#### Scenario: 无历史请求

- **IF** `GET /api/recent` 返回空列表
- **THEN** 「最近请求」区 SHALL 显示空态提示,不渲染空表格骨架或报错

#### Scenario: recent 请求失败

- **IF** `GET /api/recent` 返回非 2xx 或请求失败
- **THEN** 控制台 SHALL 通过平台提示告知获取失败,保留其余仪表盘区域正常展示,不因此中断整页或清空其他数据
