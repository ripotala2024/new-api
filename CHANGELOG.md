# Changelog

## [Unreleased]

### Added (Story 7.1)
- 90 天滚动归档 cron `archive_rotate`：每月 1 日 00:00 UTC 触发，把 5 张历史表
  （`probe_history` / `error_aggregation` / `balance_history` / `alert_history` /
  `cron_run_history`）90 天前数据滚到 `ops-site-archive-YYYYMM.db`，主库随之清理。
- `audit_log` / `secret_store` 永不归档（C5 强约束）。
- 幂等保证：`INSERT OR IGNORE` + 5 表 `id` 主键去重，崩溃后下月重跑安全。
- 新增 `OPS_SITE_ARCHIVE_DAYS` 配置（默认 90）。
- 新增 `internal/repo/opsdb/migrations/archive_schema.go` 共享 schema 常量，
  与 baseline.sql 一致性由 archive_schema_test.go 锁定。

### Added
- 新增 `benchmark/` 独立子模块：OpenAI Chat Completions 兼容后端的 token 压测工具
  - 多模型并行 worker pool + 单模型 QPS 限速 + UI 启停
  - 真实大 prompt（内置 article/qa/code/dialog 题库 + 语料填充到目标 token 数）
  - 兼容流式（SSE）与非流式，自动捕获 `usage` 字段（含 cache/reasoning tokens）
  - 实时指标：成功率、p50/p95/p99 延迟（tdigest）、token 累计、错误分类、5 分钟时序
  - SQLite (WAL) 持久化 + 批量入库 + 按天清理
  - 单文件嵌入式 Web UI，`benchmark run --auto-start` 一键开跑
- 提供 `benchmark/benchmark.sh` 启停脚本（start/stop/restart/status/logs/build），自动 build + 后台运行 + 健康检查 + 端口冲突自检
- 配置文件 `benchmark/config.yaml` 跟随仓库提交，`benchmark run --config` 支持指向其他路径覆盖默认
  - 独立 `cobra` CLI（`./benchmark/cmd/benchmark`），与主进程完全解耦
- 新增管理 SQL 模板执行接口（`POST /api/sql/exec`、`/api/sql/templates/*`、`/api/sql/exec_logs`）
  - 命名 SQL 模板 + 命名参数 (`@name`) + GORM `sql.Named()`，三库（SQLite/MySQL/PostgreSQL）兼容
  - 模板存数据库（`sql_templates`），内存缓存，Redis pub/sub 热更新，无 Redis 时 60s 兜底 reload
  - 全局 IP 白名单（system option `SqlExecGlobalAllowedIPs`） + 模板级 IP 白名单
  - 模板级最低角色（默认 admin=10，可设 root=100）
  - SQL 静态校验：首关键字白名单 + DDL/DCL/文件 IO 黑名单 + 多语句 + 注释拒绝
  - 独立审计表 `sql_exec_logs`，敏感参数自动脱敏，默认保留 90 天（`SqlExecLogRetentionDays`）
  - 默认 `SqlExecEnabled=false` fail-closed，新部署需 root 主动开启
  - 首发预置 7 条模板（5 报表 query + 2 维护 exec）
