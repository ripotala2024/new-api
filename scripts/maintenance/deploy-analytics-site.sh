#!/usr/bin/env bash
# Deploy analytics-site into an explicitly selected existing New API namespace.
# Default renders standalone manifests only. Never creates Secrets or changes PG/New API.
set -euo pipefail
namespace= image= node= host_path= secret= port=3004 name=analytics-site apply=0
usage(){ cat <<'HELP'
Usage: deploy-analytics-site.sh --namespace newapi-master --image IMAGE --node HOSTNAME --host-path /data/analytics-site --secret SECRET [--port 3004] [--name analytics-site] [--apply]
Default: print YAML from analytics-site/deploy/k3s/ only, no cluster writes.
Copy the rendered output into Kuboard, or edit the independent YAML files directly.
Precreate host directory owned by UID/GID 65532, mode 0700.
Secret must contain read-only PG DSN, Redis URL/namespace, admin password, site identity,
and any optional COS, ranking, log-compat or embedding credentials. Redis is not created.
Use a fresh name/hostPath for new deployments; do not replace an existing PVC StatefulSet.
HELP
}
while (($#)); do
 case "$1" in
  --namespace|--image|--node|--host-path|--secret|--port|--name)
   (($#>=2)) || { usage >&2; exit 2; }
   case "$1" in --namespace) namespace=$2;; --image) image=$2;; --node) node=$2;; --host-path) host_path=$2;; --secret) secret=$2;; --port) port=$2;; --name) name=$2;; esac
   shift 2;;
  --apply) apply=1;shift;;
  -h|--help) usage;exit 0;;
  *) usage >&2;exit 2;;
 esac
done
dns='^[a-z0-9]([a-z0-9-]*[a-z0-9])?$'
[[ $namespace =~ $dns && $name =~ $dns && $secret =~ $dns && ${#namespace} -le 63 && ${#name} -le 63 && ${#secret} -le 63 ]] || { echo 'invalid namespace/name/secret' >&2;exit 2; }
[[ $image =~ ^[A-Za-z0-9][A-Za-z0-9._:/@-]*$ && $node =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]] || { echo 'invalid image/node' >&2;exit 2; }
[[ $host_path =~ ^/[A-Za-z0-9_./-]+$ && $host_path != */../* && $host_path != */.. && $host_path != / && $host_path != /data ]] || { echo 'use a dedicated absolute host directory' >&2;exit 2; }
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
command -v kubectl >/dev/null
kubectl get namespace "$namespace" -o name >/dev/null
kubectl -n "$namespace" get secret "$secret" -o name >/dev/null
kubectl get node -l "kubernetes.io/hostname=$node" -o name | grep -q '^node/'
# Refuse to convert existing storage layout, node, or selector implicitly.
existing=$(kubectl -n "$namespace" get statefulset "$name" --ignore-not-found -o jsonpath='{.spec.template.spec.volumes[?(@.name=="data")].hostPath.path}')
if kubectl -n "$namespace" get statefulset "$name" -o name >/dev/null 2>&1;then
 [[ $existing == "$host_path" ]] || { echo 'existing storage differs; use a new name or explicit migration' >&2;exit 1; }
 old_node=$(kubectl -n "$namespace" get statefulset "$name" -o jsonpath='{.spec.template.spec.nodeSelector.kubernetes\.io/hostname}')
 [[ $old_node == "$node" ]] || { echo 'existing node differs; migrate explicitly' >&2;exit 1; }
fi
printf '%s\n' "$manifest" | kubectl apply --dry-run=server -f - >/dev/null
printf '%s\n' "$manifest" | kubectl apply -f -
echo "Submitted $namespace/$name; inspect rollout and verify snapshot/PG coverage before any cutover." >&2
