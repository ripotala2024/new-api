# 合并 upstream/main 设计文档

| 字段 | 值 |
|---|---|
| 日期 | 2026-05-23 |
| 作者 | sirius + Claude（脑暴） |
| 状态 | Draft（待用户复核） |
| 类型 | 运维 / 集成 |

## 1. 背景

本仓库（`lingmiaoai/cc/extends/new-api`）是 `QuantumNous/new-api` 的下游 fork，自上次合并（`f9057c2d6`，merge_base = `415d21d07100fbf767255cecde6e5c48752daa35`）后已积累 505 个本地 commit（i18n 重构、UI 改造、计费表达式、JEECG 守卫等定制），上游又新增了 62 个 commit。需要把上游变更合到本仓库 main，保留双方完整历史。

### 关键约束

- **受保护标识**（CLAUDE.md Rule 5）：任何与 `QuantumNous`、`new-api` 相关的品牌、版权、metadata 必须保留，不得替换或删除。
- **三库兼容**（CLAUDE.md Rule 2）：合入后所有 model 代码须继续兼容 SQLite/MySQL/PostgreSQL。
- **JSON 包装**（CLAUDE.md Rule 1）：合入的代码若直接用 `encoding/json` 须改回 `common.*`。
- **指针字段语义**（CLAUDE.md Rule 6）：上游若新增 relay 请求字段，须确认是否需要指针类型保留显式零值。

### Dry-run 探查结论

- 重叠文件：55；自动合并失败的冲突文件：**19**。
- 没有受保护标识冲突；没有 model/migration 冲突；没有 relay/channel 业务冲突。
- 主要工作量在 i18n（15 个 JSON 文件，需键集合并）。

## 2. 目标与非目标

### 目标

1. 把 `upstream/main`（62 commit）合入 fork 的 `main`，保留双方完整历史。
2. 解决 19 个冲突文件，受保护标识与定制功能不丢失。
3. 通过最小档构建验证（go build/vet + 双前端 build）。
4. 以 cnb PR 形式提交，由人工决定合入。

### 非目标

- 不做完整测试套件 / 三库迁移测试 / E2E 浏览器验证（本次定为最小档）。
- 不做上游 cherry-pick 子集筛选（默认全部合入）。
- 不修复合入后暴露的回归 bug（本次只做合并；回归修复在后续 PR）。

## 3. 高层方案

| 维度 | 决策 |
|---|---|
| 隔离 | 新建 worktree `../new-api-merge-upstream`，分支 `merge/upstream-2026-05-23` |
| 合并形式 | `git merge --no-ff` 保留双方完整历史 |
| 冲突策略 | 分桶处理：i18n 脚本 deep-merge / 其余 4 文件人工 review |
| 验证 | 最小档：`go build ./...` + `go vet ./...` + 双前端 `bun run build` |
| 回滚锚点 | 本地 tag `backup-before-upstream-2026-05-23`（不推 origin） |
| PR | 用 `aib:git-cnb-pr` 开 PR，标题 `merge: 合并 upstream/main（62 commits, base 415d21d → HEAD UPSTREAM_SHORT_HASH）`（执行时替换 `UPSTREAM_SHORT_HASH`），**不自动合入** |

## 4. 冲突文件分桶处理

### 桶 1 — i18n JSON（15 文件，脚本 deep-merge）

文件清单：

- `web/classic/src/i18n/locales/{en,fr,ja,ru,vi,zh,zh-CN,zh-TW}.json`（8）
- `web/default/src/i18n/locales/{en,zh}.json`（2）
- `web/default/src/i18n/locales/_reports/{_sync-report,fr,ja,ru,vi}.untranslated.json`（5）

策略：

1. 实现 `scripts/merge-i18n-json.mjs`（仅工作分支临时脚本，合并后可不入 main）：
   - 输入：冲突文件路径（默认从 `git diff --name-only --diff-filter=U` 过滤 `.json`）。
   - 对每个文件：`git show :2:<path>`（ours）、`git show :3:<path>`（theirs）、`git show :1:<path>`（base）。
   - 三方 deep-merge：键集取并集；同键值冲突时 ours 优先；新增键并入。
   - 写回文件、`git add`。
2. 跑完后到 `web/default/` 执行 `bun run i18n:sync`，校验键完整性（不报错即通过）。
3. `_reports/*.untranslated.json` 是 `i18n:sync` 自动生成产物，sync 会覆盖；deep-merge 仅为通过冲突门槛。

### 桶 2 — 构建配置（2 文件，人工 review）

- `makefile`：上游若加 target，合并；命名冲突按上游为准。
- `.dockerignore`：行级取并集，去重。

### 桶 3 — Go 后端（1 文件，人工 review）

- `model/task_cas_test.go`：合并双方互不冲突的测试用例；同名同变量但断言不同时，优先保留 ours 并把 theirs 增量补回。

### 桶 4 — 前端代码（1 文件，人工 review）

- `web/default/src/features/keys/lib/api-key-form.ts`：表单 schema 字段集取并集；同名字段语义不同时 ours 优先。

### 受保护标识守门

- 合并前基线：`git grep -c 'QuantumNous'` = 887。
- 合并完成后再次执行：计数 ≥ 887（**不能减少**）。
- 不通过 → 回到桶处理排查丢失点。

## 5. 执行流程

| # | 步骤 | 命令 / 工具 | 通过判据 |
|---|---|---|---|
| 1 | 预备份 | `git tag backup-before-upstream-2026-05-23` | tag 创建成功（本地） |
| 2 | 创建 worktree | `git worktree add ../new-api-merge-upstream -b merge/upstream-2026-05-23 main` | worktree 切换成功 |
| 3 | fetch 上游 | `git fetch upstream --tags` | `upstream/main` HEAD 与 dry-run 时一致 |
| 4 | 启动合并 | `git merge --no-ff --no-commit upstream/main` | 命令以"Automatic merge failed; fix conflicts"结尾；不能是其他错误（如 unstaged changes、bad object 等） |
| 5 | 解冲突桶 1 | `node scripts/merge-i18n-json.mjs` + `cd web/default && bun run i18n:sync` | 15 个 i18n 文件 unmerged 状态清空，sync 不报错 |
| 6 | 解冲突桶 2/3/4 | 人工编辑 4 文件 + `git add` | `git diff --name-only --diff-filter=U` 输出为空 |
| 7 | 受保护标识守门 | `git grep -c 'QuantumNous'` | 计数 ≥ 887 |
| 8 | 完成 commit | `git commit -m "merge: 合并 upstream/main (UPSTREAM_SHORT_HASH) — ONE_LINE_SUMMARY"`（执行时把 `UPSTREAM_SHORT_HASH` 替换为 `git rev-parse --short upstream/main`，`ONE_LINE_SUMMARY` 替换为对上游主要内容的一句话总结） | commit 成功 |
| 9 | 推远端 + 开 PR | `git push -u origin merge/upstream-2026-05-23` + `aib:git-cnb-pr` | PR 创建成功，链接交还用户 |

## 6. 验证（最小档）

| 项 | 命令 | 工作目录 | 通过判据 |
|---|---|---|---|
| Go 编译 | `go build ./...` | 仓库根 | 无错误 |
| Go 静态检查 | `go vet ./...` | 仓库根 | 无 vet 报错 |
| 前端 default | `bun install && bun run build` | `web/default/` | 无错误，产物到 `dist/` |
| 前端 classic | `bun install && bun run build` | `web/classic/` | 无错误，产物到 `dist/` |

i18n 一致性已在步骤 5 跑过 `bun run i18n:sync`，验证阶段不重跑。

### 失败处理

| 失败项 | 排查方向 |
|---|---|
| `go build` | 上游引入新依赖或重命名 API；`git log upstream/main -- <file>` 找意图 |
| `go vet` | 上游加新 lint 期望，按 vet 提示修 |
| `bun run build` | 80% 是 i18n 键残留冲突；少数是 npm 依赖 type 冲突 |

工作量过大 → worktree 内 `git reset --merge` 回到 step 3 之前重新评估。

## 7. PR 与回滚

### PR 正文结构

1. **合并范围**：上游 `merge_base..upstream/main` 62 commit 列表（`git log --oneline` 摘要）。
2. **冲突处理**：19 文件分 4 桶清单 + 处理结果。
3. **受保护标识守门**：合并前后 `QuantumNous` 引用计数对比。
4. **验证结果**：4 项最小档验证的 PASS/FAIL 摘要。
5. **风险提示**：上游引入但未跑测试覆盖的功能模块（如新 channel adapter）。

### 回滚预案

| 阶段 | 翻车形态 | 回滚动作 |
|---|---|---|
| 解冲突中 | 改不动 / 思路乱 | worktree 内 `git merge --abort`，重新评估 |
| 解冲突完成但验证失败 | build/vet 难修 | worktree 内 `git reset --hard main` 或 `git merge --abort` |
| PR 已开未合 | 评审发现问题 | cnb 关闭 PR；worktree 内继续修或重起；main 未动 |
| PR 已合入翻车 | 生产/测试回归 | `git reset --hard backup-before-upstream-2026-05-23` + `git push --force-with-lease origin main`（**高风险，需当面确认**） |

## 8. 完成判据（DoD）

- ✅ worktree 内 commit 完成、4 项验证 PASS。
- ✅ `QuantumNous` 引用计数 ≥ 887。
- ✅ cnb PR 创建成功，链接交回给用户。
- ❌ **不在脚本里自动 merge 入 main**，等用户决策。

## 9. 已识别的风险与缓解

| 风险 | 概率 | 影响 | 缓解 |
|---|---|---|---|
| 上游引入新 channel/relay 但运行时报错 | 中 | 中 | 最小档不起服务，依赖 PR 评审与后续回归；必要时升级到完整档 |
| i18n deep-merge 脚本误吞键 | 低 | 低 | 跑完 `i18n:sync` 校验键完整性；脚本读取 `:1:`/`:2:`/`:3:` 三方版本对照，键集取并集时打印 ours/theirs 各自新增键的统计供肉眼核对 |
| `bun install` 锁文件冲突 | 低 | 低 | 锁文件冲突时按 ours 保留 lock，重新 `bun install` 让 bun 自己处理 dep tree |
| 上游引入新 model migration 与本地 group-rename 冲突 | 低 | 高 | dry-run 显示 model/main.go 自动合并成功；步骤 8 之前 `go build` 会及时报错 |
| 受保护标识因上游 README 重写被覆盖 | 低 | 高 | 步骤 7 守门强制检查，计数不能减 |

## 10. 不在本次范围

- 上游新功能的中文化（i18n key 翻译）：合并后单独 PR 处理。
- 上游对已重构 `web/default/src/features/*` 的 UI 改动：本仓库已重写，dry-run 显示自动合并通过；如有视觉/交互回归在合入后单独修。
- 计费表达式系统（`pkg/billingexpr`）：上游未触及该路径，本次合并不变更。
