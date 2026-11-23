package auth

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	m := newTestManager()
	h := m.Require(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	const target = "/f/channel/?station=cn&range=1h"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))

	require.Equal(t, http.StatusFound, rec.Code)
	location, err := url.Parse(rec.Header().Get("Location"))
	require.NoError(t, err)
	assert.Empty(t, location.Scheme)
	assert.Empty(t, location.Host)
	assert.Equal(t, "/login", location.Path)
	query := location.Query()
	assert.Equal(t, "1", query.Get("expired"))
	assert.Equal(t, target, query.Get("return"))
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
