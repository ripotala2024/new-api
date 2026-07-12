package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// newTestManager 构造固定密钥的 Manager，供登录处理测试复用。
func newTestManager() *Manager {
	return New([]byte("0123456789abcdef0123456789abcdef"))
}

// TestLoginHandler_GetServesFormWithAjaxScript 回归：登录页必须自带
// fetch 拦截脚本与错误容器，避免失败时整页导航到纯文本响应。
func TestLoginHandler_GetServesFormWithAjaxScript(t *testing.T) {
	h := newTestManager().LoginHandler("ops", "pw", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"ops-login-form", "ops-login-error", "e.preventDefault()", "fetch('/login'"} {
		if !strings.Contains(body, want) {
			t.Fatalf("login HTML missing %q", want)
		}
	}
}

// TestLoginHandler_PostInvalidReturns401 回归：错误凭证返回 401，
// 由前端脚本拦截并在卡内提示，后端语义保持不变。
func TestLoginHandler_PostInvalidReturns401(t *testing.T) {
	h := newTestManager().LoginHandler("ops", "pw", nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/login",
		strings.NewReader("user=ops&password=wrong"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("code=%d, want 401", rec.Code)
	}
	if c := rec.Result().Cookies(); len(c) != 0 {
		t.Fatalf("failed login must not set cookie, got %d", len(c))
	}
}

// TestLoginHandler_PostValidSetsCookieAndRedirects 验证正确凭证下发
// 会话 cookie 并 302 跳首页，fetch 的 redirect:follow 据此跳转。
func TestLoginHandler_PostValidSetsCookieAndRedirects(t *testing.T) {
	h := newTestManager().LoginHandler("ops", "pw", nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/login",
		strings.NewReader("user=ops&password=pw"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" {
		t.Fatalf("code=%d loc=%q, want 302 /", rec.Code, rec.Header().Get("Location"))
	}
	var found bool
	for _, c := range rec.Result().Cookies() {
		if c.Name == CookieName && c.Value != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("valid login must set %q cookie", CookieName)
	}
}
