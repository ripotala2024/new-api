# 运管站菜单与页面收敛（2026-12-02）

## 已确认的边界

- 分析站只嵌入运营工作区：经营总览、分类排行、账单中心、日志查询。分析站的系统设置、权限和其他管理页面不在运管站菜单中。
- cctest-probe 只在运管站展示智力监测和可用性监测。目标站点通过下拉切换；探针登记、阈值、规则和其他写入配置仍回到 cctest-probe 原站。
- 钉钉通知以运管站的「通知中心」为唯一入口。页面提供通道状态、脱敏地址、通知来源和测试发送；各监控页仍负责业务阈值、事件收敛与处置。
- 日志降级以及当前菜单规划未明确保留的旧页面暂时下线。下线页面不出现在菜单；没有内部依赖的功能同时不再挂载路由。

## 菜单结构

| 分组 | 入口 | 实现 | 说明 |
| --- | --- | --- | --- |
| 渠道与运营 | 经营总览 | analytics-site embed | 只读运营看板 |
| 渠道与运营 | 分类排行 | analytics-site embed | 只读排行 |
| 渠道与运营 | 渠道管理 | ops-site 原生页 | 保留渠道写操作 |
| 渠道与运营 | 账单中心 | analytics-site embed | 只读账单工作区 |
| 日志与监控 | 日志查询 | analytics-site embed | 只读日志查询 |
| 日志与监控 | 错误监控 | ops-site React 合并页 | 报错、延迟、扣费异常三个 Tab |
| 日志与监控 | 余额监控 | ops-site React 合并页 | 渠道余额、用户余额两个 Tab |
| 测试与监测 | 智力监测 | cctest-probe embed | 只读展示，目标站点可切换 |
| 测试与监测 | 可用性监测 | cctest-probe embed | 只读展示，目标站点可切换 |
| 测试与监测 | 模型测试 | ops-site 原生页 | 保留 |
| 测试与监测 | 性能压测 | ops-site 原生页 | 保留 |
| 系统与运维 | 通知中心 | ops-site 原生页 | 集中查看/测试钉钉通知 |
| 系统与运维 | 日志同步 | ops-site 原生页 | 保留 |
| 系统与运维 | SQL 模板 | ops-site 原生页 | 保留 |
| 系统与运维 | 数据源设置 | ops-site 原生页 | 关联系统、运维系统、监控站点配置仍在内部 Tab |
| 系统与运维 | 用户与角色 | ops-site 管理页 | 仅超级管理员 |

## 下线处理

- `dashboard` 渠道健康：从功能挂载中移除，历史 schema 保留。
- `tokenaggr` 令牌归集：从功能挂载中移除。
- `chquality` 渠道质量、`logdegrade` 日志降级、`maintenance` 数据维护：继续保持不挂载。
- `logaggr` 日志归集不作为菜单入口，但暂时保留内部挂载，因为错误监控详情仍通过其 trace API 展示链路追踪。
- 合并页依赖的 `errmon`、`latmon`、`billingalert`、`userbalance`、`datasource` 继续挂载；它们的旧 URL 由 React 外壳接管。

## 通知通道迁移策略

`OPS_DINGTALK_WEBHOOK` / `OPS_DINGTALK_SECRET` 是新部署的统一通道。错误监控仍兼容已有 `OPS_ERRMON_DINGTALK_WEBHOOK` / `OPS_ERRMON_DINGTALK_SECRET`；未配置专用通道时自动回落到统一通道。扣费异常的业务实现已经使用共享 `Deps.Notify`，旧的 billing 专用变量只在通知中心显示兼容状态，后续可在确认迁移窗口后移除。

通知中心不保存 webhook 或 Secret，也不把完整 token 返回到浏览器；状态接口只返回是否配置和脱敏后的地址。测试发送仍允许临时填写 webhook，但不持久化。
