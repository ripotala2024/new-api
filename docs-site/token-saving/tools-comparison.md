# 省 Token 工具横向对比

## 先分清三类问题

多数「省 token 工具」对比之所以混乱，是因为把三个不同问题混在一起谈：

1. **上下文压力** — 单次会话内容过多，撞上 compact、模型开始丢失早期信息
2. **跨会话记忆** — 新开会话后此前的结论全部丢失
3. **每次请求的 token 量** — 同样的工作，发出去的 token 更少

不同工具解决不同层，彼此多数不构成竞品关系。

| 层 | 工具 | 机制 |
|---|---|---|
| 上下文压力 | context-mode | 工具输出沙箱化，只回检索片段 |
| 上下文压力 | headroom | 可视化诊断，指出什么在挤占 |
| 上下文压力 | rtk | 压缩命令输出文本 |
| 跨会话记忆 | ClaudeMem | 会话开始时装载历史记忆 |
| 跨会话记忆 | context-mode | 事件进 FTS5，compact / resume 时按需检索 |
| 请求 token 量 | caveman skill 之类 | 缩写 prompt 用词 |
| 请求 token 量 | rtk-proxy | 独立守护进程压缩 API 流量 |

## 主表

| | rtk | context-mode | headroom | ClaudeMem | caveman |
|---|---|---|---|---|---|
| **解决什么** | 命令输出过长 | 工具输出过大 + compact 断片 | 不知道谁在消耗 token | 跨会话失忆 | prompt 冗长 |
| **机制** | 文本压缩（四层策略） | 沙箱 + FTS5/BM25 检索 | 可视化诊断 | 会话起始装载记忆 | 缩写用词 |
| **自动化程度** | 全自动（hook 改写） | 全自动（hook 改道） | 手动：需自行调整排除项 | 需策展 | 全自动 |
| **宣传收益** | 60-90% | 98% | 月省 61% | — | 65% |
| **独立实测** | 低推理强度下 +7.6%（更贵） | — | — | — | -8.5% |
| **覆盖范围** | 仅 Bash 工具调用 | 工具输出 + 网页抓取 + 会话事件 | 诊断，不拦截 | 跨会话 | 全部 prompt |
| **形态** | Rust 单二进制 | MCP server + hooks | 分析工具 | 插件 | skill |

## 关键取舍

### rtk 与 context-mode：覆盖面互补，非二选一

两者拦截点不重叠：

- [rtk](/token-saving/rtk) 只拦 **Bash** 工具调用，官方明确 `Read`、`Grep`、`Glob` 不经过它
- [context-mode](/token-saving/context-mode) 走 **MCP + hooks**，能改道 Read / Edit / Write / WebFetch / Agent 以及其他 MCP 调用

合理分工是：rtk 处理 shell 命令的输出噪声，context-mode 处理大内容与会话存活。

但需注意开销叠加。JetBrains 实测出 rtk 在低推理强度下使成本上升 7.6%，原因正是 hook 开销盖过压缩收益。两套 hook 叠加时开销同样叠加。若负载本非 `find`/`ls`/测试密集型，只装 context-mode 可能比两者都装更划算。

### context-mode 与 headroom：诊断 vs 自动拦截

这组对比边界最清楚：

- **headroom** 将「模型读入但实际未使用」的数据可视化。能看清谁在挤占 token，但排除项与设置需手动调整。强项是「诊断」。
- **context-mode** 以 MCP 插件位于模型与文件之间，自动筛选传递内容，并以 checkpoint 保证记忆存活。强项是「自动优化」。

即 headroom 指出哪里浪费，context-mode 直接堵住浪费。方向不同，可同时安装——先用 headroom 定位问题，再用 context-mode 自动优化。

### context-mode 与 ClaudeMem：会话内 vs 会话间

**ClaudeMem 的硬限制**：在单次长会话内帮助有限。数小时调试到后半段模型开始丢失早期上下文时，其记忆是会话启动时装载的，不随会话演进动态刷新。

另有两重成本：

- **策展成本** — 存储过多则上下文变噪声，过少则收益微弱，这个度需自行把握
- **冷启动盲区** — 开始使用之前发生的事，它一概不知

context-mode 补的正是会话内这一段：事件持续进入 FTS5，compact 时按 BM25 检索相关部分返回。

需跨会话记忆则用 ClaudeMem，需会话内不断片则用 context-mode，两项需求都有则都装。

### prompt 缩写类：不建议安装

JetBrains 配对 A/B 实测：caveman skill 宣传省 65%，实测 -8.5%。省下的量级与牺牲的可读性、沟通精度不成比例。这是整个品类中信噪比最差的一类。

## 选型建议

**先明确痛点是撞 compact 还是账单。**

**痛点为撞 compact / 模型丢失上下文** → 装 context-mode 并开启 hooks。这是收益最确定的一项，公开运行统计中体现为「compact 触发前多运行数百倍」。

**痛点为账单** → 先不装工具，先量化。多数人的大头是 Read、Grep 与代码生成——这几项 rtk 触及不到，context-mode 的沙箱能接住一部分，但真正有效的是[子 agent 隔离与按需读取](/token-saving/habits)这类工程习惯。

**负载确为 find / ls / 测试套件密集** → 加装 rtk，一周后查看 `rtk gain` 的 By Command 表验证。

**想弄清消耗分布** → 用 headroom 诊断一轮。

## 一条通用警告

本表中每一个有独立实测的工具，实测值都显著低于宣传值，rtk 与 caveman 甚至为负收益。

厂商面板的百分比普遍以「假如全量灌入上下文会是多少」为分母——该分母本身不现实，因为上下文窗口装不下，未启用工具时根本不会去抓取那么多内容。分母虚高，比例自然好看。

可靠做法是自行实施配对 A/B：同一组真实任务跑两遍（接入与未接入），锁定模型版本与推理强度，低高两档都测，统计总 token 而非只统计工具声称省下的部分，同时记录任务质量是否变化。方法细节见[成本核算与实测方法](/token-saving/measurement)。
