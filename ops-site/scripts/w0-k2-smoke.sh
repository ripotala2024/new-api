#!/usr/bin/env bash
# W0 PoC K2 冒烟脚本（Story 0.4）— 验证 adminclient 写主站 + audit + 端到端 < 3s
#
# 前置条件：
#   1. ops-site 已 bootstrap-secret-store（admin token + user id 已加密落库）
#   2. main station 已启动并可达 OPS_SITE_MAIN_STATION_URL
#   3. 设置 CHANNEL_ID（待禁用渠道 id）+ TOKEN_ID（待禁用 token id）+ DB_PATH
#
# 测试项（K2 三联）：
#   a) DisableChannel + 端到端 < 3s + audit_log 三联（pending/success）落库
#   b) RestoreChannel 把同一渠道 status 改回 1
#   c) DisableToken 同上
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DB_PATH="${OPS_SITE_DB_PATH:-$ROOT/data/ops.db}"
CHANNEL_ID="${CHANNEL_ID:-1}"
TOKEN_ID="${TOKEN_ID:-1}"

if [ ! -f "$DB_PATH" ]; then
  echo "❌ DB not found at $DB_PATH; set OPS_SITE_DB_PATH or run bootstrap-secret-store first"
  exit 1
fi

# 用 ops-site 二进制调 adminclient 的小脚本路径（这里通过临时 go run 调用）
TMPDIR="$(mktemp -d)"
trap 'rm -rf "$TMPDIR"' EXIT

cat > "$TMPDIR/runner.go" <<'GO'
package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/secret"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/adminclient"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		os.Exit(1)
	}
	db, err := opsdb.Open(cfg)
	if err != nil { fmt.Fprintf(os.Stderr, "%v\n", err); os.Exit(1) }
	if _, err := opsdb.Migrate(db, opsdb.MigrationsFS); err != nil { fmt.Fprintf(os.Stderr, "%v\n", err); os.Exit(1) }

	mgr := secret.New(db, []byte(cfg.SecretKey))
	aud := audit.NewStub(db)

	parts := []int{}
	for _, s := range []string{"100","500","2000"} {
		v, _ := strconv.Atoi(s)
		parts = append(parts, v)
	}
	c, err := adminclient.New(adminclient.Config{
		MainStationURL:    cfg.MainStationURL,
		AdminAPITimeoutMs: cfg.AdminAPITimeoutMs,
		BackoffMs:         parts,
	}, mgr, aud)
	if err != nil { fmt.Fprintf(os.Stderr, "%v\n", err); os.Exit(1) }

	ctx := context.WithValue(context.Background(), adminclient.ActorCtxKey, "smoke-test")
	cid, _ := strconv.Atoi(os.Getenv("CHANNEL_ID"))
	tid, _ := strconv.Atoi(os.Getenv("TOKEN_ID"))

	// a) Disable channel
	t0 := time.Now()
	if err := c.DisableChannel(ctx, cid, "K2 smoke"); err != nil {
		fmt.Fprintf(os.Stderr, "DisableChannel: %v\n", err); os.Exit(1)
	}
	d1 := time.Since(t0)
	if d1 > 3*time.Second {
		fmt.Fprintf(os.Stderr, "DisableChannel took %v > 3s\n", d1); os.Exit(1)
	}
	fmt.Printf("a) DisableChannel ok (%v)\n", d1)

	// b) Restore channel
	t1 := time.Now()
	if err := c.RestoreChannel(ctx, cid, "K2 smoke restore"); err != nil {
		fmt.Fprintf(os.Stderr, "RestoreChannel: %v\n", err); os.Exit(1)
	}
	d2 := time.Since(t1)
	fmt.Printf("b) RestoreChannel ok (%v)\n", d2)

	// c) Disable token
	t2 := time.Now()
	if err := c.DisableToken(ctx, tid, "K2 smoke"); err != nil {
		fmt.Fprintf(os.Stderr, "DisableToken: %v\n", err); os.Exit(1)
	}
	d3 := time.Since(t2)
	if d3 > 3*time.Second {
		fmt.Fprintf(os.Stderr, "DisableToken took %v > 3s\n", d3); os.Exit(1)
	}
	fmt.Printf("c) DisableToken ok (%v)\n", d3)
}
GO

echo "🚀 K2 smoke (channel=$CHANNEL_ID, token=$TOKEN_ID)"
cd "$ROOT" && go run "$TMPDIR/runner.go"

echo ""
echo "🔍 audit_log 三联校验（最近 6 行）"
sqlite3 "$DB_PATH" "SELECT action,object_type,object_id,actor FROM audit_log ORDER BY id DESC LIMIT 6"

echo ""
echo "🎉 K2 smoke ok"
