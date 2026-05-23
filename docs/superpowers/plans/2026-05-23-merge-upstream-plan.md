# 合并 upstream/main 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 `upstream/main`（自 `415d21d07100` 起 62 commit）合并到本仓库 `main`，通过 worktree 隔离 + 分桶冲突处理 + 最小档验证 + cnb PR 评审。

**Architecture:** 在 `../new-api-merge-upstream` worktree 上的 `merge/upstream-2026-05-23` 分支执行 `git merge --no-ff upstream/main`。19 个冲突文件按 4 桶处理：i18n JSON 用脚本 deep-merge（15 个），构建配置 / Go 测试 / 前端 form 人工 review（4 个）。验证仅做 `go build` + `go vet` + 双前端 `bun run build`。完成后开 cnb PR，由人工合入。

**Tech Stack:** Git worktree、Node.js（i18n 合并脚本，单文件 ESM）、Go 1.22+、Bun、`aib:git-cnb-pr`。

**Spec:** `docs/superpowers/specs/2026-05-23-merge-upstream-design.md`

## File Structure

| 路径 | 动作 | 责任 |
|---|---|---|
| `../new-api-merge-upstream/` | 创建（worktree） | 合并工作目录，与主仓库物理隔离 |
| `merge/upstream-2026-05-23` | 创建（branch） | 合并提交所在分支 |
| `backup-before-upstream-2026-05-23` | 创建（local tag） | 合入翻车后的回滚锚点 |
| `scripts/merge-i18n-json.mjs` | 创建（临时脚本） | 三方 deep-merge 解决 i18n 冲突；不入 main |
| `model/task_cas_test.go` | 修改 | 人工合并测试用例（取并集） |
| `web/default/src/features/keys/lib/api-key-form.ts` | 修改 | 人工合并表单 schema 字段（取并集） |
| `makefile` | 修改 | 人工合并 target |
| `.dockerignore` | 修改 | 行级取并集去重 |
| `web/{default,classic}/src/i18n/locales/*.json` | 修改 | 脚本 deep-merge 处理（共 15 个） |

## 基线数据（执行时校验）

- `merge_base`: `415d21d07100fbf767255cecde6e5c48752daa35`
- 上游待合入 commit：62
- 冲突文件：19（执行时如出现差异需 stop 排查）
- `git grep -c 'QuantumNous'`（合并前基线）：**887**

## Task 1: 预备份与环境核对

**Files:** 无（仅创建本地 tag）

- [ ] **Step 1.1: 确认 working tree 干净**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && git status --porcelain`
Expected: 输出为空。
Fail rollback: 有未提交改动 → 先 `git stash push -u -m "pre-merge-upstream"` 暂存，记录 stash 引用，合并完成后再 pop。

- [ ] **Step 1.2: 切到 main 并核对 HEAD**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git checkout main
git rev-parse --short HEAD
```

Expected: 在 main，HEAD 与脑暴时一致（开始时 HEAD 为 `23395d3ff` 或更新；如已前进，记录新 HEAD 作为基线）。
Fail rollback: 不在 main → `git checkout main`；如有冲突 → 处理冲突后重新跑 Step 1.1。

- [ ] **Step 1.3: 创建本地备份 tag**

```bash
git tag backup-before-upstream-2026-05-23
git tag -l backup-before-upstream-2026-05-23
```

Expected: 第二条命令输出 `backup-before-upstream-2026-05-23`。
Fail rollback: tag 已存在（重跑场景） → `git tag -d backup-before-upstream-2026-05-23 && git tag backup-before-upstream-2026-05-23`。

- [ ] **Step 1.4: 记录受保护标识基线计数**

```bash
git grep -c 'QuantumNous' | awk -F: '{s+=$2} END {print s}' > /tmp/protected_baseline.txt
cat /tmp/protected_baseline.txt
```

Expected: 输出整数 ≥ **887**（spec 基线）。
Fail rollback: 输出 < 887 → stop，spec 基线已不准；用实际计数作为新基线，更新 spec 后再继续。

## Task 2: 创建 worktree 并 fetch 上游

**Files:**
- Create: `../new-api-merge-upstream/`（git worktree）
- Create: `merge/upstream-2026-05-23`（git branch）

- [ ] **Step 2.1: 创建 worktree + 新分支**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git worktree add ../new-api-merge-upstream -b merge/upstream-2026-05-23 main
```

Expected: 输出 `Preparing worktree (new branch 'merge/upstream-2026-05-23')` 与 `HEAD is now at <hash>`。
Fail rollback: 路径已存在 → `git worktree remove --force ../new-api-merge-upstream`，再重试。分支已存在 → 改用 `git worktree add ../new-api-merge-upstream merge/upstream-2026-05-23`（去掉 `-b`）并核对分支位于 main HEAD。

- [ ] **Step 2.2: 切入 worktree 并核对状态**

```bash
cd ../new-api-merge-upstream
git rev-parse --abbrev-ref HEAD
git status --porcelain
```

Expected: 第一条输出 `merge/upstream-2026-05-23`；第二条空输出。
Fail rollback: 分支错误 → `git checkout merge/upstream-2026-05-23`。

- [ ] **Step 2.3: fetch 上游**

```bash
git fetch upstream --tags
git rev-parse --short upstream/main
git log --oneline upstream/main -1
```

Expected: 输出上游 HEAD 短 hash 与 commit 标题。把短 hash 记到笔记里（后面 commit message + PR 标题要用），变量名 `UPSTREAM_SHORT_HASH`。
Fail rollback: fetch 失败（网络） → 重试一次；仍失败 → 检查 `git remote -v` 中 upstream 是否为 `https://github.com/QuantumNous/new-api.git`。

- [ ] **Step 2.4: 核对 merge_base 与 commit 数**

```bash
MB=$(git merge-base HEAD upstream/main)
echo "merge_base=$MB"
echo "upstream_ahead=$(git rev-list --count $MB..upstream/main)"
```

Expected: `merge_base=415d21d07100fbf767255cecde6e5c48752daa35`；`upstream_ahead` ≥ 62（如上游又前进则更多）。
Fail rollback: `merge_base` 不一致 → 上游或本地历史已变；stop，重新跑 dry-run 评估冲突分布是否变化。

## Task 3: 启动合并

**Files:** 无（产生未 commit 的 merge state + 冲突标记）

- [ ] **Step 3.1: 执行 merge（不立即 commit）**

```bash
cd ../new-api-merge-upstream
git merge --no-ff --no-commit upstream/main 2>&1 | tee /tmp/merge_log.txt
```

Expected: 输出末尾包含 `Automatic merge failed; fix conflicts and then commit the result.`。
Fail rollback:
- 输出 `Already up to date.` → 上游与本地已同步，无需合并；`git merge --abort`（如有），结束流程。
- 出现 `error: your local changes would be overwritten` → 工作区不干净，回 Task 1.1 处理后重试。
- 其他错误 → `git merge --abort`，stop 排查。

- [ ] **Step 3.2: 列出冲突文件**

```bash
git diff --name-only --diff-filter=U > /tmp/conflicts.txt
wc -l /tmp/conflicts.txt
cat /tmp/conflicts.txt
```

Expected: 19 行（spec 基线）。如行数差 ±2，可继续；差异较大（>5）→ stop 评估上游是否大改，可能需要重写处理策略。
Fail rollback: 冲突文件清单与预期严重偏离 → `git merge --abort` 退回，重新跑 dry-run 评估。

- [ ] **Step 3.3: 按桶分类冲突文件**

```bash
echo "--- 桶 1 i18n JSON ---"
grep -E 'i18n/locales/.*\.json$' /tmp/conflicts.txt | tee /tmp/bucket1.txt
echo "--- 桶 2 构建配置 ---"
grep -E '^(makefile|\.dockerignore)$' /tmp/conflicts.txt | tee /tmp/bucket2.txt
echo "--- 桶 3 Go ---"
grep -E '\.go$' /tmp/conflicts.txt | tee /tmp/bucket3.txt
echo "--- 桶 4 前端 ---"
grep -E '\.(ts|tsx|js|jsx)$' /tmp/conflicts.txt | tee /tmp/bucket4.txt
echo "--- 未分类 ---"
grep -vE 'i18n/locales/.*\.json$|^(makefile|\.dockerignore)$|\.go$|\.(ts|tsx|js|jsx)$' /tmp/conflicts.txt
```

Expected:
- 桶 1：15 行
- 桶 2：2 行（`makefile`、`.dockerignore`）
- 桶 3：1 行（`model/task_cas_test.go`）
- 桶 4：1 行（`web/default/src/features/keys/lib/api-key-form.ts`）
- 未分类：空

Fail rollback: 出现未分类文件 → stop，用人工方式补充对应桶或新增独立处理。

## Task 4: 解冲突桶 1 — i18n JSON deep-merge

**Files:**
- Create (临时，工作分支不入 main): `scripts/merge-i18n-json.mjs`
- Modify: 15 个 i18n JSON 文件（清单见 `/tmp/bucket1.txt`）

- [ ] **Step 4.1: 写 i18n deep-merge 脚本**

Create `scripts/merge-i18n-json.mjs`：

```javascript
#!/usr/bin/env node
// 三方 deep-merge 解决 i18n JSON 冲突。
// 用法：node scripts/merge-i18n-json.mjs <file1> [<file2> ...]
// 不传参时从 `git diff --name-only --diff-filter=U` 过滤 .json 文件。
import { execFileSync } from 'node:child_process';
import { writeFileSync } from 'node:fs';

function gitShow(stage, path) {
  try {
    return execFileSync('git', ['show', `:${stage}:${path}`], { encoding: 'utf8' });
  } catch {
    return null;
  }
}

function parse(s) { return s == null ? null : JSON.parse(s); }

function isPlainObj(v) {
  return v !== null && typeof v === 'object' && !Array.isArray(v);
}

// ours 优先；键集取并集；值为对象时递归。
function deepMerge(ours, theirs) {
  if (!isPlainObj(ours) || !isPlainObj(theirs)) return ours ?? theirs;
  const out = { ...ours };
  for (const [k, tv] of Object.entries(theirs)) {
    if (!(k in out)) { out[k] = tv; continue; }
    out[k] = isPlainObj(out[k]) && isPlainObj(tv) ? deepMerge(out[k], tv) : out[k];
  }
  return out;
}

function diffKeys(a, b, prefix = '') {
  const out = [];
  if (!isPlainObj(a) || !isPlainObj(b)) return out;
  for (const k of Object.keys(b)) {
    const path = prefix ? `${prefix}.${k}` : k;
    if (!(k in a)) out.push(path);
    else if (isPlainObj(a[k]) && isPlainObj(b[k])) out.push(...diffKeys(a[k], b[k], path));
  }
  return out;
}

function listFromArgs() {
  if (process.argv.length > 2) return process.argv.slice(2);
  const out = execFileSync('git', ['diff', '--name-only', '--diff-filter=U'], { encoding: 'utf8' });
  return out.split('\n').filter(p => p.endsWith('.json'));
}

const files = listFromArgs();
let ok = 0, fail = 0;
for (const file of files) {
  try {
    const ours = parse(gitShow(2, file));
    const theirs = parse(gitShow(3, file));
    if (ours == null && theirs == null) throw new Error('both stages empty');
    const merged = deepMerge(ours ?? {}, theirs ?? {});
    const onlyTheirs = diffKeys(ours ?? {}, theirs ?? {});
    const onlyOurs = diffKeys(theirs ?? {}, ours ?? {});
    writeFileSync(file, JSON.stringify(merged, null, 2) + '\n');
    execFileSync('git', ['add', file]);
    console.log(`[OK] ${file}  (+theirs:${onlyTheirs.length}, +ours:${onlyOurs.length})`);
    if (onlyTheirs.length) console.log(`     theirs-new: ${onlyTheirs.slice(0, 5).join(', ')}${onlyTheirs.length > 5 ? '...' : ''}`);
    if (onlyOurs.length) console.log(`     ours-only:  ${onlyOurs.slice(0, 5).join(', ')}${onlyOurs.length > 5 ? '...' : ''}`);
    ok++;
  } catch (e) {
    console.error(`[FAIL] ${file}: ${e.message}`);
    fail++;
  }
}
console.log(`\nSummary: ok=${ok} fail=${fail}`);
process.exit(fail ? 1 : 0);
```

Expected: 文件创建成功。
Fail rollback: 写入失败 → 检查目录权限。

- [ ] **Step 4.2: 跑脚本处理 15 个 i18n 冲突**

```bash
cd ../new-api-merge-upstream
node scripts/merge-i18n-json.mjs $(cat /tmp/bucket1.txt | tr '\n' ' ')
```

Expected: `Summary: ok=15 fail=0`。每行 `[OK]` 输出 ours/theirs 新增键统计供肉眼核对。
Fail rollback: 任意 `[FAIL]` → 看错误信息；JSON 解析失败 → 用 `git show :2:<path>` 与 `git show :3:<path>` 看是否含冲突标记的非 JSON 残留；脚本逻辑有 bug → 修脚本重跑。

- [ ] **Step 4.3: 校验 i18n 冲突已清空**

```bash
git diff --name-only --diff-filter=U | grep -E 'i18n/locales/.*\.json$' | wc -l
```

Expected: `0`。
Fail rollback: 非 0 → 漏处理的文件 → 手动 `node scripts/merge-i18n-json.mjs <path>` 补处理。

- [ ] **Step 4.4: 跑 i18n:sync 校验前端键完整性**

```bash
cd web/default
bun install --silent
bun run i18n:sync 2>&1 | tee /tmp/i18n_sync.log
```

Expected: 退出码 0，无 `error` / `Error` 行。`_reports/*.untranslated.json` 可能被 sync 重写覆盖，属预期。
Fail rollback: 报错 → 查 `/tmp/i18n_sync.log`；常见是某个 key 类型不一致（string vs object）→ 在对应 locale 文件里手动调整为 ours 的形态。

- [ ] **Step 4.5: 把 sync 重写后的 `_reports/*.untranslated.json` 重新 add**

```bash
cd ../new-api-merge-upstream
git status --porcelain web/default/src/i18n/locales/_reports/
git add web/default/src/i18n/locales/_reports/
```

Expected: status 显示 modified 文件被收入暂存。
Fail rollback: 无变化 → 跳过本步。

## Task 5: 解冲突桶 2 — 构建配置

**Files:**
- Modify: `makefile`
- Modify: `.dockerignore`

- [ ] **Step 5.1: 处理 `.dockerignore`（行级取并集）**

```bash
cd ../new-api-merge-upstream
git show :2:.dockerignore > /tmp/di_ours.txt
git show :3:.dockerignore > /tmp/di_theirs.txt
# 行级 union，去重，保持出现顺序：先 ours 全部，再 theirs 中 ours 没有的
awk 'NR==FNR{seen[$0]=1; print; next} !seen[$0]{print; seen[$0]=1}' /tmp/di_ours.txt /tmp/di_theirs.txt > .dockerignore
git diff --no-index /tmp/di_ours.txt .dockerignore | head -40
git add .dockerignore
```

Expected: `.dockerignore` 包含 ours 全部行 + theirs 新增行；diff 显示仅有追加无删除。
Fail rollback: 误删 ours 行 → 用 `git checkout --ours .dockerignore` 重置后重做。

- [ ] **Step 5.2: 处理 `makefile`（人工 review）**

```bash
git show :1:makefile > /tmp/mk_base.txt
git show :2:makefile > /tmp/mk_ours.txt
git show :3:makefile > /tmp/mk_theirs.txt
diff /tmp/mk_base.txt /tmp/mk_ours.txt > /tmp/mk_ours.diff || true
diff /tmp/mk_base.txt /tmp/mk_theirs.txt > /tmp/mk_theirs.diff || true
echo "--- ours 改动 ---"
cat /tmp/mk_ours.diff
echo "--- theirs 改动 ---"
cat /tmp/mk_theirs.diff
```

Expected: 两份 diff 输出。看：
- 如果 ours 与 theirs 修改不同 target → 都保留，编辑 `makefile` 同时纳入双方改动。
- 如果 ours 与 theirs 改同一 target → 命名一致按上游为准（构建工具属基础设施）；命名冲突 stop 询问。

操作：直接编辑 `makefile`（用 Edit 工具），把 ours/theirs 双方改动都合并进来，然后：

```bash
git add makefile
git diff --cached makefile | head -60
```

Expected: cached diff 反映合并后的最终 makefile。
Fail rollback: 改坏了 → `git checkout --ours makefile` 重置后重做。

- [ ] **Step 5.3: 校验桶 2 已清空**

```bash
git diff --name-only --diff-filter=U | grep -E '^(makefile|\.dockerignore)$' | wc -l
```

Expected: `0`。
Fail rollback: 非 0 → 检查未 add 的文件，`git add` 之。

## Task 6: 解冲突桶 3 — Go 测试文件

**Files:**
- Modify: `model/task_cas_test.go`

- [ ] **Step 6.1: 准备三方版本**

```bash
cd ../new-api-merge-upstream
git show :1:model/task_cas_test.go > /tmp/cas_base.go
git show :2:model/task_cas_test.go > /tmp/cas_ours.go
git show :3:model/task_cas_test.go > /tmp/cas_theirs.go
diff /tmp/cas_base.go /tmp/cas_ours.go > /tmp/cas_ours.diff || true
diff /tmp/cas_base.go /tmp/cas_theirs.go > /tmp/cas_theirs.diff || true
wc -l /tmp/cas_*.diff
```

Expected: 看到 ours/theirs 各自相对 base 的 diff 行数。
Fail rollback: 三方版本之一为空（删除 vs 修改）→ stop，依据上游意图与 ours 决定保留哪边。

- [ ] **Step 6.2: 人工合并测试用例（取并集）**

打开 `model/task_cas_test.go`（用 Read + Edit）。规则：

1. 找出冲突标记 `<<<<<<<` / `=======` / `>>>>>>>` 块。
2. 对每个 hunk：
   - 若 ours 与 theirs 各自新增不同测试函数 → 两个都保留。
   - 若 ours 与 theirs 修改同一测试函数：以 ours 为主体，把 theirs 新增的断言/case 增量补回（不要删除 ours 已有断言）。
   - 若仅 import 段冲突 → 取并集，去重。
3. 确保文件末尾 import 块、函数定义无语法错误。

操作完成后：

```bash
# 用 gofmt 校验语法
gofmt -l model/task_cas_test.go
```

Expected: 无输出（gofmt 不报告需要格式化）。
Fail rollback: gofmt 报错 → 看错误位置修语法；遗留冲突标记 → 删除标记并 gofmt 重跑。

- [ ] **Step 6.3: 校验语法 & add**

```bash
go vet ./model/...
git add model/task_cas_test.go
git diff --name-only --diff-filter=U | grep -E '\.go$' | wc -l
```

Expected: `go vet` 通过；最后一条命令输出 `0`。
Fail rollback: vet 失败 → 看输出修文件；仍冲突 → 重跑 Step 6.2 的 hunk 检查。

## Task 7: 解冲突桶 4 — 前端 form schema

**Files:**
- Modify: `web/default/src/features/keys/lib/api-key-form.ts`

- [ ] **Step 7.1: 准备三方版本**

```bash
cd ../new-api-merge-upstream
git show :1:web/default/src/features/keys/lib/api-key-form.ts > /tmp/akf_base.ts
git show :2:web/default/src/features/keys/lib/api-key-form.ts > /tmp/akf_ours.ts
git show :3:web/default/src/features/keys/lib/api-key-form.ts > /tmp/akf_theirs.ts
diff /tmp/akf_base.ts /tmp/akf_ours.ts > /tmp/akf_ours.diff || true
diff /tmp/akf_base.ts /tmp/akf_theirs.ts > /tmp/akf_theirs.diff || true
wc -l /tmp/akf_*.diff
```

Expected: 看到 ours/theirs 各自相对 base 的 diff。
Fail rollback: 三方版本异常 → stop 评估。

- [ ] **Step 7.2: 人工合并字段（取并集）**

打开 `web/default/src/features/keys/lib/api-key-form.ts`。规则：

1. 找出冲突标记块。
2. 对每个 hunk：
   - **schema 字段**：字段集取并集，每个字段保留各自的类型/默认值/校验。
   - **TypeScript type/interface**：字段集取并集；同名字段类型不同时 ours 优先（按设计 spec 的桶 4 决议）。
   - **import**：取并集去重。
   - **default value object**：键集取并集。
3. 确保删除所有冲突标记。

操作完成后：

```bash
# 用 prettier 校验语法（如配置）
cd web/default
bun x tsc --noEmit -p tsconfig.json 2>&1 | tee /tmp/tsc.log | head -40
```

Expected: tsc 不报针对该文件的类型错误；其他文件可能有合并副作用（在 Task 8 build 时统一暴露）。
Fail rollback: tsc 报本文件类型错误 → 看错误信息修；常见是字段类型并集时遗漏 union 写法。

- [ ] **Step 7.3: 校验冲突清空**

```bash
cd ../new-api-merge-upstream
git add web/default/src/features/keys/lib/api-key-form.ts
git diff --name-only --diff-filter=U | wc -l
```

Expected: 输出 `0`（所有 19 个冲突文件已处理完毕）。
Fail rollback: 非 0 → 列出剩余冲突文件 `git diff --name-only --diff-filter=U`，按文件类型回到对应 Task 4-7 处理。

## Task 8: 受保护标识守门

**Files:** 无（只读校验）

- [ ] **Step 8.1: 重新计数**

```bash
cd ../new-api-merge-upstream
NEW=$(git grep -c 'QuantumNous' | awk -F: '{s+=$2} END {print s}')
BASE=$(cat /tmp/protected_baseline.txt)
echo "baseline=$BASE  new=$NEW  delta=$((NEW - BASE))"
```

Expected: `delta` ≥ 0（新计数不小于基线 887）。
Fail rollback: `delta` < 0 → 有受保护标识丢失，stop。

- [ ] **Step 8.2: 若计数减少，定位丢失文件**

仅在 Step 8.1 失败时执行：

```bash
git grep -l 'QuantumNous' | sort > /tmp/protected_after.txt
git show main -- $(git diff --name-only main HEAD) | grep -l 'QuantumNous' || true
# 用上次 main 的 grep 结果做对照
git stash
git checkout main
git grep -l 'QuantumNous' | sort > /tmp/protected_main.txt
git checkout merge/upstream-2026-05-23
git stash pop 2>/dev/null || true
diff /tmp/protected_main.txt /tmp/protected_after.txt
```

Expected: 看到哪些文件原本含 `QuantumNous` 但合并后不再含。逐个排查，把品牌/版权/metadata 找回来再 `git add`。
Fail rollback: 修复后回到 Step 8.1 重新校验；不通过不得进入 Task 9。

## Task 9: 最小档构建验证

**Files:** 无（只读验证 + 可能的修复）

- [ ] **Step 9.1: Go 编译**

```bash
cd ../new-api-merge-upstream
go build ./... 2>&1 | tee /tmp/go_build.log
echo "exit=$?"
```

Expected: 退出码 0，无错误行。
Fail rollback: 构建错误 → 看 `/tmp/go_build.log`；常见原因：
- 上游引入新 import → 已含在合入文件，应自动可用；如 missing package：`go mod tidy` 后重试。
- 上游重命名 API 而本地还在用旧 API → 用 `git log upstream/main -- <file>` 找上游意图，按上游接口调整本地调用方。
- 上游引入了用 `encoding/json` 的代码 → 改回 `common.*`（CLAUDE.md Rule 1）。
- 在 model 路径出现 PG-only 写法 → 用 `commonGroupCol`/`commonKeyCol` 等抽象（CLAUDE.md Rule 2）。

- [ ] **Step 9.2: Go vet**

```bash
go vet ./... 2>&1 | tee /tmp/go_vet.log
echo "exit=$?"
```

Expected: 退出码 0。
Fail rollback: vet 报错 → 按提示修；常见是新增 struct tag 拼写、Printf 参数不匹配。

- [ ] **Step 9.3: 前端 default 构建**

```bash
cd web/default
bun install 2>&1 | tail -10
bun run build 2>&1 | tee /tmp/web_default_build.log
echo "exit=$?"
ls -la dist | head -10
```

Expected: build 退出码 0；`dist/` 目录有产物（`index.html` 等）。
Fail rollback: build 失败 → 看 `/tmp/web_default_build.log`；常见：
- i18n key 残留冲突标记 → grep `<<<<<<<` 检查。
- TypeScript 类型错误 → 多半在 Task 7 改的 form 文件，回头补类型 union。
- 依赖锁文件冲突 → `rm bun.lock && bun install` 重新解析。

- [ ] **Step 9.4: 前端 classic 构建**

```bash
cd ../classic
bun install 2>&1 | tail -10
bun run build 2>&1 | tee /tmp/web_classic_build.log
echo "exit=$?"
ls -la dist | head -10
```

Expected: build 退出码 0；`dist/` 目录有产物。
Fail rollback: 同 Step 9.3。

- [ ] **Step 9.5: 汇总验证结果**

```bash
cd ../../
echo "=== Verification Summary ==="
echo "go build: $(grep -q error /tmp/go_build.log 2>/dev/null && echo FAIL || echo PASS)"
echo "go vet:   $(test -s /tmp/go_vet.log && echo FAIL || echo PASS)"
echo "web/default build: $(grep -qE '^error|✘' /tmp/web_default_build.log 2>/dev/null && echo FAIL || echo PASS)"
echo "web/classic build: $(grep -qE '^error|✘' /tmp/web_classic_build.log 2>/dev/null && echo FAIL || echo PASS)"
```

Expected: 4 项全 PASS。把这段输出留到 PR 正文。
Fail rollback: 任一 FAIL → 回对应 Step 排查；不通过不得进入 Task 10。

## Task 10: 完成 merge commit

**Files:** 无（产生 1 个 merge commit）

- [ ] **Step 10.1: 二次确认无未暂存改动**

```bash
cd ../new-api-merge-upstream
git status --short
```

Expected: 所有改动已暂存（前缀 `M ` 而非 ` M`），无 `UU`/`AA` 等冲突标记。
Fail rollback: 有未 add 文件 → `git add -A`（在 worktree 内安全，工作分支已隔离）。

- [ ] **Step 10.2: 准备 commit message**

```bash
UPSTREAM_SHORT_HASH=$(git rev-parse --short upstream/main)
COMMITS=$(git log --oneline $(git merge-base HEAD upstream/main)..upstream/main | wc -l | tr -d ' ')
echo "UPSTREAM_SHORT_HASH=$UPSTREAM_SHORT_HASH"
echo "COMMITS=$COMMITS"
git log --oneline $(git merge-base HEAD upstream/main)..upstream/main | head -10
```

Expected: 输出短 hash 与上游 commit 数；预览前 10 个 commit 标题用以撰写 ONE_LINE_SUMMARY。
Fail rollback: 无。

- [ ] **Step 10.3: 撰写 ONE_LINE_SUMMARY**

Review 上一步输出的 commit 列表，写一句话总结上游变化主题（例如 "新增 X channel 适配 + Y bug 修复 + i18n 键扩展"）。

- [ ] **Step 10.4: 提交 merge commit**

```bash
# 把 ONE_LINE_SUMMARY 替换为上一步写的总结
ONE_LINE_SUMMARY="新增 X channel + Y 修复 + 其他"
git commit -m "merge: 合并 upstream/main (${UPSTREAM_SHORT_HASH}) — ${ONE_LINE_SUMMARY}

合并范围: ${COMMITS} commits from QuantumNous/new-api
冲突处理: 19 文件，分 4 桶（i18n 脚本 deep-merge / 构建配置 / Go 测试 / 前端 form）
受保护标识: QuantumNous 引用计数 ≥ baseline
验证: go build/vet + 双前端 bun run build 全 PASS

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
git log --oneline -1
```

Expected: 显示新 commit hash + 上一行 merge commit 标题。
Fail rollback: commit 失败（pre-commit hook 报错）→ 看 hook 输出修；hook 不可绕过（按 git_safety 规则不用 `--no-verify`）。

## Task 11: 推远端 + 开 cnb PR

**Files:** 无（远程推送 + PR 创建）

- [ ] **Step 11.1: 推分支到 origin（cnb.cool）**

```bash
cd ../new-api-merge-upstream
git push -u origin merge/upstream-2026-05-23 2>&1 | tail -10
```

Expected: 输出 `* [new branch]` 或 `Branch ... set up to track ...`。
Fail rollback: push 失败（鉴权）→ 检查 cnb token；网络失败 → 重试。

- [ ] **Step 11.2: 准备 PR context**

调用 `aib:git-cnb-pr context` 子命令拉取 commits / diff stat / 文件清单：

```bash
# git-cnb-pr 子命令名以技能实际接口为准；下面是预期形态
git-cnb-pr context --base main --head merge/upstream-2026-05-23 > /tmp/pr_context.json
head -40 /tmp/pr_context.json
```

Expected: 输出 JSON 含 commits/files/diff_stat。
Fail rollback: 命令不存在 → 改为手工拼装：`git log --oneline main..HEAD` + `git diff --stat main..HEAD`。

- [ ] **Step 11.3: 撰写 PR 标题与正文**

PR 标题：

```
merge: 合并 upstream/main（62 commits, base 415d21d → HEAD <UPSTREAM_SHORT_HASH>）
```

PR 正文（写入 `/tmp/pr_body.md`）：

```markdown
## 合并范围

上游 `merge_base..upstream/main` 共 62 commit，自 `415d21d07100` 起。

主要变化（commit 标题摘要）：
<粘贴 git log --oneline 前 30 行>

## 冲突处理（19 文件，4 桶）

| 桶 | 文件数 | 处理方式 |
|---|---|---|
| i18n JSON | 15 | scripts/merge-i18n-json.mjs 三方 deep-merge（ours 优先，键集并集）+ bun run i18n:sync |
| 构建配置 | 2 | makefile 人工 review；.dockerignore 行级取并集 |
| Go 测试 | 1 | model/task_cas_test.go 人工合并测试用例（取并集） |
| 前端 form | 1 | api-key-form.ts 字段集取并集 |

## 受保护标识守门

- 合并前 baseline: <BASELINE> 处 QuantumNous
- 合并后:        <NEW>      处 QuantumNous
- delta:          <DELTA>（≥ 0）

## 验证（最小档）

| 项 | 结果 |
|---|---|
| go build ./... | PASS |
| go vet ./...  | PASS |
| web/default `bun run build` | PASS |
| web/classic `bun run build` | PASS |

## 风险提示

- 上游可能引入了未在最小档覆盖的新 channel adapter；合入后建议针对新 channel 跑一次 smoke。
- 未跑测试套件、未三库迁移测试、未 E2E 浏览器验证；如评审认为需要，可升级到完整档再评估。

## 回滚

合入后翻车可执行（**高风险**）：
```bash
git reset --hard backup-before-upstream-2026-05-23
git push --force-with-lease origin main
```
```

Expected: 文件写入完成。
Fail rollback: 无。

- [ ] **Step 11.4: 用 git-cnb-pr 创建 PR（不自动合）**

```bash
git-cnb-pr create \
  --base main \
  --head merge/upstream-2026-05-23 \
  --title "merge: 合并 upstream/main（62 commits, base 415d21d → HEAD ${UPSTREAM_SHORT_HASH}）" \
  --body-file /tmp/pr_body.md \
  --update-existing
```

Expected: 输出 PR 编号与 URL。把 URL 交还给用户。
Fail rollback: 命令失败 → 看错误信息；按 cnb-pr 技能 README 的鉴权回退（netrc / env var）。

- [ ] **Step 11.5: ⚠ 不要自动 merge**

**人工决策点**：PR 创建后停止。把 PR URL 告诉用户，由用户人工评审决定是否合入。**不得在脚本里自动调用 `git-cnb-pr merge`**。

## Task 12: 完成判据 & 后续清理

**Files:** 无

- [ ] **Step 12.1: 核对 DoD**

人工逐项检查：

- [ ] worktree 内 commit 完成（`git log --oneline -1` 显示 merge commit）
- [ ] 4 项最小档验证全 PASS（Step 9.5 输出）
- [ ] `QuantumNous` 引用计数 ≥ baseline 887（Step 8.1 输出）
- [ ] cnb PR 创建成功，URL 已交回用户
- [ ] **未自动合入 main**（main 仍指向 backup tag 同一 commit）

```bash
# 最后一项校验
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git rev-parse main
git rev-parse backup-before-upstream-2026-05-23
```

Expected: 两条 hash 完全相同。
Fail rollback: 不一致 → main 已被改动（不应该），stop 调查。

- [ ] **Step 12.2: 等待用户决策**

告知用户：

> "PR 已开：<URL>。worktree `../new-api-merge-upstream` 保留在原地等你评审。决定合入后再走以下任一路径：
>
> 1. 在 cnb 网页或 `git-cnb-pr merge <N>` 命令合入
> 2. 合入后通知我，我跑 Step 12.3 清理 worktree"

无命令执行；等待用户回复。

- [ ] **Step 12.3: （仅 PR 合入后执行）清理 worktree 与本地分支**

⚠ 用户确认 PR 已合入 main 后才执行：

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git fetch origin
git checkout main
git pull --ff-only origin main
git rev-parse main  # 应已包含合并 commit
git worktree remove ../new-api-merge-upstream
git branch -d merge/upstream-2026-05-23
```

Expected:
- `git pull` ff-only 成功（不创建额外 commit）。
- `worktree remove` 无报错。
- `branch -d` 成功（说明分支已合入 main）。

Fail rollback:
- `pull --ff-only` 失败 → main 与 origin 历史分叉，stop 调查。
- `branch -d` 失败（unmerged）→ 说明 PR 未真正合入；保留分支等用户重新决策。

- [ ] **Step 12.4: （可选）保留 backup tag 一段时间**

`backup-before-upstream-2026-05-23` 是合入翻车后的兜底锚点，**不要立即删除**。建议合入 7 天后无回归再清理：

```bash
git tag -d backup-before-upstream-2026-05-23
```

Expected: 未来执行；当前不操作。

## 全局回滚速查

| 阶段 | 命令 | 影响 |
|---|---|---|
| 任一桶冲突解决中放弃 | 在 worktree 内 `git merge --abort` | 工作分支恢复到合并前；main 未动 |
| 验证失败放弃 | 在 worktree 内 `git reset --hard main`（如已 commit）或 `git merge --abort`（未 commit） | 同上 |
| worktree 整体丢弃 | `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && git worktree remove --force ../new-api-merge-upstream && git branch -D merge/upstream-2026-05-23` | 删除工作分支与 worktree；main 未动 |
| PR 已合入 main 后翻车（**高风险**） | `git reset --hard backup-before-upstream-2026-05-23 && git push --force-with-lease origin main` | 强制推回 main；执行前必须当面确认 |

## 总览：12 个 Task

| # | Task | 关键命令 | 通过判据 |
|---|---|---|---|
| 1 | 预备份与环境核对 | `git tag backup-before-upstream-2026-05-23` | tag 存在；baseline 计数 ≥ 887 |
| 2 | 创建 worktree + fetch | `git worktree add ../new-api-merge-upstream -b merge/upstream-2026-05-23 main`；`git fetch upstream` | 进入 worktree；merge_base = `415d21d07100` |
| 3 | 启动合并 | `git merge --no-ff --no-commit upstream/main` | 19 文件冲突，分桶后未分类为空 |
| 4 | 桶 1: i18n 脚本 | `node scripts/merge-i18n-json.mjs ...` + `bun run i18n:sync` | 15 文件 ok；i18n:sync 无错 |
| 5 | 桶 2: 构建配置 | 行级 union + 人工合 makefile | 2 文件冲突清空 |
| 6 | 桶 3: Go 测试 | 人工取并集 + gofmt + go vet | 1 文件冲突清空；vet 通过 |
| 7 | 桶 4: 前端 form | 人工字段并集 + tsc 校验 | 1 文件冲突清空；tsc 通过 |
| 8 | 受保护标识守门 | `git grep -c 'QuantumNous'` | delta ≥ 0 |
| 9 | 最小档验证 | `go build`/`go vet` + 双前端 `bun run build` | 4 项全 PASS |
| 10 | 完成 merge commit | `git commit -m "merge: ..."` | merge commit 落地 |
| 11 | 推 + 开 cnb PR | `git push -u origin ...` + `git-cnb-pr create` | PR 创建成功，URL 交回 |
| 12 | DoD & 清理 | 校验 main 未动；用户决策合入；合入后清理 | main = backup tag；用户回复后执行 12.3 |

## 自查清单

- ✅ Spec 第 4 节 4 桶冲突处理 → 由 Task 4/5/6/7 实现
- ✅ Spec 第 5 节 9 步执行 → 由 Task 1-11 覆盖（受保护标识守门拆出 Task 8 单独承担）
- ✅ Spec 第 6 节最小档验证 → Task 9 实现
- ✅ Spec 第 7 节回滚预案 → "全局回滚速查"段落
- ✅ Spec 第 8 节 DoD → Task 12.1 逐项校验
- ✅ 受保护标识基线（887）→ Task 1.4 与 Task 8.1
- ✅ merge_base 校验 → Task 2.4
- ✅ commit message 占位符（UPSTREAM_SHORT_HASH / ONE_LINE_SUMMARY）→ Task 10.2/10.3 明确执行时填入
- ✅ PR 不自动合 → Task 11.5 明示

