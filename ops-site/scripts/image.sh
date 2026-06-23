#!/usr/bin/env bash
# 构建并推送 ops-site 镜像。复用仓库根 .env 的 registry 配置。
set -euo pipefail

cd "$(dirname "$0")/.."          # 进入 ops-site/
ROOT_ENV="../.env"               # 仓库根 .env

if [[ -f "$ROOT_ENV" ]]; then
  set -a; source "$ROOT_ENV"; set +a
fi

REGISTRY_URL="${REGISTRY_URL:?REGISTRY_URL 未配置(根 .env)}"
REGISTRY_NAMESPACE="${REGISTRY_NAMESPACE:?REGISTRY_NAMESPACE 未配置(根 .env)}"
TAG="${OPS_SITE_IMAGE_TAG:-latest}"
IMAGE="${REGISTRY_URL}/${REGISTRY_NAMESPACE}/ops-site:${TAG}"

echo "==> 构建镜像: ${IMAGE}"
docker build -t "${IMAGE}" .

echo "==> 推送镜像: ${IMAGE}"
docker push "${IMAGE}"

echo "==> 完成: ${IMAGE}"
