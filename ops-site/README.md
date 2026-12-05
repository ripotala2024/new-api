# ops-site — new-api Ops 子站后端 + 前端

> **⚠️ 约束**：本项目遵循 `CLAUDE.md` 铁律，所有 AI 对话必须先读取项目顶层 `CLAUDE.md` 并严格执行。

---

## Quick Start

ops-site 是 Go 服务和 React/Tailwind SPA 的组合。Go 服务提供 API、鉴权、RBAC、任务调度和静态资源，SPA 由 Go embed 提供。SPA 的外层框架与公共组件沿用分析站（analytics-site）的视觉与写法：Tailwind `@theme` token、手写组件、内联 SVG 图标，不引入 UI 组件库或路由库。已迁移的功能页在 SPA 内原生渲染（`web/src/features/`，注册在 `web/src/app/pages.tsx`），其旧地址 `/f/<id>/` 由 `shell.RedirectToApp` 重定向到 `/app/#<路径>`；未迁移的旧 vanilla Feature 页面继续通过 SPA iframe 兼容承载。

本地开发依赖：

- Go
- Node.js 24 或兼容版本
- Python 3 + [psutil](https://pypi.org/project/psutil/)（`pip install psutil`）

```bash
# 安装并构建 Web SPA
cd ops-site/web
npm ci
npm run build

# 构建 Go 二进制（会使用 internal/shell/server/static/app 下的 embed 产物）
cd ..
go build -o bin/ops-site ./cmd/ops-site

# 启动开发环境
python ops-dev.py up ops
```

主站联调和跨平台启停仍可使用 `ops-dev.py` 与 `ops-dev.sh`。运行期 PID 与日志落在 `ops-site/.ops-dev/`（已 gitignore）。

---

## Build

生产构建由 Vite 的两个入口同时产出 SPA（`web/dist/index.html` 与 `web/dist/assets/`）和旧 Feature 页面共享的样式层（`web/dist/tailwind.css`，入口 `web/src/legacy-styles.ts`）。两者分开，SPA 改版不改变旧页面外观；旧页样式层只从旧页面源码生成工具类，重复构建结果一致。随后把产物复制到 Go embed 静态目录，最后编译单二进制：

```bash
./scripts/build.sh
```

构建过程会执行 `scripts/check_tailwind_layer.sh`，确认现有 Feature 页面都加载共享 Tailwind 样式层。输出：`bin/ops-site`（Linux amd64）。最终运行镜像只包含 Go 二进制和运行依赖，不包含 Node.js。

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

### 前端

```
web/
  src/app/          — SPA 外层框架：侧栏、顶栏、hash 路由、原生页面注册表、旧页 iframe 承载
  src/components/   — 公共组件（与分析站同款）：按钮、面板、表格、弹窗、确认框、toast、图标
  src/lib/          — 请求层（401 跳登录）、页面数据加载 hook
  src/features/     — 已迁移为原生 React 的功能页
  src/styles/app.css — SPA 样式与分析站 token
  src/styles.css、legacy.css、benchmark.css — 旧 Feature 页面共享样式层源码
  dist/             — Node 构建产物
dingtalk-miniapp/
                    — 原生钉钉小程序与 ding CLI 配置
internal/shell/server/static/app/
                    — Go embed 使用的 SPA 静态资源
internal/shell/server/static/tailwind.css
                    — Feature 页面共享的 Tailwind 产物
internal/feature/*/ui/
                    — 业务 DOM 与脚本，样式统一由 Tailwind 源码生成
```

---

## 运管监控与性能压测配置

- 渠道余额监控：今日/近 7 个自然日/本月的消耗按日聚合，精确消耗（包括 0）优先，缺失日期以本地余额降幅补齐；RPA 直抓字段仍逐列最高优先。累计消耗不从短窗口反推。
- 报错监控与延迟预警：在错误监控合并页各自的 TAB 配置 `retention_days`（默认 7 天，可设 1–365 天）。服务启动及每小时清理本地过期明细，清除没有有效明细的事件和告警收敛状态；保留跨期事件并重算统计。扣费异常与源站数据库不受影响。升级前如需保存旧历史，请先备份对应 SQLite。
- 性能压测：`assets/config.yaml` 只用于首次初始化。后续全局默认值、模型与保留期在页面维护，持久化到 `data/benchmark.db`。单模型参数可继承或覆盖全局默认值；修改正在运行的模型会停止旧 worker 后热重启，不丢本进程聚合指标。未运行模型不会自动启动。HTTP 监听地址和数据库路径属于外壳，不作为压测运行参数在线修改。
- SK 管理：独立压测凭证优先级为单模型加密 SK → 全局加密 SK → `OPS_BENCH_SK`。API 省略 `sk` 表示保留，显式空字符串表示清除并回落，GET 只返回配置状态。配置和密钥的数据库备份应与 `OPS_SECRET_KEY` 一并妥善管理；只有可信运维人员应持有 benchmark 写权限，因为该权限可以指定压测请求目的地。旧版本曾把 APIKey 写入运行快照，升级迁移会移除 SQLite 中已知快照字段；既有备份、历史磁盘页和旧错误日志并非自动擦除，建议轮换旧压测 SK 并按安全规范处理旧备份。
- 错误详情请求链路：业务站与主站在 `HasAnalytics()` 为真时分别请求其分析站 `GET /api/log/`，沿用管理员 SK/UID，禁止重定向与失败回落。分析站必须已启用日志兼容接口、配置对应源站鉴权及覆盖范围，返回的是脱敏兼容详情。尚未配置分析站的站点仍走原站。errmon/latmon 后台时间窗轮询保持原样。

## DingTalk Miniapp

原生小程序位于 `dingtalk-miniapp/`，与 Web 端复用 ops-site API、RBAC 和站点权限。先安装官方 CLI，再通过项目脚本执行开发和发布：

```bash
npm install -g dingtalk-design-cli
cd ops-site/dingtalk-miniapp
cp .env.example .env
npm run dev
npm run lint
npm run preview
npm run upload
```

标准发布动作见 `.claude/skills/ops-site-dingtalk-publish/`。持久化配置使用 `.env`，CLI 要求的 JSON 元数据和运行时 `app.js` 由脚本临时生成并清理。小程序由 `dd.getAuthCode` 获取企业免登码，服务端验证身份并创建待审批申请，管理员在「系统与运维 → 钉钉应用管理」在线配置 AppKey/AppSecret、审批账号绑定和管理会话密钥。应用凭据与独立签名密钥使用现有 `OPS_SECRET_KEY` 域隔离派生密钥加密保存于 `data/dingtalk.db`，生产无需配置账号映射环境变量。首次建库可选导入历史应用凭据，历史映射只作为审批建议；旧小程序会话签名环境变量不再使用。请一起备份数据库与加密主密钥。钉钉后台配置与撤权界面属于 Web SPA，部署须经过正常 Docker 构建或先重建 Web 静态产物；直接编译 Go 而不更新前端产物无法显示新页面。

---

## Architecture

完整架构文档见：

- **PRD**：`/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/docs/bmad/ops-site/product-brief.md`
- **Architecture**：`/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/docs/bmad/ops-site/architecture.md`
- **Briefs**：`/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/docs/bmad/ops-site/briefs/`
- **视觉 mockups**：`ops-site/docs/superpowers/specs/mockups/`（新架构各 feature 页视觉真值；旧 `prototypes/` 已于 P4 清理）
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

本地表 DDL 由各 feature 的 `Feature.Migrations() []string` 返回，按命名空间分库（`Deps.LocalDB(ns)`）。
`cmd/ops-site/serve.go` 的 `featureMigrations()` 汇总各 ns 的 DDL，`localstore` 在该 ns 首次开库时幂等执行（不回滚、不改既有 baseline）。
新增表/列：在对应 feature 的 `Migrations()` 返回值中追加 DDL 字符串即可，无独立 `.sql` 文件、无顶层 `migrations/` 目录。

### 主站 schema 漂移触发后的处置

当看到 `[schema-drift] table=... kind=... field=...` 行：

1. 判断是 ops-site 落后还是主站打穿：检查近期主站 PR 是否有 `model/<table>.go` 字段变更或迁移
2. 如主站升级合理 → 走 D7 主站升级灰度流程，ops-site 同步更新 reflect golden（`go test ./internal/schemaassert/ -update`）后重新部署
3. 如疑似主站误改 → 通报主站团队回滚

> 漂移行数过多时 stdout 仅打前 50 条，全量在 `/tmp/ops-site-schema-drift-<UTC>.txt`。
> 阈值可通过 `OPS_SITE_SCHEMA_ASSERT_DIFF_PAGE_SIZE` env 调整。

---

## 渠道元数据对比（Story 1.4）

### 功能概述

渠道详情页面提供系统侧（主站数据库）与上游侧（探活获取的元数据）的双栏对比视图，帮助运维人员快速发现配置差异。

### API 端点

```
GET /api/channels/:id/detail
```

**响应示例**：

```json
{
  "success": true,
  "data": {
    "system": {
      "id": 42,
      "name": "OpenAI GPT-4",
      "type": 1,
      "base_url": "https://api.openai.com/v1",
      "models": ["gpt-4", "gpt-3.5-turbo"],
      "group": "default",
      "priority": 10,
      "weight": 100
    },
    "upstream": {
      "models": ["gpt-4", "gpt-3.5-turbo", "gpt-4-turbo"],
      "region": "us-east-1",
      "rate_limit": {
        "rpm": 60,
        "tpm": 10000,
        "concurrent": 5
      }
    },
    "last_probe_ts": "2026-06-04T14:30:00Z"
  }
}
```

### 前端路由

```
/channel/:id
```

### 差异类型

- **equal**: 系统侧与上游侧值相同（绿色）
- **conflict**: 值不一致（红色 + 警告图标）
- **system-only**: 仅系统侧有值（黄色 badge）
- **upstream-only**: 仅上游侧有值（黄色 badge）
- **unavailable**: 上游未返回该字段（灰色 + tooltip）

### 模型列表分类

- **共有模型**: 双侧都存在（默认折叠，超过 10 个支持展开/收起）
- **系统侧独有**: 主站配置了但上游不支持（黄色标记）
- **上游侧独有**: 上游支持但主站未配置（黄色标记）

### 测试

```bash
# 后端单元测试
cd ops-site && go test ./internal/handler/channel_detail/...

# E2E 测试
cd ops-site && go test ./internal/handler/channel_detail -v -run TestE2E
```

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
