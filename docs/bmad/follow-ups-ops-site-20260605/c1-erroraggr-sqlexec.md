---
id: ops-site-followup-c1-erroraggr-sqlexec
priority: P0
epic: 2 (报错大屏)
status: done
closed: 2026-06-05
closed_by: Claude (worktree fix-ops-site-followups-20260605)
opened: 2026-06-05
opened_by: Claude × Codex review
related_finding: docs/superpowers/reviews/2026-06-05-ops-site-full-review.md#C1
---

# C1 — erroraggr 直连主站 PG，违反铁律 #10

## 违规摘要

ops-site/CLAUDE.md 铁律 #10：**"主站只读访问统一走 internal/upstream/sqlexecclient/，禁止 GORM 直连主站库"**。

实际代码：
- `ops-site/internal/job/erroraggr/source_mainstation.go:41-46`：`m.db.WithContext(ctx).Table("logs").Where(...)` 走 GORM 连主站 PG
- `ops-site/cmd/ops-site/main.go:215-226`：在 `OPS_SITE_MAIN_STATION_DSN` 环境变量存在时 `gorm.Open(postgres.Open(...))` 注入 MainStationSource

## 绕过项

直连绕过了：
1. **sqlexecclient 模板白名单** — 任意 SQL 都能跑，不再受限于 4 个预审模板
2. **超时控制** — `OPS_SITE_SQLEXEC_TIMEOUT_MS` 不生效
3. **审计** — 没有 `audit_log` 记录主站读取
4. **网络边界隔离** — `OPS_SITE_PROD_ALLOWED_CIDRS` 守门只针对 sqlexecclient HTTP，绕不过这条 GORM 直连
5. **架构边界文档** — 与 `ops-site/CLAUDE.md` 第 9-10 条声明背道而驰

## 修复方案

### Step 1: 模板补齐

现有 `ops-site/internal/upstream/sqlexecclient/templates/logs_list_recent_errors.json` 已写但未启用。Codex 实测 + 主站 schema 对比，**当前模板不够等价**，需补：

| 缺项 | erroraggr 实际依赖 |
|---|---|
| `until` 参数 | 现在只有 `since`（>=）；erroraggr 使用左开右闭 `(since, until]` 区间 |
| `other` 字段 | error_parser 解析 errorCode 时同时用 content + other |
| `created_at` 单位 | 主站存秒戳还是毫秒戳？模板需明确 |
| 批次 / limit 策略 | 当前 limit=10000；模板需要 cursor 或 offset 才能可靠分页 |

补完后模板长这样（草稿）：

```json
{
  "name": "logs_list_recent_errors",
  "description": "拉取主站 logs.type=5 错误记录，时间区间 (since, until]，分页 limit/offset",
  "min_role": "admin",
  "db_op": "query",
  "params": [
    {"name": "since_sec", "type": "int", "required": true},
    {"name": "until_sec", "type": "int", "required": true},
    {"name": "limit", "type": "int", "default": 1000},
    {"name": "offset", "type": "int", "default": 0}
  ],
  "sql": "SELECT id, channel_id, content, other, created_at FROM logs WHERE type = 5 AND created_at > :since_sec AND created_at <= :until_sec ORDER BY created_at ASC LIMIT :limit OFFSET :offset"
}
```

### Step 2: source_mainstation.go 重构

```go
type MainStationSource struct {
    sqlExec *sqlexecclient.Client  // 不再依赖 *gorm.DB
    parser  *ErrorParser
}

func (m *MainStationSource) FetchSince(ctx context.Context, since, until time.Time) ([]RawError, error) {
    var allRows []logRow
    offset := 0
    for {
        result, err := m.sqlExec.Exec(ctx, "logs_list_recent_errors", map[string]any{
            "since_sec": since.Unix(),
            "until_sec": until.Unix(),
            "limit":     1000,
            "offset":    offset,
        })
        if err != nil { return nil, err }
        var batch []logRow
        if err := sqlexecclient.ScanRows(result, &batch); err != nil { return nil, err }
        allRows = append(allRows, batch...)
        if len(batch) < 1000 { break }  // 不足一批，结束
        offset += 1000
        if len(allRows) >= 10000 {
            log.Printf("[erroraggr] FetchSince hit hard cap 10000, deferring rest")
            break
        }
    }
    // ... 原解析逻辑
}
```

### Step 3: main.go 拆 DSN 直连

```go
// 删除 OPS_SITE_MAIN_STATION_DSN 相关代码段（main.go:215-226）
// 改为：
src := erroraggr.NewMainStationSource(sqlExecClient, parser)
```

`OPS_SITE_MAIN_STATION_DSN` 从 `.env.example` 移除，添加废弃说明。

## 验收

1. `grep -rn "postgres.Open\|gorm.Open" ops-site/cmd/ ops-site/internal/job/` 应该 0 命中
2. `OPS_SITE_MAIN_STATION_DSN` 在 ops-site/CLAUDE.md / .env.example / config 都不再出现
3. 单测：mock sqlExecClient 返回固定 batch，FetchSince 应分页拉满
4. 集成测试：同名 dummy 模板跑通，audit_log 有 `mainstation.logs_query` 记录
5. erroraggr cron 一次完整运行，错误聚合正确率不变

## 工作量估算

~1 人日（模板补齐 + 重构 + 测试）

## 双模型置信度

Claude 10/10 + Codex 10/10
