# 现有协议与浏览器适配器（初始知识）

源头固定为仓库 main f26fca54cc3aa3eef1c3c53cf12c0207036eebd2；生产源码位于 ops-site/internal/feature/datasource/。此清单表示已有代码，不等于本技能已在真实账户验证。独立 Python 入口迁移原 Go 协议函数，浏览器 JS 从原 registry 自动导出；兼容 Go 入口仍保留。协议解析暂为双实现，以回归测试控制差异。所有授权信息由可信执行器注入。

## 协议（6 项）

| ID | 原函数 / 源文件 | GET 路径 | 余额口径 / 限制 |
|---|---|---|---|
| new-api | QueryBalance / balance_job.go | /api/user/self | data.quota / 500000，USD；原代码 quota 缺失会变 0，必须显式证实；New-Api-User 与原始 Authorization |
| sub2api | QueryBalanceSub2API / balance_job.go | /v1/usage | balance 优先，remaining 回退；USD；Bearer 网关 Key，非面板 JWT；订阅 remaining 不等于现金钱包，isValid=false 拒绝 |
| kimi | QueryBalanceKimi / balance_job.go | https://api.moonshot.cn/v1/users/me/balance | data.available_balance，CNY，Bearer；固定官方 origin；原解析缺失值可能为 0 |
| teamo | QueryBalanceTeamo / balance_job.go | /v1/billing/balance | balance.value 字符串，currency 必须复核；Bearer；原函数忽略 currency |
| kiro | QueryBalanceKiro / balance_kiro.go | /api/slots/balances | 聚合面板非 null 槽位 remaining 汇总，CREDIT（不是 USD）；x-api-key；全 null 失败，部分不可达或缺字段不能视为完整余额 |
| tinsura | QueryBalanceTinsura / balance_tinsura.go | /api/v1/balance | available_balance_usd，USD；Bearer 管理 Key；原代码回退 balance_usd 是账面而非可用余额，必须复核 |

以上协议的消费字段默认 null：Sub2API、Teamo、Tinsura 的单 Key 用量不能当账户用量；Kiro 是额度数；禁止用余额变化冒充上游实际消费。新协议须经审批后加入，不猜测路径。

## 浏览器适配器（11 项）

全部 JS 由原 rpa_adapter.go 的 rpaAdapters 注册表提供；不要让模型复制/输出鉴权值或直接改脚本。原有 CDP 调用由 queryRPABalance 执行。只在专用、已人工登录、站点 origin 受控的环境调用；默认候选。

| ID | 原来源及字段 | 风险 / 需复核 |
|---|---|---|
| cloubic | 已知账号余额接口；balance_amount、current_month_consume、historical_consume | CNY；跨域后端须由运营审批并限定 origin；禁止导出会话令牌 |
| deepseek | DOM 充值余额、累计消费金额、消费金额 | CNY；消费金额窗口不明不得填月；旧 DOM startsWith 匹配可能读错卡片 |
| kimi | DOM 可用余额、今日消费、总消费 | CNY；页面卡片改版、无本月字段；与官方 API 类型 kimi 区分 |
| onebool | /api/v1/auth/me；usage dashboard stats/trend | USD；旧趋势只从月初查询，月初近7天可能不完整；时区须独立确认 |
| claudecn | /api/user/self；/api/log/self/stat | USD，quota/500000；旧代码余额缺失时可能填 0，禁止接受；区分滚动窗口 |
| krill | /api/subscription 等候选路径 | USD；源码明确未完成真实环境验证；多个字段回退可能混淆 0 与缺失，余额必须独立证实 |
| opencrow | /api/agent/overview | USD；balance、last_7d_cost；末日不必然等于今日，须查日期 |
| bigmodel | /api/biz/account/query-customer-account-report | CNY；availableBalance、totalSpendAmount；其他周期不可用则 null |
| uniaix | /api/console/wallet；/api/console/call-logs/statistics | 双币种；先匹配配置币种，不选非零币种代替；UTC+8；原始整数精度及时间窗复核 |
| neko | /api/usage/summary | USD；依赖当前已授权会话；不得重新构造/绕过访问保护；month 近窗不等于自然月 |
| icodeeasy | /api/user/profile；/api/user/usage/daily | CNY；cost_rmb 才是实际扣费；最近30天不保证覆盖整自然月；跨年/月和时区复核 |

旧逻辑忽略刷新失败、返回当前 URL 不完整等情况亦需复核。旧结果均为候选收据；本技能不改变生产适配器实现。对于存在负值或真正零余额的站点，不因数值本身失败；只在取得明确来源后确认。

## 0.2.0 独立运行补充
`scripts/protocols.py` 提供直接 HTTP 执行的 6 个协议解析分支，按原 Go 函数迁移；两者暂并存，禁止默认认为口径完全一致。Python 分支拒绝字段缺失、Teamo 币种不一致、Kiro 部分槽位未知及 Tinsura 账面回退；Sub2API remaining 在 unrestricted 钱包模式下可确认余额，在 subscription 模式下标为订阅剩余额度；未能确定语义时仅作候选。`scripts/browser/` 的 JS 从 Go 注册表生成并做一致性检查。
