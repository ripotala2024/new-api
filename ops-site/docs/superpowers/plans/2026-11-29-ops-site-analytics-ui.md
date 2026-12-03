---
tasksRef: TASKS-ops-site-analytics-ui
featureRef: FEAT-ops-site-analytics-ui
contractVersion: dev-tasks/v1
sourceRefs:
  - ops-site/docs/superpowers/specs/2026-11-29-ops-site-analytics-ui-design.md
  - ops-site/docs/superpowers/specs/2026-11-29-ops-site-analytics-ui-discovery.md
statusAuthority: Plane / Agent-OS
createdAt: 2026-11-29
---

# ops-site 前端按分析站方式重构：任务 DAG

## 范围与来源

| 项 | 值 |
|---|---|
| Feature Spec | `ops-site/docs/superpowers/specs/2026-11-29-ops-site-analytics-ui-design.md`（2026-11-29 用户批准） |
| 源提交 | `aa3c8f384d792252450fdfdaf710354bbd05d750`（分支 `feat/ops-site-analytics-ui`） |
| 视觉基线 | 分析站 `90b89eb0c`（`analytics-site/web/src/main.tsx`、`style.css`） |
| 对等清单 | `ops-site/docs/superpowers/specs/2026-11-29-ops-site-analytics-ui-parity/*.md` |
| 任务跟踪 | 本仓库未接 Plane / Agent-OS，trackerVerification NOT_RUN |

## Task dependencies

<!-- AIB_TASK_DEPENDENCIES_START -->
```mermaid
flowchart TD
  T1["T-01: 外层框架换成分析站视觉 公共组件 请求层 权限与反馈就绪 旧页外观不变"]
  T2["T-02: 用户余额监控原生页与对等清单一致 旧地址重定向"]
  T3["T-03: 延迟预警原生页与对等清单一致 旧地址重定向"]
  T4["T-04: 报错监控列表 详情与日志抽屉原生页与对等清单一致 旧地址与钉钉深链重定向"]
  T5["T-05: 渠道健康原生页与对等清单一致 旧地址重定向"]
  T6["T-06: 渠道余额监控原生页与对等清单一致 旧地址重定向"]
  T7["T-07: 完整构建 产物 全量测试与 AC-1 至 AC-16 浏览器验收记录就绪"]
  T1 --> T2
  T2 --> T3
  T2 --> T4
  T2 --> T5
  T2 --> T6
  T3 --> T7
  T4 --> T7
  T5 --> T7
  T6 --> T7
```
<!-- AIB_TASK_DEPENDENCIES_END -->

## Code Map（aa3c8f384）

| 路径 | 作用 | 本次处理 |
|---|---|---|
| `web/src/main.tsx` | SPA 外层框架、hash 路由、`FeatureFrame` iframe 承载 | 拆成 `app/`（框架、路由、iframe 承载）与入口；保留 `normalizeGroups`、视口模式名单、`watchMobileFrame` 调用语义 |
| `web/src/mobile-frame.ts` | iframe 高度同步与弹窗滚动锁 | 原样复用 |
| `web/src/styles.css`、`legacy.css`、`benchmark.css` | 目前合成一个 CSS 产物，同时作为旧页 `static/tailwind.css` | 旧页样式层改为独立入口，内容不变；SPA 新建自身样式 |
| `web/vite.config.ts`、`scripts/build.sh`、`Dockerfile` | 构建与产物复制 | 输出两个样式产物，旧页产物固定名 `tailwind.css` |
| `internal/shell/server/server.go` | `/app/`、`/f/<id>/` 挂载、`/api/nav` | 不改；新增通用重定向辅助放 `internal/shell` |
| `internal/feature/{dashboard,errmon,latmon,userbalance}/`、`datasource/feature.go` 的 `/monitor` | 旧页 HTML 提供与 `go:embed` | 改为重定向；删除旧 `ui/` 文件；API 处理函数不动 |
| `internal/shell/server/static/shell-nav.js`、`shell-table.js`、`shell.css` | 旧页公共脚本与样式 | 不改（D4） |
| `web/src/routeTree.gen.ts`、`routes/`、`features/modeltest/` | 2026-06 遗留，未被构建引用 | 不改 |

## 任务

### T-01 外层框架与公共组件

- **Outcome**：`/app/` 外层框架换成分析站视觉，所有导航项暂时仍以 iframe 承载；公共组件、请求层、权限与反馈能力就绪；旧页外观不变。覆盖 AC-1、AC-2、AC-3（iframe 部分）、AC-9、AC-10（框架部分）、AC-11、AC-12、AC-15。
- **Implementation essentials**：沿用现有 hash 格式与 `/api/nav` 规范化逻辑；侧栏、顶栏、页头、抽屉、底部入口按分析站 token 重做，导航图标改内联 SVG；新增原生页面注册表（路径 → 组件，支持 `/f/errmon/detail?...` 这类子路由归属到导航项）；iframe 承载保留视口模式名单、`watchMobileFrame`、登录页检测，并增加「iframe 落到 `/app/` 时顶层跳出」；请求层统一处理 401；反馈组件实现铁律 11/12 语义（确认框遮罩与 ESC 无效、表单弹窗不可遮罩关闭、展示型弹窗与抽屉可关闭）；权限 hook 读导航项 `level`；Go 侧新增通用重定向辅助（`/app/#` + 编码后的路径与查询串，302）与单元测试；样式拆分为 SPA 样式与旧页样式层两个产物，`build.sh` 与 Dockerfile 同步；README 与 CLAUDE.md 更新前端架构描述。
- **Verification**：先写重定向辅助的 Go 测试（RED）；`npx tsc --noEmit`、`npm run build`、`bash scripts/check_tailwind_layer.sh`、`go test ./internal/shell/...`；旧页样式层改动前后产物做规则级对比；浏览器（真实服务 + 数据副本）截图框架、导航切换、旧 hash、iframe 旧页、跳出逻辑、390px 抽屉。
- **Handoff**：组件与 hook 的导出接口（见 T-03 使用方式）、页面注册表、重定向辅助 `shell.RedirectToApp`。

### T-02 用户余额监控原生页（参考实现）

- **Outcome**：`userbalance` 原生渲染并与 [userbalance.md](../specs/2026-11-29-ops-site-analytics-ui-parity/userbalance.md) 对等；`/f/userbalance/` 重定向；旧 `ui/` 删除。覆盖 AC-4、AC-5、AC-6、AC-7、AC-8、AC-13、AC-14、AC-16。
- **Implementation essentials**：作为其余页面的参考写法：页面数据 hook（骨架、保留旧数据刷新、错误横幅重试、过期响应丢弃）、站点选择、筛选栏、表格与窄屏卡片、表单弹窗、删除确认。只调用清单列出的接口。
- **Verification**：先改 `mount_test.go` 断言 302（RED）再改 Go；浏览器拦截请求注入模拟数据，逐项走清单「验收要点」，含 500 重试、403 写失败、只读 level、重复提交。
- **Handoff**：页面写法约定（文件布局、hook 用法、模拟数据脚本结构）供 T-03 至 T-06 复用。

### T-03 延迟预警原生页

- **Outcome**：`latmon` 原生渲染并与 [latmon.md](../specs/2026-11-29-ops-site-analytics-ui-parity/latmon.md) 对等；`/f/latmon/` 重定向；旧 `ui/` 删除。覆盖 AC-4、AC-5、AC-7、AC-8、AC-13、AC-14、AC-16。
- **Implementation essentials**：沿用 T-02 写法；配置表单（`PUT /api/config`）按铁律 12；只修改 `web/src/features/latmon/` 与 `internal/feature/latmon/`。
- **Verification**：`mount_test.go` 先 RED 后 GREEN；`go test ./internal/feature/latmon/...`；浏览器模拟数据走查。

### T-04 报错监控原生页（列表、详情、日志抽屉）

- **Outcome**：`errmon` 列表、事件详情与日志抽屉原生渲染并与 [errmon.md](../specs/2026-11-29-ops-site-analytics-ui-parity/errmon.md) 对等；`/f/errmon/` 与 `/f/errmon/detail?event=<id>` 重定向；旧 `ui/` 删除。覆盖 AC-4、AC-5、AC-6、AC-8、AC-13、AC-14、AC-16。
- **Implementation essentials**：详情为注册表子路由，返回列表保留筛选；处理、重开操作走确认；只修改 `web/src/features/errmon/` 与 `internal/feature/errmon/`（`poll_job.go` 的链接格式不变）。
- **Verification**：`mount_test.go` 先 RED 后 GREEN（含 event 参数保留）；浏览器模拟数据走查，含深链打开指定事件。

### T-05 渠道健康原生页

- **Outcome**：`dashboard` 原生渲染并与 [dashboard.md](../specs/2026-11-29-ops-site-analytics-ui-parity/dashboard.md) 对等；`/f/dashboard/` 重定向；旧 `ui/` 删除，`ui_contract_test.go` 改为重定向断言。覆盖 AC-4、AC-5、AC-13、AC-14。
- **Implementation essentials**：只修改 `web/src/features/dashboard/` 与 `internal/feature/dashboard/`；跨页链接改为外层框架内导航。
- **Verification**：Go 测试先 RED 后 GREEN；浏览器使用数据副本中已有的 dashboard 快照，必要时补模拟数据。

### T-06 渠道余额监控原生页

- **Outcome**：`datasource-monitor` 原生渲染并与 [channel-balance.md](../specs/2026-11-29-ops-site-analytics-ui-parity/channel-balance.md) 对等；`/f/datasource/monitor` 重定向；删除 `datasource/ui/monitor.html`。覆盖 AC-4、AC-5、AC-6、AC-8、AC-13、AC-14。
- **Implementation essentials**：权限取 `datasource-monitor` 导航项 level；只修改 `web/src/features/channel-balance/` 与 `internal/feature/datasource/` 中 `/monitor` 路由及其测试；数据源设置其余页面不动。
- **Verification**：Go 路由测试先 RED 后 GREEN；浏览器使用数据副本中的 14 个上游目标与历史数据。

### T-07 集成验收与交付准备

- **Outcome**：完整构建与产物提交、全量 Go 测试、AC-1 至 AC-16 的浏览器验收记录、CHANGELOG 条目。覆盖 AC-1 至 AC-16。
- **Implementation essentials**：按 `scripts/build.sh` 全流程重建并提交 `static/app` 与 `static/tailwind.css`；复核分析站基线（OQ-5）；验收证据写入 `.aib-runtime/evidence/`，精简记录随 PR 提交。
- **Verification**：`bash scripts/build.sh` 中的扫描、构建、样式层检查与 `go build`；`go test ./...`；浏览器验收脚本全量运行。

## 执行说明

- T-03 至 T-06 依赖 T-02 的写法约定，彼此独立，可委派并行执行。共享资源冲突：`web/dist`（只允许 T-07 运行完整构建）、页面注册表（T-02 先放好 5 个入口，委派任务只替换自己的页面文件）、Git 索引（委派任务不执行 git 命令，由协调者审查后提交）。
- 委派任务的写入范围：`web/src/features/<page>/`、对应 Go Feature 包、`qa/analytics-ui/<page>*`；只读：公共组件、外层框架、对等清单。

<!-- AIB_TASK_DAG_START -->
```json
{
  "contract": "dev-tasks/v1",
  "tasksRef": "TASKS-ops-site-analytics-ui",
  "featureRef": "FEAT-ops-site-analytics-ui",
  "contractVersion": "dev-tasks/v1",
  "sourceRefs": [
    "ops-site/docs/superpowers/specs/2026-11-29-ops-site-analytics-ui-design.md@aa3c8f384"
  ],
  "statusAuthority": "Plane / Agent-OS",
  "createdAt": "2026-11-29T00:00:00Z",
  "tasks": [
    {
      "taskRef": "T-01",
      "result": "外层框架换成分析站视觉，公共组件、请求层、权限与反馈就绪，旧页外观不变",
      "dependsOn": [],
      "risk": "medium",
      "acceptanceRef": [
        "AC-1",
        "AC-2",
        "AC-3",
        "AC-9",
        "AC-10",
        "AC-11",
        "AC-12",
        "AC-15"
      ],
      "executionMode": "native",
      "status": "PASS",
      "verification": [
        "npx tsc --noEmit",
        "npm run build",
        "bash scripts/check_tailwind_layer.sh",
        "go test ./internal/shell/...",
        "browser: shell screenshots, nav, legacy iframe, breakout, 390px drawer"
      ],
      "evidenceRef": [
        "commit 4e0dc4693",
        ".aib-runtime/evidence/ops-site-analytics-ui/t01/shell.json (10/10 PASS)",
        ".aib-runtime/evidence/ops-site-analytics-ui/t01-visual/legacy-visual.json (7/7 PASS)",
        "go test ./internal/shell/... PASS",
        "tsc --noEmit PASS",
        "npm run build PASS"
      ],
      "notes": "scripts/check_tailwind_layer.sh 与 4 个铁律静态扫描在 aa3c8f384 上已失败（datasource 三个页面内联 <style>、扫描脚本引用已删除路径），与本任务无关，T-07 汇总报告。"
    },
    {
      "taskRef": "T-02",
      "result": "用户余额监控原生页与对等清单一致，旧地址重定向",
      "dependsOn": [
        "T-01"
      ],
      "risk": "medium",
      "acceptanceRef": [
        "AC-4",
        "AC-5",
        "AC-6",
        "AC-7",
        "AC-8",
        "AC-13",
        "AC-14",
        "AC-16"
      ],
      "executionMode": "native",
      "status": "PASS",
      "verification": [
        "go test ./internal/feature/userbalance/...",
        "browser fixture walkthrough"
      ],
      "evidenceRef": [
        "commit 0d282f752",
        ".aib-runtime/evidence/ops-site-analytics-ui/t02/userbalance.json (16/16 PASS)",
        "go test ./internal/feature/userbalance/ PASS"
      ]
    },
    {
      "taskRef": "T-03",
      "result": "延迟预警原生页与对等清单一致，旧地址重定向",
      "dependsOn": [
        "T-02"
      ],
      "risk": "medium",
      "acceptanceRef": [
        "AC-4",
        "AC-5",
        "AC-7",
        "AC-8",
        "AC-13",
        "AC-14",
        "AC-16"
      ],
      "executionMode": "delegated",
      "status": "PASS",
      "verification": [
        "go test ./internal/feature/latmon/...",
        "browser fixture walkthrough"
      ],
      "evidenceRef": [
        "commit 63e3b3894",
        ".aib-runtime/evidence/ops-site-analytics-ui/t07c/latmon (25/25 PASS)",
        "go test ./internal/feature/latmon/... PASS"
      ]
    },
    {
      "taskRef": "T-04",
      "result": "报错监控列表、详情与日志抽屉原生页与对等清单一致，旧地址与钉钉深链重定向",
      "dependsOn": [
        "T-02"
      ],
      "risk": "medium",
      "acceptanceRef": [
        "AC-4",
        "AC-5",
        "AC-6",
        "AC-8",
        "AC-13",
        "AC-14",
        "AC-16"
      ],
      "executionMode": "delegated",
      "status": "PASS",
      "verification": [
        "go test ./internal/feature/errmon/...",
        "browser fixture walkthrough incl. deep link"
      ],
      "evidenceRef": [
        "commit 7fcd83b1f",
        ".aib-runtime/evidence/ops-site-analytics-ui/t07c/errmon (33/33 PASS)",
        "go test ./internal/feature/errmon/... PASS"
      ]
    },
    {
      "taskRef": "T-05",
      "result": "渠道健康原生页与对等清单一致，旧地址重定向",
      "dependsOn": [
        "T-02"
      ],
      "risk": "medium",
      "acceptanceRef": [
        "AC-4",
        "AC-5",
        "AC-13",
        "AC-14"
      ],
      "executionMode": "delegated",
      "status": "PASS",
      "verification": [
        "go test ./internal/feature/dashboard/...",
        "browser walkthrough with data copy"
      ],
      "evidenceRef": [
        "commit a777dc7c8",
        ".aib-runtime/evidence/ops-site-analytics-ui/t07c/dashboard (20/20 PASS)",
        "go test ./internal/feature/dashboard/... PASS"
      ]
    },
    {
      "taskRef": "T-06",
      "result": "渠道余额监控原生页与对等清单一致，旧地址重定向",
      "dependsOn": [
        "T-02"
      ],
      "risk": "medium",
      "acceptanceRef": [
        "AC-4",
        "AC-5",
        "AC-6",
        "AC-8",
        "AC-13",
        "AC-14"
      ],
      "executionMode": "delegated",
      "status": "PASS",
      "verification": [
        "go test ./internal/feature/datasource/...",
        "browser walkthrough with data copy"
      ],
      "evidenceRef": [
        "commit 151d5c1d7",
        ".aib-runtime/evidence/ops-site-analytics-ui/t07c/channel-balance (24/24 PASS)",
        "go test ./internal/feature/datasource/... PASS"
      ]
    },
    {
      "taskRef": "T-07",
      "result": "完整构建、产物、全量测试与 AC-1 至 AC-16 浏览器验收记录就绪",
      "dependsOn": [
        "T-03",
        "T-04",
        "T-05",
        "T-06"
      ],
      "risk": "medium",
      "acceptanceRef": [
        "AC-1",
        "AC-2",
        "AC-3",
        "AC-4",
        "AC-5",
        "AC-6",
        "AC-7",
        "AC-8",
        "AC-9",
        "AC-10",
        "AC-11",
        "AC-12",
        "AC-13",
        "AC-14",
        "AC-15",
        "AC-16"
      ],
      "executionMode": "native",
      "status": "PASS",
      "verification": [
        "bash scripts/build.sh steps",
        "go test ./...",
        "browser acceptance suite"
      ],
      "evidenceRef": [
        "commits d39621c12 ce631fe33",
        ".aib-runtime/evidence/ops-site-analytics-ui/t07c: shell 12/12, deeplinks 6/6, legacy-visual 7/7, userbalance 17/17, latmon 25/25, errmon 33/33, dashboard 20/20, channel-balance 24/24",
        "go vet ./... PASS; go test ./... PASS",
        "tsc --noEmit PASS; npm run build PASS; Dockerfile web stage simulated, tailwind.css identical"
      ],
      "notes": "build.sh 在 aa3c8f384 上已失败：4 个铁律扫描脚本引用已删除路径或命中既有代码，check_tailwind_layer.sh 因 datasource linked/login/view 三页内联 <style> 失败；本 PR 未改这些文件，构建产物与 go build 单独验证通过。"
    }
  ]
}
```
<!-- AIB_TASK_DAG_END -->
