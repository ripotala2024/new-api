package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
)

// TestLogoutClearsCookieAndRedirects 验证 POST /logout 清 cookie 并 302 跳 /login。
func TestLogoutClearsCookieAndRedirects(t *testing.T) {
	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw",
		Features:    []string{"channel"},
		AllFeatures: []shell.Feature{fakeFeature{id: "channel"}},
	})
	rec := httptest.NewRecorder()
	req := authedReq(t, srv, "/logout")
	req.Method = http.MethodPost
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("/logout code = %d, want 302", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("/logout redirect = %q, want /login", loc)
	}
	var cleared bool
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Error("/logout 未下发清除 cookie（MaxAge<0）")
	}
}
