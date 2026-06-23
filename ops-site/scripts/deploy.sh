#!/usr/bin/env bash
# 部署 ops-site 到 k8s。基础资源→工作负载→入口，按序 apply。
set -euo pipefail

cd "$(dirname "$0")/.."
ROOT_ENV="../.env"
[[ -f "$ROOT_ENV" ]] && { set -a; source "$ROOT_ENV"; set +a; }

NS="ops-site"
TAG="${OPS_SITE_IMAGE_TAG:-latest}"
IMAGE="${REGISTRY_URL:?}/${REGISTRY_NAMESPACE:?}/ops-site:${TAG}"

echo "==> apply 基础资源"
kubectl apply -f deploy/k8s/namespace.yaml
kubectl apply -f deploy/k8s/configmap.yaml
kubectl apply -f deploy/k8s/pvc.yaml

if ! kubectl -n "$NS" get secret ops-site-secrets >/dev/null 2>&1; then
  echo "!! 未发现 Secret ops-site-secrets，请先注入真值(勿用 secret.example.yaml 占位)。"
  echo "   参考: kubectl -n $NS create secret generic ops-site-secrets --from-literal=..."
  exit 1
fi

echo "==> apply 工作负载与入口"
kubectl apply -f deploy/k8s/deployment.yaml
kubectl apply -f deploy/k8s/service.yaml
kubectl apply -f deploy/k8s/ingress.yaml

echo "==> 设置镜像: ${IMAGE}"
kubectl -n "$NS" set image deployment/ops-site ops-site="${IMAGE}"

echo "==> 等待 rollout"
kubectl -n "$NS" rollout status deployment/ops-site --timeout=120s
echo "==> 完成"
