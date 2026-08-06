# lingmiao-image-mcp 集成至 token-portal 可行性评估

> 评估时间：2026-08-06  
> 评估对象：将 lingmiao-image-mcp 重构合并为 token-portal 的一个新模块

---

## 一、项目概况对比

### lingmiao-image-mcp

**定位：** MCP Server，为 Claude Code / Codex / Cursor 提供图像生成能力（gpt-image-2 / Grok 图像模型）

**技术栈：**
- 语言：Python 3.10+
- 核心依赖：mcp[cli], httpx, Pillow, cos-python-sdk-v5, redis
- 可选依赖（admin）：fastapi, uvicorn, jinja2, bcrypt, itsdangerous
- 代码量：~6800 行 Python（核心 6325 行 + admin 496 行）

**架构模式：**
```
HTTP MCP Server (server.py)
    ↓ Redis 队列
Worker 进程 (worker.py) → 上游 API (gpt-image-2 / Grok) → COS 交付
    ↑
Admin 后台 (FastAPI) ← Redis (黑名单/限流/审计)
```

- **三进程架构**：HTTP server + worker + admin（可选）
- **Redis 强依赖**：队列（lingmiao:tasks）、keyvault（上游 key 短 TTL 存储）、限流（key 哈希 + IP 双层）、审计日志
- **COS 交付**：生成结果上传腾讯云 COS，返回公共 URL
- **纯透传模式**：客户端 `Authorization: Bearer` 带自己的上游 key，server 代转

**核心功能模块：**
1. `server.py` — MCP HTTP 入口，薄委托层（@mcp.tool 装饰器）
2. `worker.py` — 队列消费、调用上游、交付 COS、写回结果
3. `tool_core.py` — 核心生成逻辑（image_generate / image_edit / batch / multi_reference）
4. `routing.py` — 路由逻辑（image2 vs Grok）
5. `ratelimit.py` + `auth.py` — 双层限流 + 黑名单中间件
6. `admin/` — Web 后台（用量仪表盘、黑名单管理、审计日志查询）

---

### token-portal

**定位：** 令牌服务中心，为 new-api 提供用户令牌查询、日志查看、iframe 扩展框架

**技术栈：**
- 语言：Go 1.22+
- 依赖：**标准库 only**（无第三方依赖）
- 前端：React 19 + Ant Design 5 + Vite + Bun（embed 到二进制）
- 代码量：~2200 行 Go + 前端 TS/TSX

**架构模式：**
```
单进程 Go 二进制 (embed SPA)
    ↓
内置路由：/shell (SPA) + /api/services (元数据) + /api/token/* (上游 new-api 查询)
```

- **单进程 embed**：前端打包后 embed 进 Go 二进制，零外部依赖
- **配置驱动**：环境变量 `TP_*`（API_BASE_URL / SERVICES / BRAND_*）
- **无状态设计**：不持有数据库、不依赖 Redis，纯前端交互 + 上游 API 透查
- **门户壳设计**：顶栏+侧栏框架，内置 token-viewer 功能页，可配置 iframe 服务扩展

**核心功能模块：**
1. `internal/feature/shell/` — 门户壳（顶栏、侧栏、SPA embed）
2. `internal/feature/viewer/` — 令牌查询功能页（API 透查上游 new-api）
3. `internal/feature/iframe/` — iframe 服务元数据（`/api/services`）
4. `internal/config/` — 配置解析（环境变量 → 结构体）
5. `web/` — React 前端（router + features/token-viewer + features/iframe-service）

---

## 二、集成方案分析

### 方案 A：Python worker 作为独立子进程（保留现有架构）

**实现路径：**
1. token-portal 新增 Go HTTP handler `/api/image/*`（中转层）
2. 内部通过 `exec.Command` 启动 Python worker 进程或通过 HTTP 调用独立 Python MCP server
3. Redis 作为外部依赖，由 token-portal 配置启动（或要求用户部署）
4. Go 代码负责请求转发、结果轮询（或 SSE 流式返回）

**优点：**
- 最小改动：lingmiao-image-mcp 代码基本不变，仅调整配置路径
- 功能完整：保留 admin 后台、限流、审计能力

**缺点：**
- ❌ **架构割裂**：Go 单进程 + Python 多进程混合部署，违背 token-portal 零外部依赖设计
- ❌ **Redis 强依赖**：token-portal 当前无状态设计被打破
- ❌ **部署复杂度**：从单二进制变为 `token-portal + Python runtime + Redis + worker 守护`
- ❌ **运维成本**：需要同时维护 Go 和 Python 环境，跨语言调试困难
- ❌ **资源占用**：多进程常驻内存，不适合轻量部署场景

**难度评估：** ⭐⭐⭐⭐（高）

---

### 方案 B：Go 重写核心逻辑（完全重构）

**实现路径：**
1. 用 Go 重写 `tool_core.py` 的核心生成逻辑（调用上游 API、处理图片）
2. 用 Go 实现 COS SDK 调用（或改用其他对象存储如 S3-compatible）
3. 限流、黑名单、审计改用 Go 标准库 + SQLite 本地存储（或内存缓存）
4. Admin 后台用 Go HTTP handler + React 前端重写
5. 前端新增 `features/image-generator`（图像生成 UI）

**优点：**
- ✅ **架构统一**：纯 Go 单进程，符合 token-portal 设计哲学
- ✅ **零外部依赖**：可选 embed SQLite，不强制 Redis
- ✅ **部署简洁**：仍然是单二进制 + 配置文件
- ✅ **性能优化**：Go 并发模型比 Python asyncio + 多进程更轻量

**缺点：**
- ❌ **工作量巨大**：需要重写 6800 行 Python 业务逻辑 + 测试
- ❌ **COS SDK 依赖**：腾讯云 Go SDK（github.com/tencentyun/cos-go-sdk-v5）引入，不再是"标准库 only"
- ❌ **图片处理库**：需要引入 `image/*` 标准库（部分场景需 cgo 依赖如 libpng）
- ❌ **功能对齐风险**：image2 vs Grok 路由、尺寸约束、重试策略、锁机制等细节逻辑需完全对齐，易引入回归
- ❌ **测试覆盖**：lingmiao-image-mcp 现有测试用例（perf_bench / stress_concurrent）需全部移植

**难度评估：** ⭐⭐⭐⭐⭐（极高）

---

### 方案 C：iframe 扩展集成（最小侵入）

**实现路径：**
1. lingmiao-image-mcp 保持独立部署（HTTP MCP server + worker + Redis）
2. token-portal 新增 `TP_SERVICES` 配置项：
   ```bash
   TP_SERVICES='[{"name":"图像生成","url":"http://localhost:8765/ui","icon":"picture"}]'
   ```
3. lingmiao-image-mcp 新增轻量 Web UI（`/ui` 路由，纯前端 HTML + JS，调用现有 MCP HTTP API）
4. token-portal 前端通过 iframe 嵌入 lingmiao-image-mcp UI

**优点：**
- ✅ **零耦合**：两个项目完全独立，token-portal 仅负责 iframe 容器
- ✅ **最小改动**：lingmiao-image-mcp 只需新增 `/ui` 静态页面（~200 行 HTML+JS）
- ✅ **架构清晰**：各自保持原有设计，通过 iframe + postMessage 通信
- ✅ **部署灵活**：可单独部署或 docker-compose 编排

**缺点：**
- ⚠️ **仍需独立部署**：lingmiao-image-mcp 需要单独运行（但 token-portal 已有 iframe 扩展机制）
- ⚠️ **跨域通信**：需要配置 CORS（已在 lingmiao-image-mcp 实现）
- ⚠️ **用户体验**：iframe 有跳转感，不如原生集成顺滑

**难度评估：** ⭐⭐（低）

---

## 三、推荐方案与风险评估

### 推荐：**方案 C（iframe 扩展集成）**

**理由：**

1. **符合 token-portal 设计哲学**  
   token-portal 本就是"门户壳 + iframe 扩展框架"，设计目标是聚合不同服务，而非大而全的单体应用。lingmiao-image-mcp 作为独立服务通过 iframe 接入，完全符合架构预期。

2. **最小化改动成本**  
   - lingmiao-image-mcp：新增 `/ui` 静态页面（~200 行 HTML+JS），调用现有 MCP HTTP API，1-2 人天完成
   - token-portal：仅需在 `TP_SERVICES` 配置中添加一项，零代码改动

3. **保持技术栈独立性**  
   - token-portal 保持 "Go 标准库 only + embed SPA" 纯净架构
   - lingmiao-image-mcp 保持 Python MCP 生态最佳实践（redis 队列、COS 交付、admin 后台）

4. **运维友好**  
   - 开发环境：docker-compose 一键编排两个服务
   - 生产环境：K8s 各自 deployment，token-portal ingress 统一入口
   - 故障隔离：图像服务故障不影响 token-portal 核心功能（令牌查询）

**实施步骤（预估 2-3 人天）：**

1. **lingmiao-image-mcp 侧（1.5 人天）**
   - [ ] 新增 `lingmiao_image_mcp/ui.py`（FastAPI 静态路由 `/ui`）
   - [ ] 创建 `lingmiao_image_mcp/static/index.html`（图像生成表单 + 结果展示）
   - [ ] 前端调用现有 `/mcp` HTTP API（`image_generate` / `image_edit`）
   - [ ] CORS 配置（已在 server.py 实现，确认允许 token-portal origin）
   - [ ] 测试：独立访问 `http://localhost:8765/ui` 验证功能

2. **token-portal 侧（0.5 人天）**
   - [ ] 更新 `token-portal/.env.example`，添加 `TP_SERVICES` 示例
   - [ ] 文档更新（README / CLAUDE.md），说明如何配置外部服务
   - [ ] 测试：配置 `TP_SERVICES` 后刷新前端，确认侧栏显示"图像生成"菜单

3. **集成测试（0.5 人天）**
   - [ ] docker-compose 编排两个服务（已有 `docker-compose.yml`）
   - [ ] 端到端流程：token-portal 登录 → 点击"图像生成" → iframe 加载 → 提交生成任务 → 查看结果
   - [ ] 跨域场景测试（不同端口、域名）

4. **文档与交付（0.5 人天）**
   - [ ] 部署文档（K8s manifest / docker-compose 示例）
   - [ ] 架构图更新（展示 token-portal + lingmiao-image-mcp 集成拓扑）
   - [ ] 故障排查 FAQ

---

### 不推荐方案 A、B 的原因

**方案 A（Python worker 子进程）：**
- 打破 token-portal "单二进制零依赖"设计原则
- 引入 Redis 强依赖，增加运维复杂度
- 跨语言进程通信调试困难（Go ↔ Python）
- 部署从"一个二进制"变为"Go + Python + Redis + 守护脚本"，用户体验下降

**方案 B（Go 完全重写）：**
- 工作量 15-20 人天（重写 6800 行业务逻辑 + 测试）
- 回归风险极高（image2 vs Grok 路由、尺寸约束、重试策略等 50+ 细节逻辑）
- 引入第三方依赖（COS SDK / 图片处理库），违背"标准库 only"原则
- ROI 极低：token-portal 核心价值是"令牌管理门户"，图像生成是辅助功能，不值得重构

---

## 四、风险与缓解措施

### 风险 1：iframe 跨域安全

**风险描述：** lingmiao-image-mcp 的 `/ui` 页面被恶意站点 iframe 嵌入，窃取用户 API key

**缓解措施：**
- HTTP 响应头添加 `X-Frame-Options: SAMEORIGIN` 或 `Content-Security-Policy: frame-ancestors 'self' https://your-token-portal.com`
- lingmiao-image-mcp 配置白名单机制（环境变量 `ALLOWED_FRAME_ORIGINS`）

### 风险 2：lingmiao-image-mcp 服务不可用

**风险描述：** Python worker 崩溃或 Redis 故障，导致 token-portal 侧 iframe 白屏

**缓解措施：**
- token-portal 前端检测 iframe load timeout，显示友好错误提示（"图像服务暂时不可用，请稍后重试"）
- lingmiao-image-mcp 增加健康检查接口 `GET /health`，token-portal 定期探测，侧栏菜单显示服务状态图标（🟢 在线 / 🔴 离线）

### 风险 3：用户认证不一致

**风险描述：** token-portal 已登录，但 lingmiao-image-mcp 需要单独认证（上游 API key）

**缓解措施：**
- 方案 1（推荐）：lingmiao-image-mcp 的 `/ui` 页面提示用户输入自己的上游 key（纯透传模式，server 不存储）
- 方案 2（进阶）：token-portal 通过 URL 参数 `?token=xxx` 传递临时令牌，lingmiao-image-mcp 验证后自动填充（需要两侧约定签名算法）

---

## 五、总结

| 维度 | 方案 A | 方案 B | 方案 C（推荐） |
|------|--------|--------|----------------|
| 工作量 | 5-8 人天 | 15-20 人天 | 2-3 人天 |
| 技术风险 | 高（跨语言调试） | 极高（回归风险） | 低（独立服务） |
| 架构一致性 | 差（多进程混合） | 好（纯 Go） | 好（iframe 扩展） |
| 部署复杂度 | 高（Go+Python+Redis） | 低（单二进制） | 中（两个独立服务） |
| 运维成本 | 高 | 中 | 低 |
| ROI | 低 | 极低 | 高 |

**最终建议：**  
采用 **方案 C（iframe 扩展集成）**，工作量 2-3 人天，技术风险低，完全符合 token-portal "门户壳 + 可扩展服务"的设计定位。

**不建议** 方案 A 和 B，原因：
- 方案 A 引入架构割裂和部署复杂度，违背 token-portal 简洁设计
- 方案 B 工作量巨大且回归风险极高，ROI 极低（token-portal 核心价值不是图像生成）

如需进一步评估，建议先实现方案 C 的 PoC（0.5 人天），验证 iframe 集成的用户体验和技术可行性。
