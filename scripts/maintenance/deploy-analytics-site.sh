#!/usr/bin/env bash
# Deploy analytics-site into an explicitly selected existing New API namespace.
# Dry-run prints the manifest only. Never creates Secrets or changes PG/New API.
set -euo pipefail
namespace= image= node= host_path= secret= port=3004 name=analytics-site apply=0
usage(){ cat <<'HELP'
Usage: deploy-analytics-site.sh --namespace newapi-master --image IMAGE --node HOSTNAME --host-path /data/analytics-site --secret SECRET [--port 3004] [--name analytics-site] [--apply]
Default: print YAML only, no cluster writes.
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
render(){ cat <<EOF
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: $name
  namespace: $namespace
spec:
  serviceName: $name
  replicas: 1
  selector:
    matchLabels: {app: $name}
  template:
    metadata:
      labels: {app: $name}
    spec:
      nodeSelector:
        kubernetes.io/hostname: "$node"
      terminationGracePeriodSeconds: 60
      securityContext: {runAsNonRoot: true, runAsUser: 65532, runAsGroup: 65532}
      containers:
      - name: analytics
        image: "$image"
        args: ["serve"]
        ports:
        - {name: http, containerPort: $port}
        envFrom:
        - secretRef: {name: $secret}
        env:
        - {name: ANALYTICS_MODE, value: mirror}
        - {name: ANALYTICS_MIRROR_ACK, value: isolated-readonly}
        - {name: ANALYTICS_DATA_DIR, value: /data}
        - {name: ANALYTICS_RESTORE_CONTROL_DIR, value: /data}
        - {name: ANALYTICS_CONFIG_DIR, value: /data/.runtime-config}
        - {name: ANALYTICS_LISTEN, value: ":$port"}
        - {name: ANALYTICS_SYNC_INTERVAL_SECONDS, value: "120"}
        - {name: ANALYTICS_IO_BYTES_PER_SEC, value: "4000000"}
        resources:
          requests: {cpu: "1", memory: "1Gi"}
          limits: {cpu: "1", memory: "1Gi"}
        securityContext:
          allowPrivilegeEscalation: false
          readOnlyRootFilesystem: true
          capabilities: {drop: ["ALL"]}
        volumeMounts:
        - {name: data, mountPath: /data}
        - {name: tmp, mountPath: /tmp}
        livenessProbe:
          httpGet: {path: /healthz, port: http}
          initialDelaySeconds: 10
          periodSeconds: 15
        readinessProbe:
          httpGet: {path: /healthz, port: http}
          periodSeconds: 10
      volumes:
      - name: data
        hostPath: {path: "$host_path", type: Directory}
      - name: tmp
        emptyDir: {sizeLimit: 128Mi}
---
apiVersion: v1
kind: Service
metadata:
  name: $name
  namespace: $namespace
spec:
  type: ClusterIP
  selector: {app: $name}
  ports:
  - {name: http, port: $port, targetPort: http}
EOF
}
if ((apply==0));then render;exit 0;fi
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
render | kubectl apply --dry-run=server -f - >/dev/null
render | kubectl apply -f -
echo "Submitted $namespace/$name; inspect rollout and verify snapshot/PG coverage before any cutover." >&2
