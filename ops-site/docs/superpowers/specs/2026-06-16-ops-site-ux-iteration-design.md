# ops-site 体验迭代设计（9 项打包）

> 日期：2026-06-16
> 范围：ops-site 子站一次性体验迭代，含 9 项用户诉求。
> 架构基线：vanilla 内嵌 HTML + `shell-nav.js` 注入式外壳，无 React；各功能实现 `shell.Feature` 接口。
> 权威前置文档：`docs/superpowers/specs/2026-06-15-ops-site-shell-design.md`、`docs/superpowers/plans/_shared-contract.md`、`docs/superpowers/specs/mockups/*.html`、根 `CLAUDE.md`、`ops-site/CLAUDE.md`。

## 1. 背景与目标

上一轮已产出 6 个定稿 mockup（`balance/channel/dashboard/logdegrade/modeltest/_skeleton`），但实现与 mockup 偏差较大。本轮目标：

1. 统一外壳体验（菜单分组、退出、表格风格），消除"实现跑偏 mockup"的横切根因。
2. 让若干功能页从"只读/无持久化"升级为"可在线编辑"。
3. 把独立 benchmark 工具收编为 ops-site 一等 Feature。
4. 在受控护栏下放行只读 SQL，降低查询类操作的登记摩擦。

### 9 项诉求归类

| # | 诉求 | 类别 | 拍定方向 |
|---|---|---|---|
| ① | 菜单分类 + 退出按钮 | A 外壳横切 | 按职能 4 分组 + sidebar 底部退出 |
| ② | 模型测试模板可编辑（中文分类） | B 单 Feature | 模板入库，SK 仍不存 |
| ③ | 号池入口 → 关联系统 + 可编辑 | B 单 Feature | 改名 + 站点列表入库 |
| ④ | 余额监控 CSV/xlsx 导入 | B 单 Feature | 上传 → 预览 → 确认入库 |
| ⑤ | 告警测试页钉钉 webhook 在线调试 | B 单 Feature | env 默认 + 临时 override |
| ⑥ | benchmark 集成为 feature（原目录删） | B 单 Feature | 重写为 Feature |
| ⑦ | 表格风格统一成渠道管理页 | A 外壳横切 | 抽 `shell-table.js` 共享组件 |
| ⑧ | SQL query 类放行直发 | B 单 Feature（动主站） | 主站开只读端点 |
| ⑨ | 全量与 mockup 比对纠偏 | A 外壳横切 | agent-browser 实地比对全量纠偏 |

## 2. 外壳横切基线（A 类）

### 2.1 菜单分组 + 退出按钮（①）

**现状**：`internal/shell/server/server.go` 把每个 Feature 的 `Title()` 平铺进 `s.nav`，`/api/nav` 返回扁平数组；`shell-nav.js` 直接 map 成链接；topbar 右侧仅时钟 + 头像，无退出。

**改法**（不改 `shell.Feature` 接口签名）：

- 分组归属放外壳侧映射表 `featureGroup map[string]string`（在 `server.go`），避免逐 Feature 改签名。
- `/api/nav` 返回结构升级为分组数组：`[{group, order, items:[{id,title,path}]}]`，分组顺序固定。
- `shell-nav.js` 渲染分组标题（`.ops-nav-group`）+ 组内链接 + 组间分隔。
- 退出按钮置 sidebar 底部（基线 `_skeleton.html` 位置）；后端新增 `POST /logout` 清 HMAC cookie 并 302 跳 `/login`；`shell-nav.js` 底部注入退出项。

**4 分组归属（按职能）**：

| 分组 | 顺序 | Feature（id） |
|---|---|---|
| 监控 | 1 | `dashboard` 渠道健康总览、`balance` 余额监控、`logdegrade` 日志降级 |
| 运维 | 2 | `channel` 渠道管理、`maintenance` 数据维护、`sqltpl` SQL 模板 |
| 测试 | 3 | `modeltest` 模型测试、`alert` 告警测试、`benchmark` 性能压测 |
| 入口 | 4 | `portal` 关联系统、`report` BI 报表 |

### 2.2 表格风格统一（⑦）

**现状**：channel 页表格是视觉基线；其余页各写各的表格 HTML，风格不一。

**改法**：抽共享表格组件 `internal/shell/server/static/shell-table.js`（vanilla，与 `shell-nav.js` 同级，经 `/static/` 提供）。

- 提供统一渲染函数：表头、行、分页、空态、加载态、行操作区。
- 以 channel 页当前表格 DOM 结构 + class 为基线，对应 CSS 收进共享 `shell.css`（若尚无则新建并由 `shell-nav.js` 注入 `<link>` 或内联）。
- 各 Feature 页引入后传数据即用，不再自写表格 DOM。

### 2.3 全量视觉纠偏机制（⑨）

纠偏不靠印象，靠 agent-browser 实地比对：

1. 起 ops-site dev（`ops-dev.py`），agent-browser 逐页截图。
2. 有 mockup 的页（balance/channel/dashboard/logdegrade/modeltest）：mockup HTML 与实现页并排比对，产出偏差清单（布局/间距/配色/组件）。
3. 无 mockup 的页（report/sqltpl/maintenance/alert/portal/benchmark）：以 channel 风格 + `shell-table.js` 为基线补齐。
4. 偏差逐项修复，修完重新截图复验。

## 3. 单 Feature 改造（B 类）

### 3.1 modeltest 模板可编辑（②）

**方向**：模板入库（modeltest 专属 SQLite），**SK 绝不入库**（铁律8）。

- modeltest 从薄客户端升级为有状态 Feature：实现 `Migrations()`，在 `serve.go` 的 `featureMigrations()` 注册 `modeltest.NS`。
- 表 `modeltest_template`：`id / name / category / prompt / params(JSON TEXT) / expect / sort / created_at`。**无 url/sk 列**。
- 分类用中文，`category` 存中文串（如"对话/补全/推理/工具调用"），用户在编辑 UI 自定义，不写死枚举。
- UI：列表 + 弹窗编辑（增删改查）。执行测试时用户仍临时输 url+sk，从模板取 prompt/params 填入，**测完即丢**。

### 3.2 portal 改名 + 可编辑（③）

**方向**：`号池入口` → `关联系统`，站点列表可在线编辑。

- `Title()` 改 `"关联系统"`；`ID()` 保持 `portal`（不动路由/兼容）。
- 升级为有状态：站点列表入 portal 专属 SQLite，UI 可增删改（name/url/icon）；`portal.yaml` 作为初始 seed 首次导入。
- 菜单归"入口"组。

### 3.3 balance CSV/xlsx 导入（④）

**方向**：上传 → 预览 → 确认入库。

- 模板列严格对齐 `balance_target` 表：`name / base_url / sk / threshold / enabled`（唯一键 `name`）。
- 流程：
  1. `GET /f/balance/api/import/template?fmt=csv|xlsx` 下载空模板。
  2. 上传填好文件 → `POST /f/balance/api/import/preview` 后端解析，返回差异预览（新增/更新/冲突/错误行）。
  3. 确认 → `POST /f/balance/api/import/commit` 按 `name` upsert 入库。
- xlsx 解析引入 `excelize`。SK 列属敏感数据，**预览回显打码**，入库正常存（balance 表本就存 sk）。

### 3.4 alert 钉钉 webhook 在线调试（⑤）

**方向**：env 默认 + 临时 override。

- 告警测试页加 webhook 输入框，默认带出 `.env` 的 `OPS_DINGTALK_WEBHOOK`（打码显示）。
- 用户可临时改地址，"发送测试" → `POST /f/alert/api/test` 用**请求体里的 webhook**发送，不持久化、不写回 `.env`。
- 生产通知仍走 `.env` 注入的 `Deps.Notify`，不受调试框影响。

### 3.5 benchmark 重写为 Feature（⑥）

**方向**：重写为 ops-site Feature，原 `benchmark/`（仓库根）删除。

- 新建 `internal/feature/benchmark/`，实现 Feature 接口，路由 `/f/benchmark/`；压测指标时序入 benchmark 专属 SQLite；`Jobs()` 跑聚合 + 按天清理。
- **relay 权限例外**（铁律7冲突处理）：benchmark 用独立 SK（`.env` 的 `OPS_BENCH_SK`），**不入 stations.yaml**；代码注释明确标注"本 Feature 是 relay 权限唯一例外，仅用于压测"。
- 移植原 benchmark 能力：多模型 worker 池 + QPS 限速、内置题库、流式/非流式解析、指标聚合（成功率、p50/p95/p99、token、错误分类、时序）。
- UI 用 `shell-table.js` + 图表，套 ops-site 外壳。
- 原 `benchmark/` 目录在 Plan C 末删除。

### 3.6 sqltpl query 放行（⑧）

**方向**：主站开只读端点（唯一动主站部分，隔离成独立 plan 阶段）。

- 主站新增 `POST /api/sql/query`，护栏：
  - 单语句校验（禁分号多语句）。
  - 强制 `SELECT` 前缀；拒绝 `INSERT/UPDATE/DELETE/DROP/ALTER/CREATE/TRUNCATE/...` 等写关键字。
  - 行数上限（复用现有 maxRows 逻辑）。
  - 审计入 `sql_exec_logs`（actor = SK 服务账号）。
  - 受 `SqlExecEnabled` 控制，并加独立开关 `SqlQueryPassthroughEnabled`，**prod 默认关**。
- 跨 DB：遵守根 `CLAUDE.md` Rule 2，不得用 PG-only 语法（query 文本由 ops-site 端编写，需在 UI/文档提示三库兼容）。
- ops-site sqltpl 页：exec 类仍走主站模板登记；query 类直接在 ops-site 写 SQL，经 `Deps.Upstream` 调 `/api/sql/query`。
- **安全提示**：裸 SELECT 仍可读任意表，存在越权读取风险。端点仅 dev/受控环境开启，prod 默认关闭。

## 4. 实施编排（分 3 个 plan，外壳基线先行）

### Plan A · 外壳基线（先做，所有页依赖）

- `/api/nav` 分组结构 + `featureGroup` 映射。
- `shell-nav.js` 分组渲染 + 退出按钮；后端 `POST /logout`。
- `shell-table.js` 共享表格组件 + `shell.css` 收敛（channel 为基线）。
- 适配现有 `nav_test.go` / `server_nav_test.go`，新增退出/分组/表格组件测试。

### Plan B · 各 Feature 改造（依赖 Plan A 表格组件）

顺序：portal 改名（最小）→ alert webhook → modeltest 模板 → balance 导入 → benchmark 重写。

- 每个 Feature 改完即套 `shell-table.js` 统一表格，并顺带完成该页 mockup 纠偏。
- `serve.go` 注册 modeltest/portal/benchmark 新增 `NS` 到 `featureMigrations()`。

### Plan C · 主站只读端点 + 全量纠偏复验（隔离动主站）

- 主站 `POST /api/sql/query` + 护栏 + 审计 + 开关。
- ops-site sqltpl query 直发对接。
- agent-browser 全量逐页比对 mockup，偏差清单逐项修复 + 截图复验。
- 删除旧 `benchmark/` 目录（仓库根）。

## 5. 测试策略

- **后端 Go 单测**：各 Feature 的 store/handler（CRUD、导入解析、webhook override 不持久化、query 护栏拒绝写语句）。主站 `/api/sql/query` 必须有拒绝 `INSERT/UPDATE/DELETE/多语句` 的回归测试。
- **跨 DB**：主站只读端点遵守 Rule 2，SQLite/MySQL/PG 三库兼容。
- **导入解析**：CSV/xlsx 各造正常/缺列/脏数据样例测边界。
- **视觉验证**：agent-browser 截图比对（非单测可覆盖，归 Plan C 人工 + 截图复验）。

## 6. CLAUDE.md / 铁律同步改动

本轮两处突破现有铁律，必须同步更新 `ops-site/CLAUDE.md`，否则后续 agent 会按旧铁律拒 PR：

1. **铁律7（严禁 relay 权限）** 加例外：benchmark Feature 是 relay 权限唯一例外，用独立 `OPS_BENCH_SK`，不入 stations.yaml。
2. **铁律2/10（主站只读经模板化 SQL）** 加例外：query 类可经主站 `/api/sql/query` 只读端点直发（受开关 + 护栏约束）；exec 类仍强制模板登记。
3. **铁律8（modeltest 零持久化）** 澄清措辞：禁的是 SK/token 入库，模板体（不含凭证）可入库。
4. 新增 env：`OPS_BENCH_SK`；主站新增 `SqlQueryPassthroughEnabled`（prod 默认关）。

## 7. 受影响文件清单（预估）

- 外壳：`internal/shell/server/server.go`、`static/shell-nav.js`、新增 `static/shell-table.js`、`static/shell.css`、`nav_test.go`、`server_nav_test.go`。
- Feature：`internal/feature/{modeltest,portal,balance,alert}/`、新增 `internal/feature/benchmark/`、`internal/feature/sqltpl/`（前端）。
- 主站：`controller/sql_exec.go`（新增 query 入口）、`router/api-router.go`、`setting/system_setting`。
- 配置：`ops-site/CLAUDE.md`、`.env.example`、`cmd/ops-site/serve.go`。
- 删除：`benchmark/`（仓库根）。

## 8. 风险与边界

- ⑧ 只读端点为最高风险项，prod 默认关、独立隔离成 Plan C，护栏 + 审计 + 回归测试三重约束。
- ⑥ benchmark relay 权限是经评估的例外，SK 隔离不入注册表，限定压测用途。
- ④ 导入涉及 SK，预览打码、入库走既有 balance 存储路径，不新增 SK 暴露面。
- 品牌保护（根 CLAUDE.md Rule 5）：本轮不触碰 new-api / QuantumNous 任何标识。
