# 对客 API 服务中心

> **上游升级鉴权补充（隔离验收）**：个人排行的 scoped PAT（`nap_`）必须经固定源站 `GET /api/analytics/auth/self-ranking`（UserAuth + `usage:read`），而非 `profile:read` 的 `/api/user/self`；返回用途绑定的最小身份，不返回个人资料。无 UID 的现代 bearer 调用也走新接口，提供 UID 时必须匹配。旧非 PAT 且提供 UID 的调用保留旧认证路径；新接口缺失、拒绝或故障绝不回退。链路兼容日志的 PAT 走专用短时 trace-lookup receipt，不直接转发长期 PAT。按源站→分析站→运管站顺序升级独立环境，分别验证最小 scope、退役、禁用、撤销和缓存命中仍校验鉴权。切流与合并仍须人工批准。

两个接口保持原 New API 路径与鉴权契约：个人排行仅查本人，Request ID 日志要求 New API 管理员权限，仅返回仓库保留的脱敏字段。分析站不代理任意 URL、不接受客户端指定鉴权服务器，也不修改 Nginx。

在「系统设置 → 运行配置 → 对客 API」填写同一 New API 实例的鉴权地址、已认证日志保留起点，再用一个开关启用两个接口。默认关闭，保存后重启分析站生效。侧栏「API 服务」只在实际有接口启用时显示；保存但未重启不会改变菜单。统一启用仍要求镜像模式，以及部署方分别设置 `ANALYTICS_SELF_RANKING_ACK=isolated-compatibility-test` 和 `ANALYTICS_LOG_COMPAT_ACK=isolated-redacted-compatibility-test`，详见 [运行配置](runtime-config.md#对客-api单源配置) 与 [个人排行验收](self-ranking.md)。

在线调试使用浏览器同源 GET、实际 New API Authorization 与 New-Api-User；只允许 HTTPS 安全上下文，明确不携带 Portal Cookie、不跟随重定向、不持久化凭据。返回实际状态、耗时、响应和快照头。切换接口清空凭据；复制示例仅包含占位符。不要把真实访问令牌或响应内容发到公共渠道。

运行指标为进程内累计请求数、HTTP/业务失败（含 HTTP 200 success=false）、429、进行中、平均已完成耗时、个人排行直接缓存命中数。后者不含后台计算内部命中，不是完整缓存命中率。重启清零，不保存用户级指标。服务状态和资源预算仅正式 Portal 管理员读取。

验收：默认关闭时不显示菜单，两条兼容路径均返回 404；隔离启用并重启后，点击「API 服务」应打开接口文档与调试页。使用隔离测试账号分别检查正常、无权、错误条件、历史覆盖不足及脱敏响应。禁止以 Portal 管理员会话替代 New API 用户鉴权。
