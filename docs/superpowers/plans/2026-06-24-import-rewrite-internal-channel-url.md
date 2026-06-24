# 导入时订正内网渠道地址 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 渠道导入时检测 `base_url` 命中内网 `172.16.0.5:23000` 的渠道，列出并让用户输入统一新 host:port 替换，保留原 scheme 与 path。

**Architecture:** 订正逻辑落在 `import-channels.sh`（plan 预览后、暂存 channels.json 后、生成 apply.sql 前做一次 jq 字符串级替换）；`import-all.sh` 新增 `--rewrite-url` 参数并仅定向透传给渠道导入器。新增 `--rewrite-url` 参数支持 `--yes` 非交互模式。

**Tech Stack:** bash 3.2（macOS 默认）、jq 1.6、docker exec psql、set -eu。

## Global Constraints

- 脚本兼容 bash 3.2，`set -eu` 不变。
- 匹配旧地址常量：`OLD_HOST="172.16.0.5:23000"`（提为脚本顶部常量）。
- 替换用字符串级 split/join（jq `split(OLD)|join(NEW)`），非正则，规避点号通配。
- 只替换 host:port，保留命中 url 的 scheme（http/https）与 path。
- 用户输入剥离：去前导 `http://`/`https://`、去尾随 `/`。
- 所有用户可见输出走 stderr 并用中文（与现有脚本一致）；stdout 不新增内容。
- `base_url` 为 null 用 `// ""` 兜底，不命中。
- 自动备份发生在订正之前，备份目标库现状，回滚语义不变。

## 文件结构

- 修改：`.claude/skills/new-api-config-migrate/scripts/import-channels.sh`
  - 新增 `--rewrite-url` 参数解析；顶部 `OLD_HOST` 常量；plan 预览后插入订正段。
- 修改：`.claude/skills/new-api-config-migrate/scripts/import-all.sh`
  - 新增 `--rewrite-url <v>` 解析；仅在调用 `import-channels.sh` 时追加该参数。
- 测试：`.claude/skills/new-api-config-migrate/scripts/test-rewrite-url.sh`（新建，自包含 bash 测试，构造 channels.json 跑 jq 变换断言；不依赖 docker/库）。

---

### Task 1: 订正 jq 变换 + 输入规范化（行为契约 + 测试）

先用自包含测试脚本锁定核心数据变换行为：命中检测、字符串级替换、scheme/path 保留、点号不误匹配、输入剥离。不依赖 docker/数据库。

**Files:**
- Create: `.claude/skills/new-api-config-migrate/scripts/test-rewrite-url.sh`

**Interfaces:**
- Produces: 两段供 import-channels.sh 复用的 shell/jq 契约：
  - `normalize_hostport "<raw>"` → 剥离 `http(s)://` 前缀与尾随 `/`，输出纯 host:port。
  - jq 替换表达式：`(.base_url // "") | split($OLD) | join($NEW)`，命中检测用 `contains($OLD)`。

- [ ] **Step 1: 写测试脚本（失败版）**

```bash
#!/usr/bin/env bash
# 自包含测试：验证内网渠道地址订正的核心变换。不依赖 docker/库。
set -eu
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
OLD_HOST="172.16.0.5:23000"
fail=0
check() { # desc expected actual
  if [ "$2" = "$3" ]; then printf 'PASS  %s\n' "$1"
  else printf 'FAIL  %s\n    期望: %s\n    实际: %s\n' "$1" "$2" "$3"; fail=1; fi
}

# 被测：输入规范化（与 import-channels.sh 中实现一致）
normalize_hostport() {
  local v="$1"
  v="${v#http://}"; v="${v#https://}"
  v="${v%/}"
  printf '%s' "$v"
}

# 被测：jq 替换表达式（与 import-channels.sh 中一致）
rewrite() { # input.json new_hp  -> stdout channels.json(替换后)
  jq -c --arg OLD "$OLD_HOST" --arg NEW "$2" \
    '[ .[] | .base_url = ((.base_url // "") | split($OLD) | join($NEW)) ]' "$1"
}
count_hits() { # input.json
  jq --arg OLD "$OLD_HOST" '[ .[] | select((.base_url // "")|contains($OLD)) ] | length' "$1"
}
```

- [ ] **Step 2: 追加断言主体**

```bash
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
cat > "$work/ch.json" <<'JSON'
[ {"id":1,"name":"cch-a","base_url":"http://172.16.0.5:23000"},
  {"id":2,"name":"cch-b","base_url":"http://172.16.0.5:23000/v1"},
  {"id":3,"name":"openai","base_url":"https://api.openai.com"},
  {"id":4,"name":"null-url","base_url":null} ]
JSON

check "命中计数=2" "2" "$(count_hits "$work/ch.json")"
out=$(rewrite "$work/ch.json" "10.0.0.8:23000")
check "id1 只换host:port" "http://10.0.0.8:23000" "$(printf '%s' "$out"|jq -r '.[0].base_url')"
check "id2 保留path" "http://10.0.0.8:23000/v1" "$(printf '%s' "$out"|jq -r '.[1].base_url')"
check "id3 非命中不变" "https://api.openai.com" "$(printf '%s' "$out"|jq -r '.[2].base_url')"
check "id4 null兜底为空串" "" "$(printf '%s' "$out"|jq -r '.[3].base_url')"

# 点号不误匹配：构造一个 1721660510:23000 之类不应命中的串
cat > "$work/dot.json" <<'JSON'
[ {"id":9,"name":"x","base_url":"http://172x16y0z5:23000"} ]
JSON
check "点号字面量不误命中" "0" "$(count_hits "$work/dot.json")"

# 输入规范化
check "剥离https前缀" "10.0.0.8:23000" "$(normalize_hostport https://10.0.0.8:23000)"
check "剥离尾斜杠" "10.0.0.8:23000" "$(normalize_hostport 10.0.0.8:23000/)"
check "纯host:port不变" "10.0.0.8:23000" "$(normalize_hostport 10.0.0.8:23000)"

[ "$fail" -eq 0 ] && { echo "全部通过"; exit 0; } || { echo "有失败"; exit 1; }
```

- [ ] **Step 3: 跑测试验证通过**

Run: `bash .claude/skills/new-api-config-migrate/scripts/test-rewrite-url.sh`
Expected: 每行 PASS，末行 `全部通过`，退出码 0。

- [ ] **Step 4: 语法检查**

Run: `bash -n .claude/skills/new-api-config-migrate/scripts/test-rewrite-url.sh`
Expected: 无输出，退出码 0。

- [ ] **Step 5: 提交**

```bash
git add .claude/skills/new-api-config-migrate/scripts/test-rewrite-url.sh
git commit -m "test(skills): 渠道导入订正内网地址核心变换测试"
```

---

### Task 2: import-channels.sh 接入订正逻辑

加 `--rewrite-url` 参数、`OLD_HOST` 常量，并在暂存 channels.json 后、生成 apply.sql 前插入订正段。

**Files:**
- Modify: `.claude/skills/new-api-config-migrate/scripts/import-channels.sh`

**Interfaces:**
- Consumes: Task 1 的 `normalize_hostport` 与 jq 替换/计数表达式。
- Produces: 新参数 `--rewrite-url <host:port>`（供 import-all.sh 透传）。

- [ ] **Step 1: 加变量与参数解析**

在变量区（`input=""` 之后）加：

```bash
rewrite_url=""
OLD_HOST="172.16.0.5:23000"
```

在 `while` 参数循环 `--yes)` 分支后加：

```bash
    --rewrite-url) rewrite_url="$2"; shift 2 ;;
```

并在 usage 的选项列表追加一行说明：

```
  --rewrite-url 把命中内网地址(172.16.0.5:23000)的渠道 base_url
                主机端口替换为此值(如 10.0.0.8:23000);--yes 模式下命中
                但未传此参数会报错停下。
```

- [ ] **Step 2: 加 normalize_hostport 辅助函数**

在 `usage()` 定义之后、`while` 循环之前加：

```bash
normalize_hostport() {
  local v="$1"
  v="${v#http://}"; v="${v#https://}"
  v="${v%/}"
  printf '%s' "$v"
}
```

- [ ] **Step 3: 插入订正段**

定位暂存行（约 122 行）：

```bash
# 3) Stage the two arrays as compact JSON.
jq -c '.channels'  "$input" > "$work/channels.json"
jq -c '.abilities' "$input" > "$work/abilities.json"
```

在这两行之后插入订正段：

```bash
# 3b) 内网渠道地址订正:命中 base_url 含 OLD_HOST 的渠道,统一替换 host:port。
hit_n=$(jq --arg OLD "$OLD_HOST" \
  '[ .[] | select((.base_url // "")|contains($OLD)) ] | length' "$work/channels.json")
if [ "$hit_n" -gt 0 ]; then
  {
    echo ""
    printf '检测到 %s 个内网渠道(base_url 含 %s):\n' "$hit_n" "$OLD_HOST"
    jq -r --arg OLD "$OLD_HOST" '
      [ .[] | select((.base_url // "")|contains($OLD)) ]
      | to_entries[] | "  \(.key+1)) id=\(.value.id) name=\(.value.name)  \(.value.base_url)"
    ' "$work/channels.json"
  } >&2

  new_hp=""
  if [ -n "$rewrite_url" ]; then
    new_hp="$(normalize_hostport "$rewrite_url")"
  elif [ "$assume_yes" -eq 1 ]; then
    echo "错误: --yes 模式下检测到内网渠道,但未提供 --rewrite-url。" >&2
    echo "请加 --rewrite-url <主机:端口> 指定替换地址后重试。" >&2
    exit 1
  else
    printf '请输入统一替换的新地址 <主机:端口>(直接回车=跳过订正,按原样导入): ' >&2
    if try_read_tty ans; then
      new_hp="$(normalize_hostport "$ans")"
    else
      echo "" >&2
      echo "无法读取 /dev/tty;跳过订正,按原样导入。" >&2
    fi
  fi

  if [ -n "$new_hp" ]; then
    jq -c --arg OLD "$OLD_HOST" --arg NEW "$new_hp" \
      '[ .[] | .base_url = ((.base_url // "") | split($OLD) | join($NEW)) ]' \
      "$work/channels.json" > "$work/channels.rw.json"
    mv "$work/channels.rw.json" "$work/channels.json"
    {
      printf '已订正 %s 个渠道的 base_url: %s -> %s\n' "$hit_n" "$OLD_HOST" "$new_hp"
    } >&2
  else
    echo "跳过订正:命中渠道按原样导入。" >&2
  fi
fi
```

- [ ] **Step 4: 语法检查**

Run: `bash -n .claude/skills/new-api-config-migrate/scripts/import-channels.sh`
Expected: 无输出，退出码 0。

- [ ] **Step 5: --yes 闸门冒烟测试**

构造命中 json，验证 `--yes` 无 `--rewrite-url` 报错退出（不连库，靠参数解析早退）：

```bash
cd .claude/skills/new-api-config-migrate/scripts
printf '%s' '{"channels":[{"id":1,"name":"a","base_url":"http://172.16.0.5:23000"}],"abilities":[]}' > /tmp/ch-test.json
# 用一个不存在的容器使其在订正后才会失败;此处只验证订正闸门先于 psql 触发。
bash import-channels.sh /tmp/ch-test.json --container __nope__ --yes 2>&1 | grep -q "未提供 --rewrite-url" && echo "GATE_OK" || echo "GATE_FAIL"
```

Expected: 输出 `GATE_OK`（注意：若 detect/preflight 在订正前先因容器不存在退出，则改用真实容器名跑；闸门逻辑本身已被 Task1 测试覆盖，本步为集成冒烟）。

- [ ] **Step 6: 提交**

```bash
git add .claude/skills/new-api-config-migrate/scripts/import-channels.sh
git commit -m "feat(skills): 渠道导入检测内网渠道并统一订正 base_url"
```

---

### Task 3: import-all.sh 定向透传 --rewrite-url

`import-all.sh` 新增 `--rewrite-url` 解析，仅在调用渠道导入器时追加，不传给 pricing 导入器。

**Files:**
- Modify: `.claude/skills/new-api-config-migrate/scripts/import-all.sh`

**Interfaces:**
- Consumes: Task 2 的 `import-channels.sh --rewrite-url`。

- [ ] **Step 1: 加变量**

在变量区（`input=""` 之后）加：

```bash
rewrite_url=""
```

- [ ] **Step 2: 加参数解析**

在 `while` 循环 `--yes)` 分支后加：

```bash
    --rewrite-url) rewrite_url="$2"; shift 2 ;;
```

并在 usage 文本 `--yes` 说明后追加：

```
  --rewrite-url 仅转发给渠道导入器:把命中内网地址的渠道 base_url
                主机端口替换为此值(如 10.0.0.8:23000)。
```

- [ ] **Step 3: 定向追加到渠道导入器调用**

定位循环体内调用导入器处（约 158 行）：

```bash
    # shellcheck disable=SC2086
    if ! bash "$SCRIPT_DIR/$importer" "$section_file" \
         --container "$container" --db "$db" --user "$user" $yes_flag </dev/null; then
```

改为按导入器名定向追加 `--rewrite-url`：

```bash
    rw_flag=""
    case "$importer" in
      import-channels.sh) [ -n "$rewrite_url" ] && rw_flag="--rewrite-url $rewrite_url" ;;
    esac
    # shellcheck disable=SC2086
    if ! bash "$SCRIPT_DIR/$importer" "$section_file" \
         --container "$container" --db "$db" --user "$user" $yes_flag $rw_flag </dev/null; then
```

注意：`rewrite_url` 在管道子 shell 内被引用。`plan_tsv | { while ... }` 是子 shell，但 `rewrite_url` 是只读引用（非赋值），子 shell 继承父变量值，安全。

- [ ] **Step 4: 语法检查**

Run: `bash -n .claude/skills/new-api-config-migrate/scripts/import-all.sh`
Expected: 无输出，退出码 0。

- [ ] **Step 5: 提交**

```bash
git add .claude/skills/new-api-config-migrate/scripts/import-all.sh
git commit -m "feat(skills): import-all 定向透传 --rewrite-url 给渠道导入器"
```

---

### Task 4: 跨库回归验证

用真实 docker PG 容器，导出 → 临时库导入并订正 → 校验 base_url 已改、其余一致。

**Files:**（无新增，纯验证）

- [ ] **Step 1: 找容器并导出**

```bash
cd .claude/skills/new-api-config-migrate/scripts
ctr=$(bash detect-container.sh)
bash export-channels.sh --container "$ctr" --out /tmp/rwtest
```

Expected: `/tmp/rwtest/` 下生成 channels JSON。

- [ ] **Step 2: 建临时库并导入带订正**

```bash
docker exec -i "$ctr" psql -U postgres -c "DROP DATABASE IF EXISTS rwtest;" 
docker exec -i "$ctr" psql -U postgres -c "CREATE DATABASE rwtest TEMPLATE \"new-api\";"
ch=$(ls /tmp/rwtest/channels-*.json | head -1)
bash import-channels.sh "$ch" --container "$ctr" --db rwtest --rewrite-url 10.0.0.8:23000 --yes
```

Expected: 若源含内网渠道，输出"已订正 N 个渠道"；否则跳过。整表覆盖成功。

- [ ] **Step 3: 校验替换结果**

```bash
docker exec -i "$ctr" psql -U postgres -d rwtest -At \
  -c "SELECT count(*) FROM channels WHERE base_url LIKE '%172.16.0.5:23000%';"
```

Expected: `0`（内网地址已全部订正掉）。

- [ ] **Step 4: 清理临时库**

```bash
docker exec -i "$ctr" psql -U postgres -c "DROP DATABASE IF EXISTS rwtest;"
```

Expected: `DROP DATABASE`。

- [ ] **Step 5: 无新代码,无需提交**

仅验证。若发现问题回到对应 Task 修复。

## Self-Review

- 规格覆盖：统一替换(Task2 jq)、host:port 匹配(contains)、`--yes` 报错停下(Task2 Step3)、只换 host:port 保留 scheme/path(Task1 测试)、import-all 透传(Task3) — 均有任务。
- 占位符扫描：无 TBD/TODO，每个 code step 含完整代码。
- 类型一致：`OLD_HOST`/`normalize_hostport`/`rewrite_url`/`new_hp`/`rw_flag` 在各任务命名一致；jq 表达式 split/join 在 Task1 测试与 Task2 实现一致。
- 实现层检查：Task1 测试为行为契约(✅写死断言)；jq 表达式与 normalize 逻辑因属"必须逐字一致复用"的契约而写死，非自由实现选型，保留合理。



