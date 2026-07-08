# PG 用户数据剔除导出/导入脚本 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 新增 `scripts/pg-migrate-exclude-zy.sh`,从 PG 导出剔除 id=39 用户后的数据并 gzip,支持全量/仅日志导出、全量/增量日志导入,四模式均可 dry-run,中文向导式交互。

**Architecture:** 纯 bash + `psql`。导出用 `COPY (SELECT ... WHERE user_id!=39)` 做行级过滤,gzip 打包为单个 `.sql.gz`。导入 `zcat | psql`,全量用 TRUNCATE 重建,增量用 `INSERT ... ON CONFLICT(id) DO NOTHING`。channels/abilities 不导出,导入时按分组清单建占位渠道。

**Tech Stack:** bash (set -euo pipefail)、psql、gzip、docker exec。复用 `scripts/gum-shim.sh` 交互风格(choose/confirm)。

## Global Constraints

- 目标用户:用户名 `sknie@baai.ac.cn`,`id=39`。脚本顶部常量 `EXCLUDE_USER_ID=39`。
- 仅支持 PostgreSQL,不做 MySQL/SQLite。
- 连接支持三后端(`PG_BACKEND`:`docker`/`k3s`/`native`):docker 默认 `docker exec new-api-dev-pg`;k3s `kubectl -n newapi-master exec <pod app=postgres>`;native `psql -h $PG_HOST`。可用环境变量 `PG_CONTAINER/NAMESPACE/POD_SELECTOR/PG_HOST/PG_PORT` 覆盖,未指定后端时向导询问。三后端共用 `PG_USER`(root)/`PG_DB`(new-api)。
- 全程中文输出。`set -euo pipefail`。
- 占位渠道判重用 `WHERE NOT EXISTS`(channels.name 非唯一索引)。
- 分组清单排除 `default`、`VIP1`、`repro`。
- 破坏性操作(TRUNCATE)非 dry-run 时必须二次确认。

## File Structure

- Create: `scripts/pg-migrate-exclude-zy.sh` — 单文件工具,含表清单常量、连接封装、四模式函数、向导主流程。
- 无需新增测试文件(项目无 bash 测试框架)。验证靠 `--dry-run` 输出比对 + 本机 `new-api-dev-pg` 容器实测。

## 验证约定(所有任务通用)

bash 脚本无单元测试框架,每个任务的"测试"= 定义一段可复现的命令 + 预期输出,在本机 `new-api-dev-pg` 容器上跑。每任务结束提交一次。

---

### Task 1: 脚本骨架 + 连接封装 + 依赖检查

**Files:**
- Create: `scripts/pg-migrate-exclude-zy.sh`

**Interfaces:**
- Produces:
  - 常量 `EXCLUDE_USER_ID=39`
  - `psql_exec(sql)` — 执行 SQL 返回结果(`-c`,当前后端)
  - `psql_tuples(sql)` — 执行 SQL 返回纯值(`-tAc`)
  - `pg_stdin(sql)` — 执行需从 stdin 读数据的命令(导入用,`-c` + 管道)
  - `resolve_backend()` — 确定后端并(k3s)解析 pod 名到 `K8S_POD`
  - `die(msg)` / `info(msg)` / `warn(msg)` — 中文日志
  - 环境变量:`PG_BACKEND`(docker/k3s/native)、`PG_CONTAINER`(默认 new-api-dev-pg)、`NAMESPACE`(newapi-master)、`POD_SELECTOR`(app=postgres)、`PG_HOST`/`PG_PORT`、`PG_USER`(root)、`PG_DB`(new-api)

- [ ] **Step 1: 创建脚本骨架**

```bash
#!/usr/bin/env bash
# ============================================================
# new-api PG 用户数据剔除导出/导入工具
#   剔除 id=39 (sknie@baai.ac.cn) 用户相关数据后导出/导入
#   四模式:1 提取全部 2 仅提取日志 3 导入全部 4 导入增量日志
#   全模式支持 --dry-run,中文向导式交互
#   连接后端:docker(本机 compose) / k3s(生产) / native(远程 psql)
# ============================================================
set -euo pipefail

readonly EXCLUDE_USER_ID=39
readonly EXCLUDE_GROUPS=("default" "VIP1" "repro")

PG_BACKEND="${PG_BACKEND:-}"          # docker | k3s | native,空则向导询问
PG_CONTAINER="${PG_CONTAINER:-new-api-dev-pg}"
NAMESPACE="${NAMESPACE:-newapi-master}"
POD_SELECTOR="${POD_SELECTOR:-app=postgres}"
KUBECTL="${KUBECTL:-kubectl}"
PG_HOST="${PG_HOST:-}"
PG_PORT="${PG_PORT:-5432}"
PG_USER="${PG_USER:-root}"
PG_DB="${PG_DB:-new-api}"
K8S_POD=""
DRY_RUN=0

C_RED=$'\033[31m'; C_YEL=$'\033[33m'; C_GRN=$'\033[32m'; C_RST=$'\033[0m'
info() { echo "${C_GRN}[信息]${C_RST} $*"; }
warn() { echo "${C_YEL}[警告]${C_RST} $*" >&2; }
die()  { echo "${C_RED}[错误]${C_RST} $*" >&2; exit 1; }
```

- [ ] **Step 2: 写后端解析与统一 psql 调用**

```bash
# 解析后端;k3s 时动态取 Running pod 名
resolve_backend() {
  case "$PG_BACKEND" in
    docker)
      command -v docker >/dev/null || die "未找到 docker"
      ;;
    k3s)
      command -v "$KUBECTL" >/dev/null || die "未找到 kubectl"
      K8S_POD="$("$KUBECTL" -n "$NAMESPACE" get pod -l "$POD_SELECTOR" \
        -o jsonpath='{.items[?(@.status.phase=="Running")].metadata.name}' 2>/dev/null | awk '{print $1}')"
      [[ -n "$K8S_POD" ]] || die "未找到 Running 的 postgres pod (ns=$NAMESPACE selector=$POD_SELECTOR)"
      info "k3s 目标 pod: $K8S_POD"
      ;;
    native)
      command -v psql >/dev/null || die "未找到 psql"
      [[ -n "$PG_HOST" ]] || die "native 后端需设置 PG_HOST"
      ;;
    *) die "未知后端 PG_BACKEND=$PG_BACKEND(应为 docker/k3s/native)";;
  esac
}

# 统一 psql 执行:$1=psql flag(-c/-tAc), $2=sql;stdin 透传(供 COPY FROM 导入)
_psql() {
  local flag="$1" sql="$2"
  case "$PG_BACKEND" in
    docker) docker exec -i "$PG_CONTAINER" psql -U "$PG_USER" -d "$PG_DB" "$flag" "$sql";;
    k3s)    "$KUBECTL" -n "$NAMESPACE" exec -i "$K8S_POD" -- psql -U "$PG_USER" -d "$PG_DB" "$flag" "$sql";;
    native) PGPASSWORD="${PGPASSWORD:-}" psql -h "$PG_HOST" -p "$PG_PORT" -U "$PG_USER" -d "$PG_DB" "$flag" "$sql";;
  esac
}
psql_exec()   { _psql -c   "$1"; }
psql_tuples() { _psql -tAc "$1"; }

check_deps() {
  command -v gzip >/dev/null || die "未找到 gzip"
  resolve_backend
  psql_tuples "SELECT 1" >/dev/null 2>&1 || die "无法连接数据库(后端=$PG_BACKEND 库=$PG_DB)"
  info "连接正常(后端=$PG_BACKEND)"
}
```

关键:`_psql` 三后端都用 `-i`(docker/kubectl)保证 stdin 透传,导入时 `COPY ... FROM stdin` 才能接管道数据。

- [ ] **Step 3: 验证三后端(至少 docker)**

Run:
```bash
bash -n scripts/pg-migrate-exclude-zy.sh && echo "语法OK"
PG_BACKEND=docker docker exec -i new-api-dev-pg psql -U root -d new-api -tAc "SELECT 1"
```
Expected: `语法OK` 与 `1`。k3s/native 后端在有对应环境时用 `PG_BACKEND=k3s bash ...` 手动验证(本机无 k3s 则跳过,标注"待生产环境验证")。

- [ ] **Step 4: 提交**

```bash
git add scripts/pg-migrate-exclude-zy.sh
git commit -m "feat(scripts): pg-user-export 骨架与连接封装"
```

### Task 2: 表清单常量 + 表全集校验

**Files:**
- Modify: `scripts/pg-migrate-exclude-zy.sh`

**Interfaces:**
- Consumes: `psql_tuples`、`die`、`warn`
- Produces:
  - 数组 `USER_FILTER_TABLES`(17 张,WHERE user_id!=39)
  - `USERS_TABLE="users"`(WHERE id!=39)
  - 数组 `GLOBAL_TABLES`(14 张全量保留)
  - 数组 `SKIP_TABLES=("channels" "abilities")`
  - `assert_table_coverage()` — 校验实际库表 = 登记表全集,发现未登记表告警并 die

- [ ] **Step 1: 写表清单常量**

```bash
# 行级过滤:WHERE user_id != EXCLUDE_USER_ID
readonly USER_FILTER_TABLES=(
  logs tokens quota_data token_depts login_logs redemptions
  two_fas two_fa_backup_codes checkins midjourneys passkey_credentials
  tasks top_ups user_oauth_bindings user_subscriptions
  subscription_orders subscription_pre_consume_records
)
readonly USERS_TABLE="users"   # WHERE id != EXCLUDE_USER_ID
# 全量保留(无 WHERE)
readonly GLOBAL_TABLES=(
  options models authz_roles casbin_rule custom_oauth_providers
  prefill_groups sql_exec_logs sql_templates subscription_plans
  system_instances system_task_locks system_tasks perf_metrics vendors setups
)
# 不导出:重建渠道时用占位替代
readonly SKIP_TABLES=(channels abilities)
```

- [ ] **Step 2: 写表全集校验**

```bash
assert_table_coverage() {
  local registered actual t
  registered=$(printf '%s\n' "${USER_FILTER_TABLES[@]}" "$USERS_TABLE" \
    "${GLOBAL_TABLES[@]}" "${SKIP_TABLES[@]}" | sort -u)
  actual=$(psql_tuples "SELECT tablename FROM pg_tables WHERE schemaname='public'" | sort -u)
  local unregistered
  unregistered=$(comm -13 <(echo "$registered") <(echo "$actual"))
  if [[ -n "$unregistered" ]]; then
    warn "发现未登记的表(可能漏导),请更新脚本表清单:"
    echo "$unregistered" >&2
    die "表清单不完整,已中止"
  fi
  info "表清单校验通过($(echo "$actual" | wc -l | tr -d ' ') 张表)"
}
```

- [ ] **Step 3: 验证校验逻辑**

Run(临时在脚本末尾加 `assert_table_coverage` 后跑,验证完删掉):
```bash
bash -n scripts/pg-migrate-exclude-zy.sh && echo "语法OK"
```
Expected: `语法OK`。表全集比对留待 Task 7 主流程接入后端到端验证。

- [ ] **Step 4: 提交**

```bash
git add scripts/pg-migrate-exclude-zy.sh
git commit -m "feat(scripts): 表清单常量与表全集校验"
```

### Task 3: 导出 — 单表 COPY 语句生成 + 全量包(模式 1)

**Files:**
- Modify: `scripts/pg-migrate-exclude-zy.sh`

**Interfaces:**
- Consumes: 表清单常量、`psql_tuples`、`_psql`、`info`、`DRY_RUN`
- Produces:
  - `where_clause(table)` — 返回该表的 WHERE 子句(user_id/id 过滤表返回 `WHERE ...`,全局表返回空)
  - `emit_copy(table)` — 输出 `COPY public.<t> (...) FROM stdin;` + 数据行 + `\.`(用 psql `\copy ... TO stdout`)
  - `collect_groups()` — 输出去重分组清单(排除 EXCLUDE_GROUPS)
  - `mode_export_full(outfile)` — 生成全量包
  - `count_rows(table)` — 返回过滤后行数(dry-run 用)

- [ ] **Step 1: 写 where_clause 与 count_rows**

```bash
where_clause() {
  local t="$1"
  if [[ "$t" == "$USERS_TABLE" ]]; then
    echo "WHERE id <> $EXCLUDE_USER_ID"; return
  fi
  local ft
  for ft in "${USER_FILTER_TABLES[@]}"; do
    [[ "$ft" == "$t" ]] && { echo "WHERE user_id <> $EXCLUDE_USER_ID"; return; }
  done
  echo ""   # 全局表无过滤
}
count_rows() {
  local t="$1"
  psql_tuples "SELECT count(*) FROM public.\"$t\" $(where_clause "$t")"
}
```

- [ ] **Step 2: 写 emit_copy(用 \copy 导出为 COPY 数据块)**

```bash
# 输出可被 psql 直接执行的 COPY 数据块。用服务端 COPY (SELECT..) TO STDOUT。
emit_copy() {
  local t="$1" wc; wc="$(where_clause "$t")"
  echo "COPY public.\"$t\" FROM stdin;"
  _psql -tAc "\copy (SELECT * FROM public.\"$t\" $wc) TO STDOUT"
  echo "\\."
  echo ""
}
```

说明:`COPY public."t" FROM stdin;` 后紧跟制表符分隔数据行,以 `\.` 结束——这是 pg_dump 默认格式,`psql` 可直接 `\i`/管道执行。

- [ ] **Step 3: 写 collect_groups**

```bash
# 输出分组清单(每行一个),排除 EXCLUDE_GROUPS
collect_groups() {
  local notin; notin=$(printf "'%s'," "${EXCLUDE_GROUPS[@]}"); notin="${notin%,}"
  psql_tuples "SELECT DISTINCT \"group\" FROM abilities WHERE \"group\" NOT IN ($notin) ORDER BY \"group\""
}
```

- [ ] **Step 4: 验证 emit_copy 与 collect_groups 实测**

Run:
```bash
docker exec -i new-api-dev-pg psql -U root -d new-api -tAc \
  "\copy (SELECT * FROM public.tokens WHERE user_id <> 39) TO STDOUT" | head -1 | cut -c1-40
docker exec -i new-api-dev-pg psql -U root -d new-api -tAc \
  "SELECT DISTINCT \"group\" FROM abilities WHERE \"group\" NOT IN ('default','VIP1','repro')" | wc -l | tr -d ' '
```
Expected: 第一行输出一条 token 记录前缀(非空);第二行输出 `22`

- [ ] **Step 5: 提交**

```bash
git add scripts/pg-migrate-exclude-zy.sh
git commit -m "feat(scripts): 导出单表 COPY 与分组清单收集"
```

### Task 4: 全量包组装(模式 1)+ 日志 INSERT 格式(模式 2 复用)

**Files:**
- Modify: `scripts/pg-migrate-exclude-zy.sh`

**Interfaces:**
- Consumes: `emit_copy`、`collect_groups`、`count_rows`、`where_clause`、表清单、`DRY_RUN`
- Produces:
  - `emit_logs_insert()` — 输出 logs 的 `INSERT ... ON CONFLICT(id) DO NOTHING`(供日志包/增量)
  - `mode_export_full(outfile)` — 生成全量包 `.sql.gz`
  - 包头标记:全量包首行 `-- NEWAPI_EXPORT: full`,日志包 `-- NEWAPI_EXPORT: logs`(导入时校验类型)

- [ ] **Step 1: 写 emit_logs_insert(logs 专用,幂等去重格式)**

**行为约定(锁行为不锁实现):** logs 导出必须产出「幂等、按主键 id 去重、可重复导入不产生重复行」的 SQL。实现:`COPY` 数据进临时表 + `INSERT ... SELECT ... ON CONFLICT(id) DO NOTHING`,临时表 `ON COMMIT DROP`。最终格式:

```bash
emit_logs_insert() {
  local wc; wc="$(where_clause logs)"
  echo "CREATE TEMP TABLE _logs_stage (LIKE public.logs INCLUDING DEFAULTS) ON COMMIT DROP;"
  echo "COPY _logs_stage FROM stdin;"
  _psql -tAc "\copy (SELECT * FROM public.logs $wc) TO STDOUT"
  echo "\\."
  echo "INSERT INTO public.logs SELECT * FROM _logs_stage ON CONFLICT (id) DO NOTHING;"
  echo ""
}
```

此块整段包在导入事务里,临时表 `ON COMMIT DROP` 自动清理。全量包与日志包的 logs 都用这个格式(全量包 TRUNCATE 后导入 ON CONFLICT 也安全,不冲突)。

- [ ] **Step 2: 写 mode_export_full**

```bash
mode_export_full() {
  local outfile="$1" t
  if [[ "$DRY_RUN" == 1 ]]; then
    info "[dry-run] 全量导出预览(不写文件):"
    for t in "${USER_FILTER_TABLES[@]}" "$USERS_TABLE" "${GLOBAL_TABLES[@]}"; do
      printf "  %-36s 过滤后行数=%s\n" "$t" "$(count_rows "$t")"
    done
    info "  占位分组数=$(collect_groups | grep -c .)"
    return
  fi
  {
    echo "-- NEWAPI_EXPORT: full"
    echo "-- 生成时间: $(date '+%F %T')  排除用户 id=$EXCLUDE_USER_ID"
    echo "BEGIN;"
    echo "SET session_replication_role = replica;"
    # 全局表 + users + 过滤表(logs 用 INSERT,其余 COPY);TRUNCATE 由导入侧做
    for t in "${GLOBAL_TABLES[@]}" "$USERS_TABLE"; do emit_copy "$t"; done
    for t in "${USER_FILTER_TABLES[@]}"; do
      [[ "$t" == "logs" ]] && emit_logs_insert || emit_copy "$t"
    done
    echo "-- __groups__"
    collect_groups | while IFS= read -r g; do echo "-- GROUP: $g"; done
    echo "SET session_replication_role = origin;"
    echo "COMMIT;"
  } | gzip > "$outfile"
  info "全量包已生成: $outfile ($(du -h "$outfile" | cut -f1))"
}
```

注意:TRUNCATE 不写进包(导入侧按需执行,避免包被误用到不该清空的库);占位渠道 SQL 也不在包里,由导入侧据 `-- GROUP:` 行生成。

- [ ] **Step 3: 验证 dry-run**

Run(需 Task 7 的参数解析才能跑完整 CLI;此处临时在脚本末尾加 `DRY_RUN=1; PG_BACKEND=docker; check_deps; mode_export_full /tmp/x` 验证后删除):
```bash
bash -n scripts/pg-migrate-exclude-zy.sh && echo "语法OK"
```
Expected: `语法OK`;完整 dry-run 输出留 Task 7 端到端验证(预期列出各表行数 + `占位分组数=22`)。

- [ ] **Step 4: 提交**

```bash
git add scripts/pg-migrate-exclude-zy.sh
git commit -m "feat(scripts): 全量包组装与 logs 增量格式"
```

### Task 5: 仅日志导出(模式 2)

**Files:**
- Modify: `scripts/pg-migrate-exclude-zy.sh`

**Interfaces:**
- Consumes: `emit_logs_insert`、`count_rows`、`DRY_RUN`
- Produces: `mode_export_logs(outfile)` — 生成日志包 `.sql.gz`,首行 `-- NEWAPI_EXPORT: logs`

- [ ] **Step 1: 写 mode_export_logs**

```bash
mode_export_logs() {
  local outfile="$1"
  if [[ "$DRY_RUN" == 1 ]]; then
    info "[dry-run] 仅日志导出预览: logs 过滤后行数=$(count_rows logs)"
    return
  fi
  {
    echo "-- NEWAPI_EXPORT: logs"
    echo "-- 生成时间: $(date '+%F %T')  排除用户 id=$EXCLUDE_USER_ID"
    echo "BEGIN;"
    echo "SET session_replication_role = replica;"
    emit_logs_insert
    echo "SET session_replication_role = origin;"
    echo "COMMIT;"
  } | gzip > "$outfile"
  info "日志包已生成: $outfile ($(du -h "$outfile" | cut -f1))"
}
```

- [ ] **Step 2: 验证语法**

Run: `bash -n scripts/pg-migrate-exclude-zy.sh && echo 语法OK`
Expected: `语法OK`

- [ ] **Step 3: 提交**

```bash
git add scripts/pg-migrate-exclude-zy.sh
git commit -m "feat(scripts): 仅日志导出模式"
```

### Task 6: 导入 — 全量(模式 3)+ 占位渠道生成

**Files:**
- Modify: `scripts/pg-migrate-exclude-zy.sh`

**Interfaces:**
- Consumes: `_psql`、`psql_exec`、表清单、`DRY_RUN`、`info/warn/die`
- Produces:
  - `read_pkg_header(file)` — 读 `.sql.gz` 首行 `-- NEWAPI_EXPORT:` 类型(full/logs)
  - `gen_placeholder_channels(prefix, groups_file)` — 据分组清单生成占位渠道 INSERT
  - `mode_import_full(pkgfile, prefix)` — TRUNCATE 相关表 → 导入包 → 建占位渠道

- [ ] **Step 1: 写包类型读取**

```bash
read_pkg_header() {
  local f="$1"
  zcat "$f" 2>/dev/null | head -1 | sed -n 's/^-- NEWAPI_EXPORT: //p'
}
```

- [ ] **Step 2: 写占位渠道生成(WHERE NOT EXISTS 判重,name 非唯一)**

```bash
# 从包中 -- GROUP: 行取分组,生成占位渠道 INSERT。prefix 为业务站前缀。
gen_placeholder_channels() {
  local prefix="$1" pkgfile="$2" now g name
  now=$(date +%s)
  zcat "$pkgfile" | sed -n 's/^-- GROUP: //p' | while IFS= read -r g; do
    [[ -z "$g" ]] && continue
    name="${prefix}-${g}"
    # name/group 用 psql 参数化避免注入:走 psql 变量
    printf "INSERT INTO public.channels (type,key,status,name,\"group\",created_time,base_url,models,priority,weight,auto_ban) SELECT 1,'PLACEHOLDER',2,%s,%s,%s,'','',0,0,1 WHERE NOT EXISTS (SELECT 1 FROM public.channels WHERE name=%s);\n" \
      "$(sql_quote "$name")" "$(sql_quote "$g")" "$now" "$(sql_quote "$name")"
  done
}

# 单引号转义,防 SQL 注入
sql_quote() { local s="${1//\'/\'\'}"; printf "'%s'" "$s"; }
```

- [ ] **Step 3: 写 mode_import_full**

```bash
mode_import_full() {
  local pkgfile="$1" prefix="$2" t truncate_sql=""
  local typ; typ="$(read_pkg_header "$pkgfile")"
  [[ "$typ" == "full" ]] || die "包类型不匹配:期望 full,实际 '$typ'。全量导入只接受全量包。"

  # 待 TRUNCATE 的表(不含 channels/abilities)
  for t in "${GLOBAL_TABLES[@]}" "$USERS_TABLE" "${USER_FILTER_TABLES[@]}"; do
    truncate_sql+="TRUNCATE public.\"$t\" RESTART IDENTITY CASCADE;"$'\n'
  done

  if [[ "$DRY_RUN" == 1 ]]; then
    info "[dry-run] 全量导入预览(不落库):"
    echo "$truncate_sql" | sed 's/^/  /'
    info "  将导入包: $pkgfile"
    info "  将建占位渠道:"
    gen_placeholder_channels "$prefix" "$pkgfile" | sed 's/^/  /'
    return
  fi

  warn "全量导入将 TRUNCATE 上述表并清空现有数据(channels/abilities 除外),不可恢复!"
  confirm_or_abort "确认执行全量导入?"

  # 1) TRUNCATE  2) 导入包(含 SET replication_role)  3) 建占位渠道
  psql_exec "SET session_replication_role=replica; $truncate_sql SET session_replication_role=origin;"
  zcat "$pkgfile" | _psql -q ""    # 包内自带 BEGIN/COMMIT 与 replication_role
  gen_placeholder_channels "$prefix" "$pkgfile" | _psql -q ""
  info "全量导入完成,占位渠道已生成(前缀=$prefix)"
}
```

注意:`zcat pkg | _psql -q ""` —— `_psql` 的 `-q` flag + 空 SQL,实际靠 stdin 管道喂整个包给 psql 执行(docker/kubectl 的 `-i` 已开启 stdin)。实现时若 psql 需要 `-f -` 读 stdin,调整 `_psql` 支持无 `-c` 的纯 stdin 模式(见 Task 1 的 `pg_stdin`,此处应新增该形态)。

- [ ] **Step 4: 补 pg_stdin(纯管道执行)**

```bash
# 从 stdin 读 SQL 执行(导入用)
pg_stdin() {
  case "$PG_BACKEND" in
    docker) docker exec -i "$PG_CONTAINER" psql -U "$PG_USER" -d "$PG_DB" -q -f - ;;
    k3s)    "$KUBECTL" -n "$NAMESPACE" exec -i "$K8S_POD" -- psql -U "$PG_USER" -d "$PG_DB" -q -f - ;;
    native) PGPASSWORD="${PGPASSWORD:-}" psql -h "$PG_HOST" -p "$PG_PORT" -U "$PG_USER" -d "$PG_DB" -q -f - ;;
  esac
}
```

将 Step 3 中 `_psql -q ""` 改为 `pg_stdin`。

- [ ] **Step 5: 验证语法**

Run: `bash -n scripts/pg-migrate-exclude-zy.sh && echo 语法OK`
Expected: `语法OK`

- [ ] **Step 6: 提交**

```bash
git add scripts/pg-migrate-exclude-zy.sh
git commit -m "feat(scripts): 全量导入与占位渠道生成"
```

### Task 7: 增量日志导入(模式 4)

**Files:**
- Modify: `scripts/pg-migrate-exclude-zy.sh`

**Interfaces:**
- Consumes: `read_pkg_header`、`pg_stdin`、`DRY_RUN`、`die/info/warn`
- Produces: `mode_import_logs(pkgfile)` — 校验日志包类型,ON CONFLICT 增量导入 logs

- [ ] **Step 1: 写 mode_import_logs**

```bash
mode_import_logs() {
  local pkgfile="$1"
  local typ; typ="$(read_pkg_header "$pkgfile")"
  [[ "$typ" == "logs" ]] || die "包类型不匹配:期望 logs,实际 '$typ'。增量导入只接受日志包。"

  if [[ "$DRY_RUN" == 1 ]]; then
    local before; before="$(psql_tuples "SELECT count(*) FROM public.logs")"
    info "[dry-run] 增量日志导入预览:当前 logs 行数=$before"
    info "  包内 logs 将以 ON CONFLICT(id) DO NOTHING 导入,已存在行跳过"
    # 事务探测:导入后回滚,报增量条数
    local after
    after="$( { zcat "$pkgfile"; echo "SELECT count(*) FROM public.logs;"; echo "ROLLBACK;"; } \
      | sed 's/^COMMIT;/SELECT 1;/' | pg_stdin 2>/dev/null | tail -1 )"
    info "  预计导入后行数=${after:-未知}(已回滚,未落库)"
    return
  fi
  zcat "$pkgfile" | pg_stdin
  info "增量日志导入完成"
}
```

dry-run 探测把包内 `COMMIT;` 替换为 `SELECT 1;`,末尾追加 `ROLLBACK;`,实测影响但不落库。

- [ ] **Step 2: 验证语法**

Run: `bash -n scripts/pg-migrate-exclude-zy.sh && echo 语法OK`
Expected: `语法OK`

- [ ] **Step 3: 提交**

```bash
git add scripts/pg-migrate-exclude-zy.sh
git commit -m "feat(scripts): 增量日志导入模式"
```

### Task 8: 向导主流程 + CLI 参数 + 交互

**Files:**
- Modify: `scripts/pg-migrate-exclude-zy.sh`

**Interfaces:**
- Consumes: 全部 mode_* 函数、`check_deps`、`assert_table_coverage`
- Produces:
  - `confirm_or_abort(msg)` — y/N 确认,否则退出
  - `choose_backend()` — 未设 PG_BACKEND 时交互选后端
  - `wizard()` — 中文向导主流程
  - `main()` — 解析 `--dry-run`/`--help`,调 wizard

- [ ] **Step 1: 写确认与后端选择交互**

```bash
confirm_or_abort() {
  [[ "$DRY_RUN" == 1 ]] && return 0
  local ans; read -r -p "$1 [y/N] " ans
  [[ "$ans" == "y" || "$ans" == "Y" ]] || die "已取消"
}

choose_backend() {
  [[ -n "$PG_BACKEND" ]] && return
  echo "请选择数据库连接后端:"
  echo "  1) docker  — 本机 compose (容器=$PG_CONTAINER)"
  echo "  2) k3s     — 生产 k3s (ns=$NAMESPACE pod=$POD_SELECTOR)"
  echo "  3) native  — 远程 psql (需 PG_HOST)"
  local c; read -r -p "输入序号 [1]: " c
  case "${c:-1}" in
    1) PG_BACKEND=docker;; 2) PG_BACKEND=k3s;; 3) PG_BACKEND=native;;
    *) die "无效选择";;
  esac
}
```

- [ ] **Step 2: 写向导主流程**

```bash
wizard() {
  echo "====== new-api PG 用户数据剔除工具(排除 id=$EXCLUDE_USER_ID)======"
  [[ "$DRY_RUN" == 1 ]] && warn "当前为 dry-run 预览模式,不写文件/不落库"
  choose_backend
  check_deps
  echo "请选择操作模式:"
  echo "  1) 提取所有数据(生成全量包)"
  echo "  2) 只提取日志数据(生成日志包)"
  echo "  3) 导入所有数据(消费全量包,TRUNCATE 重建 + 建占位渠道)"
  echo "  4) 导入增量日志(消费日志包,ON CONFLICT 去重)"
  local m; read -r -p "输入序号: " m
  local ts; ts="$(date +%Y%m%d_%H%M%S)"
  case "$m" in
    1) assert_table_coverage; mode_export_full "full_${ts}.sql.gz";;
    2) mode_export_logs "logs_${ts}.sql.gz";;
    3) local f p
       read -r -p "全量包路径: " f; [[ -f "$f" ]] || die "文件不存在: $f"
       read -r -p "业务站前缀 [灵妙业务站]: " p; p="${p:-灵妙业务站}"
       mode_import_full "$f" "$p";;
    4) local f
       read -r -p "日志包路径: " f; [[ -f "$f" ]] || die "文件不存在: $f"
       mode_import_logs "$f";;
    *) die "无效模式";;
  esac
}
```

- [ ] **Step 3: 写 main 与参数解析**

```bash
usage() {
  cat <<'EOF'
用法: pg-migrate-exclude-zy.sh [--dry-run] [--help]
  向导式交互,剔除 id=39 用户数据的 PG 导出/导入工具。
  环境变量: PG_BACKEND(docker/k3s/native) PG_CONTAINER NAMESPACE POD_SELECTOR PG_HOST PG_PORT PG_USER PG_DB
EOF
}
main() {
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --dry-run) DRY_RUN=1;;
      -h|--help) usage; exit 0;;
      *) die "未知参数: $1";;
    esac
    shift
  done
  wizard
}
main "$@"
```

- [ ] **Step 4: 端到端验证(dry-run 全模式)**

Run:
```bash
chmod +x scripts/pg-migrate-exclude-zy.sh
PG_BACKEND=docker printf '1\n' | bash scripts/pg-migrate-exclude-zy.sh --dry-run
```
Expected: 列出各表过滤后行数、`占位分组数=22`,不生成文件。

Run(真实导出全量包并检查):
```bash
PG_BACKEND=docker printf '1\n' | bash scripts/pg-migrate-exclude-zy.sh
zcat full_*.sql.gz | head -1        # 期望 -- NEWAPI_EXPORT: full
zcat full_*.sql.gz | grep -c '^-- GROUP:'   # 期望 22
zcat full_*.sql.gz | grep -c 'user_id <> 39\|WHERE user_id'  # 抽查过滤存在
```
Expected: 首行 `-- NEWAPI_EXPORT: full`,GROUP 行 22 条。

- [ ] **Step 5: 提交**

```bash
git add scripts/pg-migrate-exclude-zy.sh
git commit -m "feat(scripts): 向导主流程与 CLI 参数"
```

### Task 9: 端到端回归 — 导出→导入到临时库验证

**Files:**
- 无代码修改,纯验证。若发现 bug 回到对应 Task 修。

- [ ] **Step 1: 建临时库导入全量包验证**

```bash
docker exec new-api-dev-pg psql -U root -d postgres -c "DROP DATABASE IF EXISTS newapi_verify; CREATE DATABASE newapi_verify;"
# 用 pg_dump schema 建表结构(占位库需表结构)
docker exec new-api-dev-pg pg_dump -U root -d new-api --schema-only | docker exec -i new-api-dev-pg psql -U root -d newapi_verify -q
PG_BACKEND=docker PG_DB=newapi_verify printf '3\n/full包路径\n灵妙业务站\n y\n' | bash scripts/pg-migrate-exclude-zy.sh
```

- [ ] **Step 2: 校验剔除生效 + 占位渠道数**

```bash
docker exec new-api-dev-pg psql -U root -d newapi_verify -tAc "SELECT count(*) FROM logs WHERE user_id=39;"   # 期望 0
docker exec new-api-dev-pg psql -U root -d newapi_verify -tAc "SELECT count(*) FROM users WHERE id=39;"        # 期望 0
docker exec new-api-dev-pg psql -U root -d newapi_verify -tAc "SELECT count(*) FROM channels;"                 # 期望 22
docker exec new-api-dev-pg psql -U root -d newapi_verify -tAc "SELECT count(*) FROM channels WHERE status=2;"  # 期望 22(全禁用)
```
Expected: 依次 `0`、`0`、`22`、`22`

- [ ] **Step 3: 校验增量幂等(重复导入日志不增行)**

```bash
PG_BACKEND=docker printf '2\n' | bash scripts/pg-migrate-exclude-zy.sh   # 生成日志包
b=$(docker exec new-api-dev-pg psql -U root -d newapi_verify -tAc "SELECT count(*) FROM logs;")
PG_BACKEND=docker PG_DB=newapi_verify printf '4\n/logs包路径\n' | bash scripts/pg-migrate-exclude-zy.sh
PG_BACKEND=docker PG_DB=newapi_verify printf '4\n/logs包路径\n' | bash scripts/pg-migrate-exclude-zy.sh  # 再导一次
a=$(docker exec new-api-dev-pg psql -U root -d newapi_verify -tAc "SELECT count(*) FROM logs;")
[[ "$b" == "$a" ]] && echo "幂等OK($a)" || echo "幂等失败 $b->$a"
```
Expected: `幂等OK(...)`(两次导入行数不变)

- [ ] **Step 4: 清理临时库**

```bash
docker exec new-api-dev-pg psql -U root -d postgres -c "DROP DATABASE newapi_verify;"
rm -f full_*.sql.gz logs_*.sql.gz
```

- [ ] **Step 5: 更新 CHANGELOG(若项目有)**

Run: `test -f CHANGELOG.md && echo "需更新" || echo "无 CHANGELOG,跳过"`
若有,在 CHANGELOG.md 增一行:`新增 scripts/pg-migrate-exclude-zy.sh:剔除指定用户数据的 PG 导出/导入工具`,并 commit。

## Self-Review 结论

- **Spec 覆盖:** §2 技术选型→Task1;§3 模式配对→Task4/5/6/7;§4 表分类→Task2;§4.4 占位渠道→Task6;§5 导入行为→Task6/7;§6 向导→Task8;§7 dry-run→各 mode 函数;三后端连接(设计 §2 更新)→Task1。
- **类型一致:** `_psql`/`psql_tuples`/`pg_stdin`/`emit_copy`/`emit_logs_insert`/`where_clause`/`collect_groups`/`mode_*` 命名跨任务统一。`pg_stdin` 在 Task6 Step4 定义,Task7 消费——已在 Task6 前置。
- **锁行为不锁实现:** logs 增量格式在 Task4 明确为「幂等按 id 去重」行为约定 + 推荐 COPY+临时表实现;占位渠道判重锁定「name 已存在则不插入」行为(WHERE NOT EXISTS,因 name 非唯一索引)。
- **占位渠道数=22** 已由本机实测锁定。
