# ops-site CHANGELOG

本文件记录 ops-site 子站的行为变更。格式参考 Keep a Changelog，版本对应 benchmark 式重构阶段。

## [Unreleased] — benchmark 式主站工具集重构（P0-P4，2026-06-16）

### Changed
- 架构由「单主站 React SPA + 12 表大库 + 重基建」重构为「轻量 Go 外壳 + 自包含功能页」：独立 module、`net/http.ServeMux`、vanilla 内嵌 UI、零前端构建链。
- 鉴权由「委托主站登录」改为外壳统一 `.env`（admin/password → HMAC 签名 cookie），与主站 session 解耦。
- 主站寻址由单一 URL 改为 `stations.yaml` 多 station 注册表，按 `?station=` 切目标主站（不跨站合并）。
- 主站调用统一经 `Deps.Upstream(stationID)`（模板化 SQL + adminREST）；周期任务改 `Feature.Jobs()` interval-only 调度。
- 渠道降级由「主动探活」改为「读主站错误日志驱动」+ 自动禁用 + 钉钉通知 + 人工恢复。
- 告警由 SMTP 改为钉钉 webhook 共享组件。
- 本地存储按功能命名空间分库（`balance` / `logdegrade` / `dashboard`），不再用 12 表单库；各库 DDL 由对应 `Feature.Migrations()` 内联返回、首次开库幂等执行。

### Removed
- 删除 `internal/_legacy/`（P0 迁移对照用的旧单体源码）。
- 删除废弃前端 `web/`（React 19 + Rsbuild SPA）。
- 删除 token 令牌管理、主动探活 probe、审计页、cron 任务状态页等功能。
- 删除 `internal/secret`（secret store / AES）、`internal/audit`（auditor）、`internal/schemaassert`（大库已废，断言失对象）等横切包。
- 删除顶层 `migrations/`（指向已不存在的 `internal/repo/opsdb/migrations/` 的悬空索引；迁移机制已改为 `Feature.Migrations()` 内联 DDL）。
- 删除 `prototypes/`（旧视觉原型，含 gen1.py 深色早期迭代）；新架构视觉真值统一为 `docs/superpowers/specs/mockups/`。

### Fixed
- 告警测试页 webhook 无法在线配置 + 加签 BOT 测不通：①UI 原本无 webhook 输入框，只能靠 `.env` 静态配置；现支持 webhook + 加签 Secret 在线临时 override（不持久化），并新增 `/api/webhook-hint` 带出 env 默认（打码）。②`notify.Webhook` 不支持加签，启用「加签」安全设置的 BOT 调用返回 `310000 签名不匹配`；新增 `NewWebhookWithSecret`（HMAC-SHA256 拼 `timestamp`+`sign`）+ env `OPS_DINGTALK_SECRET`。override URL 限定 `https://oapi.dingtalk.com` 域防 SSRF。
- sqltpl 模板管理 client 补 `New-Api-User` header：自建 `templateAdminClient` 漏设该头导致主站 `/api/sql/templates` 返回 401、SQL 模板管理页整页不可用。
- 渠道页错误数模板缺失时降级而非整页 502：`channels_list_all`（核心列表）与 `report.error_count_by_channel`（辅助错误数）合并查询时，辅助查询失败不再阻断列表返回；改为错误数归零 + 响应头 `X-Ops-Degraded=error_count` 供前端提示。

### Security
- SK 权限收敛：常规 station SK 仅需「读日志 + 管渠道」，移除 relay/真实调用权限，压缩令牌爆炸半径。
- modeltest 零持久化：临时 url+sk 测完即丢，不入库任何凭据。

### Preserved
- `new-api` / `QuantumNous` 品牌标识、go module 路径 `github.com/QuantumNous/new-api/ops-site` 按根 CLAUDE.md Rule 5 原样保留。
