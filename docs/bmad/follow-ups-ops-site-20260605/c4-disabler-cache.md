---
id: ops-site-followup-c4-disabler-cache
priority: P1
epic: 1 (渠道探活)
status: done
closed: 2026-06-05
closed_by: Claude (worktree fix-ops-site-followups-20260605)
opened: 2026-06-05
opened_by: Claude × Codex review
related_finding: docs/superpowers/reviews/2026-06-05-ops-site-full-review.md#C4
---

# C4 — Disabler 成功路径未失效 channel cache

## 问题摘要

`ops-site/internal/cron/probe/disabler.go:135-169` 的 handleJob 成功禁用渠道后写审计、发告警，但**没有调用 `d.cache.Invalidate()`**。对照 `ops-site/internal/handler/channel_detail/restore.go:64-67`，恢复路径已正确处理。

## 影响

- probe cron 在 channelCache TTL 内继续读到旧"启用"状态
- 可能：
  - 同一规则在下一轮 probe tick 内**再次触发禁用** → 重复审计 + 重复告警
  - 规则评估器误判活跃渠道数（统计偏高）
  - 探活流量浪费在已禁用渠道上

## 修复方案

```go
// disabler.go handleJob 成功路径，alerter.Send 之前
if err == nil {
    // 立即失效 cache，让下一轮 probe 看到新状态
    d.cache.Invalidate(job.channelID)

    // 已有的审计 + 告警逻辑
    if err := d.auditor.Write(ctx, ...); err != nil {
        log.Printf("auditor.Write failed: %v", err)
    }
    if err := d.alerter.Send(ctx, ...); err != nil {
        log.Printf("alerter.Send failed: %v", err)
    }
}
```

## 验收

1. 单测：disabler 成功禁用后断言 `cache.Invalidate` 被调用一次
2. 单测：disabler 失败禁用（adminclient 报错）后断言 `cache.Invalidate` 不被调用（不污染缓存状态）
3. 单测：失败重试 N 次最终成功，最后一次成功后才 invalidate（不在每次重试都失效）
4. 集成测试：双 tick 跑同一规则，断言第二次 tick 不会再次触发 DisableChannel

## 顺手核对

`d.cache.Invalidate` API 是否支持单 channelID 失效？如果只支持全清，性能上可能要重新设计。看 `restore.go` 用法应该已经支持。

## 工作量估算

~0.5 人日

## 双模型置信度

Claude 9/10 + Codex 9/10
