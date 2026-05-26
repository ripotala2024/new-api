# Changelog

## [Unreleased]

### Added
- 新增管理 SQL 模板执行接口（`POST /api/sql/exec`、`/api/sql/templates/*`、`/api/sql/exec_logs`）
  - 命名 SQL 模板 + 命名参数 (`@name`) + GORM `sql.Named()`，三库（SQLite/MySQL/PostgreSQL）兼容
  - 模板存数据库（`sql_templates`），内存缓存，Redis pub/sub 热更新，无 Redis 时 60s 兜底 reload
  - 全局 IP 白名单（system option `SqlExecGlobalAllowedIPs`） + 模板级 IP 白名单
  - 模板级最低角色（默认 admin=10，可设 root=100）
  - SQL 静态校验：首关键字白名单 + DDL/DCL/文件 IO 黑名单 + 多语句 + 注释拒绝
  - 独立审计表 `sql_exec_logs`，敏感参数自动脱敏，默认保留 90 天（`SqlExecLogRetentionDays`）
  - 默认 `SqlExecEnabled=false` fail-closed，新部署需 root 主动开启
  - 首发预置 7 条模板（5 报表 query + 2 维护 exec）
