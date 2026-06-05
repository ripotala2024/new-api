---
id: ops-site-followup-c2-parser-panic
priority: P1
epic: 1 (渠道探活)
status: done
closed: 2026-06-05
closed_by: Claude (worktree fix-ops-site-followups-20260605)
opened: 2026-06-05
opened_by: Claude × Codex review
related_finding: docs/superpowers/reviews/2026-06-05-ops-site-full-review.md#C2
---

# C2 — channel_detail/parser.go 类型断言无 ok-check 触发 panic

## 问题摘要

`ops-site/internal/handler/channel_detail/parser.go:14-20`：

```go
meta := &SystemMetadata{
    ID:       int(row["id"].(float64)),       // ← 类型不符直接 panic
    Name:     row["name"].(string),           // ← panic
    Type:     int(row["type"].(float64)),     // ← panic
    BaseURL:  row["base_url"].(string),       // ← panic
    Group:    row["group"].(string),          // ← panic
    Priority: int(row["priority"].(float64)), // ← panic
    Weight:   int(row["weight"].(float64)),   // ← panic
}
```

7 处无保护类型断言。`models` 字段在 24 行已正确加 ok-check，对比下其它字段就是欠规范。

二级风险：`handler.go:107-109` 直接索引 `result.Rows[0]` 未校验长度。

## 触发场景

sqlexecclient 反序列化主站返回时，类型可能因以下原因漂移：
- 主站 schema 升级（INT → BIGINT，反序列化为 int64 而非 float64）
- 列名不匹配（NULL 列 → row[k] 为 nil interface{} 不是 float64）
- 字段类型本身变了（VARCHAR → TEXT 仍是 string，但 NUMERIC → DECIMAL 可能是 *big.Float）

任何一类漂移 → handler.GetDetail panic → ops-site 整页 500 + main goroutine 不会被 recover

## 修复方案（优于原 ok-check 方案）

**别在 handler 手写 map 断言**。用 sqlexecclient 提供的反射工具到 typed struct：

```go
// parser.go
type systemMetadataRow struct {
    ID       int64    `sqlexec:"id"`
    Name     string   `sqlexec:"name"`
    Type     int64    `sqlexec:"type"`
    BaseURL  string   `sqlexec:"base_url"`
    Group    string   `sqlexec:"group"`
    Priority int64    `sqlexec:"priority"`
    Weight   int64    `sqlexec:"weight"`
    Models   string   `sqlexec:"models"`
}

func parseSystemMetadata(result *sqlexecclient.QueryResult) (*SystemMetadata, error) {
    var rows []systemMetadataRow
    if err := sqlexecclient.ScanRows(result, &rows); err != nil {
        return nil, fmt.Errorf("scan system metadata: %w", err)
    }
    if len(rows) == 0 {
        return nil, ErrNotFound
    }
    r := rows[0]
    meta := &SystemMetadata{
        ID:       int(r.ID),
        Name:     r.Name,
        // ...
    }
    if r.Models != "" {
        meta.Models = strings.Split(r.Models, ",")
    }
    return meta, nil
}
```

handler 接收 error 而非 panic：

```go
meta, err := parseSystemMetadata(result)
if err != nil {
    if errors.Is(err, ErrNotFound) {
        c.JSON(404, ...)
        return
    }
    c.JSON(502, gin.H{"error": "main station response invalid: " + err.Error()})
    return
}
```

## 顺手修

`handler/channel_detail/handler.go:107-109` 同样的 Rows[0] 未校验 → 用 ScanRows 替换。

## 验收

1. `grep -rn "\.(float64)\|\.(string)" ops-site/internal/handler/channel_detail/` 0 命中
2. 单测：构造 sqlexecclient.QueryResult 类型不符 / 缺列 / 空 rows，parseSystemMetadata 返回 error 不 panic
3. handler.GetDetail 在以上 3 种异常下返回 502 + 明确错误消息

## 工作量估算

~0.5 人日

## 双模型置信度

Claude 9/10 + Codex 8/10
