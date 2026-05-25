# 设计文档：管理 SQL 模板执行接口（Admin SQL Template Executor）

| 字段 | 值 |
|---|---|
| 文档日期 | 2026-05-25 |
| 状态 | Approved（待实施计划） |
| 适用项目 | new-api（QuantumNous） |
| 关联 CLAUDE.md 规则 | Rule 1（JSON 包装）、Rule 2（三库兼容）、Rule 5（保护标识）、Rule 6（请求 DTO 零值）|

---

## 1. 一句话定位

**管理员通过 IP 白名单，用预置/热更新的"命名 SQL 模板 + 命名参数"对数据库执行查询和受控写操作的运维接口。**

不接受调用方裸 SQL；所有可执行的 SQL 由 root 提前在数据库中登记为命名模板，调用方只能按"模板名 + 参数"调用。模板支持热更新（多实例广播失效），调用受 IP 白名单 + 角色 + 模板级 ACL 三层管控，全程审计。

---

## 2. 背景与动机

### 2.1 真实痛点

- 现有 REST 已覆盖 token/dept/channel/log 等大多数后台 CRUD（`GET/POST/PUT/DELETE /api/token/*` 等）。
- 但**报表类查询**（按用户/部门/模型聚合消费、token 使用率分布、错误日志检索）需要灵活拼 SQL，REST 没有这个能力。
- 部分**维护类写操作**（批量清理过期日志、压缩 quota_data、批量禁用过期兑换码）也走不到现有 REST。
- 直连数据库（psql/mysql cli）有运维门槛、无审计、无 IP 限制，且容易误改 token 表导致 Redis 缓存脏（详见 `model/token.go:516` 的 `InvalidateUserTokensCache`）。

### 2.2 不做的事（明确范围）

- ❌ 不接受调用方裸 SQL（伪命题：放行 UPDATE 后白名单 SQL 关不上）。
- ❌ 不做 token/dept/channel 的 exec 模板（这些走现有 REST，避免绕过 Redis 缓存失效）。
- ❌ 不做动态表名/列名插值（防注入 + 真要时可拆多个模板）。
- ❌ 不做跨库查询、读副本路由。
- ❌ 不做模板版本历史（更新即覆盖；要追溯查审计日志）。
- ❌ 不做前端管理 UI（首期 root 用 REST 或 psql 维护模板）。
- ❌ 不做真加密（base64 已够绕 WAF 关键字匹配；不引入 KMS / key 轮换）。

---

## 3. 核心设计决策（已锁定）

| # | 决策点 | 选择 | 备注 |
|---|---|---|---|
| 1 | 接口形态 | 命名查询 + 命名命令 | 不接受裸 SQL |
| 2 | 模板存储 | 数据库表 + 内存缓存 + Redis pub/sub 广播 | 多实例热更新 |
| 3 | 参数绑定 | 命名占位符 `@name` + GORM `sql.Named()` | 三库 driver 自动转义 |
| 4 | 操作分类 | `db_op` ∈ {`query`, `exec`} | 二分通道 |
| 5 | SQL 静态校验 | 首关键字白名单 + 关键字黑名单 + 多语句拒绝 + 注释拒绝 | DDL/DCL/文件操作永远禁 |
| 6 | 调用 IP 白名单 | 全局 + 模板级双层；模板级为空时继承全局 | CIDR 列表 |
| 7 | 调用方鉴权 | `middleware.AdminAuth()` + 用户 access token | 复用现有，不带 Bearer 前缀 |
| 8 | 模板最低角色 | 模板级 `min_role`，默认 `RoleAdminUser` (10) | 高危模板可标 RootUser (100) |
| 9 | 模板管理权限 | `RootAuth()` only | 写模板等于权限放大器 |
| 10 | 审计日志 | 独立表 `sql_exec_logs`，敏感参数脱敏 | 失败也记 |
| 11 | 首发模板范围 | 报表（5 条）+ 无缓存的 exec（3 条）| 不动 token/dept |
| 12 | 数据库兼容 | SQLite / MySQL ≥ 5.7.8 / PostgreSQL ≥ 9.6 全兼容 | CLAUDE.md Rule 2 |
| 13 | WAF 绕过 | 模板管理接口 `sql_text` 字段 base64 编码（`sql_text_b64`）| 不是加密，仅绕关键字匹配 |
| 14 | 总开关 | system option `SqlExecEnabled`，默认 `false` | fail-closed |

---

## 4. 总体架构

```
┌─────────────────────────────────────────────────────────────────────────┐
│  调用方（运维脚本/管理员）                                                │
│  Authorization: <admin-access-token>                                    │
│  POST /api/sql/exec                                                     │
│  { "name": "report.consume_by_user_top_n", "params": {"days":7,"n":20}}│
└──────────────────────────┬──────────────────────────────────────────────┘
                           │
                  ┌────────▼─────────┐
                  │ Gin 路由层         │
                  │ /api/sql/*         │
                  └────────┬─────────┘
                           │
        ┌──────────────────┼──────────────────┐
        ▼                  ▼                  ▼
┌──────────────┐  ┌─────────────────┐  ┌──────────────────┐
│ AdminAuth    │  │ 全局 IP 白名单    │  │ CriticalRateLimit│
│ (现有)        │  │  中间件           │  │ (现有)            │
└──────┬───────┘  └────────┬────────┘  └────────┬─────────┘
       └───────────────────┼────────────────────┘
                           ▼
              ┌────────────────────────────┐
              │ Controller: ExecuteSQL      │
              │  1. 解析 name + params      │
              │  2. 查模板（带内存缓存）     │
              │  3. 模板级 IP / role 二次校验│
              │  4. 参数 schema 强类型校验   │
              │  5. SQL 静态校验            │
              │  6. 走 query / exec 路径    │
              │  7. 写审计日志              │
              │  8. 返回结果                │
              └──────────────┬──────────────┘
                             │
        ┌────────────────────┼────────────────────┐
        ▼                    ▼                    ▼
┌──────────────┐  ┌──────────────────┐  ┌──────────────────┐
│ 模板缓存       │  │ GORM DB           │  │ sql_exec_logs    │
│ ─ 内存 Map    │  │  ─ db.Raw/Scan    │  │  ─ 异步写表       │
│ ─ Redis Sub   │  │  ─ db.Exec        │  │  ─ 同步打 SysLog │
└──────┬───────┘  └──────────────────┘  └──────────────────┘
       │ pub/sub 失效广播
       ▼
┌─────────────────────────────────────┐
│ 模板管理接口 (RootAuth)              │
│  POST/PUT/DELETE /api/sql/templates │
└─────────────────────────────────────┘
```

**模块拆分**：

| 模块 | 路径 | 职责 |
|---|---|---|
| Controller | `controller/sql_exec.go` | HTTP 入口、参数解析、错误返回 |
| 模板服务 | `service/sql_template.go` | CRUD、缓存、广播、查询 |
| SQL 校验器 | `pkg/sqltpl/validator.go` | 关键字 / 多语句 / 注释扫描 |
| 参数绑定器 | `pkg/sqltpl/binder.go` | schema 校验 + sql.Named 转换 + 脱敏 |
| 模型 | `model/sql_template.go`、`model/sql_exec_log.go` | GORM 模型定义 + 三库迁移 |
| Migration | `model/sql_template_seed.go` | 首发预置模板 `FirstOrCreate` |
| 路由 | `router/api-router.go`（增量） | 注册 `/api/sql/*` |
| 中间件 | `middleware/sql_ip_whitelist.go` | 全局 IP 白名单中间件 |
| 测试 | 各模块 `*_test.go` + `controller/sql_exec_test.go`（集成）| 三库矩阵 |

---

## 5. 数据模型

### 5.1 表 `sql_templates` — SQL 模板（热更新源）

| 列 | 类型 | 含义 | 备注 |
|---|---|---|---|
| `id` | int PK | GORM 自增 | 三库由 GORM 适配 |
| `name` | varchar(128) UNIQUE | 模板名（如 `report.consume_by_user_top_n`）| 调用方按 name 引用 |
| `db_op` | varchar(8) | `query` 或 `exec` | 决定走 Raw.Scan 还是 Exec |
| `sql_text` | text | 明文 SQL（含 `@name` 占位符）| 入库前从 base64 解码 |
| `params_schema` | text | JSON：参数声明列表 | 见下方结构 |
| `description` | varchar(512) | 文字说明 | 用于审计可读性 |
| `min_role` | int | 调用最低角色，默认 10 | 见 `common.RoleAdminUser/RoleRootUser` |
| `allowed_ips` | text | JSON：CIDR 列表 | `null`/`[]` ⇒ 继承全局 |
| `enabled` | bool | 启用开关 | 禁用即时生效 |
| `max_rows` | int | query 的最大返回行数，默认 1000 | exec 不用 |
| `timeout_ms` | int | SQL 超时毫秒，默认 5000 | `context.WithTimeout` |
| `created_by` | int | 创建者 user_id | |
| `updated_by` | int | 最近修改者 | |
| `created_at` / `updated_at` | bigint（毫秒）| 与项目其他表保持一致 | 项目惯例：用 unix ms 而非 timestamp |

**`params_schema` JSON 结构**：
```json
[
  {"name": "days", "type": "int", "required": true, "min": 1, "max": 365},
  {"name": "n", "type": "int", "required": false, "default": 20, "max": 1000},
  {"name": "user_id", "type": "int", "required": true, "sensitive": false},
  {"name": "new_key", "type": "string", "required": true, "sensitive": true, "max_length": 64}
]
```

**支持类型**：`int`、`int64`、`float`、`string`、`bool`、`timestamp`（ISO8601 → time.Time）。
**`sensitive: true`** 字段在审计日志中替换为 `"***"`。

**索引**：
- `name` 唯一索引（已 UNIQUE）
- `enabled` 普通索引（高频过滤）

### 5.2 表 `sql_exec_logs` — 审计日志

| 列 | 类型 | 含义 |
|---|---|---|
| `id` | bigint PK | |
| `template_name` | varchar(128) index | 调用的模板名（不外键，模板可被删）|
| `db_op` | varchar(8) | 冗余存一份，方便查询 |
| `params_json` | text | 已脱敏的参数 JSON |
| `executor_user_id` | int index | 调用者 |
| `executor_username` | varchar(64) | 冗余存名，方便查询 |
| `source_ip` | varchar(64) index | 来源 IP |
| `status` | varchar(16) | `success` / `forbidden` / `validation_error` / `sql_error` / `timeout` |
| `row_count` | int | query 返回行数 / exec 影响行数 |
| `error_msg` | varchar(512) | 失败原因（截断）|
| `duration_ms` | int | 耗时 |
| `created_at` | bigint index | 毫秒时间戳 |

**保留期**：默认 90 天，由独立清理任务（复用现有日志清理调度）按 `created_at` 删旧记录。

### 5.3 全局配置（`system options`）

| Key | 含义 | 默认 |
|---|---|---|
| `SqlExecEnabled` | 总开关 | `false`（默认关，开了才能用）|
| `SqlExecGlobalAllowedIPs` | 全局 IP 白名单（JSON CIDR 数组）| `[]` |
| `SqlExecMaxRowsHardLimit` | query 最大行数硬上限（覆盖模板）| `10000` |
| `SqlExecLogRetentionDays` | 审计日志保留天数 | `90` |

`system options` 是项目现有机制，复用即可（不新建表）。

---

## 6. API 协议

### 6.1 执行接口

```
POST /api/sql/exec
Authorization: <admin-access-token>
Content-Type: application/json

{
  "name": "report.consume_by_user_top_n",
  "params": {"days": 7, "n": 20}
}
```

**响应（query）**：
```json
{
  "success": true,
  "message": "",
  "data": {
    "columns": ["user_id", "username", "total_quota", "request_count"],
    "rows": [[42, "alice", 12345, 678]],
    "row_count": 1,
    "duration_ms": 23,
    "truncated": false
  }
}
```

**响应（exec）**：
```json
{
  "success": true,
  "message": "",
  "data": {
    "row_count": 8,
    "duration_ms": 45
  }
}
```

**为什么 query 用 `columns + rows[][]` 而非 `[{col:val}]`？**
- 列顺序确定，前端表格直接对齐
- 重复 key 不会被丢（如 `SELECT user_id, dept.user_id`）
- 1000 行下体积小约 30%（无重复 key 文本）

**`truncated`**：当结果行数 ≥ `min(max_rows, SqlExecMaxRowsHardLimit)` 时为 `true`，提示调用方加 `LIMIT/WHERE` 收窄。

### 6.2 模板管理接口（RootAuth）

```
GET    /api/sql/templates             列出所有（sql_text 用 base64 包装为 sql_text_b64）
GET    /api/sql/templates/:name       取单个
POST   /api/sql/templates             新增
PUT    /api/sql/templates/:name       更新（部分字段，sql_text_b64 可选）
DELETE /api/sql/templates/:name       删除
POST   /api/sql/templates/:name/test  干跑：解析参数 + 静态校验 + EXPLAIN，不执行
```

**新增/更新请求体示例**：
```json
{
  "name": "report.consume_by_user_top_n",
  "db_op": "query",
  "sql_text_b64": "U0VMRUNUIHVzZXJfaWQsIFNVTShxdW90YSkgRlJPTSBsb2dzIFdIRVJFIC4uLg==",
  "params_schema": [
    {"name": "days", "type": "int", "required": true, "min": 1, "max": 365},
    {"name": "n", "type": "int", "required": false, "default": 20, "max": 1000}
  ],
  "description": "最近 N 天消费 Top N 用户",
  "min_role": 10,
  "allowed_ips": ["10.0.0.0/8"],
  "enabled": true,
  "max_rows": 1000,
  "timeout_ms": 5000
}
```

**列表/取单个响应**：
- `sql_text_b64`：base64 编码的 SQL（绕 WAF）
- 其他字段原样返回

**`/test` 接口的价值**：root 改完模板可立即 dry-run 一遍，避免上线才发现写错。`EXPLAIN` 在三库都支持，前缀加上即可。

### 6.3 审计日志查询接口

```
GET /api/sql/logs?template_name=&user_id=&status=&start=&end=&page=&size=
```

`AdminAuth()` 即可访问。复用现有日志页过滤模式。

### 6.4 错误码

| code | HTTP | 含义 |
|---|---|---|
| `feature_disabled` | 403 | 总开关 `SqlExecEnabled=false` |
| `template_not_found` | 404 | 模板不存在或 `enabled=false` |
| `ip_forbidden` | 403 | 来源 IP 不在白名单 |
| `role_forbidden` | 403 | 用户角色 < `min_role` |
| `param_invalid` | 400 | 参数 schema 校验失败 |
| `sql_static_invalid` | 500 | 模板 SQL 静态校验未过（理论上不该到这步）|
| `sql_exec_error` | 500 | DB 报错 |
| `sql_timeout` | 504 | 超过 `timeout_ms` |
| `b64_decode_error` | 400 | `sql_text_b64` 解码失败（管理接口）|

响应格式：`{ "success": false, "message": "...", "code": "ip_forbidden" }`，与项目现有 gin.H 风格一致。

---

## 7. SQL 安全闸门

### 7.1 执行前校验顺序

任何一关失败都直接拒绝，**且写审计日志**：

```
1) 总开关检查      → SqlExecEnabled=false → 403 + status=forbidden(feature_disabled)
2) 模板查找       → 不存在/disabled       → 404 + status=validation_error
3) 模板级 IP 校验 → 不在白名单            → 403 + status=forbidden(ip_forbidden)
4) 调用者角色校验 → user.role < min_role  → 403 + status=forbidden(role_forbidden)
5) 参数 schema 校验→ 类型/必填/范围/长度  → 400 + status=validation_error
6) SQL 静态校验   → 关键字/多语句/注释    → 500 + status=validation_error（双保险）
7) 超时与行数限制 → 超时/超行            → 504 / 截断 + status=timeout/success(truncated)
8) 走 GORM Raw / Exec
```

### 7.2 SQL 静态校验细节（双重保险）

**入口（模板写入时 + 模板执行时各跑一遍）**：

**首关键字白名单**：
- `db_op=query`：必须以 `SELECT` 或 `WITH` 开头（去除注释和首尾空白后，大小写不敏感）
- `db_op=exec`：必须以 `INSERT` / `UPDATE` / `DELETE` 开头

**永久关键字黑名单**（出现即拒，不区分大小写，按 token 边界匹配避免误伤同名字段）：
- DDL：`DROP`、`TRUNCATE`、`ALTER`、`CREATE`、`RENAME`
- DCL：`GRANT`、`REVOKE`
- SQLite 攻击面：`ATTACH`、`DETACH`
- 文件 IO（MySQL）：`LOAD_FILE`、`OUTFILE`、`DUMPFILE`、`INTO OUTFILE`、`INTO DUMPFILE`
- 文件 IO（PG）：`pg_read_file`、`pg_ls_dir`、`lo_import`、`lo_export`、`COPY`（PG 的 `COPY` 可写文件）

**多语句拒绝**：扫描去除字符串字面量和注释后的剩余文本，若仍出现 `;` 后还有非空白字符 ⇒ 拒绝。
（单条 SQL 末尾的 `;` 允许，被 trim 掉。）

**注释拒绝**：禁用 `/* */` 与 `--`（避免攻击者通过注释绕过黑名单）。多行 SQL 可换行实现，不需要注释。

**实现位置**：`pkg/sqltpl/validator.go`，纯函数无副作用，方便单测。

### 7.3 参数绑定与防注入

参数全部走 GORM `db.Raw(sql, args...)` + `sql.Named(name, value)`，**永远不在 Go 层做字符串拼接**。
- SQLite / MySQL / PostgreSQL 三个 driver 各自负责转义
- 即使模板 SQL 写成 `WHERE name = @name`，调用方传 `'; DROP TABLE users; --` 也只会作为字符串字面量参与查询

**关于命名占位符的三库兼容**：

GORM v2 的 `db.Raw(sql, sql.Named("k", v)...)` 在底层会重写命名占位符为各 driver 原生格式（PG 的 `$1`、MySQL/SQLite 的 `?`）。模板 SQL 中**统一使用 `@name` 形式**，由 GORM 抽象层负责改写。

实施前先用一个 spike 验证：写一个 `SELECT @x AS v` 在三库 driver 各跑一次，确认行为一致；若发现某 driver 行为异常，回退到自实现的"`@name` → `?` + 顺序参数"重写函数（在 `pkg/sqltpl/binder.go` 内做，对外仍暴露 `sql.Named` 接口）。这是实施计划阶段第一个任务。

---

## 8. 缓存与多实例广播

### 8.1 进程内缓存

- 数据结构：`map[string]*Template`，受 `sync.RWMutex` 保护
- 启动时全量加载（GORM `Find`）
- 命中模板直接读 map，无 DB 往返；执行延迟 ≈ 实际 SQL 延迟

### 8.2 失效广播

复用项目现有 Redis（go-redis），订阅一个通道：
- 通道名：`new-api:sql_templates:invalidate`
- 消息体：`{"name": "xxx", "action": "upsert"|"delete"}`

**写路径**：
```
root 改/删模板 → DB 事务 → 校验通过提交 → publish 广播
                                    ↓
                          当前节点本地刷新（按 name 重新拉一次）→ 200
```

**订阅路径**：
- 启动时 `redis.PSubscribe`
- 收消息后按 name 局部刷新（`upsert` 拉新值，`delete` 从 map 删除）
- 启动时也订阅，避免错过广播（启动时已做全量加载，不会丢数据）

### 8.3 无 Redis 模式后备

new-api 支持纯内存模式（无 Redis）。此时 publish 是 no-op。
**后备方案**：每实例每 60 秒扫描 `MAX(updated_at)`，发现变化全量 reload。即使 Redis 挂了也能保证最终一致性（最坏 60 秒延迟）。

### 8.4 失败回滚

- 事务内 SQL 静态校验失败 ⇒ 回滚，不广播
- 写 DB 成功但 publish 失败 ⇒ 记 SysLog 警告，下一次 60 秒兜底 reload 修正

---

## 9. 审计日志

### 9.1 写入路径

- **同步**：`common.SysLog` 打一行简短摘要：`[sql-exec] template=xxx user=42(alice) ip=1.2.3.4 status=success rows=20 duration=23ms`
- **异步**：`gopool.Go(func(){ db.Create(&sqlExecLog) })`，不阻塞响应

### 9.2 敏感参数脱敏

根据 `params_schema[i].sensitive`：
- 写日志前拷贝一份 params 副本
- 把 sensitive=true 的字段值替换为 `"***"`（保留长度信息也可选）
- 落表 + SysLog 都用脱敏后版本

### 9.3 失败也要写

- 参数校验失败、SQL 错误、超时——都要落 `sql_exec_logs`
- 否则攻击痕迹会丢

### 9.4 `error_msg` 截断

避免把整段 SQL 报错（可能含数据片段）写满表，最多 512 字符 + `...`。

### 9.5 清理任务

- 配置：`SqlExecLogRetentionDays`（默认 90）
- 实现：在现有日志清理调度（如有）中加一段 `DELETE FROM sql_exec_logs WHERE created_at < ?`
- 三库都用 GORM `Where(...).Delete(...)`

---

## 10. 首发预置模板（K2 锁定的 8 条）

通过 `model/sql_template_seed.go` 在 `AutoMigrate` 后执行 `FirstOrCreate`，**仅当 name 不存在时插入**（不覆盖后续手改）。

### 10.1 Query 模板（5 条）

| name | 描述 | 关键参数 |
|---|---|---|
| `report.consume_by_user_top_n` | 最近 N 天消费 Top N 用户 | days, n |
| `report.consume_by_dept_daily` | 部门每日消费走势 | days, dept_id（可选） |
| `report.consume_by_model_daily` | 模型每日消费走势 | days, model（可选 LIKE） |
| `report.token_usage_distribution` | 部门 token 使用率分布（used/total） | dept_id（可选） |
| `report.error_logs_recent` | 最近错误日志 | hours, limit |

### 10.2 Exec 模板（3 条，无缓存表）

| name | 描述 | 关键参数 |
|---|---|---|
| `maintenance.purge_old_logs` | 清理 N 天前的 `logs` | before_days |
| `maintenance.purge_old_quota_data` | 清理 N 天前的 `quota_data` | before_days |
| `redemption.batch_disable_expired` | 批量禁用已过期 redemption | （无参） |

### 10.3 三库兼容注意点

- **列名 `group` / `key`** 用 `commonGroupCol` / `commonKeyCol`（见 `model/main.go`）
- **布尔值** 用 `commonTrueVal` / `commonFalseVal`（PG 用 `true`/`false`，MySQL/SQLite 用 `1`/`0`）
- **日期 / 间隔** 用毫秒比较（`created_at >= @cutoff_ms`），cutoff 在 Go 层计算
- 禁用 `GROUP_CONCAT` / `STRING_AGG` 等单库函数，必要时用应用层聚合
- 实施计划阶段会逐条给出三库测试用 SQL

---

## 11. 模块隔离与边界

| 单元 | 职责 | 输入 | 输出 |
|---|---|---|---|
| `pkg/sqltpl/validator.go` | SQL 静态校验 | sqlText, dbOp | error |
| `pkg/sqltpl/binder.go` | 参数 schema 校验 + sql.Named 转换 + 脱敏副本 | rawParams, schema | (sqlNamed, redactedParams, error) |
| `service/sql_template.go` | 模板 CRUD + 缓存 + 广播 | name / Template / context | Template / error |
| `controller/sql_exec.go` | HTTP 入口 | gin.Context | JSON response |
| `model/sql_template.go` | GORM 模型 + 三库迁移 | — | — |
| `model/sql_exec_log.go` | 审计日志模型 + 清理 | — | — |
| `middleware/sql_ip_whitelist.go` | 全局 IP 白名单中间件 | gin.Context | abort or next |

**关键边界**：
- `pkg/sqltpl/*` 是纯函数无副作用，可独立单测，无任何 GORM/Gin 依赖
- `service/sql_template.go` 是 Redis + GORM 的协作层，可注入 mock
- `controller/sql_exec.go` 只做协议解析和错误映射，所有核心逻辑都在 service / pkg

---

## 12. 测试策略

### 12.1 单元测试（`pkg/sqltpl/*_test.go`）

- 参数 schema：每种类型 + 边界值 + 缺失必填
- SQL 静态校验：白名单首关键字、黑名单关键字、多语句、注释、字符串字面量内的关键字（不应误伤）
- IP 白名单：IPv4 / IPv6 / CIDR / 精确 IP / 空列表
- base64 编解码：合法 / 非法字符 / 空串

### 12.2 集成测试（`controller/sql_exec_test.go`）

- 三库矩阵：用 GORM 各 driver 跑同一组测试
- 端到端：合法调用 → 200 + 审计日志写入
- 越权：非 admin 调用 / IP 不白 / role 不够 / 模板 disabled
- exec 路径：影响行数返回正确
- 超时：用 `timeout_ms=1` 调一个慢 SQL，验证 504
- 行数截断：`max_rows=10` 但实际有 100 行，验证 `truncated=true`

### 12.3 多实例广播测试

- 启两个 GORM 进程（test helper）共享 SQLite 内存 + Redis
- 一个改模板，另一个验证缓存被刷新

### 12.4 不需要测的

- 现有 `middleware.AdminAuth()`（已被项目其他测试覆盖）
- GORM driver 的注入安全性（library 级，不重复测）

---

## 13. 部署与文档

### 13.1 README 增补

新增章节"管理 SQL 模板执行接口"，含：
- 启用步骤（root 设置 `SqlExecEnabled=true` 和 `SqlExecGlobalAllowedIPs`）
- 调用示例（curl）
- 模板编辑流程（base64 编码 + POST `/api/sql/templates`）

### 13.2 CHANGELOG

```
- feat(admin): 新增管理 SQL 模板执行接口（/api/sql/exec）
  - 支持命名查询/命令模板，热更新（Redis pub/sub 广播）
  - IP 白名单 + 模板级 ACL + 审计日志
  - 默认 fail-closed（SqlExecEnabled=false）
  - 首发 8 条内置模板（5 报表 + 3 维护）
```

### 13.3 数据库迁移

- 走 GORM `AutoMigrate`，三库都过
- `model/main.go` 的 `InitDB` 调用 `db.AutoMigrate(&SqlTemplate{}, &SqlExecLog{})`
- Seed 在 AutoMigrate 之后执行

### 13.4 安全默认值

- `SqlExecEnabled` 默认 `false`（新部署需 root 主动开）
- `SqlExecGlobalAllowedIPs` 默认 `[]`（即使开启了总开关，没 IP 白名单一律拒绝）
- 这是 fail-closed 策略：意外升级不会立即暴露面

---

## 14. 后续扩展点（不在本次范围）

记录便于将来评估，**本次实施不做**：

1. **前端管理 UI**：在管理员控制台加"SQL 模板"页面，可视化编辑 + 试运行
2. **模板版本历史**：保留每次修改前快照，可回滚
3. **模板分组**：按 `report.*` / `maintenance.*` 等前缀分组展示
4. **缓存失效钩子**：让 exec 模板支持 `cache_invalidate_hooks` 字段，调完打哪些 model 缓存（让 token/dept 写操作变安全）
5. **结果导出**：query 结果直接导出 CSV（适合大报表）
6. **执行配额限制**：admin 每分钟最多调 N 次（防止误用拖慢 DB）

---

## 15. 风险与权衡

| 风险 | 缓解 |
|---|---|
| Redis 挂导致广播失效 | 60 秒兜底全量 reload + 启动时全量加载 |
| Root 写错模板把库写坏 | `db_op=exec` + 黑名单 + `/test` dry-run + 审计日志可追溯 |
| 大查询拖慢主库 | `timeout_ms` + `max_rows` 双重限制；硬上限 `SqlExecMaxRowsHardLimit` |
| 审计日志表膨胀 | 90 天清理任务 |
| WAF 拦截响应（含 SQL 关键字）| 部署文档中提示运维加白 `/api/sql/*` 路径；base64 仅解决请求侧 |
| Access token 泄露 | 现有问题不变。建议运维侧做"专用低权账号 + 短 TTL access token"，不在本接口范围 |

---

## 16. 文件清单（实施时新增/修改）

**新增**：
- `pkg/sqltpl/validator.go`
- `pkg/sqltpl/validator_test.go`
- `pkg/sqltpl/binder.go`
- `pkg/sqltpl/binder_test.go`
- `model/sql_template.go`
- `model/sql_exec_log.go`
- `model/sql_template_seed.go`
- `service/sql_template.go`
- `service/sql_template_test.go`
- `controller/sql_exec.go`
- `controller/sql_exec_test.go`
- `middleware/sql_ip_whitelist.go`

**修改**：
- `router/api-router.go`（注册 `/api/sql/*` 路由）
- `model/main.go`（`AutoMigrate` 增列两个新模型 + 调 seed）
- `setting/system_setting/`（新增 `SqlExecEnabled` 等 option）
- `README.md`（新增章节）
- `CHANGELOG.md`（新增条目）

---

**END OF DESIGN DOCUMENT**
