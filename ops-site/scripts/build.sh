#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."

# 铁律 6 静态扫描：告警必经 dispatcher（Story 0.7）
bash ./scripts/check_alert_dispatcher_only.sh
# 铁律 3 静态扫描：禁止在 cron 包外使用 time.NewTicker / time.Tick（Story 0.5）
bash ./scripts/check_no_ticker.sh
# 铁律 7 静态扫描：禁 AutoMigrate
bash ./scripts/check_no_automigrate.sh
# 铁律 5 静态扫描：业务 secret 不准从 env 直读（Story 0.4）
bash ./scripts/check_no_secret_env_read.sh
# 铁律 4 静态扫描：写主站必经 writeWithAudit（Story 0.4）
bash ./scripts/check_audit_before_write.sh
# 铁律 §11.1 静态扫描：adminclient 写动作前必有 audit.Write（Story 0.6）
bash ./scripts/check_audit_not_bypassed.sh
# 铁律 8 静态扫描：auth middleware 不可绕过（Story 0.8）
bash ./scripts/check_auth_middleware.sh

echo "==> Installing and building Web SPA..."
cd web
npm ci
npm run build

echo "==> Syncing Web SPA dist to Go embed directory..."
cd ..
rm -rf internal/shell/server/static/app
mkdir -p internal/shell/server/static/app
cp web/dist/index.html internal/shell/server/static/app/index.html
cp -r web/dist/assets internal/shell/server/static/app/
# 旧 Feature 页面的共享样式层是独立产物（vite.config.ts 的 legacy-styles 入口），
# 与 SPA 自身样式分开，SPA 改版不影响仍在 iframe 中的旧页面。
TAILWIND_CSS=web/dist/tailwind.css
if [[ ! -s "${TAILWIND_CSS}" ]]; then
  echo "Legacy Tailwind stylesheet not found: ${TAILWIND_CSS}" >&2
  exit 1
fi
cp "${TAILWIND_CSS}" internal/shell/server/static/tailwind.css
bash ./scripts/check_tailwind_layer.sh

echo "==> Building Go binary..."
mkdir -p bin
go build -o bin/ops-site ./cmd/ops-site

echo "==> Done! Binary: bin/ops-site"
