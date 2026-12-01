# ops-site 前端按分析站方式重构：验收记录

- Feature Spec：[2026-11-29-ops-site-analytics-ui-design.md](2026-11-29-ops-site-analytics-ui-design.md)（2026-11-29 用户批准）
- 任务 DAG：[../plans/2026-11-29-ops-site-analytics-ui.md](../plans/2026-11-29-ops-site-analytics-ui.md)（T-01 至 T-07 均 PASS）
- 被测候选：分支 `feat/ops-site-analytics-ui`，基线 `aa3c8f384`
- 环境：本机 Chrome（playwright-core 1.65.1），被测实例为本分支二进制 + 本机开发数据副本；AC-11 基线实例为 `aa3c8f384` 构建的二进制 + 同一份数据副本。页面接口用 `page.route` 注入模拟数据，写请求不离开浏览器。

## 结果

| 范围 | 脚本 | 结果 |
|---|---|---|
| 外层框架 AC-1/2/3/9/10/15、登录回跳安全 | `qa/analytics-ui/shell.mjs` | 12/12 PASS |
| 旧地址与钉钉链接 AC-5（未登录 → 登录 → 原生页） | `qa/analytics-ui/deeplinks.mjs` | 6/6 PASS |
| 旧页外观不变 AC-11（7 个画面逐像素） | `qa/analytics-ui/legacy-visual.mjs` | 7/7 PASS，差异只在旧页顶栏时钟区域 |
| 用户余额监控 | `qa/analytics-ui/userbalance.mjs` | 17/17 PASS |
| 延迟预警 | `qa/analytics-ui/latmon.mjs` | 25/25 PASS |
| 报错监控（列表、详情、日志抽屉） | `qa/analytics-ui/errmon.mjs` | 33/33 PASS |
| 渠道健康 | `qa/analytics-ui/dashboard.mjs` | 20/20 PASS |
| 渠道余额监控 | `qa/analytics-ui/channel-balance.mjs` | 24/24 PASS（含一次真实数据副本只读冒烟） |
| Go | `go vet ./...`、`go test ./...`（ops-site 模块） | PASS |
| 前端 | `npx tsc --noEmit`、`npm run build` | PASS |
| Docker web 阶段 | 按 Dockerfile 目录结构在干净目录 `npm ci && npm run build` | PASS，`dist/tailwind.css` 与提交产物一致 |

## 未通过或未运行

- `scripts/build.sh`：FAIL，基线 `aa3c8f384` 上同样失败，本 PR 未改相关文件。
  - `check_alert_dispatcher_only.sh`、`check_no_ticker.sh`、`check_audit_before_write.sh`、`check_auth_middleware.sh` 命中既有代码或引用已删除的路径；
  - `check_tailwind_layer.sh` 因 `datasource/ui/linked.html`、`login.html`、`view.html` 含页内 `<style>`（2026-11-22 引入）。
  - 构建产物复制与 `go build` 已单独执行并通过。
- 真实运营站点数据：NOT_RUN。本机数据副本没有运营站点，报错监控、延迟预警、用户余额、渠道健康的数据展示只用模拟数据验证。
- 钉钉原生小程序：不在范围（只调用 JSON 接口，接口未改）。

## 独立审查

一次只读审查（独立子代理）发现 5 项，已处理：
1. 共享样式层测试仍断言已删除的报错监控样式 → 改为检查未迁移页面在用的样式。
2. 登录回跳可被 `/<TAB>/evil.example` 构造成外站（基线已有）→ `safeReturnPath` 拒绝控制字符与带协议/主机地址，登录页再做同源校验，新增 Go 与浏览器回归检查。
3. 会话过期时直接打开 `/app/#<页面>`，登录后 hash 丢失 → 登录页补回 hash。
4. 换站点后请求失败仍显示上一站点数据 → `useRemote` 增加 `scope`，四个带站点筛选的页面按站点清理。
5. `build.sh` 基线失败 → 记录为未通过项，见上。
