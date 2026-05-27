# Benchmark Token 压测应用 设计文档

- **状态**：Draft
- **日期**：2026-05-27
- **作者**：sirius + Claude
- **路径**：`benchmark/`（主仓库子目录，共享 go.mod）
- **背景**：需要一个独立的小应用，用于对接入 new-api 的指定模型进行持续高强度的 token 消耗压测，单次请求 ≥10K token，支持多线程并行、内嵌统计页面、SQLite 持久化。

---

## 1. 目标与非目标

### 1.1 目标

- 持续不断地向指定模型发送请求，每次请求消耗 ≥10K token
- 题库具备多类别（文章 / 小说 / 论文 / 代码 / 翻译），通过模板 + 占位符随机生成多样化 prompt
- 支持多模型并行压测，每模型独立 worker pool 与 QPS 限速
- 支持流式 / 非流式两种调用模式
- 提供 SQLite 持久化（请求级别明细 + 启动级 run 元数据）
- 提供内嵌 HTTP 统计页面：实时总览 + 实时折线图 + 错误聚合 + 最近请求详情
- 提供手动停止能力（Ctrl+C / Web 页 Stop 按钮）

### 1.2 非目标（YAGNI）

- 不做自动停止条件（durations / max-tokens / max-requests）
- 不做多协议适配（仅 OpenAI 兼容协议 `/v1/chat/completions`）
- 不做请求重试（错误率本身是核心观测指标，掩盖会失真）
- 不做动态弹性 worker 数（按错误率自动加减）
- 不做多进程隔离架构
- 不做独立 Docker 镜像（短期）

---

## 2. 范围与放置

`benchmark/` 作为主仓库的子目录、**与主项目共享 go.mod**：
- 复用 `common/`、`logger/`、依赖图（gin、gorm、glebarez/sqlite、tiktoken-go、x/time/rate 等）
- `go build ./benchmark/cmd/benchmark` 即出二进制
- 仅在未来需要单独发版镜像时再切独立 module（YAGNI）

JSON 调用一律走 `common/json.go` 包装函数（遵循项目 Rule 1）。

---

## 3. 总体架构

### 3.1 组件协作

```
┌──────────────┐     ┌──────────────────────────────┐
│  config.yaml │ ──▶ │  Scheduler (1 goroutine)     │
│   .env       │     │  - 按 model 拉起 worker pool │
└──────────────┘     │  - 监听 ctx.Done() 优雅退出  │
                     └──────────┬───────────────────┘
                                │ 启动
       ┌────────────────────────┼─────────────────────────┐
       ▼                        ▼                         ▼
  Worker pool A             Worker pool B             ...
  (model_a × Na)           (model_b × Nb)
       │                        │
       │ 抽题 → 渲染 → 限速 → HTTP → 解析 usage
       │                        │
       └─────────────┬──────────┘
                     ▼ result chan (buffered)
            ┌────────────────────────┐
            │ Recorder (1 goroutine) │
            │  - 串行写 SQLite       │
            │  - 更新内存聚合        │
            │  - 1s 滴答推时序桶     │
            └──────────┬─────────────┘
                       │
                       ▼
            ┌────────────────────────┐
            │ HTTP server (gin)      │
            │  GET /api/stats        │
            │  GET /api/recent       │
            │  GET /api/errors       │
            │  GET /api/timeseries   │
            │  POST /api/stop        │
            │  /  (静态 index.html)  │
            └────────────────────────┘
```

### 3.2 关键并发设计

- **Recorder 单 goroutine 串行写**：避免 SQLite 锁竞争；启用 WAL + `synchronous=NORMAL` + `busy_timeout=3000`
- **批量提交**：每 50 条或 200ms tick，二选一先到 → `COMMIT`；吞吐对比逐条 `INSERT` 提升约 10×
- **HTTP 读路径不查 SQLite**：`/api/stats`、`/api/timeseries` 直接读内存聚合快照（`atomic.Value` 双 buffer），P99 < 10ms；只有 `/api/recent` 与历史查询走 SQLite
- **取消传播**：根 ctx → 每模型 ctx → 每 worker ctx；SIGINT 与 `POST /api/stop` 都 cancel 根 ctx
- **限速**：每模型一个 `rate.NewLimiter(rate.Limit(qps), 1)`；`qps=0` 表示不限速、不挂 limiter
- **HTTP 客户端复用**：每模型一个 `http.Client`（`MaxIdleConnsPerHost=workers*2`、`IdleConnTimeout=90s`），全 worker 共享

---

## 4. 目录结构

```
benchmark/
├── README.md                      # 中文使用说明
├── cmd/
│   └── benchmark/main.go          # CLI 入口（cobra）
├── internal/
│   ├── config/                    # YAML + .env 加载与校验
│   ├── prompts/                   # YAML 模板加载、占位符渲染、token 长度填充
│   ├── client/                    # OpenAI HTTP 客户端（流/非流 + usage 解析）
│   ├── scheduler/                 # 每模型 worker 组生命周期
│   ├── worker/                    # 单 worker 循环逻辑
│   ├── ratelimit/                 # x/time/rate 封装
│   ├── recorder/                  # 单 goroutine 写 SQLite + 内存聚合
│   ├── store/                     # SQLite schema/migrations/查询
│   ├── metrics/                   # 聚合指标结构（含分位数估算 t-digest + 时序 ring buffer）
│   └── server/                    # gin 静态页 + JSON API
├── prompts/                       # 题库 YAML（外部可编辑）
│   ├── article.yaml
│   ├── novel.yaml
│   ├── paper.yaml
│   ├── code.yaml
│   └── translate.yaml
├── corpus/                        # 占位符语料（用来堆 prompt 长度）
│   └── chunks.txt
├── web/                           # 内嵌静态页（go:embed）
│   ├── index.html
│   ├── app.js                     # 原生 JS + fetch + Chart.js
│   ├── style.css
│   └── vendor/
│       └── chart.umd.min.js       # 离线内嵌
├── config.example.yaml            # 配置范本
├── .env.example                   # API key 范本
└── data/                          # 运行时生成（SQLite 文件）
    └── .gitignore
```

---

## 5. CLI 用法

```bash
# 启动（同一个二进制起 worker + HTTP 页）
benchmark run --config ./config.yaml [--http-addr :8765]

# 仅查看历史（不启动 worker，只起 HTTP 页读历史 SQLite）
benchmark view --db ./data/bench.sqlite [--http-addr :8765]

# 模板自检（lint）
benchmark prompts lint
```

`Ctrl+C` 触发优雅退出（详见 §10）。Web 页有 `Stop` 按钮等价于 `POST /api/stop`。

---

## 6. 配置

### 6.1 config.yaml

```yaml
http:
  addr: ":8765"

# 全局默认（每个 model 可覆盖）
defaults:
  base_url: "http://localhost:3000/v1"   # API key 走 .env
  timeout: "120s"
  stream: false
  prompt_target_tokens: 8000             # prompt 渲染后目标 token 长度
  max_tokens: 8000                       # 输出上限
  temperature: 0.7
  categories: ["article", "novel", "paper"]   # 抽题类别

# 多模型并行（每模型独立 worker 组）
models:
  - name: "gpt-4o-mini"
    workers: 4
    qps: 2.0          # 0 = 不限速
  - name: "claude-3-5-sonnet"
    workers: 2
    qps: 1.0
    stream: true                # 覆盖默认
    prompt_target_tokens: 12000

storage:
  sqlite_path: "./data/bench.sqlite"
  retain_days: 7      # 启动时清理超过 N 天的请求记录
```

### 6.2 .env

```
BENCHMARK_API_KEY=sk-xxxx
# 可选：每模型不同 key（key 名规范化：大写 + 非字母数字转 _）
BENCHMARK_API_KEY_GPT_4O_MINI=sk-yyyy
```

API key 解析顺序：`BENCHMARK_API_KEY_<规范化>` → `BENCHMARK_API_KEY` → 启动失败退出。

### 6.3 校验

启动期校验：
- `models` 至少 1 个、`workers` ≥ 1、`prompt_target_tokens` ≥ 1000、`max_tokens` ≥ 100
- 每模型解析得到 API key
- `categories` 在 `prompts/` 中均有对应 YAML 文件
- 模板 lint 通过（变量声明完备、模板可渲染）

---

## 7. 题库与 Prompt 渲染

### 7.1 YAML 题库格式

```yaml
# prompts/novel.yaml
category: novel
description: 长篇小说续写
templates:
  - id: novel-continue-01
    system: "你是一位资深小说家，擅长{{.style}}。"
    user: |
      请基于以下设定续写一段不少于 {{.target_words}} 字的小说：

      【世界观】{{.worldview}}
      【主角】{{.protagonist}}
      【冲突】{{.conflict}}

      【参考素材】
      {{.context_filler}}

      请直接输出小说正文。
    variables:
      style: ["科幻", "奇幻", "悬疑", "历史", "都市"]
      target_words: ["3000", "5000", "8000"]
      worldview: ["近未来火星殖民地", "蒸汽朋克伦敦", "明朝锦衣卫体系"]
      protagonist: ["..."]
      conflict: ["..."]
```

### 7.2 占位符与堆量

- 普通占位符（`{{.style}}` 等）：从 `variables` 数组随机抽
- 特殊占位符 `{{.context_filler}}`：从 `corpus/chunks.txt` 随机拼接段落，**直到整个 prompt 渲染后估算 token 数 ≥ `prompt_target_tokens`** 才停止
- token 估算使用 `tiktoken-go/tokenizer`（cl100k_base 编码近似）；估算误差容忍 <5%

### 7.3 初始化与 Lint

- 首次运行 `benchmark run` 时若 `prompts/` 为空，自动写入内置 5 类范例（article/novel/paper/code/translate）+ `corpus/chunks.txt` 默认语料
- `benchmark prompts lint` 校验：YAML 解析、模板渲染、所有声明变量被使用、目标 token 长度可达

---

## 8. 数据存储

### 8.1 SQLite Schema

```sql
CREATE TABLE IF NOT EXISTS requests (
    id                    INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id                TEXT NOT NULL,
    model                 TEXT NOT NULL,
    category              TEXT NOT NULL,
    template_id           TEXT NOT NULL,
    stream                INTEGER NOT NULL,        -- 0/1
    status_code           INTEGER NOT NULL,        -- HTTP code；客户端错误用 -1
    success               INTEGER NOT NULL,        -- 0/1
    error_kind            TEXT,                    -- ok/timeout/rate_limit/auth/4xx/5xx/network/parse/unknown
    error_msg             TEXT,                    -- 截断到 500 字符
    latency_ms            INTEGER NOT NULL,
    prompt_tokens         INTEGER NOT NULL DEFAULT 0,
    completion_tokens     INTEGER NOT NULL DEFAULT 0,
    cache_read_tokens     INTEGER NOT NULL DEFAULT 0,
    cache_creation_tokens INTEGER NOT NULL DEFAULT 0,
    reasoning_tokens      INTEGER NOT NULL DEFAULT 0,
    total_tokens          INTEGER NOT NULL DEFAULT 0,
    usage_estimated       INTEGER NOT NULL DEFAULT 0,
    created_at            INTEGER NOT NULL          -- unix milli
);
CREATE INDEX IF NOT EXISTS idx_req_run_created ON requests(run_id, created_at);
CREATE INDEX IF NOT EXISTS idx_req_model       ON requests(model, created_at);
CREATE INDEX IF NOT EXISTS idx_req_error_kind  ON requests(error_kind) WHERE error_kind IS NOT NULL;

CREATE TABLE IF NOT EXISTS runs (
    run_id        TEXT PRIMARY KEY,
    started_at    INTEGER NOT NULL,
    stopped_at    INTEGER,
    config_json   TEXT NOT NULL                    -- 启动配置快照（脱敏 api_key）
);
```

启动时执行：
```sql
PRAGMA journal_mode=WAL;
PRAGMA synchronous=NORMAL;
PRAGMA busy_timeout=3000;
```

`retain_days` 启动时执行 `DELETE FROM requests WHERE created_at < ?`；不自动 `VACUUM`（重操作，提供 `benchmark prune` 子命令手动触发）。

### 8.2 错误归类（error_kind）

| kind | 触发条件 |
|------|------|
| `ok` | success=1 |
| `timeout` | `context.DeadlineExceeded` 或 `net.Error.Timeout()` |
| `rate_limit` | HTTP 429 |
| `auth` | HTTP 401/403 |
| `4xx` | 其他 4xx |
| `5xx` | 5xx |
| `network` | 连接错误 / 重置 / DNS 失败 |
| `parse` | 响应 JSON / SSE 解析失败 |
| `unknown` | 其他 |

---

## 9. HTTP API 与统计页

### 9.1 路由

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/stats` | 总览快照（运行状态、分模型聚合、全局聚合、runtime 信息） |
| GET | `/api/timeseries?window=300` | 最近 N 秒每秒 token/req 桶（按模型分组） |
| GET | `/api/recent?limit=50&model=` | 最近 N 条请求详情（走 SQLite） |
| GET | `/api/errors?run_id=` | 按 error_kind 聚合 + 最近 20 条错误明细 |
| GET | `/api/runs` | 历史 run 列表 |
| POST | `/api/stop` | 触发优雅退出 |
| GET | `/healthz` | liveness |
| GET | `/` | 内嵌 index.html（go:embed） |

### 9.2 `/api/stats` 响应骨架

```json
{
  "run_id": "01HXYZ...",
  "status": "running",
  "started_at": 1716800000000,
  "uptime_seconds": 1234,
  "global": {
    "requests_total": 1000, "requests_success": 990, "requests_failed": 10,
    "error_rate": 0.01,
    "tokens": {
      "prompt": 9000000, "completion": 7500000,
      "cache_read": 200000, "cache_creation": 50000,
      "reasoning": 30000, "total": 16780000
    },
    "throughput": { "tokens_per_sec": 13600.5, "requests_per_sec": 0.81 },
    "latency_ms": { "avg": 12345, "p50": 11000, "p95": 22000, "p99": 35000 }
  },
  "by_model": {
    "gpt-4o-mini": { /* 同 global 结构 */ },
    "claude-3-5-sonnet": { /* ... */ }
  },
  "runtime": {
    "goroutines": 24, "heap_mb": 78,
    "recorder_queue_len": 12,
    "result_drop_total": 0,
    "recorder_drop_total": 0
  }
}
```

### 9.3 内存聚合

- 计数 / token 累加：`atomic.Int64`
- 延迟分位：`influxdata/tdigest`（每模型一份 + 全局一份）
- 时序桶：ring buffer 长度 300，每秒一格 → `{requests, prompt_tokens, completion_tokens, total_tokens, errors}`，按模型分组
- 快照：每 200ms `atomic.Value` 双 buffer 提交，HTTP 读快照 lock-free

### 9.4 前端（vanilla JS）

- 单页 `index.html` 区块：
  1. 顶栏：运行状态、run_id、运行时长、Stop 按钮
  2. 全局总览卡：请求数 / 错误率 / token 总量 / tokens/sec / 延迟分位
  3. 分模型卡片：每模型一个卡，同上指标
  4. 实时折线图：Chart.js，最近 5 分钟 tokens/sec 与 requests/sec（双 Y 轴）
  5. 错误聚合表：按 error_kind 聚合 + 展开看最近 20 条错误明细
  6. 最近请求表：最新 50 条（时间、模型、类别、stream、状态、token、延迟）
- 轮询：`/api/stats` 2s；`/api/timeseries` 5s；`/api/recent`、`/api/errors` 5s
- Chart.js 走 `web/vendor/chart.umd.min.js` 内嵌（离线可用）

---

## 10. 错误处理与优雅退出

### 10.1 错误处理

| 场景 | 处理 |
|------|------|
| 单次请求超时 | `error_kind=timeout`，worker 立即下一轮，不重试 |
| HTTP 429 | `error_kind=rate_limit`，worker sleep `Retry-After`（无则 5s）后继续 |
| HTTP 5xx | 计数错误，worker 直接下一轮 |
| 解析失败 | `error_kind=parse`，记录原始片段前 500 字符 |
| 启动期 API key 缺失 / 配置错误 | 退出码 1 |
| 运行期 401/403 | 计数错误并继续，不阻塞（可观测密钥失效） |
| 模板渲染失败 | 启动期 lint 拦截；运行期跳过该模板并 log warning |
| SQLite 写失败 | Recorder log + `recorder_drop_total++`，不影响 worker |
| Recorder chan 阻塞 | worker `select` 加 1s 超时，超时丢结果 + `result_drop_total++`（兜底） |

**无重试**：压测应用的核心价值是真实反映错误率，不掩盖。

### 10.2 优雅退出（SIGINT / POST /api/stop）

1. cancel 根 ctx
2. Scheduler 关闭新 worker 启动通道
3. 所有 worker 的 `limiter.Wait` 立即返回 ctx.Err；inflight 请求等待自身 timeout 自然完成（最多 `defaults.timeout`）
4. 等所有 worker goroutine 退出 → 关 `results` channel
5. Recorder 排空 results、commit 最后一批事务、写 `runs.stopped_at`
6. HTTP server `Shutdown(ctx)`（5s 超时）
7. 进程退出码 0

---

## 11. 流式 / 非流式

### 11.1 非流式

- 请求体 `stream:false`
- 响应 JSON 含 `usage`，直接采用

### 11.2 流式

- 请求体加 `"stream":true, "stream_options":{"include_usage":true}`
- 解析 SSE 增量包：每个 chunk 累计 `delta.content` 长度（仅作活性检测，不算 token）
- 捕获含 `usage` 的最后一帧作为权威 token 数
- 若上游不返回 usage：fallback 用 tiktoken 对 prompt + 累计输出本地估算，并标记 `usage_estimated=1`

---

## 12. 测试策略

### 12.1 单元测试（`go test ./benchmark/...`）

- `prompts`：模板渲染、占位符填充收敛性、token 估算误差 <5%
- `client`：`httptest.Server` 伪造 OpenAI 端点 → 流/非流的 usage 解析、SSE 半截 chunk、429/5xx/超时归类
- `recorder`：fake store → 批量提交边界（50 条 / 200ms）、内存聚合正确性、t-digest 分位估算
- `metrics`：时序桶 ring buffer 滚动、快照 lock-free 读
- `store`：内存 SQLite → schema migration、retain_days 清理

### 12.2 集成测试（`go test -tags=integration ./benchmark/...`）

- 起 `httptest.Server` 模拟上游（流式 / 非流式 / 429 / 超时混合），跑 30s 全链路
- 校验：SQLite 行数、聚合数值、HTTP `/api/stats` 输出、优雅退出收尾完整性

### 12.3 手动 smoke

- `make benchmark-smoke` target：本地 mock 上游跑 10s，校验统计页可访问、数值非 0、Ctrl+C 干净退出

---

## 13. 依赖

| 包 | 用途 | 已存在 |
|----|------|--------|
| `github.com/spf13/cobra` | CLI 框架 | ✅ |
| `gopkg.in/yaml.v3` | YAML 加载 | ✅ |
| `github.com/joho/godotenv` | .env 加载 | ❌ 待加 |
| `github.com/google/uuid` | run_id | ✅ |
| `github.com/gin-gonic/gin` | HTTP server | ✅ |
| `github.com/glebarez/sqlite` | 纯 Go SQLite | ✅ |
| `gorm.io/gorm` | ORM | ✅ |
| `golang.org/x/time/rate` | 限速器 | ✅ |
| `github.com/tiktoken-go/tokenizer` | token 估算 | ✅ |
| `github.com/influxdata/tdigest` | 分位估算 | ❌ 待加 |

新增依赖仅 2 个（`godotenv`、`tdigest`），其他全部复用主仓库。

---

## 14. 编码规范

遵循项目 CLAUDE.md：

- JSON 调用走 `common/json.go` 包装函数（Rule 1）
- 函数 ≤50 行，文件 ≤500 行，嵌套 ≤3，圈复杂度 ≤10
- 注释只写 _why_，不写 _what_
- 测试覆盖业务逻辑与边界条件，不只是「拿到返回值」
- 中文注释为主；CHANGELOG 同步行为变更
- 不得删除/修改主仓库中受保护的项目标识（Rule 5）

---

## 15. 开放问题与后续

- t-digest 包选型：`influxdata/tdigest` 优先，备选自实现轻量版本（约 200 行）
- Chart.js 离线内嵌的版本与体积：v4.x UMD 约 200KB，可接受
- 是否需要导出 CSV / JSONL：暂不实现，`/api/recent` 已经够用，需要时再加 `benchmark export`
- 多模型混合（同一 worker 抽不同模型）：当前选择「每模型独立组」，混合模式后续如有需求再加

---

## 16. 验收标准

- 启动后能并行压测 ≥ 2 个模型，单次请求 token ≥10K
- 统计页 2s 内可见首批数据，5 分钟折线图持续滚动
- Ctrl+C 后 SQLite 收尾完整，`runs.stopped_at` 已写、无丢失记录
- 流式与非流式两种模式 token 数据均正确（误差 <5%）
- 错误注入（mock 上游 429/5xx/超时）能在 `/api/errors` 正确分类聚合
- `go test ./benchmark/...` 全绿，集成测试通过
- 主仓库 `make` 不受影响
