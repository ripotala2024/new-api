#!/usr/bin/env bash
# 由 ddl/*.sql 生成 ConfigMap，保证 manifest 里的 SQL 与源文件一致。
set -euo pipefail
cd "$(dirname "$0")"
kubectl create configmap ch-ddl \
  --namespace log-site \
  --from-file=ddl/ \
  --dry-run=client -o yaml > 20_ddl-configmap.yaml
echo "已生成 20_ddl-configmap.yaml"
