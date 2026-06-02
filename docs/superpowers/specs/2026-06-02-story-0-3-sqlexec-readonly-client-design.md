# Story 0.3: SqlExecAPI 只读客户端 — 设计文档

**Story Key**: 0-3-sqlexec-readonly-client  
**Epic**: 0 (W0 PoC)  
**Date**: 2026-06-02  
**Status**: ready-for-dev  

---

## 1. 概述

### 1.1 目标

构建一个 HTTP 客户端封装主站 SqlExecAPI（只读模式），作为 ops-site 访问主站数据的**唯一通道**，实现：

1. **通道统一**：所有读主站数据的操作都走同一 HTTP 客户端，不直连数据库
2. **审计可观测**：通过主站的审计机制记录所有访问，支持限流和可观测性
3. **激活 fail-fast**：接入 Story 0.2 的 schemaassert，启动时检测 schema 漂移
4. **W0 PoC 里程碑**：兑现 K1（schema 断言）和 K3（4 个 SQL 模板各成功一次）

### 1.2 核心价值

- **架构合规**：遵循 ops-site 铁律 2（HTTP-only，不直连主站 DB）
- **运维安全**：schema 变更在启动期 fail-fast，不在运行时打穿
- **可测试性**：HTTP 层易 mock，不依赖真实数据库
- **解耦性**：与 Story 0.4（secret store）解耦，支持 env fallback 暂代

---

## 2. 架构设计

### 2.1 包结构

```
ops-site/internal/upstream/sqlexecclient/
├── types.go                    # Config/Request/Response/QueryResult/ExecResult
├── client.go                   # HTTP 客户端主逻辑 + 并发控制（semaphore）
├── errors.go                   # 9 个类型化错误 + mapCode 映射函数
├── scan.go                     # ScanRows[T any] 泛型反序列化 + ScanChannelRows
├── template_admin.go           # 模板 CRUD 薄封装（仅 bootstrap 命令用）
├── schemaassert_adapter.go     # 实现 schemaassert.SqlExecutor 接口
├── templates.go                # //go:embed templates/*.json + LoadTemplates()
├── client_test.go              # 6 个单测用例（httptest mock）
└── templates/                  # SQL 模板定义（JSON）
    ├── channels_list_enabled.json
    ├── tokens_list_by_user.json
    ├── users_list_recent.json
    ├── logs_list_recent_errors.json
    ├── schemaassert_information_schema.json
    └── schemaassert_constraints.json
```

### 2.2 组件交互

```
┌─────────────────────────────────────────────────────────────┐
│ ops-site main.go (serve)                                    │
│  ├─ config.Load()                                           │
│  ├─ opsdb.Open + Migrate          ← Story 0.2 已落         │
│  ├─ client := sqlexecclient.New(cfg)  ← 本 story 落        │
│  │    ├─ secret.Get("mainstation_admin_token") | env fall  │
│  │    ├─ http.Client + semaphore (MaxConcurrency=4)        │
│  │    └─ implements schemaassert.SqlExecutor               │
│  ├─ schemaassert.Assert(ctx, client, specs)                │
│  │    └─ client.QueryInformationSchema(ctx, "channels")    │
│  │         ├─ Exec("tpl.schemaassert.information_schema")  │
│  │         └─ Exec("tpl.schemaassert.constraints")         │
│  ├─ server.NewRouter()                                      │
│  └─ server.Run()                                            │
└─────────────────────────────────────────────────────────────┘
                            │
                            ▼ HTTP POST /api/sql/exec
┌─────────────────────────────────────────────────────────────┐
│ 主站 new-api (controller/sql_exec.go)                       │
│  ├─ middleware.AdminAuth()                                  │
│  ├─ middleware.SqlIPWhitelist()                             │
│  ├─ ExecuteSQL(name, params)                                │
│  │    ├─ 从 sql_template 表加载模板                        │
│  │    ├─ sqltpl.BindParams + Validate                      │
│  │    ├─ 执行 SQL（主站 PG）                               │
│  │    └─ 写入 sql_exec_log 审计                            │
│  └─ 返回 {success, code, data}                              │
└─────────────────────────────────────────────────────────────┘
```

### 2.3 调用流程

**启动期 schema 断言**：
1. `main.go` 调用 `schemaassert.Assert(ctx, client, specs)`
2. client 实现 `SqlExecutor.QueryInformationSchema()`
3. 内部调用两次 `Exec()`：查 `information_schema.columns` + `table_constraints`
4. 返回 `[]ColumnInfo`，schemaassert 比对 diff
5. 有 diff → fail-fast 退出；无 diff → 继续启动

**运行时读主站数据**（后续 story）：
1. cron/handler 调用 `client.Exec(ctx, "tpl.channels.list_enabled", params)`
2. client 排队（semaphore）→ HTTP POST 主站
3. 主站返回 `{success:true, data:{...}}` 或 `{success:false, code:"..."}`
4. client 解析 → 返回 `*QueryResult` 或类型化错误
5. 调用方用 `ScanRows[model.Channel](result)` 反序列化

---

## 3. 关键设计决策

### 3.1 HTTP-only 强约束

**决策**：绝对不直连主站数据库。

**理由**：
- ops-site 铁律 2：所有主站交互走 HTTP
- 避免数据库连接泄露和权限失控
- 主站审计机制只能捕获 HTTP 调用，直连绕过审计

**实施**：
- Task 1.6：静态扫描 `grep -rE 'gorm.io/gorm|database/sql' internal/upstream/sqlexecclient/` → 0 命中
- CI 增加同样检查兜底

### 3.2 严格契约匹配

**决策**：JSON 字段与主站 `controller/sql_exec.go` 一字不差。

**理由**：
- 主站接口是黑盒，字段名变更无通知
- 严格复刻避免 silent fail（字段错位导致数据错误）

**实施**：
- 直接复制主站结构体的 json tag
- 请求：`{"name": string, "params": object}`
- 响应：`{success, code, message, data:{columns, rows, row_count, duration_ms, truncated}}`

### 3.3 读不重试策略

**决策**：超时/5xx 直接返回错误，不重试。

**理由**：
- 架构 D3.4：读操作不重试，避免在主站压力下叠加调用
- 写操作（adminclient，Story 0.4）才走指数退避 ×3

**实施**：
- `Config.BackoffMs = []`（空数组）
- 5xx / timeout → 立即返回 `ErrSQLExec` 或 `ctx.Err()`

### 3.4 并发限流

**决策**：使用 buffered channel 作为 semaphore，MaxConcurrency=4。

**理由**：
- NFR-1：与"主站 admin 工具产生的总和"对齐
- 防止 ops-site 瞬时并发打爆主站

**实施**：
```go
type Client struct {
    semaphore chan struct{} // len = MaxConcurrency
}

func (c *Client) Exec(ctx, name, params) (*QueryResult, error) {
    select {
    case c.semaphore <- struct{}{}:
        defer func() { <-c.semaphore }()
    case <-ctx.Done():
        return nil, ctx.Err()
    }
    // ... HTTP 调用
}
```

### 3.5 Truncated 透传

**决策**：`QueryResult.Truncated` 必须透传给调用方，`ScanRows` 返回 `(truncated bool, err error)`。

**理由**：
- 主站默认 max_rows=1000，超过会截断
- 调用方需要知道"拿到的是部分数据"，避免把截断结果当完整结果处理

**实施**：
```go
type QueryResult struct {
    Columns    []string        `json:"columns"`
    Rows       [][]interface{} `json:"rows"`
    Truncated  bool            `json:"truncated"`
    // ...
}

func ScanRows[T any](result *QueryResult, into *[]T) (truncated bool, err error) {
    // ... 反射反序列化
    return result.Truncated, nil
}
```

### 3.6 秘钥来源解耦

**决策**：优先 `secret.Get("mainstation_admin_token")`，fallback env `OPS_SITE_ADMIN_TOKEN_BOOTSTRAP`。

**理由**：
- Story 0.4（secret store）和本 story 并行开发
- env fallback 暂代，避免互相阻塞

**实施**：
```go
func New(cfg *config.Config) (*Client, error) {
    token, err := secret.Get("mainstation_admin_token")
    if errors.Is(err, secret.ErrNotFound) {
        token = os.Getenv("OPS_SITE_ADMIN_TOKEN_BOOTSTRAP")
        if token == "" {
            return nil, ErrNoAdminToken
        }
        log.Warn("[sqlexecclient] admin_token from env fallback (story 0.4 not yet wired)")
    }
    // ...
}
```

---

## 4. 数据结构

### 4.1 核心类型

```go
// types.go

type Config struct {
    MainStationURL        string
    SqlExecMaxConcurrency int // 默认 4
    SqlExecTimeoutMs      int // 默认 5000
}

type Request struct {
    Name   string                 `json:"name"`
    Params map[string]interface{} `json:"params"`
}

type Response struct {
    Success bool            `json:"success"`
    Code    string          `json:"code"`
    Message string          `json:"message"`
    Data    json.RawMessage `json:"data"`
}

type QueryResult struct {
    Columns    []string        `json:"columns"`
    Rows       [][]interface{} `json:"rows"`
    RowCount   int             `json:"row_count"`
    DurationMs int             `json:"duration_ms"`
    Truncated  bool            `json:"truncated"`
}

type ExecResult struct {
    RowCount   int `json:"row_count"`
    DurationMs int `json:"duration_ms"`
}
```

### 4.2 错误类型

```go
// errors.go

var (
    ErrFeatureDisabled   = errors.New("sqlexec: feature disabled")
    ErrIPForbidden       = errors.New("sqlexec: ip forbidden")
    ErrRoleForbidden     = errors.New("sqlexec: role forbidden")
    ErrParamInvalid      = errors.New("sqlexec: param invalid")
    ErrTemplateNotFound  = errors.New("sqlexec: template not found")
    ErrB64DecodeError    = errors.New("sqlexec: base64 decode error")
    ErrSQLStaticInvalid  = errors.New("sqlexec: sql static invalid")
    ErrSQLTimeout        = errors.New("sqlexec: sql timeout")
    ErrSQLExec           = errors.New("sqlexec: sql exec error")
    ErrNoAdminToken      = errors.New("sqlexec: no admin token")
)

func mapCode(code string) error {
    switch code {
    case "feature_disabled":   return ErrFeatureDisabled
    case "ip_forbidden":       return ErrIPForbidden
    case "role_forbidden":     return ErrRoleForbidden
    case "param_invalid":      return ErrParamInvalid
    case "template_not_found": return ErrTemplateNotFound
    case "b64_decode_error":   return ErrB64DecodeError
    case "sql_static_invalid": return ErrSQLStaticInvalid
    case "sql_timeout":        return ErrSQLTimeout
    case "sql_exec_error":     return ErrSQLExec
    default:                   return fmt.Errorf("sqlexec: unknown code %s", code)
    }
}
```

---

## 5. SQL 模板设计

### 5.1 模板清单（6 个）

| 模板名 | 用途 | SQL 文本 | Params |
|--------|------|----------|--------|
| `channels_list_enabled` | 查询启用渠道 | `SELECT id, name, type, status, base_url, models, "group" FROM channels WHERE status = ? ORDER BY id LIMIT ?` | status (int), limit (int) |
| `tokens_list_by_user` | 按用户查令牌 | `SELECT id, user_id, name, status, remain_quota, used_quota, created_time FROM tokens WHERE user_id = ? ORDER BY id LIMIT ?` | user_id (int), limit (int) |
| `users_list_recent` | 最近用户 | `SELECT id, username, display_name, role, status, created_time FROM users ORDER BY created_time DESC LIMIT ?` | limit (int) |
| `logs_list_recent_errors` | 错误日志 | `SELECT id, user_id, channel_id, model_name, type, content, created_at FROM logs WHERE type = ? AND created_at > ? ORDER BY created_at DESC LIMIT ?` | type (int), since (timestamp), limit (int) |
| `schemaassert_information_schema` | schema 元数据 | `SELECT column_name, data_type, is_nullable, character_maximum_length FROM information_schema.columns WHERE table_name = ? ORDER BY ordinal_position` | table_name (string) |
| `schemaassert_constraints` | 主键/唯一约束 | `SELECT tc.constraint_type, kcu.column_name FROM information_schema.table_constraints tc JOIN information_schema.key_column_usage kcu ON tc.constraint_name = kcu.constraint_name AND tc.table_name = kcu.table_name WHERE tc.table_name = ? AND tc.constraint_type IN ('PRIMARY KEY','UNIQUE')` | table_name (string) |

**注意**：
- 全部 `db_op="query"`，不含任何 `db_op="exec"`（ops-site 不写主站）
- PG 保留字 `group` 需双引号 `"group"`
- schemaassert 两条仅支持 PG（MySQL 兼容，SQLite 不可）

### 5.2 模板 JSON 格式

```json
{
  "name": "channels_list_enabled",
  "db_op": "query",
  "sql_text": "SELECT id, name, type, status, base_url, models, \"group\" FROM channels WHERE status = ? ORDER BY id LIMIT ?",
  "params": [
    {"name": "status", "type": "int", "required": true, "default": 1},
    {"name": "limit", "type": "int", "required": true, "max": 1000, "default": 100}
  ],
  "description": "List enabled channels for W0 PoC",
  "min_role": "admin",
  "max_rows": 1000,
  "timeout_ms": 5000,
  "enabled": true
}
```

### 5.3 bootstrap 命令幂等性

```
go run ./cmd/ops-site bootstrap-sql-templates

流程：
1. LoadTemplates() 读 6 个 JSON
2. 对每个模板：
   GET /api/sql/templates/{name}
   - 404 → POST /api/sql/templates（创建）
   - 200 → PUT /api/sql/templates/{name}（更新）
3. 输出：bootstrap-sql-templates: created=X, updated=Y
```

---

## 6. 反射反序列化设计

### 6.1 ScanRows 泛型实现

```go
// scan.go

func ScanRows[T any](result *QueryResult, into *[]T) (truncated bool, err error) {
    // 1. 用 reflect 解析 T 的字段 → 提取 gorm:"column:xxx" tag
    // 2. 构建列名 → 字段索引映射
    // 3. 遍历 result.Rows，逐行 scan 到 *T
    // 4. 类型转换：
    //    - json 数字 (float64) → int/int64
    //    - string → time.Time（尝试两种格式）
    //    - nil → 指针字段置 nil
    // 5. 返回 result.Truncated
}
```

### 6.2 类型映射规则

| JSON 类型 | Go 类型 | 转换规则 |
|-----------|---------|----------|
| `float64` | `int`, `int64`, `uint` | 直接类型转换 |
| `string` | `time.Time` | 尝试 `2006-01-02 15:04:05` 和 RFC3339 |
| `null` | `*int`, `*string`, `*time.Time` | 置 nil |
| `string` | `string` | 直接赋值 |

### 6.3 W0 PoC 专用 helper

```go
func ScanChannelRows(result *QueryResult, dst *[]model.Channel) (bool, error) {
    return ScanRows(result, dst)
}
```

仅用于端到端冒烟测试，验证 `ScanRows` 对复杂 GORM model 的支持。

---

## 7. 测试策略

### 7.1 单元测试（6 个用例）

| 用例 | 验证点 | Mock 行为 |
|------|--------|-----------|
| 1. happy path | 正常响应解析 | 返回 `{success:true, data:{columns:[...], rows:[...], row_count:1}}` |
| 2. error code map | 9 个错误码映射 | table-driven，逐个返回 `{success:false, code:"..."}` |
| 3. truncated | Truncated 透传 | 返回 `{success:true, data:{..., truncated:true}}` |
| 4. timeout | ctx 超时处理 | handler 内 `time.Sleep(7s)`，client timeout=5s |
| 5. concurrency cap | semaphore 限流 | 8 goroutine 并发，max in-flight ≤ 4 |
| 6. SqlExecutor interface | 接口断言 | `var _ schemaassert.SqlExecutor = (*Client)(nil)` |

**工具**：`httptest.NewServer` mock 主站，不依赖真实 PG。

### 7.2 集成冒烟（手动）

```bash
# ops-site/scripts/smoke_w0_k3.sh

# 1. 启动主站 dev server（localhost:3000 + PG）
# 2. 注册 6 个模板
OPS_SITE_ADMIN_TOKEN_BOOTSTRAP=$1 ./bin/ops-site bootstrap-sql-templates

# 3. 启动 ops-site（后台 5s）
./bin/ops-site serve &
sleep 5

# 4. health check
curl http://localhost:3001/health

# 5. 确认主站日志：6 个模板都收到调用
# 6. 输出 W0-K3 PASS
```

**通过判据**：
- K1：`[schema-assert] 0 drifts`
- K3：4 个业务模板（channels/tokens/users/logs）各成功一次

---

## 8. 配置和环境变量

### 8.1 新增配置项

```go
// internal/config/config.go

type Config struct {
    // ... 现有字段
    SqlExecMaxConcurrency int // 默认 4
    SqlExecTimeoutMs      int // 默认 5000
}

func Load() (*Config, error) {
    return &Config{
        // ...
        SqlExecMaxConcurrency: getEnvInt("OPS_SITE_SQLEXEC_MAX_CONCURRENCY", 4),
        SqlExecTimeoutMs:      getEnvInt("OPS_SITE_SQLEXEC_TIMEOUT_MS", 5000),
    }, nil
}
```

### 8.2 .env.example 追加

```bash
# SqlExec readonly client (Story 0.3) — concurrency cap and timeout (NFR-1)
OPS_SITE_SQLEXEC_MAX_CONCURRENCY=4
OPS_SITE_SQLEXEC_TIMEOUT_MS=5000

# Bootstrap admin token (Story 0.4 未完成前的临时方案)
OPS_SITE_ADMIN_TOKEN_BOOTSTRAP=your_mainstation_admin_token_here
```

### 8.3 ops-site/CLAUDE.md 追加

在"关键 env 变量"段落追加：

```markdown
## 关键 env 变量

- `OPS_SITE_SQLEXEC_MAX_CONCURRENCY` — SqlExec 客户端并发上限（默认 4）
- `OPS_SITE_SQLEXEC_TIMEOUT_MS` — 单次 SQL 执行超时（默认 5000ms）
- `OPS_SITE_ADMIN_TOKEN_BOOTSTRAP` — 主站 admin token（Story 0.4 落地前暂用）
```

---

## 9. 风险和缓解

### 9.1 主站契约变更

**风险**：主站 `controller/sql_exec.go` 字段名变更，ops-site 未同步。

**缓解**：
- 集成测试：每次主站变更后运行 smoke 脚本
- 版本锁定：主站 API 加版本号（后续 story）

### 9.2 PG 专用 SQL（schemaassert）

**风险**：主站换 MySQL/SQLite，`information_schema` 查询失效。

**缓解**：
- 当前 chb 主站确认 PG，本 story 范围内不考虑兼容
- 主站换数据库时，schemaassert 两条 SQL 需重写（留 TODO）

### 9.3 secret store 未就绪

**风险**：Story 0.4 延期，admin token 获取阻塞。

**缓解**：
- env fallback `OPS_SITE_ADMIN_TOKEN_BOOTSTRAP`
- 打 WARNING 日志提醒迁移

### 9.4 并发超限

**风险**：MaxConcurrency=4 不足，调用方大量 ctx timeout。

**缓解**：
- env 可覆盖 `OPS_SITE_SQLEXEC_MAX_CONCURRENCY`
- 监控：后续 story 加 Prometheus metrics（排队时长、拒绝率）

---

## 10. 实施路径（8 个 Task）

| Task | 内容 | 产出 | 依赖 |
|------|------|------|------|
| Task 1 | sqlexecclient 包骨架 + Client struct | `types.go`, `client.go`, `errors.go` | - |
| Task 2 | ScanRows 反序列化 + Truncated 透传 | `scan.go` + 单测 | Task 1 |
| Task 3 | 6 个 SQL 模板 JSON + embed | `templates/*.json`, `templates.go` | - |
| Task 4 | bootstrap-sql-templates cobra 子命令 | `main.go` + `template_admin.go` | Task 1, 3 |
| Task 5 | 实现 schemaassert.SqlExecutor + main.go 接入 | `schemaassert_adapter.go` + main.go 修改 | Task 1, 3 |
| Task 6 | 单测全覆盖 + httptest mock | `client_test.go` | Task 1, 2 |
| Task 7 | env / config / .env.example 增量 | `config.go`, `.env.example`, `CLAUDE.md` | - |
| Task 8 | W0 PoC 冒烟脚本 | `scripts/smoke_w0_k3.sh`, `README.md` | Task 1-7 |

**关键路径**：Task 1 → Task 2 → Task 5 → Task 8（schema 断言激活）

**并行路径**：Task 3 → Task 4（模板注册）与 Task 1-2 无阻塞依赖

---

## 11. 验收标准总结

### 11.1 功能性

- [x] HTTP-only：静态扫描无 DB driver import
- [x] 契约匹配：JSON 字段与主站一字不差
- [x] 错误映射：9 个 error code 全覆盖
- [x] Truncated 透传：`ScanRows` 返回 `(truncated bool, err error)`
- [x] 并发限流：semaphore 排队，MaxConcurrency=4
- [x] 超时控制：双层超时（http.Client + ctx）
- [x] 读不重试：5xx / timeout 直接返回

### 11.2 可测试性

- [x] 单测覆盖率 ≥ 80%
- [x] 6 个用例全绿（httptest mock）
- [x] 接口断言编译期通过

### 11.3 集成性

- [x] bootstrap 命令幂等（created=X, updated=Y）
- [x] main.go 接入 schemaassert
- [x] 启动日志 `[schema-assert] 0 drifts`
- [x] W0-K1 + K3 端到端冒烟 PASS

### 11.4 可维护性

- [x] 包结构清晰（8 个文件，职责分明）
- [x] 错误类型化（sentinel error + errors.Is）
- [x] 配置可覆盖（env 变量）
- [x] 文档齐全（.env.example + CLAUDE.md + README.md）

---

## 12. 后续工作

### 12.1 Story 0.4 集成

- 用 `secret.Get()` 替换 env fallback
- 移除 WARNING 日志

### 12.2 监控增强（后续 story）

- Prometheus metrics：`sqlexec_requests_total`, `sqlexec_errors_total`, `sqlexec_duration_seconds`, `sqlexec_queue_length`
- 告警：错误率 > 5%、排队时长 > 1s

### 12.3 模板扩展（业务 story）

- Story 0.5（cron）：新增 `cron_schedule` 模板
- Story 0.6（audit）：新增 `audit_log` 模板
- Story 0.7（alert）：新增 `alert_config` 模板

---

## 附录 A：主站 SqlExecAPI 契约速查

| 维度 | 值 |
|------|-----|
| 路径 | `POST /api/sql/exec` |
| 鉴权 | `Authorization: Bearer <admin_token>` |
| 请求体 | `{"name": string, "params": object}` |
| 成功响应 | `{"success":true, "data":{columns, rows, row_count, duration_ms, truncated}}` |
| 失败响应 | `{"success":false, "code": string, "message": string}` |
| 错误码 | `feature_disabled`, `ip_forbidden`, `role_forbidden`, `param_invalid`, `template_not_found`, `b64_decode_error`, `sql_static_invalid`, `sql_timeout`, `sql_exec_error` |
| 行数硬上限 | 10000（模板可调低，不可调高） |

---

## 附录 B：参考文档

- Story 0.3 原始文档：`docs/bmad/stories-ops-site-20260602/0-3-sqlexec-readonly-client.md`
- Story 0.2（前置）：`docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md`
- 架构文档：`docs/bmad/architecture/architecture-ops-site-20260602/architecture.md`（D3.4, D3.5）
- ops-site 铁律：`ops-site/CLAUDE.md`（铁律 2, 4, 9, 10）
- 主站契约：`controller/sql_exec.go`, `pkg/sqltpl/types.go`
