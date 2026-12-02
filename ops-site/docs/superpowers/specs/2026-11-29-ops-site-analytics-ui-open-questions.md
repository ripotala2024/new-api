# ops-site 前端按分析站方式重构：未决问题

关联发现记录：[2026-11-29-ops-site-analytics-ui-discovery.md](2026-11-29-ops-site-analytics-ui-discovery.md)

| id | 问题 | 为什么影响方向 | 当前证据 | 决策人 / 来源 | 建议下一步 | 状态 | 阻塞 dev-spec |
|---|---|---|---|---|---|---|---|
| OQ-1 | PR 提到 CNB（origin）main 还是 GitHub 私有仓库 main？ | 决定交付前要同步到哪个 head。CNB main 比共同祖先多 3 个 billingalert 提交，GitHub main 多 2 个已互相回滚的提交 | `git log` 对比 cnb-sync/main 与 github-private/main | 用户 | 交付前用 AskUserQuestion 确认 | open | 否 |
| OQ-2 | 分析站、检测站的嵌入入口（菜单项 + `/analytics/embed`）何时接入？ | 嵌入桥接只在 duckdb-lab 分支（src-07），本 PR 接入会依赖未合入代码 | src-07 | 用户 | duckdb-lab 合入 main 后单独 PR | deferred | 否 |
| OQ-3 | 是否需要引入 TanStack Router/Query/Zod？ | 11-21 设计列了这些库（src-04），分析站没有使用（src-05）；本 PR 按 A1 不引入 | src-04、src-05 | 用户 | 2026-11-29 批准 Feature Spec 时确认不引入 | resolved | 否 |
| OQ-4 | 浏览器验证用什么环境？ | 首批页面需要真实站点数据才能验证列表、详情与写操作；`.env` 与 `data/` 只在主 checkout | 主 checkout 存在 `ops-site/.env`、`ops-site/data/`；worktree 中没有 | Agent 提方案，用户确认涉及真实数据的写操作 | 验证阶段用数据目录副本启动 worktree 构建；写操作只在副本上做 | open | 否 |
| OQ-5 | 分析站基线仍在变化，交付前 token 或组件是否已改？ | 2026-11-29 当天 duckdb-lab 仍有推送（90b89eb0c） | `git log github-private/feat/ranking-duckdb-lab` | Agent | 交付前重新 fetch 并比较 `style.css` 与 `main.tsx` 的组件定义 | open | 否 |
