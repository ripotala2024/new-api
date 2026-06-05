---
id: ops-site-followup-c12-archive-batching
priority: P1
epic: 7 (数据治理)
status: done
closed: 2026-06-05
closed_by: Claude (worktree fix-ops-site-followups-20260605)
opened: 2026-06-05
opened_by: Claude × Codex review
related_finding: docs/superpowers/reviews/2026-06-05-ops-site-full-review.md#C12
---

# C12 — archive 单事务全量复制无分批

## 问题摘要

`ops-site/internal/service/archive/archiver.go:107-113`：

```go
ins := fmt.Sprintf(
    "INSERT OR IGNORE INTO archive.%s SELECT * FROM main.%s WHERE %s < ?",
    t.name, t.name, t.tsCol,
)
del := fmt.Sprintf("DELETE FROM main.%s WHERE %s < ?", t.name, t.tsCol)
```

每张归档表（5 张：probe_history / error_aggregation / balance_history / alert_history / cron_run_history）单事务执行 INSERT OR IGNORE SELECT * + DELETE 全量，**无 LIMIT 分批**。

## 影响

- SQLite 持表级写锁 → 90 天 `probe_history` 50 万行时归档锁表 5-10s
- 阻塞所有 probe cron 写入（每轮 30+ 渠道的 probe_history insert）
- 锁竞争触发 SQLite BUSY → 业务侧返回 500
- 月度归档窗口期间业务不可用

二级风险：`SELECT *` 依赖归档库与主库 schema 完全一致；schema 漂移会归档错列。

## 修复方案

按 rowid 分批：

```go
const batchSize = 1000

for {
    // Step 1: 选一批 rowid
    var rowids []int64
    if err := db.WithContext(ctx).Raw(
        fmt.Sprintf("SELECT rowid FROM main.%s WHERE %s < ? ORDER BY rowid LIMIT ?", t.name, t.tsCol),
        cutoff, batchSize,
    ).Scan(&rowids).Error; err != nil {
        return err
    }
    if len(rowids) == 0 { break }

    // Step 2: 显式列名 INSERT（避免 SELECT * schema 漂移）
    cols := strings.Join(t.columns, ", ")
    insSQL := fmt.Sprintf(
        "INSERT OR IGNORE INTO archive.%s (%s) SELECT %s FROM main.%s WHERE rowid IN (?)",
        t.name, cols, cols, t.name,
    )

    // Step 3: 独立短事务 + busy_timeout
    err := db.Transaction(func(tx *gorm.DB) error {
        if err := tx.Exec(insSQL, rowids).Error; err != nil { return err }
        delSQL := fmt.Sprintf("DELETE FROM main.%s WHERE rowid IN (?)", t.name)
        return tx.Exec(delSQL, rowids).Error
    })
    if err != nil { return err }

    if len(rowids) < batchSize { break }
}
```

需要给 `archiveTable` 数据结构补 `columns []string` 字段（5 张表的列名硬编码或反射 GORM model 拿）。

## 验收

1. 单测：3 万行 probe_history 归档，每批 1000，断言锁表时间 < 100ms
2. 单测：归档过程中并发 INSERT 主表，断言不被 BUSY 阻塞
3. 单测：模拟 schema 漂移（archive 库少一列），断言归档失败而非数据错位
4. 集成测试：90 天 cutoff 跑一次完整归档，业务侧延迟监控无 spike

## 工作量估算

~1 人日

## 双模型置信度

Claude 9/10 + Codex 9/10
