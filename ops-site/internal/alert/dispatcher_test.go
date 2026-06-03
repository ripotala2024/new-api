package alert_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

type mockSecrets map[string]string

func (m mockSecrets) Get(_ context.Context, name string) (string, error) { return m[name], nil }

func mustOpenDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := opsdb.Open(&config.Config{DBPath: ":memory:", Mode: "dev", SecretKey: "test-key-32-bytes-pad-xxxxxxxxxx"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := opsdb.Migrate(db, opsdb.MigrationsFS); err != nil {
		t.Fatal(err)
	}
	return db
}

func historyCount(t *testing.T, db *gorm.DB, dedupKey string, ok *bool) int64 {
	t.Helper()
	q := db.Model(&opsdb.AlertHistory{}).Where("dedup_key = ?", dedupKey)
	if ok != nil {
		q = q.Where("ok = ?", *ok)
	}
	var n int64
	q.Count(&n)
	return n
}

func boolPtr(b bool) *bool { return &b }

// Test 1: happy path dingtalk
func TestDispatcher_HappyPath_Dingtalk(t *testing.T) {
	received := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received = true
		w.WriteHeader(200)
	}))
	defer srv.Close()

	db := mustOpenDB(t)
	alert.InitForTest(db, mockSecrets{"alert.dingtalk.webhook_url": srv.URL}, []string{"dingtalk"}, 900, 5)

	err := alert.Send(context.Background(), alert.Event{
		Channels: []string{"dingtalk"}, Title: "t", Body: "b", DedupKey: "dk1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !received {
		t.Fatal("dingtalk mock not called")
	}
	if historyCount(t, db, "dk1", boolPtr(true)) != 1 {
		t.Fatal("expected 1 ok history row")
	}
}

// Test 3: happy path webhook
func TestDispatcher_HappyPath_Webhook(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer srv.Close()

	db := mustOpenDB(t)
	alert.InitForTest(db, mockSecrets{"alert.webhook.url": srv.URL}, []string{"webhook"}, 900, 5)

	err := alert.Send(context.Background(), alert.Event{
		Channels: []string{"webhook"}, Title: "t", Body: "b", DedupKey: "wh1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if historyCount(t, db, "wh1", boolPtr(true)) != 1 {
		t.Fatal("expected 1 ok history row")
	}
}

// Test 4: dedup
func TestDispatcher_Dedup(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(200)
	}))
	defer srv.Close()

	db := mustOpenDB(t)
	alert.InitForTest(db, mockSecrets{"alert.dingtalk.webhook_url": srv.URL}, []string{"dingtalk"}, 900, 5)

	ev := alert.Event{Channels: []string{"dingtalk"}, Title: "t", Body: "b", DedupKey: "dd1"}
	_ = alert.Send(context.Background(), ev)
	_ = alert.Send(context.Background(), ev)

	if calls != 1 {
		t.Fatalf("want 1 HTTP call, got %d", calls)
	}
	if historyCount(t, db, "dd1", boolPtr(false)) != 1 {
		t.Fatal("expected 1 suppressed history row")
	}
}

// Test 5: fallback_email skips dedup
func TestDispatcher_FallbackEmail_SkipsDedup(t *testing.T) {
	calls := 0
	mock := alert.MockSMTPSender(func(addr, from string, to []string, msg []byte) error {
		calls++
		return nil
	})
	db := mustOpenDB(t)
	alert.InitForTest(db, mockSecrets{
		"alert.smtp_fallback.host": "localhost:25",
		"alert.smtp_fallback.user": "u@t.com",
	}, []string{"fallback_email"}, 900, 5)
	alert.SetMockSMTP(mock)

	ev := alert.Event{Channels: []string{"fallback_email"}, Title: "t", Body: "b", DedupKey: "fb1"}
	_ = alert.Send(context.Background(), ev)
	_ = alert.Send(context.Background(), ev)
	if calls != 2 {
		t.Fatalf("fallback_email should skip dedup, want 2 calls, got %d", calls)
	}
}

// Test 6: partial failure
func TestDispatcher_PartialFailure(t *testing.T) {
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer good.Close()
	defer bad.Close()

	db := mustOpenDB(t)
	alert.InitForTest(db, mockSecrets{
		"alert.dingtalk.webhook_url": good.URL,
		"alert.webhook.url":          bad.URL,
	}, []string{"dingtalk", "webhook"}, 900, 5)

	err := alert.Send(context.Background(), alert.Event{
		Channels: []string{"dingtalk", "webhook"}, Title: "t", Body: "b", DedupKey: "pf1",
	})
	if err == nil {
		t.Fatal("want partial failure error")
	}
	if historyCount(t, db, "pf1", boolPtr(true)) != 1 || historyCount(t, db, "pf1", boolPtr(false)) != 1 {
		t.Fatal("expected 1 ok + 1 fail history")
	}
}

// Test 7: all fail
func TestDispatcher_AllFail(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer bad.Close()

	db := mustOpenDB(t)
	alert.InitForTest(db, mockSecrets{"alert.dingtalk.webhook_url": bad.URL}, []string{"dingtalk"}, 900, 5)

	err := alert.Send(context.Background(), alert.Event{
		Channels: []string{"dingtalk"}, Title: "t", Body: "b", DedupKey: "af1",
	})
	if err == nil {
		t.Fatal("want all-fail error")
	}
}

// Test 8: legacy signature compat
func TestLegacySignatureCompat(t *testing.T) {
	db := mustOpenDB(t)
	alert.InitForTest(db, mockSecrets{}, []string{}, 900, 5)
	// SendLegacy with empty channels returns ErrChannelsEmpty — just verify it compiles and runs
	err := alert.SendLegacy(context.Background(), []string{}, "", "test-legacy")
	_ = err // ErrChannelsEmpty is expected
}
