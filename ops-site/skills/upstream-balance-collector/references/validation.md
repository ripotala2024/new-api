# 结果与证据校验

- balance 是可用余额（或已明确为 subscription_remaining / credits 的独立口径），不得与账面、赠送额、总充值或历史余额混用。金额为有限十进制数字；0 与负数合法；缺失是 null。币种 USD/CNY/CREDIT 不换算；不确定返回 null。
- account_ref 是外部配置的非敏感引用，不能把回显当成账户验证。证据需确认当前账号/租户/profile 与预期一致；不能确认时返回 candidate 或 failed。
- today、week、month、total 是可选金额；每个非 null 消费字段必须对应独立窗口证据，包含时区、开始/结束时间（累计开始可明确未知），范围须匹配请求；自然月与滚动30天分开，不补算不存在的天数。不能用余额差或单 Key 消耗假冒账户级用量。
- evidence 的 kind=receipt 仅表示旧执行器候选；kind=dom/api 才可作为独立核验材料，必须有可信工具生成的 artifact_ref 和原文证据（只保留金额/字段片段）。模型自报的来源、引用和 confidence 均不是可信证明；宿主应从工具结果验证。缺少原始证据不得 success。
- 校验异常大幅变动时重新读取，不用历史值覆盖当前值；程序校验失败保留上次有效余额，但不得写本次成功值或触发错误低余额告警。
- 失败分类：auth_expired/captcha/mfa/account_mismatch/network/rate_limited/timeout/adapter_failed/data_missing/currency_mismatch/window_mismatch/unverified/tool_unavailable/forbidden/internal。认证和验证挑战停止，不重试；瞬时网络最多一次有限重试，预算耗尽结束。
- result schema 只约束形状及部分语义；可信证据匹配、日期、账户、币种、额度口径及防泄漏须由外部程序检查。原有执行器只返回候选收据，所有消费暂为 null，待独立复核。
