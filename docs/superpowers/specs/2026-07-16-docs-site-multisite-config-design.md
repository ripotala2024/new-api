# docs-site 站点信息配置化 + 多站点构建

- 日期：2026-07-16
- 范围：`docs-site/`（VitePress 文档站）
- 目标：把与站点身份相关的信息（名称、连接地址、品牌视觉、页脚备案）从代码与正文中抽出为独立配置；提供一个 Node 构建脚本，一次源构建产出多个站点的静态成品，分别发布到 OSS 不同目录绑定不同域名。

## 一、背景与约束

`docs-site` 是 VitePress 项目，站点信息目前硬编码分散在三处：

- `.vitepress/config.ts`：`title`、`description`、`footer`
- `index.md`：首页 `hero.name`、`tagline`、`features`
- 正文 markdown：`guide/`、`api/`、`tools/`、`apps/` 共 30+ 篇里 **65 处** `https://api.lingmiaoai.com`，多数在 `curl` 代码块中

关键约束：**VitePress 的 Vue 模板插值 `{{ }}` 不作用于代码块，也不作用于 frontmatter（hero）**。因此正文代码示例里的 URL 无法靠模板变量替换，唯一通用手段是文本替换。经确认，替换时机选在 **VitePress 构建之后、对 dist 产物做文本替换**：源只构建一次，成品拷成多份逐站替换，速度快且不污染源文件。

## 二、需求确认结论

配置化维度（多站之间「不同」的信息，其余三站共用）：

1. 站点名称与文案（siteName / description / tagline / hero）
2. 连接地址（apiBaseUrl / consoleUrl，含正文 65 处）
3. 品牌视觉（logo / favicon / 可选主题色）
4. 页脚与备案（footerMessage / copyright / ICP 备案 / 公安备案）

决策汇总：

| 项 | 决策 |
|---|---|
| 正文 URL 替换机制 | 占位符 + 构建时替换 |
| 配置组织 | 每站一个 TS 配置文件 |
| 构建脚本形态 | 新写 Node 脚本（bun 执行） |
| 替换时机 | 构建后对 dist 产物替换 |

## 三、架构总览

```
docs-site/
  sites/                      # 新增：每站一个 TS 配置
    _schema.ts                #   SiteConfig 类型 + 占位符映射表（单一事实源）
    lingmiao.config.ts        #   灵妙站（默认站）
    <other>.config.ts         #   其它站
    assets/                   #   各站 logo/favicon 源文件
  .vitepress/
    config.ts                 # 改：title/description/footer 读默认站或占位符
    theme/
  index.md                    # 改：hero.name / tagline / features 用占位符
  guide/ api/ tools/ apps/    # 改：65 处 URL → __API_BASE_URL__，站名 → __SITE_NAME__
  scripts/
    build-sites.ts            # 新增：多站构建编排
    build-sites.test.ts       # 新增：替换逻辑单测
  build.sh                    # 保留：单站兜底
  dist-sites/<id>/            # 产物：每站一个目录，直传 OSS 子目录
```

数据流：

1. VitePress **只构建一次**（`raw` 模式），产物 `dist/` 中站点信息全为占位符。
2. `build-sites.ts` 遍历目标站点配置，对每站：
   - 拷贝 `dist/` → `dist-sites/<id>/`
   - 全局文本替换所有文本产物里的占位符 → 真实值
   - 覆盖该站专属 `logo`/`favicon`
   - 注入 footer / 备案
   - 自校验零残留

## 四、配置字段与占位符设计

`sites/_schema.ts`：

```typescript
export interface SiteConfig {
  id: string            // 站点标识，用作 dist-sites/<id>/ 目录名
  // ── 站点名称与文案 ──
  siteName: string      // 灵妙AI聚合网关
  description: string   // <meta description> / VitePress description
  tagline: string       // 首页 hero.tagline
  // ── 连接地址 ──
  apiBaseUrl: string    // https://api.lingmiaoai.com（正文 65 处）
  consoleUrl: string    // 控制台/登录地址（默认同 apiBaseUrl）
  // ── 品牌视觉 ──
  logo: string          // 相对 sites/assets/ 的源文件路径，构建时拷成 /logo.png
  favicon: string       //   同上 → /favicon.ico
  themeColor?: string   // 可选主题色
  // ── 页脚与备案 ──
  footerMessage: string
  copyright: string
  icpBeian?: string     // ICP 备案号
  gonganBeian?: string  // 公安备案号
}
```

占位符映射表（`_schema.ts` 内导出，构建脚本与文档共用的单一事实源）：

| 占位符 | 字段 | 出现位置 |
|---|---|---|
| `__SITE_NAME__` | siteName | 正文、config、index |
| `__API_BASE_URL__` | apiBaseUrl | 正文 65 处、config |
| `__CONSOLE_URL__` | consoleUrl | 正文 |
| `__SITE_TAGLINE__` | tagline | index hero |
| `__SITE_DESC__` | description | config、index |
| `__FOOTER_MSG__` | footerMessage | config footer |
| `__COPYRIGHT__` | copyright | config footer |
| `__ICP__` | icpBeian | config footer |
| `__GONGAN__` | gonganBeian | config footer |

`consoleUrl` 未显式配置时回退到 `apiBaseUrl`。备案/页脚字段缺省时渲染为空串（footer 对应片段不显示）。

占位符形式统一为双下划线包裹全大写（`__[A-Z_]+__`），这种形式不会在正文或代码中自然出现，匹配正则 `/__[A-Z_]+__/g` 精确无误伤。

## 五、正文改造（一次性）

- 65 处 `https://api.lingmiaoai.com` → `__API_BASE_URL__`
- 正文出现的 `灵妙AI聚合网关` → `__SITE_NAME__`
- `index.md` 的 `hero.name` / `tagline` / `description` → 对应占位符

改造后本地 `bun run dev` 需能正常预览，见下节 config.ts 双模式。

## 六、config.ts 双模式

`config.ts` 通过环境变量 `SITE_BUILD` 区分两种行为：

- **未设或非 `raw`（dev / 单站 build）**：用默认站 `lingmiao.config.ts` 填充 `title`/`description`/`footer`，并注册 `transformHtml`/`transformPageData` 用默认站值替换 HTML 里的正文占位符，保证 `bun run dev`、`bun run build` 行为与现状一致、单站产物开箱即用。
- **`SITE_BUILD=raw`（多站构建的源构建）**：不填充任何占位符，dist 保留 `__XXX__` 原样，供 `build-sites.ts` 逐站替换。

## 七、build-sites.ts 流程

```bash
bun run scripts/build-sites.ts --all          # 构建所有站
bun run scripts/build-sites.ts lingmiao xxx   # 构建指定站
```

1. 加载 `sites/*.config.ts`，校验必填字段与占位符映射完整性；缺字段 / logo 文件不存在 → 报错并指明站点 id 与具体项。
2. 执行 `SITE_BUILD=raw bun run build` 生成占位符版 `dist/`；若产物里一个占位符都没有 → 警告（正文改造可能未完成）。
3. 对每个目标站：
   - `dist/` → `dist-sites/<id>/` 全量拷贝
   - 递归替换所有文本产物（扩展名白名单 `.html` / `.js` / `.json`；二进制 png/ico/woff 跳过）里的占位符 → 真实值
   - 拷贝该站 `logo`/`favicon` 覆盖占位资源
   - footer / 备案通过占位符在此阶段一并注入
4. 每站替换完执行自校验（硬门禁）。

## 八、替换干净的保证机制

三重保证：

1. **覆盖面完整**：不只替换 `.html`。VitePress 会把 markdown 编译进 `.js` chunk 用于 SPA 客户端导航，本地搜索索引 chunk 也含正文文本；替换范围覆盖 `.html`/`.js`/`.json` 全部文本产物，二进制资源跳过。
2. **自校验硬门禁**：每站替换完扫描 `dist-sites/<id>/` 全部文本文件，若仍匹配 `/__[A-Z_]+__/` 残留占位符 → **构建失败并列出文件 + 占位符名**，绝不产出脏成品。同时校验 `_schema.ts` 每个占位符都有对应字段值。
3. **占位符防误伤**：双下划线全大写形式在正文/代码中不会自然出现，正则精确匹配，普通 `snake_case` 文本不受影响。

## 九、错误处理

- 配置缺必填字段 → 加载即报错，指明站点 id + 缺失字段
- logo/favicon 源文件不存在 → 报错，不静默回退默认
- `raw` 模式产物零占位符 → 警告
- 替换后仍有残留占位符 → 失败退出，列出位置

## 十、测试策略

- `scripts/build-sites.test.ts`（bun test）：
  - 喂含各占位符的 HTML/JS 字符串样本 + mock `SiteConfig`，断言替换结果**精确等于**期望输出
  - 断言替换后无残留占位符
  - 断言普通 `snake_case` 文本不被误伤
  - 断言缺字段 / logo 缺失时抛错
- 端到端：跑 `--all` 后对每个 `dist-sites/<id>` grep 确认零残留、favicon 已替换、footer 备案号正确注入

## 十一、影响面与非目标

- 受保护标识（new-api / QuantumNous）不在改造范围，不触碰
- `build.sh` 保留作单站兜底，README 增补多站脚本用法
- 非目标：不改文档内容本身、不做多语言、不动 VitePress 主题结构
