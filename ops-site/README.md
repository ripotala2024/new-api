# ops-site — new-api Ops 子站后端 + 前端

> **⚠️ 约束**：本项目遵循 `CLAUDE.md` 铁律，所有 AI 对话必须先读取项目顶层 `CLAUDE.md` 并严格执行。

---

## Quick Start

### 本地前端开发

```bash
cd frontend
bun install
bun run dev   # http://localhost:5173
```

### 本地后端开发

```bash
cd backend
go mod download
go run cmd/server/main.go   # 默认监听 :8080
```

前端开发服务器会自动代理 `/api` 请求到 `http://localhost:8080`（见 `frontend/vite.config.ts`）。

---

## Build

生产构建（单二进制 + 内嵌前端静态资源）：

```bash
./scripts/build.sh
```

输出：`bin/ops-site`（Linux amd64）

部署：

```bash
bin/ops-site --port 8080
```

---

## Project Layout

### 后端（五层架构）

```
backend/
  cmd/server/        — 主程序入口
  internal/
    controller/      — HTTP 处理器（Gin handler）
    service/         — 业务逻辑层
    model/           — 数据模型（GORM）
    dto/             — 请求/响应结构体
    middleware/      — 中间件（Auth、CORS、日志等）
  pkg/               — 可复用工具包
```

### 前端（React + TypeScript）

```
frontend/src/
  pages/             — 页面组件（路由对应）
  components/        — 可复用 UI 组件
  services/          — API 调用封装
  store/             — 状态管理（Zustand）
  types/             — TypeScript 类型定义
  i18n/              — 国际化配置（i18next）
```

---

## Architecture

完整架构文档见：

- **PRD**：`/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/docs/bmad/ops-site/product-brief.md`
- **Architecture**：`/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/docs/bmad/ops-site/architecture.md`
- **Briefs**：`/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/docs/bmad/ops-site/briefs/`
- **原型 HTML**：`/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/docs/bmad/ops-site/prototypes/`
- **铁律**（`CLAUDE.md` 集成点）：`/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/CLAUDE.md`

---

**License**: 遵循 new-api 主项目许可证（MIT）。
