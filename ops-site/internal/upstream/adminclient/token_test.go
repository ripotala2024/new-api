package adminclient

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestDisableTokenWithSnapshot_BeforeAfterPropagated 验证调用方传入的 before/after 快照
// 会原样落到 audit_log 的 Before/After 字段，且 action=disable_token
func TestDisableTokenWithSnapshot_BeforeAfterPropagated(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"message":"ok"}`))
	}))
	defer ts.Close()

	aud := &fakeAuditor{}
	c := newClient(t, ts, newFakeSecret("tok", "1"), aud, nil)

	beforeJSON := `{"id":7,"status":1,"quota":100}`
	afterJSON := `{"id":7,"status":2,"quota":100}`
	if err := c.DisableTokenWithSnapshot(ctxWithActor("ops-site:user:42"), 7,
		beforeJSON, afterJSON, "manual disable"); err != nil {
		t.Fatalf("DisableTokenWithSnapshot: %v", err)
	}

	entries := aud.snapshot()
	if len(entries) < 2 {
		t.Fatalf("expected ≥ 2 audit entries, got %d", len(entries))
	}
	if entries[0].Before != beforeJSON {
		t.Errorf("before snapshot lost: got %q want %q", entries[0].Before, beforeJSON)
	}
	if entries[0].After != afterJSON {
		t.Errorf("after snapshot lost: got %q want %q", entries[0].After, afterJSON)
	}
	if !strings.HasPrefix(entries[0].Action, "disable_token.") {
		t.Errorf("action: %q want disable_token.*", entries[0].Action)
	}
	if entries[0].ObjectType != "token" || entries[0].ObjectId != "7" {
		t.Errorf("object: %s/%s want token/7", entries[0].ObjectType, entries[0].ObjectId)
	}
}

// TestEnableTokenWithSnapshot_StatusEnabled 验证 enable 路径携带 status=1
func TestEnableTokenWithSnapshot_StatusEnabled(t *testing.T) {
	var bodyContains bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 1024)
		n, _ := r.Body.Read(buf)
		bodyContains = strings.Contains(string(buf[:n]), `"status":1`)
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer ts.Close()

	aud := &fakeAuditor{}
	c := newClient(t, ts, newFakeSecret("tok", "1"), aud, nil)

	if err := c.EnableTokenWithSnapshot(ctxWithActor("ops-site:user:42"), 7,
		`{"status":2}`, `{"status":1}`, "restore"); err != nil {
		t.Fatalf("EnableTokenWithSnapshot: %v", err)
	}
	if !bodyContains {
		t.Errorf("body should contain status=1")
	}
	entries := aud.snapshot()
	if len(entries) < 2 || !strings.HasPrefix(entries[0].Action, "enable_token.") {
		t.Errorf("expected enable_token.* action, got: %+v", entries)
	}
}

// TestUpdateTokenQuotaWithSnapshot_BodyContainsQuota 验证 update_token_quota 路径与 body
func TestUpdateTokenQuotaWithSnapshot_BodyContainsQuota(t *testing.T) {
	var pathSeen string
	var bodyStr string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pathSeen = r.URL.Path + "?" + r.URL.RawQuery
		buf := make([]byte, 1024)
		n, _ := r.Body.Read(buf)
		bodyStr = string(buf[:n])
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer ts.Close()

	aud := &fakeAuditor{}
	c := newClient(t, ts, newFakeSecret("tok", "1"), aud, nil)

	err := c.UpdateTokenQuotaWithSnapshot(ctxWithActor("ops-site:user:42"), 7, 5000,
		`{"remain_quota":100}`, `{"remain_quota":5000}`)
	if err != nil {
		t.Fatalf("UpdateTokenQuotaWithSnapshot: %v", err)
	}
	// 不带 status_only 查询，因为是普通的 PUT /api/token/
	if !strings.Contains(pathSeen, "/api/token/") || strings.Contains(pathSeen, "status_only") {
		t.Errorf("path: %q want /api/token/ without status_only", pathSeen)
	}
	if !strings.Contains(bodyStr, `"remain_quota":5000`) {
		t.Errorf("body should contain remain_quota=5000, got %q", bodyStr)
	}
	entries := aud.snapshot()
	if len(entries) < 2 || !strings.HasPrefix(entries[0].Action, "update_token_quota.") {
		t.Errorf("expected update_token_quota.* action, got: %+v", entries)
	}
}

// C13: writeWithAudit pending 失败 → 不调上游 → audit 只剩失败的 pending 一条
func TestDisableTokenWithSnapshot_PendingFails_SkipsUpstream(t *testing.T) {
	var upstreamCalls int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&upstreamCalls, 1)
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer ts.Close()

	aud := &fakeAuditor{
		failOn: ".pending",
		err:    errors.New("audit pending DB down"),
	}
	c := newClient(t, ts, newFakeSecret("tok", "1"), aud, nil)

	err := c.DisableTokenWithSnapshot(ctxWithActor("ops-site:user:42"), 7,
		`{"k":"v"}`, "", "test")
	if err == nil {
		t.Fatal("expected pending failure, got nil")
	}
	if got := atomic.LoadInt32(&upstreamCalls); got != 0 {
		t.Errorf("upstream MUST NOT be called when pending fails, got %d calls", got)
	}
}

// C13b: 上游 5xx → audit 写 failure（pending 在前，failure 在后）
func TestDisableTokenWithSnapshot_5xx_WritesAuditFailure(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_, _ = w.Write([]byte(`{"success":false}`))
	}))
	defer ts.Close()

	aud := &fakeAuditor{}
	c := newClient(t, ts, newFakeSecret("tok", "1"), aud, nil)

	err := c.DisableTokenWithSnapshot(ctxWithActor("ops-site:user:42"), 7,
		`{"k":"v"}`, "", "test")
	if err == nil {
		t.Fatal("expected upstream 500 error, got nil")
	}

	entries := aud.snapshot()
	if len(entries) < 2 {
		t.Fatalf("expected ≥ 2 audit entries, got %d", len(entries))
	}
	first := entries[0].Action
	last := entries[len(entries)-1].Action
	if !strings.HasSuffix(first, ".pending") {
		t.Errorf("first action want .pending, got %q", first)
	}
	if !strings.HasSuffix(last, ".failure") {
		t.Errorf("last action want .failure, got %q", last)
	}
}
