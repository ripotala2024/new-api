#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."

# 铁律 7 静态扫描：禁 AutoMigrate
bash ./scripts/check_no_automigrate.sh

echo "==> Building frontend..."
cd web
bun run build

echo "==> Syncing frontend dist to internal/server/web_dist..."
cd ..
rm -rf internal/server/web_dist/*
cp -r web/dist/* internal/server/web_dist/
touch internal/server/web_dist/.gitkeep

echo "==> Building Go binary..."
mkdir -p bin
go build -o bin/ops-site ./cmd/ops-site

echo "==> Done! Binary: bin/ops-site"
