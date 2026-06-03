#!/usr/bin/env bash
# W0 PoC K5 冒烟脚本（Story 0.7）— 验证钉钉/webhook/fallback_email 各发一条 + dedup 生效
#
# 模式：
#   K5_MOCK=1（默认）  使用 httptest mock server，无需真实凭据
#   K5_MOCK=0          使用 secret_store 真实凭据（需先 bootstrap-alert-secrets）
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
K5_MOCK="${K5_MOCK:-1}"

echo "🚀 W0 PoC K5 冒烟测试 (mode: K5_MOCK=$K5_MOCK)"
cd "$ROOT" && K5_MOCK="$K5_MOCK" go test ./internal/alert/ -run TestK5_W0PoC_AlertChannels -v -count=1

echo ""
echo "🎉 K5 smoke ok"


ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DB_PATH="${OPS_SITE_DB_PATH:-$ROOT/data/ops.db}"
K5_MOCK="${K5_MOCK:-1}"

TMPDIR="$(mktemp -d)"
trap 'rm -rf "$TMPDIR"' EXIT

cat > "$TMPDIR/k5_runner.go" <<'GO'
package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/secret"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		os.Exit(1)
	}
	db, err := opsdb.Open(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "db: %v\n", err)
		os.Exit(1)
	}
	if _, err := opsdb.Migrate(db, opsdb.MigrationsFS); err != nil {
		fmt.Fprintf(os.Stderr, "migrate: %v\n", err)
		os.Exit(1)
	}

	mgr := secret.New(db, []byte(cfg.SecretKey))
	ctx := context.Background()

	mock := os.Getenv("K5_MOCK") == "1"

	if mock {
		// 启动 httptest mock server 并把 webhook_url 注入 secret_store
		var dingtalkHits, webhookHits atomic.Int32
		dtSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			dingtalkHits.Add(1)
			w.WriteHeader(200)
		}))
		defer dtSrv.Close()
		whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			webhookHits.Add(1)
			w.WriteHeader(200)
		}))
		defer whSrv.Close()

		_ = mgr.Set(ctx, "alert.dingtalk.webhook_url", dtSrv.URL)
		_ = mgr.Set(ctx, "alert.smtp_fallback.host", "localhost")
		_ = mgr.Set(ctx, "alert.smtp_fallback.port", "25")
		_ = mgr.Set(ctx, "alert.smtp_fallback.user", "k5-smoke@test.local")
		_ = mgr.Set(ctx, "alert.webhook.url", whSrv.URL)

		alert.Init(db, mgr, []string{"dingtalk"}, 900, 5)

		// --- a) 钉钉 happy path ---
		t0 := time.Now()
		if err := alert.Send(ctx, alert.Event{
			Channels: []string{"dingtalk"},
			Title:    "K5 smoke: dingtalk",
			Body:     "W0 PoC K5 dingtalk channel test",
			DedupKey: "k5-smoke-dingtalk",
		}); err != nil {
			fmt.Fprintf(os.Stderr, "dingtalk send: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("a) dingtalk ok (%v)\n", time.Since(t0))

		if dingtalkHits.Load() != 1 {
			fmt.Fprintf(os.Stderr, "dingtalk: expected 1 hit, got %d\n", dingtalkHits.Load())
			os.Exit(1)
		}

		// --- b) webhook happy path ---
		t1 := time.Now()
		if err := alert.Send(ctx, alert.Event{
			Channels: []string{"webhook"},
			Title:    "K5 smoke: webhook",
			Body:     "W0 PoC K5 webhook channel test",
			DedupKey: "k5-smoke-webhook",
		}); err != nil {
			fmt.Fprintf(os.Stderr, "webhook send: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("b) webhook ok (%v)\n", time.Since(t1))

		if webhookHits.Load() != 1 {
			fmt.Fprintf(os.Stderr, "webhook: expected 1 hit, got %d\n", webhookHits.Load())
			os.Exit(1)
		}

		// --- c) fallback_email — mock SMTP，直接跳 dedup；连发两次，确认两次都尝试 ---
		emailCalls := 0
		// fallback_email 的 smtpSender 在 mock 模式下无 real SMTP，Send 会因 dial 失败报错
		// 我们只验证它跳过 dedup（第二次也触发了 channel.Send，而不是 suppressed）
		// 用 alert_history 表计数验证：ok=false 但不是 suppressed 原因
		for i := 0; i < 2; i++ {
			_ = alert.Send(ctx, alert.Event{
				Channels: []string{"fallback_email"},
				Title:    "K5 smoke: fallback_email",
				Body:     "W0 PoC K5 fallback_email test",
				DedupKey: "k5-smoke-fallback",
			})
			emailCalls++
		}
		// 验证 alert_history 中 fallback_email 有 2 条记录（dedup 未抑制）
		var histCount int64
		db.Model(&opsdb.AlertHistory{}).
			Where("dedup_key = ? AND channel = 'fallback_email'", "k5-smoke-fallback").
			Count(&histCount)
		if histCount != 2 {
			fmt.Fprintf(os.Stderr, "fallback_email: expected 2 history rows (dedup skip), got %d\n", histCount)
			os.Exit(1)
		}
		fmt.Printf("c) fallback_email skips dedup ok (2 attempts, %d history rows)\n", histCount)

		// --- d) dedup: 同 dedupKey 第二次 dingtalk 应被抑制 ---
		beforeDedup := dingtalkHits.Load()
		_ = alert.Send(ctx, alert.Event{
			Channels: []string{"dingtalk"},
			Title:    "K5 smoke: dingtalk",
			Body:     "W0 PoC K5 dingtalk channel test",
			DedupKey: "k5-smoke-dingtalk",
		})
		if dingtalkHits.Load() != beforeDedup {
			fmt.Fprintf(os.Stderr, "dedup: second send should be suppressed, but dingtalk was called again\n")
			os.Exit(1)
		}
		// 验证 suppressed 行落库
		var suppressed int64
		db.Model(&opsdb.AlertHistory{}).
			Where("dedup_key = ? AND ok = false AND err_msg = 'suppressed by dedup window'", "k5-smoke-dingtalk").
			Count(&suppressed)
		if suppressed < 1 {
			fmt.Fprintf(os.Stderr, "dedup: no suppressed history row found\n")
			os.Exit(1)
		}
		fmt.Printf("d) dedup ok (suppressed=%d history rows)\n", suppressed)

	} else {
		// 真实模式：使用 secret_store 中已有凭据
		alert.Init(db, mgr, []string{"dingtalk"}, 900, 5)

		channels := []string{"dingtalk", "email", "webhook"}
		for _, ch := range channels {
			t0 := time.Now()
			if err := alert.Send(ctx, alert.Event{
				Channels: []string{ch},
				Title:    fmt.Sprintf("K5 smoke: %s", ch),
				Body:     fmt.Sprintf("W0 PoC K5 %s channel integration test — %s", ch, time.Now().Format(time.RFC3339)),
				DedupKey: fmt.Sprintf("k5-real-%s-%d", ch, time.Now().Unix()),
			}); err != nil {
				fmt.Fprintf(os.Stderr, "%s send failed: %v\n", ch, err)
				os.Exit(1)
			}
			fmt.Printf("✅ %s ok (%v)\n", ch, time.Since(t0))
		}
		fmt.Println("\ndedup test: sending dingtalk twice with same key...")
		dedupKey := fmt.Sprintf("k5-dedup-%d", time.Now().Unix()/10)
		for i := 0; i < 2; i++ {
			_ = alert.Send(ctx, alert.Event{
				Channels: []string{"dingtalk"},
				Title:    "K5 dedup test",
				Body:     "dedup verification",
				DedupKey: dedupKey,
			})
		}
		var suppressed int64
		db.Model(&opsdb.AlertHistory{}).
			Where("dedup_key = ? AND ok = false AND err_msg = 'suppressed by dedup window'", dedupKey).
			Count(&suppressed)
		if suppressed < 1 {
			fmt.Fprintln(os.Stderr, "dedup: no suppressed row found — dedup may not be working")
			os.Exit(1)
		}
		fmt.Printf("✅ dedup ok (suppressed=%d)\n", suppressed)
	}
}
GO

echo "🚀 W0 PoC K5 冒烟测试 (mode: K5_MOCK=$K5_MOCK)"
cd "$ROOT" && K5_MOCK="$K5_MOCK" go run "$TMPDIR/k5_runner.go"
echo ""
echo "🔍 最近 alert_history（最近 10 行）"
sqlite3 "$DB_PATH" "SELECT id,channel,ok,err_msg,dedup_key FROM alert_history ORDER BY id DESC LIMIT 10"
echo ""
echo "🎉 K5 smoke ok"
