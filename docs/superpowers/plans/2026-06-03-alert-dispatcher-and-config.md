# Story 0.7 告警通道分发器与告警配置页 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 实现 ops-site 告警分发器（钉钉/邮件/webhook + fallback_email）+ alert_rule CRUD API + 前端 `/alert-config` 页，兑现 W0 PoC K5。

**Architecture:** `internal/alert/` 包重建：删除 stub，新增 dispatcher + 3 通道适配器 + registry + legacy 兼容层。后端 4 个 alert_rule endpoint 走 handler/service/repo 三层并接 audit-first。前端 `routes/_admin/alert-config/index.tsx` 沿用已有设计 token。

**Tech Stack:** Go 1.22, Gin, GORM, SQLite (in-mem for tests), net/smtp, net/http, React 19, TanStack Router, react-hook-form, Bun

---

## 文件清单

### 新建
- `ops-site/internal/alert/types.go` — Event/Severity/Channel 接口/sentinel errors（**替换**现有空壳）
- `ops-site/internal/alert/dispatcher.go` — Send 入口
- `ops-site/internal/alert/dedup.go` — IsSuppressed
- `ops-site/internal/alert/registry.go` — Register/Get
- `ops-site/internal/alert/channel_dingtalk.go`
- `ops-site/internal/alert/channel_email.go`
- `ops-site/internal/alert/channel_webhook.go`
- `ops-site/internal/alert/legacy.go` — SendLegacy 兼容层
- `ops-site/internal/alert/bootstrap.go` — Init + 启动期 alert_rule.params 安全扫描
- `ops-site/internal/alert/dispatcher_test.go`
- `ops-site/internal/alert/channel_dingtalk_test.go`
- `ops-site/internal/alert/channel_email_test.go`
- `ops-site/internal/repo/opsdb/alert_history_repo.go` — InsertAlertHistory / CountRecent
- `ops-site/internal/repo/opsdb/alert_rule_repo.go` — List/Create/Update/SoftDelete
- `ops-site/internal/service/alert_rule/service.go`
- `ops-site/internal/handler/alert_rule/list.go`
- `ops-site/internal/handler/alert_rule/create.go`
- `ops-site/internal/handler/alert_rule/update.go`
- `ops-site/internal/handler/alert_rule/delete.go`
- `ops-site/web/src/routes/_admin/alert-config/index.tsx`
- `ops-site/web/src/features/alert/api.ts`
- `ops-site/scripts/check_alert_dispatcher_only.sh`
- `ops-site/cmd/ops-site/bootstrap_alert_secrets.go`

### 修改
- `ops-site/internal/alert/stub.go` → **删除**
- `ops-site/internal/config/config.go` — 增加 Alert 子结构
- `ops-site/cmd/ops-site/main.go` — 替换 alert.New() 为 alert.Init(cfg,db,secretStore) + 更新启动日志
- `ops-site/internal/cron/hooks.go` — 迁移旧签名到 alert.SendLegacy
- `ops-site/internal/server/router.go` — 注册 4 条 alert-rules 路由
- `ops-site/scripts/build.sh` — 追加 check_alert_dispatcher_only.sh
- `ops-site/.env.example` — 追加 9 行 alert 配置
- `ops-site/web/src/routes/__root.tsx` 或 sidebar 组件 — 追加 alert-config 入口

---

## Task 1：重建 alert 包类型层

**关键前提：** 现有 `internal/alert/types.go` 仅有旧 `Alerter` 接口，`stub.go` 是唯一实现。本 task 重写 types.go、删 stub.go、建骨架文件，让包编译通过但功能尚未实现。

**Files:**
- Modify: `ops-site/internal/alert/types.go` (全量重写)
- Delete: `ops-site/internal/alert/stub.go`
- Create: `ops-site/internal/alert/dispatcher.go`
- Create: `ops-site/internal/alert/dedup.go`
- Create: `ops-site/internal/alert/registry.go`
- Create: `ops-site/internal/alert/legacy.go`
- Create: `ops-site/internal/alert/channel_dingtalk.go`
- Create: `ops-site/internal/alert/channel_email.go`
- Create: `ops-site/internal/alert/channel_webhook.go`
- Create: `ops-site/internal/alert/bootstrap.go`

- [ ] **Step 1: 重写 `ops-site/internal/alert/types.go`**

```go
package alert

import (
    "context"
    "errors"
)

type Severity string

const (
    SeverityInfo  Severity = "info"
    SeverityWarn  Severity = "warn"
    SeverityError Severity = "error"
)

type Event struct {
    RuleID   string
    DedupKey string   // 空 → auto-gen <RuleID>:<MD5(Title+Body)>
    Severity Severity
    Channels []string // ["fallback_email"] 跳过 dedup
    Title    string
    Body     string
}

// Channel 是单个通道适配器接口
type Channel interface {
    Send(ctx context.Context, event Event) error
    Name() string
}

// Payload 保留 — cron/hooks.go 仍在用 alert.Payload
type Payload struct {
    JobName   string `json:"job_name"`
    LastErr   string `json:"last_err"`
    FailCount int    `json:"fail_count"`
}

var (
    ErrEventTitleRequired  = errors.New("alert: event title required")
    ErrEventBodyRequired   = errors.New("alert: event body required")
    ErrChannelsEmpty       = errors.New("alert: channels list empty")
    ErrChannelNotFound     = errors.New("alert: channel not registered")
    ErrPartialFailure      = errors.New("alert: partial channel failure")
    ErrAllChannelsFailed   = errors.New("alert: all channels failed")
)
```

- [ ] **Step 2: 删除 `ops-site/internal/alert/stub.go`**

```bash
rm ops-site/internal/alert/stub.go
```

- [ ] **Step 3: 创建占位骨架文件（让包先编译通过）**

`ops-site/internal/alert/dispatcher.go`:
```go
package alert

import (
    "context"
    "crypto/md5"
    "fmt"

    "gorm.io/gorm"
)

type dispatcher struct {
    db            *gorm.DB
    secrets       secretGetter
    dedupWindowSec int
    timeoutSec     int
}

type secretGetter interface {
    Get(ctx context.Context, name string) (string, error)
}

var globalDispatcher *dispatcher

// Init 初始化全局 dispatcher（main.go 在 cron.Init 之前调用）
func Init(db *gorm.DB, secrets secretGetter, dedupWindowSec, timeoutSec int) {
    globalDispatcher = &dispatcher{
        db:             db,
        secrets:        secrets,
        dedupWindowSec: dedupWindowSec,
        timeoutSec:     timeoutSec,
    }
    registerChannels(db, secrets, timeoutSec)
}

// Send 是唯一对外入口
func Send(ctx context.Context, event Event) error {
    if globalDispatcher == nil {
        return nil // stub 模式（测试或未 Init）
    }
    return globalDispatcher.send(ctx, event)
}

func (d *dispatcher) send(ctx context.Context, event Event) error {
    // 实现见 Task 2
    return nil
}

func autoKey(event Event) string {
    sum := md5.Sum([]byte(event.Title + event.Body))
    return fmt.Sprintf("%s:%x", event.RuleID, sum)
}
```

`ops-site/internal/alert/dedup.go`:
```go
package alert

import (
    "context"
    "time"

    "gorm.io/gorm"

    "github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

// IsSuppressed 返回 true 表示 dedupWindow 内已有 ok=true 的记录
func IsSuppressed(ctx context.Context, db *gorm.DB, dedupKey string, windowSec int) (bool, error) {
    since := time.Now().Add(-time.Duration(windowSec) * time.Second)
    var count int64
    err := db.WithContext(ctx).Model(&opsdb.AlertHistory{}).
        Where("dedup_key = ? AND ts > ? AND ok = true", dedupKey, since).
        Count(&count).Error
    return count > 0, err
}
```

`ops-site/internal/alert/registry.go`:
```go
package alert

import (
    "fmt"
    "sync"
)

var (
    mu       sync.RWMutex
    channels = map[string]Channel{}
)

func Register(name string, ch Channel) {
    mu.Lock()
    defer mu.Unlock()
    channels[name] = ch
}

func getChannel(name string) (Channel, error) {
    mu.RLock()
    defer mu.RUnlock()
    ch, ok := channels[name]
    if !ok {
        return nil, fmt.Errorf("%w: %s", ErrChannelNotFound, name)
    }
    return ch, nil
}
```

`ops-site/internal/alert/legacy.go`:
```go
package alert

import (
    "context"

    "github.com/QuantumNous/new-api/common"
)

// SendLegacy 是 Story 0.5 cron 包的兼容入口，签名与旧 Alerter.Send 一致
func SendLegacy(ctx context.Context, channels []string, payload, dedupKey string) error {
    return Send(ctx, Event{
        Channels: channels,
        Body:     payload,
        DedupKey: dedupKey,
        Title:    "alert",
        Severity: SeverityWarn,
    })
}

// DefaultChannels 从 globalDispatcher 读取默认通道（bootstrap 后可用）
func DefaultChannels() []string {
    if globalDispatcher == nil {
        return []string{"dingtalk"}
    }
    return globalDispatcher.defaultChannels
}
```

> 注意：上面 `defaultChannels` 字段还不在 struct 里，Task 3 会补上。

`ops-site/internal/alert/channel_dingtalk.go`:
```go
package alert

import "context"

type dingtalkChannel struct{}

func (d *dingtalkChannel) Name() string { return "dingtalk" }
func (d *dingtalkChannel) Send(_ context.Context, _ Event) error { return nil } // Task 4 实现
```

`ops-site/internal/alert/channel_email.go`:
```go
package alert

import "context"

type emailChannel struct{ fallback bool }

func (e *emailChannel) Name() string {
    if e.fallback { return "fallback_email" }
    return "email"
}
func (e *emailChannel) Send(_ context.Context, _ Event) error { return nil } // Task 4 实现
```

`ops-site/internal/alert/channel_webhook.go`:
```go
package alert

import "context"

type webhookChannel struct{}

func (w *webhookChannel) Name() string { return "webhook" }
func (w *webhookChannel) Send(_ context.Context, _ Event) error { return nil } // Task 4 实现
```

`ops-site/internal/alert/bootstrap.go`:
```go
package alert

import (
    "context"
    "log"
    "time"

    "gorm.io/gorm"
)

func registerChannels(db *gorm.DB, secrets secretGetter, timeoutSec int) {
    Register("dingtalk", &dingtalkChannel{})
    Register("email", &emailChannel{fallback: false})
    Register("webhook", &webhookChannel{})
    Register("fallback_email", &emailChannel{fallback: true})
}

// ScanAlertRuleParamsAtStartup 检查 alert_rule.params 中不含 secret key（fail-fast 审计）
func ScanAlertRuleParamsAtStartup(ctx context.Context, db *gorm.DB) {
    // Task 8 实现
}
```

- [ ] **Step 4: 修改 `ops-site/internal/cron/hooks.go`** — 将旧 `Alerter.Send` 调用改为 `alert.SendLegacy`

找到 `hooks.go:45`:
```go
// 旧代码：
if sendErr := deps.alerter.Send(ctx, alert.DefaultChannels(), string(payload), dedupKey); sendErr != nil {
// 新代码：
if sendErr := alert.SendLegacy(ctx, alert.DefaultChannels(), string(payload), dedupKey); sendErr != nil {
```

同时删除 `hooks.go` 中对 `deps.alerter` 的依赖（如果 `deps` 里只有这一处）。

查看 `internal/cron/types.go` 和 `runner.go` 确认 `deps.alerter` 的来源，必要时从 `deps` struct 中移除 `alerter` 字段（Task 9 在 main.go 的 `cron.Init` 调用也要调整）。

- [ ] **Step 5: 验证编译**

```bash
cd ops-site && go build ./internal/alert/... && go build ./internal/cron/...
```

Expected: 无错误

- [ ] **Step 6: Commit**

```bash
git add ops-site/internal/alert/ ops-site/internal/cron/hooks.go
git commit -m "feat(alert): rebuild alert package skeleton — delete stub, add Event/Channel/dispatcher/legacy"
```

---

## Task 2：cron 包去耦 + dispatcher.send 主逻辑实现

**前提：** cron.Init 目前接收 `alert.Alerter` 参数，alert 改为包级全局后需同步移除该参数。

**Files:**
- Modify: `ops-site/internal/cron/scheduler.go` — 移除 alerter 依赖
- Modify: `ops-site/internal/cron/hooks.go` — 改用 alert.SendLegacy
- Modify: `ops-site/internal/alert/dispatcher.go` — 实现 send 主逻辑
- Modify: `ops-site/internal/alert/legacy.go` — 补全 DefaultChannels

- [ ] **Step 1: 修改 `ops-site/internal/cron/scheduler.go`**

把 `dependencies` struct 的 `alerter` 字段和 `Init` 的 alerter 参数移除：

```go
// 修改前
type dependencies struct {
    db      *gorm.DB
    alerter alert.Alerter
    cfg     *config.Config
}
func Init(db *gorm.DB, alerter alert.Alerter, cfg *config.Config) {
    ...
    deps = dependencies{db: db, alerter: alerter, cfg: cfg}
```

```go
// 修改后（删除 import alert + alerter 字段）
type dependencies struct {
    db  *gorm.DB
    cfg *config.Config
}
func Init(db *gorm.DB, cfg *config.Config) {
    mu.Lock()
    defer mu.Unlock()
    deps = dependencies{db: db, cfg: cfg}
    pendingSpecs = nil
    records = nil
    started.Store(false)
}
```

同时删除 `import "github.com/QuantumNous/new-api/ops-site/internal/alert"` （scheduler.go 本身不再需要 alert 包）。

- [ ] **Step 2: 修改 `ops-site/internal/cron/hooks.go`**

```go
// 旧（第 45 行）：
if sendErr := deps.alerter.Send(ctx, alert.DefaultChannels(), string(payload), dedupKey); sendErr != nil {

// 新：
if sendErr := alert.SendLegacy(ctx, alert.DefaultChannels(), string(payload), dedupKey); sendErr != nil {
```

import 保留 `alert` 包（hooks.go 仍需 `alert.Payload` 和 `alert.DefaultChannels`）。

- [ ] **Step 3: 修改 `ops-site/cmd/ops-site/main.go`** — 更新 cron.Init 调用

```go
// 旧：
alerter := alert.New()
cron.Init(db, alerter, cfg)

// 新（alert.Init 在 Task 9 实装；现在先让编译通过，alert.Init stub）：
// 删除 alerter := alert.New() 这行
cron.Init(db, cfg)
```

同时 `main.go` 的 import 可能需要去掉对旧 `alert.New()` 的使用（如果 alert.Init 还没加）。先注释掉 `alert.New()` 这行，Task 9 再补 `alert.Init()`。

- [ ] **Step 4: 修改 `ops-site/internal/alert/dispatcher.go`** — 补全 `defaultChannels` 字段 + 实现 `send`

```go
package alert

import (
    "context"
    "crypto/md5"
    "errors"
    "fmt"
    "time"

    "gorm.io/gorm"

    "github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

type dispatcher struct {
    db              *gorm.DB
    secrets         secretGetter
    dedupWindowSec  int
    timeoutSec      int
    defaultChannels []string
}

func (d *dispatcher) send(ctx context.Context, event Event) error {
    if event.Title == "" {
        return ErrEventTitleRequired
    }
    if event.Body == "" {
        return ErrEventBodyRequired
    }
    if len(event.Channels) == 0 {
        return ErrChannelsEmpty
    }
    if event.DedupKey == "" {
        event.DedupKey = autoKey(event)
    }

    // 判断是否含 fallback_email（含则跳过 dedup）
    hasFallback := false
    for _, ch := range event.Channels {
        if ch == "fallback_email" {
            hasFallback = true
            break
        }
    }

    if !hasFallback {
        suppressed, err := IsSuppressed(ctx, d.db, event.DedupKey, d.dedupWindowSec)
        if err == nil && suppressed {
            // 落 history suppressed 行
            now := time.Now()
            for _, chName := range event.Channels {
                _ = opsdb.InsertAlertHistory(ctx, d.db, opsdb.AlertHistoryRow{
                    RuleId:   0,
                    Ts:       now,
                    Channel:  chName,
                    Payload:  event.Body,
                    OK:       false,
                    ErrMsg:   "suppressed by dedup window",
                    DedupKey: event.DedupKey,
                })
            }
            return nil
        }
    }

    var (
        failedChannels []string
        lastErr        error
    )
    now := time.Now()
    for _, chName := range event.Channels {
        ch, err := getChannel(chName)
        if err != nil {
            failedChannels = append(failedChannels, chName)
            lastErr = err
            _ = opsdb.InsertAlertHistory(ctx, d.db, opsdb.AlertHistoryRow{
                RuleId:   0,
                Ts:       now,
                Channel:  chName,
                Payload:  event.Body,
                OK:       false,
                ErrMsg:   err.Error(),
                DedupKey: event.DedupKey,
            })
            continue
        }

        chCtx, cancel := context.WithTimeout(ctx, time.Duration(d.timeoutSec)*time.Second)
        sendErr := ch.Send(chCtx, event)
        cancel()

        ok := sendErr == nil
        errMsg := ""
        if !ok {
            failedChannels = append(failedChannels, chName)
            lastErr = sendErr
            errMsg = sendErr.Error()
        }
        _ = opsdb.InsertAlertHistory(ctx, d.db, opsdb.AlertHistoryRow{
            RuleId:   0,
            Ts:       now,
            Channel:  chName,
            Payload:  event.Body,
            OK:       ok,
            ErrMsg:   errMsg,
            DedupKey: event.DedupKey,
        })
    }

    if len(failedChannels) == 0 {
        return nil
    }
    if len(failedChannels) == len(event.Channels) {
        return fmt.Errorf("%w: last=%v", ErrAllChannelsFailed, lastErr)
    }
    return fmt.Errorf("%w: channels=%v last=%v", ErrPartialFailure, failedChannels, lastErr)
}
```

> `opsdb.InsertAlertHistory` 和 `opsdb.AlertHistoryRow` 在 Task 3 定义。

- [ ] **Step 5: 修改 `ops-site/internal/alert/legacy.go`** — DefaultChannels 读取 defaultChannels 字段

```go
func DefaultChannels() []string {
    if globalDispatcher == nil {
        return []string{"dingtalk"}
    }
    return globalDispatcher.defaultChannels
}
```

（删掉 Task 1 骨架里的 `common` import，legacy.go 不需要它）

- [ ] **Step 6: 验证编译**

```bash
cd ops-site && go build ./... 2>&1
```

Expected: 可能有 `opsdb.InsertAlertHistory undefined` 错误，其余通过。记录错误继续。

- [ ] **Step 7: Commit**

```bash
git add ops-site/internal/alert/ ops-site/internal/cron/ ops-site/cmd/ops-site/main.go
git commit -m "feat(alert): implement dispatcher.send + decouple cron from alert.Alerter interface"
```

---

## Task 3：alert_history / alert_rule repo 函数

**Files:**
- Create: `ops-site/internal/repo/opsdb/alert_history_repo.go`
- Create: `ops-site/internal/repo/opsdb/alert_rule_repo.go`
- Create: `ops-site/internal/repo/opsdb/alert_history_repo_test.go`

- [ ] **Step 1: 创建 `ops-site/internal/repo/opsdb/alert_history_repo.go`**

```go
package opsdb

import (
    "context"
    "time"

    "gorm.io/gorm"
)

type AlertHistoryRow struct {
    RuleId   int64
    Ts       time.Time
    Channel  string
    Payload  string
    OK       bool
    ErrMsg   string
    DedupKey string
}

func InsertAlertHistory(ctx context.Context, db *gorm.DB, row AlertHistoryRow) error {
    h := AlertHistory{
        RuleId:   row.RuleId,
        Ts:       row.Ts,
        Channel:  row.Channel,
        Payload:  row.Payload,
        OK:       row.OK,
        ErrMsg:   row.ErrMsg,
        DedupKey: row.DedupKey,
    }
    return db.WithContext(ctx).Create(&h).Error
}

// CountRecentOK 返回 windowSec 内 dedupKey 对应的 ok=true 行数（供 dedup.IsSuppressed 使用）
func CountRecentOK(ctx context.Context, db *gorm.DB, dedupKey string, windowSec int) (int64, error) {
    since := time.Now().Add(-time.Duration(windowSec) * time.Second)
    var count int64
    err := db.WithContext(ctx).Model(&AlertHistory{}).
        Where("dedup_key = ? AND ts > ? AND ok = true", dedupKey, since).
        Count(&count).Error
    return count, err
}
```

- [ ] **Step 2: 修正 `ops-site/internal/alert/dedup.go`** — 改用 opsdb.CountRecentOK

```go
package alert

import (
    "context"

    "gorm.io/gorm"

    "github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

func IsSuppressed(ctx context.Context, db *gorm.DB, dedupKey string, windowSec int) (bool, error) {
    count, err := opsdb.CountRecentOK(ctx, db, dedupKey, windowSec)
    return count > 0, err
}
```

- [ ] **Step 3: 创建 `ops-site/internal/repo/opsdb/alert_rule_repo.go`**

```go
package opsdb

import (
    "context"

    "gorm.io/gorm"
)

type AlertRuleFilter struct {
    Enabled *bool
    Kind    string
}

func ListAlertRules(ctx context.Context, db *gorm.DB, f AlertRuleFilter) ([]AlertRule, int64, error) {
    q := db.WithContext(ctx).Model(&AlertRule{})
    if f.Enabled != nil {
        q = q.Where("enabled = ?", *f.Enabled)
    }
    if f.Kind != "" {
        q = q.Where("kind = ?", f.Kind)
    }
    var total int64
    if err := q.Count(&total).Error; err != nil {
        return nil, 0, err
    }
    var rules []AlertRule
    err := q.Find(&rules).Error
    return rules, total, err
}

func CreateAlertRule(ctx context.Context, db *gorm.DB, r *AlertRule) error {
    return db.WithContext(ctx).Create(r).Error
}

func UpdateAlertRule(ctx context.Context, db *gorm.DB, id int64, fields map[string]any) error {
    return db.WithContext(ctx).Model(&AlertRule{}).Where("id = ?", id).Updates(fields).Error
}

// SoftDeleteAlertRule 软删：enabled=false
func SoftDeleteAlertRule(ctx context.Context, db *gorm.DB, id int64) error {
    return db.WithContext(ctx).Model(&AlertRule{}).Where("id = ?", id).
        Update("enabled", false).Error
}

func GetAlertRule(ctx context.Context, db *gorm.DB, id int64) (*AlertRule, error) {
    var r AlertRule
    err := db.WithContext(ctx).Where("id = ?", id).First(&r).Error
    return &r, err
}
```

- [ ] **Step 4: 写 `ops-site/internal/repo/opsdb/alert_history_repo_test.go`**

```go
package opsdb_test

import (
    "context"
    "testing"
    "time"

    "github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

func TestInsertAlertHistoryAndCountRecentOK(t *testing.T) {
    db := openTestDB(t) // 复用已有 openTestDB helper
    ctx := context.Background()

    row := opsdb.AlertHistoryRow{
        RuleId:   0,
        Ts:       time.Now(),
        Channel:  "dingtalk",
        Payload:  "test",
        OK:       true,
        ErrMsg:   "",
        DedupKey: "test-key-1",
    }
    if err := opsdb.InsertAlertHistory(ctx, db, row); err != nil {
        t.Fatal(err)
    }
    count, err := opsdb.CountRecentOK(ctx, db, "test-key-1", 900)
    if err != nil {
        t.Fatal(err)
    }
    if count != 1 {
        t.Fatalf("want 1, got %d", count)
    }

    // ok=false 不计入
    row.OK = false
    row.DedupKey = "test-key-2"
    _ = opsdb.InsertAlertHistory(ctx, db, row)
    count2, _ := opsdb.CountRecentOK(ctx, db, "test-key-2", 900)
    if count2 != 0 {
        t.Fatalf("ok=false should not count, got %d", count2)
    }
}
```

> `openTestDB` 需在同包已存在。找 `migrate_test.go` 确认其签名；若不存在则在同文件加：
> ```go
> func openTestDB(t *testing.T) *gorm.DB {
>     t.Helper()
>     db, err := Open(&config.Config{DBPath: ":memory:", Mode: "dev"})
>     if err != nil { t.Fatal(err) }
>     if _, err := Migrate(db, MigrationsFS); err != nil { t.Fatal(err) }
>     return db
> }
> ```

- [ ] **Step 5: 运行测试**

```bash
cd ops-site && go test ./internal/repo/opsdb/... -run TestInsertAlertHistory -v
```

Expected: PASS

- [ ] **Step 6: 完整编译**

```bash
cd ops-site && go build ./...
```

Expected: 无错误（此时 dispatcher 的 opsdb.InsertAlertHistory 引用可以 resolve）

- [ ] **Step 7: Commit**

```bash
git add ops-site/internal/repo/opsdb/
git commit -m "feat(opsdb): add alert_history_repo + alert_rule_repo functions"
```

---

## Task 4：3 通道适配器实现

**Files:**
- Modify: `ops-site/internal/alert/channel_dingtalk.go`
- Modify: `ops-site/internal/alert/channel_email.go`
- Modify: `ops-site/internal/alert/channel_webhook.go`

- [ ] **Step 1: 实现 `channel_dingtalk.go`**

```go
package alert

import (
    "bytes"
    "context"
    "crypto/hmac"
    "crypto/sha256"
    "encoding/base64"
    "fmt"
    "net/http"
    "net/url"
    "time"

    "github.com/QuantumNous/new-api/common"
)

type dingtalkChannel struct {
    secrets secretGetter
    client  *http.Client
}

func (d *dingtalkChannel) Name() string { return "dingtalk" }

func (d *dingtalkChannel) Send(ctx context.Context, event Event) error {
    webhookURL, err := d.secrets.Get(ctx, "alert.dingtalk.webhook_url")
    if err != nil {
        return fmt.Errorf("dingtalk: get webhook_url: %w", err)
    }
    secret, _ := d.secrets.Get(ctx, "alert.dingtalk.secret")

    finalURL := webhookURL
    if secret != "" {
        ts := time.Now().UnixMilli()
        sign := dingtalkSign(secret, ts)
        finalURL = fmt.Sprintf("%s&timestamp=%d&sign=%s", webhookURL, ts, url.QueryEscape(sign))
    }

    body, _ := common.Marshal(map[string]any{
        "msgtype": "markdown",
        "markdown": map[string]string{
            "title": event.Title,
            "text":  event.Body,
        },
    })

    req, err := http.NewRequestWithContext(ctx, http.MethodPost, finalURL, bytes.NewReader(body))
    if err != nil {
        return err
    }
    req.Header.Set("Content-Type", "application/json")

    resp, err := d.client.Do(req)
    if err != nil {
        return err
    }
    defer resp.Body.Close()
    if resp.StatusCode >= 300 {
        return fmt.Errorf("dingtalk: http %d", resp.StatusCode)
    }
    return nil
}

func dingtalkSign(secret string, tsMs int64) string {
    msg := fmt.Sprintf("%d\n%s", tsMs, secret)
    mac := hmac.New(sha256.New, []byte(secret))
    mac.Write([]byte(msg))
    return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}
```

- [ ] **Step 2: 实现 `channel_email.go`**

```go
package alert

import (
    "context"
    "fmt"
    "net/smtp"
    "strings"
)

// smtpSender 是可 mock 的接口
type smtpSender interface {
    Send(addr, from string, to []string, msg []byte) error
}

type realSMTPSender struct{}

func (r *realSMTPSender) Send(addr, from string, to []string, msg []byte) error {
    return smtp.SendMail(addr, nil, from, to, msg)
}

type emailChannel struct {
    fallback bool
    secrets  secretGetter
    sender   smtpSender
}

func (e *emailChannel) Name() string {
    if e.fallback {
        return "fallback_email"
    }
    return "email"
}

func (e *emailChannel) Send(ctx context.Context, event Event) error {
    prefix := "alert.smtp"
    if e.fallback {
        prefix = "alert.smtp_fallback"
    }
    host, err := e.secrets.Get(ctx, prefix+".host")
    if err != nil {
        return fmt.Errorf("email: get host: %w", err)
    }
    port, _ := e.secrets.Get(ctx, prefix+".port")
    if port == "" {
        port = "587"
    }
    user, _ := e.secrets.Get(ctx, prefix+".user")
    pass, _ := e.secrets.Get(ctx, prefix+".pass")
    from, _ := e.secrets.Get(ctx, prefix+".from")
    if from == "" {
        from = user
    }

    addr := host + ":" + port
    auth := smtp.PlainAuth("", user, pass, host)

    msg := []byte("From: " + from + "\r\n" +
        "To: " + from + "\r\n" +
        "Subject: " + event.Title + "\r\n" +
        "Content-Type: text/plain; charset=utf-8\r\n\r\n" +
        event.Body)

    _ = auth
    _ = strings.TrimSpace

    sender := e.sender
    if sender == nil {
        sender = &realSMTPSender{}
    }
    return sender.Send(addr, from, []string{from}, msg)
}
```

- [ ] **Step 3: 实现 `channel_webhook.go`**

```go
package alert

import (
    "bytes"
    "context"
    "fmt"
    "net/http"
    "time"

    "github.com/QuantumNous/new-api/common"
)

type webhookChannel struct {
    secrets secretGetter
    client  *http.Client
}

func (w *webhookChannel) Name() string { return "webhook" }

func (w *webhookChannel) Send(ctx context.Context, event Event) error {
    webhookURL, err := w.secrets.Get(ctx, "alert.webhook.url")
    if err != nil {
        return fmt.Errorf("webhook: get url: %w", err)
    }
    secret, _ := w.secrets.Get(ctx, "alert.webhook.secret")

    body, _ := common.Marshal(map[string]any{
        "rule_id":  event.RuleID,
        "severity": event.Severity,
        "title":    event.Title,
        "body":     event.Body,
        "ts":       time.Now().Unix(),
    })

    req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(body))
    if err != nil {
        return err
    }
    req.Header.Set("Content-Type", "application/json")
    if secret != "" {
        req.Header.Set("Authorization", secret)
    }

    resp, err := w.client.Do(req)
    if err != nil {
        return err
    }
    defer resp.Body.Close()
    if resp.StatusCode >= 300 {
        return fmt.Errorf("webhook: http %d", resp.StatusCode)
    }
    return nil
}
```

- [ ] **Step 4: 修改 `ops-site/internal/alert/bootstrap.go`** — registerChannels 传入真实实例

```go
func registerChannels(db *gorm.DB, secrets secretGetter, timeoutSec int) {
    hc := &http.Client{Timeout: time.Duration(timeoutSec) * time.Second}
    Register("dingtalk", &dingtalkChannel{secrets: secrets, client: hc})
    Register("email", &emailChannel{fallback: false, secrets: secrets})
    Register("webhook", &webhookChannel{secrets: secrets, client: hc})
    Register("fallback_email", &emailChannel{fallback: true, secrets: secrets})
}
```

需要在 bootstrap.go 加 import `"net/http"` 和 `"time"`。

- [ ] **Step 5: 编译验证**

```bash
cd ops-site && go build ./internal/alert/...
```

Expected: 无错误

- [ ] **Step 6: Commit**

```bash
git add ops-site/internal/alert/
git commit -m "feat(alert): implement dingtalk/email/webhook channel adapters"
```

---

## Task 5：config + alert.Init + main.go 接入

**Files:**
- Modify: `ops-site/internal/config/config.go`
- Modify: `ops-site/internal/alert/bootstrap.go`
- Modify: `ops-site/cmd/ops-site/main.go`
- Modify: `ops-site/.env.example`

- [ ] **Step 1: 修改 `ops-site/internal/config/config.go`** — 追加 Alert 子结构

在 `Config` struct 末尾追加：
```go
// alert dispatcher (Story 0.7)
Alert AlertConfig
```

在文件末尾追加新 struct + Load 中的赋值：
```go
type AlertConfig struct {
    DefaultChannels    []string // OPS_SITE_ALERT_DEFAULT_CHANNELS, CSV, 默认 ["dingtalk"]
    DedupWindowSec     int      // OPS_SITE_ALERT_DEDUP_WINDOW_SEC, 默认 900
    TimeoutSec         int      // OPS_SITE_ALERT_TIMEOUT_SEC, 默认 5
    FallbackSMTPHost   string   // OPS_SITE_ALERT_FALLBACK_SMTP_HOST
    FallbackSMTPPort   string   // OPS_SITE_ALERT_FALLBACK_SMTP_PORT, 默认 "587"
    FallbackSMTPUser   string   // OPS_SITE_ALERT_FALLBACK_SMTP_USER
}
```

在 `Load()` 的 `cfg := &Config{...}` 内追加：
```go
Alert: AlertConfig{
    DefaultChannels:  strings.Split(getEnv("OPS_SITE_ALERT_DEFAULT_CHANNELS", "dingtalk"), ","),
    DedupWindowSec:   getEnvInt("OPS_SITE_ALERT_DEDUP_WINDOW_SEC", 900),
    TimeoutSec:       getEnvInt("OPS_SITE_ALERT_TIMEOUT_SEC", 5),
    FallbackSMTPHost: getEnv("OPS_SITE_ALERT_FALLBACK_SMTP_HOST", ""),
    FallbackSMTPPort: getEnv("OPS_SITE_ALERT_FALLBACK_SMTP_PORT", "587"),
    FallbackSMTPUser: getEnv("OPS_SITE_ALERT_FALLBACK_SMTP_USER", ""),
},
```

在 `validate()` 末尾追加：
```go
if c.Alert.DedupWindowSec <= 0 {
    return fmt.Errorf("OPS_SITE_ALERT_DEDUP_WINDOW_SEC must be > 0")
}
if c.Alert.TimeoutSec <= 0 {
    return fmt.Errorf("OPS_SITE_ALERT_TIMEOUT_SEC must be > 0")
}
if c.Mode == "prod" && c.Alert.FallbackSMTPHost == "" {
    return fmt.Errorf("OPS_SITE_ALERT_FALLBACK_SMTP_HOST required in prod mode (R5 safeguard)")
}
```

- [ ] **Step 2: 修改 `ops-site/internal/alert/bootstrap.go`** — 完整 Init 函数

```go
package alert

import (
    "context"
    "fmt"
    "log"
    "net/http"
    "time"

    "gorm.io/gorm"
)

// Init 初始化全局 dispatcher，必须在 cron.Init 之前调用
func Init(db *gorm.DB, secrets secretGetter, defaultChannels []string, dedupWindowSec, timeoutSec int) {
    globalDispatcher = &dispatcher{
        db:              db,
        secrets:         secrets,
        dedupWindowSec:  dedupWindowSec,
        timeoutSec:      timeoutSec,
        defaultChannels: defaultChannels,
    }
    registerChannels(db, secrets, timeoutSec)
}

func registerChannels(_ *gorm.DB, secrets secretGetter, timeoutSec int) {
    hc := &http.Client{Timeout: time.Duration(timeoutSec) * time.Second}
    Register("dingtalk", &dingtalkChannel{secrets: secrets, client: hc})
    Register("email", &emailChannel{fallback: false, secrets: secrets})
    Register("webhook", &webhookChannel{secrets: secrets, client: hc})
    Register("fallback_email", &emailChannel{fallback: true, secrets: secrets})
}

// ScanAlertRuleParamsAtStartup 检查 alert_rule.params 中不含 secret key
func ScanAlertRuleParamsAtStartup(ctx context.Context, db *gorm.DB) {
    var params []string
    db.WithContext(ctx).Model(&struct{ Params string }{}).
        Table("alert_rule").Pluck("params", &params)
    sensitiveKeys := []string{"webhook_url", "smtp_pass", "secret"}
    for _, p := range params {
        for _, k := range sensitiveKeys {
            if contains(p, k) {
                log.Fatalf("[alert] FAIL-FAST: alert_rule.params contains sensitive key %q — move to secret-store", k)
            }
        }
    }
}

func contains(s, sub string) bool {
    return fmt.Sprintf("%s", s) != "" && len(s) >= len(sub) &&
        func() bool {
            for i := 0; i <= len(s)-len(sub); i++ {
                if s[i:i+len(sub)] == sub {
                    return true
                }
            }
            return false
        }()
}
```

> 注意：`contains` 可用 `strings.Contains` 替代，直接用标准库更简洁，此处仅示意。

- [ ] **Step 3: 修改 `ops-site/cmd/ops-site/main.go`** — 接入 alert.Init

在 `audit.Init(db)` 之后、`cron.Init(db, cfg)` 之前插入：
```go
// 初始化 secret manager
secretMgr := secret.New(db, []byte(cfg.SecretKey))

// 初始化 alert dispatcher（必须在 cron 之前）
alert.Init(db, secretMgr, cfg.Alert.DefaultChannels, cfg.Alert.DedupWindowSec, cfg.Alert.TimeoutSec)
log.Printf("[alert] dispatcher ready (default_channels=%v, dedup_window=%ds, fallback_smtp=%s)",
    cfg.Alert.DefaultChannels, cfg.Alert.DedupWindowSec, cfg.Alert.FallbackSMTPHost)
alert.ScanAlertRuleParamsAtStartup(context.Background(), db)
```

同时删除 `alerter := alert.New()` 以及 `cron.Init(db, alerter, cfg)` 里的 `alerter` 参数：
```go
cron.Init(db, cfg)
```

增加 import：
```go
"github.com/QuantumNous/new-api/ops-site/internal/secret"
```

- [ ] **Step 4: 追加 `.env.example`**

在文件末尾追加：
```
# alert dispatcher (story 0.7)
OPS_SITE_ALERT_DEFAULT_CHANNELS=dingtalk
OPS_SITE_ALERT_DEDUP_WINDOW_SEC=900
OPS_SITE_ALERT_TIMEOUT_SEC=5
# 兜底邮件（独立 SMTP，不与主邮件共享）
OPS_SITE_ALERT_FALLBACK_SMTP_HOST=
OPS_SITE_ALERT_FALLBACK_SMTP_PORT=587
OPS_SITE_ALERT_FALLBACK_SMTP_USER=
# 钉钉 / 主 SMTP / webhook 凭据走 secret-store，禁止写在 .env
```

- [ ] **Step 5: 完整编译**

```bash
cd ops-site && go build ./...
```

Expected: 无错误

- [ ] **Step 6: Commit**

```bash
git add ops-site/internal/config/ ops-site/internal/alert/ ops-site/cmd/ops-site/main.go ops-site/.env.example
git commit -m "feat(alert): wire alert.Init into startup + add AlertConfig struct"
```

---

## Task 6：bootstrap-alert-secrets cobra 子命令

**Files:**
- Create: `ops-site/cmd/ops-site/bootstrap_alert_secrets.go`
- Modify: `ops-site/cmd/ops-site/main.go` — 注册新子命令

- [ ] **Step 1: 创建 `ops-site/cmd/ops-site/bootstrap_alert_secrets.go`**

```go
package main

import (
    "context"
    "fmt"
    "os"
    "time"

    "github.com/spf13/cobra"
    "github.com/QuantumNous/new-api/ops-site/internal/config"
    "github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
    "github.com/QuantumNous/new-api/ops-site/internal/secret"
)

var bootstrapAlertSecretsCmd = &cobra.Command{
    Use:   "bootstrap-alert-secrets",
    Short: "Bootstrap alert channel secrets into secret_store",
    RunE: func(cmd *cobra.Command, args []string) error {
        cfg, err := config.Load()
        if err != nil {
            return fmt.Errorf("load config: %w", err)
        }
        db, err := opsdb.Open(cfg)
        if err != nil {
            return fmt.Errorf("opsdb open: %w", err)
        }
        if _, err := opsdb.Migrate(db, opsdb.MigrationsFS); err != nil {
            return fmt.Errorf("migrate: %w", err)
        }
        mgr := secret.New(db, []byte(cfg.SecretKey))

        ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
        defer cancel()

        pairs := map[string]string{
            "alert.dingtalk.webhook_url":  os.Getenv("OPS_SITE_BOOTSTRAP_DINGTALK_WEBHOOK_URL"),
            "alert.dingtalk.secret":       os.Getenv("OPS_SITE_BOOTSTRAP_DINGTALK_SECRET"),
            "alert.smtp.host":             os.Getenv("OPS_SITE_BOOTSTRAP_SMTP_HOST"),
            "alert.smtp.port":             os.Getenv("OPS_SITE_BOOTSTRAP_SMTP_PORT"),
            "alert.smtp.user":             os.Getenv("OPS_SITE_BOOTSTRAP_SMTP_USER"),
            "alert.smtp.pass":             os.Getenv("OPS_SITE_BOOTSTRAP_SMTP_PASS"),
            "alert.smtp.from":             os.Getenv("OPS_SITE_BOOTSTRAP_SMTP_FROM"),
            "alert.smtp_fallback.host":    os.Getenv("OPS_SITE_BOOTSTRAP_FALLBACK_SMTP_HOST"),
            "alert.smtp_fallback.port":    os.Getenv("OPS_SITE_BOOTSTRAP_FALLBACK_SMTP_PORT"),
            "alert.smtp_fallback.user":    os.Getenv("OPS_SITE_BOOTSTRAP_FALLBACK_SMTP_USER"),
            "alert.smtp_fallback.pass":    os.Getenv("OPS_SITE_BOOTSTRAP_FALLBACK_SMTP_PASS"),
            "alert.smtp_fallback.from":    os.Getenv("OPS_SITE_BOOTSTRAP_FALLBACK_SMTP_FROM"),
            "alert.webhook.url":           os.Getenv("OPS_SITE_BOOTSTRAP_WEBHOOK_URL"),
            "alert.webhook.secret":        os.Getenv("OPS_SITE_BOOTSTRAP_WEBHOOK_SECRET"),
        }

        created, updated := 0, 0
        for name, val := range pairs {
            if val == "" {
                continue
            }
            existing, err := mgr.Get(ctx, name)
            if err == nil && existing == val {
                continue
            }
            if err := mgr.Set(ctx, name, val); err != nil {
                return fmt.Errorf("set %s: %w", name, err)
            }
            if existing == "" {
                created++
            } else {
                updated++
            }
        }
        fmt.Printf("bootstrap-alert-secrets: created=%d, updated=%d\n", created, updated)
        return nil
    },
}
```

- [ ] **Step 2: 修改 `ops-site/cmd/ops-site/main.go`** — init() 注册子命令

```go
func init() {
    rootCmd.AddCommand(serveCmd)
    rootCmd.AddCommand(bootstrapCmd)
    rootCmd.AddCommand(bootstrapAlertSecretsCmd) // 追加这行
}
```

- [ ] **Step 3: 编译验证**

```bash
cd ops-site && go build ./cmd/ops-site && ./bin/ops-site bootstrap-alert-secrets --help
```

Expected: 显示 Usage 说明

- [ ] **Step 4: Commit**

```bash
git add ops-site/cmd/ops-site/bootstrap_alert_secrets.go ops-site/cmd/ops-site/main.go
git commit -m "feat(alert): add bootstrap-alert-secrets cobra subcommand"
```

---

## Task 7：alert_rule CRUD — 后端三层

**Files:**
- Create: `ops-site/internal/service/alert_rule/service.go`
- Create: `ops-site/internal/handler/alert_rule/list.go`
- Create: `ops-site/internal/handler/alert_rule/create.go`
- Create: `ops-site/internal/handler/alert_rule/update.go`
- Create: `ops-site/internal/handler/alert_rule/delete.go`
- Modify: `ops-site/internal/server/server.go`

- [ ] **Step 1: 创建 `ops-site/internal/service/alert_rule/service.go`**

```go
package alertrule

import (
    "context"
    "encoding/json"

    "gorm.io/gorm"

    "github.com/QuantumNous/new-api/ops-site/internal/audit"
    "github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

type Service struct{ db *gorm.DB }

func New(db *gorm.DB) *Service { return &Service{db: db} }

var validChannels = map[string]bool{
    "dingtalk": true, "email": true, "webhook": true, "fallback_email": true,
}

func validateChannels(channels []string) bool {
    for _, c := range channels {
        if !validChannels[c] {
            return false
        }
    }
    return true
}

func (s *Service) List(ctx context.Context, enabled *bool, kind string) ([]opsdb.AlertRule, int64, error) {
    return opsdb.ListAlertRules(ctx, s.db, opsdb.AlertRuleFilter{Enabled: enabled, Kind: kind})
}

func (s *Service) Create(ctx context.Context, uid int, r *opsdb.AlertRule) error {
    if err := audit.Write(ctx, audit.Entry{
        Actor: audit.UserActor(uid), Action: "alert_rule.create",
        ObjectType: "alert_rule", After: r,
    }); err != nil {
        return err
    }
    return opsdb.CreateAlertRule(ctx, s.db, r)
}

func (s *Service) Update(ctx context.Context, uid int, id int64, fields map[string]any) error {
    old, err := opsdb.GetAlertRule(ctx, s.db, id)
    if err != nil {
        return err
    }
    if err := audit.Write(ctx, audit.Entry{
        Actor: audit.UserActor(uid), Action: "alert_rule.update",
        ObjectType: "alert_rule", ObjectID: id, Before: old, After: fields,
    }); err != nil {
        return err
    }
    return opsdb.UpdateAlertRule(ctx, s.db, id, fields)
}

func (s *Service) Delete(ctx context.Context, uid int, id int64) error {
    old, err := opsdb.GetAlertRule(ctx, s.db, id)
    if err != nil {
        return err
    }
    if err := audit.Write(ctx, audit.Entry{
        Actor: audit.UserActor(uid), Action: "alert_rule.delete",
        ObjectType: "alert_rule", ObjectID: id, Before: old,
    }); err != nil {
        return err
    }
    return opsdb.SoftDeleteAlertRule(ctx, s.db, id)
}

func channelsToJSON(channels []string) (string, error) {
    b, err := json.Marshal(channels)
    return string(b), err
}

func channelsFromJSON(s string) ([]string, error) {
    var out []string
    return out, json.Unmarshal([]byte(s), &out)
}
```

> 先确认 `audit.Entry` 和 `audit.UserActor` 的签名 — 从 Story 0.6 代码读取：
> ```bash
> grep -n "type Entry\|func UserActor\|func Write" ops-site/internal/audit/*.go
> ```

- [ ] **Step 2: 查阅 audit 包签名（必做）**

```bash
grep -n "type Entry\|func UserActor\|func Write" /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site/internal/audit/*.go
```

按实际签名调整 service.go 中的调用。

- [ ] **Step 3: 创建 4 个 handler 文件**

`ops-site/internal/handler/alert_rule/list.go`:
```go
package alertrulehandler

import (
    "net/http"

    "github.com/gin-gonic/gin"
    "gorm.io/gorm"

    svc "github.com/QuantumNous/new-api/ops-site/internal/service/alert_rule"
)

type Handler struct{ svc *svc.Service }

func New(db *gorm.DB) *Handler { return &Handler{svc: svc.New(db)} }

func (h *Handler) List(c *gin.Context) {
    var q struct {
        Enabled *bool  `form:"enabled"`
        Kind    string `form:"kind"`
    }
    _ = c.ShouldBindQuery(&q)
    items, total, err := h.svc.List(c.Request.Context(), q.Enabled, q.Kind)
    if err != nil {
        c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
        return
    }
    c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"items": items, "total": total}})
}
```

`ops-site/internal/handler/alert_rule/create.go`:
```go
package alertrulehandler

import (
    "encoding/json"
    "net/http"

    "github.com/gin-gonic/gin"

    "github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

type createReq struct {
    Name          string   `json:"name" binding:"required"`
    Kind          string   `json:"kind" binding:"required"`
    Params        string   `json:"params"`
    Channels      []string `json:"channels" binding:"required"`
    DedupWindowSec int     `json:"dedup_window_sec"`
    Enabled        bool    `json:"enabled"`
}

func (h *Handler) Create(c *gin.Context) {
    var req createReq
    if err := c.ShouldBindJSON(&req); err != nil {
        c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
        return
    }
    if !validateChannels(req.Channels) {
        c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "param_invalid: invalid channel name"})
        return
    }
    chJSON, _ := json.Marshal(req.Channels)
    rule := &opsdb.AlertRule{
        Name: req.Name, Kind: req.Kind, Params: req.Params,
        Channels: string(chJSON), DedupWindowSec: req.DedupWindowSec, Enabled: req.Enabled,
    }
    uid, _ := c.Get("id")
    if err := h.svc.Create(c.Request.Context(), uid.(int), rule); err != nil {
        c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
        return
    }
    c.JSON(http.StatusOK, gin.H{"success": true, "data": rule})
}

func validateChannels(chs []string) bool {
    valid := map[string]bool{"dingtalk": true, "email": true, "webhook": true, "fallback_email": true}
    for _, c := range chs {
        if !valid[c] { return false }
    }
    return true
}
```

`ops-site/internal/handler/alert_rule/update.go`:
```go
package alertrulehandler

import (
    "encoding/json"
    "net/http"
    "strconv"

    "github.com/gin-gonic/gin"
)

func (h *Handler) Update(c *gin.Context) {
    id, err := strconv.ParseInt(c.Param("id"), 10, 64)
    if err != nil {
        c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid id"})
        return
    }
    var req createReq
    if err := c.ShouldBindJSON(&req); err != nil {
        c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
        return
    }
    if !validateChannels(req.Channels) {
        c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "param_invalid: invalid channel name"})
        return
    }
    chJSON, _ := json.Marshal(req.Channels)
    fields := map[string]any{
        "name": req.Name, "kind": req.Kind, "params": req.Params,
        "channels": string(chJSON), "dedup_window_sec": req.DedupWindowSec, "enabled": req.Enabled,
    }
    uid, _ := c.Get("id")
    if err := h.svc.Update(c.Request.Context(), uid.(int), id, fields); err != nil {
        c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
        return
    }
    c.JSON(http.StatusOK, gin.H{"success": true})
}
```

`ops-site/internal/handler/alert_rule/delete.go`:
```go
package alertrulehandler

import (
    "net/http"
    "strconv"

    "github.com/gin-gonic/gin"
)

func (h *Handler) Delete(c *gin.Context) {
    id, err := strconv.ParseInt(c.Param("id"), 10, 64)
    if err != nil {
        c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid id"})
        return
    }
    uid, _ := c.Get("id")
    if err := h.svc.Delete(c.Request.Context(), uid.(int), id); err != nil {
        c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
        return
    }
    c.JSON(http.StatusOK, gin.H{"success": true})
}
```

- [ ] **Step 4: 修改 `ops-site/internal/server/server.go`** — 注册 4 条路由

在 `auditH` 注册之后追加：
```go
import alertrulehandler "github.com/QuantumNous/new-api/ops-site/internal/handler/alert_rule"

// 在 NewRouter 函数内 api group 下追加：
alertRuleH := alertrulehandler.New(db)
api.GET("/alert-rules", stubAdminAuth(), alertRuleH.List)
api.POST("/alert-rules", stubAdminAuth(), alertRuleH.Create)
api.PUT("/alert-rules/:id", stubAdminAuth(), alertRuleH.Update)
api.DELETE("/alert-rules/:id", stubAdminAuth(), alertRuleH.Delete)
```

- [ ] **Step 5: 编译验证**

```bash
cd ops-site && go build ./...
```

- [ ] **Step 6: Commit**

```bash
git add ops-site/internal/service/ ops-site/internal/handler/alert_rule/ ops-site/internal/server/server.go
git commit -m "feat(alert): add alert_rule CRUD — handler/service/repo three-layer"
```

---

## Task 8：dispatcher 单测（AC-7）

**Files:**
- Create: `ops-site/internal/alert/dispatcher_test.go`
- Create: `ops-site/internal/alert/channel_dingtalk_test.go`
- Create: `ops-site/internal/alert/channel_email_test.go`

- [ ] **Step 1: 创建 `ops-site/internal/alert/dispatcher_test.go`**

```go
package alert_test

import (
    "context"
    "encoding/json"
    "net/http"
    "net/http/httptest"
    "testing"
    "time"

    "gorm.io/gorm"

    "github.com/QuantumNous/new-api/ops-site/internal/alert"
    "github.com/QuantumNous/new-api/ops-site/internal/config"
    "github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

// mockSecrets 为测试提供内存 secret
type mockSecrets map[string]string

func (m mockSecrets) Get(_ context.Context, name string) (string, error) {
    if v, ok := m[name]; ok { return v, nil }
    return "", nil
}

func openTestDB(t *testing.T) *gorm.DB {
    t.Helper()
    db, err := opsdb.Open(&config.Config{DBPath: ":memory:", Mode: "dev", SecretKey: "test-key-32-bytes-padding-xxxxx"})
    if err != nil { t.Fatal(err) }
    if _, err := opsdb.Migrate(db, opsdb.MigrationsFS); err != nil { t.Fatal(err) }
    return db
}

func initTestDispatcher(db *gorm.DB, secrets alert.TestSecretGetter) {
    alert.InitForTest(db, secrets, []string{"dingtalk"}, 900, 5)
}

// --- Test 1: happy path 钉钉 ---
func TestDispatcher_HappyPath_Dingtalk(t *testing.T) {
    received := false
    srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        received = true
        var body map[string]any
        _ = json.NewDecoder(r.Body).Decode(&body)
        if body["msgtype"] != "markdown" { t.Error("want msgtype=markdown") }
        w.WriteHeader(200)
    }))
    defer srv.Close()

    db := openTestDB(t)
    secrets := mockSecrets{"alert.dingtalk.webhook_url": srv.URL}
    initTestDispatcher(db, secrets)

    err := alert.Send(context.Background(), alert.Event{
        Channels: []string{"dingtalk"},
        Title: "test", Body: "body", DedupKey: "k1",
    })
    if err != nil { t.Fatal(err) }
    if !received { t.Fatal("dingtalk mock not called") }

    var count int64
    db.Model(&opsdb.AlertHistory{}).Where("dedup_key = ? AND ok = true", "k1").Count(&count)
    if count != 1 { t.Fatalf("want 1 history row, got %d", count) }
}

// --- Test 4: dedup 命中 ---
func TestDispatcher_Dedup(t *testing.T) {
    calls := 0
    srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        calls++
        w.WriteHeader(200)
    }))
    defer srv.Close()

    db := openTestDB(t)
    secrets := mockSecrets{"alert.dingtalk.webhook_url": srv.URL}
    initTestDispatcher(db, secrets)

    ev := alert.Event{Channels: []string{"dingtalk"}, Title: "t", Body: "b", DedupKey: "dedup-k"}
    _ = alert.Send(context.Background(), ev)
    _ = alert.Send(context.Background(), ev)

    if calls != 1 { t.Fatalf("want 1 HTTP call, got %d", calls) }
    var suppressed int64
    db.Model(&opsdb.AlertHistory{}).Where("dedup_key = ? AND ok = false AND err_msg = ?", "dedup-k", "suppressed by dedup window").Count(&suppressed)
    if suppressed != 1 { t.Fatalf("want 1 suppressed row, got %d", suppressed) }
}

// --- Test 5: fallback_email 跳过 dedup ---
func TestDispatcher_FallbackEmail_SkipsDedup(t *testing.T) {
    calls := 0
    var mockSMTP alert.MockSMTPSender = func(addr, from string, to []string, msg []byte) error {
        calls++
        return nil
    }
    db := openTestDB(t)
    secrets := mockSecrets{
        "alert.smtp_fallback.host": "localhost",
        "alert.smtp_fallback.user": "test@test.com",
    }
    alert.InitForTest(db, secrets, []string{"fallback_email"}, 900, 5)
    alert.SetMockSMTP(mockSMTP) // 注入 mock

    ev := alert.Event{Channels: []string{"fallback_email"}, Title: "t", Body: "b", DedupKey: "fb-key"}
    _ = alert.Send(context.Background(), ev)
    _ = alert.Send(context.Background(), ev)
    if calls != 2 { t.Fatalf("fallback_email should skip dedup, want 2 calls, got %d", calls) }
}

// --- Test 6: partial failure ---
func TestDispatcher_PartialFailure(t *testing.T) {
    goodSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
    defer goodSrv.Close()
    badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
    defer badSrv.Close()

    db := openTestDB(t)
    secrets := mockSecrets{
        "alert.dingtalk.webhook_url": goodSrv.URL,
        "alert.webhook.url":          badSrv.URL,
    }
    initTestDispatcher(db, secrets)

    err := alert.Send(context.Background(), alert.Event{
        Channels: []string{"dingtalk", "webhook"}, Title: "t", Body: "b", DedupKey: "pf-key",
    })
    if err == nil { t.Fatal("want partial failure error") }

    var ok, fail int64
    db.Model(&opsdb.AlertHistory{}).Where("dedup_key = ? AND ok = true", "pf-key").Count(&ok)
    db.Model(&opsdb.AlertHistory{}).Where("dedup_key = ? AND ok = false", "pf-key").Count(&fail)
    if ok != 1 || fail != 1 { t.Fatalf("want 1 ok + 1 fail, got ok=%d fail=%d", ok, fail) }
    _ = time.Now() // suppress unused import
}

// --- Test 7: all fail ---
func TestDispatcher_AllFail(t *testing.T) {
    badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
    defer badSrv.Close()

    db := openTestDB(t)
    secrets := mockSecrets{"alert.dingtalk.webhook_url": badSrv.URL}
    initTestDispatcher(db, secrets)

    err := alert.Send(context.Background(), alert.Event{
        Channels: []string{"dingtalk"}, Title: "t", Body: "b", DedupKey: "af-key",
    })
    if err == nil { t.Fatal("want all-fail error") }
}
```

> `alert.InitForTest`、`alert.TestSecretGetter`、`alert.MockSMTPSender`、`alert.SetMockSMTP` 是测试辅助，需在 `dispatcher.go` 或单独 `export_test.go` 暴露。见 Step 2。

- [ ] **Step 2: 创建 `ops-site/internal/alert/export_test.go`** — 暴露测试接口

```go
//go:build !production
package alert

// TestSecretGetter 别名，供外部测试包用
type TestSecretGetter = secretGetter

// InitForTest 包装 Init，供测试注入 mock
func InitForTest(db interface{ WithContext(ctx interface{}) interface{} }, secrets secretGetter, defaultChannels []string, dedupWindowSec, timeoutSec int) {
    // 实际调用需要 *gorm.DB，这里用真实签名
}

// MockSMTPSender 类型别名
type MockSMTPSender func(addr, from string, to []string, msg []byte) error

func (m MockSMTPSender) Send(addr, from string, to []string, msg []byte) error { return m(addr, from, to, msg) }

// SetMockSMTP 替换全局 emailChannel 的 sender（测试专用）
func SetMockSMTP(mock MockSMTPSender) {
    mu.Lock()
    defer mu.Unlock()
    if ch, ok := channels["fallback_email"].(*emailChannel); ok {
        ch.sender = mock
    }
    if ch, ok := channels["email"].(*emailChannel); ok {
        ch.sender = mock
    }
}
```

> `export_test.go` 的实际内容需配合 dispatcher.go 的包私有类型调整。简化方案：把 `InitForTest` 直接调 `Init`，用 `*gorm.DB` 真实类型。

正确的 `export_test.go`（无泛型伪代码）：
```go
package alert

import "gorm.io/gorm"

type TestSecretGetter = secretGetter

func InitForTest(db *gorm.DB, secrets secretGetter, defaultChannels []string, dedupWindowSec, timeoutSec int) {
    Init(db, secrets, defaultChannels, dedupWindowSec, timeoutSec)
}

type MockSMTPSender func(addr, from string, to []string, msg []byte) error

func (m MockSMTPSender) Send(addr, from string, to []string, msg []byte) error { return m(addr, from, to, msg) }

func SetMockSMTP(mock MockSMTPSender) {
    mu.Lock()
    defer mu.Unlock()
    if ch, ok := channels["fallback_email"].(*emailChannel); ok { ch.sender = mock }
    if ch, ok := channels["email"].(*emailChannel); ok { ch.sender = mock }
}
```

- [ ] **Step 3: 创建 `ops-site/internal/alert/channel_dingtalk_test.go`**

```go
package alert

import (
    "testing"
    "time"
)

func TestDingtalkSign(t *testing.T) {
    // 钉钉官方样例：secret="SEC...", timestamp=1622427132153
    // 签名结果可用钉钉文档提供的在线工具验证
    ts := int64(1622427132153)
    secret := "SECtest"
    sign := dingtalkSign(secret, ts)
    if sign == "" {
        t.Fatal("sign should not be empty")
    }
    // 同参数两次调用结果一致
    sign2 := dingtalkSign(secret, ts)
    if sign != sign2 {
        t.Fatal("sign should be deterministic")
    }
    // 不同 timestamp 结果不同
    sign3 := dingtalkSign(secret, ts+1)
    if sign == sign3 {
        t.Fatal("sign should differ for different timestamps")
    }
    _ = time.Now()
}
```

- [ ] **Step 4: 创建 `ops-site/internal/alert/channel_email_test.go`**

```go
package alert

import (
    "context"
    "testing"
)

func TestEmailChannel_MainVsFallback(t *testing.T) {
    var capturedAddr string
    mockSender := MockSMTPSender(func(addr, from string, to []string, msg []byte) error {
        capturedAddr = addr
        return nil
    })

    secrets := map[string]string{
        "alert.smtp.host":          "main.smtp:587",
        "alert.smtp_fallback.host": "fallback.smtp:587",
    }
    mockGet := func(ctx context.Context, name string) (string, error) {
        return secrets[name], nil
    }

    mainCh := &emailChannel{fallback: false, secrets: secretGetterFunc(mockGet), sender: mockSender}
    _ = mainCh.Send(context.Background(), Event{Title: "t", Body: "b"})
    if capturedAddr != "main.smtp:587" {
        t.Fatalf("want main.smtp:587, got %s", capturedAddr)
    }

    fbCh := &emailChannel{fallback: true, secrets: secretGetterFunc(mockGet), sender: mockSender}
    _ = fbCh.Send(context.Background(), Event{Title: "t", Body: "b"})
    if capturedAddr != "fallback.smtp:587" {
        t.Fatalf("want fallback.smtp:587, got %s", capturedAddr)
    }
}

// secretGetterFunc 适配函数类型实现 secretGetter 接口
type secretGetterFunc func(ctx context.Context, name string) (string, error)
func (f secretGetterFunc) Get(ctx context.Context, name string) (string, error) { return f(ctx, name) }
```

- [ ] **Step 5: 运行所有 alert 测试**

```bash
cd ops-site && go test -race ./internal/alert/... -v 2>&1 | tail -30
```

Expected: 至少 5 个 PASS（SMTP mock 相关的 2 个可能需要 Step 2 的 SetMockSMTP 机制完善后才全通）

- [ ] **Step 6: Commit**

```bash
git add ops-site/internal/alert/
git commit -m "test(alert): add dispatcher tests — dedup, partial-fail, fallback-email, dingtalk sign"
```

---

## Task 9：静态扫描脚本

**Files:**
- Create: `ops-site/scripts/check_alert_dispatcher_only.sh`
- Modify: `ops-site/scripts/build.sh`

- [ ] **Step 1: 创建 `ops-site/scripts/check_alert_dispatcher_only.sh`**

```bash
#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

FAIL=0

# 检查 1：internal/alert/ 外的 .go 文件不得 import "net/smtp"
result=$(grep -rn '"net/smtp"' --include="*.go" . \
    --exclude-dir=vendor \
    | grep -v "internal/alert/" || true)
if [ -n "$result" ]; then
    echo "ERROR: direct import net/smtp outside internal/alert/:"
    echo "$result"
    FAIL=1
fi

# 检查 2：任何 .go 文件不得 hardcode oapi.dingtalk.com（除 channel_dingtalk.go）
result=$(grep -rn "oapi.dingtalk.com" --include="*.go" . \
    --exclude-dir=vendor \
    | grep -v "internal/alert/channel_dingtalk.go" || true)
if [ -n "$result" ]; then
    echo "ERROR: hardcoded oapi.dingtalk.com outside channel_dingtalk.go:"
    echo "$result"
    FAIL=1
fi

# 检查 3：除 channel_webhook.go 外不得有拼接 alert/webhook 的 http.Post
result=$(grep -rn 'http\.Post.*alert\|http\.Post.*webhook' --include="*.go" . \
    --exclude-dir=vendor \
    | grep -v "internal/alert/channel_webhook.go" || true)
if [ -n "$result" ]; then
    echo "ERROR: raw http.Post to alert/webhook URL outside channel_webhook.go:"
    echo "$result"
    FAIL=1
fi

if [ $FAIL -ne 0 ]; then
    exit 1
fi
echo "check_alert_dispatcher_only: OK"
```

- [ ] **Step 2: 修改 `ops-site/scripts/build.sh`** — 在第 6 行（check_no_ticker.sh 之前）追加：

```bash
# 铁律 6 静态扫描：告警必经 dispatcher（Story 0.7）
bash ./scripts/check_alert_dispatcher_only.sh
```

- [ ] **Step 3: 验证脚本正常退出**

```bash
cd ops-site && bash scripts/check_alert_dispatcher_only.sh
```

Expected: `check_alert_dispatcher_only: OK`

- [ ] **Step 4: 验证脚本能发现违规（故意注入 + 恢复）**

```bash
# 在 internal/handler/audit/list.go 临时加一行 import "net/smtp"
echo 'import _ "net/smtp"' >> ops-site/internal/handler/audit/list.go
cd ops-site && bash scripts/check_alert_dispatcher_only.sh && echo "SHOULD HAVE FAILED" || echo "correctly detected"
# 恢复
git checkout ops-site/internal/handler/audit/list.go
```

Expected: `correctly detected`

- [ ] **Step 5: Commit**

```bash
git add ops-site/scripts/check_alert_dispatcher_only.sh ops-site/scripts/build.sh
git commit -m "feat(alert): add check_alert_dispatcher_only.sh static guard"
```

---

## Task 10：前端 `/alert-config` 页面

**注意：** `__root.tsx` sidebar 里已有注释掉的 `alert-config` 入口，本 task 启用它。

**Files:**
- Create: `ops-site/web/src/features/alert/api.ts`
- Create: `ops-site/web/src/routes/_admin/alert-config/index.tsx`
- Modify: `ops-site/web/src/routes/__root.tsx`

- [ ] **Step 1: 创建 `ops-site/web/src/features/alert/api.ts`**

```typescript
export interface AlertRule {
  id: number
  name: string
  enabled: boolean
  kind: string
  params: string
  channels: string[]
  dedup_window_sec: number
  created_at: string
  updated_at: string
}

export interface AlertRuleInput {
  name: string
  kind: string
  params: string
  channels: string[]
  dedup_window_sec: number
  enabled: boolean
}

const BASE = '/api/alert-rules'

async function request<T>(url: string, opts?: RequestInit): Promise<T> {
  const res = await fetch(url, { headers: { 'Content-Type': 'application/json' }, ...opts })
  const json = await res.json()
  if (!json.success) throw new Error(json.message ?? 'request failed')
  return json.data as T
}

export const alertApi = {
  list: () => request<{ items: AlertRule[]; total: number }>(BASE),
  create: (data: AlertRuleInput) => request<AlertRule>(BASE, { method: 'POST', body: JSON.stringify(data) }),
  update: (id: number, data: AlertRuleInput) =>
    request<void>(`${BASE}/${id}`, { method: 'PUT', body: JSON.stringify(data) }),
  delete: (id: number) => request<void>(`${BASE}/${id}`, { method: 'DELETE' }),
}
```

- [ ] **Step 2: 创建 `ops-site/web/src/routes/_admin/alert-config/index.tsx`**

```typescript
import { createFileRoute } from '@tanstack/react-router'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { alertApi, type AlertRule, type AlertRuleInput } from '../../../features/alert/api'
import { notify } from '../../../lib/notify'

export const Route = createFileRoute('/_admin/alert-config')({
  component: AlertConfigPage,
})

const CHANNELS = ['dingtalk', 'email', 'webhook', 'fallback_email'] as const

function AlertConfigPage() {
  const qc = useQueryClient()
  const { data, isLoading } = useQuery({ queryKey: ['alert-rules'], queryFn: alertApi.list })
  const [editing, setEditing] = useState<AlertRule | null | 'new'>(null)

  const createMut = useMutation({
    mutationFn: alertApi.create,
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['alert-rules'] }); setEditing(null) },
    onError: (e: Error) => notify.error(e.message),
  })
  const updateMut = useMutation({
    mutationFn: ({ id, data }: { id: number; data: AlertRuleInput }) => alertApi.update(id, data),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['alert-rules'] }); setEditing(null) },
    onError: (e: Error) => notify.error(e.message),
  })
  const deleteMut = useMutation({
    mutationFn: alertApi.delete,
    onSuccess: () => qc.invalidateQueries({ queryKey: ['alert-rules'] }),
    onError: (e: Error) => notify.error(e.message),
  })

  const items = data?.items ?? []

  return (
    <div className="min-h-screen bg-slate-50 p-8">
      <div className="max-w-5xl mx-auto">
        <div className="flex justify-between items-center mb-6">
          <h1 className="text-2xl font-bold text-slate-900">告警配置</h1>
          <button
            onClick={() => setEditing('new')}
            className="px-4 py-2 bg-blue-600 text-white rounded-lg text-sm hover:bg-blue-700"
          >
            新增规则
          </button>
        </div>

        {isLoading ? (
          <p className="text-slate-500">加载中...</p>
        ) : (
          <table className="w-full bg-white rounded-lg shadow-sm border border-slate-200 text-sm">
            <thead className="bg-slate-50 text-slate-600">
              <tr>
                {['名称', '启用', '类型', '通道', '去重窗口(s)', '操作'].map(h => (
                  <th key={h} className="text-left px-4 py-3 font-medium">{h}</th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100">
              {items.map(rule => (
                <tr key={rule.id} className="hover:bg-slate-50">
                  <td className="px-4 py-3 font-mono text-xs">{rule.name}</td>
                  <td className="px-4 py-3">
                    <span className={`px-2 py-0.5 rounded text-xs ${rule.enabled ? 'bg-green-100 text-green-700' : 'bg-slate-100 text-slate-500'}`}>
                      {rule.enabled ? '启用' : '禁用'}
                    </span>
                  </td>
                  <td className="px-4 py-3 text-slate-600">{rule.kind}</td>
                  <td className="px-4 py-3">
                    <div className="flex flex-wrap gap-1">
                      {rule.channels.map(ch => (
                        <span key={ch} className="px-1.5 py-0.5 bg-blue-100 text-blue-700 rounded text-xs">{ch}</span>
                      ))}
                    </div>
                  </td>
                  <td className="px-4 py-3 text-slate-600">{rule.dedup_window_sec}</td>
                  <td className="px-4 py-3 space-x-2">
                    <button onClick={() => setEditing(rule)} className="text-blue-600 hover:underline text-xs">编辑</button>
                    <button
                      onClick={() => deleteMut.mutate(rule.id)}
                      className="text-red-500 hover:underline text-xs"
                    >删除</button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}

        {editing !== null && (
          <Drawer
            rule={editing === 'new' ? null : editing}
            onSave={(data) => {
              if (editing === 'new') createMut.mutate(data)
              else updateMut.mutate({ id: editing.id, data })
            }}
            onClose={() => setEditing(null)}
          />
        )}
      </div>
    </div>
  )
}

function Drawer({ rule, onSave, onClose }: { rule: AlertRule | null; onSave: (d: AlertRuleInput) => void; onClose: () => void }) {
  const { register, handleSubmit, watch, setValue } = useForm<AlertRuleInput>({
    defaultValues: rule ?? { name: '', kind: '', params: '{}', channels: ['dingtalk'], dedup_window_sec: 900, enabled: true },
  })
  const selectedChannels = watch('channels') ?? []

  const toggleChannel = (ch: string) => {
    setValue('channels', selectedChannels.includes(ch)
      ? selectedChannels.filter(c => c !== ch)
      : [...selectedChannels, ch])
  }

  return (
    <div className="fixed inset-0 bg-black/30 flex justify-end z-50">
      <div className="w-96 bg-white h-full shadow-xl p-6 overflow-y-auto">
        <h2 className="text-lg font-semibold mb-4">{rule ? '编辑规则' : '新增规则'}</h2>
        <form onSubmit={handleSubmit(onSave)} className="space-y-4">
          <div>
            <label className="block text-sm text-slate-600 mb-1">规则名</label>
            <input {...register('name', { required: true })} className="w-full border rounded px-3 py-2 text-sm" />
          </div>
          <div>
            <label className="block text-sm text-slate-600 mb-1">类型</label>
            <input {...register('kind', { required: true })} className="w-full border rounded px-3 py-2 text-sm" />
          </div>
          <div>
            <label className="block text-sm text-slate-600 mb-1">通道</label>
            <div className="flex flex-wrap gap-2">
              {CHANNELS.map(ch => (
                <label key={ch} className="flex items-center gap-1 text-sm">
                  <input type="checkbox" checked={selectedChannels.includes(ch)} onChange={() => toggleChannel(ch)} />
                  {ch}
                </label>
              ))}
            </div>
          </div>
          <div>
            <label className="block text-sm text-slate-600 mb-1">去重窗口（秒）</label>
            <input type="number" {...register('dedup_window_sec', { valueAsNumber: true })} className="w-full border rounded px-3 py-2 text-sm" />
          </div>
          <div>
            <label className="block text-sm text-slate-600 mb-1">参数（JSON，不含 secret）</label>
            <textarea {...register('params')} rows={3} className="w-full border rounded px-3 py-2 text-sm font-mono" />
          </div>
          <div className="p-3 bg-amber-50 rounded text-xs text-amber-700">
            钉钉 webhook secret / SMTP 密码等凭据在{' '}
            <a href="/_admin/secret-store" className="underline">secret-store 管理页</a>
            {' '}配置，不在此处填写。
          </div>
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" {...register('enabled')} />
            启用
          </label>
          <div className="flex gap-2 pt-2">
            <button type="submit" className="flex-1 bg-blue-600 text-white py-2 rounded text-sm hover:bg-blue-700">保存</button>
            <button type="button" onClick={onClose} className="flex-1 border py-2 rounded text-sm hover:bg-slate-50">取消</button>
          </div>
        </form>
      </div>
    </div>
  )
}
```

- [ ] **Step 3: 修改 `ops-site/web/src/routes/__root.tsx`** — 启用 alert-config 入口

将注释中的 `alert-config` 行替换为真实导航项：

```typescript
// 旧（注释状态，约第 23-24 行）：
// { to: '/cron-status', label: 'Cron 状态', disabled: true },
// { to: '/alert-config', label: '告警配置', disabled: true },

// 新：
{ to: '/_admin/cron-status', label: 'Cron 状态', icon: Activity },
{ to: '/_admin/alert-config', label: '告警配置', icon: Bell },
```

同时在 import 里追加 `Activity, Bell` from `'lucide-react'`。

- [ ] **Step 4: 前端类型检查**

```bash
cd ops-site/web && bun run typecheck
```

Expected: 无错误（若有类型错误按报错调整）

- [ ] **Step 5: lint 检查**

```bash
cd ops-site/web && bun run lint
```

- [ ] **Step 6: Commit**

```bash
git add ops-site/web/src/
git commit -m "feat(frontend): add /alert-config page with rule table + edit drawer"
```

---

## Task 11：audit.Entry ObjectID 修正 + service.go 最终校验

**Files:**
- Modify: `ops-site/internal/service/alert_rule/service.go`

- [ ] **Step 1: 修正 service.go 中 ObjectID 类型**

`audit.Entry.ObjectID` 是 `string`（见 `audit/entry.go`），service.go 中所有传 `id int64` 的地方改为 `fmt.Sprintf("%d", id)`：

```go
// Update 中：
ObjectID: fmt.Sprintf("%d", id),
// Delete 中：
ObjectID: fmt.Sprintf("%d", id),
```

同时 Create 没有 id（新建），传空字符串或跳过：
```go
// Create 中 audit.Write：
ObjectID: "",  // 新建时 ID 在 DB 层生成，audit 记录 After 已含完整对象
```

- [ ] **Step 2: 完整编译 + cron 回归测试**

```bash
cd ops-site && go build ./... && go test ./internal/cron/... -v
```

Expected: cron 测试全部 PASS（AC-3 签名零变更验证）

- [ ] **Step 3: 运行全部 alert 测试**

```bash
cd ops-site && go test -race ./internal/alert/... -v
```

Expected: 至少 6 个 PASS

- [ ] **Step 4: 运行 build.sh（含所有静态扫描）**

```bash
cd ops-site && bash scripts/build.sh
```

Expected: 全部静态扫描通过，前端 bun build 成功，Go binary 生成

- [ ] **Step 5: Commit**

```bash
git add ops-site/internal/service/
git commit -m "fix(alert): correct audit.Entry ObjectID type string + final build validation"
```

---

## Task 12：AC-4 WithChannels option + 测试用例 2/8 补全

**Files:**
- Modify: `ops-site/internal/alert/legacy.go` — 增加 Option 类型 + WithChannels
- Modify: `ops-site/internal/cron/hooks.go` — 支持 ...opts 可选参数（保留旧签名兼容）
- Modify: `ops-site/internal/alert/dispatcher_test.go` — 补用例 2（happy email）+ 用例 8（cron 回归）

- [ ] **Step 1: 在 `ops-site/internal/alert/legacy.go` 增加 Option**

追加到文件末尾：
```go
// Option 供 cron.AlertOnFailure 等上层自定义告警参数
type Option func(*Event)

func WithChannels(channels []string) Option {
    return func(e *Event) { e.Channels = channels }
}
```

- [ ] **Step 2: 修改 `ops-site/internal/cron/hooks.go`** — 增加 `AlertOnFailure` 函数（保留 `AlertOnConsecutiveFailures` 不变）

在 `AlertOnConsecutiveFailures` 之后追加：
```go
// AlertOnFailure 是 AlertOnConsecutiveFailures 的升级版，支持 ...alert.Option
// Story 0.7 提供此函数供 W7 Story 7.2 的 selfcheck.monthly 使用
// AlertOnConsecutiveFailures 保留不变以兼容已注册 job
func AlertOnFailure(threshold int, opts ...alert.Option) JobErrorHandler {
    return func(ctx context.Context, jobName string, err error) {
        statuses, queryErr := opsdb.LatestNByJob(ctx, deps.db, jobName, threshold)
        if queryErr != nil {
            log.Printf("[cron] AlertOnFailure query error for job=%s: %v", jobName, queryErr)
            return
        }
        if len(statuses) == 0 { return }
        if deps.cfg.CronStrictThreshold && len(statuses) < threshold { return }
        for _, s := range statuses {
            if s != "fail" { return }
        }

        payload, _ := common.Marshal(alert.Payload{
            JobName: jobName, LastErr: err.Error(), FailCount: len(statuses),
        })
        event := alert.Event{
            RuleID:   fmt.Sprintf("cron-fail:%s", jobName),
            DedupKey: fmt.Sprintf("cron-fail:%s", jobName),
            Severity: alert.SeverityError,
            Channels: alert.DefaultChannels(),
            Title:    fmt.Sprintf("Cron 任务失败: %s", jobName),
            Body:     string(payload),
        }
        for _, opt := range opts {
            opt(&event)
        }
        if sendErr := alert.Send(ctx, event); sendErr != nil {
            log.Printf("[cron] alert.Send failed for job=%s: %v", jobName, sendErr)
        }
    }
}
```

- [ ] **Step 3: 补 dispatcher_test.go 测试用例 2（happy path email）**

在 `dispatcher_test.go` 末尾追加：
```go
// --- Test 2: happy path email ---
func TestDispatcher_HappyPath_Email(t *testing.T) {
    var sentAddr string
    mock := alert.MockSMTPSender(func(addr, from string, to []string, msg []byte) error {
        sentAddr = addr
        return nil
    })
    db := openTestDB(t)
    secrets := mockSecrets{
        "alert.smtp.host": "smtp.test:587",
        "alert.smtp.user": "user@test.com",
    }
    alert.InitForTest(db, secrets, []string{"email"}, 900, 5)
    alert.SetMockSMTP(mock)

    err := alert.Send(context.Background(), alert.Event{
        Channels: []string{"email"}, Title: "hello", Body: "world", DedupKey: "email-k1",
    })
    if err != nil { t.Fatal(err) }
    if sentAddr != "smtp.test:587" { t.Fatalf("want smtp.test:587, got %s", sentAddr) }

    var count int64
    db.Model(&opsdb.AlertHistory{}).Where("dedup_key = ? AND ok = true AND channel = 'email'", "email-k1").Count(&count)
    if count != 1 { t.Fatalf("want 1 history row, got %d", count) }
}
```

- [ ] **Step 4: 补 dispatcher_test.go 测试用例 8（cron 包回归）**

在 `dispatcher_test.go` 末尾追加：
```go
// --- Test 8: 替换 stub 回归 — cron 包的 AlertOnConsecutiveFailures 不修改一行测试代码全过 ---
// 此用例在 ops-site/internal/cron/ 下运行，此处做一次导入验证
func TestLegacySignatureCompat(t *testing.T) {
    // 验证 alert.SendLegacy 签名与旧 Alerter.Send 等价
    db := openTestDB(t)
    secrets := mockSecrets{}
    alert.InitForTest(db, secrets, []string{}, 900, 5)

    // SendLegacy 对空通道列表不 panic，返回 ErrChannelsEmpty 或 nil（channels 空时短路）
    err := alert.SendLegacy(context.Background(), []string{}, "", "test-legacy")
    // 结果不重要，关键是签名可编译
    _ = err
}
```

然后在 cron 包运行回归测试：
```bash
cd ops-site && go test ./internal/cron/... -v
```

Expected: Story 0.5 已有的 cron 测试全部 PASS。

- [ ] **Step 5: 编译 + 全量测试**

```bash
cd ops-site && go build ./... && go test -race ./internal/alert/... ./internal/cron/... -v 2>&1 | grep -E "^(=== RUN|--- PASS|--- FAIL|FAIL|ok)"
```

Expected: 无 FAIL

- [ ] **Step 6: Commit**

```bash
git add ops-site/internal/alert/ ops-site/internal/cron/
git commit -m "feat(alert): add WithChannels option + AlertOnFailure + complete test suite (AC-4, AC-7)"
```








