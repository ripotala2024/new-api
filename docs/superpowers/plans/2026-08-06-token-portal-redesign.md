# token-portal 令牌服务中心重构 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 将 `token-viewer` 硬切换为 `token-portal`（令牌服务中心）：顶栏+侧栏门户壳、令牌查询降为内置功能页、可配置 iframe 扩展框架。

**Architecture:** 独立 Go 单进程 + embed SPA。后端按 `feature/shell`（mux/SPA/services API）、`feature/viewer`（login/overview/logs）、`feature/iframe`（服务元数据）拆分；前端按 `shell` + `features/token-viewer` + `features/iframe-service` 拆分；配置全切 `TP_*`，新增 `TP_SERVICES`。

**Tech Stack:** Go 1.22 标准库 only；React 19 + Ant Design 5 + Vite + Bun；一期新增 `react-router-dom`（前端）；无 DB / 无卷。

**Spec:** `docs/superpowers/specs/2026-08-06-token-portal-redesign-design.md`

## Global Constraints

- Go 零第三方依赖（`go.mod` 不得新增 require；无 `go.sum`）
- 无状态：无 DB、无卷；会话仅浏览器 `sessionStorage`
- 管理员 SK 不下发；用户令牌 POST body、不落盘、不进 slog
- 只走官方 REST（`internal/upstream`）；禁止 SQL 通道
- iframe **不**传用户令牌（query / postMessage 皆禁）
- 目录/镜像/CI/脚本硬切换，无 `token-viewer` 双写兼容
- env 全切 `TP_*`（旧 `TV_*` 不读）
- 单容器 embed；前端产物目录随 shell 包迁移
- 中文产品名固定：「令牌服务中心」；tagline：「用令牌登录，进入配套服务」

## File Structure (目标)

```
token-portal/
├── cmd/token-portal/main.go
├── internal/config/{config.go,config_test.go}
├── internal/upstream/…                    # 基本不变，仅 module path
├── internal/feature/shell/{shell.go,embed.go,services.go,shell_test.go,static/}
├── internal/feature/viewer/{viewer.go,api.go,viewer_test.go}
├── internal/feature/iframe/{services.go,services_test.go}  # 可与 shell 薄协作
├── web/src/shell/{AppLayout.tsx,RequireAuth.tsx,menu.tsx}
├── web/src/features/token-viewer/{TokenQueryPage.tsx,components/*}
├── web/src/features/iframe-service/IframePage.tsx
├── web/src/pages/Login.tsx
├── web/src/lib/{api.ts,brand.ts,types.ts,format.ts}
├── web/src/{App.tsx,main.tsx}
├── tp-dev.sh / tp-dev.py
├── Dockerfile / docker-compose.yml / .env.example
└── README.md / CLAUDE.md
```

根仓库：`.cnb.yml` 中 `token-viewer-*` → `token-portal-*`。

## Task 1: 目录与模块硬切换（行为不变）

**Files:**
- Rename: `token-viewer/` → `token-portal/`
- Rename: `token-portal/cmd/token-viewer/` → `token-portal/cmd/token-portal/`
- Modify: `token-portal/go.mod` module path
- Modify: 全部 Go import `.../token-viewer/...` → `.../token-portal/...`
- Modify: `token-portal/Dockerfile` 产物名 / ENTRYPOINT / 注释中的路径
- Modify: `token-portal/docker-compose.yml` 服务名、image、container、env 键（本 task 可先仍 `TV_*`，Task 2 统一切；**推荐本 task 一并改 `TP_*` 避免半新半旧**）
- Modify: `.cnb.yml` 标签与镜像
- Rename: `tv-dev.sh`/`tv-dev.py` → `tp-dev.sh`/`tp-dev.py`；`.tv-dev` → `.tp-dev`；服务名 `token-portal`
- Modify: `token-portal/.gitignore` 中运行目录名
- Modify: 文案暂可不动（Task 5）；但二进制监听日志改为 `token-portal listening`

**Interfaces:**
- Consumes: 无
- Produces: 可 `cd token-portal && go test ./...` 全绿的同行为代码树；module `github.com/QuantumNous/new-api/token-portal`

- [ ] **Step 1: 用 git mv 重命名目录与 cmd**

```bash
git mv token-viewer token-portal
git mv token-portal/cmd/token-viewer token-portal/cmd/token-portal
```

- [ ] **Step 2: 批量替换 module / 标识符**

在 `token-portal/` 与根 `.cnb.yml` 内替换（注意不要误伤历史 docs 文件名，除非活跃引用）：

| 旧 | 新 |
|----|----|
| `github.com/QuantumNous/new-api/token-viewer` | `.../token-portal` |
| `cmd/token-viewer` | `cmd/token-portal` |
| 二进制/镜像 `token-viewer` | `token-portal` |
| `TV_STATIONS` / `TV_PORT` | `TP_STATIONS` / `TP_PORT` |
| `tv-dev` / `.tv-dev` | `tp-dev` / `.tp-dev` |
| compose 服务名 `token-viewer` | `token-portal` |
| `.cnb.yml` `token-viewer-*` / 镜像名 | `token-portal-*` / `token-portal` |

`tp-dev.py` 内服务 dict key、`go run ./cmd/token-portal`、env 校验键、帮助文案同步。

- [ ] **Step 3: 跑测试确认仅路径变更、行为未改**

```bash
cd token-portal && go test ./...
```

Expected: PASS（与改前相同用例）。

- [ ] **Step 4: Commit**

```bash
git add -A token-portal .cnb.yml
git status # 确认无残留 token-viewer 路径（除历史 docs/plans 外）
git commit -m "$(cat <<'EOF'
refactor(token-portal): 目录与模块硬切换 token-viewer → token-portal

同步 CI 标签、Dockerfile、compose、tp-dev 与 TP_* env 前缀。
行为不变，为门户壳重构铺路。

Co-Authored-By: Claude <noreply@anthropic.com>
EOF
)"
```

## Task 2: `TP_SERVICES` 配置解析（TDD）

**Files:**
- Modify: `token-portal/internal/config/config.go`
- Modify: `token-portal/internal/config/config_test.go`
- Modify: `token-portal/.env.example`（追加 `TP_SERVICES` 说明）

**Interfaces:**
- Consumes: 现有 `Station` / `parseStations` 风格
- Produces:

```go
type Service struct {
    ID    string
    Title string
    URL   string
    Icon  string // 可空
}

type Config struct {
    Port     string
    Stations []Station
    Services []Service // 可空切片，非 nil
}

func Load() (*Config, error) // 读 TP_STATIONS / TP_PORT / TP_SERVICES
func parseServices(raw string) ([]Service, error) // 空 raw → empty slice, nil error
```

校验规则：
- 字段：`id|title|url` 至少 3 段；第 4 段 icon 可选
- `id` 非空、唯一
- `url` 必须 `http://` 或 `https://` 前缀（`url.Parse` + scheme 检查）；拒绝 `javascript:` 等
- 多行 / `;` / `#` 注释与 stations 一致
- `TP_SERVICES` 未设置或全空注释 → `Services = []`（门户无扩展菜单，合法）
- `TP_STATIONS` 仍必填

- [ ] **Step 1: 写失败测试**

在 `config_test.go` 追加：

```go
func TestParseServices(t *testing.T) {
	t.Run("多服务与可选 icon", func(t *testing.T) {
		got, err := parseServices(`
			image-mcp|生图服务|https://image.example.com/|
			web-mcp|联网服务|https://web.example.com|global
			# ignore
		`)
		if err != nil {
			t.Fatalf("解析失败: %v", err)
		}
		if len(got) != 2 {
			t.Fatalf("len=%d want 2", len(got))
		}
		if got[0].ID != "image-mcp" || got[0].URL != "https://image.example.com" {
			t.Errorf("首项: %+v", got[0])
		}
		if got[1].Icon != "global" {
			t.Errorf("icon=%q", got[1].Icon)
		}
	})

	t.Run("空配置合法", func(t *testing.T) {
		got, err := parseServices("")
		if err != nil || len(got) != 0 {
			t.Fatalf("got=%v err=%v", got, err)
		}
	})

	t.Run("拒绝非法", func(t *testing.T) {
		cases := []string{
			`bad|无协议|ftp://x`,
			`bad|js|javascript:alert(1)`,
			`a|A|https://a.com
a|A2|https://a2.com`,
			`|无id|https://a.com`,
			`only|two`,
		}
		for _, raw := range cases {
			if _, err := parseServices(raw); err == nil {
				t.Errorf("期望失败: %q", raw)
			}
		}
	})
}
```

- [ ] **Step 2: 跑测试确认失败**

```bash
cd token-portal && go test ./internal/config/ -run TestParseServices -v
```

Expected: FAIL（`parseServices` 未定义）

- [ ] **Step 3: 实现 `parseServices` 与 `Load` 接入**

实现要点：
- URL 去尾斜杠与 stations 一致（或保留 path 尾斜杠——**与 stations 同样 `strings.TrimRight(u, "/")`**，保持一致）
- `Load`：`os.Getenv("TP_SERVICES")` 调用 `parseServices`；stations 错误信息里的 env 名改为 `TP_*`

- [ ] **Step 4: 测试通过**

```bash
cd token-portal && go test ./internal/config/ -v
```

Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add token-portal/internal/config token-portal/.env.example
git commit -m "$(cat <<'EOF'
feat(token-portal): 解析 TP_SERVICES 扩展服务注册表

Co-Authored-By: Claude <noreply@anthropic.com>
EOF
)"
```

## Task 3: 后端 shell / viewer / iframe 拆分 + `/api/services`

**Files:**
- Create: `token-portal/internal/feature/shell/shell.go`
- Create: `token-portal/internal/feature/shell/services.go`
- Move: `token-portal/internal/feature/viewer/embed.go` → `shell/embed.go`（package shell）
- Move: `token-portal/internal/feature/viewer/static/` → `shell/static/`
- Modify: `token-portal/internal/feature/viewer/viewer.go` — `Routes()` 改为只注册 API，或导出 `Register(mux)`
- Modify: `token-portal/internal/feature/viewer/viewer_test.go` — 适配新注册方式；`TestRoutes` 迁到 shell 或保留 API 子集
- Create: `token-portal/internal/feature/shell/shell_test.go`
- Modify: `token-portal/cmd/token-portal/main.go` — 组装 `shell.New(...)`
- Modify: `token-portal/web/vite.config.ts` — `outDir` → `../internal/feature/shell/static`
- Modify: `token-portal/Dockerfile` — COPY embed 路径改为 shell/static
- Modify: `tp-dev.py` 中 embed 产物检测路径（若写死 viewer/static）

**Interfaces:**
- Consumes: `config.Config`（Stations + Services + Port）
- Produces:

```go
// shell
func New(cfg *config.Config, logger *slog.Logger) http.Handler

// viewer：二选一，推荐 Register 便于 shell 组装
func (v *Viewer) Register(mux *http.ServeMux) // POST login/overview/logs

// GET /api/services 响应体与现有 JSON 风格一致（对照 viewer 的 writeJSON）
// 成功：200 + {"items":[{"id","title","url","icon"}]} 或项目现有外层形状
```

行为锁：
- SPA GET 非 `/api/*` → index.html
- 未注册 API → 404 非 HTML
- `GET /api/services` 返回配置的 services（可空数组）
- locate 等 viewer 语义零回归

- [ ] **Step 1: 写 shell 路由 / services 失败测试**

```go
// shell_test.go
func TestServicesAPI(t *testing.T) {
	// 构造 shell，Services 含一项 image-mcp
	// GET /api/services → 200，body 含 id=image-mcp 与 https URL
	// 不得包含管理员 SK 或 stations 的 SK 字段
}

func TestShellRoutes(t *testing.T) {
	// 从原 TestRoutes 迁入：GET / → HTML；GET /api/nope → 404 非 HTML
}
```

- [ ] **Step 2: 跑测试确认失败**

```bash
cd token-portal && go test ./internal/feature/shell/ -v
```

Expected: FAIL（包或符号不存在）

- [ ] **Step 3: 实现拆分**

`shell.New` 伪代码：

```go
func New(cfg *config.Config, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	v := viewer.New(cfg.Stations, logger)
	v.Register(mux)
	mux.HandleFunc("GET /api/services", handleServices(cfg.Services))
	// embed SPA + API 404（从原 viewer.Routes 尾部迁入）
	return mux
}
```

`handleServices`：只序列化 `id/title/url/icon`，不读请求体。

- [ ] **Step 4: 全量测试**

```bash
cd token-portal && go test ./...
```

Expected: PASS；原 `TestLocate` 等仍绿。

- [ ] **Step 5: Commit**

```bash
git add token-portal/internal/feature token-portal/cmd token-portal/web/vite.config.ts token-portal/Dockerfile token-portal/tp-dev.py
git commit -m "$(cat <<'EOF'
refactor(token-portal): shell/viewer 拆分并新增 GET /api/services

Co-Authored-By: Claude <noreply@anthropic.com>
EOF
)"
```

## Task 4: 前端路由 + App Shell + 令牌查询迁入

**Files:**
- Modify: `token-portal/web/package.json` — 增加 `react-router-dom@6`（锁版本，如 `6.28.0`）
- Modify: `token-portal/web/src/main.tsx` — `BrowserRouter`
- Modify: `token-portal/web/src/App.tsx` — 路由表
- Create: `token-portal/web/src/shell/AppLayout.tsx`
- Create: `token-portal/web/src/shell/RequireAuth.tsx`
- Move/Adapt: `pages/Dashboard.tsx` → `features/token-viewer/TokenQueryPage.tsx`
- Move: 相关 `components/*` → `features/token-viewer/components/`（或保留 `components/` 并改 import；优先与 feature 共置）
- Modify: `lib/brand.ts`、`index.html` 文案（可与 Task 5 合并；本 task 至少改 product 名以免壳上旧名）
- Modify: `lib/api.ts` — 新增 `fetchServices()`；`SESSION_KEY` 可改为 `tp`（会清旧会话，可接受）

**Interfaces:**
- Consumes: `GET /api/services` → `{ items: ServiceItem[] }`
- Produces: 路由

| path | element |
|------|---------|
| `/` | 重定向：有会话 `/app/token` 否则 `/login` |
| `/login` | `<Login>` |
| `/app` | `<RequireAuth><AppLayout/></RequireAuth>` 父布局 |
| `/app/token` | `<TokenQueryPage>` |
| `/app/services/:id` | 占位或 Task 5 的 IframePage（本 task 可先 Navigate 到 token） |

`AppLayout`：
- 顶栏：Logo、`BRAND.product`、站点名、令牌名、退出
- 侧栏：固定项「令牌查询」→ `/app/token`；扩展项来自 services state
- `Outlet` 渲染子路由

- [ ] **Step 1: 安装路由依赖**

```bash
cd token-portal/web && bun add react-router-dom@6.28.0
```

- [ ] **Step 2: 实现 RequireAuth + AppLayout + 路由接线**

`RequireAuth`：无 session → `<Navigate to="/login" replace />`。

`TokenQueryPage`：从 Dashboard 去掉整页自有 Header 品牌条，保留 Content 内筛选/概览/日志；退出改由 shell 顶栏触发（props：`session` / `onLogout` / `onSessionExpired` 经 context 或 outlet context 下发）。

推荐 `SessionContext`：

```tsx
// lib/session-context.tsx
type SessionCtx = {
  session: Session;
  logout: () => void;
  onSessionExpired: (msg: string) => void;
};
```

登录成功 `navigate('/app/token')`。

- [ ] **Step 3: typecheck**

```bash
cd token-portal/web && bun run typecheck
```

Expected: 无错误。

- [ ] **Step 4: 手工冒烟（dev）**

```bash
cd token-portal && ./tp-dev.sh up all
# 浏览器 :5173 或脚本端口
```

验收：登录 → 壳 → 令牌查询数据加载；刷新仍在 `/app/token`；退出回登录。

- [ ] **Step 5: Commit**

```bash
git add token-portal/web
git commit -m "$(cat <<'EOF'
feat(token-portal): 登录后顶栏侧栏壳与令牌查询功能页

Co-Authored-By: Claude <noreply@anthropic.com>
EOF
)"
```

## Task 5: iframe 页 + 侧栏动态扩展菜单 + 登录文案

**Files:**
- Create: `token-portal/web/src/features/iframe-service/IframePage.tsx`
- Modify: `token-portal/web/src/shell/AppLayout.tsx` — 拉 services、渲染「扩展服务」分组
- Modify: `token-portal/web/src/App.tsx` — `/app/services/:id` → `IframePage`
- Modify: `token-portal/web/src/pages/Login.tsx` — FEATURES 三句门户叙事
- Modify: `token-portal/web/src/lib/brand.ts`、`web/index.html`
- Modify: `token-portal/web/src/lib/api.ts` — `fetchServices`
- Modify: `token-portal/web/src/lib/types.ts` — `ServiceItem`

**Interfaces:**
- Consumes: `GET /api/services`
- Produces:

```ts
export type ServiceItem = { id: string; title: string; url: string; icon?: string };
export function fetchServices(): Promise<{ items: ServiceItem[] }>;
```

`IframePage` 行为：
1. `useParams().id` 在 items 中查找
2. 找不到 → 空态「服务不存在」+ Link 回 `/app/token`
3. 找到 →

```tsx
<iframe
  src={item.url}
  title={item.title}
  style={{ border: 0, width: '100%', height: '100%', minHeight: '70vh' }}
  sandbox="allow-scripts allow-same-origin allow-forms allow-popups"
  referrerPolicy="no-referrer"
/>
```

4. **禁止** `src` 拼接 token / station / session 任何字段

侧栏：
- 分组标题「内置服务」「扩展服务」（Ant `Menu` `type: 'group'`）
- `items.length === 0` 时隐藏「扩展服务」组

Login FEATURES 示例：

```ts
const FEATURES = [
  { title: '令牌查询', desc: '额度、统计与调用明细' },
  { title: '服务入口', desc: '内置与扩展服务一站到达' },
  { title: '安全无痕', desc: '令牌不落盘，关闭页面即清空' },
];
```

- [ ] **Step 1: 实现 api + IframePage + 菜单**

- [ ] **Step 2: typecheck**

```bash
cd token-portal/web && bun run typecheck
```

- [ ] **Step 3: 手工验收 iframe**

`.env` 增加：

```env
TP_SERVICES=demo|示例|https://example.com|
```

重启后端，登录后侧栏出现「示例」；点击后 iframe 加载 example.com；DevTools 确认 iframe URL 无 sk-/token 参数。

- [ ] **Step 4: Commit**

```bash
git add token-portal/web
git commit -m "$(cat <<'EOF'
feat(token-portal): iframe 扩展服务页与登录文案重定位

Co-Authored-By: Claude <noreply@anthropic.com>
EOF
)"
```

## Task 6: 文档、构建验收与残留清扫

**Files:**
- Modify: `token-portal/README.md` — 产品定位、目录树、`TP_*`、`tp-dev`、迁移专节（旧 `TV_*` / 镜像名）
- Modify: `token-portal/CLAUDE.md` — 铁律与包结构、路由说明
- Modify: 根仓库若有活跃引用 `token-viewer` 的 compose/注释（`rg -n token-viewer --glob '!docs/**'`）
- 可选：`docs` 下历史 plan 不强制改名

**验收清单（执行者逐项勾）：**

- [ ] **Step 1: 后端全测**

```bash
cd token-portal && go test ./...
```

Expected: PASS

- [ ] **Step 2: 前端 typecheck + production build**

```bash
cd token-portal/web && bun run typecheck && bun run build
# 确认产物在 internal/feature/shell/static/
```

- [ ] **Step 3: 残留扫描**

```bash
rg -n "token-viewer|TV_STATIONS|TV_PORT|tv-dev|\\.tv-dev" \
  --glob '!docs/**' --glob '!.git/**' --glob '!**/node_modules/**' \
  token-portal .cnb.yml || true
```

Expected: 无活跃代码/配置命中（历史 changelog 句子除外）。

- [ ] **Step 4: README 迁移专节（必须含）**

```markdown
## 从 token-viewer 迁移

1. 镜像改为 `…/token-portal`
2. CI 标签改为 `token-portal-vX.Y.Z`
3. 环境变量：`TV_STATIONS`→`TP_STATIONS`，`TV_PORT`→`TP_PORT`
4. 可选：`TP_SERVICES=id|标题|url|icon`
5. 本地脚本：`./tp-dev.sh`（原 `tv-dev.sh`）
```

- [ ] **Step 5: Commit**

```bash
git add token-portal/README.md token-portal/CLAUDE.md
git commit -m "$(cat <<'EOF'
docs(token-portal): 更新 README/CLAUDE 与迁移说明

Co-Authored-By: Claude <noreply@anthropic.com>
EOF
)"
```

## Spec Coverage Checklist

| Spec 条目 | Task |
|-----------|------|
| 目录/module/镜像/CI 硬切换 | T1 |
| env 全切 `TP_*` | T1 + T2 |
| `TP_SERVICES` 解析 | T2 |
| shell/viewer/iframe 拆分 | T3 |
| `GET /api/services` | T3 |
| 顶栏+侧栏壳 / 路由 | T4 |
| 令牌查询功能页 | T4 |
| iframe 页、不传令牌 | T5 |
| 登录/品牌文案 | T5 |
| README/CLAUDE/迁移 | T6 |
| 测试与手工验收 | T2–T6 |
| 非目标（MCP 业务、模型检测、双镜像） | 不实现 |

## Self-Review Notes

- 无 TBD 步骤；接口名在 T2/T3/T4 已钉死
- embed 路径统一迁到 `feature/shell/static`，避免 viewer 仍托管 SPA
- `SESSION_KEY` 改为 `tp` 会强制用户重登，属可接受破坏
- `react-router-dom` 仅前端依赖，不破坏 Go 零依赖铁律
- 计划代码块为契约示例；JSON 信封形状以实现时与现有 `writeJSON` 对齐为准（锁行为：成功返回 items 列表）

## Execution Handoff

计划就绪后由用户选择：

1. **内联执行** — `superpowers-executing-plans`
2. **Subagent-Driven** — `superpowers-subagent-driven-development`

本计划约 **6 个 task**、跨 rename + 前后端，单会话上下文偏紧时更适合 SDD；若同一会话连续做完也可内联。
