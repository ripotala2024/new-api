# ops-site — new-api Ops 子站后端 + 前端

> **⚠️ 约束**：本项目遵循 `CLAUDE.md` 铁律，所有 AI 对话必须先读取项目顶层 `CLAUDE.md` 并严格执行。

---

## Quick Start

### 本地前端开发

```bash
cd frontend
bun install
bun run dev   # http://localhost:5173
```

### 本地后端开发

```bash
cd backend
go mod download
go run cmd/server/main.go   # 默认监听 :8080
```

前端开发服务器会自动代理 `/api` 请求到 `http://localhost:8080`（见 `frontend/vite.config.ts`）。

---

## Build

生产构建（单二进制 + 内嵌前端静态资源）：

```bash
./scripts/build.sh
```

输出：`bin/ops-site`（Linux amd64）

部署：

```bash
bin/ops-site --port 8080
```

---

## Project Layout

### 后端（五层架构）

```
backend/
  cmd/server/        — 主程序入口
  internal/
    controller/      — HTTP 处理器（Gin handler）
    service/         — 业务逻辑层
    model/           — 数据模型（GORM）
    dto/             — 请求/响应结构体
    middleware/      — 中间件（Auth、CORS、日志等）
  pkg/               — 可复用工具包
```

### 前端（React + TypeScript）

```
frontend/src/
  pages/             — 页面组件（路由对应）
  components/        — 可复用 UI 组件
  services/          — API 调用封装
  store/             — 状态管理（Zustand）
  types/             — TypeScript 类型定义
  i18n/              — 国际化配置（i18next）
```

---

## Architecture

完整架构文档见：

- **PRD**：`/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/docs/bmad/ops-site/product-brief.md`
- **Architecture**：`/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/docs/bmad/ops-site/architecture.md`
- **Briefs**：`/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/docs/bmad/ops-site/briefs/`
- **原型 HTML**：`/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/docs/bmad/ops-site/prototypes/`
- **铁律**（`CLAUDE.md` 集成点）：`/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/CLAUDE.md`

---

## W0 PoC 验证（Story 0.3）

### 冒烟测试

```bash
# 前置条件：
#   1. ops-site 服务已启动（默认 http://localhost:3001）
#   2. main station 已启动并配置 OPS_SITE_MAIN_STATION_URL
#   3. 设置环境变量 ADMIN_TOKEN（从 .env 的 OPS_SITE_ADMIN_TOKEN_BOOTSTRAP）

export ADMIN_TOKEN=your_mainstation_admin_token_here
./scripts/w0-smoke-test.sh
```

冒烟脚本覆盖：
- `bootstrap-sql-templates` 输出验证（6 个只读模板）
- `GET /api/sql-templates` 路由 + 认证
- `POST /api/sql-exec` 执行 `list_channels` 模板
- `GET /healthz/schema-assert` 验证 schemaassert 集成

### SqlExec 客户端配置

```bash
# .env 配置项（Story 0.3 新增）
OPS_SITE_SQLEXEC_MAX_CONCURRENCY=4    # 并发上限（NFR-1）
OPS_SITE_SQLEXEC_TIMEOUT_MS=5000      # 单次执行超时
```

### 支持的只读模板

| ID | 描述 | 参数 |
|----|------|------|
| `list_channels` | 查询 channels 表 | `limit` (默认 100) |
| `list_users` | 查询 users 表 | `limit` (默认 100) |
| `list_tokens` | 查询 tokens 表 | `limit` (默认 100) |
| `list_redemptions` | 查询 redemptions 表 | `limit` (默认 100) |
| `get_channel_by_id` | 按 ID 查单条 channel | `id` (必填) |
| `get_user_by_id` | 按 ID 查单条 user | `id` (必填) |

查看全部模板：`./bin/ops-site bootstrap-sql-templates | jq`

---

## 自有库与 schema 断言（Story 0.2）

### 启动期 4 行日志

ops-site 启动期会按顺序打 4 行（dev 模式样例）：

```
[ops-site] config loaded (mode=dev, port=3001)
[ops-site] opsdb opened (path=./data/ops-site.db, applied=1)
[ops-site] [schema-assert] skipped: sql_executor not yet available (story 0.3)
[ops-site] router ready
[ops-site] listening on :3001
```

prod 模式下 `executor==nil` 直接 fail-fast（避免 Story 0.3 没接入就上生产）。

### 自有 SQLite 12 张表

`OPS_SITE_DB_PATH`（默认 `./data/ops-site.db`）下 12 张表 + `schema_migrations` 元表。
12 张表清单见 `docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#Data-Architecture`。

### 添加新迁移

在 `internal/repo/opsdb/migrations/` 下新增 `<UTC-timestamp>_<purpose>.sql`，文件名升序自动执行；不回滚不修改既有 baseline。
顶层 `ops-site/migrations/` 仅是索引（go:embed 边界要求真实文件位于声明所在 Go 包目录或子目录内）。

### 主站 schema 漂移触发后的处置

当看到 `[schema-drift] table=... kind=... field=...` 行：

1. 判断是 ops-site 落后还是主站打穿：检查近期主站 PR 是否有 `model/<table>.go` 字段变更或迁移
2. 如主站升级合理 → 走 D7 主站升级灰度流程，ops-site 同步更新 reflect golden（`go test ./internal/schemaassert/ -update`）后重新部署
3. 如疑似主站误改 → 通报主站团队回滚

> 漂移行数过多时 stdout 仅打前 50 条，全量在 `/tmp/ops-site-schema-drift-<UTC>.txt`。
> 阈值可通过 `OPS_SITE_SCHEMA_ASSERT_DIFF_PAGE_SIZE` env 调整。

---

## Probe Cron

ops-site 每分钟对全部 enabled 渠道执行探活，替代主站的探活负载。

### 配置

- `OPS_SITE_PROBE_CONCURRENCY`: 并发探测数，默认 32
- `OPS_SITE_PROBE_INTERVAL`: cron 表达式，默认 `*/1 * * * *` (每分钟)

### 关闭主站探活

在主站配置中设置：

```bash
SYSTEM_PROBE_CHANNEL_ENABLED=false
```

这样主站不再执行探活，由 ops-site 统一负责。

### 查看探活历史

```sql
-- 最近 10 次探活记录
SELECT channel_id, endpoint, http_status, duration_ms, ts 
FROM probe_history 
ORDER BY ts DESC 
LIMIT 10;

-- 各渠道成功率统计
SELECT 
  channel_id,
  COUNT(*) as total,
  SUM(CASE WHEN http_status >= 200 AND http_status < 300 THEN 1 ELSE 0 END) as success,
  ROUND(100.0 * SUM(CASE WHEN http_status >= 200 AND http_status < 300 THEN 1 ELSE 0 END) / COUNT(*), 2) as success_rate
FROM probe_history
GROUP BY channel_id;
```

### 数据保留

probe_history 表遵循 90 天滚动归档策略（Story 7.1 实施）。

---

**License**: 遵循 new-api 主项目许可证（MIT）。
