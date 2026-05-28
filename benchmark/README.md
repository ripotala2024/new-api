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
# 1. 准备 .env（4 个内置模型共享同一个 SK）
cp benchmark/.env.example benchmark/.env
# 编辑 benchmark/.env 填入 BENCHMARK_API_KEY=sk-xxx

# 2. 用脚本启停（自动 build / 后台运行 / pid+log 落 benchmark/data/）
./benchmark/benchmark.sh start          # 后台起服务，UI: http://localhost:8765
./benchmark/benchmark.sh status         # 进程 + /api/config 健康检查
./benchmark/benchmark.sh logs           # tail -f 日志
./benchmark/benchmark.sh stop           # SIGTERM 优雅停，5s 兜底 SIGKILL
./benchmark/benchmark.sh restart        # = stop && start

# 想启动后立刻自动开跑所有模型：
BENCH_AUTOSTART=1 ./benchmark/benchmark.sh start
# 或：./benchmark/benchmark.sh start --auto-start
```

脚本环境变量（可选覆盖）：

| 变量 | 默认值 | 作用 |
| --- | --- | --- |
| `BENCH_BIN` | `./benchmark/bin/benchmark` | 二进制路径 |
| `BENCH_ENV` | `./benchmark/.env` | .env 路径 |
| `BENCH_CFG` | `./benchmark/config.yaml` | config.yaml 路径 |
| `BENCH_PORT` | `8765` | 端口（status/端口冲突探测用） |
| `BENCH_PID_FILE` | `./benchmark/data/benchmark.pid` | pid 文件 |
| `BENCH_LOG_FILE` | `./benchmark/data/benchmark.log` | 日志文件 |
| `BENCH_AUTOSTART` | `0` | 设 `1` 时 start 等价加 `--auto-start` |

不想用脚本时也可以直接跑：

```bash
go build -o ./benchmark/bin/benchmark ./benchmark/cmd/benchmark
BENCHMARK_API_KEY=sk-xxx ./benchmark/bin/benchmark run --config ./benchmark/config.yaml
```

UI 上点「启动」开始压测，「停止」立即停止该模型的所有 worker。

## Docker 部署（服务器侧推荐）

仓库内已自带 `benchmark/Dockerfile` + `benchmark/docker-compose.yml`，与主项目 docker-compose 解耦，独立部署。

```bash
# 1. clone 完整仓库到服务器（Dockerfile 需要 go.mod 在仓库 root）
git clone <repo-url>
cd <repo>/benchmark

# 2. 准备 .env
cp .env.docker.example .env
# 编辑 .env：填入 BENCHMARK_API_KEY=sk-xxx

# 3. 构建并启动
docker compose up -d --build

# 4. 查看
docker compose logs -f             # 跟日志
curl -s localhost:8765/api/health  # 健康检查
# 浏览器打开 http://<server>:8765 → 点「启动」开跑

# 5. 关停
docker compose down                # 保留数据卷
docker compose down -v             # 连数据一起删
```

镜像规格：

| 项 | 值 |
| --- | --- |
| 基础镜像 | `golang:1.22-alpine`（构建）→ `alpine:3.20`（运行） |
| CGO | 关（`glebarez/go-sqlite` 是纯 Go SQLite 驱动） |
| 体积 | ~30MB（runtime）|
| 端口 | 8765（宿主机端口可用 `BENCH_HOST_PORT` 覆盖） |
| 持久化 | named volume `lm-benchmark-data` → `/app/data`（SQLite + WAL） |
| 用户 | `bench` 非 root |
| 健康检查 | `wget /api/health`，30s 一次 |
| 时区 | `Asia/Shanghai`（可通过 `TZ` env 覆盖） |

常见操作：

```bash
# 自动启动所有模型组（避免手动点 UI）：编辑 docker-compose.yml 把 command 行打开
# 或临时跑一次：
docker compose run --rm benchmark run \
    --config /app/config.yaml \
    --prompts /app/prompts \
    --corpus /app/corpus/chunks.txt \
    --auto-start

# 自定义模型清单 / base_url：在 benchmark/ 下放一份 config.yaml，
# 打开 docker-compose.yml 里的 ./config.yaml:/app/config.yaml:ro 挂载即可

# 拉历史 SQLite 出来看
docker cp lm-benchmark:/app/data/bench.sqlite ./bench.sqlite
```

> 备注：`docker-compose.yml` 的 `build.context` 设为 `..`，是因为 Go module root 在仓库根目录，
> 编译需要看到 `go.mod`/`go.sum`。BuildKit 通过 `Dockerfile.dockerignore` 把主项目无关目录排除掉，
> 上下文体积可控。

### UI 调档持久化（Docker 用户）

UI 上改 Workers / QPS 会写回 `/app/config.yaml`。默认部署里这个文件是镜像内基线（容器重建即丢失）。
要让调档跨重启保留，把宿主 `config.yaml` 挂成可写：

```yaml
# docker-compose.yml
services:
  benchmark:
    volumes:
      - bench-data:/app/data
      - ./config.yaml:/app/config.yaml      # 注意：不要加 :ro
```

挂成 `:ro` 时 PATCH 会返回 500 `persist config: ... read-only file system`，这是预期行为。

## 内置配置

`benchmark/config.yaml` 是真实生效的配置文件，跟随仓库提交。
默认包含 4 个固定模型，全部共用 `BENCHMARK_API_KEY`：

| name | workers | qps | stream | prompt_target_tokens |
| --- | ---: | ---: | :---: | ---: |
| `glm-5.1` | 4 | 2.0 | ✓ | 8000 |
| `kimi-k2.6` | 4 | 2.0 | ✓ | 8000 |
| `deepseek-v4-pro` | 4 | 2.0 | ✓ | 8000 |
| `MiniMax-M2.5` | 4 | 2.0 | ✓ | 8000 |

defaults：`base_url=http://localhost:3000/v1`，timeout=120s，max_tokens=8000，
categories 覆盖全部 7 类题库（article / novel / paper / code / translate / qa / dialog）。

直接编辑 `benchmark/config.yaml` 即可改 base_url / 模型清单 / 并发等；
不想动跟随仓库版可以另存为 `benchmark/config.local.yaml`（已 gitignore），
启动时通过 `BENCH_CFG=./benchmark/config.local.yaml ./benchmark/benchmark.sh start` 切换。

## 命令行

```bash
# 启动压测服务（API + UI）
benchmark run [flags]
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
