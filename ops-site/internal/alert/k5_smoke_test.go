package alert_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"sync/atomic"

	"github.com/QuantumNous/new-api/ops-site/internal/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/secret"
)

// TestK5_W0PoC_AlertChannels 是 W0 PoC K5 冒烟测试。
// 运行：go test ./internal/alert/ -run TestK5 -v -count=1
// mock 模式（默认）：K5_MOCK=1 go test ...
// 真实模式：K5_MOCK=0 OPS_SITE_DB_PATH=./data/ops.db ... go test ...
func TestK5_W0PoC_AlertChannels(t *testing.T) {
	mockMode := os.Getenv("K5_MOCK") != "0"

	cfg := &config.Config{
		DBPath:    ":memory:",
		Mode:      "dev",
		SecretKey: "test-secret-key-32bytes-padding",
		Alert: config.AlertConfig{
			DefaultChannels: []string{"dingtalk"},
			DedupWindowSec:  900,
			TimeoutSec:      5,
		},
	}
	if dbPath := os.Getenv("OPS_SITE_DB_PATH"); dbPath != "" && !mockMode {
		cfg.DBPath = dbPath
		cfg.SecretKey = os.Getenv("OPS_SITE_SECRET_KEY")
	}

	db, err := opsdb.Open(cfg)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if _, err := opsdb.Migrate(db, opsdb.MigrationsFS); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	mgr := secret.New(db, []byte(cfg.SecretKey))
	ctx := context.Background()

	var dingtalkHits, webhookHits atomic.Int32

	if mockMode {
		// 启动 mock HTTP server 代替真实通道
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
		_ = mgr.Set(ctx, "alert.webhook.url", whSrv.URL)
		// fallback_email：本地无真实 SMTP，设置一个必然失败的地址验证通道被调用
		_ = mgr.Set(ctx, "alert.smtp_fallback.host", "127.0.0.1")
		_ = mgr.Set(ctx, "alert.smtp_fallback.port", "1")
		_ = mgr.Set(ctx, "alert.smtp_fallback.user", "smoke@local")
	}

	alert.InitForTest(db, mgr, cfg.Alert.DefaultChannels, cfg.Alert.DedupWindowSec, cfg.Alert.TimeoutSec)

	t.Run("a_dingtalk", func(t *testing.T) {
		err := alert.Send(ctx, alert.Event{
			Channels: []string{"dingtalk"},
			Title:    "K5 smoke: dingtalk",
			Body:     "W0 PoC K5 dingtalk test",
			DedupKey: "k5-smoke-dingtalk",
		})
		if err != nil {
			t.Fatalf("dingtalk send: %v", err)
		}
		if mockMode && dingtalkHits.Load() != 1 {
			t.Fatalf("want 1 dingtalk hit, got %d", dingtalkHits.Load())
		}

		// 验证 alert_history 落库
		var count int64
		db.Model(&opsdb.AlertHistory{}).Where("dedup_key = ? AND ok = true AND channel = 'dingtalk'", "k5-smoke-dingtalk").Count(&count)
		if count != 1 {
			t.Fatalf("want 1 ok history row, got %d", count)
		}
		t.Logf("dingtalk ok, history rows=%d", count)
	})

	t.Run("b_webhook", func(t *testing.T) {
		err := alert.Send(ctx, alert.Event{
			Channels: []string{"webhook"},
			Title:    "K5 smoke: webhook",
			Body:     "W0 PoC K5 webhook test",
			DedupKey: "k5-smoke-webhook",
		})
		if err != nil {
			t.Fatalf("webhook send: %v", err)
		}
		if mockMode && webhookHits.Load() != 1 {
			t.Fatalf("want 1 webhook hit, got %d", webhookHits.Load())
		}
		var count int64
		db.Model(&opsdb.AlertHistory{}).Where("dedup_key = ? AND ok = true AND channel = 'webhook'", "k5-smoke-webhook").Count(&count)
		if count != 1 {
			t.Fatalf("want 1 ok history row, got %d", count)
		}
		t.Logf("webhook ok, history rows=%d", count)
	})

	t.Run("c_fallback_email_skips_dedup", func(t *testing.T) {
		// fallback_email 跳过 dedup：连发 2 次，两次都进入 channel.Send（可能失败但不被抑制）
		for i := 0; i < 2; i++ {
			_ = alert.Send(ctx, alert.Event{
				Channels: []string{"fallback_email"},
				Title:    "K5 smoke: fallback_email",
				Body:     "W0 PoC K5 fallback_email test",
				DedupKey: "k5-smoke-fallback",
			})
		}
		var count int64
		db.Model(&opsdb.AlertHistory{}).Where("dedup_key = ? AND channel = 'fallback_email'", "k5-smoke-fallback").Count(&count)
		if count != 2 {
			t.Fatalf("fallback_email should skip dedup: want 2 history rows, got %d", count)
		}
		t.Logf("fallback_email dedup skip ok, history rows=%d", count)
	})

	t.Run("d_dedup_suppresses_dingtalk", func(t *testing.T) {
		hitsBefore := dingtalkHits.Load()
		_ = alert.Send(ctx, alert.Event{
			Channels: []string{"dingtalk"},
			Title:    "K5 smoke: dingtalk",
			Body:     "W0 PoC K5 dingtalk test",
			DedupKey: "k5-smoke-dingtalk", // 与 a_dingtalk 相同 key
		})
		if mockMode && dingtalkHits.Load() != hitsBefore {
			t.Fatalf("dedup: second send should be suppressed, dingtalk called again")
		}
		var suppressed int64
		db.Model(&opsdb.AlertHistory{}).Where("dedup_key = ? AND err_msg = 'suppressed by dedup window'", "k5-smoke-dingtalk").Count(&suppressed)
		if suppressed < 1 {
			t.Fatalf("dedup: no suppressed history row found")
		}
		t.Logf("dedup ok, suppressed rows=%d", suppressed)
	})
}
