# ops-site UI 主线收口与 analytics-site 融合计划

- 日期：2026-12-01
- 仓库：ripotala2024/new-api
- 基线：main `fee4a8f9d5c605afbd078f216b63ad09cb9012e1`
- 来源 UI 分支：`feat/ops-site-analytics-ui`
- 来源 UI 分支头：`cfa74b6dae9a8c19d900942fc996ea4b580a07eb`

## 当前结论

`feat/ops-site-analytics-ui` 已完成 React 外层和首批五个原生页面，但分支与当前 main 已明显分叉，且混入账单导出、日志及其他后端提交。本分支从最新 main 重新建立，后续只承载 ops-site UI 主线收口和 analytics-site 嵌入契约，不把旧分支作为整体合并。

首批原生 React 页面：

- `dashboard`：渠道健康；
- `errmon`：报错监控列表、详情和日志抽屉；
- `latmon`：延迟预警；
- `userbalance`：用户余额监控；
- `datasource-monitor`：渠道余额监控。

其他功能继续分为两类：

- `legacy-iframe`：旧 HTML/JS 页面在 React 外壳中兼容承载；
- `analytics-embed`：后续由 analytics-site 提供的分析、日志和排行页面。

## 嵌入现状复核

当前 main 已经提供了 analytics-site 的后端嵌入通道，本次主线收口没有重复实现它：

- ops-site 已有受保护的 `GET /analytics/embed?page=overview|logs|rank`，仅超级管理员可签发短时一次性 SKey；目标地址、HTTPS 和密钥长度在服务端校验。
- analytics-site 已有 `embed=1` 模式，会隐藏自己的侧栏，并从 URL fragment 读取 SKey，调用 `/api/analytics/v1/embed/session` 换取只读 HttpOnly 会话；分析站侧做签名、过期和 Redis 防重放校验。
- 当前缺口在 ops-site React 外壳：还没有把三个 analytics 页面注册为导航项或 `AnalyticsFrame`，也没有决定是否隐藏/替代旧的 `logaggr`、`tokenaggr` 等重叠入口。
- 嵌入权限目前是全仓只读的超级管理员策略；如果要开放给普通 RBAC 运维账号，需要另行定义 station 范围和分析站查询边界，不能只改前端导航。

因此阶段二的第一步不是重新设计认证协议，而是把现有协议接入外壳，并先用一个明确的导航策略验证嵌入体验。

## 页面渲染契约

后续页面注册表需要显式区分三种模式：

1. native：ops-site React 原生页面；
2. legacy-iframe：保留旧页面和旧样式层；
3. analytics-embed：analytics-site 的短时免登嵌入页面。

analytics-site 嵌入需要单独定义：

- 菜单和路由；
- `embed=1` 外壳模式；
- 一次性 handoff/token；
- 过期回跳；
- 权限边界；
- 刷新和错误通知；
- 桌面端与移动端滚动；
- 独立打开与嵌入打开的布局差异。

## 实施顺序

### 阶段一：主线收口

- 从本分支选择性移植 UI 外壳和五个页面；
- 不把旧分支中的账单、日志、数据库等非 UI 提交整体带入；
- 修复完整构建门禁和静态扫描基线；
- 重新生成并核对 SPA 与 legacy CSS 两套产物；
- 使用真实站点数据副本进行桌面端和移动端验收；
- 清理或标记未接入的 modeltest/TanStack 遗留文件。

### 阶段二：analytics-site 嵌入

优先承接与 analytics-site 重叠的功能：

- 日志归集；
- 令牌归集；
- 渠道质量；
- 统计卡片、日志查询和五维排行入口。

这些页面先确定嵌入方式，避免在 ops-site 内重复实现后再删除。

### 阶段三：纯运管页面 React 化

优先级建议：

1. 扣费异常预警；
2. 渠道管理；
3. SQL 模板；
4. 数据维护；
5. 日志同步和日志降级；
6. 告警测试、性能压测、模型测试。

数据源设置、关联系统和代理登录单独作为复杂容器专题处理。

## 交付门禁

- `npm run build`
- `npx tsc --noEmit`
- `go vet ./...`
- `go test ./...`
- 完整 `scripts/build.sh`
- React 原生页、旧 iframe 页和 analytics 嵌入页的路由矩阵检查
- 390px 移动端无横向溢出
- 真实数据副本上的读写权限、登录回跳、iframe/嵌入滚动和刷新验收

## 暂不处理

- 不把 analytics-site 业务复制到 ops-site；
- 不在主线收口阶段迁移全部旧页面；
- 不修改 analytics-site 的 DuckDB/同步实现；
- 不把 GitHub Actions 额度问题当作代码验收失败。
