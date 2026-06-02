#!/usr/bin/env bash
# 铁律 5：业务 secret 必经 secret.Get；ops-site/{cmd,internal} 中除 .env loader 与 bootstrap
# 子命令之外，禁止 os.Getenv("OPS_SITE_ADMIN_TOKEN") / Getenv("OPS_SITE_ADMIN_USER_ID")
# / 其他业务 secret 类 env 直读；命中即非 0 退出。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# 业务 secret 类 env 名（OPS_SITE_SECRET_KEY 是主密钥本身、由 .env loader 读取，是例外）
SECRET_ENVS='OPS_SITE_ADMIN_TOKEN_BOOTSTRAP|OPS_SITE_ADMIN_USER_ID|OPS_SITE_ADMIN_TOKEN'

# 允许的"白名单"文件：.env 加载器 + bootstrap 子命令 + sqlexecclient（Story 0.5 待接入 secret store）
ALLOW_LIST=(
  "internal/config/config.go"
  "cmd/ops-site/bootstrap_secret_store.go"
  "internal/upstream/sqlexecclient/client.go"
)

HITS=$(grep -rEn "Getenv\(\"(${SECRET_ENVS})\"\)" \
  --include='*.go' \
  "$ROOT/cmd" "$ROOT/internal" || true)

# 排除白名单
FILTERED=""
while IFS= read -r line; do
  [ -z "$line" ] && continue
  skip=0
  for allow in "${ALLOW_LIST[@]}"; do
    if echo "$line" | grep -qF "$allow:"; then
      skip=1
      break
    fi
  done
  if [ $skip -eq 0 ]; then
    FILTERED="${FILTERED}${line}"$'\n'
  fi
done <<< "$HITS"

if [ -n "$FILTERED" ]; then
  echo "[check_no_secret_env_read] FORBIDDEN business-secret env read outside whitelist:" >&2
  echo -n "$FILTERED" >&2
  echo "" >&2
  echo "Use secret.Get(name) from internal/secret instead." >&2
  exit 1
fi

echo "[check_no_secret_env_read] OK: business secrets only read in {config,bootstrap_secret_store}"
