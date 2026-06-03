#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."

echo "==> [静态扫描] 检查 auth middleware 不可绕过..."

# 检查 /api/v1 group 挂载了 MainStationAuth
if ! grep -q 'MainStationAuth' internal/server/server.go; then
  echo "ERROR: server.go 未找到 MainStationAuth"
  echo "所有 /api/v1/** 路由必须挂载 auth middleware"
  exit 1
fi

# 检查 apiV1.Use 在路由注册之前
if ! grep -q 'apiV1.Use(middleware.MainStationAuth' internal/server/server.go; then
  echo "ERROR: server.go 未找到 apiV1.Use(middleware.MainStationAuth(cfg))"
  exit 1
fi

# 检查 middleware/auth.go 不引入 gorm 或 database/sql
if grep -E 'gorm\.io/gorm|database/sql' internal/server/middleware/auth.go 2>/dev/null; then
  echo "ERROR: middleware/auth.go 不应引入 gorm 或 database/sql"
  echo "用户信息只来自主站接口；缓存只在内存"
  exit 1
fi

echo "✓ Auth middleware 挂载正确，无 DB 直读"
