---
id: ops-site-followup-index
priority: index
status: index
opened: 2026-06-05
related_review: docs/superpowers/reviews/2026-06-05-ops-site-full-review.md
---

# ops-site Review Follow-ups（2026-06-05）

源自 Claude × Codex 双模型交叉验证后的 10 条真问题 + 12 条 INFORMATIONAL。

完整背景：[`docs/superpowers/reviews/2026-06-05-ops-site-full-review.md`](../../superpowers/reviews/2026-06-05-ops-site-full-review.md)

## P0（下个 sprint 必修）

| ID | 问题 | 工作量 | 状态 |
|---|---|---|---|
| [C1](./c1-erroraggr-sqlexec.md) | erroraggr 直连主站 PG，违反铁律 #10 | 1d | ✅ done (2026-06-05) |
| [C11](./c11-urlvalidator-ssrf.md) | urlvalidator 缺 SSRF 防护 | 1d | ✅ done (2026-06-05) |

## P1（sprint 内补）

| ID | 问题 | 工作量 | 状态 |
|---|---|---|---|
| [C2](./c2-parser-panic.md) | parser.go 类型断言无 ok-check 触发 panic | 0.5d | ✅ done (2026-06-05) |
| [C4](./c4-disabler-cache.md) | Disabler 成功路径未失效 channel cache | 0.5d | ✅ done (2026-06-05) |
| [C12](./c12-archive-batching.md) | archive 单事务全量复制无分批 | 1d | ✅ done (2026-06-05) |
| C6 | encoding/json 系统性违规（13 文件） | 1d（含 lint 规则） | backlog |

## P2（双 sprint 内补，下面列出但暂未生成详细 follow-up，需要时再补）

| ID | 位置 | 问题 |
|---|---|---|
| C3 | `adminclient/channel.go` | channel status 拆 AutoDisable/ManualDisable 两条 API + Restore 状态机 |
| C7 | `repo/opsdb/system_config_repo.go` | SetValue 改 GORM `clause.OnConflict` UPSERT |
| C8 | `upstream/providerclient/` | 补 7 个 httptest case |
| C9 | `service/balancepoll/poller.go` | QueryBalance 接 ctx + errgroup 限并发 |

## P3（持续 hardening）

- 8 个模块 0 测试覆盖：`service/cron`、`service/audit`、`service/errors`、`handler/balance`、`handler/cron`、`handler/audit`、`handler/alert_rule`、`handler/errors`
- INFORMATIONAL 12 条（详见主报告附录）
- 部署单副本约束写进 ops-site/CLAUDE.md（C14 取代品）
- bootstrap 命令加 `--force` flag（C13 取代品）
