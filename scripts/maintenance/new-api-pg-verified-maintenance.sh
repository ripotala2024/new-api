#!/usr/bin/env bash
# 仅编排已经在镜像验证有效的两项维护。不改 K8s、不重启、不建索引、不回填。
set -euo pipefail
umask 077

usage() {
  cat <<'EOF'
用法：bash new-api-pg-verified-maintenance.sh \
  --context CONTEXT --expect-server HTTPS_URL --expect-node NODE \
  [--apply --confirm-stopped] [--report-dir DIRECTORY]

默认只读预检；--apply 需 --confirm-stopped 和交互输入目标确认串。
postgres Pod 必须在指定节点上且唯一就绪；实际连接固定 Pod 本地 Unix socket。
固定 namespace=newapi-master、PG Deployment=postgres、container=postgres、DB=new-api、user=root。
执行项：普通 VACUUM（限 30 分钟），完成后单独 ANALYZE logs(request_id)（限 90 秒）。
若失败、超时或有活跃连接/维护锁，停止，不自动重试，不恢复流量。
--confirm-stopped 表示操作者已停外部流量及写入/维护任务；脚本不会代为停服。
EOF
}

die() { printf '停止：%s\n' "$*" >&2; exit 1; }
context='' server='' node='' apply=0 stopped=0 report_dir=./new-api-pg-maintenance-reports
while (($#)); do
  case "$1" in
    -h|--help) usage; exit 0 ;;
    --context|--expect-server|--expect-node|--report-dir)
      [[ $# -ge 2 && -n $2 && $2 != --* ]] || die "$1 缺少值"
      case "$1" in
        --context) context=$2 ;; --expect-server) server=$2 ;;
        --expect-node) node=$2 ;; --report-dir) report_dir=$2 ;;
      esac
      shift 2 ;;
    --apply) apply=1; shift ;;
    --confirm-stopped) stopped=1; shift ;;
    *) die "未知选项 $1" ;;
  esac
done
[[ -n $context && -n $server && -n $node ]] || { usage >&2; exit 2; }
[[ $server == https://* ]] || die '预期 API 地址必须是 HTTPS'
[[ $node =~ ^[a-z0-9][a-z0-9.-]*$ ]] || die '节点名无效'
if ((apply)); then
  [[ $stopped == 1 && -t 0 ]] || die '执行需要显式确认已停服，并使用交互终端'
fi
for cmd in kubectl jq timeout mktemp tee; do command -v "$cmd" >/dev/null || die "缺少 $cmd"; done
actual_server=$(kubectl --context "$context" config view --minify -o jsonpath='{.clusters[0].cluster.server}')
[[ $actual_server == "$server" ]] || die 'kubeconfig 的 API 地址与预期不一致'
k=(kubectl --context "$context" --server "$server" -n newapi-master)

# 通过 Deployment -> ReplicaSet -> Pod 的 UID 链识别目标，不取列表中的第一个 Pod。
target() {
  local deploy sets pods
  deploy=$("${k[@]}" --request-timeout=5s get deployment postgres -o json) || return 1
  jq -e '.spec.replicas==1 and .status.readyReplicas==1' <<< "$deploy" >/dev/null || return 1
  sets=$("${k[@]}" --request-timeout=5s get replicasets -o json) || return 1
  pods=$("${k[@]}" --request-timeout=5s get pods -o json) || return 1
  jq -ern --arg node "$node" --argjson d "$deploy" --argjson rs "$sets" --argjson ps "$pods" '
    [$rs.items[] | select(any(.metadata.ownerReferences[]?; .controller==true and .kind=="Deployment" and .uid==$d.metadata.uid)) | .metadata.uid] as $owners
    | [$ps.items[] | select(.metadata as $m | any($m.ownerReferences[]?; .controller==true and .kind=="ReplicaSet" and (.uid as $u | $owners|index($u)!=null)))]
    | select(length==1) | .[0] | select(.metadata.deletionTimestamp==null and .spec.nodeName==$node and .status.phase=="Running")
    | . as $pod | [.status.containerStatuses[]? | select(.name=="postgres" and .ready==true and (.containerID|type=="string"))]
    | select(length==1) | [$d.metadata.uid,$pod.metadata.name,$pod.metadata.uid,.[0].containerID] | @tsv'
}
identity=$(target) || die '未确认唯一就绪且属于目标 Deployment 的 PG Pod'
IFS=$'\t' read -r deployment_uid pod pod_uid container_id <<< "$identity"
[[ -n $deployment_uid && -n $pod && -n $pod_uid && -n $container_id ]] || die '目标身份信息不完整'
mkdir -p -- "$report_dir"
report=$(mktemp -- "$report_dir/verified-pg-maintenance.XXXXXX.log")
log() { printf '%s\n' "$*" | tee -a "$report"; }
log "$(date -Is) context=$context server=$server node=$node namespace=newapi-master deployment=postgres pod=$pod db=new-api apply=$apply"
log "报告：$report"

# 收集目录与活动计数，不输出日志行、SQL 文本或环境变量。
guard=$(cat <<'SQL'
SELECT current_database()='new-api' AND inet_server_addr() IS NULL AND NOT pg_is_in_recovery()
       AND current_setting('server_version_num')::integer>=150000 AND to_regclass('public.logs') IS NOT NULL AS target_ok \gset
\if :target_ok
\else
\echo '不是预期的 PG 15+ 可写主库及日志表。'
SELECT 1/0;
\endif
SQL
)
state=$(cat <<'SQL'
SELECT clock_timestamp() AS checked_at,pg_postmaster_start_time() AS pg_started,current_setting('server_version') AS version,
       c.reltuples::bigint AS estimated_rows,pg_total_relation_size(c.oid) AS total_bytes,
       c.relpages,c.relallvisible,round(100.0*c.relallvisible/nullif(c.relpages,0),2) AS estimated_visible_pct,
       s.last_vacuum,s.last_autovacuum,s.last_analyze,s.last_autoanalyze,
       EXISTS(SELECT FROM pg_stats WHERE schemaname='public' AND tablename='logs' AND attname='request_id' AND NOT inherited) AS request_id_stats,
       EXISTS(SELECT FROM pg_stat_progress_vacuum WHERE relid=c.oid) AS vacuum_running
FROM pg_class c JOIN pg_stat_user_tables s ON s.relid=c.oid WHERE c.oid='public.logs'::regclass;
SELECT count(*) FILTER (WHERE state='active') AS other_active_clients,
       count(*) FILTER (WHERE state LIKE 'idle in transaction%') AS other_idle_transactions
FROM pg_stat_activity WHERE pid<>pg_backend_pid() AND backend_type='client backend';
SQL
)
quiet=$(cat <<'SQL'
SELECT NOT EXISTS (
  SELECT FROM pg_stat_activity WHERE pid<>pg_backend_pid()
    AND ((backend_type='client backend' AND (state='active' OR xact_start IS NOT NULL))
         OR (backend_type='autovacuum worker' AND state='active'))
) AND NOT EXISTS (
  SELECT FROM pg_locks WHERE relation='public.logs'::regclass AND pid<>pg_backend_pid()
    AND mode IN ('ShareUpdateExclusiveLock','ShareLock','ShareRowExclusiveLock','ExclusiveLock','AccessExclusiveLock')
) AS quiet \gset
\if :quiet
\else
\echo '发现其他活跃查询、未结束事务或冲突维护锁，本步骤未开始。'
SELECT 1/0;
\endif
SQL
)
run_pg() {
  local seconds=$1 readonly=$2 sql=$3
  [[ $(target) == "$identity" ]] || die 'PG Pod、容器或 Deployment 已替换；停止'
  # 不用 -c 组合多条请求，以免 VACUUM 被放入事务块。
  printf '%s\n%s\n' "$guard" "$sql" |
    timeout "$((seconds+20))s" "${k[@]}" --request-timeout="$((seconds+15))s" exec -i "$pod" -c postgres -- sh -ec '
      exec env -u PGHOST -u PGHOSTADDR -u PGSERVICE -u PGSERVICEFILE -u PGOPTIONS \
        PGCONNECT_TIMEOUT=3 PGAPPNAME=newapi_verified_maintenance \
        PGOPTIONS="-c default_transaction_read_only=$1 -c statement_timeout=$2 -c lock_timeout=750 -c search_path=pg_catalog,public" \
        psql -X -w -q -P pager=off -h /var/run/postgresql -U root -d new-api -v ON_ERROR_STOP=1 -v VERBOSITY=sqlstate
    ' sh "$readonly" "$((seconds*1000))" 2> >(grep -oE 'ERROR: +[0-9A-Z]{5}' >&2 || :) | tee -a "$report"
}

log '=== 只读预检 ==='
run_pg 3 on "$state" || die '预检 SQL 未完成，未做维护'
if ((!apply)); then
  log '预检结束，未更新任何统计、可见性或配置。'
  exit 0
fi
expected="VACUUM-ANALYZE $context $node $pod"
log '普通 VACUUM 可能消耗大量 I/O；成本节流不是磁盘硬限速。成功后 ANALYZE 会更新规划器统计。两项均不能用事务回滚恢复原状态。'
printf '确认已停服、备份与维护窗口，输入：%s\n> ' "$expected"
read -r answer && [[ $answer == "$expected" ]] || die '确认不匹配，未做维护'

log "=== $(date -Is) VACUUM 开始 ==="
if ! run_pg 1800 off "$quiet
SET vacuum_cost_delay='10ms';
SET vacuum_cost_limit=100;
SET maintenance_work_mem='64MB';
\timing on
VACUUM (PARALLEL 0, TRUNCATE FALSE) public.logs;
\timing off
\echo VACUUM_COMPLETED"; then
  log 'VACUUM 未确认完成；不执行 ANALYZE，不自动重试。部分可见性更新可能保留。'
  exit 1
fi
grep -qx VACUUM_COMPLETED "$report" || die '缺少 VACUUM 完成标记，停止'
log "=== $(date -Is) ANALYZE request_id 开始 ==="
if ! run_pg 90 off "$quiet
BEGIN READ WRITE;
SET LOCAL vacuum_cost_delay='10ms';
SET LOCAL vacuum_cost_limit=100;
\timing on
ANALYZE public.logs (request_id);
COMMIT;
\timing off
\echo REQUEST_ID_ANALYZE_COMPLETED"; then
  log 'VACUUM 已完成，但 ANALYZE 未确认完成；不自动重试。'
  exit 1
fi
grep -qx REQUEST_ID_ANALYZE_COMPLETED "$report" || die '缺少 ANALYZE 完成标记'
log '=== 维护后只读核验 ==='
run_pg 3 on "$state
SELECT EXISTS(SELECT FROM pg_stats WHERE schemaname='public' AND tablename='logs' AND attname='request_id' AND NOT inherited) AS stats_ok \gset
\if :stats_ok
\else
SELECT 1/0;
\endif" || die '维护语句已完成，但核验失败；请人工检查'
log "$(date -Is) 两项维护完成。脚本未恢复流量；请先验收再人工恢复服务。"
