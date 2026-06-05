---
specKey: epic-7-archive-selfcheck-design
project: ops-site
epic: 7
stories: [7-1-rolling-archive-cron, 7-2-monthly-selfcheck]
status: approved
date: 2026-06-04
authors: [chb, claude]
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-7.1
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-7.2
  - docs/bmad/stories-ops-site-20260602/7-1-rolling-archive-cron.md
  - docs/bmad/stories-ops-site-20260602/7-2-monthly-selfcheck.md
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
---

# Epic 7 设计：90 天滚动归档 + R5 月度自检 + 兜底邮件

## 1. 背景与目标

Epic 7 是 ops-site V1 的"自我治理 + 自我观测"能力收口环节，覆盖两个 story：

- **Story 7.1 — 90 天滚动归档**：月初触发 `archive_rotate` cron，把 5 张历史类表（`probe_history` / `error_aggregation` / `balance_history` / `alert_history` / `cron_run_history`）90 天前的数据滚动到独立 SQLite 文件 `ops-site-archive-YYYYMM.db`，主库随之清理。`audit_log` / `secret_store` 永不归档（C5 强约束）。
- **Story 7.2 — R5 月度自检 + 兜底邮件**：月初触发 `selfcheck` cron，验证 4 项关键路径（PG 连通 / admin API 连通 / 告警通道连通 / 归档完整性），critical 失败走兜底邮件（独立 SMTP 配置）。是 SM-5 月度自测可达率 100% 指标的支撑机制。

### 依赖关系

- **上游硬依赖**：仅 Epic 0（W0 基建），尤其是 0-2（schema）/ 0-3（sqlexecclient）/ 0-4（adminclient）/ 0-5（cron scheduler）/ 0-7（alert dispatcher）。
- **与 Epic 1/2/3/4/5/6 平行**：Epic 7 不读取也不依赖任何业务侧产生的数据，可与 Epic 1-6 完全并行开发。
- **Epic 内部**：7.2 检查"上月归档文件存在性"，需要 7.1 至少跑过一次。但 7.2 的 `CheckPriorMonthArchive` 在新部署首月会因文件缺失而失败 → critical → 兜底邮件，是预期行为。

## 2. 关键设计决策（澄清结论）

| 决策 | 取值 | 理由 |
|------|------|------|
| **Q1 归档崩溃恢复语义** | 幂等重入：`INSERT OR IGNORE` + 5 表 `id` 主键去重 | 不引入额外状态表；崩溃后下月重跑天然安全 |
| **Q2 兜底邮件 fail-fast 时机** | 启动期日志告警 + 调用期降级到通用 dispatcher | 不阻断启动；不静默；保留单一例外路径 |
| **Q3 CheckAlertChannels 失败判定** | 三级分级：全失败=critical+邮件，部分失败=success+error_msg，全成功=healthy | SM-5 指标只看 critical；渠道腐烂在 cron_run_history 里仍可见 |
| **Q4 归档库 schema 来源** | 抽出 `ArchiveTablesSchemaSQL` 共享常量，主库 migration 与 archiver 共用 | 单一真理源；schema 演化强制改一处 |
| **整体交付节奏** | 两 story 串行 PR | 与 BMAD story 边界对齐；ops-site 当前 commit 节奏一致 |

## 3. 总体架构

```
┌────────────────────────────────────────────────────────────────────┐
│ ops-site cron scheduler (Story 0.5, gocron/v2, UTC)                │
└────────────────────────────────────────────────────────────────────┘
        │                                            │
        │ "0 0 1 * *"                                │ "0 1 1 * *"
        │ 月初 00:00                                  │ 月初 01:00（错峰）
        ▼                                            ▼
┌──────────────────────────┐              ┌──────────────────────────┐
│ archive_rotate (7.1)     │              │ selfcheck (7.2)          │
│ archiver.Run(ctx, now)   │              │ runner.Run(ctx, now)     │
│  ├ cutoff = now-90d      │              │  ├ Check_PG              │
│  ├ 创建归档库 SQLite       │              │  ├ Check_AdminAPI        │
│  ├ ATTACH archive        │              │  ├ Check_AlertChannels   │
│  ├ 5 表 INSERT OR IGNORE │              │  └ Check_PriorMonthArchive│
│  ├ 5 表 DELETE           │              │     ↑ 依赖 7.1 产出      │
│  └ 白名单跳过 audit/secret│              └──────────┬───────────────┘
└────────┬───────────────────┘                          │
         │ 写归档文件                                     │
         ▼                                              ▼
  data/archives/                                  分级判定
  ops-site-archive-YYYYMM.db                     ├ healthy → cron_run success
                                                  ├ degraded → success+error_msg
                                                  └ critical → fallbackmail OR
                                                      （SMTP 缺失/失败时）
                                                      → 通用 dispatcher 一次性降级
```

### 不在范围（V1 不做）

- 自检失败的自动恢复（V2）
- 手动触发归档/自检的 admin API（V2）
- 归档库挂载到运行时查询（PRD §6.1 强约束）
- SQLite VACUUM（避免归档锁库）
- PG 后端的归档策略（V1 仅 SQLite）
- 归档文件加密（V2）

## 4. Story 7.1 — archive_rotate 详设

### 4.1 文件结构

```
ops-site/internal/
├── service/archive/
│   ├── archiver.go              (NEW — 主流程 + cutoff)
│   ├── archiver_test.go         (NEW)
│   └── tables.go                (NEW — 5 表白名单常量)
└── repo/opsdb/migrations/
    └── archive_schema.go        (NEW — ArchiveTablesSchemaSQL 共享常量)
```

### 4.2 共享 schema 常量

`internal/repo/opsdb/migrations/archive_schema.go` 导出 `ArchiveTablesSchemaSQL` 常量，包含 5 张归档表的 `CREATE TABLE IF NOT EXISTS` + 索引语句。

**baseline.sql 处理（plan 阶段二选一）**：
- 方案 X：物理移除 baseline.sql 中 5 张表的 CREATE 语句，由 `migrate.go` 在执行 baseline 后调 `db.Exec(ArchiveTablesSchemaSQL)` 补齐 — 推荐。
- 方案 Y：保留 baseline.sql 内容，加 build-time 一致性检查脚本断言 `ArchiveTablesSchemaSQL` 与 baseline.sql 中对应段完全一致。

由于 baseline.sql 尚未在生产铺开，plan 阶段倾向方案 X。

### 4.3 主流程

```go
type Archiver struct {
    db         *gorm.DB
    archiveDir string
    cutoffDays int
}

func (a *Archiver) Run(ctx context.Context, now time.Time) error {
    cutoff := now.AddDate(0, 0, -a.cutoffDays)
    archivePath := filepath.Join(a.archiveDir,
        fmt.Sprintf("ops-site-archive-%s.db", now.Format("200601")))

    // 1. 确保 archiveDir 存在
    if err := os.MkdirAll(a.archiveDir, 0o755); err != nil { return err }

    // 2. 打开归档库（独立连接），执行 ArchiveTablesSchemaSQL
    archiveDB, err := openArchiveDB(archivePath)
    if err != nil { return err }
    archiveDB.Close()  // 仅用于初始化 schema

    // 3. 主库 ATTACH
    if err := a.db.Exec("ATTACH DATABASE ? AS archive", archivePath).Error; err != nil {
        return fmt.Errorf("attach: %w", err)
    }
    defer a.db.Exec("DETACH DATABASE archive")

    // 4. 5 张表逐一处理，每张表独立 tx（幂等）
    for _, t := range archivableTables {
        if err := a.archiveTable(ctx, t, cutoff); err != nil {
            return fmt.Errorf("archive %s: %w", t.name, err)
        }
    }
    return nil
}
```

### 4.4 5 表白名单（硬编码）

```go
var archivableTables = []archivableTable{
    {name: "probe_history",     tsCol: "ts"},
    {name: "error_aggregation", tsCol: "window_end"},  // plan 阶段核对真实列名
    {name: "balance_history",   tsCol: "ts"},
    {name: "alert_history",     tsCol: "ts"},
    {name: "cron_run_history",  tsCol: "started_at"},
}
```

`audit_log` / `secret_store` **永远不出现在此列表**（C5 强约束）。代码层面通过测试断言保护：归档库内不应包含这两张表。

### 4.5 单表归档（幂等核心）

```go
func (a *Archiver) archiveTable(ctx context.Context, t archivableTable, cutoff time.Time) error {
    return a.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
        insertSQL := fmt.Sprintf(
            "INSERT OR IGNORE INTO archive.%s SELECT * FROM main.%s WHERE %s < ?",
            t.name, t.name, t.tsCol,
        )
        if err := tx.Exec(insertSQL, cutoff).Error; err != nil { return err }

        deleteSQL := fmt.Sprintf("DELETE FROM main.%s WHERE %s < ?", t.name, t.tsCol)
        return tx.Exec(deleteSQL, cutoff).Error
    })
}
```

**幂等性**：
- 5 表均有 `id INTEGER PRIMARY KEY`，`INSERT OR IGNORE` 去重
- 同 tx 内 INSERT + DELETE 由 SQLite 单库 ATTACH 事务保证原子
- 崩溃在 commit 前：tx 自动回滚，主库未删
- 崩溃在 commit 后：主库已删 → 重跑无增量，归档库内容稳定

### 4.6 cron 注册（main.go）

```go
archiver := archive.NewArchiver(db, cfg.ArchiveDir, cfg.ArchiveDays)
cron.RegisterJob(cron.JobSpec{
    Name:     "archive_rotate",
    Schedule: "0 0 1 * *",
    Run:      func(ctx context.Context) error { return archiver.Run(ctx, time.Now().UTC()) },
    OnError:  cron.AlertOnConsecutiveFailures(cfg.CronFailThreshold),
    Timeout:  30 * time.Minute,
})
```

### 4.7 测试矩阵

| 用例 | AC | 关键断言 |
|------|----|---------|
| 5 表注入 100 行（50 行 ts<cutoff）→ Run | AC-1 | 归档库 50 行，主库剩 50 行 |
| audit_log + secret_store 注入 10 行 → Run | AC-2 | 两表行数不变；归档库不含此两表 |
| 模拟 INSERT 失败 | AC-1 | 主库 0 行被删；tx 回滚 |
| 同月连跑两次 | 幂等(Q1) | 归档库无重复 id；主库被清后第二次 0 增量 |
| 文件名 regex | AC-3 | `^ops-site-archive-\d{6}\.db$` |
| 启动不挂载 archives/ 下文件 | AC-3 | `PRAGMA database_list` 无 archive |

## 5. Story 7.2 — selfcheck + fallbackmail 详设

### 5.1 文件结构

```
ops-site/internal/
├── alert/fallbackmail/
│   ├── sender.go              (NEW)
│   ├── sender_test.go         (NEW)
│   └── config.go              (NEW)
└── service/selfcheck/
    ├── check.go               (NEW)
    ├── check_test.go          (NEW)
    ├── runner.go              (NEW)
    ├── runner_test.go         (NEW)
    └── result.go              (NEW)
```

### 5.2 4 个 Check 函数

```go
type ChannelResult struct {
    Channel string
    OK      bool
    Err     error
}

// 1) PG 连通
func CheckMainstationPG(ctx context.Context, c sqlexecclient.Client) error {
    _, err := c.Query(ctx, "SELECT 1", nil)
    return err
}

// 2) admin API 连通（GET /api/status 或类似 health endpoint）
func CheckMainstationAdminAPI(ctx context.Context, c adminclient.Client) error {
    return c.HealthCheck(ctx)
}

// 3) 告警通道连通
func CheckAlertChannels(ctx context.Context, d alert.Dispatcher) []ChannelResult {
    channels := d.ListEnabled()
    results := make([]ChannelResult, 0, len(channels))
    for _, ch := range channels {
        err := d.SendTestMessage(ctx, ch, alert.TestPayload{
            Subject: "ops-site 月度自检测试消息",
            Body:    "[selfcheck] 月度自检 — 收到此消息说明渠道连通",
            Tag:     "selfcheck",  // dispatcher 识别后跳过 dedup
        })
        results = append(results, ChannelResult{Channel: ch, OK: err == nil, Err: err})
    }
    return results
}

// 4) 上月归档完整性
func CheckPriorMonthArchive(ctx context.Context, dataDir string, now time.Time) error {
    lastMonth := now.AddDate(0, -1, 0)
    fname := fmt.Sprintf("ops-site-archive-%s.db", lastMonth.Format("200601"))
    path := filepath.Join(dataDir, "archives", fname)

    fi, err := os.Stat(path)
    if err != nil { return fmt.Errorf("archive missing: %w", err) }
    if fi.Size() == 0 { return errors.New("archive size 0") }

    db, err := sql.Open("sqlite", path)
    if err != nil { return fmt.Errorf("archive open: %w", err) }
    defer db.Close()

    var n int
    return db.QueryRowContext(ctx, "SELECT COUNT(*) FROM probe_history").Scan(&n)
}
```

**dispatcher 接口扩展（plan 阶段对齐 0.7 现有实现）**：
- `ListEnabled() []string`
- `SendTestMessage(ctx, channel, TestPayload) error`
- `SendCritical(ctx, Payload) error`（用于降级路径）

### 5.3 Runner 编排 + 分级判定（Q3=C）

```go
type Severity string

const (
    SevHealthy  Severity = "healthy"
    SevDegraded Severity = "degraded"
    SevCritical Severity = "critical"
)

func (r *Runner) Run(ctx context.Context, now time.Time) error {
    var failures []CheckFailure

    // 1. critical 类 Check
    if err := CheckMainstationPG(ctx, r.sqlClient); err != nil {
        failures = append(failures, CheckFailure{Name: CheckPG, Err: err, Critical: true})
    }
    if err := CheckMainstationAdminAPI(ctx, r.adminClient); err != nil {
        failures = append(failures, CheckFailure{Name: CheckAdminAPI, Err: err, Critical: true})
    }
    if err := CheckPriorMonthArchive(ctx, r.dataDir, now); err != nil {
        failures = append(failures, CheckFailure{Name: CheckArchive, Err: err, Critical: true})
    }

    // 2. CheckAlertChannels 分级
    chResults := CheckAlertChannels(ctx, r.dispatcher)
    okCnt, failedCnt := countResults(chResults)
    if len(chResults) > 0 && okCnt == 0 {
        failures = append(failures, CheckFailure{Name: CheckChannels, Critical: true,
            Err: aggregateChannelErrors(chResults)})
    } else if failedCnt > 0 {
        failures = append(failures, CheckFailure{Name: CheckChannels, Critical: false,
            Err: aggregateChannelErrors(chResults)})
    }

    // 3. severity 分级
    sev := classifySeverity(failures)

    // 4. 路由决策
    switch sev {
    case SevCritical:
        return r.sendCriticalAlert(ctx, now, failures)
    case SevDegraded:
        return newDegradedError(failures)  // scheduler 视为 success+error_msg
    default:
        return nil
    }
}
```

### 5.4 兜底邮件路径（含降级 — Q2=C）

```go
func (r *Runner) sendCriticalAlert(ctx context.Context, now time.Time, failures []CheckFailure) error {
    subject := fmt.Sprintf("[ops-site 月度自检失败] %s", now.Format("200601"))
    body := buildFailureBody(failures, now)

    if r.fallbackMail.Configured() {
        if err := r.fallbackMail.Send(ctx, subject, body); err != nil {
            // 兜底邮件发送失败 → 通用 dispatcher 兜底的兜底
            log.Printf("[selfcheck] fallback mail send failed: %v, falling back to generic dispatcher", err)
            _ = r.dispatcher.SendCritical(ctx, alert.Payload{
                Tag: "selfcheck-fallback-failed", Subject: subject, Body: body,
            })
        }
        return newCriticalError(failures)
    }

    // 兜底邮件未配置 → 通用 dispatcher 一次性降级
    log.Printf("[selfcheck] fallback mail not configured, using generic dispatcher")
    _ = r.dispatcher.SendCritical(ctx, alert.Payload{
        Tag: "selfcheck-fallback-misconfigured", Subject: subject, Body: body,
    })
    return newCriticalError(failures)
}
```

**例外路径明示**：`SendCritical` 是 selfcheck 唯一允许的"兜底邮件不可用 → 通用 dispatcher"降级路径，不参与 dedup，且只在 critical 失败时触发。Story 7.2 inputs 中 0-7 dispatcher 依赖即为此条降级路径所需。

### 5.5 兜底邮件 sender

```go
package fallbackmail

type Config struct {
    Host string
    Port int
    User string
    Pass string
    From string
    To   []string  // 逗号分隔解析
}

func (c Config) Validate() error { /* 任一空 → error */ }

type Sender struct{ cfg Config }

func (s *Sender) Configured() bool { return s.cfg.Validate() == nil }

func (s *Sender) Send(ctx context.Context, subject, body string) error {
    // net/smtp 标准库
    // TLS 自动识别：port=465 → SSL；port=587/25 → STARTTLS
    // ctx 超时通过 net.Dialer{Timeout} + conn.SetDeadline 实现
    ...
}
```

### 5.6 cron 注册（main.go）

```go
// 启动期 fallback SMTP 校验（不阻断启动）
if err := cfg.FallbackSMTP.Validate(); err != nil {
    log.Printf("[selfcheck] WARN: fallback SMTP not configured (%v), critical failures will fall back to generic dispatcher", err)
}

runner := selfcheck.NewRunner(sqlClient, adminClient, dispatcher,
    fallbackmail.NewSender(cfg.FallbackSMTP), cfg.ArchiveDir)
cron.RegisterJob(cron.JobSpec{
    Name:     "selfcheck",
    Schedule: "0 1 1 * *",  // 月初 01:00 UTC，避开 archive_rotate
    Run:      func(ctx context.Context) error { return runner.Run(ctx, time.Now().UTC()) },
    OnError:  nil,  // selfcheck 自身就是兜底机制，不再串联
    Timeout:  10 * time.Minute,
})
```

### 5.7 测试矩阵

| 用例 | AC / 决策 | 关键断言 |
|------|---------|---------|
| 4 Check 各自 happy + failed | AC-1 | 函数级独立单测 |
| 全 OK → runner.Run | AC-3 | cron_run success；无邮件；无 alert_history |
| PG 失败 + 兜底 OK | AC-2 | cron_run failed；fallbackMail.Send 1 次 |
| 全 channel 失败 + 兜底 OK | Q3 | critical；邮件含失败 channel 明细 |
| 部分 channel 失败 + 其他 OK | Q3 | cron_run success + error_msg；**邮件不发** |
| 兜底 SMTP 缺失 + critical | Q2 例外 | dispatcher.SendCritical(`selfcheck-fallback-misconfigured`) |
| 兜底 SMTP 配置但发送失败 + critical | Q2 例外 | dispatcher.SendCritical(`selfcheck-fallback-failed`) |
| 启动期 SMTP 缺失 | Q2 | log.Print WARN；启动不阻断 |
| 上月归档文件不存在 | AC-1 | CheckArchive 失败 → critical |

## 6. 配置变更

### 6.1 `.env.example` 追加

```bash
# === Story 7.1: 90 天滚动归档 ===
OPS_SITE_ARCHIVE_DAYS=90

# === Story 7.2: R5 月度自检 + 兜底邮件 ===
OPS_SITE_FALLBACK_SMTP_HOST=
OPS_SITE_FALLBACK_SMTP_PORT=587
OPS_SITE_FALLBACK_SMTP_USER=
OPS_SITE_FALLBACK_SMTP_PASS=
OPS_SITE_FALLBACK_SMTP_FROM=
OPS_SITE_FALLBACK_SMTP_TO=
```

`OPS_SITE_ARCHIVE_DIR` 已存在，复用。

### 6.2 `internal/config/config.go` 字段

```go
type Config struct {
    ...
    ArchiveDays  int                  // 默认 90
    FallbackSMTP fallbackmail.Config  // 嵌套
}
```

## 7. 错误处理矩阵

| 失败点 | 行为 | cron_run_history | 用户感知 |
|-------|------|-----------------|---------|
| 7.1 INSERT 失败 | tx 自动回滚，主库未删 | failed | OnError 串联连续失败告警 |
| 7.1 ATTACH 失败 | return err | failed | 同上 |
| 7.1 部分表成功后某表失败 | 已成功表已 commit；失败表 0 行被删 | failed + 失败表名 | 下月重跑追赶 |
| 7.2 critical Check 失败 | 走兜底邮件 OR 降级 | failed (sev=critical) | 邮件 OR 降级告警 |
| 7.2 部分 channel 失败 | 写 error_msg | success + error_msg | cron_runs 页面可见 |
| 7.2 兜底 SMTP 缺失 + critical | 降级到 dispatcher | failed | `selfcheck-fallback-misconfigured` 告警 |
| 7.2 兜底 SMTP 发送失败 + critical | 降级到 dispatcher | failed | `selfcheck-fallback-failed` 告警 |
| 7.2 panic | scheduler wrapped recover | failed + stack | OnError=nil，不串联 |

## 8. 关键风险与缓解

| 风险 | 影响 | 缓解 |
|------|------|------|
| 7.1 同月手动重跑 | 幂等保证：去重 + 已删数据无残留 | INSERT OR IGNORE + 幂等 DELETE |
| 7.2 上月归档被运维误删 | CheckArchive 失败 → critical | 期望行为：兜底邮件就是要发 |
| 7.2 测试消息打扰群组 | 钉钉群每月一次"测试消息" | payload 主题明确标 `[selfcheck]`；dispatcher 跳过 dedup |
| 7.2 兜底邮件被反垃圾过滤 | SM-5 静默失败 | chb 在 W6 前手动集成测试触发一次 |
| 共享 schema 与 baseline 漂移 | 归档库 schema 与主库不一致 | 单一真理源 + plan 阶段定 build-time 检查或物理移除 |
| `OPS_SITE_ARCHIVE_DIR` Docker 挂载丢失 | 归档文件丢失 → 7.2 失败 | README + .env.example 强调持久化 volume |
| 7.1+7.2 cron 时间重叠 | archive 跑超 1h 时 selfcheck 启动 | 错峰已留 1h；selfcheck 看的是上月文件，不冲突 |

## 9. 交付路径

### 9.1 PR 1：Story 7.1 archive_rotate

- 新增 `internal/service/archive/{archiver.go, archiver_test.go, tables.go}`
- 新增 `internal/repo/opsdb/migrations/archive_schema.go`
- 修改 `internal/repo/opsdb/migrations/20260602T000000_init_baseline.sql` + `migrate.go`
- 修改 `internal/config/config.go`
- 修改 `cmd/ops-site/main.go`
- 修改 `.env.example` + `CHANGELOG.md`

**评审检查点**：
- [ ] 单一真理源：baseline 与 ArchiveTablesSchemaSQL 只有一个权威定义
- [ ] 幂等性：同月连跑两次归档库无重复 id
- [ ] 白名单硬编码：`archivableTables` 不含 `audit_log` / `secret_store`
- [ ] tx 失败回滚单测覆盖
- [ ] 文件名 regex `^ops-site-archive-\d{6}\.db$`

### 9.2 PR 2：Story 7.2 selfcheck + fallbackmail（依赖 PR 1 merge）

- 新增 `internal/alert/fallbackmail/{sender.go, sender_test.go, config.go}`
- 新增 `internal/service/selfcheck/{check.go, check_test.go, runner.go, runner_test.go, result.go}`
- 修改 `internal/alert/dispatcher.go`（新增 ListEnabled/SendTestMessage/SendCritical）
- 修改 `internal/cron/runner.go`（degraded sentinel error → status=success+error_msg）
- 修改 `internal/config/config.go`
- 修改 `cmd/ops-site/main.go`
- 修改 `.env.example` + `CHANGELOG.md`

**评审检查点**：
- [ ] 4 Check 函数独立单测全绿
- [ ] 三态分级矩阵全覆盖
- [ ] 双降级路径单测：`selfcheck-fallback-misconfigured` + `selfcheck-fallback-failed`
- [ ] 兜底邮件不参与 dedup
- [ ] 集成测试：chb 在 staging 触发一次 runner.Run，真实收到邮件

## 10. 验收标准（汇总）

| 来源 | 验收点 | 验证 |
|------|--------|------|
| 7.1 AC-1 | 月初 cron + 5 表 90 天前数据导出 + 主库删除 | 单测 fake clock |
| 7.1 AC-2 | audit_log + secret_store 永不归档 | 单测断言两表行数不变 |
| 7.1 AC-3 | 归档文件命名 + 不参与运行时查询 | regex + PRAGMA database_list |
| 7.2 AC-1 | 月初 cron + 4 项验证 | runner_test |
| 7.2 AC-2 | 任一失败 → 兜底邮件 → 不 dedup + 不走通用 channels（除降级路径） | 单测 |
| 7.2 AC-3 | 全部通过 → 不告警 + 不写 alert_history | 单测 |
| SM-5 | 兜底邮件月度自测可达率 100% | chb W6 前手动集成测试 |
| Q1 | 幂等重入 | 单测连跑两次 |
| Q2 | 启动告警 + 调用期降级 | 启动期日志单测 + 降级路径单测 |
| Q3 | 三态分级 | runner_test 矩阵 |
| Q4 | 共享 schema 常量 | 编译期常量引用 + baseline 不重复定义 |

## 11. 退路 / 回滚

- **PR 1 回滚**：revert + 删 `internal/service/archive/`；归档文件保留无影响
- **PR 2 回滚**：revert + 删 `internal/service/selfcheck/` + `internal/alert/fallbackmail/`；selfcheck 不存在期间 SM-5 暂时无法验证
- **配置回滚**：`OPS_SITE_FALLBACK_SMTP_*` 留空 = 从未配置过的状态，无副作用

## 12. 后续 plan 阶段需要落实的细节

1. baseline.sql 处理选方案 X 还是 Y（推荐 X — 物理移除 5 表段，由 migrate.go 调常量）
2. `error_aggregation` 表的实际时间列（`window_end` vs `created_at`）— 读现有 migration 核对
3. dispatcher 现有接口形态（确认 `ListEnabled` / `SendTestMessage` / `SendCritical` 如何拼接到现有 `dispatcher.go`）
4. cron runner.go 是否需要支持 degraded sentinel error；备选方案是 runner 直接调 `opsdb.UpdateCronRunErrorMsg(runID, msg)`
5. adminclient 是否已有 HealthCheck 方法；没有则新增 `GET /api/status` 封装
6. `net/smtp` 集成测试在 CI 环境如何 mock（建议用 `net/smtp/smtptest` 或起本地 SMTP 容器；CI 默认跳过）

## References

- Story: `docs/bmad/stories-ops-site-20260602/7-1-rolling-archive-cron.md`
- Story: `docs/bmad/stories-ops-site-20260602/7-2-monthly-selfcheck.md`
- Epics: `docs/bmad/epics-ops-site-20260602/epics.md#Story-7.1` / `#Story-7.2`
- PRD: `docs/bmad/prd/prd-ops-site-20260602/prd.md#§6.1` / `#§11.3` / `#SM-5`
- Architecture: `docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#C5`
