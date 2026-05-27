# benchmark — Token 压测小应用

对接 new-api（或任何 OpenAI Chat Completions 兼容后端）的多模型，持续发起高负载请求并实时聚合 token、延迟、错误指标。
独立的 Go 二进制 + 单文件 Web UI，与主 new-api 进程零耦合。

## 特性

- 多模型并行：每个模型独立 worker 池 + QPS 限速 + 启停。
- 真实大 prompt：从内置题库（article / novel / paper / code / translate / qa / dialog）随机抽题，并用语料填充到目标 token 数（默认 1.5k+，单次可推到 10k）。
- 兼容流式与非流式：`stream: true` 走 SSE，自动解析 `data:` 帧；非流式直接拿 `usage`。
- 指标完整：成功率、p50/p95/p99 延迟、prompt/completion/total tokens、按错误类型计数、最近 5 分钟时序。
- 持久化：SQLite（WAL 模式）批量入库；按天数自动清理。
- 单页前端：内嵌到二进制，无需前端构建。

## 快速开始

```bash
# 1. 编译
go build -o benchmark ./benchmark/cmd/benchmark

# 2. 准备配置
cp benchmark/config.example.yaml benchmark/config.yaml
cp benchmark/.env.example benchmark/.env
# 编辑 benchmark/.env 填入 BENCHMARK_API_KEY=sk-xxx

# 3. 启动
./benchmark run --config ./benchmark/config.yaml
# 浏览器打开 http://localhost:8765
```

UI 上点「启动」开始压测，「停止」立即停止该模型的所有 worker。

## 配置要点

```yaml
http:
  addr: ":8765"          # UI + API 监听
defaults:                # 模型缺省，可被 model 段覆盖
  base_url: "http://localhost:3000/v1"
  timeout: "120s"
  prompt_target_tokens: 8000
  max_tokens: 8000
  categories: ["article", "qa", "code", "dialog"]
models:
  - name: "gpt-4o-mini"
    workers: 4           # 并发数
    qps: 2.0             # 单模型 QPS 上限，0 表示不限速
  - name: "claude-3-5-sonnet"
    workers: 2
    stream: true         # 走 SSE，usage 仍由后端在 done 帧给出
    prompt_target_tokens: 12000
storage:
  sqlite_path: "./benchmark/data/bench.sqlite"
  retain_days: 7         # 自动清理 N 天前的请求记录
```

API key 解析顺序：
1. `BENCHMARK_API_KEY_<UPPER_NAME>`（特殊字符替换为 `_`）
2. `BENCHMARK_API_KEY`

## 命令行

```bash
# 启动压测服务（API + UI）
benchmark run [flags]
  --config string       配置文件路径 (default "./benchmark/config.yaml")
  --env string          .env 路径 (default "./benchmark/.env")
  --prompts string      题库目录 (default "./benchmark/prompts")
  --corpus string       上下文填充语料 (default "./benchmark/corpus/chunks.txt")
  --auto-start          启动后自动开跑所有模型

# 只读模式：查看历史 SQLite（/api/recent + UI 历史视图，禁止 start/stop）
benchmark view [flags]
  --db string           SQLite 路径 (default "./benchmark/data/bench.sqlite")
  --http-addr string    HTTP 监听地址 (default ":8765")

# 校验题库：加载 + 渲染所有 category，输出每条模板 token 估值
benchmark prompts lint [flags]
  --dir string          题库目录 (default "./benchmark/prompts")
  --corpus string       语料文件 (default "./benchmark/corpus/chunks.txt")
  --fill-tokens int     context_filler 目标 token 数 (default 5000)

# 版本号
benchmark version
```

仓库 root 的 `Makefile` 提供快捷入口：

| target | 作用 |
| --- | --- |
| `make benchmark-build` | 编译到 `./bin/benchmark` |
| `make benchmark-test` | 运行 benchmark 子模块全部单测 |
| `make benchmark-it` | 运行 build tag `integration` 集成测试（mock OpenAI 端到端） |
| `make benchmark-lint` | 编译并执行 `prompts lint`，校验所有题库 |

## HTTP API

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/health` | 健康检查 |
| GET | `/api/config` | 当前模型清单 |
| GET | `/api/groups` | 正在运行的 worker group |
| POST | `/api/groups/start` | `{"model":"..."}` 启动一个模型组 |
| POST | `/api/groups/stop` | `{"model":"..."}` 停止一个模型组 |
| GET | `/api/metrics` | 全模型实时指标 + recorder 队列状态 |
| GET | `/api/timeseries?model=` | 最近 5 分钟每秒 token / 请求数 |
| GET | `/api/recent?model=` | 最近 50 条请求（可不带 model 看全部） |

## 题库扩展

`benchmark/prompts/*.yaml` 每个文件 = 一个 category，含若干 templates。
模板使用 Go `text/template` 语法，特殊变量 `{{.context_filler}}` 在运行时被语料填充到目标 token 数。

```yaml
category: my-cat
templates:
  - id: my-tpl
    system: "你是 {{.role}}。"
    user: |
      {{.question}}
      参考：{{.context_filler}}
    variables:
      role: ["A", "B"]
      question: ["X?", "Y?"]
```

## 数据落地

SQLite（WAL）单库；表结构见 `benchmark/internal/store/store.go`。
适合 7 日内的明细分析；要做长期趋势可用 `sqlite3 bench.sqlite "select ..."` 自取。

## 设计文档

详细设计：`docs/superpowers/specs/2026-05-27-benchmark-token-stress-design.md`
