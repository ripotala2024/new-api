# 可配置 HTML 标题实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让前端 HTML `<title>` 标签支持环境变量配置，默认值从硬编码的 "New API" 改为 "TokenAPI"

**Architecture:** 利用 Rsbuild 的 `html.templateParameters` 机制在构建时注入环境变量 `VITE_APP_TITLE` 到 `index.html` 模板，避免首屏加载时短暂显示旧标题

**Tech Stack:** Rsbuild 2.x, EJS 模板语法（`<%= %>`)

## Global Constraints

- 必须同时兼容 `web/default` 和 `web/classic` 两套前端
- 环境变量命名遵循 `VITE_` 前缀约定（Rsbuild 自动注入 `import.meta.env`）
- 默认值必须是 "TokenAPI"（用户未设置环境变量时的回退值）
- 不影响现有的运行时动态标题更新逻辑（JS 从后端获取自定义站名后仍可覆盖）

## 文件结构

### 修改的文件
- `web/default/rsbuild.config.ts` — 添加 `html.templateParameters` 配置，注入 `appTitle` 参数
- `web/default/index.html` — 将硬编码 `<title>New API</title>` 改为 `<title><%= appTitle %></title>`
- `web/classic/vite.config.ts` — 添加等价的 Vite `html` 插件配置（classic 使用 Vite）
- `web/classic/index.html` — 同步修改模板语法

### 接口定义
- **环境变量接口**：`VITE_APP_TITLE`（字符串，可选）
  - 未设置时：使用硬编码默认值 "TokenAPI"
  - 设置时：使用用户提供的值
- **模板参数接口**：`appTitle`（字符串）
  - 由构建配置从环境变量读取并注入到 HTML 模板

## 设计词汇

**Interface（对外契约）：**
- 环境变量 `VITE_APP_TITLE` 是用户可配置的接口
- HTML 模板参数 `appTitle` 是构建系统内部接口

**Depth（深度）：**
- 这是一个浅模块 — 接口（一个环境变量）与实现（读取 + 注入）规模相当
- 合理性：配置注入本就是简单映射，不需要复杂抽象

**Seam（扩展点）：**
- Seam 在环境变量层：用户可通过 `.env` 文件或部署时注入环境变量改变行为，无需修改代码

**Locality（局部性）：**
- 变更集中在两处：构建配置（读取环境变量）+ HTML 模板（消费参数）
- 无跨模块依赖，局部性良好

---

### Task 1: 修改 web/default 构建配置和模板

**Files:**
- Modify: `web/default/rsbuild.config.ts:11-12` (在 `loadEnv` 后读取 `VITE_APP_TITLE`)
- Modify: `web/default/rsbuild.config.ts:65-67` (在 `html` 配置中添加 `templateParameters`)
- Modify: `web/default/index.html:9` (修改 `<title>` 标签使用模板变量)

**Interfaces:**
- Consumes: 无（此 task 是起点）
- Produces: 
  - `appTitle` 模板参数（字符串，默认 "TokenAPI"，可被 `VITE_APP_TITLE` 覆盖）
  - HTML 模板中的 `<%= appTitle %>` 占位符

- [ ] **Step 1: 写测试脚本验证环境变量读取**

创建临时测试脚本 `web/default/test-env-title.mjs`：

```javascript
// 测试用途：验证 VITE_APP_TITLE 环境变量能被正确读取
const title = process.env.VITE_APP_TITLE || 'TokenAPI'
console.log('Resolved title:', title)
process.exit(title === 'TokenAPI' ? 0 : 1)
```

- [ ] **Step 2: 运行测试脚本验证默认行为**

Run: `cd web/default && node test-env-title.mjs`
Expected: 输出 `Resolved title: TokenAPI` 并以退出码 0 结束

- [ ] **Step 3: 修改 rsbuild.config.ts 读取环境变量**

在 `rsbuild.config.ts` 的 `loadEnv` 调用后添加：

```typescript
export default defineConfig(({ envMode }) => {
  const env = loadEnv({ mode: envMode, prefixes: ['VITE_'] })
  const appTitle = process.env.VITE_APP_TITLE || env.rawPublicVars.VITE_APP_TITLE || 'TokenAPI'
  const serverUrl =
    process.env.VITE_REACT_APP_SERVER_URL ||
    env.rawPublicVars.VITE_REACT_APP_SERVER_URL ||
    'http://localhost:3000'
  // ... rest of config
```

- [ ] **Step 4: 添加 html.templateParameters 配置**

在 `html:` 配置块中添加 `templateParameters`：

```typescript
    html: {
      template: './index.html',
      templateParameters: {
        appTitle,
      },
    },
```

- [ ] **Step 5: 修改 index.html 模板**

将 `<title>New API</title>` 改为：

```html
    <title><%= appTitle %></title>
```

同时修改 `<meta name="title">` 保持一致：

```html
    <meta name="title" content="<%= appTitle %>" />
```

- [ ] **Step 6: 本地构建验证**

Run: `cd web/default && bun run build && grep -o '<title>[^<]*</title>' dist/index.html`
Expected: 输出 `<title>TokenAPI</title>`

- [ ] **Step 7: 验证环境变量覆盖**

Run: `cd web/default && VITE_APP_TITLE="Custom Title" bun run build && grep -o '<title>[^<]*</title>' dist/index.html`
Expected: 输出 `<title>Custom Title</title>`

- [ ] **Step 8: 清理测试脚本并提交**

```bash
cd web/default
rm test-env-title.mjs
git add rsbuild.config.ts index.html
git commit -m "feat(web): make HTML title configurable via VITE_APP_TITLE

- Add html.templateParameters with appTitle from env
- Change default from 'New API' to 'TokenAPI'
- Support runtime override via VITE_APP_TITLE env var"
```

---

### Task 2: 同步修改 web/classic 配置和模板

**Files:**
- Modify: `web/classic/vite.config.ts` (添加 `html` 插件配置或等价机制)
- Modify: `web/classic/index.html` (同步修改 `<title>` 标签)

**Interfaces:**
- Consumes: Task 1 的模板语法和环境变量约定（`VITE_APP_TITLE`、默认值 "TokenAPI"）
- Produces: web/classic 与 web/default 行为一致的 HTML 标题配置

- [ ] **Step 1: 检查 web/classic 的构建配置**

Run: `cd web/classic && cat vite.config.ts | head -50`
Expected: 找到 Vite 配置结构，确认是否已有 `html` 插件或需要添加

- [ ] **Step 2: 写 Vite 环境变量读取逻辑**

在 `vite.config.ts` 中添加（类似 web/default 的逻辑）：

```typescript
import { defineConfig, loadEnv } from 'vite'

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), 'VITE_')
  const appTitle = process.env.VITE_APP_TITLE || env.VITE_APP_TITLE || 'TokenAPI'
  
  return {
    // ... existing config
    plugins: [
      // ... existing plugins
    ],
    // 添加 html 插件配置（如果 Vite 需要显式插件，否则直接用 transformIndexHtml）
  }
})
```

- [ ] **Step 3: 配置 Vite HTML 转换**

Vite 默认支持 `transformIndexHtml` hook，可通过插件或 `html` 配置注入变量。添加：

```typescript
    plugins: [
      // ... existing plugins
      {
        name: 'html-transform',
        transformIndexHtml(html) {
          return html.replace('<%= appTitle %>', appTitle)
        },
      },
    ],
```

或者使用 `vite-plugin-html` 包（如果项目已安装）。检查 `package.json` 确认依赖。

- [ ] **Step 4: 修改 web/classic/index.html 模板**

将 `<title>New API</title>` 改为：

```html
    <title><%= appTitle %></title>
```

同时修改 `<meta name="title">` 保持一致：

```html
    <meta name="title" content="<%= appTitle %>" />
```

- [ ] **Step 5: 本地构建验证 classic 默认值**

Run: `cd web/classic && npm run build && grep -o '<title>[^<]*</title>' dist/index.html`
Expected: 输出 `<title>TokenAPI</title>`

- [ ] **Step 6: 验证 classic 环境变量覆盖**

Run: `cd web/classic && VITE_APP_TITLE="Classic Custom" npm run build && grep -o '<title>[^<]*</title>' dist/index.html`
Expected: 输出 `<title>Classic Custom</title>`

- [ ] **Step 7: 提交 classic 变更**

```bash
cd web/classic
git add vite.config.ts index.html
git commit -m "feat(web/classic): sync HTML title config with default theme

- Add VITE_APP_TITLE env var support in Vite config
- Change default from 'New API' to 'TokenAPI'
- Keep parity with web/default implementation"
```

---

### Task 3: 文档和验收测试

**Files:**
- Create: `docs/configuration/html-title.md` (使用文档)
- Modify: `README.md` 或 `.env.example` (添加环境变量说明)

**Interfaces:**
- Consumes: Task 1 和 Task 2 的实现（`VITE_APP_TITLE` 环境变量）
- Produces: 完整的用户文档和验收测试报告

- [ ] **Step 1: 创建配置文档**

创建 `docs/configuration/html-title.md`：

```markdown
# HTML 标题配置

## 概述

前端应用的 HTML `<title>` 标签支持通过环境变量自定义，避免首屏加载时短暂显示默认标题。

## 配置方法

### 环境变量

- **变量名**: `VITE_APP_TITLE`
- **类型**: 字符串（可选）
- **默认值**: `"TokenAPI"`

### 设置方式

**开发环境** — 在项目根目录创建 `.env.local` 文件：

```bash
VITE_APP_TITLE="灵妙 AI"
```

**生产部署** — 在构建时注入环境变量：

```bash
VITE_APP_TITLE="My Custom API" npm run build
```

或在 Docker Compose / Kubernetes 配置中设置：

```yaml
environment:
  - VITE_APP_TITLE=灵妙 AI
```

## 注意事项

- 此配置仅影响构建时生成的静态 HTML 文件
- 应用运行后，JavaScript 可能会从后端获取站名并动态更新标题
- 两套前端主题（default / classic）均已支持此配置
```

- [ ] **Step 2: 更新 README 环境变量章节**

在 `README.md` 或 `.env.example` 中添加（如果有环境变量章节）：

```bash
# 前端配置
VITE_APP_TITLE=TokenAPI  # HTML 页面标题（默认值，可选）
```

- [ ] **Step 3: 端到端验收测试 — 默认行为**

Run: 
```bash
# 清理旧构建产物
rm -rf web/default/dist web/classic/dist

# 构建两套前端（不设置环境变量）
cd web/default && bun run build && cd ../..
cd web/classic && npm run build && cd ../..

# 验证默认标题
grep '<title>' web/default/dist/index.html
grep '<title>' web/classic/dist/index.html
```

Expected: 两个输出均为 `<title>TokenAPI</title>`

- [ ] **Step 4: 端到端验收测试 — 自定义标题**

Run:
```bash
# 用自定义标题重新构建
cd web/default && VITE_APP_TITLE="Test Custom" bun run build && cd ../..
cd web/classic && VITE_APP_TITLE="Test Custom" npm run build && cd ../..

# 验证自定义标题
grep '<title>' web/default/dist/index.html
grep '<title>' web/classic/dist/index.html
```

Expected: 两个输出均为 `<title>Test Custom</title>`

- [ ] **Step 5: 验证中文标题支持**

Run:
```bash
cd web/default && VITE_APP_TITLE="灵妙 AI" bun run build && cd ../..
grep '<title>' web/default/dist/index.html
```

Expected: 输出 `<title>灵妙 AI</title>`（UTF-8 编码正确）

- [ ] **Step 6: 提交文档**

```bash
git add docs/configuration/html-title.md README.md
git commit -m "docs: add HTML title configuration guide

- Document VITE_APP_TITLE env var usage
- Add examples for dev and production setup
- Update README with new env var"
```

- [ ] **Step 7: 最终验收报告**

输出验收结果（在终端或 PR 描述中）：

```
✅ Task 1: web/default 构建配置和模板修改完成
✅ Task 2: web/classic 同步修改完成
✅ Task 3: 文档和验收测试完成

验收测试结果：
- 默认标题（无环境变量）: TokenAPI ✓
- 自定义英文标题: Test Custom ✓
- 自定义中文标题: 灵妙 AI ✓
- 两套主题行为一致 ✓

环境变量: VITE_APP_TITLE
默认值: TokenAPI
状态: 已实现并通过测试
```

---

## 自审结果

**1. Spec 覆盖检查:**
- ✅ 修改硬编码 "New API" 为 "TokenAPI"（默认值）
- ✅ 支持环境变量 `VITE_APP_TITLE` 配置
- ✅ 同时支持 web/default 和 web/classic 两套前端
- ✅ 保持与运行时动态标题更新的兼容性

**2. Placeholder 扫描:**
- ✅ 无 TBD / TODO 占位符
- ✅ 所有代码块包含实际内容
- ✅ 测试步骤包含具体命令和预期输出

**3. 类型一致性:**
- ✅ `appTitle` 在所有任务中均为字符串类型
- ✅ `VITE_APP_TITLE` 环境变量命名统一
- ✅ 默认值 "TokenAPI" 在所有位置一致

**4. 实现层检查（锁行为不锁实现）:**
- ✅ 行为契约：环境变量 `VITE_APP_TITLE` → HTML `<title>` 标签（已锁定）
- ✅ 实现细节：Rsbuild 用 `templateParameters`，Vite 用 `transformIndexHtml`（允许差异）
- ✅ 默认值 "TokenAPI" 是用户可见契约，已明确写死
