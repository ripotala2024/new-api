#!/usr/bin/env bash
# Deploy analytics-site into an explicitly selected existing New API namespace.
# Default renders standalone manifests only. Never creates Secrets or changes PG/New API.
set -euo pipefail
namespace= image= node= host_path=/data/analytics-site secret= context= config= port=3004 name=analytics-site apply=0
usage(){ cat <<'HELP'
Usage: deploy-analytics-site.sh --namespace newapi-master --image IMAGE --node HOSTNAME --secret SECRET [--port 3004] [--name analytics-site] [--config CONFIGMAP] [--apply --context VERIFIED_CONTEXT]
Default: print YAML from analytics-site/deploy/k3s/ only, no cluster writes.
Copy the rendered output into Kuboard, or edit the independent YAML files directly.
Precreate host directory owned by UID/GID 65532, mode 0700.
Pre-create the ConfigMap (including stable source ID) and the Secret (read-only PG DSN, Redis URL/namespace, admin password, master key).
Optional Redis, Ingress, ConfigMap and Secrets are managed separately. --apply only creates fresh workloads/services and requires a digest image.
Use a fresh name/hostPath for new deployments; do not replace an existing PVC StatefulSet.
HELP
}
while (($#)); do
 case "$1" in
  --namespace|--image|--node|--host-path|--secret|--port|--name|--config|--context)
   (($#>=2)) || { usage >&2; exit 2; }
   case "$1" in --namespace) namespace=$2;; --image) image=$2;; --node) node=$2;; --host-path) host_path=$2;; --secret) secret=$2;; --port) port=$2;; --name) name=$2;; --config) config=$2;; --context) context=$2;; esac
   shift 2;;
  --apply) apply=1;shift;;
  -h|--help) usage;exit 0;;
  *) usage >&2;exit 2;;
 esac
done
config=${config:-$name-config}
headless=$name-headless
dns='^[a-z0-9]([a-z0-9-]*[a-z0-9])?$'
[[ $namespace =~ $dns && $name =~ $dns && $secret =~ $dns && $config =~ $dns && ${#namespace} -le 63 && ${#headless} -le 63 && ${#secret} -le 63 && ${#config} -le 63 ]] || { echo 'invalid namespace/name/secret' >&2;exit 2; }
[[ $image =~ ^[A-Za-z0-9][A-Za-z0-9._:/@-]*$ && $node =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]] || { echo 'invalid image/node' >&2;exit 2; }
[[ $host_path == /data/analytics-site ]] || { echo "host path is fixed at /data/analytics-site" >&2;exit 2; }
[[ $port =~ ^[1-9][0-9]{0,4}$ ]] && ((port<=65535)) || { echo 'invalid port' >&2;exit 2; }
# Ordinary, independently usable YAML is the single source of truth.
script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
manifest_dir="$script_dir/../../analytics-site/deploy/k3s"
render(){
 local file rendered
 for file in statefulset.yaml service.yaml; do
  rendered=$(sed \
   -e "s|analytics-site # render:name$|\"$name\"|" \
   -e "s|newapi-master # render:namespace$|\"$namespace\"|" \
   -e "s|\"replace-with-node-hostname\" # render:node$|\"$node\"|" \
   -e "s|\"registry.example.invalid/new-api/analytics-site:replace-me\" # render:image$|\"$image\"|" \
   -e "s|analytics-site-mirror # render:secret$|\"$secret\"|" \
   -e "s|analytics-site-config # render:config$|\"$config\"|" \
   -e "s|analytics-site-headless # render:headless$|\"$headless\"|" \
   -e "s|3004 # render:port$|$port|" \
   -e "s|\":3004\" # render:listen$|\":$port\"|" \
   -e "s|\"/data/analytics-site\" # render:host-path$|\"$host_path\"|" \
   "$manifest_dir/$file") || return 1
  if [[ $rendered == *'# render:'* ]]; then
   echo "unresolved deployment marker in $file" >&2; return 1
  fi
  if [[ $file == service.yaml ]]; then printf '%s\n' '---'; fi
  printf '%s\n' "$rendered"
 done
}
manifest=$(render)
if ((apply==0));then printf '%s\n' "$manifest";exit 0;fi
# Online mode is create-only. A failed API call or a name collision stops it.
[[ -n $context && $image =~ @sha256:[a-f0-9]{64}$ && $image != registry.example.invalid/* ]] || { echo '--apply requires explicit --context and a real digest-pinned image' >&2;exit 2; }
command -v kubectl >/dev/null
k=(kubectl --context "$context")
kn=("${k[@]}" --namespace "$namespace")
"${k[@]}" get namespace "$namespace" -o name >/dev/null
"${kn[@]}" get secret "$secret" -o name >/dev/null
"${kn[@]}" get configmap "$config" -o name >/dev/null
nodes=$("${k[@]}" get node -l "kubernetes.io/hostname=$node" -o name)
[[ $nodes == node/* && $nodes != *$'\n'* ]] || { echo 'expected exactly one matching node' >&2;exit 1; }
for resource in "statefulset/$name" "deployment/$name" "service/$name" "service/$headless"; do
 existing=$("${kn[@]}" get "$resource" --ignore-not-found -o name)
 [[ -z $existing ]] || { echo 'name collision: review the existing deployment manually' >&2;exit 1; }
done
printf '%s\n' "$manifest" | "${kn[@]}" create --dry-run=server -f - >/dev/null
printf '%s\n' "$manifest" | "${kn[@]}" create -f -
echo "Submitted $context/$namespace/$name; inspect actual rollout and verify snapshot/PG coverage before cutover." >&2
