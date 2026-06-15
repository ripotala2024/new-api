package adminclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newClient(t *testing.T, ts *httptest.Server, sec *fakeSecret, aud *fakeAuditor, backoff []int) *Client {
	t.Helper()
	c, err := New(Config{
		MainStationURL:    ts.URL,
		AdminAPITimeoutMs: 1000,
		BackoffMs:         backoff,
	}, sec, aud)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

func ctxWithActor(actor string) context.Context {
	return context.WithValue(context.Background(), ActorCtxKey, actor)
}

func TestDisableChannel_HappyPath(t *testing.T) {
	var gotAuth, gotUser string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotUser = r.Header.Get("New-Api-User")
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer ts.Close()

	sec := newFakeSecret("tok-xyz", "42")
	aud := &fakeAuditor{}
	c := newClient(t, ts, sec, aud, []int{50, 100})

	if err := c.DisableChannel(ctxWithActor("alice"), 7, "manual"); err != nil {
		t.Fatalf("DisableChannel: %v", err)
	}

	if gotAuth != "Bearer tok-xyz" {
		t.Errorf("auth header: %q", gotAuth)
	}
	if gotUser != "42" {
		t.Errorf("user header: %q", gotUser)
	}
	entries := aud.snapshot()
	if len(entries) != 2 {
		t.Fatalf("want 2 audit entries, got %d", len(entries))
	}
	if !strings.HasSuffix(entries[0].Action, ".pending") || !strings.HasSuffix(entries[1].Action, ".success") {
		t.Errorf("audit order: %q -> %q", entries[0].Action, entries[1].Action)
	}
	if entries[0].Actor != "alice" {
		t.Errorf("actor: %q", entries[0].Actor)
	}
}

func TestDisableChannel_401NotRetried(t *testing.T) {
	var calls int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer ts.Close()

	sec := newFakeSecret("tok", "1")
	aud := &fakeAuditor{}
	c := newClient(t, ts, sec, aud, []int{50, 100, 200})

	err := c.DisableChannel(ctxWithActor("bob"), 1, "x")
	if !errors.Is(err, ErrAdminTokenInvalid) {
		t.Fatalf("want ErrAdminTokenInvalid, got: %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Errorf("401 should not retry, got %d calls", got)
	}
	entries := aud.snapshot()
	if len(entries) != 2 || !strings.HasSuffix(entries[1].Action, ".failure") {
		t.Errorf("expected pending+failure, got: %+v", entries)
	}
}

func TestDisableChannel_5xxRetriesThenSuccess(t *testing.T) {
	var calls int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if n < 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer ts.Close()

	sec := newFakeSecret("tok", "1")
	aud := &fakeAuditor{}
	c := newClient(t, ts, sec, aud, []int{10, 20, 40})

	if err := c.DisableChannel(ctxWithActor("bob"), 1, "x"); err != nil {
		t.Fatalf("expected success after retries, got: %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 3 {
		t.Errorf("expected 3 calls, got %d", got)
	}
}

func TestDisableChannel_5xxAllFailReturnsServerError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ts.Close()

	sec := newFakeSecret("tok", "1")
	aud := &fakeAuditor{}
	c := newClient(t, ts, sec, aud, []int{10, 20})

	err := c.DisableChannel(ctxWithActor("bob"), 1, "x")
	if !errors.Is(err, ErrAdminAPIServerError) {
		t.Fatalf("want ErrAdminAPIServerError, got: %v", err)
	}
	last := aud.snapshot()
	if len(last) != 2 || !strings.HasSuffix(last[1].Action, ".failure") {
		t.Errorf("expected pending+failure, got: %+v", last)
	}
}

func TestDisableChannel_SuccessFalseReturnsAPIError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":false,"message":"channel busy"}`))
	}))
	defer ts.Close()

	sec := newFakeSecret("tok", "1")
	aud := &fakeAuditor{}
	c := newClient(t, ts, sec, aud, nil)

	err := c.DisableChannel(ctxWithActor("bob"), 1, "x")
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("want *APIError, got: %v", err)
	}
	if apiErr.Message != "channel busy" {
		t.Errorf("message: %q", apiErr.Message)
	}
	if !errors.Is(err, ErrAdminAPIFailed) {
		t.Errorf("APIError should match ErrAdminAPIFailed via Is")
	}
}

func TestDisableChannel_CtxTimeoutReturnsImmediately(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer ts.Close()

	sec := newFakeSecret("tok", "1")
	aud := &fakeAuditor{}
	c := newClient(t, ts, sec, aud, []int{10, 20})

	ctx, cancel := context.WithTimeout(ctxWithActor("bob"), 50*time.Millisecond)
	defer cancel()
	err := c.DisableChannel(ctx, 1, "x")
	if err == nil {
		t.Fatal("expected error on ctx timeout")
	}
	if !errors.Is(err, context.DeadlineExceeded) && !strings.Contains(err.Error(), "context") {
		t.Errorf("expected ctx-related error, got: %v", err)
	}
}

func TestDisableChannel_AuditPendingFailedShortCircuits(t *testing.T) {
	var calls int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer ts.Close()

	sec := newFakeSecret("tok", "1")
	aud := &fakeAuditor{err: errors.New("disk full"), failOn: "pending"}
	c := newClient(t, ts, sec, aud, nil)

	err := c.DisableChannel(ctxWithActor("bob"), 1, "x")
	if err == nil || !strings.Contains(err.Error(), "audit pending failed") {
		t.Fatalf("expected audit-pending error, got: %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Errorf("main station MUST NOT be called when audit-pending fails, got %d", got)
	}
}

func TestRestoreChannel_HappyPath_StatusEnabled(t *testing.T) {
	var bodyContains bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 1024)
		n, _ := r.Body.Read(buf)
		bodyContains = strings.Contains(string(buf[:n]), `"status":1`)
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer ts.Close()

	sec := newFakeSecret("tok", "1")
	aud := &fakeAuditor{}
	c := newClient(t, ts, sec, aud, nil)

	if err := c.RestoreChannel(ctxWithActor("alice"), 9, "ok"); err != nil {
		t.Fatalf("RestoreChannel: %v", err)
	}
	if !bodyContains {
		t.Errorf("body should contain status=1")
	}
	entries := aud.snapshot()
	if len(entries) != 2 || entries[0].Action != "restore_channel.pending" {
		t.Errorf("audit entries: %+v", entries)
	}
}

func TestDisableToken_HappyPath(t *testing.T) {
	var pathSeen string
	var bodyContains bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pathSeen = r.URL.Path + "?" + r.URL.RawQuery
		buf := make([]byte, 1024)
		n, _ := r.Body.Read(buf)
		bodyContains = strings.Contains(string(buf[:n]), `"status":2`)
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer ts.Close()

	sec := newFakeSecret("tok", "1")
	aud := &fakeAuditor{}
	c := newClient(t, ts, sec, aud, nil)

	if err := c.DisableToken(ctxWithActor("alice"), 33, "abuse"); err != nil {
		t.Fatalf("DisableToken: %v", err)
	}
	if !strings.Contains(pathSeen, "/api/token/") || !strings.Contains(pathSeen, "status_only=true") {
		t.Errorf("path: %q", pathSeen)
	}
	if !bodyContains {
		t.Errorf("body should contain status=2")
	}
	entries := aud.snapshot()
	if len(entries) != 2 || entries[0].ObjectType != "token" || entries[0].ObjectId != "33" {
		t.Errorf("audit entries: %+v", entries)
	}
}
