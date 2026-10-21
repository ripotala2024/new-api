# rtk（Rust Token Killer）

**定位**：在命令输出进入 LLM 上下文之前先压缩它。单个 Rust 二进制，零依赖，额外延迟 <10ms。

**评估结论**：可以装，它零侵入、失败不影响功能。但不宜指望宣传的 60-90%——独立实测显示混合负载的真实区间是 10-30%，部分场景甚至为负收益。

## 工作原理

未接入时：`agent → shell → git`，原始全量输出回灌上下文。
接入后：`agent → rtk → git`，rtk 拿到全量输出，过滤后只把精简版交给 agent。

按命令类型套用四层策略：

1. **Smart Filtering** — 去噪声：注释、空行、boilerplate
2. **Grouping** — 聚合同类项：文件按目录归组、错误按类型归组
3. **Truncation** — 保留关键上下文，砍掉冗余重复
4. **Deduplication** — 重复日志行折叠为「内容 + 次数」

**不破坏 prompt cache**。官方说明：rtk 对每条命令只过滤一次，结果存入历史后照常参与缓存；输出更小还意味着缓存写入和读取都更便宜。

## 安装与接入

```bash
brew install rtk                    # macOS / Linux
winget install rtk-ai.rtk           # Windows
curl -fsSL https://raw.githubusercontent.com/rtk-ai/rtk/refs/heads/master/install.sh | sh
```

装完需确认拿到的是正确的包（crates.io 上存在另一个同名项目）：

```bash
rtk --version
rtk gain        # 必须打出省量面板，而非 command not found
```

接入 agent（官方声明支持 18 个工具，各自采用不同 hook 机制）：

```bash
rtk init -g                     # Claude Code / Copilot（默认）
rtk init -g --gemini            # Gemini CLI
rtk init -g --codex             # Codex
rtk init -g --agent cursor      # Cursor
rtk init --agent cline          # Cline / Roo Code
rtk init -g --agent droid       # Factory Droid
```

接入后 agent 执行 `git status` 会被透明改写为 `rtk git status`，agent 侧无感知。

### 关键局限：hook 只拦 Bash

官方文档明确写道：

> hook 只在 **Bash 工具调用**时触发。`Read`、`Grep`、`Glob` 这类内置工具不经过它。

这条决定了 rtk 的收益天花板。Claude Code 的 token 大头恰恰是 Read、Grep 和代码生成——rtk 一项都触及不到。要让它生效，需主动改用 shell 命令（`cat`、`rg`、`find`）或直接调用 `rtk read` / `rtk grep` / `rtk find`。

## 三个发行版本的区别

两个 `rtk` 版本**安装出的二进制同名**，无法共存，切换前须先卸载：

| 下载 | 许可 | 内容 |
|---|---|---|
| `rtk-<target>` | Apache-2.0 + BUSL-1.1 | hook 核心 + 全部命令过滤器 + **压缩引擎** |
| `rtk-oss-<target>` | 仅 Apache-2.0 | hook 核心 + 全部过滤器，**无引擎** |
| `rtk-proxy-<target>` | BUSL-1.1 | 独立守护进程，压缩 **API 流量**（与上述两者不同层） |

## 长期运行统计

以下取自一套长期启用 rtk 的开发环境，`rtk gain` 全局面板，采集于 2026-10-21，版本 1.0.0：

```
Total commands:    36350
Input tokens:      10.3M
Output tokens:     6.2M
Tokens saved:      4.3M (41.3%)
Total exec time:   787m14s (avg 1.3s)
Excluded:          1423 oversized outputs（超出 ~30k 字符 agent 上限）
```

按命令分解（前六名）：

| 命令 | 次数 | Saved | Total% | 耗时 |
|---|---|---|---|---|
| `rtk read` | 3195 | 121.0M | 97.3% | 4ms |
| `rtk go test ./...` | 146 | 61.7M | 100.0% | 12.8s |
| `rtk grep` | 5566 | 27.1M | 95.9% | 88ms |
| `rtk find` | 372 | 14.9M | 100.0% | 960ms |
| `rtk:toml ps aux` | 129 | 5.5M | 98.0% | 129ms |
| `rtk diff` | 24 | 3.3M | 99.1% | 5ms |

### 这组数据的三点解读

**一、两套口径互相矛盾，说明「Saved」一词存在歧义。** 总表称累计省下 4.3M（41.3%），但分解表中单 `rtk read` 一项即 121.0M、`go test` 61.7M，两者相差数十倍。合理解释是分解表统计的是「若不压缩本会产生的量」之累计，而总表的 41.3% 基于实际 input/output 计算。这是厂商面板不宜直接当账单看的一个具体例证——同一工具的两张表尚且无法对齐。

**二、`Total% = 100.0%` 的项目是风险点，而非成就。** `go test ./...` 压缩至 100% 意味着输出被几近完全吞掉。测试全通过时无妨，测试失败时则可能连所需的 stack trace 一并吞掉。

**三、hook 状态提示可能误报。** 该环境的 `rtk gain` 开头输出：

```
[warn] No hook installed — run `rtk init -g` for automatic token savings
```

但 `rtk hook check "git status"` 返回 `rtk git status`，表明改写确实在发生——由上层插件框架自己的 hook 层接管，而非 rtk 原生 hook。此类情形下该告警属误报。

## 独立实测揭示的局限

### JetBrains 配对 A/B：实测为负收益

这是目前最严格的一份公开实测。配置为 Claude Code 2.1.201、claude-sonnet-5、low 与 high 两档推理强度、SkillsBench 配对 A/B。

> 宣传节省 60-90%。实测：低推理强度下成本上升 7.6%（p=0.004），高强度 ±0%。任务质量在两档推理强度下均无变化。

p=0.004 意味着「成本上升」具备统计显著性，非测量噪声。推测原因是 rtk 自身的 hook 开销与改写指令占用，在 token 大头不走 Bash 的真实工作中盖过了压缩收益。

### 逐命令实测：收益极度不均

另一份公开实测（Astro 博客仓库，258 个文件）：

| 测试 | 原始 | rtk | 节省 |
|---|---|---|---|
| `find src/content/blog/ko/ -name "*.md"` | 15,360 字符 | 2,070 | 86.5% |
| `ls -la`（大目录） | 23,848 字符 | 12,069 | 49.4% |
| `git status`（小改动） | 274 字符 | 反而变大 | 负收益 |

收益高的命令：`find`（路径前缀高度重复）、`ls -la`（移除权限/属主/时间戳）、`cargo test` / `npm test`（只留失败项）、`docker ps`、大范围 `grep -r`。

收益接近零的命令：`git status`（本身已很短）、`git log --oneline`（本身即压缩格式）、`cat` 单文件（内容本身就是目的）、`echo` / `pwd` 等简单命令。

该实测作者的结论是：混合真实负载下 10-30% 是诚实估计，60-90% 仅适用于 find/ls 密集的测试场景。

### 压缩可能吞掉关键信息

该作者遇到过测试失败时 stack trace 被部分截断的情况。补救手段是 `rtk err <command>` 或 `rtk proxy <command>` 取原始输出，但 **agent 无法自动判断何时需要全量输出**——这属机制性缺陷，非配置问题。

### 一条已过时的批评

上述实测曾抱怨「必须安装 Rust 工具链，v0.40.0 无官方二进制」。当前版本为 1.0.0，brew / winget / install.sh 均提供预编译包，该批评已不成立。引用旧文时需注意版本差异。

## 实用命令

```bash
rtk gain                      # 省量分析面板
rtk cc-economics              # 花费与节省核算（注意：实测该命令可能长时间无响应，超过 120s）
rtk hook check <cmd>          # 改写 dry-run，确认某条命令是否会被接管
rtk err <cmd>                 # 需要原始未压缩输出时使用
```

## 如何判断它对自己是否有用

装上运行一周，然后查看 `rtk gain` 的 By Command 表：

- 若前几名为 `find`、`ls`、`go test`、`grep` 这类且调用次数很多，说明存在实际收益
- 若工作主要是小文件编辑、API 调用、对话式规划，收益会是个位数——但除了实测出的那点 hook 开销外也不亏
- 需要确定结论，应采用配对 A/B 实测：同一组真实任务跑两遍（接入与未接入），锁定模型版本与推理强度，低高两档都测，统计总 token 而非只统计工具声称省下的部分，同时记录任务质量。不要以任何面板的百分比作为依据。详见[成本核算与实测方法](/token-saving/measurement)。
