package httpapi

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testPassword = "s3cret-admin-pass"

func newTestAuth(t *testing.T) *Auth {
	t.Helper()
	return NewAuth(testPassword, slog.New(slog.DiscardHandler))
}

// loginRequest 构造一个带密码的登录请求。
func loginRequest(password, remoteAddr string) *http.Request {
	body := strings.NewReader(`{"password":"` + password + `"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/login", body)
	req.RemoteAddr = remoteAddr
	return req
}

func TestAuth_LoginAcceptsCorrectPassword(t *testing.T) {
	a := newTestAuth(t)
	rec := httptest.NewRecorder()
	a.Login(rec, loginRequest(testPassword, "1.2.3.4:1111"))

	assert.Equal(t, http.StatusOK, rec.Code)
	require.NotEmpty(t, rec.Result().Cookies(), "登录成功应当发 cookie")
}

func TestAuth_LoginRejectsWrongPassword(t *testing.T) {
	a := newTestAuth(t)
	rec := httptest.NewRecorder()
	a.Login(rec, loginRequest("wrong", "1.2.3.4:1111"))

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Empty(t, rec.Result().Cookies(), "失败不该发 cookie")
}

func TestAuth_LoginSetsHttpOnlyCookie(t *testing.T) {
	a := newTestAuth(t)
	rec := httptest.NewRecorder()
	a.Login(rec, loginRequest(testPassword, "1.2.3.4:1111"))

	cookies := rec.Result().Cookies()
	require.Len(t, cookies, 1)
	c := cookies[0]
	assert.True(t, c.HttpOnly, "HttpOnly 防 XSS 读取 session")
	assert.Equal(t, http.SameSiteLaxMode, c.SameSite)
	assert.Equal(t, "/", c.Path)
	assert.NotEmpty(t, c.Value)
}

func TestAuth_IsAdminFalseWithoutCookie(t *testing.T) {
	a := newTestAuth(t)
	req := httptest.NewRequest(http.MethodGet, "/api/overview", nil)
	assert.False(t, a.IsAdmin(req))
}

func TestAuth_IsAdminFalseWithForgedCookie(t *testing.T) {
	a := newTestAuth(t)
	req := httptest.NewRequest(http.MethodGet, "/api/overview", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "forged-token-value"})
	assert.False(t, a.IsAdmin(req), "随便编一个 token 不该通过")
}

func TestAuth_IsAdminTrueWithIssuedCookie(t *testing.T) {
	a := newTestAuth(t)
	rec := httptest.NewRecorder()
	a.Login(rec, loginRequest(testPassword, "1.2.3.4:1111"))

	req := httptest.NewRequest(http.MethodGet, "/api/overview", nil)
	for _, c := range rec.Result().Cookies() {
		req.AddCookie(c)
	}
	assert.True(t, a.IsAdmin(req))
}

func TestAuth_LogoutInvalidatesSession(t *testing.T) {
	a := newTestAuth(t)
	rec := httptest.NewRecorder()
	a.Login(rec, loginRequest(testPassword, "1.2.3.4:1111"))
	cookies := rec.Result().Cookies()

	logoutReq := httptest.NewRequest(http.MethodPost, "/api/logout", nil)
	for _, c := range cookies {
		logoutReq.AddCookie(c)
	}
	a.Logout(httptest.NewRecorder(), logoutReq)

	checkReq := httptest.NewRequest(http.MethodGet, "/api/overview", nil)
	for _, c := range cookies {
		checkReq.AddCookie(c)
	}
	assert.False(t, a.IsAdmin(checkReq), "登出后原 token 必须失效")
}

func TestAuth_RateLimitsFailedLogins(t *testing.T) {
	// 单密码接口不限速等于敞开暴力枚举。
	a := newTestAuth(t)
	const addr = "9.9.9.9:2222"

	for i := 0; i < maxLoginFailures; i++ {
		rec := httptest.NewRecorder()
		a.Login(rec, loginRequest("wrong", addr))
		require.Equal(t, http.StatusUnauthorized, rec.Code, "第 %d 次失败", i+1)
	}

	// 达到阈值后，即使密码正确也先拒
	rec := httptest.NewRecorder()
	a.Login(rec, loginRequest(testPassword, addr))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code,
		"退避期内必须拒绝，哪怕密码对")
}

func TestAuth_RateLimitIsPerIP(t *testing.T) {
	a := newTestAuth(t)
	for i := 0; i < maxLoginFailures; i++ {
		a.Login(httptest.NewRecorder(), loginRequest("wrong", "9.9.9.9:2222"))
	}

	rec := httptest.NewRecorder()
	a.Login(rec, loginRequest(testPassword, "8.8.8.8:3333"))
	assert.Equal(t, http.StatusOK, rec.Code, "另一个 IP 不该被牵连")
}

func TestAuth_SuccessfulLoginClearsFailureCount(t *testing.T) {
	a := newTestAuth(t)
	const addr = "7.7.7.7:4444"
	a.Login(httptest.NewRecorder(), loginRequest("wrong", addr))
	a.Login(httptest.NewRecorder(), loginRequest(testPassword, addr))

	// 成功后重新积累失败次数应当从零开始
	for i := 0; i < maxLoginFailures-1; i++ {
		rec := httptest.NewRecorder()
		a.Login(rec, loginRequest("wrong", addr))
		require.Equal(t, http.StatusUnauthorized, rec.Code)
	}
	rec := httptest.NewRecorder()
	a.Login(rec, loginRequest(testPassword, addr))
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestRequireAdmin_Returns401WithoutSession(t *testing.T) {
	a := newTestAuth(t)
	called := false
	h := a.RequireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/history", nil))

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.False(t, called, "未鉴权不该进入 handler")
}

func TestRequireAdmin_PassesWithSession(t *testing.T) {
	a := newTestAuth(t)
	rec := httptest.NewRecorder()
	a.Login(rec, loginRequest(testPassword, "1.2.3.4:1111"))

	called := false
	h := a.RequireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/history", nil)
	for _, c := range rec.Result().Cookies() {
		req.AddCookie(c)
	}
	h.ServeHTTP(httptest.NewRecorder(), req)
	assert.True(t, called)
}

func TestAuth_LoginRejectsMalformedBody(t *testing.T) {
	a := newTestAuth(t)
	req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader("not json"))
	req.RemoteAddr = "1.2.3.4:1111"
	rec := httptest.NewRecorder()
	a.Login(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestAuth_SessionTokensAreUnique(t *testing.T) {
	a := newTestAuth(t)
	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		rec := httptest.NewRecorder()
		a.Login(rec, loginRequest(testPassword, "1.2.3.4:1111"))
		cookies := rec.Result().Cookies()
		require.Len(t, cookies, 1)
		assert.False(t, seen[cookies[0].Value], "session token 必须唯一且不可预测")
		seen[cookies[0].Value] = true
	}
}
