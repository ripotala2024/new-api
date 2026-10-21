# context-mode

**定位**：把工具输出关进沙箱，只让检索到的片段进入上下文；同时将会话记忆落到本地 SQLite，跨 compact 存活。

**与命令输出压缩类工具的根本区别**：后者压缩的是「命令输出的文本」，context-mode 改变的是「大内容到不到模型眼前」。前者让 10KB 变 2KB，后者让 10KB 变成一句「已索引，用 ctx_search 检索」。量级差距大得多。

## 工作原理

### 沙箱执行：输出不回灌

核心机制是大输出不进上下文，而留在沙箱中，仅 stdout 或检索结果返回。官方给出的各工具节省量：

| 工具 | 作用 | 省下的上下文 |
|---|---|---|
| `ctx_batch_execute` | 一次调用内跑多条命令 + 查多个 query，可选 `concurrency: 1-8` | 986 KB → 62 KB |
| `ctx_execute` | 运行 12 种语言的代码，**仅 stdout 进入上下文** | 56 KB → 299 B |
| `ctx_execute_file` | 在沙箱内处理文件，原始内容不出沙箱 | 45 KB → 155 B |
| `ctx_index` | 将 markdown 切块存入 FTS5 | 60 KB → 40 B |
| `ctx_fetch_and_index` | 抓取 URL、转 markdown、切块、索引，**原始页面不进上下文** | 60 KB → 40 B |
| `ctx_search` | 查询索引内容，单次调用可带多个 query | 按需检索 |
| `ctx_stats` | 查看省量、调用次数、会话统计 | — |
| `ctx_doctor` | 诊断安装：运行时、hooks、FTS5、版本 | — |
| `ctx_upgrade` / `ctx_purge` | 升级 / 清空知识库（purge 不可逆） | — |

`ctx_fetch_and_index` 带 24h 磁盘缓存，可用 `ttl: <ms>` 覆盖，`ttl: 0` 或 `force: true` 绕过。

### 检索层：FTS5 + BM25，而非向量

技术选型值得注意——未采用 embedding：

- `ctx_index` 按标题切块，**代码块保持完整**不被切断
- 存入 **SQLite FTS5** 虚拟表。后端运行时自动选择：Bun 上用 `bun:sqlite`，Node ≥22.5 用 `node:sqlite`，其余用 `better-sqlite3`
- 检索采用 **BM25 排序**（按词频、逆文档频率、文档长度归一化打分）
- 索引时做 **Porter 词干化**，故 "running" / "runs" / "ran" 命中同一词干
- **标题与小标题在 BM25 中加权 5 倍**，导航型查询更精确

`ctx_search` 返回的是围绕命中词的片段，既非全文也非摘要，而是真实索引内容的智能窗口提取。可用 `contentType` 过滤 `code` 或 `prose`。

该选型的优势是零外部依赖、无需 embedding API、完全本地。代价是纯语义查询（换一套说法的同义表述）不如向量检索，因此查询词需贴近原文用词。

### 记忆层：compact 时不往回倒

会话事件进入 FTS5 索引，compact 时并非将数据倒回上下文，而是用 BM25 只检索相关部分。

## 安装

```bash
npm install -g context-mode
```

随后注册为 MCP server 并配置 hooks。Claude Code 为自动配置；其他平台各不相同，例如 JetBrains 需创建 `.github/hooks/context-mode.json`：

```json
{
  "hooks": {
    "PreToolUse": [
      { "type": "command", "command": "context-mode hook jetbrains-copilot pretooluse" }
    ],
    "PostToolUse": [
      { "type": "command", "command": "context-mode hook jetbrains-copilot posttooluse" }
    ],
    "SessionStart": [
      { "type": "command", "command": "context-mode hook jetbrains-copilot sessionstart" }
    ]
  }
}
```

验证方式：对话中输入 `ctx stats`，工具应出现并响应。

### hooks 是收益的分水岭

官方平台兼容表显示，有无 hooks 相差 38 个百分点：

| 平台 | Hooks | 有 hooks | 无 hooks |
|---|---|---|---|
| Claude Code | 自动 | ~98% | ~60% |
| Gemini CLI | 支持 | ~98% | ~60% |
| Codex CLI | 支持 | ~98% | ~60% |
| Zed / Antigravity IDE | 不支持 | — | 需手动拷贝路由文件 |

原因在于：hooks 能在执行前拦截危险命令并改道沙箱；指令文件只能通过 prompt 引导模型，无法拦截任何东西。官方表述为「凡支持 hooks 的平台都务必开启」。

另有一条历史变更值得注意：路由指令文件此前会在首次会话启动时自动写入项目目录，现已禁用，原因是污染 git 工作树（issue #158、#164）。

## 长期运行统计

以下取自一套长期启用 context-mode 的开发环境，`ctx_stats` 输出，采集于 2026-10-21，版本 v1.0.169：

```
163 天内 1.2K 次对话（Claude Code）
挡在上下文外：95.2 MB —— 平均每天 598 KB

当次会话（已存活 20 小时）：
  未启用    148 MB   38.8M tokens
  已启用    154 KB   39.4K tokens
  99.9% 挡在上下文外 · compact 触发前多运行 985 倍

累计：95.2 MB 挡在上下文外 · 1755 个项目内 142,827 次捕获 · 自 2026-05-11
```

### 这组数据的读法

**「99.9%」与「148 MB」需理解其口径。** 该数字表示「假如所有被沙箱接住的内容都原样灌入上下文，会是 148 MB；实际仅进入 154 KB」。它衡量的是**上下文窗口压力**，而非账单。两者不等价，因为那 148 MB 本就不可能真的灌进去——上下文窗口装不下，未启用该工具时会先撞上 compact，或者根本不会去抓取那么多内容。

因此真实价值体现在「compact 触发前多运行 985 倍」这一项，而非省钱比例。单次会话能连续运行 20 小时不断片，才是实际收益所在。

**面板的金额估算不宜采信。** 面板按 Opus 费率估出「省下 $1389.08」并外推至「10 人团队每年省 $31,105」。这是将上述不等价口径直接乘以单价，面板本身也标注了 "pricing examples for illustration only"。宜视为宣传表述，不应纳入财务模型。

**142,827 次捕获 / 1755 个项目** 这类原始计数反而可信——它们是实际事件计数，不含换算假设。

### 一个接入方式相关的注意点

以 MCP server 形式由上层插件框架加载时，**不存在全局 CLI**。该环境中 `context-mode --version` 与 `context-mode stats` 均返回 `command not found`，查看统计只能通过 MCP 的 `ctx_stats` 工具。官方文档中那些 `npm install -g` 与 `context-mode hook ...` 命令行，在此类接入方式下不适用。

### 另一组公开数据

第三方实测报告：315KB 原始会话输出压缩至 5KB，约 63 倍，全部存储于本地 SQLite，跨 compact 存活。

## 适用与不适用场景

**收益明确**：

- 抓取网页与文档（`ctx_fetch_and_index` 使原始 HTML 不进入上下文）
- 处理大文件、大日志、大测试输出
- 需长时间连续运行、担心撞上 compact 的长任务
- 跨会话延续上下文（`--continue` / `/resume`）

**收益有限**：

- 短会话、小改动——本就不会接近上下文上限
- 查询词与原文用词差异很大的语义检索（BM25 依赖字面匹配，非向量）

## 与跨会话记忆类工具的分工

context-mode 与 ClaudeMem 这类跨会话记忆插件解决的不是同一问题，可并存：

- **ClaudeMem** 负责跨会话记忆，在会话开始时装载。它在单次长会话内帮助有限——数小时调试到后半段模型开始丢失早期上下文时，其记忆是会话启动时装载的，不随会话演进动态刷新。此外存在策展成本：存储过多则上下文变噪声，过少则收益微弱；开始使用之前发生的事它一概不知。
- **context-mode** 负责会话内的上下文压力与 compact 存活。

完整的工具定位对照见[工具横向对比](/token-saving/tools-comparison)。
