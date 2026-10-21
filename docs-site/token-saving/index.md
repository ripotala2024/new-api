# 省 Token 专题

同一份工作，token 消耗可以差好几倍。这个专题讲清楚省 token 这件事：哪些手段真有效，哪些是营销话术，以及如何验证。

## 先说结论

**厂商宣传的省 token 比例普遍不可直接采信。** 三组独立实测指向同一结论：

| 工具 | 宣传 | 独立实测 |
|---|---|---|
| rtk | 省 60-90% | JetBrains 配对 A/B：低推理强度下成本上升 7.6%（p=0.004），高强度 ±0% |
| rtk | 省 60-90% | 逐命令实测：混合负载真实区间 10-30%，`find` 可达 86%，`git status` 反而变大 |
| caveman skill | 省 65% | JetBrains 配对 A/B：实测 -8.5% |
| context-mode | 省 98% | 运行统计可验证的是「上下文窗口压力」下降，该口径不等于账单下降同等比例 |

按收益确定性排序的可靠手段：

1. **子 agent 隔离上下文** — 探索消耗数万 token，只回传 1-2k 蒸馏结果。官方验证过，收益最确定。
2. **按需精准读取**（just-in-time）— 以路径、查询、链接作为轻量句柄，用时再加载。
3. **工具输出沙箱化** — 大输出留在沙箱，只回检索片段。对读大文件、抓网页场景收益实在。
4. **命令输出压缩** — 仅在负载确为 `find`/`ls`/测试套件密集时才有明显收益。
5. **prompt 缩写口令化** — 收益接近噪声，不值得牺牲可读性。

## 篇目

各篇独立成文，可单独阅读，无需按顺序。

| 文章 | 内容 |
|---|---|
| [不靠插件的省 Token 习惯](/token-saving/habits) | 子 agent 隔离、按需检索、长任务续航、CLAUDE.md 瘦身。收益最确定的一类 |
| [成本核算与实测方法](/token-saving/measurement) | 消耗量化、prompt cache 定价账、配对 A/B 实测设计 |
| [工具横向对比](/token-saving/tools-comparison) | rtk / context-mode / headroom / ClaudeMem / caveman 的定位与取舍 |
| [rtk（Rust Token Killer）](/token-saving/rtk) | 原理、四层压缩策略、安装接入、运行统计、局限与反例 |
| [context-mode](/token-saving/context-mode) | 沙箱机制、FTS5 + BM25 检索、工具清单、运行统计 |

## 怎么用这个专题

**只想降账单** → 先读[成本核算与实测方法](/token-saving/measurement)量清自己的消耗分布，再读[不靠插件的省 Token 习惯](/token-saving/habits)。多数人的 token 大头是文件读取与代码生成，插件对此帮助有限。

**经常撞 compact、模型开始丢上下文** → 直接读 [context-mode](/token-saving/context-mode)。

**想在装工具之前先搞清该装哪个** → 读[工具横向对比](/token-saving/tools-comparison)。

本站用量数据可在控制台（<a href="__CONSOLE_URL__" target="_blank" rel="noopener">__CONSOLE_URL__</a>）的日志与数据看板中按模型、按时间查看，适合用作实测的基线对照。

## 主要来源

- [rtk-ai/rtk](https://github.com/rtk-ai/rtk) · [rtk 官方指南](https://www.rtk-ai.app/guide)
- [mksglu/context-mode](https://github.com/mksglu/context-mode) · [context-mode.com](https://context-mode.com/)
- [Anthropic: Effective context engineering for AI agents](https://www.anthropic.com/engineering/effective-context-engineering-for-ai-agents)
- [Claude 官方文档：Prompt caching](https://docs.claude.com/en/docs/build-with-claude/prompt-caching)
- [JetBrains: rtk A/B 基准实测](https://blog.jetbrains.com/ai/2026/07/rtk-claude-code-token-savings/) · [caveman skill 实测](https://blog.jetbrains.com/ai/2026/07/speak-to-ai-agents-like-cavemen-tosave-tokens/)
- [jangwook: I Tried RTK](https://jangwook.net/en/blog/en/rtk-rust-token-killer-llm-cost-optimization-guide-2026/)
- [MindStudio: ClaudeMem vs Context Mode](https://www.mindstudio.ai/blog/claudemem-vs-context-mode-claude-code-memory-plugins) · [Context Mode 315KB→5KB](https://www.mindstudio.ai/blog/context-mode-claude-code-315kb-to-5kb-session-compression)
- [Hack-Log: context-mode 与 headroom 的区别](https://note.com/hacklog_stealth/n/n272011d68d48?hl=en)
