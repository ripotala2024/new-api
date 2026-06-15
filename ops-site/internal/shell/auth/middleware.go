package auth

import (
	"net/http"
	"time"
)

// sessionTTL 是会话有效期。
const sessionTTL = 12 * time.Hour

// LoginHandler 处理 GET（返回登录表单）与 POST（校验后下发 cookie）。
func (m *Manager) LoginHandler(wantUser, wantPass string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(loginHTML))
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		if !Credentials(r.PostForm.Get("user"), r.PostForm.Get("password"), wantUser, wantPass) {
			http.Error(w, "invalid credentials", http.StatusUnauthorized)
			return
		}
		exp := time.Now().Add(sessionTTL)
		http.SetCookie(w, &http.Cookie{
			Name: CookieName, Value: m.Sign(wantUser, exp), Path: "/",
			Expires: exp, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		})
		http.Redirect(w, r, "/", http.StatusFound)
	}
}

// Require 包裹 handler，cookie 失效则 302 跳 /login。
func (m *Manager) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ck, err := r.Cookie(CookieName)
		if err != nil {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		if _, ok := m.Verify(ck.Value); !ok {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}

const loginHTML = `<!doctype html><html lang="zh"><head><meta charset="utf-8">` +
	`<title>ops-site 登录</title></head><body>` +
	`<form method="post" action="/login">` +
	`<input name="user" placeholder="账号"><input name="password" type="password" placeholder="密码">` +
	`<button type="submit">登录</button></form></body></html>`
