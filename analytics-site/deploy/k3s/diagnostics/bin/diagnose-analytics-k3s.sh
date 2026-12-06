#!/usr/bin/env bash
# Read-only K3s diagnostics for new-api analytics-site.
#
# The only cluster operations in this file are kubectl get/describe/logs/exec,
# auth can-i, version, and top.  It never calls apply, patch, delete, rollout,
# restart, set, or get secret.  kubectl exec is limited to fixed cat/df/stat
# paths; it never reads env, proc environ, the kubeconfig, or application data.
set -Eeuo pipefail
IFS=$'\n\t'
umask 077

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
PYTHON=${PYTHON:-python3}
REDACTOR="$SCRIPT_DIR/../lib/redact.py"
DERIVER="$SCRIPT_DIR/../lib/derive.py"
SOURCE_COMMIT="f26fca54cc3aa3eef1c3c53cf12c0207036eebd2"
CONFIGMAP_BLOB="539b3dfe7896dc81125b60c88fcf7daafdbdc497"
ADMIN_CACHE_BLOB="93484cb4ea5b65741e23dcc316869a86fb28bbd0"
STATEFULSET_BLOB="a0fd2b7f58b877711e6dd93bf0b5836258de4be5"
WARM_GUARD_BLOB="22567042ab1940895938e8b984369fc63bee2ff4"
RESOURCE_LINUX_BLOB="a75442c83cbb7fb1d518efb4e0f27c76a97d9184"

NAMESPACE="newapi-master"
SELECTOR="app=analytics-site"
POD=""
CONTAINER=""
POD_UID=""
NODE_NAME=""
LABEL=""
OUT_ROOT="."
KUBE_CONTEXT=""
MAX_LOG_BYTES=2097152
TAIL_LINES=2000
SINCE=""
NO_EXEC=0
INCLUDE_DU=0
KEEP_IDENTIFIERS=0
PORTAL_URL=""
DRY_RUN=0

usage() {
  cat <<'EOF'
只读分析站 K3s 诊断采集器

用法：
  diagnose-analytics-k3s.sh [选项]

选项：
  --namespace NS             命名空间，默认 newapi-master
  --selector SELECTOR        Pod 标签选择器，默认 app=analytics-site
  --pod NAME                 指定 Pod；不指定时选择该 selector 下最新 Pod
  --container NAME           指定容器；默认取第一个业务容器
  --label LABEL              结果包标签，例如 normal-1 或 faulty-1
  --out DIR                  结果包父目录，默认当前目录
  --context NAME             kubectl context
  --since DURATION           传给 kubectl logs 的 --since，例如 2h
  --tail-lines N             每个日志文件最多行数，默认 2000
  --max-log-bytes N          每个日志文件最多字节，默认 2097152
  --portal-url URL           可选；传 API 前缀（例如 https://host/api），只 GET /preaggregates
  --include-du               只读执行受限 du，统计 /data/spill、/tmp；可能较慢
  --no-exec                  不进入容器，跳过 cgroup、df、warm-resource
  --keep-identifiers         不哈希节点/Pod/IP 等标识；默认结果包会稳定哈希标识
  --dry-run                  只验证依赖与安全契约，不访问集群
  -h, --help                 显示帮助

示例：
  ./bin/diagnose-analytics-k3s.sh --label faulty-1 --namespace newapi-master --out ./diag
  ./bin/diagnose-analytics-k3s.sh --label normal-1 --selector app=analytics-site
EOF
}

die() { echo "ERROR: $*" >&2; exit 2; }

while (($#)); do
  case "$1" in
    --namespace) [[ $# -ge 2 ]] || die "--namespace 缺少参数"; NAMESPACE=$2; shift 2 ;;
    --selector) [[ $# -ge 2 ]] || die "--selector 缺少参数"; SELECTOR=$2; shift 2 ;;
    --pod) [[ $# -ge 2 ]] || die "--pod 缺少参数"; POD=$2; shift 2 ;;
    --container) [[ $# -ge 2 ]] || die "--container 缺少参数"; CONTAINER=$2; shift 2 ;;
    --label) [[ $# -ge 2 ]] || die "--label 缺少参数"; LABEL=$2; shift 2 ;;
    --out) [[ $# -ge 2 ]] || die "--out 缺少参数"; OUT_ROOT=$2; shift 2 ;;
    --context) [[ $# -ge 2 ]] || die "--context 缺少参数"; KUBE_CONTEXT=$2; shift 2 ;;
    --since) [[ $# -ge 2 ]] || die "--since 缺少参数"; SINCE=$2; shift 2 ;;
    --tail-lines) [[ $# -ge 2 ]] || die "--tail-lines 缺少参数"; TAIL_LINES=$2; shift 2 ;;
    --max-log-bytes) [[ $# -ge 2 ]] || die "--max-log-bytes 缺少参数"; MAX_LOG_BYTES=$2; shift 2 ;;
    --portal-url) [[ $# -ge 2 ]] || die "--portal-url 缺少参数"; PORTAL_URL=$2; shift 2 ;;
    --include-du) INCLUDE_DU=1; shift ;;
    --no-exec) NO_EXEC=1; shift ;;
    --keep-identifiers) KEEP_IDENTIFIERS=1; shift ;;
    --dry-run) DRY_RUN=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "未知选项：$1" ;;
  esac
done

[[ "$NAMESPACE" != *$'\n'* && "$SELECTOR" != *$'\n'* ]] || die "参数不能包含换行"
[[ "$TAIL_LINES" =~ ^[0-9]+$ && "$MAX_LOG_BYTES" =~ ^[0-9]+$ ]] || die "日志上限必须是数字"
if [[ -n "$CONTAINER" ]]; then
  [[ "$CONTAINER" =~ ^[a-z0-9]([-a-z0-9]*[a-z0-9])?$ ]] || die "--container 不是合法的 Kubernetes 容器名"
fi
if [[ -n "$POD" ]]; then
  [[ "$POD" =~ ^[a-z0-9]([-a-z0-9]*[a-z0-9])?$ ]] || die "--pod 不是合法的 Kubernetes Pod 名"
fi
[[ -z "$PORTAL_URL" || "$PORTAL_URL" =~ ^https?://[^?@[:space:]]+$ ]] || die "--portal-url 只接受不含认证、查询参数的 http(s) URL"
command -v "$PYTHON" >/dev/null 2>&1 || die "找不到 python3"
[[ -r "$REDACTOR" && -r "$DERIVER" ]] || die "诊断包内 Python 辅助脚本不可读"

if ((DRY_RUN)); then
  [[ "$PORTAL_URL" != *"?"* && "$PORTAL_URL" != *"@"* ]] || die "portal URL 不能包含认证或查询参数"
  echo "dry-run OK: no kubectl command executed"
  echo "read-only contract: get/describe/logs/exec/auth can-i/version/top; secrets are never requested"
  exit 0
fi

command -v kubectl >/dev/null 2>&1 || die "找不到 kubectl"
command -v tar >/dev/null 2>&1 || die "找不到 tar"
command -v sha256sum >/dev/null 2>&1 || die "找不到 sha256sum"

timestamp=$(date -u +%Y%m%dT%H%M%SZ)
safe_label=$(printf '%s' "${LABEL:-unlabeled}" | tr -c 'A-Za-z0-9._-' '_')
base="analytics-k3s-${safe_label}-${timestamp}"
mkdir -p "$OUT_ROOT"
OUT_ROOT=$(CDPATH= cd -- "$OUT_ROOT" && pwd)
RESULT_DIR="$OUT_ROOT/$base"
TMP_DIR="$RESULT_DIR/.tmp"
mkdir -p "$RESULT_DIR" "$TMP_DIR" "$RESULT_DIR/logs" "$RESULT_DIR/cgroup" "$RESULT_DIR/errors" "$RESULT_DIR/capabilities" \
  "$RESULT_DIR/filesystem" "$RESULT_DIR/filesystem-inodes" "$RESULT_DIR/filesystem-stat" "$RESULT_DIR/filesystem-du"
chmod 700 "$RESULT_DIR" "$TMP_DIR" "$RESULT_DIR/logs" "$RESULT_DIR/cgroup" "$RESULT_DIR/errors" "$RESULT_DIR/capabilities" \
  "$RESULT_DIR/filesystem" "$RESULT_DIR/filesystem-inodes" "$RESULT_DIR/filesystem-stat" "$RESULT_DIR/filesystem-du"
trap 'rm -rf -- "$TMP_DIR"' EXIT INT TERM
CAP_FILE="$RESULT_DIR/capability-matrix.tsv"
: > "$CAP_FILE"

KUBECTL=(kubectl)
if [[ -n "$KUBE_CONTEXT" ]]; then KUBECTL+=(--context "$KUBE_CONTEXT"); fi
REDACT_ARGS=()
if ((KEEP_IDENTIFIERS)); then REDACT_ARGS+=(--no-anonymize-identifiers); fi

set_redaction_ids() {
  local ids=()
  [[ -n "$NAMESPACE" ]] && ids+=("$NAMESPACE")
  [[ -n "$SELECTOR" ]] && ids+=("$SELECTOR")
  [[ -n "$POD" ]] && ids+=("$POD")
  [[ -n "$POD_UID" ]] && ids+=("$POD_UID")
  [[ -n "${POD_UID:-}" ]] && ids+=("$POD_UID")
  [[ -n "$CONTAINER" ]] && ids+=("$CONTAINER")
  [[ -n "$NODE_NAME" ]] && ids+=("$NODE_NAME")
  [[ -n "$KUBE_CONTEXT" ]] && ids+=("$KUBE_CONTEXT")
  export ANALYTICS_DIAG_IDENTIFIERS
  ANALYTICS_DIAG_IDENTIFIERS=$(printf '%s\n' "${ids[@]}")
}
set_redaction_ids

record_capability() {
  local name=$1 status=$2 detail=${3:-}
  detail=$(printf '%s' "$detail" | "$PYTHON" "$REDACTOR" "${REDACT_ARGS[@]}" 2>/dev/null || true)
  detail=$(printf '%s' "$detail" | tr '\t\r\n' '   ' | cut -c1-500)
  printf '%s\t%s\t%s\n' "$name" "$status" "$detail" >> "$CAP_FILE"
}

record_error() {
  local name=$1; shift
  printf '%s\n' "$*" | "$PYTHON" "$REDACTOR" "${REDACT_ARGS[@]}" > "$RESULT_DIR/errors/${name}.stderr" || true
  record_capability "$name" unavailable "$*"
}

log_command() {
  # Do not log arbitrary portal URLs or any possible credential-bearing value.
  local out="$1"; shift
  local argv=("$@") i
  for i in "${!argv[@]}"; do
    if [[ "${argv[$i]}" =~ ^https?:// ]]; then argv[$i]='<portal-url>'; fi
    if [[ "${argv[$i]}" == "$NAMESPACE" || "${argv[$i]}" == "$SELECTOR" || "${argv[$i]}" == "$POD" ||
          "${argv[$i]}" == "$CONTAINER" || "${argv[$i]}" == "$NODE_NAME" || "${argv[$i]}" == "$KUBE_CONTEXT" ]]; then
      argv[$i]='<target-id>'
    fi
  done
  printf '%q ' "${argv[@]}" | "$PYTHON" "$REDACTOR" "${REDACT_ARGS[@]}" >> "$out"
  printf '\n' >> "$out"
}

capture_json() {
  local name=$1 target="$RESULT_DIR/$1"; shift
  local tmp_name raw err
  tmp_name=$(printf '%s' "$name" | tr '/' '_')
  raw="$TMP_DIR/${tmp_name}.raw"; err="$TMP_DIR/${tmp_name}.err"
  mkdir -p "$(dirname "$target")" "$(dirname "$RESULT_DIR/errors/${name}.stderr")"
  log_command "$RESULT_DIR/commands.log" "$@"
  if "$@" > "$raw" 2> "$err"; then
    if "$PYTHON" "$REDACTOR" --json "${REDACT_ARGS[@]}" < "$raw" > "$target"; then
      record_capability "$name" collected
    else
      printf '%s\n' "JSON redaction failed" > "$err"
      printf '{"collection_error":"json-redaction-failed"}\n' > "$target"
      record_error "$name" "JSON redaction failed"
    fi
  else
    printf '{"collection_error":"command-failed"}\n' > "$target"
    "$PYTHON" "$REDACTOR" "${REDACT_ARGS[@]}" < "$err" > "$RESULT_DIR/errors/${name}.stderr" || true
    record_capability "$name" unavailable "$(cat "$err")"
  fi
  rm -f "$raw" "$err"
}

capture_text() {
  local name=$1 target="$RESULT_DIR/$1"; shift
  local tmp_name raw err
  tmp_name=$(printf '%s' "$name" | tr '/' '_')
  raw="$TMP_DIR/${tmp_name}.raw"; err="$TMP_DIR/${tmp_name}.err"
  mkdir -p "$(dirname "$target")" "$(dirname "$RESULT_DIR/errors/${name}.stderr")"
  log_command "$RESULT_DIR/commands.log" "$@"
  if "$@" > "$raw" 2> "$err"; then
    if "$PYTHON" "$REDACTOR" "${REDACT_ARGS[@]}" < "$raw" > "$target"; then
      record_capability "$name" collected
    else
      printf '%s\n' "text redaction failed" > "$target"
      record_error "$name" "text redaction failed"
    fi
  else
    : > "$target"
    "$PYTHON" "$REDACTOR" "${REDACT_ARGS[@]}" < "$err" > "$RESULT_DIR/errors/${name}.stderr" || true
    record_capability "$name" unavailable "$(cat "$err")"
  fi
  rm -f "$raw" "$err"
}

capture_log() {
  local name=$1; shift
  name=$(printf '%s' "$name" | tr -c 'A-Za-z0-9._-' '_')
  local target="$RESULT_DIR/logs/${name}.log" raw="$TMP_DIR/log-${name}.raw" err="$TMP_DIR/log-${name}.err"
  mkdir -p "$(dirname "$target")" "$(dirname "$RESULT_DIR/errors/logs-${name}.stderr")"
  log_command "$RESULT_DIR/commands.log" "$@"
  if "$@" > "$raw" 2> "$err"; then
    if "$PYTHON" "$REDACTOR" "${REDACT_ARGS[@]}" < "$raw" > "$target"; then
      record_capability "logs/$name" collected
    else
      printf '%s\n' "log redaction failed" > "$target"
      record_error "logs-$name" "log redaction failed"
    fi
  else
    : > "$target"
    "$PYTHON" "$REDACTOR" "${REDACT_ARGS[@]}" < "$err" > "$RESULT_DIR/errors/logs-${name}.stderr" || true
    record_capability "logs/$name" unavailable "$(cat "$err")"
  fi
  rm -f "$raw" "$err"
}

get_pod_name() {
  local raw="$TMP_DIR/pods.list" err="$TMP_DIR/pods.list.err"
  log_command "$RESULT_DIR/commands.log" "${KUBECTL[@]}" get pods -n "$NAMESPACE" -l "$SELECTOR" --sort-by=.metadata.creationTimestamp -o name
  if "${KUBECTL[@]}" get pods -n "$NAMESPACE" -l "$SELECTOR" --sort-by=.metadata.creationTimestamp -o name > "$raw" 2> "$err"; then
    POD=$(awk 'NF{v=$0} END{gsub(/^pod\//,"",v); print v}' "$raw")
    [[ -n "$POD" ]] && record_capability pod-selection collected "selected (identifier omitted)" || record_error pod-selection "没有匹配 selector 的 Pod"
  else
    record_error pod-selection "$(cat "$err")"
  fi
  rm -f "$raw" "$err"
}

if [[ -z "$POD" ]]; then get_pod_name; fi
set_redaction_ids

# Cluster metadata and RBAC capability checks are read-only.  Secret is never
# included in this list, and no command below contains the word get secret.
capture_json cluster-version "${KUBECTL[@]}" version -o json
for resource in pods pods/log pods/exec events nodes configmaps statefulsets; do
  capture_text "capabilities/auth-can-i-${resource//\//_}" "${KUBECTL[@]}" auth can-i get "$resource" -n "$NAMESPACE"
done
capture_text capabilities/auth-can-i-metrics-pods "${KUBECTL[@]}" auth can-i get pods.metrics.k8s.io -n "$NAMESPACE"

if [[ -n "$POD" ]]; then
  # The jsonpath expressions return only names/UIDs; they do not read env or Secret values.
  POD_UID=$("${KUBECTL[@]}" get pod "$POD" -n "$NAMESPACE" -o jsonpath='{.metadata.uid}' 2>/dev/null || true)
  NODE_NAME=$("${KUBECTL[@]}" get pod "$POD" -n "$NAMESPACE" -o jsonpath='{.spec.nodeName}' 2>/dev/null || true)
  if [[ -z "$CONTAINER" ]]; then
    CONTAINER=$("${KUBECTL[@]}" get pod "$POD" -n "$NAMESPACE" -o jsonpath='{.spec.containers[0].name}' 2>/dev/null || true)
  fi
  set_redaction_ids
  capture_json pod.json "${KUBECTL[@]}" get pod "$POD" -n "$NAMESPACE" -o json
  capture_text pod-describe.txt "${KUBECTL[@]}" describe pod "$POD" -n "$NAMESPACE"
  if [[ -n "$POD_UID" ]]; then
    capture_json pod-events.json "${KUBECTL[@]}" get events -n "$NAMESPACE" --field-selector "involvedObject.uid=$POD_UID" -o json
  else
    capture_json pod-events.json "${KUBECTL[@]}" get events -n "$NAMESPACE" -o json
  fi
else
  POD_UID=""
  NODE_NAME=""
  printf '{"collection_error":"pod-not-found"}\n' > "$RESULT_DIR/pod.json"
  : > "$RESULT_DIR/pod-describe.txt"
  printf '{"collection_error":"pod-not-found"}\n' > "$RESULT_DIR/pod-events.json"
fi

capture_json statefulset.json "${KUBECTL[@]}" get statefulset analytics-site -n "$NAMESPACE" -o json
capture_json configmap.json "${KUBECTL[@]}" get configmap analytics-site-config -n "$NAMESPACE" -o json

if [[ -n "$NODE_NAME" ]]; then
  capture_json node.json "${KUBECTL[@]}" get node "$NODE_NAME" -o json
  capture_text node-describe.txt "${KUBECTL[@]}" describe node "$NODE_NAME"
  capture_json node-events.json "${KUBECTL[@]}" get events --all-namespaces --field-selector "involvedObject.kind=Node,involvedObject.name=$NODE_NAME" -o json
else
  printf '{"collection_error":"node-not-found"}\n' > "$RESULT_DIR/node.json"
  : > "$RESULT_DIR/node-describe.txt"
  printf '{"collection_error":"node-not-found"}\n' > "$RESULT_DIR/node-events.json"
fi

if [[ -n "$POD" ]]; then
  capture_text top-pod.txt "${KUBECTL[@]}" top pod "$POD" -n "$NAMESPACE" --containers --no-headers
  if [[ -n "$NODE_NAME" ]]; then capture_text top-node.txt "${KUBECTL[@]}" top node "$NODE_NAME" --no-headers; fi
else
  : > "$RESULT_DIR/top-pod.txt"
  : > "$RESULT_DIR/top-node.txt"
fi

if [[ -n "$POD" && -n "$CONTAINER" ]]; then
  LOG_ARGS=(--timestamps --tail="$TAIL_LINES" --limit-bytes="$MAX_LOG_BYTES")
  [[ -n "$SINCE" ]] && LOG_ARGS+=(--since="$SINCE")
  capture_log "${CONTAINER}-current" "${KUBECTL[@]}" logs "$POD" -n "$NAMESPACE" -c "$CONTAINER" "${LOG_ARGS[@]}"
  capture_log "${CONTAINER}-previous" "${KUBECTL[@]}" logs "$POD" -n "$NAMESPACE" -c "$CONTAINER" --previous "${LOG_ARGS[@]}"
else
  record_error logs "未找到 Pod 或容器，跳过 current/previous logs"
fi

if [[ "$NO_EXEC" -eq 0 && -n "$POD" && -n "$CONTAINER" ]]; then
  # Fixed paths only.  This intentionally avoids sh -c, env, /proc/1/environ,
  # application directories, projected tokens, and the runtime config file.
  for path in \
      /proc/1/cgroup /proc/1/status \
      /proc/pressure/memory /proc/pressure/cpu /proc/pressure/io \
      /sys/fs/cgroup/memory.current /sys/fs/cgroup/memory.max /sys/fs/cgroup/memory.peak \
      /sys/fs/cgroup/memory.events /sys/fs/cgroup/memory.stat /sys/fs/cgroup/memory.swap.current \
      /sys/fs/cgroup/memory.swap.max /sys/fs/cgroup/cpu.max /sys/fs/cgroup/cpu.stat \
      /sys/fs/cgroup/cpu.pressure /sys/fs/cgroup/memory.pressure /sys/fs/cgroup/io.pressure \
      /sys/fs/cgroup/io.stat /sys/fs/cgroup/io.max \
      /sys/fs/cgroup/memory/memory.usage_in_bytes /sys/fs/cgroup/memory/memory.limit_in_bytes \
      /sys/fs/cgroup/memory/memory.max_usage_in_bytes /sys/fs/cgroup/memory/memory.failcnt \
      /sys/fs/cgroup/memory/memory.stat; do
    file_name=$(printf '%s' "$path" | tr '/' '_')
    capture_text "cgroup/${file_name}.txt" "${KUBECTL[@]}" exec "$POD" -n "$NAMESPACE" -c "$CONTAINER" -- cat "$path"
  done
  : > "$RESULT_DIR/filesystem.txt"
  : > "$RESULT_DIR/filesystem-inodes.txt"
  : > "$RESULT_DIR/filesystem-stat.txt"
  for mount in / /tmp /data /data/spill; do
    mount_name=$(printf '%s' "$mount" | tr '/' '_')
    capture_text "filesystem/${mount_name}.txt" "${KUBECTL[@]}" exec "$POD" -n "$NAMESPACE" -c "$CONTAINER" -- df -P "$mount"
    cat "$RESULT_DIR/filesystem/${mount_name}.txt" >> "$RESULT_DIR/filesystem.txt"
    capture_text "filesystem-inodes/${mount_name}.txt" "${KUBECTL[@]}" exec "$POD" -n "$NAMESPACE" -c "$CONTAINER" -- df -P -i "$mount"
    cat "$RESULT_DIR/filesystem-inodes/${mount_name}.txt" >> "$RESULT_DIR/filesystem-inodes.txt"
    capture_text "filesystem-stat/${mount_name}.txt" "${KUBECTL[@]}" exec "$POD" -n "$NAMESPACE" -c "$CONTAINER" -- stat -c '%n mode=%a size=%s mtime=%Y' "$mount"
    cat "$RESULT_DIR/filesystem-stat/${mount_name}.txt" >> "$RESULT_DIR/filesystem-stat.txt"
  done
  if ((INCLUDE_DU)); then
    : > "$RESULT_DIR/filesystem-du.txt"
    for mount in /tmp /data/spill; do
      mount_name=$(printf '%s' "$mount" | tr '/' '_')
      capture_text "filesystem-du/${mount_name}.txt" "${KUBECTL[@]}" exec "$POD" -n "$NAMESPACE" -c "$CONTAINER" -- du -x -s --block-size=1 "$mount"
      cat "$RESULT_DIR/filesystem-du/${mount_name}.txt" >> "$RESULT_DIR/filesystem-du.txt"
    done
  fi
  # The guard file is designed by new-api to contain resource samples and warm
  # outcomes.  It is not a secret, but still passes through log redaction.
  capture_text warm-resource.txt "${KUBECTL[@]}" exec "$POD" -n "$NAMESPACE" -c "$CONTAINER" -- cat /data/warm-resource.json
else
  record_capability exec read-skipped "--no-exec or Pod/container unavailable"
fi

if [[ -n "$PORTAL_URL" ]]; then
  # GET only, no Authorization header, no cookie, no port-forward, and no
  # URL with query/userinfo was accepted above.
  if command -v curl >/dev/null 2>&1; then
    capture_json portal-preaggregates.json curl --fail --silent --show-error --max-time 10 --request GET "${PORTAL_URL%/}/preaggregates"
  else
    record_error portal-preaggregates "找不到 curl，未访问 Portal"
  fi
else
  record_capability portal-preaggregates skipped "未提供 --portal-url；不自动 port-forward 或携带凭据"
fi

"$PYTHON" "$DERIVER" "$RESULT_DIR" || record_error derive "summary/probes/resources 推导失败"

"$PYTHON" - "$RESULT_DIR" "$LABEL" "$NAMESPACE" "$SELECTOR" "$POD" "$CONTAINER" "$NODE_NAME" "$KUBE_CONTEXT" "$NO_EXEC" "$INCLUDE_DU" "$KEEP_IDENTIFIERS" "$PORTAL_URL" "$MAX_LOG_BYTES" "$TAIL_LINES" <<'PY'
import hashlib, json, pathlib, sys, datetime

root = pathlib.Path(sys.argv[1])
label, namespace, selector, pod, container, node, context = sys.argv[2:9]
no_exec, include_du, keep_ids, portal_url = sys.argv[9:13]
max_log_bytes, tail_lines = sys.argv[13:15]
def stable(value):
    return "<id:" + hashlib.sha256(value.encode("utf-8", "replace")).hexdigest()[:12] + ">"
if keep_ids != "1":
    namespace, selector, pod, container, node = [stable(value) if value else value
                                                for value in (namespace, selector, pod, container, node)]
capabilities = []
cap = root / "capability-matrix.tsv"
if cap.exists():
    for line in cap.read_text(encoding="utf-8", errors="replace").splitlines():
        parts = line.split("\t", 2)
        if len(parts) == 3:
            capabilities.append({"name": parts[0], "status": parts[1], "detail": parts[2]})
manifest = {
    "schema": "analytics-site-k3s-diagnostic/v1",
    "collector": "diagnose-analytics-k3s.sh",
    "collected_at_utc": datetime.datetime.now(datetime.timezone.utc).isoformat(),
    "label": label or "unlabeled",
    "target": {"namespace": namespace, "selector": selector, "pod": pod, "container": container,
               "node": node, "context_supplied": bool(context)},
    "limits": {"max_log_bytes": int(max_log_bytes), "tail_lines": int(tail_lines),
                "exec_skipped": no_exec == "1", "du_included": include_du == "1"},
    "redaction": {"version": "redact-v1", "identifiers_anonymized": keep_ids != "1",
                  "secret_values_read": False, "raw_temporary_files_removed": True},
    "source_reference": {
        "repository": "ripotala2024/new-api", "branch": "main",
        "main_commit": "f26fca54cc3aa3eef1c3c53cf12c0207036eebd2",
        "configmap_path": "analytics-site/deploy/k3s/configmap.yaml",
        "configmap_blob_sha": "539b3dfe7896dc81125b60c88fcf7daafdbdc497",
        "admin_cache_path": "analytics-site/internal/mirror/admin_cache.go",
        "admin_cache_blob_sha": "93484cb4ea5b65741e23dcc316869a86fb28bbd0",
        "statefulset_path": "analytics-site/deploy/k3s/statefulset.yaml",
        "statefulset_blob_sha": "a0fd2b7f58b877711e6dd93bf0b5836258de4be5",
        "warm_guard_path": "analytics-site/internal/mirror/warm_resource_guard.go",
        "warm_guard_blob_sha": "22567042ab1940895938e8b984369fc63bee2ff4",
        "resource_linux_path": "analytics-site/internal/mirror/resource_linux.go",
        "resource_linux_blob_sha": "a75442c83cbb7fb1d518efb4e0f27c76a97d9184",
    },
    "read_only_contract": {
        "allowed_kubectl_operations": ["get", "describe", "logs", "exec", "auth can-i", "version", "top"],
        "forbidden_operations": ["apply", "patch", "create", "replace", "delete", "rollout", "restart", "set", "scale"],
        "forbidden_resources": ["secrets", "configmaps other than analytics-site-config"],
        "exec_allowlist": ["cat fixed cgroup/proc/pressure/warm-resource paths", "df -P and df -P -i fixed paths", "stat fixed paths", "optional du fixed paths"],
        "portal_access": "GET /preaggregates only, if explicitly supplied; no auth and no port-forward",
    },
    "capabilities": capabilities,
    "expected_runtime_baseline": {
        "duckdb_engine_budget_mb": 400, "duckdb_budget_is_rss_limit": False,
        "auto_warm_enabled": True, "history_warm_days": 60,
        "pod_memory_limit": "1Gi", "pod_ephemeral_storage_limit": "512Mi",
        "tmp_emptydir_size_limit": "128Mi", "data_mount": "/data (hostPath)",
        "warm_job_timeout": "5m", "healthz": "liveness/startup", "readyz": "Redis readiness",
    },
    "portal_url_supplied": bool(portal_url),
}
(root / "manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
PY

if ((KEEP_IDENTIFIERS)); then
  DISPLAY_NAMESPACE="$NAMESPACE"
  DISPLAY_POD="${POD:-未找到}"
else
  hash_identifier() { printf '%s' "$1" | sha256sum | cut -c1-12; }
  DISPLAY_NAMESPACE="<id:$(hash_identifier "$NAMESPACE")>"
  DISPLAY_POD="${POD:-未找到}"
  if [[ -n "${POD:-}" ]]; then DISPLAY_POD="<id:$(hash_identifier "$POD")>"; fi
fi

cat > "$RESULT_DIR/README.md" <<EOF
# Analytics-site K3s 只读诊断结果

- 标签：${LABEL:-unlabeled}
- 采集时间（UTC）：$timestamp
- 目标命名空间：$DISPLAY_NAMESPACE
- 目标 Pod：$DISPLAY_POD
- 结果已脱敏；没有调用 Secret API，也没有读取进程环境、kubeconfig、投射 token 或运行时加密配置。

## 判因口径

\`summary.json\` 会把证据分成 \`oom\`、\`eviction\`、\`probe_failure\`、\`application_crash\`、\`sigkill_or_unknown\`、\`unknown\`。单独的退出码 137 或 \`CrashLoopBackOff\` 不会直接等同于 OOM；需要 OOMKilled、cgroup \`oom/oom_kill\`、节点 OOM/压力事件等证据。

## 与当前源码基线对照

当前基线为 \`new-api/main@$SOURCE_COMMIT\`：ConfigMap 的 400 MB 是 DuckDB 单引擎预算，不是 RSS 上限；默认自动预热回看 60 天。StatefulSet 默认内存 limit 为 1 GiB，\`/tmp\` emptyDir 为 128 MiB，DuckDB spill 位于 \`/data/spill\`，而 \`/data\` 是 hostPath。预热每个目标有 5 分钟上下文，资源守护会按 cgroup pressure/working set 暂停或取消。

## 主要文件

- \`summary.json\`：自动分类、终止证据、固定日志错误码计数。
- \`pod.json\`、\`statefulset.json\`、\`configmap.json\`：脱敏的声明与状态。
- \`pod-events.json\`、\`node-events.json\`、\`*-describe.txt\`：探针、驱逐、节点压力和调度线索。
- \`logs/*-current.log\`、\`logs/*-previous.log\`：有上限且脱敏的日志。
- \`cgroup/\`、\`cgroup.json\`、\`filesystem.txt\`、\`filesystem-inodes.txt\`：内存/CPU/IO cgroup、pressure、临时盘字节/ inode 和挂载点信息。
- \`warm-resource.txt\`：若容器可 exec，读取 \`/data/warm-resource.json\` 的脱敏资源守护状态。
- \`config-effective.json\`：ConfigMap 默认值和“Portal 持久化覆盖未知”标记；不会解密或读取 runtime.json。
- \`manifest.json\`、\`capability-matrix.tsv\`：源码基线、采集边界、权限缺口和失败项。

请将两个机器的结果目录或 \`.tar.gz\` 交给 \`compare-results.py\`，不要单独发送未确认的日志原文。
EOF

find "$RESULT_DIR" -type f ! -path '*/.tmp/*' -exec chmod 600 {} +
rm -rf "$TMP_DIR"

if command -v sha256sum >/dev/null 2>&1; then
  (cd "$RESULT_DIR" && find . -type f ! -name checksums.sha256 -print0 | sort -z | xargs -0 sha256sum) > "$RESULT_DIR/checksums.sha256"
  chmod 600 "$RESULT_DIR/checksums.sha256"
fi

BUNDLE="$OUT_ROOT/${base}.tar.gz"
tar -C "$OUT_ROOT" -czf "$BUNDLE" "$base"
chmod 600 "$BUNDLE"
printf '结果目录：%s\n结果包：%s\n' "$RESULT_DIR" "$BUNDLE"
