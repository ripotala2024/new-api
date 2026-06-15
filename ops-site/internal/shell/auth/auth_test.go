package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSignAndVerify_RoundTrip(t *testing.T) {
	m := New([]byte("0123456789abcdef0123456789abcdef"))
	tok := m.Sign("ops", time.Now().Add(time.Hour))
	if user, ok := m.Verify(tok); !ok || user != "ops" {
		t.Fatalf("Verify = %q ok=%v", user, ok)
	}
}

func TestVerify_RejectsTampered(t *testing.T) {
	m := New([]byte("0123456789abcdef0123456789abcdef"))
	tok := m.Sign("ops", time.Now().Add(time.Hour))
	if _, ok := m.Verify(tok + "x"); ok {
		t.Fatal("tampered token must fail")
	}
}

func TestVerify_RejectsExpired(t *testing.T) {
	m := New([]byte("0123456789abcdef0123456789abcdef"))
	tok := m.Sign("ops", time.Now().Add(-time.Minute))
	if _, ok := m.Verify(tok); ok {
		t.Fatal("expired token must fail")
	}
}

func TestRequire_RedirectsWithoutCookie(t *testing.T) {
	m := New([]byte("0123456789abcdef0123456789abcdef"))
	h := m.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/channel/", nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login" {
		t.Fatalf("code=%d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestRequire_PassesWithValidCookie(t *testing.T) {
	m := New([]byte("0123456789abcdef0123456789abcdef"))
	h := m.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/f/channel/", nil)
	req.AddCookie(&http.Cookie{Name: CookieName, Value: m.Sign("ops", time.Now().Add(time.Hour))})
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d, want 200", rec.Code)
	}
}
