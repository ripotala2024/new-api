# console.js DOM 依赖清单(重写基准)

> 通读 `ui/console.js`(553 行)+ `ui/index.html` 后整理。重写时:数据侧逻辑保留,渲染层重构;下列 DOM 契约(id / data-* / class)要么保留、要么在改渲染逻辑时同步替换。**凡被 JS 读写的锚点都在此登记。**

## 1. 全局固定锚点(index.html 静态存在,JS 直接 `#id` 取)

| 选择器 | 读/写 | 用途 | 数据来源 |
|--------|-------|------|----------|
| `#clock-time` | 写 textContent | 顶部时钟(每秒) | 本地时间,`tickClock` |
| `#run-id` | 写 | 运行 ID(取前 8 位) | `/api/config` `.run_id` |
| `#model-count` | 写 | 模型数 | `/api/config` `.models.length` |
| `#mode` | 写 | 只读/实时 | `/api/config` `.readonly` |
| `#queue-len` | 写 | recorder 队列长度 | `/api/metrics` `.recorder_queue` |
| `#queue-drops` | 写 | recorder 丢弃数 | `/api/metrics` `.recorder_drops` |
| `#tick-running` | 写 | 运行中模型数 | `groups.length` |
| `#tick-inflight` | 写 | 在途总数 | Σ `groups[].inflight` |
| `#tick-workers` | 写 | 总 workers | Σ `cfg.models[].workers` |
| `#tick-req` | 写 | 总请求数 | Σ `metrics.models[].total` |
| `#tick-tok` | 写 | 总 token | Σ `metrics.models[].total_tokens` |
| `#tick-fail` | 写 | 总失败 | Σ `metrics.models[].failed` |
| `#bulk-start` | 读写 disabled/textContent/dataset.busy | 全部启动 | — |
| `#bulk-stop` | 读写 disabled/textContent/dataset.busy | 全部停止 | — |
| `#root` | 写 innerHTML / appendChild | 通道卡片容器(逐模型 skeleton) | `buildSkeleton` |
| `#ov-body` | 写 innerHTML | 累计总览表体(逐模型行) | `renderOverview` |
| `#err-banner` | 创建/显隐 | 错误 banner(**将被 OpsUI.toast 取代**) | `showError` |

## 2. 累计总览合计行锚点(§00,静态存在于 index.html footer)

| 选择器 | 用途 |
|--------|------|
| `[data-ov-pin]` | 合计输入 token |
| `[data-ov-pout]` | 合计输出 token |
| `[data-ov-ptot]` | 合计总 token |
| `[data-ov-req]` | 合计请求数 |
| `[data-ov-succ]` | 合计成功率 |

总览行(`#ov-body` 内)每行结构:`.ov-row`(可加 `.live`)含 6 个 `<span>`(模型名/输入/输出/合计/请求/成功率)。由 `renderOverview` 拼字符串,重写时改为平台 `<table>` 行即可,无固定 id 依赖。

## 3. 通道卡片锚点(`buildSkeleton` 动态生成,每模型一张 `.ch`)

卡片根:`section.ch`,`dataset.model = m.name`。JS 用 `.ch[data-model="..."]`(经 `CSS.escape`)定位。卡内锚点(全部 `card.querySelector`):

| 选择器 | 读/写 | 用途 |
|--------|-------|------|
| `[data-state]` | 写 text + class(`state live`/`state idle`) | 运行中/未运行 |
| `[data-hero]` | toggle class `live` | 高亮容器 |
| `[data-tps]` | 写 | Token/秒(60s 平均,前端算) |
| `[data-inflight]` | 写 | 在途数 |
| `[data-inflight-wrap]` | toggle class `zero` | 在途为 0 的样式 |
| `[data-p50]/[data-p95]/[data-p99]` | 写 | 延迟分位(秒) |
| `[data-pin]/[data-pout]` | 写 | 输入/输出 token |
| `[data-req]` | 写 | 请求数 |
| `[data-succ]` | 写 innerHTML | 成功率 + 失败数小字 |
| `[data-streamn]` | 写 | 流式请求数 |
| `[data-errs]` | 写 innerHTML | 错误 pill 列表(按 ERROR_LABEL 中文化) |
| `canvas`(卡内首个)/`#spark-<slug>` | drawSpark | 吞吐 sparkline |
| `[data-tune-w]` | 读写 value/disabled | Workers 调档输入 |
| `[data-tune-q]` | 读写 value/disabled | QPS 调档输入 |
| `[data-act="apply"]` | 读写 disabled/textContent | 应用调档,`dataset.model` |
| `[data-tune-warn]` | 显隐 + innerHTML | 高负载二次确认条,`dataset.armed` |
| `[data-tune-toast]` | 显隐 + text + class fade | 调档成功提示 |
| `[data-act="start"]` | disabled | 单模型启动 |
| `[data-act="stop"]` | disabled | 单模型停止 |
| `[data-warn-cancel]/[data-warn-confirm]` | 事件委托 | 高负载确认条按钮 |
| 卡片 `dataset.cfgW/cfgQ` | 读写 | 记录当前 workers/qps 以判断 dirty |

## 4. 事件绑定

- `#root` 上 `button[data-act]` 逐个绑 click(start/stop,PATCH apply 除外)。
- `#root` 上 `[data-tune-w]/[data-tune-q]` input 事件:实时算 dirty 控制 apply 按钮。
- `#root` 事件委托:`[data-act="apply"]`、`[data-warn-cancel]`、`[data-warn-confirm]`。
- `#bulk-start`/`#bulk-stop` click。
- `window` resize:防抖后 `refresh` 重绘 sparkline。

## 5. 后端 API 实际调用(★ 修正:共 10 个,提案原写 9 个)

| 方法 路径 | 调用处 | 提案是否列全 |
|-----------|--------|--------------|
| GET `/api/config` | refresh | ✅ |
| GET `/api/groups` | refresh | ✅ |
| GET `/api/metrics` | refresh | ✅ |
| GET `/api/timeseries?model=` | refresh(逐模型并行) | ✅ |
| POST `/api/groups/start` | 单模型启动 | ✅ |
| POST `/api/groups/stop` | 单模型停止 | ✅ |
| POST `/api/groups/start-all` | 全部启动 | ✅ |
| POST `/api/groups/stop-all` | 全部停止 | ✅ |
| GET `/api/recent` | Recent handler 已实现,console.js 未调用(死端点) | ✅ |
| **PATCH `/api/models/{model}`** | **applyTune 单模型调档** | ❌ 原提案遗漏 |

> **核实结论(已读 feature.go / handler.go / runner.go / scheduler.go):**
> - `PATCH /api/models/{model}` **既未在 `feature.go` 注册,`handler.go` 也无对应实现** → 当前调档点「应用」必然 404,**功能本就是坏的**。用户已定:补齐后端修好它。
> - 调档后端可行性:`Scheduler` 提供 `Start(ctx,model,client)`/`Stop(name)`,group 持有 `model config.Model`(含 Workers/QPS)。调档 = 改 `r.cfg.Models[i]` 的 Workers/QPS,若在运行则先 `Stop` 再 `Start`。scheduler 无需改,只需 handler 组合现有能力 + cfg 写锁保护并发。前端期望的 `res.restarted` 字段可由"调档时是否处于运行态"给出。
> - `GET /api/recent` 的 `Recent` handler **已实现**:`r.st.Recent(50, model)` 返回 `{requests:[...]}`,持久层读取,重启后历史仍在,支持按 model 过滤。用户已定:前端把它用起来(仪表盘加「最近请求」区)。

## 5b. `/api/recent` 返回结构(已读 store.go 定死)

`handler.Recent` → `writeJSON(200, {"requests": []store.Request})`。`store.Request` 全字段:

| Go 字段 | 类型 | 含义 |
|---------|------|------|
| ID | int64 | 请求自增 id(排序用,DESC) |
| RunID | string | 所属 run(每次进程启动一个新 run) |
| Model | string | 模型名 |
| Category | string | 题库类目 |
| TemplateID | string | 题目模板 id |
| Stream | bool | 是否流式 |
| StatusCode | int | HTTP 状态码 |
| Success | bool | 是否成功 |
| ErrorKind | string | 错误分类(对应 ERROR_LABEL 中文化 key) |
| ErrorMsg | string | 错误详情 |
| LatencyMs | int64 | 延迟(毫秒) |
| PromptTokens | int64 | 输入 token |
| CompletionTokens | int64 | 输出 token |
| CacheReadTokens | int64 | 缓存读 token |
| CacheCreationTokens | int64 | 缓存创建 token |
| ReasoningTokens | int64 | 推理 token |
| TotalTokens | int64 | 合计 token |
| UsageEstimated | bool | usage 是否为估算 |
| CreatedAt | int64 | 创建时间(毫秒时间戳) |

> **★ JSON key 陷阱(已核实)**:`store.Request` **无 json tag**,`encoding/json` 直接序列化,输出 key 为 **Go 大驼峰原名**(`ID`/`Model`/`StatusCode`/`LatencyMs`/`CreatedAt`…),不是 snake_case。前端接入必须按大写 key 取值。为与 benchmark 其余 API(全 snake_case,如 config/metrics 手拼 map)风格统一、避免前端认知割裂,**决策:后端给 `store.Request` 补 json tag(snake_case),让 `/api/recent` 输出与其余端点一致**;此改动仅影响序列化 key,不动表结构与 store 逻辑(`InsertBatch`/`Recent`/`IterateRun` 用位置绑定,不受 tag 影响)。

**「最近请求」展示区选定列**(仪表盘表格,取对运维有意义的子集,其余字段备用):

`时间(CreatedAt 格式化)` · `模型` · `类目` · `流式` · `状态码` · `结果(Success/ErrorKind 中文化)` · `延迟(LatencyMs→秒)` · `输入 / 输出 / 合计 Token`

- 缓存/推理 token、TemplateID、RunID、ErrorMsg 默认不占主列(ErrorMsg 可作行 title/hover,cache/reasoning 可后续按需加列)。
- 结果列:Success 显示成功徽章;失败显示 ErrorKind 中文(复用 `ERROR_LABEL`)+ StatusCode。

## 6. 重写要点

- 单模型「调档(Workers/QPS + 高负载二次确认)」是提案初稿遗漏的完整功能子系统,重写必须保留,并把 `data-tune-warn` 内联确认条改走 `OpsUI.confirm`。
- 错误 banner(`#err-banner` / showError / clearError)整体由 `OpsUI.toast` 取代。
- 前端算 tps(60s 窗口)、延迟分位格式化、错误中文化(ERROR_LABEL)、数值格式化(fmt/pct/ms/sec)均为数据侧逻辑,保留。
- sparkline 配色(现 `#d6ff5b` 荧光绿 + glow)改平台 `--accent` 蓝系 + 去 glow。
