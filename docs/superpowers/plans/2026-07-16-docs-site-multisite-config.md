# docs-site 站点信息配置化 + 多站点构建 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 docs-site 的站点身份信息（名称/连接地址/品牌视觉/页脚备案）抽成每站一个 TS 配置，并提供 Node 构建脚本，一次源构建产出多站静态成品供 OSS 分目录发布。

**Architecture:** 正文与配置中的站点信息统一改成占位符（`__[A-Z_]+__`）。VitePress 在 `SITE_BUILD=raw` 时保留占位符构建一次；`build-sites.ts` 拷贝 dist 逐站做文本替换（覆盖 .html/.js/.json）+ 覆盖 logo/favicon + 自校验零残留。非 raw 模式用默认站填充，保证 dev/单站构建行为不变。

**Tech Stack:** VitePress 1.6, bun 1.3.10, TypeScript, bun test。

## Global Constraints

- 受保护标识 `new-api` / `QuantumNous` 严禁改动或删除。
- 占位符形式固定 `__[A-Z_]+__`（双下划线包裹全大写），匹配正则 `/__[A-Z_]+__/g`。
- 所有构建/替换脚本用 bun 执行（`bun run` / `bun test`），不引入 npm/yarn。
- 默认站 id 为 `lingmiao`，真实值：siteName=`灵妙AI聚合网关`，apiBaseUrl=`https://api.lingmiaoai.com`。
- 替换范围文本白名单：`.html` / `.js` / `.json`；二进制（png/ico/woff）跳过。
- dev 与单站 `bun run build` 行为必须与现状一致。

## File Structure

- `docs-site/sites/_schema.ts` — 新增：`SiteConfig` 类型 + `PLACEHOLDER_MAP`（占位符→字段名）+ `loadSite`/`validateSite` 校验，单一事实源。
- `docs-site/sites/lingmiao.config.ts` — 新增：默认站配置。
- `docs-site/sites/assets/lingmiao/` — 新增：默认站 logo.png / favicon.ico（从现有 public/ 拷入）。
- `docs-site/scripts/build-sites.ts` — 新增：多站构建编排（CLI 入口 + 替换 + 自校验）。
- `docs-site/scripts/replace.ts` — 新增：纯替换函数（可单测，无副作用）。
- `docs-site/scripts/build-sites.test.ts` — 新增：replace.ts 单测。
- `docs-site/.vitepress/config.ts` — 改：title/description/footer 双模式（raw 保留占位符 / 非 raw 用默认站填充 + transformHtml）。
- `docs-site/index.md` — 改：hero.name/tagline/description → 占位符。
- `docs-site/guide/ api/ tools/ apps/` — 改：65 处 URL + 10 处站名 → 占位符。
- `docs-site/package.json` — 改：新增 `build:sites` 脚本。
- `docs-site/README.md` — 改：补多站构建用法。

---

### Task 1: SiteConfig 类型与占位符映射（_schema.ts）

**Files:**
- Create: `docs-site/sites/_schema.ts`
- Test: `docs-site/scripts/build-sites.test.ts`（本任务先建，后续 Task 复用）

**Interfaces:**
- Produces:
  - `interface SiteConfig { id; siteName; description; tagline; apiBaseUrl; consoleUrl; logo; favicon; themeColor?; footerMessage; copyright; icpBeian?; gonganBeian? }` 全为 string（可选项 `?`）。
  - `const PLACEHOLDER_MAP: Record<string, keyof SiteConfig>` — 占位符字面量→字段名。
  - `function resolvePlaceholders(cfg: SiteConfig): Record<string, string>` — 返回 `{ '__SITE_NAME__': cfg.siteName, ... }`，consoleUrl 空时回退 apiBaseUrl，可选备案字段缺省为空串。
  - `function validateSite(cfg: Partial<SiteConfig>): asserts cfg is SiteConfig` — 缺必填字段抛 `Error`，消息含 site id + 字段名。

- [ ] **Step 1: 写失败测试**

追加到 `docs-site/scripts/build-sites.test.ts`：

```typescript
import { describe, it, expect } from 'bun:test'
import { resolvePlaceholders, validateSite, PLACEHOLDER_MAP } from '../sites/_schema'
import type { SiteConfig } from '../sites/_schema'

const base: SiteConfig = {
  id: 'demo', siteName: 'DemoGW', description: 'desc', tagline: 'tag',
  apiBaseUrl: 'https://api.demo.com', consoleUrl: '',
  logo: 'demo/logo.png', favicon: 'demo/favicon.ico',
  footerMessage: 'fm', copyright: 'cp',
}

describe('_schema', () => {
  it('resolvePlaceholders 回退 consoleUrl 到 apiBaseUrl', () => {
    const m = resolvePlaceholders(base)
    expect(m['__CONSOLE_URL__']).toBe('https://api.demo.com')
    expect(m['__SITE_NAME__']).toBe('DemoGW')
  })
  it('可选备案字段缺省为空串', () => {
    const m = resolvePlaceholders(base)
    expect(m['__ICP__']).toBe('')
    expect(m['__GONGAN__']).toBe('')
  })
  it('每个占位符都有解析值', () => {
    const m = resolvePlaceholders(base)
    for (const ph of Object.keys(PLACEHOLDER_MAP)) {
      expect(typeof m[ph]).toBe('string')
    }
  })
  it('validateSite 缺必填字段抛错含字段名', () => {
    expect(() => validateSite({ id: 'x', siteName: 'S' } as any))
      .toThrow(/apiBaseUrl/)
  })
})
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd docs-site && bun test scripts/build-sites.test.ts`
Expected: FAIL（`Cannot find module '../sites/_schema'`）

- [ ] **Step 3: 写 _schema.ts**

```typescript
export interface SiteConfig {
  id: string
  siteName: string
  description: string
  tagline: string
  apiBaseUrl: string
  consoleUrl: string
  logo: string
  favicon: string
  themeColor?: string
  footerMessage: string
  copyright: string
  icpBeian?: string
  gonganBeian?: string
}

// 占位符 → SiteConfig 字段名。单一事实源：正文/config/脚本共用。
export const PLACEHOLDER_MAP: Record<string, keyof SiteConfig> = {
  '__SITE_NAME__': 'siteName',
  '__SITE_DESC__': 'description',
  '__SITE_TAGLINE__': 'tagline',
  '__API_BASE_URL__': 'apiBaseUrl',
  '__CONSOLE_URL__': 'consoleUrl',
  '__FOOTER_MSG__': 'footerMessage',
  '__COPYRIGHT__': 'copyright',
  '__ICP__': 'icpBeian',
  '__GONGAN__': 'gonganBeian',
}

const REQUIRED: (keyof SiteConfig)[] = [
  'id', 'siteName', 'description', 'tagline',
  'apiBaseUrl', 'logo', 'favicon', 'footerMessage', 'copyright',
]

export function validateSite(cfg: Partial<SiteConfig>): asserts cfg is SiteConfig {
  const missing = REQUIRED.filter((k) => !cfg[k])
  if (missing.length > 0) {
    throw new Error(`站点配置 [${cfg.id ?? '?'}] 缺少必填字段: ${missing.join(', ')}`)
  }
}

export function resolvePlaceholders(cfg: SiteConfig): Record<string, string> {
  const consoleUrl = cfg.consoleUrl || cfg.apiBaseUrl
  const full = { ...cfg, consoleUrl }
  const out: Record<string, string> = {}
  for (const [ph, field] of Object.entries(PLACEHOLDER_MAP)) {
    out[ph] = (full[field] as string | undefined) ?? ''
  }
  return out
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `cd docs-site && bun test scripts/build-sites.test.ts`
Expected: PASS（4 个用例）

- [ ] **Step 5: 提交**

```bash
git add docs-site/sites/_schema.ts docs-site/scripts/build-sites.test.ts
git commit -m "feat(docs-site): 站点配置类型与占位符映射"
```

---

### Task 2: 替换纯函数（replace.ts）

**Files:**
- Create: `docs-site/scripts/replace.ts`
- Test: `docs-site/scripts/build-sites.test.ts`（追加）

**Interfaces:**
- Consumes: `resolvePlaceholders`（Task 1）。
- Produces:
  - `function replaceAll(text: string, map: Record<string, string>): string` — 把 text 中所有出现的占位符键替换为对应值。
  - `function findResidual(text: string): string[]` — 返回 text 中残留的 `__[A-Z_]+__` 占位符（去重），无残留返回 `[]`。

- [ ] **Step 1: 写失败测试**

追加到 `docs-site/scripts/build-sites.test.ts`：

```typescript
import { replaceAll, findResidual } from './replace'

describe('replace', () => {
  const map = { '__SITE_NAME__': 'DemoGW', '__API_BASE_URL__': 'https://api.demo.com' }

  it('替换全部出现', () => {
    const out = replaceAll('访问 __SITE_NAME__ 用 __API_BASE_URL__/v1 和 __API_BASE_URL__', map)
    expect(out).toBe('访问 DemoGW 用 https://api.demo.com/v1 和 https://api.demo.com')
  })
  it('不误伤 snake_case 普通文本', () => {
    const src = 'const my_var = 1; a__b; _x_'
    expect(replaceAll(src, map)).toBe(src)
    expect(findResidual(src)).toEqual([])
  })
  it('findResidual 检出未替换占位符', () => {
    expect(findResidual('__SITE_NAME__ 与 __UNKNOWN_PH__')).toEqual(['__SITE_NAME__', '__UNKNOWN_PH__'])
  })
  it('全部替换后无残留', () => {
    const out = replaceAll('__SITE_NAME__ __API_BASE_URL__', map)
    expect(findResidual(out)).toEqual([])
  })
})
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd docs-site && bun test scripts/build-sites.test.ts`
Expected: FAIL（`Cannot find module './replace'`）

- [ ] **Step 3: 写 replace.ts**

```typescript
const RESIDUAL_RE = /__[A-Z][A-Z_]*[A-Z]__|__[A-Z]__/g

export function replaceAll(text: string, map: Record<string, string>): string {
  let out = text
  for (const [ph, val] of Object.entries(map)) {
    out = out.split(ph).join(val)
  }
  return out
}

export function findResidual(text: string): string[] {
  const found = text.match(RESIDUAL_RE)
  if (!found) return []
  return [...new Set(found)]
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `cd docs-site && bun test scripts/build-sites.test.ts`
Expected: PASS（含 Task 1 共 8 用例）

- [ ] **Step 5: 提交**

```bash
git add docs-site/scripts/replace.ts docs-site/scripts/build-sites.test.ts
git commit -m "feat(docs-site): 占位符替换与残留检测纯函数"
```

---

### Task 3: 默认站配置 + 资源

**Files:**
- Create: `docs-site/sites/lingmiao.config.ts`
- Create: `docs-site/sites/assets/lingmiao/logo.png`（从 `docs-site/public/logo.png` 拷贝）
- Create: `docs-site/sites/assets/lingmiao/favicon.ico`（从 `docs-site/public/favicon.ico` 拷贝）

**Interfaces:**
- Consumes: `SiteConfig`（Task 1）。
- Produces: `default` 导出一个 `SiteConfig` 实例，id=`lingmiao`。

- [ ] **Step 1: 拷贝品牌资源**

```bash
cd docs-site
mkdir -p sites/assets/lingmiao
cp public/logo.png sites/assets/lingmiao/logo.png
cp public/favicon.ico sites/assets/lingmiao/favicon.ico
```

- [ ] **Step 2: 写 lingmiao.config.ts**

```typescript
import type { SiteConfig } from './_schema'

const config: SiteConfig = {
  id: 'lingmiao',
  siteName: '灵妙AI聚合网关',
  description: 'AI API 网关使用指南',
  tagline: '聚合 40+ AI 模型，兼容 OpenAI / Anthropic / Gemini 三大协议，一个 Key 畅享所有模型',
  apiBaseUrl: 'https://api.lingmiaoai.com',
  consoleUrl: 'https://api.lingmiaoai.com',
  logo: 'lingmiao/logo.png',
  favicon: 'lingmiao/favicon.ico',
  footerMessage: 'AI API Gateway Documentation',
  copyright: `Copyright © ${new Date().getFullYear()}`,
}

export default config
```

- [ ] **Step 3: 校验配置可加载**

Run: `cd docs-site && bun -e "import('./sites/lingmiao.config.ts').then(m => console.log(m.default.id))"`
Expected: 输出 `lingmiao`

- [ ] **Step 4: 提交**

```bash
git add docs-site/sites/lingmiao.config.ts docs-site/sites/assets/lingmiao/
git commit -m "feat(docs-site): 默认站配置与品牌资源"
```

---

### Task 4: 正文占位符改造

**Files:**
- Modify: `docs-site/index.md`（hero.name / tagline / description）
- Modify: `docs-site/guide/*.md`、`docs-site/api/**/*.md`、`docs-site/tools/**/*.md`、`docs-site/apps/*.md`（65 处 URL + 10 处站名）

**Interfaces:**
- Produces: 正文中站点信息全部为占位符 `__API_BASE_URL__` / `__SITE_NAME__` / `__CONSOLE_URL__`。

- [ ] **Step 1: 批量替换控制台链接（先替 consoleUrl，避免被 apiBaseUrl 抢占）**

`guide/claude-code-cn.md:85` 的 `[控制台](https://api.lingmiaoai.com)` 语义是控制台地址：

```bash
cd docs-site
# 仅这一处控制台 markdown 链接目标 → __CONSOLE_URL__
sed -i '' 's#\[控制台\](https://api.lingmiaoai.com)#[控制台](__CONSOLE_URL__)#g' guide/claude-code-cn.md
```

- [ ] **Step 2: 批量替换剩余 API URL**

```bash
cd docs-site
grep -rl 'https://api.lingmiaoai.com' guide api tools apps index.md 2>/dev/null \
  | xargs sed -i '' 's#https://api\.lingmiaoai\.com#__API_BASE_URL__#g'
```

- [ ] **Step 3: 批量替换站名**

```bash
cd docs-site
grep -rl '灵妙AI聚合网关' guide api tools apps index.md 2>/dev/null \
  | xargs sed -i '' 's#灵妙AI聚合网关#__SITE_NAME__#g'
```

- [ ] **Step 4: 改 index.md 的 tagline / description**

`index.md` frontmatter 里 `hero.name` 已被 Step 3 替成 `__SITE_NAME__`。手动确认 `hero.tagline` 与 `hero.text` 是否要占位符化。将 tagline 改为 `__SITE_TAGLINE__`：

```yaml
hero:
  name: __SITE_NAME__
  text: AI API 网关使用指南
  tagline: __SITE_TAGLINE__
```

（`text` 三站共用，保持原文不改。）

- [ ] **Step 5: 验证无遗漏**

Run: `cd docs-site && grep -rn 'lingmiaoai.com\|灵妙AI聚合网关' guide api tools apps index.md 2>/dev/null | grep -v node_modules`
Expected: 无输出（全部已占位符化）

- [ ] **Step 6: 提交**

```bash
git add docs-site/index.md docs-site/guide docs-site/api docs-site/tools docs-site/apps
git commit -m "refactor(docs-site): 正文站点信息改为占位符"
```

---

### Task 5: config.ts 双模式

**Files:**
- Modify: `docs-site/.vitepress/config.ts`

**Interfaces:**
- Consumes: `lingmiao.config.ts`（Task 3）、`resolvePlaceholders`（Task 1）、`replaceAll`（Task 2）。
- Produces: `SITE_BUILD=raw` 时 dist 保留占位符；非 raw 用默认站填充 title/description/footer 且 transformHtml 替换 HTML 占位符。

- [ ] **Step 1: 顶部引入配置与替换**

在 `config.ts` 顶部（`import { defineConfig }` 之后）加：

```typescript
import lingmiao from '../sites/lingmiao.config'
import { resolvePlaceholders } from '../sites/_schema'
import { replaceAll } from '../scripts/replace'

const RAW = process.env.SITE_BUILD === 'raw'
const ph = resolvePlaceholders(lingmiao)
// raw 模式：字段保留占位符字面量；非 raw：用默认站真实值
const v = (placeholder: string, field: string) => (RAW ? placeholder : (ph[placeholder] ?? field))
```

- [ ] **Step 2: title/description 改为双模式**

```typescript
export default defineConfig({
  lang: 'zh-CN',
  title: v('__SITE_NAME__', '灵妙AI聚合网关'),
  description: v('__SITE_DESC__', 'AI API 网关使用指南'),
  head: [['link', { rel: 'icon', href: '/favicon.ico' }]],
  // ... locales / themeConfig 保持不变
```

- [ ] **Step 3: footer 改为双模式 + transformHtml**

`themeConfig.footer` 改为：

```typescript
    footer: {
      message: v('__FOOTER_MSG__', 'AI API Gateway Documentation'),
      copyright: v('__COPYRIGHT__', `Copyright © ${new Date().getFullYear()}`),
    },
```

在 `defineConfig` 顶层（与 `themeConfig` 同级）加 transformHtml：非 raw 模式把最终 HTML 里的正文占位符也用默认站填充，保证 dev/单站预览正常：

```typescript
  transformHtml(code) {
    if (RAW) return code
    return replaceAll(code, ph)
  },
```

- [ ] **Step 4: 验证 raw 模式保留占位符**

Run: `cd docs-site && SITE_BUILD=raw bun run build && grep -rl '__API_BASE_URL__' .vitepress/dist | head -1`
Expected: 有输出（dist 里保留占位符）

- [ ] **Step 5: 验证默认模式填充正常**

Run: `cd docs-site && bun run build && grep -rc 'api.lingmiaoai.com' .vitepress/dist/guide/quickstart.html`
Expected: 输出 ≥1（占位符已被默认站真实值填充）；且 `grep -rl '__API_BASE_URL__' .vitepress/dist` 无输出

- [ ] **Step 6: 提交**

```bash
git add docs-site/.vitepress/config.ts
git commit -m "feat(docs-site): config.ts 支持 raw/默认站双模式"
```

---

### Task 6: build-sites.ts 编排 + CLI + 自校验

**Files:**
- Create: `docs-site/scripts/build-sites.ts`
- Modify: `docs-site/package.json`（新增 `build:sites` 脚本）

**Interfaces:**
- Consumes: `SiteConfig`/`validateSite`/`resolvePlaceholders`（Task 1）、`replaceAll`/`findResidual`（Task 2）。
- Produces: `dist-sites/<id>/` 每站一份可发布成品，含替换后的 html/js/json + 该站 logo/favicon。

- [ ] **Step 1: 写 build-sites.ts**

```typescript
#!/usr/bin/env bun
import { $ } from 'bun'
import { readdir, mkdir, rm, cp, readFile, writeFile } from 'node:fs/promises'
import { join, extname } from 'node:path'
import { validateSite, resolvePlaceholders, type SiteConfig } from '../sites/_schema'
import { replaceAll, findResidual } from './replace'

const ROOT = join(import.meta.dir, '..')
const DIST = join(ROOT, '.vitepress/dist')
const OUT = join(ROOT, 'dist-sites')
const SITES = join(ROOT, 'sites')
const TEXT_EXT = new Set(['.html', '.js', '.json'])

async function loadSites(): Promise<SiteConfig[]> {
  const files = (await readdir(SITES)).filter((f) => f.endsWith('.config.ts'))
  const out: SiteConfig[] = []
  for (const f of files) {
    const cfg = (await import(join(SITES, f))).default as Partial<SiteConfig>
    validateSite(cfg)
    out.push(cfg)
  }
  return out
}

async function walkText(dir: string, cb: (p: string) => Promise<void>) {
  for (const e of await readdir(dir, { withFileTypes: true })) {
    const p = join(dir, e.name)
    if (e.isDirectory()) await walkText(p, cb)
    else if (TEXT_EXT.has(extname(e.name))) await cb(p)
  }
}

async function buildSite(cfg: SiteConfig) {
  const dest = join(OUT, cfg.id)
  await rm(dest, { recursive: true, force: true })
  await cp(DIST, dest, { recursive: true })
  const map = resolvePlaceholders(cfg)
  const residuals: string[] = []
  await walkText(dest, async (p) => {
    const src = await readFile(p, 'utf8')
    const out = replaceAll(src, map)
    if (out !== src) await writeFile(p, out)
    const left = findResidual(out)
    if (left.length) residuals.push(`${p}: ${left.join(', ')}`)
  })
  // 覆盖品牌资源
  await cp(join(SITES, 'assets', cfg.logo), join(dest, 'logo.png'))
  await cp(join(SITES, 'assets', cfg.favicon), join(dest, 'favicon.ico'))
  if (residuals.length) {
    throw new Error(`[${cfg.id}] 残留占位符:\n  ${residuals.join('\n  ')}`)
  }
  console.log(`✓ ${cfg.id} → dist-sites/${cfg.id}`)
}

async function main() {
  const args = process.argv.slice(2)
  const all = await loadSites()
  const targets = args.includes('--all') || args.length === 0
    ? all
    : all.filter((s) => args.includes(s.id))
  if (!targets.length) throw new Error(`未匹配到站点: ${args.join(' ')}`)
  process.env.SITE_BUILD = 'raw'
  await $`bun run build`.cwd(ROOT)
  const rawSample = await readFile(join(DIST, 'hashmap.json'), 'utf8').catch(() => '')
  void rawSample
  await mkdir(OUT, { recursive: true })
  for (const cfg of targets) await buildSite(cfg)
  console.log(`完成 ${targets.length} 个站点`)
}

main().catch((e) => { console.error(e.message); process.exit(1) })
```

- [ ] **Step 2: package.json 加脚本**

在 `scripts` 中加：

```json
    "build:sites": "bun run scripts/build-sites.ts"
```

- [ ] **Step 3: 运行全站构建**

Run: `cd docs-site && bun run build:sites --all`
Expected: 输出 `✓ lingmiao → dist-sites/lingmiao` 与 `完成 1 个站点`，无残留报错

- [ ] **Step 4: 验证成品零残留 + 资源就位**

Run: `cd docs-site && grep -rl '__[A-Z_]\+__' dist-sites/lingmiao 2>/dev/null | head; ls dist-sites/lingmiao/logo.png dist-sites/lingmiao/favicon.ico`
Expected: grep 无输出；两个资源文件存在

- [ ] **Step 5: 验证真实值已注入**

Run: `cd docs-site && grep -rc 'api.lingmiaoai.com' dist-sites/lingmiao/guide/quickstart.html`
Expected: 输出 ≥1

- [ ] **Step 6: 提交**

```bash
git add docs-site/scripts/build-sites.ts docs-site/package.json
git commit -m "feat(docs-site): 多站构建脚本 build-sites"
```

---

### Task 7: dist-sites 忽略 + README 文档 + gitignore

**Files:**
- Modify: `docs-site/.gitignore`（忽略 `dist-sites/`）
- Modify: `docs-site/README.md`（补多站构建与新增站点用法）

**Interfaces:**
- Produces: 无代码接口，仅文档与忽略规则。

- [ ] **Step 1: gitignore 忽略成品目录**

在 `docs-site/.gitignore` 追加：

```
dist-sites/
```

- [ ] **Step 2: README 补用法章节**

在 `docs-site/README.md` 末尾追加：

````markdown
## 多站点构建

站点身份信息（名称/地址/logo/页脚备案）抽在 `sites/*.config.ts`，正文用占位符（`__SITE_NAME__` / `__API_BASE_URL__` 等），一次源构建产出多站成品。

```bash
bun run build:sites --all        # 构建全部站点
bun run build:sites lingmiao     # 构建指定站点
```

产物在 `dist-sites/<站点id>/`，直接上传 OSS 对应目录：

```bash
ossutil cp -r dist-sites/lingmiao/ oss://your-bucket/lingmiao/ --update
```

### 新增一个站点

1. 拷 `sites/lingmiao.config.ts` 为 `sites/<新id>.config.ts`，改字段。
2. 把该站 logo/favicon 放到 `sites/assets/<新id>/`。
3. `bun run build:sites <新id>`。

占位符定义见 `sites/_schema.ts` 的 `PLACEHOLDER_MAP`（单一事实源）。
````

- [ ] **Step 3: 提交**

```bash
git add docs-site/.gitignore docs-site/README.md
git commit -m "docs(docs-site): 多站构建用法与忽略规则"
```

---

### Task 8: 端到端双站验证（临时第二站）

验证脚本对「第二个真实不同站点」也能替换干净。用临时配置跑通后删除。

**Files:**
- 临时 Create/Delete: `docs-site/sites/demo.config.ts`（验证后删除）
- 临时 Create/Delete: `docs-site/sites/assets/demo/`（验证后删除）

**Interfaces:**
- Produces: 无（纯验证任务，不留产物）。

- [ ] **Step 1: 造临时第二站**

```bash
cd docs-site
mkdir -p sites/assets/demo
cp public/logo.png sites/assets/demo/logo.png
cp public/favicon.ico sites/assets/demo/favicon.ico
cat > sites/demo.config.ts <<'EOF'
import type { SiteConfig } from './_schema'
const config: SiteConfig = {
  id: 'demo', siteName: 'DemoAI网关', description: 'Demo 描述', tagline: 'Demo 标语',
  apiBaseUrl: 'https://api.demo-example.com', consoleUrl: 'https://console.demo-example.com',
  logo: 'demo/logo.png', favicon: 'demo/favicon.ico',
  footerMessage: 'Demo Footer', copyright: 'Copyright © 2026 Demo',
  icpBeian: '京ICP备00000000号',
}
export default config
EOF
```

- [ ] **Step 2: 构建两站**

Run: `cd docs-site && bun run build:sites --all`
Expected: 输出 `✓ lingmiao` 与 `✓ demo`，`完成 2 个站点`，无残留报错

- [ ] **Step 3: 验证 demo 站真实值 + 零残留 + 隔离**

Run:
```bash
cd docs-site
grep -rl '__[A-Z_]\+__' dist-sites/demo | head
grep -rc 'api.demo-example.com' dist-sites/demo/guide/quickstart.html
grep -rc 'console.demo-example.com' dist-sites/demo/guide/claude-code-cn.html
grep -rc 'DemoAI网关' dist-sites/demo/index.html
grep -rc 'lingmiaoai.com' dist-sites/demo/guide/quickstart.html
```
Expected: 第一条无输出（零残留）；demo URL 计数 ≥1；控制台 URL 已用 consoleUrl（≥1）；站名已替换（≥1）；最后一条为 0（无 lingmiao 泄漏）

- [ ] **Step 4: 清理临时站**

```bash
cd docs-site
rm -f sites/demo.config.ts
rm -rf sites/assets/demo dist-sites/demo
```

- [ ] **Step 5: 跑全部单测 + 默认构建回归**

Run: `cd docs-site && bun test scripts/build-sites.test.ts && bun run build`
Expected: 全部单测 PASS；默认 build 成功且 `grep -rl '__[A-Z_]\+__' .vitepress/dist` 无输出

（本任务不产 commit——仅验证，产物已清理，无源码变更。）

## Self-Review

- **Spec 覆盖**：§三架构→Task 3/5/6；§四字段与占位符→Task 1；§五正文改造→Task 4；§六双模式→Task 5；§七流程→Task 6；§八三重保证（覆盖 .html/.js/.json→Task 6 TEXT_EXT、自校验门禁→Task 6 findResidual、防误伤→Task 2 测试）；§九错误处理→Task 1 validateSite + Task 6 residual throw；§十测试→Task 1/2 单测 + Task 8 端到端。全覆盖。
- **占位符一致性**：`PLACEHOLDER_MAP`（Task 1）与正则 `__[A-Z_]+__`（Task 2 RESIDUAL_RE）、正文替换（Task 4）、config.ts（Task 5）、build-sites（Task 6）一致。
- **类型一致性**：`resolvePlaceholders`/`validateSite`/`replaceAll`/`findResidual` 签名跨 Task 一致。
- **风险提示**：Task 6 用 `bun run build` 继承 `process.env.SITE_BUILD='raw'`；`$`.cwd() 子进程会继承父进程 env，已在 Step 1 显式先设 env 再调 build。

