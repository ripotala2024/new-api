# token-portal 重构设计：令牌服务中心

> 状态：已批准（brainstorm 2026-08-06）  
> 范围：Path B / Tier 2 维护性重构  
> 源站：`token-viewer/` → 目标：`token-portal/`

## 1. 背景与问题

当前 `token-viewer` 定位为「用户令牌自助查询站」：用户粘贴 API 令牌后查看余额、统计与调用日志。实现上是独立 Go + React SPA（Ant Design 5），单容器、无状态、零 Go 第三方依赖，经管理员 SK 调用主站官方 REST。

业务演进后，该站需要成为**主站令牌登录后的配套服务门户**：

- 继续提供令牌余额 / 日志查询
- 以 iframe 挂载外部服务（生图 MCP、联网 MCP 等）
- 预留项目内未来内置服务（如令牌可用模型状态检测）

因此：目录名与产品文案仍叫「viewer / 令牌查询」会误导；登录后单页 Dashboard 无法承载多服务导航。

## 2. 目标与非目标

### 2.1 一期目标

1. **产品与目录硬切换**：`token-viewer` → `token-portal`（中文名「令牌服务中心」）
2. **文案重定位**：登录页、document title、顶栏、README/CLAUDE.md 对齐门户叙事
3. **登录后 App Shell**：顶栏 + 侧栏；现有查询能力降级为内置功能页「令牌查询」
4. **iframe 扩展框架**：环境变量注册外链服务；侧栏动态入口；页面内嵌 iframe
5. **功能包拆分**：后端 / 前端按 shell · viewer · iframe 边界组织，便于后续加内置服务

### 2.2 明确非目标（一期不做）

- 真实对接生图 MCP / 联网 MCP 的业务逻辑（只提供可配置 iframe 壳）
- 新内置服务实现（如模型状态检测）—— 仅保留菜单分组与代码目录扩展点
- 双镜像 / 双 CI 标签过渡期
- 向 iframe 传递用户令牌（query / postMessage 均不做）
- 权限矩阵、服务收藏、多令牌切换
- 主站 classic/default 双端（本站是独立 SPA，不适用）
- 引入 Go 第三方依赖、数据库、卷、Nginx 拆分前端

## 3. 产品定位与命名

| 维度 | 取值 |
|------|------|
| 目录 / Go module 末段 | `token-portal` |
| 二进制 / 镜像 / 容器名 | `token-portal` |
| CI 标签前缀 | `token-portal-*`（替代 `token-viewer-*`） |
| 中文产品名 | 令牌服务中心 |
| 品牌短称 | 仍用「灵妙」系列（`BRAND.company` / `short` 可保留） |
| 默认 tagline | 用令牌登录，进入配套服务 |
| 开发脚本 | `tp-dev.sh` / `tp-dev.py`，运行态目录 `.tp-dev/` |
| 环境变量前缀 | **全切 `TP_*`**（旧 `TV_*` 不兼容，文档写迁移） |

### 3.1 与周边系统边界

| 系统 | 关系 |
|------|------|
| 主站 new-api | 数据源；仅官方 REST（token search / log / log stat / status） |
| ops-site | **无**代码 import、**无**共享 DB/配置；注释可引用历史坑 |
| 外部 MCP Web UI | 仅 iframe URL 嵌入；登录与鉴权由对方自管 |

## 4. 信息架构与路由

### 4.1 登录前

- 单页 Login：品牌区 + 令牌输入
- FEATURES 叙事改为门户向（示例）：
  - 令牌查询：额度与调用明细
  - 服务入口：扩展与内置服务一站到达
  - 安全无痕：令牌不落盘，关页即清

### 4.2 登录后壳

**顶栏**

- 左：Logo +「令牌服务中心」
- 中/右：命中站点展示名、令牌名、退出（现有刷新行为保留在令牌查询页内，不强制进顶栏全局刷新）

**侧栏（两组）**

1. **内置服务**
   - 令牌查询（一期唯一实现）
   - （未来）模型状态检测 等 — 一期不渲染未实现项
2. **扩展服务**
   - 来自 `TP_SERVICES` 的动态项；空配置时该组可隐藏或显示空态文案

**默认落地**：`/app/token`（令牌查询）

### 4.3 前端路由

一期引入轻量客户端路由（推荐 `react-router` DOM；若依赖审查过严可用自研 path 匹配，但需覆盖刷新深链）。

| 路径 | 视图 | 守卫 |
|------|------|------|
| `/` | 有会话 → 重定向 `/app/token`；无会话 → Login | — |
| `/login` | Login | 有会话可重定向进壳 |
| `/app/token` | 令牌查询（原 Dashboard） | 需会话 |
| `/app/services/:id` | iframe 页 | 需会话；id 必须在服务列表中 |
| 其它 `/app/*` | 404 或回 `/app/token` | 需会话 |

刷新后从 `sessionStorage` 恢复会话；未登录访问 `/app/*` 回登录并保留可选 `next`（YAGNI：一期可不做 next，统一回 `/app/token`）。

## 5. 架构与包拆分

### 5.1 目标目录（示意）

```
token-portal/
├── cmd/token-portal/main.go
├── internal/
│   ├── config/                 # TP_STATIONS / TP_PORT / TP_SERVICES
│   ├── upstream/               # 主站 REST（基本迁自现网）
│   └── feature/
│       ├── shell/              # mux 组装、SPA embed、公共 404、GET /api/services
│       ├── viewer/             # login / overview / logs / locate
│       └── iframe/             # 服务注册表校验与 DTO（可选薄包）
├── web/
│   └── src/
│       ├── shell/              # AppLayout、侧栏、路由守卫
│       ├── features/
│       │   ├── token-viewer/   # 原 Dashboard + Overview + Log*
│       │   └── iframe-service/ # IframePage
│       ├── pages/Login.tsx     # 或 features/auth
│       └── lib/                # api / session / brand / types
├── tp-dev.sh
├── tp-dev.py
├── Dockerfile
└── docker-compose.yml
```

### 5.2 后端职责

**`config`**

- `TP_STATIONS`：格式与现 `TV_STATIONS` 相同（`id|展示名|base_url|管理员SK|管理员uid`）
- `TP_PORT`：默认端口建议仍 3003（减少部署旁路变更）；文档标明
- `TP_SERVICES`：`id|标题|url|icon`（icon 可选）
  - 分隔与多行 / `#` 注释风格对齐 stations
  - 校验：`id` 非空且唯一；`url` 必须为绝对 `http`/`https`；禁止 javascript: 等危险 scheme
  - 解析失败：进程启动失败（fail-fast），与 stations 一致

**`feature/shell`**

- 创建 `http.ServeMux`，注册：
  - viewer API：`POST /api/login`、`/api/overview`、`/api/logs`
  - `GET /api/services` → 返回 `{ items: [{ id, title, icon, url }] }`
  - SPA embed 与静态资源缓存头（从现 `viewer/embed.go` 迁入）
  - API 兜底 404 按方法分别注册，避免 Go 1.22 mux 冲突（保留现有测试约束）

**`feature/viewer`**

- 保留 locate 多站语义与全部现有测试锁定行为：
  - 命中即停、preferred 站优先、单站故障不阻断、全站故障回上游错误而非「令牌不存在」
  - 401 / 脱敏多命中拒绝 / token_id 过滤日志

**`feature/iframe`**

- 提供服务列表只读访问；**不**反向代理 iframe 内容、**不**改写 HTML、**不**注入令牌

### 5.3 前端职责

**`shell`**

- `AppLayout`：顶栏 + 侧栏 + `Outlet`
- 启动后（已登录）拉取 `/api/services` 填充扩展菜单
- 菜单选中态与路由同步

**`features/token-viewer`**

- 原 Dashboard 主体下沉；去掉整页顶栏品牌区（改由 shell 提供），保留筛选 / 概览 / 日志

**`features/iframe-service`**

- 根据 `:id` 在服务列表中解析 url
- `<iframe src={url} title={title} sandbox="allow-scripts allow-same-origin allow-forms allow-popups" />`
  - sandbox 默认值写入设计；若某外部站不兼容，二期再做 per-service sandbox 覆盖
- **禁止**把用户 token 拼进 url 或通过 postMessage 发送
- 未知 id：页内空态 + 回令牌查询链接

**`lib/brand`**

```ts
product: '令牌服务中心'
tagline: '用令牌登录，进入配套服务'
// company / short / colors 可保持
```

`index.html` title / description 同步。

### 5.4 铁律（继承并重申）

1. Go 侧零第三方依赖（无 `go.sum` require）
2. 无状态：无 DB、无卷、会话仅浏览器 `sessionStorage`
3. 管理员 SK 仅服务端；响应不下发 SK / 完整内部机密
4. 用户令牌：不落盘、不进 slog、接口走 POST body
5. 只走官方 REST，禁止 SQL 通道
6. 单容器单进程 embed 前端
7. iframe 不接收门户令牌

## 6. 配置与 API 契约

### 6.1 环境变量迁移

| 旧 | 新 |
|----|----|
| `TV_STATIONS` | `TP_STATIONS` |
| `TV_PORT` | `TP_PORT` |
| — | `TP_SERVICES`（新增） |

`.env.example`、compose、`tp-dev` 注入、README 迁移说明必须同步。部署方需一次改 env，无兼容层。

### 6.2 `TP_SERVICES` 示例

```env
TP_SERVICES="image-mcp|生图服务|https://image.example.com|
web-mcp|联网服务|https://web.example.com|global"
```

### 6.3 `GET /api/services`

- 鉴权：一期可无用户令牌（列表非敏感；url 本就公开）。若需防枚举站点地图，可后续要求登录，但 shell 菜单需登录后才拉，已足够。
- 响应：

```json
{
  "success": true,
  "data": {
    "items": [
      { "id": "image-mcp", "title": "生图服务", "url": "https://image.example.com/", "icon": "" }
    ]
  }
}
```

（若项目统一裸 data 而非信封，实现时与现有 viewer JSON 写法对齐，不引入第二种信封风格。）

## 7. 硬切换影响面

| 触点 | 动作 |
|------|------|
| 目录 `token-viewer/` | rename → `token-portal/` |
| `go.mod` module | `.../token-portal` |
| import 路径 | 全量替换 |
| `cmd/token-viewer` | `cmd/token-portal` |
| Dockerfile 产物 / ENTRYPOINT | `token-portal` |
| `docker-compose.yml` | 服务名、image、container_name |
| 根 `.cnb.yml` | `token-viewer-*` 触发器与镜像名 → `token-portal` |
| `tv-dev.sh` / `tv-dev.py` | `tp-dev.*`；内部日志标签、PID 目录 |
| 文档 | README、CLAUDE.md、相关 plan 引用（仅活跃文档） |
| 根仓库其它引用 | `rg token-viewer` 清扫（compose 注释、记忆文档按需） |

**发布说明要点**：旧 CI 标签 `token-viewer-v*` 不再构建；镜像仓库新名；env 前缀破坏性变更。

## 8. 测试与验收

### 8.1 后端（自动化）

- 迁入后全绿：locate 多站、故障语义、preferred、路由不 panic
- 新增：`TP_SERVICES` 解析（合法 / 重复 id / 非法 scheme / 空 id）
- 新增：`GET /api/services` 返回项与配置一致
- config：仅识别 `TP_*`，不再读 `TV_*`

### 8.2 前端 / 手工

1. 登录成功 → 进入带顶栏侧栏的壳，默认令牌查询数据与改版前一致
2. 侧栏「令牌查询」内容完整：概览、筛选、日志、限流提示、401 回登录
3. 配置 1～2 个 `TP_SERVICES` 后侧栏出现扩展项；点击 iframe 加载目标 URL
4. DevTools 确认 iframe `src` 无 token 查询参数
5. 未配置扩展服务时侧栏不报错
6. `tp-dev` up / build / 日志命令可用
7. 本地 `docker compose build` 镜像名与入口正确

### 8.3 回归关注

- 额度展示口径（`/api/status`）
- 日志 `token_id` 过滤
- 限流时页码回滚与单次 warning

## 9. 实施分期建议

| 步骤 | 内容 |
|------|------|
| T1 | 目录与 module / CI / 脚本 / env 前缀硬切换，行为不变 |
| T2 | 后端 shell 拆分 + `TP_SERVICES` + `/api/services` |
| T3 | 前端壳 + 路由 + 令牌查询迁入功能页 + 文案 |
| T4 | iframe 页与侧栏动态菜单 |
| T5 | 文档与验收 |

可在同一 PR 或按 T1 / T2–T4 拆 PR；若拆分，T1 必须先合以免半新旧路径。

## 10. 风险与缓解

| 风险 | 缓解 |
|------|------|
| 硬切换导致线上仍用旧镜像/env | CHANGELOG + README 迁移专节；发布 checklist |
| iframe 被对方 `X-Frame-Options` / CSP 拒绝 | 文档说明需对方允许嵌入；页内展示明确错误态 |
| sandbox 过严导致外站不可用 | 默认值可文档化；二期 per-id 覆盖 |
| 引入路由后 SPA 深链 404 | embed 层继续 fallback `index.html`（保持现逻辑） |
| 包拆分过度改动引入回归 | 先搬测试再搬代码；viewer 行为测试不删 |

## 11. 成功标准

1. 仓库内用户可见名称与路径以 `token-portal` / 「令牌服务中心」为准，无残留「仅查询站」主叙事
2. 用户令牌登录后看到导航壳；令牌查询为其中一页且功能不回退
3. 运维仅通过 `TP_SERVICES` 即可挂上外链服务入口，无需改代码
4. 安全铁律与现网测试语义保持

## 12. 决策记录

| 决策 | 选择 | 理由 |
|------|------|------|
| 产品名 | token-portal / 令牌服务中心 | 门户语义清晰；中文用「服务中心」强调多服务 |
| 一期范围 | 骨架 + iframe 框架 | 验证扩展模型，不做真实 MCP 业务 |
| 导航 | 顶栏 + 侧栏 | 信息层次完整，利于分组扩展 |
| iframe 配置 | `TP_SERVICES` env | 无状态、与 stations 一致 |
| 令牌进 iframe | 否 | 安全与现铁律 |
| 旧名兼容 | 硬切换 | 避免长期双名 |
| env 前缀 | 全切 `TP_*` | 与产品名一致；接受一次运维成本 |
| 实现结构 | 功能包拆分 | 为后续内置服务留边界 |
| 方案对比未选 | 轻壳不拆包 / 微前端 | 前者扩展边界弱；后者过度设计 |
