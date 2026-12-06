# P4：最新 main 源码树复核与预扣降级风险

本轮基线（完整 Git tree，均未 truncated）：候选 5c94089f31af1b6740c1ab47f560a2d70f3ffc2f，main f95abcb3743dcf13b6eb5cfa65e44a5a140b1448，历史固定 main 536e4a615bbadcc23035f46c43b306b4a81fd45a，内容等价基线 640e3313ee9393ef37eea7d484a0c2408f56bee6，sync 46eee8827f8cf3e0b7d2720ede777b7fca4ea5c2。比较文件 blob SHA 和 mode（含删除），不代表编译或合并通过。

## 最新 main 增量

固定 main 到当前 main 61 个提交、221 个文件，其中 216 个与候选完全一致，另 5 个不同：.github/workflows/analytics-mirror.yml、analytics-site/docs/embed-configuration.md、analytics-site/internal/mirror/embed.go、ops-site/internal/shell/server/analytics_embed.go、ops-site/internal/shell/server/error_attribution_delivery.go。五项需保留 PAT/告警适配并进行语义和联调复核，不能整文件覆盖。

从内容等价基线到当前 main 的 1011 个文件路径变化，候选审计：857 完全一致（包括双方删除）、93 候选相对 sync 有修改但不等于 main（含脚本兼容入口）、56 旧 web/classic 与 web/default 路径需检查统一 web/src 等价功能、5 路径在候选与原 sync 相同。注意最后三类不是冲突数，也不能用内容基线取代真实祖先。

本轮恢复三个遗漏：.env.example 错误日志说明、.gitignore 临时数据与调试凭证防入库、channel_authz_test.go 对 estimate_token_billing 的分类回归。另两条：
- relay/channel/openai/relay_responses.go 的 main 两处关闭用量估算判断已迁移到新版 service/responses_usage.go 的 ResponsesUsageAccumulator.Finish；已有 service/responses_usage_test.go 测试估算允许/禁止及部分 native usage。保留 SSE/WebSocket 统一 accumulator，不恢复旧 handler 实现；测试尚未执行。
- docs/superpowers/specs/2026-10-19-cctest-probe-portal-design.md.local-draft.bak 属于本地草稿备份，不主动迁入候选。

## G5 阻塞：Redis、批量持久化与额度调整

源码确认：TryReserveUserQuota 和 TryReserveTokenQuota 在 Redis 命中后可以只排队持久化增量，而 cache miss/fence/Redis 异常曾会退回 SQL 条件更新。例：初始 10，Redis 已预扣 8 但 DB 尚为 10；缓存 fence 或故障触发时，第二次请求 3 仍可能被 SQL 允许，最终余额 -1。新增保护：批量模式下，经现有水合尝试后 Redis 仍不能预扣，不再降级使用 SQL 余额，返回错误；非批量模式现有兼容降级不变。补充 fixture 覆盖 fence、Redis 不可用及批量 flush 后余量和用量；token cache 初始化在 Redis 客户端为空时返回显式错误而非空指针 panic。

**这不是缓存计费完整修复或测试通过。** 冷缓存/过期/驱逐/重启时若重新用旧 DB 快照水合成功，仍可能授权错误余额；跨 Pod 排队、缓存命令结果不确定（例如超时后服务端已执行）、批量落库失败丢失增量、人工调额 SQL receipt 与 Redis pending 余量、部门额度的缓存一致性均仍需解决或明确隔离。不得宣称批量模式可用；独立测试需分别验证批量开关、多 Pod、故障/过期/重启以及同一笔扣费的持久化对账。不能以局部进程 barrier 冒充跨 Pod 一致性。新增断言未实际执行，Go 编译、真实 Redis/数据库与完整历史仍未验证。

保持 PR #47 Draft；不触发 CI、不合并 main、不部署或发布。实际 main 祖先仍需在真实 merge-tree 冲突审计后处理。

## 五项近期主干差异的逐行核查

以 4b823cd81a9ad9f4bcd29ad4ad66e1fd9ba0df60 为候选对比 main f95abcb3，五项差异均完成逐行源码核对：
- analytics-mirror.yml：保留全部主干步骤，仅添加升级 PG/Redis 的 PAT receipt fixture。
- embed-configuration.md：保留主干原文，仅附 PAT 协议和权限说明。
- embed.go：保留既有换票/缓存逻辑，增加旧 SK 退役、短时授权检查和独立 replay marker。
- analytics_embed.go：仅改动凭据选择、票据校验及脱敏错误诊断。
- error_attribution_delivery.go：多个登记站点指向同一源时，允许独立具备授权的站点接管；在 claim 前登记已处理源，避免不确定投递后重复投递。
这是静态语义核对，不代表真实三站、告警及旧 SK 兼容测试通过。

## 真实 Redis 7 验收入口

新增 model/quota_reserve_redis_integration_test.go 以及 upstream-usage-reconciliation.yml 中的隔离 Redis 服务和定向回归步骤。仅在明确配置 QUOTA_REDIS_FIXTURE_ADDR + QUOTA_REDIS_FIXTURE_ACK=disposable-redis-fixture 时运行；限制 loopback、要求空 DB 15，仅清理 fixture 的已知 key，不执行 FlushDB/FlushAll。普通单测不会连接外部 Redis。验证真实 Redis Lua 预扣、fence、客户端不可用及落库后的余额和用量。本轮未执行 CI；此 fixture 仍不覆盖缓存驱逐、进程崩溃、跨 Pod 和批量持久化的其他阻塞项。
